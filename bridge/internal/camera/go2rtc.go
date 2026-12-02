package camera

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lanbridge/internal/config"
)

const (
	StreamName = "printer"
	// MJPEGStreamName is defined in go2rtc's static config (ffmpeg transcode of StreamName, no credentials).
	MJPEGStreamName = "printer-mjpeg"
	streamPath      = "/streaming/live/1"
	syncAttempts    = 10
)

// Go2RTC configures the printer stream in a go2rtc instance reachable only from the bridge.
type Go2RTC struct {
	base      *url.URL
	relayAddr string
	client    *http.Client
	log       *slog.Logger
}

// NewGo2RTC takes go2rtc's API base URL and the address at which go2rtc reaches the camera relay.
func NewGo2RTC(base *url.URL, relayAddr string, log *slog.Logger) *Go2RTC {
	return &Go2RTC{base: base, relayAddr: relayAddr, client: &http.Client{Timeout: 10 * time.Second}, log: log}
}

func (g *Go2RTC) Base() *url.URL { return g.base }

// SetStream points the go2rtc stream at the relay with the printer's credentials.
// Returned errors never contain the access code.
func (g *Go2RTC) SetStream(ctx context.Context, p config.Printer) error {
	src := url.URL{Scheme: "rtsp", User: url.UserPassword("bblp", p.AccessCode), Host: g.relayAddr, Path: streamPath}
	target := apiURL(g.base, "/api/streams")
	target.RawQuery = url.Values{"name": {StreamName}, "src": {src.String()}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), nil)
	if err != nil {
		return errors.New("go2rtc: build request failed")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // drop the URL, it carries the access code
		}
		return fmt.Errorf("go2rtc: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	// With an inline (non-file) config, go2rtc adds the stream in memory and then reports
	// that it cannot persist it. That is the intended setup: credentials never hit disk.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode == http.StatusBadRequest && strings.TrimSpace(string(body)) == "config file disabled" {
		return nil
	}
	return fmt.Errorf("go2rtc: set stream returned %d", resp.StatusCode)
}

// SyncWithRetry retries SetStream with backoff, since go2rtc may start after the bridge.
func (g *Go2RTC) SyncWithRetry(ctx context.Context, p config.Printer) {
	delay := time.Second
	for attempt := 1; attempt <= syncAttempts; attempt++ {
		err := g.SetStream(ctx, p)
		if err == nil {
			g.log.Info("camera stream configured")
			return
		}
		g.log.Warn("camera stream setup failed", "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

// HasStream reports whether go2rtc currently knows the printer stream. go2rtc keeps streams in memory only, so a
// restarted go2rtc container forgets the stream the bridge set.
func (g *Go2RTC) HasStream(ctx context.Context) (bool, error) {
	target := apiURL(g.base, "/api/streams")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return false, errors.New("go2rtc: build request failed")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return false, fmt.Errorf("go2rtc: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return false, fmt.Errorf("go2rtc: list streams returned %d", resp.StatusCode)
	}
	var streams map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&streams); err != nil {
		return false, errors.New("go2rtc: bad streams list")
	}
	_, ok := streams[StreamName]
	return ok, nil
}

// Watch re-adds the printer stream whenever go2rtc has lost it (for example after its container restarted),
// checking every interval until ctx ends. current returns the configured printer.
func (g *Go2RTC) Watch(ctx context.Context, current func() (config.Printer, bool), every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p, ok := current()
		if !ok {
			continue
		}
		has, err := g.HasStream(ctx)
		if err != nil || has {
			continue // go2rtc down: the next tick retries; stream present: nothing to do
		}
		if err := g.SetStream(ctx, p); err != nil {
			g.log.Warn("camera stream re-add failed", "err", err)
			continue
		}
		g.log.Info("camera stream re-added after go2rtc lost it")
	}
}
