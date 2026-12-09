package printer

import (
	"sync"
	"time"
)

// Merge returns a new map with src deep-merged over dst. Nested objects are merged;
// arrays and scalars from src replace those in dst. Neither input is modified.
func Merge(dst, src map[string]any) map[string]any {
	out := make(map[string]any, len(dst)+len(src))
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range src {
		srcMap, srcIsMap := v.(map[string]any)
		dstMap, dstIsMap := out[k].(map[string]any)
		if srcIsMap && dstIsMap {
			out[k] = Merge(dstMap, srcMap)
			continue
		}
		out[k] = v
	}
	return out
}

type Snapshot struct {
	Connected bool      `json:"connected"`
	UpdatedAt time.Time `json:"updated_at"`
	// Baseline is true once a full report (pushall response) arrived since the last (re)connect. Until then the
	// merged state may hold gaps or leftovers from before the reconnect, so control decisions refuse it.
	Baseline bool           `json:"-"`
	State    map[string]any `json:"state"`
}

type Store struct {
	mu        sync.RWMutex
	snap      Snapshot
	listeners map[chan Snapshot]struct{}
}

func NewStore() *Store {
	return &Store{
		snap:      Snapshot{State: map[string]any{}},
		listeners: map[chan Snapshot]struct{}{},
	}
}

func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

func (s *Store) ApplyReport(report map[string]any, at time.Time) {
	s.update(func(cur Snapshot) Snapshot {
		full := isFullReport(report)
		next := report
		if !full {
			next = mergeAMSByID(cur.State, report)
		}
		return Snapshot{Connected: cur.Connected, UpdatedAt: at, Baseline: cur.Baseline || full, State: Merge(cur.State, next)}
	})
}

// SetExtra stores a value under a top-level state key that printer reports never carry (e.g. the calibration table).
// It does not count as a report: UpdatedAt and Baseline stay as they are.
func (s *Store) SetExtra(key string, value any) {
	s.update(func(cur Snapshot) Snapshot {
		cur.State = Merge(cur.State, map[string]any{key: value})
		return cur
	})
}

// ClearBaseline marks the state stale for control decisions until the next full report; the printer connection calls
// it on every (re)connect.
func (s *Store) ClearBaseline() {
	s.update(func(cur Snapshot) Snapshot {
		cur.Baseline = false
		return cur
	})
}

// Reset clears all state, e.g. when switching to another printer.
func (s *Store) Reset() {
	s.update(func(Snapshot) Snapshot { return Snapshot{State: map[string]any{}} })
}

func (s *Store) SetConnected(connected bool) {
	s.update(func(cur Snapshot) Snapshot {
		cur.Connected = connected
		return cur
	})
}

// Subscribe returns a channel that receives every new snapshot. Slow listeners
// miss intermediate snapshots instead of blocking the printer connection.
func (s *Store) Subscribe() (<-chan Snapshot, func()) {
	ch := make(chan Snapshot, 1)
	s.mu.Lock()
	s.listeners[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		if _, ok := s.listeners[ch]; ok {
			delete(s.listeners, ch)
			close(ch)
		}
		s.mu.Unlock()
	}
}

func (s *Store) update(fn func(Snapshot) Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap = fn(s.snap)
	for ch := range s.listeners {
		select {
		case <-ch:
		default:
		}
		ch <- s.snap
	}
}
