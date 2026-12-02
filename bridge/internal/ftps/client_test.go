package ftps

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

var fastTimeouts = timeouts{dial: time.Second, io: 2 * time.Second}

func TestClientListRetrStorDelete(t *testing.T) {
	srv := newFakeServer(t)
	srv.put("/benchy.gcode.3mf", []byte("hello"))
	srv.dirs["/cache"] = true
	c := dialFake(t, srv, fastTimeouts)

	ents, err := c.List("/")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]uint64{}
	for _, e := range ents {
		got[e.Name] = e.Size
	}
	if got["benchy.gcode.3mf"] != 5 || len(got) != 2 {
		t.Fatalf("list = %v", got)
	}

	var buf bytes.Buffer
	if n, err := c.Retr(ctx, "/benchy.gcode.3mf", &buf); err != nil || n != 5 || buf.String() != "hello" {
		t.Fatalf("retr n=%d err=%v body=%q", n, err, buf.String())
	}

	payload := bytes.Repeat([]byte("x"), 300_000)
	if err := c.Stor(ctx, "/up.3mf", bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	stored := len(srv.files["/up.3mf"])
	srv.mu.Unlock()
	if stored != len(payload) {
		t.Fatalf("stored %d bytes, want %d", stored, len(payload))
	}

	if err := c.Delete("/up.3mf"); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("/up.3mf"); !IsReply(err, 550) {
		t.Fatalf("second delete = %v, want 550", err)
	}
	if err := c.Ping(); err != nil {
		t.Fatalf("session unusable after a refusal: %v", err)
	}
}

func TestClientErrorCodes(t *testing.T) {
	srv := newFakeServer(t)
	c := dialFake(t, srv, fastTimeouts)
	cases := []struct {
		name string
		run  func() error
		code int
	}{
		{"list missing dir", func() error { _, err := c.List("/nope"); return err }, 550},
		{"retr missing file", func() error { _, err := c.Retr(ctx, "/nope.3mf", &bytes.Buffer{}); return err }, 550},
		{"delete missing file", func() error { return c.Delete("/nope.3mf") }, 550},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.run(); !IsReply(err, tc.code) {
				t.Fatalf("err = %v, want reply %d", err, tc.code)
			}
		})
	}
}

func TestClientRejectsCommandInjectionInPaths(t *testing.T) {
	srv := newFakeServer(t)
	srv.put("/victim.3mf", []byte("keep"))
	c := dialFake(t, srv, fastTimeouts)
	bad := []string{"", "/a\r\nDELE /victim.3mf", "/a\nDELE /victim.3mf", "/a\x00b", "/a\x7f"}
	for _, p := range bad {
		for name, err := range map[string]error{
			"list":   func() error { _, err := c.List(p); return err }(),
			"retr":   func() error { _, err := c.Retr(ctx, p, &bytes.Buffer{}); return err }(),
			"stor":   c.Stor(ctx, p, strings.NewReader("x")),
			"delete": c.Delete(p),
		} {
			if !errors.Is(err, ErrInvalidPath) {
				t.Errorf("%s(%q) = %v, want ErrInvalidPath", name, p, err)
			}
		}
	}
	for _, cmd := range srv.commands() {
		if strings.HasPrefix(cmd, "DELE") {
			t.Fatalf("server saw %q", cmd)
		}
	}
}

func TestDataConnectionResumesControlSession(t *testing.T) {
	srv := newFakeServer(t)
	srv.needResu = true
	srv.put("/a.3mf", []byte("data"))
	c := dialFake(t, srv, fastTimeouts)
	if _, err := c.List("/"); err != nil {
		t.Fatalf("data channel must reuse the TLS session: %v", err)
	}
	if _, err := c.Retr(ctx, "/a.3mf", &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.dataSeen == 0 || srv.dataSeen != srv.dataOK {
		t.Fatalf("data connections %d, resumed %d", srv.dataSeen, srv.dataOK)
	}
}

func TestLoginWithWrongCodeFails(t *testing.T) {
	srv := newFakeServer(t)
	if _, err := dial(srv.addr(), clientConfig(), "wrongcode", fastTimeouts); err == nil {
		t.Fatal("expected login failure")
	}
}

func TestTransferAbortedByWriterError(t *testing.T) {
	srv := newFakeServer(t)
	srv.put("/big.3mf", bytes.Repeat([]byte("y"), 200_000))
	c := dialFake(t, srv, fastTimeouts)
	_, err := c.Retr(ctx, "/big.3mf", failingWriter{})
	if err == nil {
		t.Fatal("expected the writer's error")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("client went away") }

func TestRetrStopsWhenContextEnds(t *testing.T) {
	srv := newFakeServer(t)
	srv.stallRetr = true
	srv.put("/big.3mf", bytes.Repeat([]byte("y"), 200_000))
	c := dialFake(t, srv, timeouts{dial: time.Second, io: time.Minute}) // only ctx can end this transfer
	cctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("too slow")
	go func() { time.Sleep(100 * time.Millisecond); cancel(cause) }()
	start := time.Now()
	_, err := c.Retr(cctx, "/big.3mf", io.Discard)
	if !errors.Is(err, cause) {
		t.Fatalf("err = %v, want the cancel cause", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("transfer did not stop promptly")
	}
}

func TestStorStopsWhenContextEnds(t *testing.T) {
	srv := newFakeServer(t)
	c := dialFake(t, srv, fastTimeouts)
	cctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("partial"))
		time.Sleep(50 * time.Millisecond)
		cancel()
		_, _ = pw.Write([]byte("more"))
		pw.Close()
	}()
	err := c.Stor(cctx, "/up.3mf", pr)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestTransfersRefuseAnEndedContext(t *testing.T) {
	srv := newFakeServer(t)
	srv.put("/a.3mf", []byte("a"))
	c := dialFake(t, srv, fastTimeouts)
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Retr(cctx, "/a.3mf", io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("retr err = %v", err)
	}
	if err := c.Stor(cctx, "/b.3mf", strings.NewReader("b")); !errors.Is(err, context.Canceled) {
		t.Fatalf("stor err = %v", err)
	}
}

func TestClientRename(t *testing.T) {
	srv := newFakeServer(t)
	srv.put("/a.part", []byte("data"))
	c := dialFake(t, srv, fastTimeouts)
	if err := c.Rename("/a.part", "/a.3mf"); err != nil {
		t.Fatal(err)
	}
	srv.mu.Lock()
	_, old := srv.files["/a.part"]
	got := string(srv.files["/a.3mf"])
	srv.mu.Unlock()
	if old || got != "data" {
		t.Fatalf("after rename: old=%v new=%q", old, got)
	}
	if err := c.Rename("/missing", "/x"); !IsReply(err, 550) {
		t.Fatalf("missing source = %v, want 550", err)
	}
	if err := c.Rename("/a.3mf\r\nDELE x", "/b"); !errors.Is(err, ErrInvalidPath) {
		t.Fatal("control characters must be refused")
	}
	srv.noRename = true
	if err := c.Rename("/a.3mf", "/b.3mf"); !IsReply(err, 502) {
		t.Fatalf("unsupported rename = %v, want 502", err)
	}
}
