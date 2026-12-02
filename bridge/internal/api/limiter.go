package api

import (
	"sync"
	"time"
)

// limits are the per-route rate limits, shared by the handlers of one server.
type limits struct {
	// commands covers POST /commands; safety actions are exempt.
	commands *limiter
	// printer covers PUT /printer, kept apart so command traffic cannot starve it and vice versa.
	printer *limiter
	// apns covers the APNs settings routes; tokens covers the Live Activity token routes.
	apns   *limiter
	tokens *keyedLimiter
	// ntfy covers the ntfy settings routes; ntfyTest the test message, which contacts the ntfy server.
	ntfy     *limiter
	ntfyTest *limiter
	// check covers POST /printer/check (it dials the printer); manage covers device and password routes.
	check  *limiter
	manage *limiter
}

func newLimits() limits {
	return limits{
		commands: newLimiter(5, time.Second),
		printer:  newLimiter(1, 5*time.Second),
		apns:     newLimiter(5, time.Minute),
		ntfy:     newLimiter(5, time.Minute),
		ntfyTest: newLimiter(1, 10*time.Second),
		check:    newLimiter(6, time.Minute),
		manage:   newLimiter(20, time.Minute),
		tokens:   &keyedLimiter{max: 30, window: time.Minute, byKey: map[string]*limiter{}},
	}
}

// limiter is a fixed-window counter: at most max events per window.
type limiter struct {
	mu          sync.Mutex
	max         int
	window      time.Duration
	windowStart time.Time
	count       int
	now         func() time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, now: time.Now}
}

func (l *limiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.windowStart) >= l.window {
		l.windowStart = now
		l.count = 0
	}
	if l.count >= l.max {
		return false
	}
	l.count++
	return true
}

// keyedLimiter gives every key (a device id) its own limiter, so one chatty device cannot starve the others.
// Keys come from authenticated devices only, which the device store caps.
type keyedLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	byKey  map[string]*limiter
}

func (k *keyedLimiter) allow(key string) bool {
	k.mu.Lock()
	l, ok := k.byKey[key]
	if !ok {
		l = newLimiter(k.max, k.window)
		k.byKey[key] = l
	}
	k.mu.Unlock()
	return l.allow()
}
