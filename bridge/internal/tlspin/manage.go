package tlspin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"lanbridge/internal/config"
)

// ErrFingerprintMismatch reports a peer whose certificate is not the one the caller expected.
var ErrFingerprintMismatch = errors.New("tlspin: certificate fingerprint mismatch")

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidFingerprint reports whether s is a lower-case hex SHA-256 digest.
func ValidFingerprint(s string) bool { return fingerprintPattern.MatchString(s) }

func (s *Store) pinPath(name string) string {
	return filepath.Join(s.dir, unsafeName.ReplaceAllString(name, "_")+".sha256")
}

// Pinned returns the stored fingerprint for name, if any.
func (s *Store) Pinned(name string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.pinPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("tlspin: read pin: %w", err)
	}
	return strings.TrimSpace(string(data)), true, nil
}

// Replace overwrites the pin for name. Only call it after the user confirmed the fingerprint.
func (s *Store) Replace(name, fingerprint string) error {
	if !ValidFingerprint(fingerprint) {
		return errors.New("tlspin: invalid fingerprint")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := config.WriteSecretFile(s.dir, filepath.Base(s.pinPath(name)), []byte(fingerprint+"\n")); err != nil {
		return fmt.Errorf("tlspin: store pin: %w", err)
	}
	s.log.Warn("printer certificate pin replaced after confirmation", "name", name, "sha256", fingerprint)
	return nil
}

// Forget removes the pin for name; a missing pin is not an error.
func (s *Store) Forget(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.pinPath(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("tlspin: remove pin: %w", err)
	}
	return nil
}

func fingerprintOf(cs tls.ConnectionState) (string, error) {
	if len(cs.PeerCertificates) == 0 {
		return "", errors.New("tlspin: peer sent no certificate")
	}
	sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
	return hex.EncodeToString(sum[:]), nil
}

// Observe returns a config that records the peer fingerprint through record and writes no pin.
// Use it only for a bare handshake: no credential may be sent over a connection it opened.
func (s *Store) Observe(record func(fingerprint string)) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // handshake-only fingerprint capture; nothing is sent
		VerifyConnection: func(cs tls.ConnectionState) error {
			fp, err := fingerprintOf(cs)
			if err != nil {
				return err
			}
			record(fp)
			return nil
		},
	}
}

// Expect returns a config that accepts only the certificate with exactly this fingerprint.
func (s *Store) Expect(fingerprint string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // replaced by the exact fingerprint check below
		VerifyConnection: func(cs tls.ConnectionState) error {
			fp, err := fingerprintOf(cs)
			if err != nil {
				return err
			}
			if fp != fingerprint {
				return ErrFingerprintMismatch
			}
			return nil
		},
	}
}
