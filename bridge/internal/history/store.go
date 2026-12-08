// Package history records finished, failed and stopped print jobs from printer state transitions.
package history

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"bbprinter/internal/config"
)

const (
	fileName = "history.json"
	// MaxEntries caps the stored jobs; the oldest are dropped first.
	MaxEntries = 500
)

// Result values of a recorded job.
const (
	ResultSuccess = "success"
	ResultFailed  = "failed"
	ResultStopped = "stopped"
)

// Filament is a material seen in use during a job.
type Filament struct {
	Type  string `json:"type"`
	Color string `json:"color,omitempty"` // RRGGBBAA
}

// Entry is one finished job.
type Entry struct {
	ID          string     `json:"id"`
	File        string     `json:"file"` // job name as the printer reports it (subtask_name)
	Plate       int        `json:"plate"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     time.Time  `json:"ended_at"`
	DurationSec int64      `json:"duration_sec"`
	Result      string     `json:"result"`
	Filaments   []Filament `json:"filaments"`
}

// Store keeps the entries in memory and in dir/history.json (0600).
type Store struct {
	dir string
	mu  sync.RWMutex
	all []Entry // oldest first
}

// Open never fails: an unreadable or corrupt file is set aside and the history starts empty.
func Open(dir string, log *slog.Logger, now func() time.Time) *Store {
	s := &Store{dir: dir}
	data, err := os.ReadFile(filepath.Join(dir, fileName))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s
	case err != nil:
		log.Warn("history unreadable; starting empty", "err", err)
		return s
	}
	var all []Entry
	if err := json.Unmarshal(data, &all); err != nil {
		aside, qerr := config.QuarantineFile(dir, fileName, now())
		log.Warn("history corrupt; starting empty", "set_aside_as", aside, "quarantine_err", qerr)
		return s
	}
	if len(all) > MaxEntries {
		all = all[len(all)-MaxEntries:]
	}
	for i := range all {
		all[i].File = CleanName(all[i].File)
	}
	s.all = all
	return s
}

// Add appends an entry and persists the list. The entry stays in memory when writing fails.
func (s *Store) Add(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := append(append([]Entry(nil), s.all...), e)
	if len(next) > MaxEntries {
		next = next[len(next)-MaxEntries:]
	}
	s.all = next
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return config.WriteSecretFile(s.dir, fileName, data)
}

// List returns a copy of the entries, newest first.
func (s *Store) List() []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Entry, len(s.all))
	for i, e := range s.all {
		out[len(s.all)-1-i] = e
	}
	return out
}

// Get returns one entry by id.
func (s *Store) Get(id string) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.all {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}
