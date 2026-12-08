package printer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bbprinter/internal/config"
	"bbprinter/internal/tlspin"
)

func newCheckerFor(t *testing.T, srv *httptest.Server) (*Checker, *tlspin.Store, string) {
	t.Helper()
	pins, err := tlspin.NewStore(filepath.Join(t.TempDir(), "pins"), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	c := NewChecker(pins)
	c.port, c.timeout = port, 2*time.Second
	sum := sha256.Sum256(srv.Certificate().Raw)
	return c, pins, hex.EncodeToString(sum[:])
}

func TestHandshakeReportsPinStates(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c, pins, fp := newCheckerFor(t, srv)
	ctx := context.Background()

	peer, err := c.Handshake(ctx, "127.0.0.1")
	if err != nil || peer.Fingerprint != fp || peer.Pin != PinNew {
		t.Fatalf("new host: %+v %v", peer, err)
	}
	if _, ok, _ := pins.Pinned(c.pinName("127.0.0.1")); ok {
		t.Fatal("handshake must not pin")
	}
	if err := c.Pin("127.0.0.1", fp); err != nil {
		t.Fatal(err)
	}
	if peer, _ := c.Handshake(ctx, "127.0.0.1"); peer.Pin != PinMatch {
		t.Fatalf("after pin: %+v", peer)
	}
	if err := pins.Replace(c.pinName("127.0.0.1"), "00"+fp[2:]); err != nil {
		t.Fatal(err)
	}
	if peer, _ := c.Handshake(ctx, "127.0.0.1"); peer.Pin != PinMismatch {
		t.Fatalf("changed cert: %+v", peer)
	}
}

func TestHandshakeUnreachable(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	c, _, _ := newCheckerFor(t, srv)
	srv.Close()
	if _, err := c.Handshake(context.Background(), "127.0.0.1"); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
}

func TestPinReplacesAndDropsCameraPin(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c, pins, fp := newCheckerFor(t, srv)
	_ = pins.Replace("10.0.0.5:322", fp)
	if err := c.Pin("10.0.0.5", fp); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := pins.Pinned("10.0.0.5:322"); ok {
		t.Fatal("camera pin kept")
	}
	if got, ok, _ := pins.Pinned(c.pinName("10.0.0.5")); !ok || got != fp {
		t.Fatalf("mqtt pin = %q", got)
	}
	if err := c.Pin("10.0.0.5", "zz"); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}

func TestAuthenticatePinsTheConnectionAndMapsErrors(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c, _, fp := newCheckerFor(t, srv)
	p := config.Printer{Host: "127.0.0.1", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}

	var used *tls.Config
	var seen config.Printer
	c.connectMQTT = func(_ context.Context, pr config.Printer, cfg *tls.Config, _ string, _ time.Duration) error {
		used, seen = cfg, pr
		return nil
	}
	if err := c.Authenticate(context.Background(), p, fp); err != nil || seen.AccessCode != "Ab12Cd34" {
		t.Fatalf("ok path: %v", err)
	}
	// The config handed to MQTT must reject any other certificate.
	if conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), used); err != nil {
		t.Fatalf("pinned cert rejected: %v", err)
	} else {
		conn.Close()
	}
	other := "00" + fp[2:]
	c.connectMQTT = func(_ context.Context, _ config.Printer, cfg *tls.Config, _ string, _ time.Duration) error {
		_, err := tls.Dial("tcp", srv.Listener.Addr().String(), cfg)
		return err
	}
	if err := c.Authenticate(context.Background(), p, other); !errors.Is(err, ErrCertChanged) {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	if err := c.Authenticate(context.Background(), p, "bad"); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}

func TestClassifyConnectError(t *testing.T) {
	cases := map[string]struct {
		in   error
		want error
	}{
		"nil":     {nil, nil},
		"bad pw":  {errors.New("Connection Refused: Bad user name or password"), ErrAccessCodeRejected},
		"no auth": {errors.New("network Error : Connection Refused: Not Authorized"), ErrAccessCodeRejected},
		"cert":    {tlspin.ErrFingerprintMismatch, ErrCertChanged},
		"other":   {errors.New("i/o timeout"), ErrUnreachable},
	}
	for name, tc := range cases {
		got := classifyConnectError(tc.in)
		if tc.want == nil && got != nil || tc.want != nil && !errors.Is(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestHostnamesMustResolveIntoTheLAN(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c, _, _ := newCheckerFor(t, srv)
	for name, ips := range map[string][]net.IP{
		"public":      {net.ParseIP("8.8.8.8")},
		"loopback":    {net.ParseIP("127.0.0.1")},
		"mixed":       {net.ParseIP("10.0.0.5"), net.ParseIP("1.1.1.1")},
		"link local4": {net.ParseIP("169.254.169.254")},
	} {
		c.lookup = func(context.Context, string) ([]net.IP, error) { return ips, nil }
		if _, err := c.Handshake(context.Background(), "printer.local"); !errors.Is(err, ErrNotLAN) {
			t.Errorf("%s handshake: %v", name, err)
		}
		if err := c.Authenticate(context.Background(), config.Printer{Host: "printer.local"}, strings.Repeat("a", 64)); !errors.Is(err, ErrNotLAN) {
			t.Errorf("%s authenticate: %v", name, err)
		}
	}
	c.lookup = func(context.Context, string) ([]net.IP, error) { return nil, errors.New("nxdomain") }
	if _, err := c.Handshake(context.Background(), "printer.local"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("unresolvable: %v", err)
	}
}

func TestAuthenticateDialsTheResolvedLANAddress(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c, _, fp := newCheckerFor(t, srv)
	c.lookup = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.7")}, nil }
	var dialed string
	c.connectMQTT = func(_ context.Context, p config.Printer, _ *tls.Config, _ string, _ time.Duration) error {
		dialed = p.Host
		return nil
	}
	if err := c.Authenticate(context.Background(), config.Printer{Host: "printer.local"}, fp); err != nil || dialed != "192.168.1.7" {
		t.Fatalf("dialed %q err %v", dialed, err)
	}
}
