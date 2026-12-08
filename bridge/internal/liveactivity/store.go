// Package liveactivity keeps the Live Activity push tokens of registered devices and turns printer
// state changes into start, update and end pushes.
package liveactivity

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bbprinter/internal/config"
)

const (
	tokensFile = "live-activity-tokens.json"
	// MaxUpdateTokens is the most update tokens one device may hold (one printer, a few activities).
	MaxUpdateTokens = 4
)

// ErrTooManyTokens is returned when a device already holds MaxUpdateTokens other update tokens.
var ErrTooManyTokens = errors.New("too many live activity tokens for this device")

// deviceTokens holds one device's tokens. Start is the push-to-start token (one per device).
type deviceTokens struct {
	Start   string            `json:"start,omitempty"`
	Updates map[string]string `json:"updates,omitempty"` // activity id -> token
}

type tokensDoc struct {
	Version int                     `json:"version"`
	Devices map[string]deviceTokens `json:"devices"`
}

// Store persists tokens in data/live-activity-tokens.json (0600), keyed by device id.
type Store struct {
	dir string
	mu  sync.Mutex
	doc tokensDoc
}

// OpenStore loads dir/live-activity-tokens.json; a missing file is an empty store. A corrupt file
// must not stop the bridge: it is set aside as .corrupt-<ts>, logged without contents, and the
// store starts empty. Only an unreadable file (permissions, I/O) is an error.
func OpenStore(dir string, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &Store{dir: dir, doc: tokensDoc{Version: 1, Devices: map[string]deviceTokens{}}}
	data, err := os.ReadFile(filepath.Join(dir, tokensFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read live activity tokens: %w", err)
	}
	if err := json.Unmarshal(data, &s.doc); err != nil {
		s.doc = tokensDoc{Version: 1, Devices: map[string]deviceTokens{}}
		aside, qerr := config.QuarantineFile(dir, tokensFile, time.Now())
		if qerr != nil {
			return nil, qerr
		}
		log.Error("live activity token file is corrupt; starting empty", "kept_as", aside)
	}
	if s.doc.Devices == nil {
		s.doc.Devices = map[string]deviceTokens{}
	}
	return s, nil
}

// Target is one push destination.
type Target struct {
	DeviceID   string
	ActivityID string // "" for a start token
	Token      string
}

// SetStart stores the push-to-start token of a device, replacing the previous one.
func (s *Store) SetStart(deviceID, token string) error {
	token = strings.ToLower(token)
	return s.mutate(func(d map[string]deviceTokens) error {
		cur := d[deviceID]
		cur.Start = token
		d[deviceID] = cur
		return nil
	})
}

// SetUpdate stores the update token of one activity. Re-registering an id replaces its token.
func (s *Store) SetUpdate(deviceID, activityID, token string) error {
	token = strings.ToLower(token)
	return s.mutate(func(d map[string]deviceTokens) error {
		cur := d[deviceID]
		if _, known := cur.Updates[activityID]; !known && len(cur.Updates) >= MaxUpdateTokens {
			return ErrTooManyTokens
		}
		next := maps.Clone(cur.Updates)
		if next == nil {
			next = map[string]string{}
		}
		next[activityID] = token
		cur.Updates = next
		d[deviceID] = cur
		return nil
	})
}

// DeleteUpdate removes one activity's token. An unknown id is not an error.
func (s *Store) DeleteUpdate(deviceID, activityID string) error {
	return s.mutate(func(d map[string]deviceTokens) error {
		cur, ok := d[deviceID]
		if !ok {
			return nil
		}
		next := maps.Clone(cur.Updates)
		delete(next, activityID)
		cur.Updates = next
		d[deviceID] = cur
		pruneEmpty(cur, d, deviceID)
		return nil
	})
}

// DeleteDevice drops every token of a device, e.g. when it is revoked.
func (s *Store) DeleteDevice(deviceID string) error {
	return s.mutate(func(d map[string]deviceTokens) error {
		delete(d, deviceID)
		return nil
	})
}

// RemoveToken drops a token APNs rejected, wherever it is stored.
func (s *Store) RemoveToken(token string) error {
	return s.mutate(func(d map[string]deviceTokens) error {
		for id, cur := range d {
			next := maps.Clone(cur.Updates)
			maps.DeleteFunc(next, func(_, v string) bool { return v == token })
			cur.Updates = next
			if cur.Start == token {
				cur.Start = ""
			}
			d[id] = cur
			pruneEmpty(cur, d, id)
		}
		return nil
	})
}

// pruneEmpty deletes a device entry that holds no tokens.
func pruneEmpty(cur deviceTokens, d map[string]deviceTokens, id string) {
	if cur.Start == "" && len(cur.Updates) == 0 {
		delete(d, id)
	}
}

// DeviceIDs lists the devices that hold any token, sorted.
func (s *Store) DeviceIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.doc.Devices))
}

// StartTargets returns the push-to-start token of every device that has no update token yet.
func (s *Store) StartTargets() []Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Target
	for _, id := range slices.Sorted(maps.Keys(s.doc.Devices)) {
		cur := s.doc.Devices[id]
		if cur.Start != "" && len(cur.Updates) == 0 {
			out = append(out, Target{DeviceID: id, Token: cur.Start})
		}
	}
	return out
}

// UpdateTargets returns every update token.
func (s *Store) UpdateTargets() []Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Target
	for _, id := range slices.Sorted(maps.Keys(s.doc.Devices)) {
		cur := s.doc.Devices[id]
		for _, act := range slices.Sorted(maps.Keys(cur.Updates)) {
			out = append(out, Target{DeviceID: id, ActivityID: act, Token: cur.Updates[act]})
		}
	}
	return out
}

// mutate applies fn to a copy of the document and persists it; the live document changes only on success.
func (s *Store) mutate(fn func(map[string]deviceTokens) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := tokensDoc{Version: 1, Devices: maps.Clone(s.doc.Devices)}
	if err := fn(next.Devices); err != nil {
		return err
	}
	data, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode live activity tokens: %w", err)
	}
	if err := config.WriteSecretFile(s.dir, tokensFile, data); err != nil {
		return err
	}
	s.doc = next
	return nil
}
