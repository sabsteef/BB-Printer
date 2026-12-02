package auth

import (
	"fmt"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func newClock() *fakeClock               { return &fakeClock{t: time.Unix(1_000_000, 0)} }
func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func failN(l *lockout, key string, n int) (time.Duration, bool) {
	var d time.Duration
	var locked bool
	for range n {
		d, locked = l.fail(key, "fp")
	}
	return d, locked
}

func TestLockoutEscalation(t *testing.T) {
	clk := newClock()
	l := newLockout(clk.now)

	if _, locked := failN(l, "owner", 4); locked {
		t.Fatal("locked before the fifth failure")
	}
	if _, locked := l.check("owner", "fp"); locked {
		t.Fatal("check must not report a lock yet")
	}

	want := []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, time.Hour, time.Hour}
	for i, w := range want {
		fails := 5
		if i == 0 {
			fails = 1 // four already recorded
		}
		d, locked := failN(l, "owner", fails)
		if !locked || d != w {
			t.Fatalf("lock %d: got %v locked=%v, want %v", i+1, d, locked, w)
		}
		remaining, isLocked := l.check("owner", "fp")
		if !isLocked || remaining != w {
			t.Fatalf("lock %d: check = %v %v", i+1, remaining, isLocked)
		}
		clk.add(w - time.Second)
		if _, still := l.check("owner", "fp"); !still {
			t.Fatalf("lock %d ended early", i+1)
		}
		clk.add(time.Second)
		if _, still := l.check("owner", "fp"); still {
			t.Fatalf("lock %d did not end", i+1)
		}
	}
}

func TestLockoutSuccessResets(t *testing.T) {
	l := newLockout(newClock().now)
	failN(l, "owner", 4)
	l.success("owner")
	if _, locked := failN(l, "owner", 4); locked {
		t.Fatal("counter must restart after a success")
	}
	failN(l, "owner", 1) // 5th: first level again
	l.success("owner")
	if d, locked := failN(l, "owner", 5); !locked || d != 15*time.Minute {
		t.Fatalf("level must reset after success, got %v", d)
	}
}

func TestLockoutKeysAreIndependent(t *testing.T) {
	l := newLockout(newClock().now)
	failN(l, "a", 5)
	if _, locked := l.check("b", "fp"); locked {
		t.Fatal("lock leaked across names")
	}
}

func TestLockoutLevelDecaysAfter24HoursWithoutFailures(t *testing.T) {
	clk := newClock()
	l := newLockout(clk.now)
	failN(l, "owner", 5) // 15m
	clk.add(20 * time.Minute)
	if d, locked := failN(l, "owner", 5); !locked || d != 30*time.Minute {
		t.Fatalf("second lock must escalate, got %v", d)
	}
	clk.add(lockLevelDecay)
	if d, locked := failN(l, "owner", 5); !locked || d != baseLockDuration {
		t.Fatalf("after 24h quiet the level must start over, got %v", d)
	}
	// Stale partial counts decay too.
	failN(l, "slow", 4)
	clk.add(lockLevelDecay)
	if _, locked := failN(l, "slow", 1); locked {
		t.Fatal("four old failures plus one new must not lock")
	}
}

func TestLockoutAttackerCannotExceedTheCap(t *testing.T) {
	clk := newClock()
	l := newLockout(clk.now)
	var last time.Duration
	for range 20 {
		d, _ := failN(l, "owner", 5)
		last = d
		clk.add(d)
	}
	if last != maxLockDuration || maxLockDuration > time.Hour {
		t.Fatalf("lock must stay capped at %v, got %v", maxLockDuration, last)
	}
}

func TestLockoutClearsWhenAccountFingerprintChanges(t *testing.T) {
	l := newLockout(newClock().now)
	for range 5 {
		l.fail("owner", "hash-1")
	}
	if _, locked := l.check("owner", "hash-1"); !locked {
		t.Fatal("must be locked")
	}
	if _, locked := l.check("owner", "hash-2"); locked {
		t.Fatal("a password reset must clear the lock")
	}
	if _, locked := l.check("owner", "hash-1"); locked {
		t.Fatal("entry must be gone, not hidden")
	}
	// A name that did not exist gets created: its earlier failures do not carry over.
	for range 5 {
		l.fail("newbie", "")
	}
	if _, locked := l.check("newbie", "hash-new"); locked {
		t.Fatal("lock on a non-existent name must not bind a later real account")
	}
}

// Known and unknown names are stored and evicted the same way, so eviction cannot be used to
// tell which names exist.
func TestLockoutEvictionIsIdenticalForKnownAndUnknownNames(t *testing.T) {
	for _, fp := range []string{"", "real-hash"} {
		t.Run("fp="+fp, func(t *testing.T) {
			clk := newClock()
			l := newLockout(clk.now)
			for range 4 {
				l.fail("target", fp)
			}
			for i := range maxLockEntries + 10 {
				clk.add(time.Second)
				l.fail(fmt.Sprintf("spray%d", i), "")
			}
			l.mu.Lock()
			_, kept := l.entries["target"]
			n := len(l.entries)
			l.mu.Unlock()
			if kept {
				t.Fatal("oldest entry must be evicted whether or not the name exists")
			}
			if n > maxLockEntries {
				t.Fatalf("entries unbounded: %d", n)
			}
		})
	}
}

func TestLockoutEvictionKeepsActiveLocksLast(t *testing.T) {
	clk := newClock()
	l := newLockout(clk.now)
	failN(l, "owner", 5)
	for i := range maxLockEntries + 50 {
		clk.add(time.Second)
		l.fail(fmt.Sprintf("spray%d", i), "")
	}
	if _, locked := l.check("owner", "fp"); !locked {
		t.Fatal("unlocked entries must be evicted before an active lock")
	}
}

func TestKeyedWindowIsPerKeyAndBounded(t *testing.T) {
	clk := newClock()
	w := newKeyedWindow(2, time.Minute, clk.now)
	if !w.allow("a") || !w.allow("a") || w.allow("a") {
		t.Fatal("key a: two allowed, third refused")
	}
	if !w.allow("b") {
		t.Fatal("key b must have its own budget")
	}
	clk.add(time.Minute)
	if !w.allow("a") {
		t.Fatal("window must reopen")
	}
	for i := range maxWindowKeys * 2 {
		w.allow(fmt.Sprintf("k%d", i))
	}
	w.mu.Lock()
	n := len(w.m)
	w.mu.Unlock()
	if n > maxWindowKeys {
		t.Fatalf("key table unbounded: %d", n)
	}
}
