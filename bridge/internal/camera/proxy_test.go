package camera

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"bbprinter/internal/config"
)

type recorder struct {
	mu   sync.Mutex
	reqs []*http.Request
}

func (r *recorder) last() *http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		return nil
	}
	return r.reqs[len(r.reqs)-1]
}

func fakeGo2RTC(t *testing.T, status int) (*url.URL, *recorder) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, r.Clone(context.Background()))
		rec.mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "#EXTM3U")
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return u, rec
}

func TestProxyForcesSourceAndStripsCredentials(t *testing.T) {
	for path, want := range map[string]struct{ path, src string }{
		"stream.mjpeg": {"/api/stream.mjpeg", MJPEGStreamName},
		"frame.jpeg":   {"/api/frame.jpeg", StreamName},
	} {
		base, rec := fakeGo2RTC(t, http.StatusOK)
		req := httptest.NewRequest(http.MethodGet, Prefix+path+"?src=exec:touch+/tmp/pwned&width=1", nil)
		req.Header.Set("Authorization", "Bearer secret-token")
		w := httptest.NewRecorder()
		NewProxy(base).ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("%s: unexpected response %d", path, w.Code)
		}
		got := rec.last()
		if got.URL.Path != want.path || got.URL.Query().Get("src") != want.src || len(got.URL.Query()) != 1 {
			t.Fatalf("%s: upstream got %s, want src=%s only", path, got.URL, want.src)
		}
		if got.Header.Get("Authorization") != "" {
			t.Fatal("bridge token must not be forwarded to go2rtc")
		}
	}
}

func TestAPIURLKeepsLeadingSlash(t *testing.T) {
	for base, want := range map[string]string{
		"http://go2rtc:1984":      "/api/frame.jpeg",
		"http://go2rtc:1984/":     "/api/frame.jpeg",
		"http://proxy:80/go2rtc/": "/go2rtc/api/frame.jpeg",
		"http://proxy:80/go2rtc":  "/go2rtc/api/frame.jpeg",
	} {
		u, _ := url.Parse(base)
		if got := apiURL(u, "/api/frame.jpeg").Path; got != want {
			t.Errorf("apiURL(%s) path = %q, want %q", base, got, want)
		}
	}
}

func TestProxyRefusesUnlistedPathsAndMethods(t *testing.T) {
	base, rec := fakeGo2RTC(t, http.StatusOK)
	proxy := NewProxy(base)
	for _, path := range []string{"streams", "../streams", "stream.mp4", "stream.m3u8", "hls/segment.ts", "config", "webrtc", ""} {
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, httptest.NewRequest(http.MethodGet, Prefix+path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%q: status %d, want 404", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, httptest.NewRequest(http.MethodPut, Prefix+"stream.mjpeg", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT: status %d, want 405", w.Code)
	}
	if rec.last() != nil {
		t.Fatal("refused requests must not reach go2rtc")
	}
}

func TestSetStreamPointsAtRelayAndHidesAccessCodeInErrors(t *testing.T) {
	base, rec := fakeGo2RTC(t, http.StatusOK)
	g := NewGo2RTC(base, "bridge:8554", slog.New(slog.DiscardHandler))
	p := config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}

	if err := g.SetStream(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	got := rec.last()
	if got.Method != http.MethodPut || got.URL.Query().Get("name") != StreamName {
		t.Fatalf("unexpected request %s %s", got.Method, got.URL)
	}
	if src := got.URL.Query().Get("src"); src != "rtsp://bblp:Ab12Cd34@bridge:8554/streaming/live/1" {
		t.Fatalf("unexpected src %q", src)
	}

	down := NewGo2RTC(&url.URL{Scheme: "http", Host: "127.0.0.1:1"}, "bridge:8554", slog.New(slog.DiscardHandler))
	err := down.SetStream(context.Background(), p)
	if err == nil || strings.Contains(err.Error(), "Ab12Cd34") {
		t.Fatalf("error must exist and not leak the access code: %v", err)
	}

	failing, _ := fakeGo2RTC(t, http.StatusInternalServerError)
	if err := NewGo2RTC(failing, "bridge:8554", slog.New(slog.DiscardHandler)).SetStream(context.Background(), p); err == nil {
		t.Fatal("non-2xx must be an error")
	}
}

func TestSetStreamAcceptsInMemoryOnlyConfig(t *testing.T) {
	p := config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}
	for body, wantErr := range map[string]bool{"config file disabled\n": false, "bad src": true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, body)
		}))
		base, _ := url.Parse(srv.URL)
		err := NewGo2RTC(base, "bridge:8554", slog.New(slog.DiscardHandler)).SetStream(context.Background(), p)
		srv.Close()
		if (err != nil) != wantErr {
			t.Errorf("body %q: err=%v, wantErr=%v", body, err, wantErr)
		}
	}
}

func TestMJPEGMultipartTypeIsHiddenFromClients(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=frame")
		_, _ = io.WriteString(w, "--frame\r\n")
	}))
	t.Cleanup(up.Close)
	base, _ := url.Parse(up.URL)
	w := httptest.NewRecorder()
	NewProxy(base).ServeHTTP(w, httptest.NewRequest(http.MethodGet, Prefix+"stream.mjpeg", nil))
	if got := w.Header().Get("Content-Type"); got != MJPEGContentType {
		t.Fatalf("content type %q, want %q", got, MJPEGContentType)
	}
	if w.Body.String() != "--frame\r\n" {
		t.Fatalf("body must pass through unchanged, got %q", w.Body.String())
	}
}
