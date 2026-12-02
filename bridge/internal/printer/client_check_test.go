package printer

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"
)

// freshClient is connected with a report received at the fake clock's current time.
func freshClient(t *testing.T, state map[string]any) (*Client, *fakePublisher, *time.Time) {
	t.Helper()
	c, pub, now := newTestClient(io.Discard)
	c.store.SetConnected(true)
	c.store.ApplyReport(state, *now)
	return c, pub, now
}

func loadReq(t *testing.T) Request {
	return Request{Action: ActionAMSLoad, Params: rawParams(t, map[string]any{"ams_id": 0, "slot_id": 0})}
}

func TestSendRefusesOfflineAndStaleState(t *testing.T) {
	c, pub, now := newTestClient(io.Discard)
	c.store.ApplyReport(h2dState("IDLE", nil), *now)
	mustReason(t, c.Send(loadReq(t)), ReasonOffline)

	c.store.SetConnected(true)
	if err := c.Send(loadReq(t)); err != nil {
		t.Fatalf("fresh connected state: %v", err)
	}
	*now = now.Add(maxStateAge + time.Second)
	mustReason(t, c.Send(loadReq(t)), ReasonStale)
	if len(pub.payloads) != 1 {
		t.Fatalf("only the fresh request may publish, got %d", len(pub.payloads))
	}

	// connected but no report ever received
	c2, _, _ := newTestClient(io.Discard)
	c2.store.SetConnected(true)
	mustReason(t, c2.Send(loadReq(t)), ReasonStale)
}

func TestSafetyAndRefreshAreNotStateGated(t *testing.T) {
	c, _, _ := newTestClient(io.Discard) // offline, no report
	for _, a := range []string{ActionPause, ActionStop, ActionRefresh} {
		if err := c.Send(Request{Action: a}); err != nil {
			t.Errorf("%s must not need fresh state: %v", a, err)
		}
	}
}

func TestSendRunsPreAndCheckOnOneSnapshot(t *testing.T) {
	c, _, _ := freshClient(t, h2dState("IDLE", nil))
	var preState, checkState map[string]any
	withSpecs(t, map[string]Spec{"test_snapshot": {
		Pre: func(s map[string]any) error {
			preState = s
			// a report arriving between Pre and Check must not be seen by Check
			c.store.ApplyReport(map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}, c.now())
			return nil
		},
		Check: func(s map[string]any, _ json.RawMessage) error { checkState = s; return nil },
		Build: fixed("print", "noop", nil),
	}})
	if err := c.Send(Request{Action: "test_snapshot"}); err != nil {
		t.Fatal(err)
	}
	if preState == nil || !reflect.DeepEqual(preState, checkState) || gcodeState(checkState) != "IDLE" {
		t.Fatalf("Pre and Check must share one snapshot: pre=%v check=%v", gcodeState(preState), gcodeState(checkState))
	}
}

func TestSendCheckErrorBlocksPublish(t *testing.T) {
	c, pub, _ := freshClient(t, h2dState("IDLE", nil))
	bad := Request{Action: ActionAMSLoad, Params: rawParams(t, map[string]any{"ams_id": 0, "slot_id": 1})} // empty slot
	mustReason(t, c.Send(bad), ReasonSlotEmpty)
	if len(pub.payloads) != 0 {
		t.Fatal("nothing may be published")
	}
}

func TestDryStartThrottlePerUnit(t *testing.T) {
	c, pub, now := freshClient(t, dryState())
	start := func(ams int) error {
		return c.Send(Request{Action: ActionAMSDryStart, Params: rawParams(t, map[string]any{
			"ams_id": ams, "filament": "PLA", "temp_c": 50, "hours": 4})})
	}
	if err := start(128); err != nil {
		t.Fatal(err)
	}
	mustReason(t, start(128), ReasonDryThrottled)
	if err := start(2); err != nil {
		t.Fatalf("another unit is independent: %v", err)
	}
	*now = now.Add(dryStartMinGap)
	c.store.ApplyReport(map[string]any{}, *now) // keep state fresh
	if err := start(128); err != nil {
		t.Fatalf("after the gap: %v", err)
	}
	if len(pub.payloads) != 3 {
		t.Fatalf("published %d", len(pub.payloads))
	}
}

func TestFailedDryPublishDoesNotStartThrottle(t *testing.T) {
	c, pub, _ := freshClient(t, dryState())
	r := Request{Action: ActionAMSDryStart, Params: rawParams(t, map[string]any{"ams_id": 128, "filament": "PLA", "temp_c": 50, "hours": 4})}
	pub.err = errors.New("timeout")
	if err := c.Send(r); err == nil {
		t.Fatal("expected publish error")
	}
	pub.err = nil
	if err := c.Send(r); err != nil {
		t.Fatalf("retry after failed publish: %v", err)
	}
}

func TestEveryAMSAndHMSSpecHasCheck(t *testing.T) {
	for _, set := range []map[string]Spec{amsSpecs, hmsSpecs} {
		for name, spec := range set {
			// Safety actions are exempt from Check and the staleness gate, Build validates their params.
			if spec.Check == nil && !spec.Safety {
				t.Errorf("%s takes params but has no Check", name)
			}
			if spec.Safety && (spec.Check != nil || spec.Pre != nil) {
				t.Errorf("%s is a safety action; Pre/Check would never run", name)
			}
			if spec.Safety && name != ActionAMSDryStop {
				t.Errorf("%s must not be a safety action", name)
			}
		}
	}
}

// dryState has an idle printer with an AMS 2 Pro (id 2) and an AMS HT (id 128), both holding PLA.
func dryState() map[string]any {
	return h2dState("IDLE", func(pr map[string]any) {
		am := pr["ams"].(map[string]any)
		am["ams"] = []any{
			map[string]any{"id": "2", "info": "0003", "tray_exist_bits": "f", "tray": []any{
				map[string]any{"id": "0", "tray_type": "PLA"}, map[string]any{"id": "1", "tray_type": "PLA"},
				map[string]any{"id": "2", "tray_type": "PLA"}, map[string]any{"id": "3", "tray_type": "PLA"}}},
			map[string]any{"id": "128", "info": "0004", "tray_exist_bits": "1", "tray": []any{map[string]any{"id": "0", "tray_type": "PLA"}}},
		}
	})
}
