package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/config"
	"lanbridge/internal/printer"
)

const testToken = "test-token-test-token-test-token-xx"

type fakeSender struct {
	err  error
	sent []printer.Request
}

func (f *fakeSender) Send(r printer.Request) error {
	f.sent = append(f.sent, r)
	return f.err
}

type fakeSettings struct {
	p          config.Printer
	configured bool
}

func (f *fakeSettings) Printer() (config.Printer, bool) { return f.p, f.configured }
func (f *fakeSettings) Configure(p config.Printer) error {
	f.p, f.configured = p, true
	return nil
}

func newTestServer(sender Sender, store *printer.Store) http.Handler {
	return newTestServerWithSettings(sender, store, &fakeSettings{})
}

func newTestServerWithSettings(sender Sender, store *printer.Store, settings PrinterSettings) http.Handler {
	return New(testToken, newFakeAuth(), sender, store, settings, Options{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestCameraRouteRequiresAuthAndIsOptional(t *testing.T) {
	camera := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Camera: camera}, slog.New(slog.DiscardHandler))

	if rec := do(h, http.MethodGet, "/api/v1/camera/stream.m3u8", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("camera without token: %d, want 401", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/api/v1/camera/stream.m3u8", testToken, ""); rec.Code != http.StatusTeapot {
		t.Fatalf("camera with token not routed: %d", rec.Code)
	}
	without := newTestServer(&fakeSender{}, printer.NewStore())
	if rec := do(without, http.MethodGet, "/api/v1/camera/stream.m3u8", testToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("camera disabled should 404, got %d", rec.Code)
	}
}

func TestPrinterSettingsAccessCodeIsWriteOnly(t *testing.T) {
	settings := &fakeSettings{}
	h := newTestServerWithSettings(&fakeSender{}, printer.NewStore(), settings)

	rec := do(h, http.MethodPut, "/api/v1/printer", testToken, `{"host":"10.0.0.5","serial":"0948AB123456789","access_code":"Ab12Cd34"}`)
	if rec.Code != http.StatusOK || !settings.configured || settings.p.AccessCode != "Ab12Cd34" {
		t.Fatalf("put failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, r := range []*httptest.ResponseRecorder{rec, do(h, http.MethodGet, "/api/v1/printer", testToken, "")} {
		if strings.Contains(r.Body.String(), "Ab12Cd34") || !strings.Contains(r.Body.String(), `"serial":"0948AB123456789"`) {
			t.Fatalf("unexpected body (access code must never be returned): %s", r.Body.String())
		}
	}
}

func TestPrinterSettingsValidation(t *testing.T) {
	for name, body := range map[string]string{
		"bad code":      `{"host":"10.0.0.5","serial":"0948AB123456789","access_code":"x"}`,
		"loopback host": `{"host":"127.0.0.1","serial":"0948AB123456789","access_code":"Ab12Cd34"}`,
		"public host":   `{"host":"printer.example.com","serial":"0948AB123456789","access_code":"Ab12Cd34"}`,
		"unknown field": `{"host":"10.0.0.5","serial":"0948AB123456789","access_code":"Ab12Cd34","port":1}`,
		"not json":      `x`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newTestServer(&fakeSender{}, printer.NewStore())
			if rec := do(h, http.MethodPut, "/api/v1/printer", testToken, body); rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != codeInvalidRequest {
				t.Fatalf("status %d, want 400 invalid_request", rec.Code)
			}
		})
	}
	h := newTestServer(&fakeSender{}, printer.NewStore())
	if rec := do(h, http.MethodPut, "/api/v1/printer", "", `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated put: %d", rec.Code)
	}
}

func TestPrinterSettingsHaveOwnRateLimit(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	body := `{"host":"10.0.0.5","serial":"0948AB123456789","access_code":"Ab12Cd34"}`

	// Exhausting the command limiter must not block settings.
	for range 10 {
		do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"version"}`)
	}
	if rec := do(h, http.MethodPut, "/api/v1/printer", testToken, body); rec.Code != http.StatusOK {
		t.Fatalf("first put: %d %s", rec.Code, rec.Body.String())
	}
	rec := do(h, http.MethodPut, "/api/v1/printer", testToken, body)
	if rec.Code != http.StatusTooManyRequests || decodeError(t, rec).Code != codeRateLimited {
		t.Fatalf("second put should be rate limited, got %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"pause"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("settings limiter must not affect commands: %d", rec.Code)
	}
}

// do sends a request as a registered device: mutating methods carry a valid device token.
func do(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	device := ""
	if !isSafeMethod(method) {
		device = testDevice
	}
	return doAs(h, method, path, token, device, body)
}

func doAs(h http.Handler, method, path, token, device, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if device != "" {
		req.Header.Set(deviceTokenHeader, device)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAuthRequired(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	for _, path := range []string{"/api/v1/state", "/api/v1/info"} {
		for _, token := range []string{"", "wrong"} {
			if rec := do(h, http.MethodGet, path, token, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with token %q: status %d, want 401", path, token, rec.Code)
			}
		}
	}
	if rec := do(h, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("healthz should be public, got %d", rec.Code)
	}
}

func TestStateReturnsSnapshot(t *testing.T) {
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": map[string]any{"mc_percent": 42.0}}, time.Unix(5, 0))
	rec := do(newTestServer(&fakeSender{}, store), http.MethodGet, "/api/v1/state", testToken, "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var snap printer.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.State["print"].(map[string]any)["mc_percent"] != 42.0 {
		t.Fatalf("unexpected state %v", snap.State)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff header")
	}
}

func TestCommandErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		body string
		want int
		code string
	}{
		{"accepted", nil, `{"action":"refresh"}`, http.StatusAccepted, ""},
		{"invalid", printer.ErrInvalidAction, `{"action":"x"}`, http.StatusBadRequest, codeInvalidAction},
		{"not public", printer.ErrNotPublic, `{"action":"x"}`, http.StatusBadRequest, codeNotPublic},
		{"precondition", printer.Precondition("printer_busy"), `{"action":"x"}`, http.StatusPreconditionFailed, codePreconditionFailed},
		{"not configured", printer.ErrNotConfigured, `{"action":"refresh"}`, http.StatusConflict, codeNotConfigured},
		{"too soon", printer.ErrTooSoon, `{"action":"refresh"}`, http.StatusTooManyRequests, codeRateLimited},
		{"printer down", errors.New("publish timed out"), `{"action":"refresh"}`, http.StatusBadGateway, codePrinterUnavailable},
		{"unknown field", nil, `{"action":"refresh","gcode":"G28"}`, http.StatusBadRequest, codeInvalidRequest},
		{"not json", nil, `nope`, http.StatusBadRequest, codeInvalidRequest},
		{"too large", nil, `{"action":"` + strings.Repeat("a", 2048) + `"}`, http.StatusBadRequest, codeInvalidRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestServer(&fakeSender{err: tc.err}, printer.NewStore())
			rec := do(h, http.MethodPost, "/api/v1/commands", testToken, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.code != "" {
				if got := decodeError(t, rec).Code; got != tc.code {
					t.Fatalf("code %q, want %q", got, tc.code)
				}
			}
		})
	}
}

func TestCommandsAreRateLimited(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	codes := map[int]int{}
	for range 7 {
		codes[do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"version"}`).Code]++
	}
	if codes[http.StatusTooManyRequests] == 0 {
		t.Fatalf("expected some 429s, got %v", codes)
	}
}

func openStream(t *testing.T, ctx context.Context, url string) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/v1/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func dataReader(t *testing.T, resp *http.Response) func() string {
	lines := bufio.NewScanner(resp.Body)
	return func() string {
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				return data
			}
		}
		t.Fatal("stream ended")
		return ""
	}
}

func TestEventsStreamsInitialAndUpdatedState(t *testing.T) {
	store := printer.NewStore()
	srv := httptest.NewServer(newTestServer(&fakeSender{}, store))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resp := openStream(t, ctx, srv.URL)
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	next := dataReader(t, resp)
	if first := next(); !strings.Contains(first, `"state":{}`) {
		t.Fatalf("unexpected initial event %s", first)
	}
	store.ApplyReport(map[string]any{"print": map[string]any{"layer_num": 3.0}}, time.Unix(9, 0))
	if update := next(); !strings.Contains(update, `"layer_num":3`) {
		t.Fatalf("unexpected update %s", update)
	}
}

func TestEventsSurviveServerReadTimeout(t *testing.T) {
	store := printer.NewStore()
	srv := httptest.NewUnstartedServer(newTestServer(&fakeSender{}, store))
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resp := openStream(t, ctx, srv.URL)
	defer resp.Body.Close()
	next := dataReader(t, resp)
	next()
	time.Sleep(600 * time.Millisecond)
	store.ApplyReport(map[string]any{"print": map[string]any{"layer_num": 4.0}}, time.Unix(9, 0))
	if update := next(); !strings.Contains(update, `"layer_num":4`) {
		t.Fatalf("stream did not survive read timeout: %s", update)
	}
}

func TestEventsConnectionsAreCapped(t *testing.T) {
	srv := httptest.NewServer(newTestServer(&fakeSender{}, printer.NewStore()))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	for range maxStreams {
		resp := openStream(t, ctx, srv.URL)
		defer resp.Body.Close()
		dataReader(t, resp)()
	}
	extra := openStream(t, ctx, srv.URL)
	defer extra.Body.Close()
	if extra.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("stream beyond cap: status %d, want 503", extra.StatusCode)
	}
}

func TestStopBypassesRateLimit(t *testing.T) {
	sender := &fakeSender{}
	h := newTestServer(sender, printer.NewStore())
	for range 10 {
		do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"version"}`)
	}
	if rec := do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"stop"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("stop must not be rate limited, got %d", rec.Code)
	}
}
