package liveactivity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"bbprinter/internal/apns"
	"bbprinter/internal/printer"
)

type sent struct {
	apns.Push
	aps map[string]any
}

type fakeSender struct {
	mu   sync.Mutex
	got  []sent
	errs map[string]error // by token

	hook     func(ctx context.Context, p apns.Push) // runs before recording, outside the lock
	inflight int
	maxSeen  int
}

func (f *fakeSender) Send(ctx context.Context, p apns.Push) error {
	f.mu.Lock()
	f.inflight++
	f.maxSeen = max(f.maxSeen, f.inflight)
	hook := f.hook
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.inflight--; f.mu.Unlock() }()
	if hook != nil {
		hook(ctx, p)
	}
	var body struct {
		APS map[string]any `json:"aps"`
	}
	if err := json.Unmarshal(p.Payload, &body); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, sent{Push: p, aps: body.APS})
	return f.errs[p.Token]
}

func (f *fakeSender) take() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.got
	f.got = nil
	return out
}

type rig struct {
	t       *testing.T
	tr      *Tracker
	store   *Store
	sender  *fakeSender
	now     time.Time
	active  map[string]bool
	logs    *strings.Builder
	noSend  bool
	devErr  error
	changed time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	store, err := OpenStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, store: store, sender: &fakeSender{}, now: time.Unix(1_800_000_000, 0),
		active: map[string]bool{"dev1": true, "dev2": true}, logs: &strings.Builder{}}
	r.tr = NewTracker(Config{
		Store: store,
		Sender: func() apns.Sender {
			if r.noSend {
				return nil
			}
			return r.sender
		},
		PrinterName:       func() string { return "H2D" },
		DeviceActive:      func(id string) (bool, error) { return r.active[id], r.devErr },
		SettingsChangedAt: func() time.Time { return r.changed },
		CycleDeadline:     200 * time.Millisecond,
		Log:               slog.New(slog.NewTextHandler(r.logs, nil)),
		Now:               func() time.Time { return r.now },
	})
	return r
}

func snapshot(gcode string, pct, remaining, layer, total int, extra map[string]any) printer.Snapshot {
	pr := map[string]any{
		"gcode_state": gcode, "mc_percent": float64(pct), "mc_remaining_time": float64(remaining),
		"layer_num": float64(layer), "total_layer_num": float64(total), "subtask_name": "benchy",
	}
	for k, v := range extra {
		pr[k] = v
	}
	return printer.Snapshot{Connected: true, Baseline: true, State: map[string]any{"print": pr}}
}

func (r *rig) handle(s printer.Snapshot) { r.tr.Handle(context.Background(), s) }

func (r *rig) advance(d time.Duration) { r.now = r.now.Add(d) }

func contentOf(t *testing.T, s sent) map[string]any {
	t.Helper()
	cs, ok := s.aps["content-state"].(map[string]any)
	if !ok {
		t.Fatalf("no content-state in %v", s.aps)
	}
	return cs
}

func TestPrintStartPushesToStartTokenWithAttributes(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	r.handle(snapshot("RUNNING", 3, 120, 4, 200, nil))

	got := r.sender.take()
	if len(got) != 1 {
		t.Fatalf("pushes: %d", len(got))
	}
	p := got[0]
	if p.Token != tok("a") || p.Priority != 10 {
		t.Fatalf("token/priority %s %d", p.Token, p.Priority)
	}
	if p.aps["event"] != "start" || p.aps["attributes-type"] != "PrintActivityAttributes" {
		t.Fatalf("aps %v", p.aps)
	}
	if int64(p.aps["timestamp"].(float64)) != r.now.Unix() {
		t.Fatalf("timestamp %v", p.aps["timestamp"])
	}
	attrs := p.aps["attributes"].(map[string]any)
	if attrs["printer_name"] != "H2D" || attrs["job_name"] != "benchy" {
		t.Fatalf("attributes %v", attrs)
	}
	if _, ok := p.aps["alert"]; !ok {
		t.Fatal("push-to-start needs an alert")
	}
	cs := contentOf(t, p)
	if cs["state"] != "printing" || cs["progress"].(float64) != 3 || cs["remaining_min"].(float64) != 120 ||
		cs["layer"].(float64) != 4 || cs["total_layers"].(float64) != 200 || cs["hms_severity"] != "none" {
		t.Fatalf("content-state %v", cs)
	}
	if int64(cs["ends_at"].(float64)) != r.now.Add(120*time.Minute).Unix() {
		t.Fatalf("ends_at %v", cs["ends_at"])
	}
	if _, ok := p.aps["dismissal-date"]; ok {
		t.Fatal("start must not carry dismissal-date")
	}

	// A second report of the same print does not start again.
	r.advance(2 * time.Minute)
	r.handle(snapshot("RUNNING", 4, 118, 5, 200, nil))
	if got := r.sender.take(); len(got) != 0 {
		t.Fatalf("start repeated: %v", got)
	}
}

