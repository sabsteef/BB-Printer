package liveactivity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"bbprinter/internal/apns"
	"bbprinter/internal/printer"
)

const (
	// routineInterval is the minimum time between routine (progress or layer) updates, an APNs budget.
	routineInterval = time.Minute
	// dismissAfter keeps the finished activity on the lock screen this long.
	dismissAfter = 15 * time.Minute
	// tickInterval lets a throttled update go out even when no new report arrives.
	tickInterval = 30 * time.Second
	// sweepInterval is how often tokens of revoked devices are dropped.
	sweepInterval = 5 * time.Minute

	// maxParallel bounds concurrent APNs requests; cycleDeadline bounds one whole push cycle.
	maxParallel          = 4
	defaultCycleDeadline = 20 * time.Second
	// maxNameRunes caps names in attributes and alerts so a payload stays far below APNs' 4 KB limit.
	maxNameRunes = 64
	// envGrace is the time after a settings change in which BadDeviceToken may just mean the
	// environment (sandbox or production) was switched; tokens then need two strikes to be dropped.
	envGrace = 10 * time.Minute

	// StatusEnvMismatch is reported when every push right after a settings change got BadDeviceToken.
	StatusEnvMismatch = "environment_mismatch_suspected"

	priorityRoutine   = 5
	priorityImmediate = 10

	attributesType = "PrintActivityAttributes"
)

// StateSource is the printer state feed. *printer.Store implements it.
type StateSource interface {
	Snapshot() printer.Snapshot
	Subscribe() (<-chan printer.Snapshot, func())
}

// Config wires a Tracker.
type Config struct {
	Store *Store
	// Sender returns the active APNs client, or nil while APNs is not configured.
	Sender func() apns.Sender
	// PrinterName names the printer in the activity attributes.
	PrinterName func() string
	// DeviceActive reports whether a device still exists and is not revoked. An error keeps the
	// device's tokens but skips pushing to it.
	DeviceActive func(id string) (bool, error)
	// SettingsChangedAt returns when the APNs settings last changed (zero if unknown).
	SettingsChangedAt func() time.Time
	// CycleDeadline bounds one push cycle; zero means 20 s.
	CycleDeadline time.Duration
	Log           *slog.Logger
	Now           func() time.Time
}

// Tracker watches printer state and pushes Live Activity start, update and end events.
type Tracker struct {
	cfg Config

	mu        sync.Mutex
	running   bool // a print is in progress as far as the bridge knows
	last      ContentState
	lastPush  time.Time
	pushed    map[string]bool // tokens that already got the current print's state
	lastSweep time.Time

	pending    []job
	sender     apns.Sender
	strikes    map[string]int // BadDeviceToken answers per token inside the grace window
	mismatch   bool
	mismatchAt time.Time
}

// job is one planned push; planning happens under the lock, sending does not.
type job struct {
	target Target
	push   apns.Push
}

// NewTracker builds a tracker; missing optional fields get safe defaults.
func NewTracker(c Config) *Tracker {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.CycleDeadline == 0 {
		c.CycleDeadline = defaultCycleDeadline
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	if c.PrinterName == nil {
		c.PrinterName = func() string { return "Printer" }
	}
	return &Tracker{cfg: c, pushed: map[string]bool{}, strikes: map[string]int{}}
}

// Run feeds snapshots from src into Handle until ctx ends.
func (t *Tracker) Run(ctx context.Context, src StateSource) {
	updates, cancel := src.Subscribe()
	defer cancel()
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-updates:
			if !ok {
				return
			}
			t.Handle(ctx, snap)
		case <-tick.C:
			t.Handle(ctx, src.Snapshot())
		}
	}
}

// Handle processes one snapshot. Snapshots from before the first full report are ignored: their
// state may be stale. Planning runs under the lock; the network calls do not.
func (t *Tracker) Handle(ctx context.Context, snap printer.Snapshot) {
	t.mu.Lock()
	now := t.cfg.Now()
	t.sweep(now)
	if snap.Connected && snap.Baseline {
		obs := observe(snap.State, now)
		switch {
		case obs.phase == phaseActive && !t.running:
			t.begin(obs, now)
		case obs.phase == phaseActive:
			t.update(obs, now)
		case t.running:
			t.finish(obs, now)
		}
	}
	jobs, sender := t.pending, t.sender
	t.pending, t.sender = nil, nil
	t.mu.Unlock()
	t.dispatch(ctx, sender, jobs)
}

