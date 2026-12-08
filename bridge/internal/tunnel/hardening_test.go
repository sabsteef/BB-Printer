package tunnel

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	"bbprinter/internal/tlspin"
)

func TestHostileChunkSizeIsRefused(t *testing.T) {
	for _, kb := range []int{0, -1, 1 << 60, 1025, 1 << 53} {
		f := startFake(t, newCert(t))
		f.chunkKB = kb
		c := dialOK(t, f)
		_, err := c.Upload(ctx5(t), UploadSpec{Name: "x.3mf", Size: 3, Body: bytes.NewReader([]byte("abc"))})
		if !errors.Is(err, ErrProtocol) {
			t.Fatalf("chunk_size %d: got %v", kb, err)
		}
		if len(f.chunks) != 0 {
			t.Fatalf("chunk_size %d: data was sent", kb)
		}
	}
}

func TestClientNeverPinsOnFirstUse(t *testing.T) {
	f := startFake(t, newCert(t))
	store, err := tlspin.NewStore(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(f.addr())
	_ = port
	cl := NewClient(func() (Target, bool) { return Target{Host: host, AccessCode: testCode}, true }, store)
	if _, err := cl.Storages(ctx5(t)); !errors.Is(err, ErrNotPinned) {
		t.Fatalf("got %v", err)
	}
	if _, ok, _ := store.Pinned(net.JoinHostPort(host, "8883")); ok {
		t.Fatal("a pin was created")
	}
	if f.connCount != 0 {
		t.Fatal("connected without a pin")
	}
}

func TestValidNameExported(t *testing.T) {
	if ValidName("a b.3mf") == nil || ValidName(strings.Repeat("a", 129)) == nil || ValidName("ok.gcode.3mf") != nil {
		t.Fatal("name rules")
	}
}