func TestDeviceWithUpdateTokenGetsNoStart(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	got := r.sender.take()
	if len(got) != 1 || got[0].aps["event"] != "update" || got[0].Token != tok("b") {
		t.Fatalf("pushes %+v", got)
	}
}

func TestRoutineUpdatesAreThrottledToOncePerMinute(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	r.sender.take()

	r.advance(20 * time.Second)
	r.handle(snapshot("RUNNING", 2, 99, 2, 10, nil))
	r.advance(20 * time.Second)
	r.handle(snapshot("RUNNING", 2, 99, 3, 10, nil))
	if got := r.sender.take(); len(got) != 0 {
		t.Fatalf("throttled updates sent: %d", len(got))
	}

	r.advance(25 * time.Second)
	r.handle(snapshot("RUNNING", 3, 98, 4, 10, nil))
	got := r.sender.take()
	if len(got) != 1 || got[0].Priority != 5 || got[0].aps["event"] != "update" {
		t.Fatalf("after a minute: %+v", got)
	}
	// Unchanged progress sends nothing even after the interval.
	r.advance(2 * time.Minute)
	r.handle(snapshot("RUNNING", 3, 98, 4, 10, nil))
	if got := r.sender.take(); len(got) != 0 {
		t.Fatalf("unchanged state pushed: %d", len(got))
	}
}

func TestStateAndHMSChangesPushImmediately(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.handle(snapshot("RUNNING", 10, 50, 5, 10, nil))
	r.sender.take()

	r.advance(time.Second)
	r.handle(snapshot("PAUSE", 10, 50, 5, 10, nil))
	got := r.sender.take()
	if len(got) != 1 || got[0].Priority != 10 || contentOf(t, got[0])["state"] != "paused" {
		t.Fatalf("pause: %+v", got)
	}

	// A serious HMS entry (code 0x00020001 -> severity 2) while paused flips to error at once.
	hmsEntry := []any{map[string]any{"attr": float64(0x07000100), "code": float64(0x00020001)}}
	r.advance(time.Second)
	r.handle(snapshot("PAUSE", 10, 50, 5, 10, map[string]any{"hms": hmsEntry}))
	got = r.sender.take()
	if len(got) != 1 || got[0].Priority != 10 {
		t.Fatalf("hms: %+v", got)
	}
	cs := contentOf(t, got[0])
	if cs["state"] != "error" || cs["hms_severity"] != "error" {
		t.Fatalf("content %v", cs)
	}

	// A common-severity entry is a warning.
	warn := []any{map[string]any{"attr": float64(0x05000100), "code": float64(0x00030001)}}
	r.advance(time.Second)
	r.handle(snapshot("RUNNING", 10, 50, 5, 10, map[string]any{"hms": warn}))
	got = r.sender.take()
	if len(got) != 1 || contentOf(t, got[0])["hms_severity"] != "warning" {
		t.Fatalf("warning: %+v", got)
	}
}

func TestFinishEndsActivityWithDismissalAndDropsToken(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.handle(snapshot("RUNNING", 99, 1, 9, 10, nil))
	r.sender.take()

	r.advance(time.Minute)
	r.handle(snapshot("FINISH", 100, 0, 10, 10, nil))
	got := r.sender.take()
	if len(got) != 1 {
		t.Fatalf("end pushes: %d", len(got))
	}
	e := got[0]
	if e.aps["event"] != "end" || e.Priority != 10 {
		t.Fatalf("aps %v", e.aps)
	}
	if int64(e.aps["dismissal-date"].(float64)) != r.now.Add(15*time.Minute).Unix() {
		t.Fatalf("dismissal-date %v", e.aps["dismissal-date"])
	}
	cs := contentOf(t, e)
	if cs["state"] != "finished" || cs["progress"].(float64) != 100 || cs["remaining_min"].(float64) != 0 {
		t.Fatalf("content %v", cs)
	}
	if len(r.store.UpdateTargets()) != 0 {
		t.Fatal("update token must be dropped after end")
	}
	// FINISH repeated does not end again.
	r.advance(time.Minute)
	r.handle(snapshot("FINISH", 100, 0, 10, 10, nil))
	if len(r.sender.take()) != 0 {
		t.Fatal("end repeated")
	}
}

