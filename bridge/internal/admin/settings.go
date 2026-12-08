// Package admin serves the bridge's own management page: accounts, devices, pairing and operator switches. It has
// its own TLS listener for the home network and never reaches the printer.
package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bbprinter/internal/config"
)

const (
	settingsFile = "settings.json"
	// SlicerDir is where the compose file mounts the job volume.
	SlicerDir    = "/slicer-jobs"
	maxURLLength = 200
	maxKeyLength = 256
)

// Settings is what the page stores. A nil switch means: not set here, the environment decides.
type Settings struct {
	PrintStart  *bool `json:"print_start,omitempty"`
	Calibration *bool `json:"calibration,omitempty"`
	Slicer      *bool `json:"slicer,omitempty"`
	// PublicURL and the Cloudflare Access service token go into the pairing code.
	PublicURL    string `json:"public_url,omitempty"`
	AccessID     string `json:"access_id,omitempty"`
	AccessSecret string `json:"access_secret,omitempty"`
}

// Store keeps the settings in dir/settings.json (0600).
type Store struct {
	dir string
	mu  sync.Mutex
	cur Settings
}

// OpenStore loads the settings; a missing file is empty. With an unreadable file it returns an error and a usable
// store whose switches are all off; a corrupt file is set aside first.
func OpenStore(dir string) (*Store, error) {
	s := &Store{dir: dir}
	data, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return &Store{dir: dir, cur: allOff()}, fmt.Errorf("read admin settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s.cur); err != nil {
		_, aside := config.QuarantineFile(dir, settingsFile, time.Now())
		return &Store{dir: dir, cur: allOff()}, errors.Join(fmt.Errorf("parse admin settings: %w", err), aside)
	}
	return s, nil
}

func allOff() Settings {
	off := false
	return Settings{PrintStart: &off, Calibration: &off, Slicer: &off}
}

// Get returns a copy of the settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Update stores the result of change.
func (s *Store) Update(change func(Settings) Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := change(s.cur)
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := config.WriteSecretFile(s.dir, settingsFile, append(data, '\n')); err != nil {
		return err
	}
	s.cur = next
	return nil
}

// Apply returns cfg with the stored switches on top.
func (s Settings) Apply(cfg config.Config) config.Config {
	if s.PrintStart != nil {
		cfg.PrintStart = *s.PrintStart
	}
	if s.Calibration != nil {
		cfg.Calibration = *s.Calibration
	}
	if s.Slicer != nil {
		switch {
		case !*s.Slicer:
			cfg.SlicerDir = ""
		case cfg.SlicerDir == "":
			cfg.SlicerDir = SlicerDir
		}
	}
	return cfg
}

var errBadURL = errors.New("bad address")

// cleanURL accepts https anywhere and http on the home network, without credentials, query or fragment.
func cleanURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURLLength || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errBadURL
	}
	if u.Scheme == "https" || (u.Scheme == "http" && config.ValidateHost(u.Hostname()) == nil) {
		return raw, nil
	}
	return "", errBadURL
}

// cleanKey accepts an empty value or printable ASCII without spaces.
func cleanKey(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxKeyLength {
		return "", false
	}
	for _, r := range raw {
		if r <= ' ' || r > '~' {
			return "", false
		}
	}
	return raw, true
}
