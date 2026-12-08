package ntfy

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"bbprinter/internal/auth"
)

const (
	// cooldown is how long the same event is not sent again.
	cooldown = 10 * time.Minute
	// maxSnapshotBytes caps the camera frame attached to a message.
	maxSnapshotBytes = 2 << 20
	snapshotTimeout  = 5 * time.Second
	// pruneAbove is the dedupe map size at which expired keys are dropped.
	pruneAbove = 256
)

// Options configure a Service. Only DataDir is required.
type Options struct {
	DataDir string
	Log     *slog.Logger
	Now     func() time.Time
	Client  *Client
	// Snapshot returns one camera JPEG of at most maxSnapshotBytes+1 bytes; nil disables attachments.
	Snapshot func(ctx context.Context) ([]byte, error)
}

// Service owns the settings and sends events. It implements auth.Notifier.
type Service struct {
	store    *store
	client   *Client
	log      *slog.Logger
	now      func() time.Time
	snapshot func(ctx context.Context) ([]byte, error)

	putMu sync.Mutex // serialises Put's read-modify-write of the settings
	mu    sync.Mutex
	sent  map[string]time.Time
}

// NewService opens the settings; a corrupt file is set aside and never stops the bridge.
func NewService(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Client == nil {
		o.Client = NewClient()
	}
	return &Service{store: openStore(o.DataDir, o.Log, o.Now), client: o.Client, log: o.Log, now: o.Now,
		snapshot: o.Snapshot, sent: map[string]time.Time{}}
}

// Language returns the language of the message texts.
func (s *Service) Language() string { return s.store.get().Lang() }

// Enabled keeps the settings routes on.
func (s *Service) Enabled() bool { return true }

// Get returns the settings without the token; unconfigured gives the defaults.
func (s *Service) Get() View {
	cur := s.store.get()
	if !cur.Configured() && cur.Events == (Events{}) {
		cur.Events = DefaultEvents()
		cur.DefaultPriority = DefaultPriority
	}
	return cur.View()
}

// Put replaces the settings. A *ValidationError means the input was rejected.
func (s *Service) Put(in Input) (View, error) {
	s.putMu.Lock()
	defer s.putMu.Unlock()
	next, err := in.apply(s.store.get())
	if err != nil {
		return View{}, err
	}
	if err := s.store.put(next); err != nil {
		return View{}, err
	}
	return next.View(), nil
}

// Delete removes all settings, including the token.
func (s *Service) Delete() error { return s.store.clear() }

// Test sends a test message regardless of the event switches.
func (s *Service) Test(ctx context.Context) error {
	cfg := s.store.get()
	return s.client.Send(ctx, cfg, testMessage(cfg.DefaultPriority, cfg.Lang()))
}

// Emit sends e when ntfy is configured and the event is switched on. Other than print events, the same event is not sent twice within 10 minutes.
// Failures are logged and dropped: there are no retries.
func (s *Service) Emit(ctx context.Context, e Event) {
	cfg := s.store.get()
	if !cfg.Configured() || !cfg.Events.Enabled(e.Kind) {
		return
	}
	// Print events are edges of the printer state machine, which already sends each at most once;
	// a cooldown would swallow the "klaar" of a short reprint.
	if !e.isPrintEvent() && !s.claim(e.dedupeKey()) {
		return
	}
	prio := cfg.DefaultPriority
	if prio < 1 {
		prio = DefaultPriority
	}
	m := e.build(prio, cfg.Lang())
	if cfg.AttachSnapshotOnFinish && (e.Kind == KindPrintFinished || e.Kind == KindPrintFailed) {
		s.attach(ctx, &m)
	}
	if err := s.client.Send(ctx, cfg, m); err != nil {
		s.log.Warn("ntfy send failed", "event", string(e.Kind), "err", err)
	}
}

// attach adds the camera frame when one is available and small enough.
func (s *Service) attach(ctx context.Context, m *Message) {
	if s.snapshot == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	img, err := s.snapshot(ctx)
	if err != nil {
		s.log.Warn("ntfy snapshot unavailable", "err", err)
		return
	}
	if len(img) == 0 || len(img) > maxSnapshotBytes {
		return
	}
	m.Attachment, m.Filename = img, "snapshot.jpg"
}

// claim records the key and reports whether it was free; the claim is kept even if sending fails.
func (s *Service) claim(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if at, ok := s.sent[key]; ok && now.Sub(at) < cooldown {
		return false
	}
	if len(s.sent) >= pruneAbove {
		for k, at := range s.sent {
			if now.Sub(at) >= cooldown {
				delete(s.sent, k)
			}
		}
	}
	s.sent[key] = now
	return true
}

// Notify implements auth.Notifier. It returns at once; delivery runs in the background.
func (s *Service) Notify(ctx context.Context, e auth.Event) {
	var ev Event
	switch e.Kind {
	case auth.EventNewDevice:
		ev = Event{Kind: KindNewDevice, Job: e.DeviceName, Subject: e.DeviceID}
	case auth.EventLockout:
		ev = Event{Kind: KindLockout, LockedFor: e.LockedFor, Subject: e.User}
	default:
		return
	}
	go s.Emit(context.WithoutCancel(ctx), ev)
}
