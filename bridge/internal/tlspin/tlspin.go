// Package tlspin implements trust-on-first-use pinning for the printer's self-signed TLS certificate.
package tlspin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

type Store struct {
	dir string
	log *slog.Logger
	mu  sync.Mutex
}

func NewStore(dir string, log *slog.Logger) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create pin dir: %w", err)
	}
	return &Store{dir: dir, log: log}, nil
}

// Config returns a TLS config that pins the peer certificate under the given name
// (e.g. "192.168.1.50_8883"). Chain verification is skipped because the printer
// uses a private CA; the pin check in VerifyConnection replaces it.
func (s *Store) Config(name string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // replaced by VerifyConnection pin check
		VerifyConnection: func(cs tls.ConnectionState) error {
			return s.verify(name, cs)
		},
		ClientSessionCache: tls.NewLRUClientSessionCache(8),
	}
}

func (s *Store) verify(name string, cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("tlspin: peer sent no certificate")
	}
	sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
	got := hex.EncodeToString(sum[:])
	path := filepath.Join(s.dir, unsafeName.ReplaceAllString(name, "_")+".sha256")

	s.mu.Lock()
	defer s.mu.Unlock()

	stored, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		created, err := s.createPin(path, got)
		if err != nil {
			return err
		}
		if created {
			s.log.Warn("pinned printer certificate on first use; verify this fingerprint if your network is untrusted",
				"name", name, "sha256", got)
			return nil
		}
		// Another process pinned first; compare against what it wrote.
		if stored, err = os.ReadFile(path); err != nil {
			return fmt.Errorf("tlspin: read pin: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("tlspin: read pin: %w", err)
	}
	if strings.TrimSpace(string(stored)) != got {
		return fmt.Errorf("tlspin: certificate for %s changed (got %s); delete %s only if the printer was replaced or reset", name, got[:16], path)
	}
	return nil
}

// createPin writes the pin atomically: a complete temp file is hard-linked into place,
// which fails if another process created the pin first. It reports whether this call created it.
func (s *Store) createPin(path, sum string) (bool, error) {
	tmp, err := os.CreateTemp(s.dir, ".pin-*")
	if err != nil {
		return false, fmt.Errorf("tlspin: temp pin: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(sum + "\n"); err != nil {
		tmp.Close()
		return false, fmt.Errorf("tlspin: write pin: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("tlspin: write pin: %w", err)
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("tlspin: store pin: %w", err)
	}
	return true, nil
}
