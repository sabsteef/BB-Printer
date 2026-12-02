package camera

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"lanbridge/internal/config"
)

// A go2rtc that restarted (empty stream list) gets the printer stream back without a bridge restart.
func TestWatchReaddsLostStream(t *testing.T) {
	var mu sync.Mutex
	has := false
	puts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if has {
				_, _ = io.WriteString(w, `{"printer":{},"printer-mjpeg":{}}`)
			} else {
				_, _ = io.WriteString(w, `{"printer-mjpeg":{}}`)
			}
		case http.MethodPut:
			puts++
			has = true
		}
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	g := NewGo2RTC(base, "bridge:8554", slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Watch(ctx, func() (config.Printer, bool) { return config.Printer{Host: "h", AccessCode: "x"}, true }, 10*time.Millisecond)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := has
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // more ticks: stream present, no extra PUTs
	mu.Lock()
	defer mu.Unlock()
	if !has || puts != 1 {
		t.Fatalf("has=%v puts=%d, want stream re-added exactly once", has, puts)
	}
}
