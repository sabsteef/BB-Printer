package makerworld

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"bbprinter/internal/config"
)

const (
	tokensFile  = "makerworld-tokens.json"
	tokenFile   = "makerworld-token"   // legacy, migrated
	refreshFile = "makerworld-refresh" // legacy, migrated
)

// TokenStore keeps the MakerWorld access and refresh tokens in ONE data-dir file (0600), so the pair is
// always written together. It is write-only towards clients: nothing exposes the values.
type TokenStore struct {
	dir     string
	mu      sync.RWMutex
	tok     string
	refresh string
}

type tokenPair struct {
	Access  string `json:"access"`
	Refresh string `json:"refresh,omitempty"`
}

// NewTokenStore loads the stored tokens, migrating the two legacy files into the single file.
func NewTokenStore(dir string) (*TokenStore, error) {
	s := &TokenStore{dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, tokensFile))
	switch {
	case err == nil:
		var p tokenPair
		if json.Unmarshal(b, &p) != nil {
			return nil, errors.New("makerworld: unreadable token file")
		}
		s.tok, s.refresh = strings.TrimSpace(p.Access), strings.TrimSpace(p.Refresh)
		return s, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	old, err := os.ReadFile(filepath.Join(dir, tokenFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if s.tok = strings.TrimSpace(string(old)); s.tok == "" {
		return s, nil
	}
	if r, err := os.ReadFile(filepath.Join(dir, refreshFile)); err == nil {
		s.refresh = strings.TrimSpace(string(r))
	}
	if err := s.SetPair(s.tok, s.refresh); err != nil {
		return nil, err
	}
	return s, nil
}

// Get returns the token ("" when unset).
func (s *TokenStore) Get() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tok
}

// Refresh returns the refresh token ("" when unset).
func (s *TokenStore) Refresh() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.refresh
}

// Set stores a pasted access token and drops any refresh token; an empty token removes both.
func (s *TokenStore) Set(tok string) error { return s.SetPair(tok, "") }

// SetPair stores an access token with an optional refresh token. Empty values remove the files.
func (s *TokenStore) SetPair(tok, refresh string) error {
	tok, refresh = strings.TrimSpace(tok), strings.TrimSpace(refresh)
	for _, v := range []string{tok, refresh} {
		if len(v) > 4096 || strings.ContainsAny(v, "\r\n\x00 ") {
			return ErrInvalid
		}
	}
	if tok == "" {
		refresh = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tok == "" {
		if err := os.Remove(filepath.Join(s.dir, tokensFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		data, _ := json.Marshal(tokenPair{Access: tok, Refresh: refresh})
		if err := config.WriteSecretFile(s.dir, tokensFile, data); err != nil {
			return err
		}
	}
	// Legacy files must not outlive a change (a stale refresh token would resurrect a logout).
	for _, n := range []string{tokenFile, refreshFile} {
		if err := os.Remove(filepath.Join(s.dir, n)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.tok, s.refresh = tok, refresh
	return nil
}