func TestFailedAndStoppedEnd(t *testing.T) {
	for _, gcode := range []string{"FAILED", "IDLE"} {
		r := newRig(t)
		_ = r.store.SetUpdate("dev1", "act", tok("b"))
		r.handle(snapshot("RUNNING", 40, 30, 4, 10, nil))
		r.sender.take()
		r.advance(time.Minute)
		r.handle(snapshot(gcode, 40, 30, 4, 10, nil))
		got := r.sender.take()
		if len(got) != 1 || got[0].aps["event"] != "end" || contentOf(t, got[0])["state"] != "failed" {
			t.Fatalf("%s: %+v", gcode, got)
		}
	}
}

func TestInvalidTokenIsDropped(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	_ = r.store.SetUpdate("dev2", "act", tok("c"))
	r.sender.errs = map[string]error{tok("b"): &apns.Error{Status: http.StatusGone, Reason: "Unregistered"}}
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	got := r.store.UpdateTargets()
	if len(got) != 1 || got[0].DeviceID != "dev2" {
		t.Fatalf("targets after 410: %+v", got)
	}
}

func TestTransientFailureKeepsTokenAndNeverLogsIt(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.sender.errs = map[string]error{tok("b"): &apns.Error{Status: 503, Reason: "ServiceUnavailable"}}
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	if len(r.store.UpdateTargets()) != 1 {
		t.Fatal("token dropped on a transient error")
	}
	if strings.Contains(r.logs.String(), tok("b")) {
		t.Fatal("device token logged")
	}
	if !strings.Contains(r.logs.String(), "push failed") {
		t.Fatalf("failure not logged: %q", r.logs.String())
	}
	r.sender.errs = map[string]error{tok("b"): errors.New("boom")}
	r.advance(2 * time.Minute)
	r.handle(snapshot("RUNNING", 5, 90, 2, 10, nil))
}

func TestRevokedDeviceTokensAreDroppedNotPushed(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	_ = r.store.SetUpdate("dev2", "act", tok("b"))
	r.active["dev2"] = false
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	got := r.sender.take()
	for _, g := range got {
		if g.Token == tok("b") {
			t.Fatal("pushed to a revoked device")
		}
	}
	if ids := r.store.DeviceIDs(); len(ids) != 1 || ids[0] != "dev1" {
		t.Fatalf("revoked device tokens kept: %v", ids)
	}
}

func TestDeviceLookupErrorSkipsPushButKeepsTokens(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	r.devErr = errors.New("store unavailable")
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	if len(r.sender.take()) != 0 || len(r.store.DeviceIDs()) != 1 {
		t.Fatal("lookup error must skip pushing and keep tokens")
	}
}

func TestSweepDropsOfflineRevokedDevicesWhileIdle(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	r.active["dev1"] = false
	r.handle(snapshot("IDLE", 0, 0, 0, 0, nil))
	if len(r.store.DeviceIDs()) != 0 {
		t.Fatal("sweep did not drop the revoked device")
	}
}

func TestStaleOrDisconnectedSnapshotsAreIgnored(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	s := snapshot("RUNNING", 1, 100, 1, 10, nil)
	s.Baseline = false
	r.handle(s)
	s = snapshot("RUNNING", 1, 100, 1, 10, nil)
	s.Connected = false
	r.handle(s)
	if len(r.sender.take()) != 0 {
		t.Fatal("pushed from stale state")
	}
}

func TestUnconfiguredAPNsSendsNothingAndKeepsTracking(t *testing.T) {
	r := newRig(t)
	r.noSend = true
	_ = r.store.SetStart("dev1", tok("a"))
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	r.advance(2 * time.Minute)
	r.handle(snapshot("RUNNING", 5, 90, 2, 10, nil))
	r.handle(snapshot("FINISH", 100, 0, 10, 10, nil))
	if len(r.sender.take()) != 0 {
		t.Fatal("pushed without APNs settings")
	}
}

