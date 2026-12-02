package tlspin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fpOf(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(sum[:])
}

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := NewStore(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestObserveRecordsFingerprintAndWritesNoPin(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	s, dir := newStore(t)
	var got string
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), s.Observe(func(f string) { got = f }))
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if got != fpOf(srv) {
		t.Fatalf("fingerprint %q, want %q", got, fpOf(srv))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("observe must not write pins: %v", entries)
	}
}

func TestExpectAcceptsOnlyTheExactFingerprint(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	s, _ := newStore(t)
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), s.Expect(fpOf(srv)))
	if err != nil {
		t.Fatalf("matching fingerprint rejected: %v", err)
	}
	conn.Close()
	_, err = tls.Dial("tcp", srv.Listener.Addr().String(), s.Expect(strings.Repeat("0", 64)))
	if err == nil || !strings.Contains(err.Error(), ErrFingerprintMismatch.Error()) {
		t.Fatalf("mismatch accepted or wrong error: %v", err)
	}
}

func TestPinnedReplaceForget(t *testing.T) {
	s, dir := newStore(t)
	if _, ok, err := s.Pinned("h_8883"); ok || err != nil {
		t.Fatalf("empty store: %v %v", ok, err)
	}
	fp := strings.Repeat("ab", 32)
	if err := s.Replace("h:8883", fp); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := s.Pinned("h:8883"); !ok || got != fp {
		t.Fatalf("pinned = %q %v", got, ok)
	}
	info, err := os.Stat(filepath.Join(dir, "h_8883.sha256"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("pin file: %v %v", info, err)
	}
	other := strings.Repeat("cd", 32)
	if err := s.Replace("h:8883", other); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Pinned("h:8883"); got != other {
		t.Fatalf("not replaced: %q", got)
	}
	if err := s.Forget("h:8883"); err != nil {
		t.Fatal(err)
	}
	if err := s.Forget("h:8883"); err != nil {
		t.Fatalf("forget twice: %v", err)
	}
	if _, ok, _ := s.Pinned("h:8883"); ok {
		t.Fatal("pin survived forget")
	}
	if err := s.Replace("h:8883", "nothex"); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}
