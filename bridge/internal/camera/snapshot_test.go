package camera

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestSnapshotFetchesAndCapsFrame(t *testing.T) {
	var gotSrc string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSrc = r.URL.Query().Get("src")
		if r.URL.Path != "/api/frame.jpeg" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)

	got, err := Snapshot(context.Background(), base, 100)
	if err != nil || string(got) != "0123456789" || gotSrc != StreamName {
		t.Fatalf("got %q %v src=%q", got, err, gotSrc)
	}
	if got, _ := Snapshot(context.Background(), base, 4); len(got) != 5 {
		t.Fatalf("read %d bytes, want max+1 = 5", len(got))
	}
}

func TestSnapshotRejectsBadAnswers(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"type":   func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "text/html") },
	} {
		srv := httptest.NewServer(h)
		base, _ := url.Parse(srv.URL)
		if _, err := Snapshot(context.Background(), base, 100); err == nil {
			t.Errorf("%s: no error", name)
		}
		srv.Close()
	}
}
