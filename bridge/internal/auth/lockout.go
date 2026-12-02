package auth

import (
	"sync"
	"time"
)

const (
	lockAfterFailures = 5
	baseLockDuration  = 15 * time.Minute
	// maxLockDuration caps the effect of the per-name lock. See the trade-off note on lockout.
	maxLockDuration = time.Hour
	// lockLevelDecay is how long a name must stay free of failures before its escalation level
	// and failure count start over.
	lockLevelDecay = 24 * time.Hour
	maxLockEntries = 512
	maxWindowKeys  = 1024
)

// lockout counts consecutive failures per login name. Five failures lock the name for 15 minutes;
// each further lock doubles, up to one hour; a success resets everything, and so does 24 hours
// without a failure.
//
// Trade-off: the lock is keyed on the supplied name, so anyone who knows (or guesses) the owner's
// name can make five wrong guesses and lock that name. The cap keeps the damage bounded: the
// worst case is the owner being unable to register a NEW device for one hour at a time, for as
// long as the attacker keeps failing (and the per-client login limiter slows that to a handful of
// attempts per minute). Devices that are already registered never go through login, so they keep
// working. The owner can always clear the lock from the NAS with `bridge user passwd <name>`,
// which changes the password hash; a changed hash resets the lock (see fingerprint below).
//
// Every name, known or not, is stored the same way and evicted the same way (least recently
// touched first, locked entries last), so eviction behaviour reveals nothing about which names
// exist.
type lockout struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*lockEntry
}

type lockEntry struct {
	fails       int
	level       int
	lockedUntil time.Time
	touched     time.Time
	// fp is the account fingerprint (its password hash, or "" for no such account) seen when the
	// entry was created. A different fingerprint means the password was reset or the account
	// appeared or vanished, which clears the entry.
	fp string
}

func newLockout(now func() time.Time) *lockout {
	return &lockout{now: now, entries: map[string]*lockEntry{}}
}

// check reports whether key is locked and for how long. fp is the current account fingerprint.
func (l *lockout) check(key, fp string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return 0, false
	}
	if e.fp != fp {
		delete(l.entries, key)
		return 0, false
	}
	if remaining := e.lockedUntil.Sub(l.now()); remaining > 0 {
		return remaining, true
	}
	return 0, false
}

// fail records a failed attempt and reports whether this failure started a lock.
func (l *lockout) fail(key, fp string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.entries[key]
	if e != nil && e.fp != fp {
		e = nil
	}
	if e == nil {
		e = &lockEntry{fp: fp}
		l.entries[key] = e
	}
	if !e.touched.IsZero() && now.Sub(e.touched) >= lockLevelDecay {
		e.fails, e.level = 0, 0
	}
	e.touched = now
	l.evict(now, e)
	e.fails++
	if e.fails < lockAfterFailures {
		return 0, false
	}
	d := baseLockDuration << e.level
	if d > maxLockDuration || d <= 0 {
		d = maxLockDuration
	}
	if e.level < 16 {
		e.level++
	}
	e.fails = 0
	e.lockedUntil = now.Add(d)
	return d, true
}

func (l *lockout) success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// evict drops stale entries, then the least recently touched ones beyond the cap, preferring
// entries that are not locked. Known and unknown names are treated alike; keep is never evicted.
// Caller holds l.mu.
func (l *lockout) evict(now time.Time, keep *lockEntry) {
	if len(l.entries) <= maxLockEntries {
		return
	}
	for k, e := range l.entries {
		if e != keep && now.Sub(e.touched) >= lockLevelDecay && !now.Before(e.lockedUntil) {
			delete(l.entries, k)
		}
	}
	for len(l.entries) > maxLockEntries {
		var victim string
		var victimEntry *lockEntry
		for k, e := range l.entries {
			if e == keep {
				continue
			}
			if victimEntry == nil || evictsBefore(now, e, victimEntry) {
				victim, victimEntry = k, e
			}
		}
		delete(l.entries, victim)
	}
}

// evictsBefore reports whether a should be evicted before b: unlocked before locked, then older first.
func evictsBefore(now time.Time, a, b *lockEntry) bool {
	aLocked, bLocked := now.Before(a.lockedUntil), now.Before(b.lockedUntil)
	if aLocked != bLocked {
		return !aLocked
	}
	return a.touched.Before(b.touched)
}

// keyedWindow is a fixed-window counter per key: at most max events per window for each key.
// The key table is bounded; when it is full, expired windows go first, then the oldest.
type keyedWindow struct {
	max    int
	length time.Duration
	now    func() time.Time

	mu sync.Mutex
	m  map[string]*windowState
}

type windowState struct {
	start time.Time
	count int
}

func newKeyedWindow(max int, length time.Duration, now func() time.Time) *keyedWindow {
	return &keyedWindow{max: max, length: length, now: now, m: map[string]*windowState{}}
}

func (k *keyedWindow) allow(key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	w := k.m[key]
	if w == nil || now.Sub(w.start) >= k.length {
		if w == nil {
			k.makeRoom(now)
		}
		w = &windowState{start: now}
		k.m[key] = w
	}
	if w.count >= k.max {
		return false
	}
	w.count++
	return true
}

func (k *keyedWindow) makeRoom(now time.Time) {
	if len(k.m) < maxWindowKeys {
		return
	}
	for key, w := range k.m {
		if now.Sub(w.start) >= k.length {
			delete(k.m, key)
		}
	}
	for len(k.m) >= maxWindowKeys {
		var oldest string
		for key, w := range k.m {
			if oldest == "" || w.start.Before(k.m[oldest].start) {
				oldest = key
			}
		}
		delete(k.m, oldest)
	}
}
