package printer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const testAccessCode = "Ab12Cd34"

type fakePublisher struct {
	err      error
	topics   []string
	payloads [][]byte
}

func (f *fakePublisher) Publish(topic string, payload []byte) error {
	if f.err != nil {
		return f.err
	}
	f.topics = append(f.topics, topic)
	f.payloads = append(f.payloads, payload)
	return nil
}

func newTestClient(logOut io.Writer) (*Client, *fakePublisher, *time.Time) {
	pub := &fakePublisher{}
	now := time.Unix(1000, 0)
	c := newClient("SN123", testAccessCode, NewStore(), slog.New(slog.NewTextHandler(logOut, nil)), pub)
	c.now = func() time.Time { return now }
	return c, pub, &now
}

func TestHandleReportRedactsAccessCode(t *testing.T) {
	c, _, _ := newTestClient(io.Discard)
	report := `{"print":{"ipcam":{"rtsp_url":"rtsps://bblp:` + testAccessCode + `@10.0.0.5:322/streaming/live/1"},"list":["x` + testAccessCode + `"]}}`

	if err := c.HandleReport([]byte(report)); err != nil {
		t.Fatal(err)
	}

	snap, _ := json.Marshal(c.store.Snapshot())
	if strings.Contains(string(snap), testAccessCode) {
		t.Fatalf("access code leaked into state: %s", snap)
	}
	if !strings.Contains(string(snap), "rtsps://bblp:***@10.0.0.5") {
		t.Fatalf("rtsp url not preserved with redaction: %s", snap)
	}
}

func TestFailedPublishDoesNotConsumeRefreshSlot(t *testing.T) {
	c, pub, _ := newTestClient(io.Discard)
	pub.err = errors.New("timeout")
	if err := c.Send(Request{Action: ActionRefresh}); err == nil {
		t.Fatal("expected publish error")
	}
	pub.err = nil
	if err := c.Send(Request{Action: ActionRefresh}); err != nil {
		t.Fatalf("refresh after failed publish should be allowed: %v", err)
	}
}

func TestControlActionsPublish(t *testing.T) {
	c, pub, _ := newTestClient(io.Discard)
	if err := c.Send(Request{Action: ActionPause}); err != nil {
		t.Fatal(err)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(pub.payloads[0], &got); err != nil {
		t.Fatal(err)
	}
	if got["print"]["command"] != "pause" {
		t.Fatalf("unexpected payload %s", pub.payloads[0])
	}
}

func TestRefreshIsThrottled(t *testing.T) {
	c, _, now := newTestClient(io.Discard)
	if err := c.Send(Request{Action: ActionRefresh}); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(Request{Action: ActionRefresh}); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("expected ErrTooSoon, got %v", err)
	}
	*now = now.Add(minRefreshInterval)
	if err := c.Send(Request{Action: ActionRefresh}); err != nil {
		t.Fatalf("refresh after interval should pass: %v", err)
	}
}

func TestSequenceIDsIncrease(t *testing.T) {
	c, pub, _ := newTestClient(io.Discard)
	_ = c.Send(Request{Action: ActionPause})
	_ = c.Send(Request{Action: ActionStop})
	if !bytes.Contains(pub.payloads[0], []byte(`"sequence_id":"1"`)) || !bytes.Contains(pub.payloads[1], []byte(`"sequence_id":"2"`)) {
		t.Fatalf("unexpected sequence ids: %s / %s", pub.payloads[0], pub.payloads[1])
	}
}

func TestHandleReportMergesAndLogsRejections(t *testing.T) {
	var logs bytes.Buffer
	c, _, _ := newTestClient(&logs)

	if err := c.HandleReport([]byte(`{"print":{"command":"push_status","nozzle_temper":210}}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.HandleReport([]byte(`{"print":{"command":"pause","result":"failed","reason":"verify failed"}}`)); err != nil {
		t.Fatal(err)
	}

	state := c.store.Snapshot().State["print"].(map[string]any)
	if state["nozzle_temper"] != 210.0 {
		t.Fatalf("report not merged: %v", state)
	}
	if !strings.Contains(logs.String(), "printer rejected command") || !strings.Contains(logs.String(), "verify failed") {
		t.Fatalf("rejection not logged: %s", logs.String())
	}
	if err := c.HandleReport([]byte(`not json`)); err == nil {
		t.Fatal("invalid json should error")
	}
}

func TestSendRejectsUnknownAction(t *testing.T) {
	c, pub, _ := newTestClient(io.Discard)
	if err := c.Send(Request{Action: "gcode_line"}); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("expected ErrInvalidAction, got %v", err)
	}
	if len(pub.payloads) != 0 {
		t.Fatal("unknown action must not be published")
	}
}

func TestSendChecksPreconditionAgainstLiveState(t *testing.T) {
	withSpecs(t, map[string]Spec{"test_idle_only": {
		Public: true,
		Pre: func(state map[string]any) error {
			p, _ := state["print"].(map[string]any)
			if p["gcode_state"] != "IDLE" {
				return Precondition("printer_busy")
			}
			return nil
		},
		Build: func(_ json.RawMessage, seq string) (map[string]any, error) {
			return envelope("print", "noop", seq, nil), nil
		},
	}})
	c, pub, now := newTestClient(io.Discard)
	c.store.SetConnected(true)

	c.store.ApplyReport(map[string]any{"print": map[string]any{"msg": float64(0), "gcode_state": "RUNNING"}}, *now)
	err := c.Send(Request{Action: "test_idle_only"})
	var pe *PreconditionError
	if !errors.As(err, &pe) || pe.Reason != "printer_busy" || len(pub.payloads) != 0 {
		t.Fatalf("expected printer_busy precondition and no publish, got %v", err)
	}

	c.store.ApplyReport(map[string]any{"print": map[string]any{"gcode_state": "IDLE"}}, *now)
	if err := c.Send(Request{Action: "test_idle_only"}); err != nil || len(pub.payloads) != 1 {
		t.Fatalf("expected publish once idle, got %v", err)
	}
}