func TestNewUpdateTokenGetsStateWithoutWaitingForThrottle(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	r.handle(snapshot("RUNNING", 5, 100, 2, 10, nil))
	r.sender.take()
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.advance(5 * time.Second)
	r.handle(snapshot("RUNNING", 5, 100, 2, 10, nil))
	got := r.sender.take()
	if len(got) != 1 || got[0].Token != tok("b") || got[0].Priority != 5 {
		t.Fatalf("fresh token push: %+v", got)
	}
	r.advance(5 * time.Second)
	r.handle(snapshot("RUNNING", 5, 100, 2, 10, nil))
	if len(r.sender.take()) != 0 {
		t.Fatal("fresh-token push repeated")
	}
}

func TestPreparingAndPrintErrorMapping(t *testing.T) {
	obs := observe(snapshot("PREPARE", 0, 0, 0, 0, nil).State, time.Unix(100, 0))
	if obs.phase != phaseActive || obs.cs.State != StatePreparing || obs.cs.Stage != "Voorbereiden" {
		t.Fatalf("prepare: %+v", obs)
	}
	obs = observe(snapshot("RUNNING", 150, -3, -1, 5, map[string]any{"print_error": float64(0x0500C011)}).State, time.Unix(100, 0))
	if obs.cs.Progress != 100 || obs.cs.RemainingMin != 0 || obs.cs.Layer != 0 || obs.cs.HMSSeverity != "error" {
		t.Fatalf("clamping/print_error: %+v", obs.cs)
	}
	if observe(map[string]any{}, time.Unix(1, 0)).phase != phaseIdle {
		t.Fatal("empty state must be idle")
	}
}

func TestActiveNozzle(t *testing.T) {
	dev := func(state float64) map[string]any {
		return map[string]any{"device": map[string]any{"extruder": map[string]any{"state": state}}}
	}
	cases := []struct {
		state float64
		want  string
	}{{0x00, "right"}, {0x10, "left"}, {0x20, ""}}
	for _, c := range cases {
		if got := activeNozzle(dev(c.state)); got != c.want {
			t.Errorf("state %#x: %q, want %q", int(c.state), got, c.want)
		}
	}
	if activeNozzle(map[string]any{}) != "" {
		t.Fatal("missing device info must give no nozzle")
	}
	if intOf("12") != 12 || intOf(7) != 7 || intOf(nil) != 0 {
		t.Fatal("intOf")
	}
}

func TestRunConsumesSnapshotsUntilCancelled(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	st := printer.NewStore()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.tr.Run(ctx, st); close(done) }()

	report := map[string]any{"print": map[string]any{
		"msg": float64(0), "gcode_state": "RUNNING", "mc_percent": float64(1),
		"subtask_name": "x", "mc_remaining_time": float64(10), "layer_num": float64(1), "total_layer_num": float64(9),
	}}
	deadline := time.After(3 * time.Second)
	for len(r.sender.peek()) == 0 {
		// Re-publish until Run has subscribed; the store drops what no listener saw.
		st.SetConnected(true)
		st.ApplyReport(report, time.Now())
		select {
		case <-deadline:
			t.Fatal("no push from Run")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	<-done
}

func (f *fakeSender) peek() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.got...)
}

func TestSendingHappensOutsideTheLockInBoundedParallel(t *testing.T) {
	r := newRig(t)
	for i := 0; i < 8; i++ {
		_ = r.store.SetUpdate("dev1", string(rune('a'+i%4))+"x", tok("b"))
		_ = r.store.SetUpdate("dev2", string(rune('a'+i%4))+"x", tok("c"))
	}
	for i := 0; i < 3; i++ { // 8 distinct tokens over two devices
		_ = r.store.SetUpdate("dev1", string(rune('m'+i)), tok(string(rune('d'+i))))
	}
	started := make(chan struct{}, 32)
	release := make(chan struct{})
	r.sender.hook = func(ctx context.Context, _ apns.Push) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	done := make(chan struct{})
	go func() { r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil)); close(done) }()
	<-started
	statusDone := make(chan struct{})
	go func() { _ = r.tr.Status(); close(statusDone) }()
	select {
	case <-statusDone: // lock is free while sends are in flight
	case <-time.After(2 * time.Second):
		t.Fatal("tracker lock held during network calls")
	}
	close(release)
	<-done
	if r.sender.maxSeen > maxParallel || r.sender.maxSeen < 2 {
		t.Fatalf("parallelism %d, want 2..%d", r.sender.maxSeen, maxParallel)
	}
}

