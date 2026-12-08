package printer

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"bbprinter/internal/config"
)

type fakeConn struct {
	printer config.Printer
	closed  bool
	sent    []Request
}

func (f *fakeConn) Send(r Request) error { f.sent = append(f.sent, r); return nil }
func (f *fakeConn) Close()               { f.closed = true }

type fakePins struct{ names []string }

func (f *fakePins) Config(name string) *tls.Config {
	f.names = append(f.names, name)
	return &tls.Config{}
}

func newTestManager(t *testing.T, dir string) (*Manager, *[]*fakeConn, *fakePins) {
	conns := &[]*fakeConn{}
	pins := &fakePins{}
	connect := func(p config.Printer, _ *tls.Config, _ *Store, _ *slog.Logger) (Conn, error) {
		c := &fakeConn{printer: p}
		*conns = append(*conns, c)
		return c, nil
	}
	return NewManager(dir, NewStore(), pins, slog.New(slog.NewTextHandler(io.Discard, nil)), connect), conns, pins
}

func testPrinter(host string) config.Printer {
	return config.Printer{Host: host, Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}
}

func TestManagerNotConfigured(t *testing.T) {
	m, conns, _ := newTestManager(t, t.TempDir())
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	if len(*conns) != 0 {
		t.Fatal("must not connect without settings")
	}
	if err := m.Send(Request{Action: ActionRefresh}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if _, ok := m.Printer(); ok {
		t.Fatal("should report not configured")
	}
}

func TestManagerConfigureSwapsConnectionAndResetsState(t *testing.T) {
	dir := t.TempDir()
	m, conns, pins := newTestManager(t, dir)

	if err := m.Configure(testPrinter("10.0.0.5")); err != nil {
		t.Fatal(err)
	}
	m.store.ApplyReport(map[string]any{"print": map[string]any{"x": 1.0}}, time.Unix(1, 0))
	if err := m.Configure(testPrinter("10.0.0.6")); err != nil {
		t.Fatal(err)
	}

	if len(*conns) != 2 || !(*conns)[0].closed || (*conns)[1].closed {
		t.Fatalf("expected old connection closed and new one open: %+v", *conns)
	}
	if len(m.store.Snapshot().State) != 0 {
		t.Fatal("state of previous printer must be cleared")
	}
	if pins.names[1] != "10.0.0.6:8883" {
		t.Fatalf("unexpected pin name %q", pins.names[1])
	}
	if err := m.Send(Request{Action: ActionVersion}); err != nil || len((*conns)[1].sent) != 1 {
		t.Fatalf("send should go to new connection: %v", err)
	}

	restarted, restartedConns, _ := newTestManager(t, dir)
	if err := restarted.Start(); err != nil {
		t.Fatal(err)
	}
	if len(*restartedConns) != 1 || (*restartedConns)[0].printer.Host != "10.0.0.6" {
		t.Fatal("settings were not persisted across restart")
	}
}

func TestManagerNotifiesOnChange(t *testing.T) {
	m, _, _ := newTestManager(t, t.TempDir())
	var got []string
	m.OnChange(func(p config.Printer) { got = append(got, p.Host) })

	_ = m.Configure(testPrinter("10.0.0.5"))
	bad := testPrinter("10.0.0.6")
	bad.Serial = "x"
	_ = m.Configure(bad)

	if len(got) != 1 || got[0] != "10.0.0.5" {
		t.Fatalf("onChange calls = %v, want only the valid configuration", got)
	}
}

func TestManagerRejectsInvalidSettingsWithoutTouchingConnection(t *testing.T) {
	m, conns, _ := newTestManager(t, t.TempDir())
	_ = m.Configure(testPrinter("10.0.0.5"))
	bad := testPrinter("10.0.0.5")
	bad.AccessCode = "x"
	if err := m.Configure(bad); err == nil {
		t.Fatal("expected validation error")
	}
	if len(*conns) != 1 || (*conns)[0].closed {
		t.Fatal("invalid settings must not drop the working connection")
	}
}

func TestSendRejectsNonPublicOnPublicPath(t *testing.T) {
	withSpecs(t, map[string]Spec{"test_internal": {
		Public: false,
		Build: func(_ json.RawMessage, seq string) (map[string]any, error) {
			return envelope("print", "noop", seq, nil), nil
		},
	}})
	m, conns, _ := newTestManager(t, t.TempDir())
	if err := m.Configure(testPrinter("10.0.0.5")); err != nil {
		t.Fatal(err)
	}

	if err := m.Send(Request{Action: "test_internal"}); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("public path: expected ErrNotPublic, got %v", err)
	}
	if len((*conns)[0].sent) != 0 {
		t.Fatal("non-public action must not reach the connection via Send")
	}
	if err := m.SendInternal(Request{Action: "test_internal"}); err != nil || len((*conns)[0].sent) != 1 {
		t.Fatalf("internal path should forward the request: %v", err)
	}
	if err := m.Send(Request{Action: ActionPause}); err != nil {
		t.Fatalf("public action via Send: %v", err)
	}
}
