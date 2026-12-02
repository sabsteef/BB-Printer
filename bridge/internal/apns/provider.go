package apns

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"lanbridge/internal/config"
)

const settingsFile = "apns.json"

// Provider owns the stored APNs credentials (data/apns.json, 0600) and the client built from them.
type Provider struct {
	dir  string
	opts Options

	mu      sync.RWMutex
	cfg     Settings
	has     bool
	client  *Client
	changed time.Time
}

// NewProvider loads stored settings from dir, if any. Options are passed to every client it builds.
func NewProvider(dir string, o Options) (*Provider, error) {
	p := &Provider{dir: dir, opts: o}
	data, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read apns settings: %w", err)
	}
	var s Settings
	c, err := (*Client)(nil), json.Unmarshal(data, &s)
	if err == nil {
		c, err = NewClient(s, o)
	}
	if err != nil {
		// A bad file must not stop the bridge: keep it aside and run with push not configured.
		aside, qerr := config.QuarantineFile(dir, settingsFile, time.Now())
		if qerr != nil {
			return nil, qerr
		}
		p.log().Error("apns settings file is invalid; push is not configured", "kept_as", aside)
		return p, nil
	}
	p.cfg, p.has, p.client = s, true, c
	return p, nil
}

func (p *Provider) log() *slog.Logger {
	if p.opts.Log != nil {
		return p.opts.Log
	}
	return slog.New(slog.DiscardHandler)
}

// Enabled lets the provider serve as an API feature backend.
func (p *Provider) Enabled() bool { return true }

// Configure validates, stores and activates s.
func (p *Provider) Configure(s Settings) error {
	c, err := NewClient(s, p.opts)
	if err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return errors.New("encode apns settings")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// Same key: keep the cached provider token. Apple throttles token refreshes.
	if p.client != nil && p.cfg.KeyID == s.KeyID && p.cfg.TeamID == s.TeamID && p.cfg.P8 == s.P8 {
		c.sign = p.client.sign
	}
	if err := config.WriteSecretFile(p.dir, settingsFile, data); err != nil {
		return err
	}
	p.cfg, p.has, p.client, p.changed = s, true, c, time.Now()
	return nil
}

// Clear removes the stored settings.
func (p *Provider) Clear() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := os.Remove(filepath.Join(p.dir, settingsFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove apns settings: %w", err)
	}
	p.cfg, p.has, p.client, p.changed = Settings{}, false, nil, time.Now()
	return nil
}

// Status returns the stored settings without the key.
func (p *Provider) Status() (s Settings, configured bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	s = p.cfg
	s.P8 = ""
	return s, p.has
}

// Sender returns the active client, or nil while unconfigured.
func (p *Provider) Sender() Sender {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.client == nil {
		return nil
	}
	return p.client
}

// Changed returns when the settings were last saved or cleared in this process (zero before that).
func (p *Provider) Changed() time.Time {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.changed
}