func TestCycleDeadlineBoundsASlowSender(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.sender.hook = func(ctx context.Context, _ apns.Push) { <-ctx.Done() }
	start := time.Now()
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("cycle took %v", d)
	}
}

func TestLongNamesAreTruncatedAndPayloadStaysSmall(t *testing.T) {
	r := newRig(t)
	_ = r.store.SetStart("dev1", tok("a"))
	long := strings.Repeat("\u00e9", 5000)
	r.tr.cfg.PrinterName = func() string { return long }
	snap := snapshot("RUNNING", 1, 100, 1, 10, map[string]any{"subtask_name": long})
	r.handle(snap)
	got := r.sender.take()
	if len(got) != 1 {
		t.Fatalf("pushes %d", len(got))
	}
	if len(got[0].Payload) >= 4096 {
		t.Fatalf("payload %d bytes", len(got[0].Payload))
	}
	attrs := got[0].aps["attributes"].(map[string]any)
	alert := got[0].aps["alert"].(map[string]any)
	for _, v := range []string{attrs["printer_name"].(string), attrs["job_name"].(string), alert["title"].(string), alert["body"].(string)} {
		if n := len([]rune(v)); n != 64 {
			t.Fatalf("name has %d runes, want 64", n)
		}
	}
}

func badToken() error { return &apns.Error{Status: 400, Reason: "BadDeviceToken"} }

func TestBadDeviceTokenAfterSettingsChangeNeedsTwoStrikes(t *testing.T) {
	r := newRig(t)
	r.changed = r.now.Add(-time.Minute)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	_ = r.store.SetUpdate("dev2", "act", tok("c"))
	r.sender.errs = map[string]error{tok("b"): badToken(), tok("c"): badToken()}

	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	if len(r.store.UpdateTargets()) != 2 {
		t.Fatal("tokens deleted on the first BadDeviceToken burst after a settings change")
	}
	if r.tr.Status() != StatusEnvMismatch {
		t.Fatalf("status %q, want %q", r.tr.Status(), StatusEnvMismatch)
	}

	r.advance(time.Second)
	r.handle(snapshot("PAUSE", 1, 100, 1, 10, nil)) // immediate push, second failure
	if len(r.store.UpdateTargets()) != 0 {
		t.Fatal("tokens must be dropped after the second failure")
	}

	// Saving settings again clears the suspicion.
	r.changed = r.now.Add(time.Second)
	if r.tr.Status() != "" {
		t.Fatalf("status %q after a settings change", r.tr.Status())
	}
}

func TestBadDeviceTokenOutsideGraceDropsAtOnce(t *testing.T) {
	r := newRig(t)
	r.changed = r.now.Add(-time.Hour)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.sender.errs = map[string]error{tok("b"): badToken()}
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	if len(r.store.UpdateTargets()) != 0 || r.tr.Status() != "" {
		t.Fatal("stale BadDeviceToken must drop the token without a mismatch warning")
	}
}

func TestSuccessfulPushClearsMismatchAndStrikes(t *testing.T) {
	r := newRig(t)
	r.changed = r.now.Add(-time.Minute)
	_ = r.store.SetUpdate("dev1", "act", tok("b"))
	r.sender.errs = map[string]error{tok("b"): badToken()}
	r.handle(snapshot("RUNNING", 1, 100, 1, 10, nil))
	r.sender.errs = nil
	r.advance(time.Second)
	r.handle(snapshot("PAUSE", 1, 100, 1, 10, nil))
	if r.tr.Status() != "" || len(r.store.UpdateTargets()) != 1 {
		t.Fatalf("status %q targets %d", r.tr.Status(), len(r.store.UpdateTargets()))
	}
}

func TestStatusWithoutSettingsClockIsEmpty(t *testing.T) {
	tr := NewTracker(Config{Store: func() *Store { s, _ := OpenStore(t.TempDir(), nil); return s }(), Sender: func() apns.Sender { return nil }})
	if tr.Status() != "" {
		t.Fatal("status must be empty")
	}
}
