package camera

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"lanbridge/internal/tlspin"
)

func selfSigned(t *testing.T, cn string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// tlsEcho starts a TLS server that echoes one line back, prefixed with "echo:".
func tlsEcho(t *testing.T, cert tls.Certificate) string {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, err := bufio.NewReader(c).ReadString('\n')
				if err == nil {
					_, _ = io.WriteString(c, "echo:"+line)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func startRelay(t *testing.T, target TargetFunc, pins PinSource, maxConns int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	relay := NewRelay(target, pins, slog.New(slog.DiscardHandler), maxConns)
	go func() { _ = relay.Serve(ctx, ln) }()
	return ln.Addr().String()
}

func roundTrip(t *testing.T, relayAddr string) (string, error) {
	t.Helper()
	c, err := net.DialTimeout("tcp", relayAddr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(c, "OPTIONS rtsp://x/1 RTSP/1.0\r\nCSeq: 1\r\n\r\n"); err != nil {
		return "", err
	}
	return bufio.NewReader(c).ReadString('\n')
}

func newPins(t *testing.T) *tlspin.Store {
	pins, err := tlspin.NewStore(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return pins
}

func TestRelayForwardsOverPinnedTLS(t *testing.T) {
	printerAddr := tlsEcho(t, selfSigned(t, "printer"))
	pins := newPins(t)
	relayAddr := startRelay(t, func() (string, bool) { return printerAddr, true }, pins, 4)

	got, err := roundTrip(t, relayAddr)
	if err != nil || got != "echo:OPTIONS rtsps://x/1 RTSP/1.0\r\n" {
		t.Fatalf("relay round trip = %q, %v", got, err)
	}
}

type rejectingPins struct {
	mu    sync.Mutex
	names []string
}

func (r *rejectingPins) lookups() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.names...)
}

func (r *rejectingPins) Config(name string) *tls.Config {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
	return &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // test double that always fails verification
		VerifyConnection:   func(tls.ConnectionState) error { return io.ErrUnexpectedEOF },
	}
}

func TestRelayVerifiesPrinterWithPinForItsAddress(t *testing.T) {
	printerAddr := tlsEcho(t, selfSigned(t, "printer"))
	pins := &rejectingPins{}
	relayAddr := startRelay(t, func() (string, bool) { return printerAddr, true }, pins, 4)

	if got, err := roundTrip(t, relayAddr); err == nil {
		t.Fatalf("relay must drop the connection when pin verification fails, got %q", got)
	}
	if got := pins.lookups(); len(got) != 1 || got[0] != printerAddr {
		t.Fatalf("pin looked up as %v, want [%s]", got, printerAddr)
	}
}

func TestRelayClosesIdleConnectionsAndFreesSlot(t *testing.T) {
	printerAddr := tlsEcho(t, selfSigned(t, "printer"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relay := NewRelay(func() (string, bool) { return printerAddr, true }, newPins(t), slog.New(slog.DiscardHandler), 1)
	relay.idle = 150 * time.Millisecond
	go func() { _ = relay.Serve(ctx, ln) }()

	silent, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	_ = silent.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := silent.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle connection should have been closed by the relay")
	}

	if got, err := roundTrip(t, ln.Addr().String()); err != nil || got == "" {
		t.Fatalf("slot was not freed after idle close: %q %v", got, err)
	}
}

func TestRelayClosesWhenNoPrinterConfigured(t *testing.T) {
	relayAddr := startRelay(t, func() (string, bool) { return "", false }, newPins(t), 4)
	if got, err := roundTrip(t, relayAddr); err == nil {
		t.Fatalf("expected closed connection, got %q", got)
	}
}
