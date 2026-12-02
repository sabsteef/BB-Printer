package tlspin

import (
	"crypto/tls"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func dial(t *testing.T, srv *httptest.Server, store *Store) error {
	t.Helper()
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), store.Config("printer_8883"))
	if err == nil {
		_ = conn.Close()
	}
	return err
}

func TestFirstConnectionPinsAndSecondMatches(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	dir := t.TempDir()
	store, err := NewStore(dir, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	if err := dial(t, srv, store); err != nil {
		t.Fatalf("first connection should succeed: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "printer_8883.sha256"))
	if err != nil {
		t.Fatalf("pin file not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("pin file mode = %v, want 0600", info.Mode().Perm())
	}
	if err := dial(t, srv, store); err != nil {
		t.Fatalf("second connection with same cert should succeed: %v", err)
	}
}

func TestChangedCertificateIsRejected(t *testing.T) {
	first := httptest.NewTLSServer(http.NotFoundHandler())
	defer first.Close()
	store, err := NewStore(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := dial(t, first, store); err != nil {
		t.Fatal(err)
	}

	impostor := httptest.NewUnstartedServer(http.NotFoundHandler())
	impostor.TLS = &tls.Config{Certificates: []tls.Certificate{mustSelfSigned(t)}}
	impostor.StartTLS()
	defer impostor.Close()

	if err := dial(t, impostor, store); err == nil {
		t.Fatal("connection with a different certificate must be rejected")
	}
}

func TestConcurrentFirstUseFromSeparateStoresAgrees(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	dir := t.TempDir()

	errs := make(chan error, 8)
	for range 8 {
		go func() {
			store, err := NewStore(dir, slog.New(slog.DiscardHandler))
			if err != nil {
				errs <- err
				return
			}
			errs <- dial(t, srv, store)
		}()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent first use failed: %v", err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected exactly one pin file and no temp leftovers, got %v", entries)
	}
}

func TestPinNameIsSanitized(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	dir := t.TempDir()
	store, _ := NewStore(dir, slog.New(slog.DiscardHandler))
	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), store.Config("../../etc/x"))
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || filepath.Dir(filepath.Join(dir, entries[0].Name())) != dir {
		t.Fatalf("pin file escaped the pin dir: %v", entries)
	}
}
