package ntfy

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/hms"
	"lanbridge/internal/printer"
)

func snap(gcode string, extra ...map[string]any) printer.Snapshot {
	pr := map[string]any{"gcode_state": gcode, "subtask_name": "benchy"}
	for _, e := range extra {
		for k, v := range e {
			pr[k] = v
		}
	}
	return printer.Snapshot{Connected: true, Baseline: true, State: map[string]any{"print": pr}}
}

func hmsList(code float64) map[string]any {
	return map[string]any{"hms": []any{map[string]any{"attr": float64(0x05000300), "code": code}}}
}

func kinds(evs []Event) []Kind {
	var out []Kind
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

func feed(d *Detector, snaps ...printer.Snapshot) []Kind {
	var out []Kind
	for _, s := range snaps {
		out = append(out, kinds(d.Handle(s))...)
	}
	return out
}

func eq(a, b []Kind) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDetectorPrintLifecycle(t *testing.T) {
	cases := []struct {
		name  string
		snaps []string
		want  []Kind
	}{
		{"start and finish", []string{"IDLE", "PREPARE", "RUNNING", "RUNNING", "FINISH"}, []Kind{KindPrintStarted, KindPrintFinished}},
		{"failed", []string{"IDLE", "RUNNING", "FAILED"}, []Kind{KindPrintStarted, KindPrintFailed}},
		{"pause and resume", []string{"IDLE", "RUNNING", "PAUSE", "RUNNING", "FINISH"}, []Kind{KindPrintStarted, KindPrintPaused, KindPrintFinished}},
		{"stopped to idle", []string{"IDLE", "RUNNING", "IDLE"}, []Kind{KindPrintStarted, KindPrintFailed}},
		{"finish then idle is quiet", []string{"RUNNING", "FINISH", "IDLE"}, []Kind{KindPrintFinished}},
		{"next print after finish", []string{"FINISH", "RUNNING", "FINISH"}, []Kind{KindPrintStarted, KindPrintFinished}},
		{"nothing", []string{"IDLE", "IDLE"}, nil},
	}
	for _, c := range cases {
		d := NewDetector(nil)
		var snaps []printer.Snapshot
		for _, g := range c.snaps {
			snaps = append(snaps, snap(g))
		}
		if got := feed(d, snaps...); !eq(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDetectorFirstReportAfterConnectIsOnlyABaseline(t *testing.T) {
	d := NewDetector(nil)
	// Bridge restarts while a print is running: no "started", and the finish still arrives.
	if got := feed(d, snap("RUNNING"), snap("RUNNING"), snap("FINISH")); !eq(got, []Kind{KindPrintFinished}) {
		t.Fatalf("got %v", got)
	}
	// Reconnect mid print, and the printer finished while disconnected: no event for a state we never saw change.
	d = NewDetector(nil)
	feed(d, snap("RUNNING"))
	down := printer.Snapshot{Connected: false, State: map[string]any{}}
	noBase := printer.Snapshot{Connected: true, Baseline: false, State: map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}}
	if got := feed(d, down, noBase, snap("FINISH")); got != nil {
		t.Fatalf("reconnect produced %v", got)
	}
}

func TestDetectorHMSSeverities(t *testing.T) {
	text := func(_ hms.Kind, _, lang string) string {
		if lang == "en" {
			return "The filament in AMS1 Slot1 has run out."
		}
		return ""
	}
	cases := []struct {
		name string
		code float64
		want []Kind
	}{
		{"fatal", 0x00010001, []Kind{KindHMSError}},
		{"serious", 0x00020001, []Kind{KindHMSError}},
		{"common", 0x00030001, []Kind{KindHMSWarning}},
		{"info", 0x00040001, nil},
	}
	for _, c := range cases {
		d := NewDetector(func(hms.Kind, string, string) string { return "" })
		got := feed(d, snap("RUNNING"), snap("RUNNING", hmsList(c.code)), snap("RUNNING", hmsList(c.code)))
		if !eq(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	d := NewDetector(text)
	evs := d.Handle(snap("RUNNING"))
	evs = d.Handle(snap("RUNNING", hmsList(0x00020001)))
	if len(evs) != 1 || evs[0].Kind != KindFilamentRunout || evs[0].Text == "" {
		t.Fatalf("runout = %+v", evs)
	}
}

func TestDetectorHMSAlreadyActiveAtBaselineAndReappearing(t *testing.T) {
	d := NewDetector(nil)
	withErr := snap("RUNNING", hmsList(0x00020001))
	if got := feed(d, withErr, withErr); got != nil {
		t.Fatalf("pre-existing error alerted: %v", got)
	}
	// Cleared and back: a new edge (the service dedupe then keeps it from spamming).
	if got := feed(d, snap("RUNNING"), withErr); !eq(got, []Kind{KindHMSError}) {
		t.Fatalf("got %v", got)
	}
}

func TestDetectorPrintErrorCountsAsSerious(t *testing.T) {
	d := NewDetector(nil)
	got := feed(d, snap("RUNNING"), snap("RUNNING", map[string]any{"print_error": float64(0x0500C011)}))
	if !eq(got, []Kind{KindHMSError}) {
		t.Fatalf("got %v", got)
	}
}

func TestDetectorFlappingErrorIsDedupedByService(t *testing.T) {
	r := newRig(t, 200)
	d := NewDetector(nil)
	d.Handle(snap("RUNNING"))
	for i := 0; i < 4; i++ {
		for _, ev := range d.Handle(snap("RUNNING", hmsList(0x00020001))) {
			r.svc.Emit(context.Background(), ev)
		}
		d.Handle(snap("RUNNING"))
	}
	if n := len(r.srv.all()); n != 1 {
		t.Fatalf("flapping error sent %d messages, want 1", n)
	}
}

type recordingSvc struct{ got chan Event }

func (r recordingSvc) Emit(_ context.Context, e Event) { r.got <- e }

type chanSource struct{ ch chan printer.Snapshot }

func (c chanSource) Subscribe() (<-chan printer.Snapshot, func()) { return c.ch, func() {} }

func TestRunDeliversEventsFromTheFeed(t *testing.T) {
	src := chanSource{ch: make(chan printer.Snapshot, 8)}
	svc := recordingSvc{got: make(chan Event, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go NewDetector(nil).Run(ctx, src, svc)
	src.ch <- snap("RUNNING")
	src.ch <- snap("FINISH")
	select {
	case ev := <-svc.got:
		if ev.Kind != KindPrintFinished || ev.Job != "benchy" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
}

func TestEnqueueLogsWhenTheQueueIsFull(t *testing.T) {
	var logs bytes.Buffer
	d := NewDetector(nil)
	d.Log = slog.New(slog.NewTextHandler(&logs, nil))
	q := make(chan Event, 1)
	d.enqueue(q, Event{Kind: KindPrintFinished, Job: "secretjob"})
	d.enqueue(q, Event{Kind: KindPrintFailed, Job: "secretjob"})
	if len(q) != 1 || !strings.Contains(logs.String(), "queue full") || strings.Contains(logs.String(), "secretjob") {
		t.Fatalf("logs = %q", logs.String())
	}
}