// Status reports a suspected problem with the APNs settings, or "".
func (t *Tracker) Status() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mismatch && t.cfg.SettingsChangedAt != nil && t.mismatchAt.After(t.cfg.SettingsChangedAt()) {
		return StatusEnvMismatch
	}
	return ""
}

func (t *Tracker) begin(obs observation, now time.Time) {
	t.running, t.last, t.lastPush = true, obs.cs, now
	t.pushed = map[string]bool{}
	sender := t.cfg.Sender()
	if sender == nil {
		return
	}
	for _, tg := range t.cfg.Store.StartTargets() {
		if !t.deviceOK(tg.DeviceID) {
			continue
		}
		name, jobName := truncRunes(t.cfg.PrinterName()), truncRunes(obs.job)
		aps := map[string]any{
			"timestamp":       now.Unix(),
			"event":           "start",
			"content-state":   obs.cs,
			"attributes-type": attributesType,
			"attributes":      Attributes{PrinterName: name, JobName: jobName},
			"alert":           map[string]string{"title": name, "body": jobName},
		}
		t.queue(sender, tg, aps, priorityImmediate, now.Add(time.Hour))
	}
	// Devices that already hold an update token get their first update below on the next report.
	if len(t.cfg.Store.UpdateTargets()) > 0 {
		t.pushUpdates(sender, obs, now, true)
	}
}

func (t *Tracker) update(obs observation, now time.Time) {
	immediate := obs.cs.State != t.last.State || obs.cs.HMSSeverity != t.last.HMSSeverity
	routine := !routineEqual(obs.cs, t.last) && now.Sub(t.lastPush) >= routineInterval
	fresh := t.hasFreshToken()
	if !immediate && !routine && !fresh {
		return
	}
	sender := t.cfg.Sender()
	if sender == nil {
		return
	}
	t.pushUpdates(sender, obs, now, immediate)
	if immediate || routine {
		t.last, t.lastPush = obs.cs, now
	}
}

func (t *Tracker) finish(obs observation, now time.Time) {
	end := obs.cs
	if obs.phase == phaseIdle { // stopped without a finish report
		end.State, end.Stage = StateFailed, stageText[StateFailed]
	}
	t.running = false
	sender := t.cfg.Sender()
	if sender == nil {
		return
	}
	for _, tg := range t.cfg.Store.UpdateTargets() {
		if !t.deviceOK(tg.DeviceID) {
			continue
		}
		aps := map[string]any{
			"timestamp":      now.Unix(),
			"event":          "end",
			"content-state":  end,
			"dismissal-date": now.Add(dismissAfter).Unix(),
		}
		t.queue(sender, tg, aps, priorityImmediate, now.Add(time.Hour))
		// The activity is over; its token is dead whatever APNs answered.
		if err := t.cfg.Store.DeleteUpdate(tg.DeviceID, tg.ActivityID); err != nil {
			t.cfg.Log.Warn("drop live activity token failed", "err", err)
		}
	}
	t.pushed = map[string]bool{}
}

func (t *Tracker) pushUpdates(sender apns.Sender, obs observation, now time.Time, immediate bool) {
	prio, ttl := priorityRoutine, 5*time.Minute
	if immediate {
		prio, ttl = priorityImmediate, time.Hour
	}
	for _, tg := range t.cfg.Store.UpdateTargets() {
		if !t.deviceOK(tg.DeviceID) {
			continue
		}
		aps := map[string]any{"timestamp": now.Unix(), "event": "update", "content-state": obs.cs}
		t.queue(sender, tg, aps, prio, now.Add(ttl))
	}
}

