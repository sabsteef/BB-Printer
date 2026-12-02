package makerworld

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestFetchRaw(t *testing.T) {
	e := newEnv(t)
	if err := e.svc.SetToken("tok"); err != nil {
		t.Fatal(err)
	}
	// an unsliced project is fine for FetchRaw: no Printable check
	e.file = make3MF(t, false)
	var buf bytes.Buffer
	var last int64
	n, err := e.svc.FetchRaw(context.Background(), 7, &buf, 1<<20, func(d int64) { last = d })
	if err != nil || n != int64(buf.Len()) || n == 0 || last != n || !bytes.Equal(buf.Bytes(), e.file) {
		t.Fatalf("n=%d last=%d err=%v", n, last, err)
	}
	// token goes to the API host only
	var seen []string
	for len(e.auths) > 0 {
		seen = append(seen, <-e.auths)
	}
	if len(seen) != 2 || seen[0] != "Bearer tok" || seen[1] != "cdn:" {
		t.Errorf("auth headers: %v", seen)
	}
	// size cap
	if _, err := e.svc.FetchRaw(context.Background(), 7, &bytes.Buffer{}, 10, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("cap: %v", err)
	}
	// html error page
	e.ctype = "text/html"
	if _, err := e.svc.FetchRaw(context.Background(), 7, &bytes.Buffer{}, 1<<20, nil); !errors.Is(err, ErrBadFile) {
		t.Errorf("content type: %v", err)
	}
	e.ctype = "application/octet-stream"
	e.file = nil
	if _, err := e.svc.FetchRaw(context.Background(), 7, &bytes.Buffer{}, 1<<20, nil); !errors.Is(err, ErrBadFile) {
		t.Errorf("empty: %v", err)
	}
	for _, id := range []int64{0, -1} {
		if _, err := e.svc.FetchRaw(context.Background(), id, &bytes.Buffer{}, 1, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("id %d: %v", id, err)
		}
	}
	// redirect to a foreign host fails closed
	e.cdn, e.file = "/cdn/redir", []byte("x")
	if _, err := e.svc.FetchRaw(context.Background(), 7, &bytes.Buffer{}, 1<<20, nil); !errors.Is(err, ErrUpstream) {
		t.Errorf("redirect: %v", err)
	}
	// no token
	if err := e.svc.SetToken(""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.FetchRaw(context.Background(), 7, &bytes.Buffer{}, 1, nil); !errors.Is(err, ErrNoToken) {
		t.Errorf("no token: %v", err)
	}
}