// hasFreshToken reports an update token that has not received this print's state yet.
func (t *Tracker) hasFreshToken() bool {
	for _, tg := range t.cfg.Store.UpdateTargets() {
		if !t.pushed[tg.Token] {
			return true
		}
	}
	return false
}

// queue plans one push; it is sent after the lock is released.
func (t *Tracker) queue(sender apns.Sender, tg Target, aps map[string]any, prio int, expires time.Time) {
	body, err := json.Marshal(map[string]any{"aps": aps})
	if err != nil {
		t.cfg.Log.Error("encode live activity push failed", "err", err)
		return
	}
	t.pushed[tg.Token] = true
	t.sender = sender
	t.pending = append(t.pending, job{target: tg, push: apns.Push{Token: tg.Token, Payload: body, Priority: prio, Expiration: expires.Unix()}})
}

// dispatch sends jobs with bounded parallelism under one deadline, then settles the results.
func (t *Tracker) dispatch(ctx context.Context, sender apns.Sender, jobs []job) {
	if len(jobs) == 0 || sender == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, t.cfg.CycleDeadline)
	defer cancel()
	errs := make([]error, len(jobs))
	sem := make(chan struct{}, maxParallel)
	var wg sync.WaitGroup
	for i := range jobs {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			errs[i] = sender.Send(ctx, jobs[i].push)
		}()
	}
	wg.Wait()
	t.settle(jobs, errs)
}

// settle handles the outcome of a cycle: logs failures and drops rejected tokens. A BadDeviceToken
// right after a settings change may only mean the environment was switched, so such tokens are
// marked first and dropped on the second failure.
func (t *Tracker) settle(jobs []job, errs []error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.cfg.Now()
	inGrace := t.cfg.SettingsChangedAt != nil && !t.cfg.SettingsChangedAt().IsZero() &&
		now.Sub(t.cfg.SettingsChangedAt()) < envGrace
	allBad := true
	for i, err := range errs {
		tok := jobs[i].target.Token
		if err == nil {
			delete(t.strikes, tok)
			t.mismatch, allBad = false, false
			continue
		}
		if !isBadDeviceToken(err) {
			allBad = false
		}
		switch {
		case apns.IsInvalidToken(err):
			if isBadDeviceToken(err) && inGrace {
				t.strikes[tok]++
				if t.strikes[tok] < 2 {
					continue
				}
			}
			t.cfg.Log.Info("apns rejected a live activity token; dropping it", "device", jobs[i].target.DeviceID)
			delete(t.strikes, tok)
			if rerr := t.cfg.Store.RemoveToken(tok); rerr != nil {
				t.cfg.Log.Warn("drop live activity token failed", "err", rerr)
			}
		default:
			// The error carries no token: apns strips the request URL.
			t.cfg.Log.Warn("live activity push failed", "device", jobs[i].target.DeviceID, "err", err)
		}
	}
	if allBad && inGrace {
		t.mismatch, t.mismatchAt = true, now
	}
}

func isBadDeviceToken(err error) bool {
	var rej *apns.Error
	return errors.As(err, &rej) && rej.Reason == "BadDeviceToken"
}

// truncRunes cuts s to maxNameRunes runes.
func truncRunes(s string) string {
	if r := []rune(s); len(r) > maxNameRunes {
		return string(r[:maxNameRunes])
	}
	return s
}

// deviceOK drops the tokens of a revoked device and reports whether pushing to it is allowed.
func (t *Tracker) deviceOK(id string) bool {
	if t.cfg.DeviceActive == nil {
		return true
	}
	active, err := t.cfg.DeviceActive(id)
	if err != nil {
		return false
	}
	if !active {
		if derr := t.cfg.Store.DeleteDevice(id); derr != nil {
			t.cfg.Log.Warn("drop revoked device tokens failed", "err", derr)
		}
	}
	return active
}

// sweep removes tokens of revoked devices now and then, so a revoke done offline is honoured too.
func (t *Tracker) sweep(now time.Time) {
	if now.Sub(t.lastSweep) < sweepInterval {
		return
	}
	t.lastSweep = now
	for _, id := range t.cfg.Store.DeviceIDs() {
		t.deviceOK(id)
	}
}
