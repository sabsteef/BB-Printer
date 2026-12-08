package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bbprinter/internal/files"
	"bbprinter/internal/printer"
	"bbprinter/internal/threemf"
)

type fakePrints struct {
	on      bool
	meta    files.FileMeta
	metaErr error
	// metaStorages limits which storages hold the file (nil: all); metaNames limits the file names (nil: all).
	metaStorages []files.Storage
	metaNames    []string
	sendErr      error
	serial       string
	start        bool
	sent         []printer.Request
	// check runs the real spec Pre and Check against a store, like printer.Client.Send does.
	check func(printer.Request) error
}

func (f *fakePrints) Enabled() bool      { return f.on }
func (f *fakePrints) StartEnabled() bool { return f.start }
func (f *fakePrints) Meta(_ context.Context, st files.Storage, _ files.Dir, name string) (files.FileMeta, error) {
	if f.metaStorages != nil && !slices.Contains(f.metaStorages, st) {
		return files.FileMeta{}, files.ErrNotFound
	}
	if f.metaNames != nil && !slices.Contains(f.metaNames, name) {
		return files.FileMeta{}, files.ErrNotFound
	}
	return f.meta, f.metaErr
}
func (f *fakePrints) SendInternal(r printer.Request) error {
	if f.check != nil {
		if err := f.check(r); err != nil {
			return err
		}
	}
	f.sent = append(f.sent, r)
	return f.sendErr
}
func (f *fakePrints) Serial() (string, bool) { return f.serial, f.serial != "" }

func okPrintState() map[string]any {
	return map[string]any{"print": map[string]any{
		"gcode_state": "IDLE",
		"ams": map[string]any{"ams": []any{map[string]any{"id": "0", "info": "3", "tray": []any{
			map[string]any{"id": "0", "tray_type": "PLA", "tray_color": "FF0000FF", "state": 11},
		}}}},
		"vir_slot": []any{map[string]any{"id": "255", "tray_type": "TPU", "state": 11}},
		"device":   map[string]any{"nozzle": map[string]any{"info": []any{map[string]any{"id": 0, "diameter": 0.4}}}},
	}}
}

func newPrints() *fakePrints {
	return &fakePrints{on: true, start: true, serial: "0948AB123456789", meta: files.FileMeta{Name: "a.3mf", Meta: threemf.Meta{
		PrinterModel: "O1D", NozzleDiameters: []float64{0.4},
		Plates: []threemf.Plate{{Index: 1, Sliced: true, Gcode: "Metadata/plate_1.gcode",
			Filaments: []threemf.Filament{{ID: 1, Index: 0, Type: "PLA", Color: "#FF0000FF"}}}},
	}}}
}

func printServer(t *testing.T, svc PrintService, state map[string]any) http.Handler {
	t.Helper()
	store := printer.NewStore()
	store.SetConnected(true)
	store.ApplyReport(map[string]any{"print": state["print"], "msg": float64(0)}, time.Now())
	return New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{Prints: svc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

const goodKey = "0123456789abcdef"

// printBodyFor builds a start body carrying the given confirmation token.
func printBodyFor(tok string) string {
	return `{"name":"a.3mf","plate":1,"bed_clear_confirmed":true,"confirm_token":"` + tok + `","mapping":[{"filament_id":1,"ams_id":0,"slot_id":0}]}`
}

// freshToken asks for a preview and returns its confirmation token, like the app does.
func freshToken(t *testing.T, h http.Handler) string {
	t.Helper()
	w := doPreview(h, "name=a.3mf&plate=1")
	var body struct {
		Token string `json:"confirm_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Token == "" {
		t.Fatalf("preview %d %s", w.Code, w.Body)
	}
	return body.Token
}

func startOK(t *testing.T, h http.Handler, key string) *httptest.ResponseRecorder {
	t.Helper()
	return doPrint(h, printBodyFor(freshToken(t, h)), key, true)
}

func doPrint(h http.Handler, body, key string, device bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/prints", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testToken)
	if device {
		r.Header.Set(deviceTokenHeader, testDevice)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPrintsOff(t *testing.T) {
	for _, svc := range []PrintService{nil, &fakePrints{on: false}} {
		h := printServer(t, svc, okPrintState())
		if w := doPrint(h, printBodyFor("x"), goodKey, true); w.Code != http.StatusNotFound {
			t.Fatalf("code %d", w.Code)
		}
	}
}

func TestPrintStartSwitchOffKeepsPreview(t *testing.T) {
	svc := newPrints()
	svc.start = false
	h := printServer(t, svc, okPrintState())
	if w := doPreview(h, "name=a.3mf&plate=1"); w.Code != 200 {
		t.Fatalf("preview %d", w.Code)
	}
	w := doPrint(h, printBodyFor(freshToken(t, h)), goodKey, true)
	if w.Code == http.StatusAccepted || len(svc.sent) != 0 {
		t.Fatalf("start must not be routed: %d", w.Code)
	}
}

func TestPrintStartSent(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	body := printBodyFor(freshToken(t, h))
	w := doPrint(h, body, goodKey, true)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"status":"sent"`) || !strings.Contains(w.Body.String(), `"subtask_name":"a"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if len(svc.sent) != 1 || svc.sent[0].Action != printer.ActionProjectFile {
		t.Fatalf("sent %+v", svc.sent)
	}
	// Retry with the same key: same answer, nothing sent again, even though the token is spent and the limiter busy.
	w2 := doPrint(h, body, goodKey, true)
	if w2.Code != http.StatusAccepted || w2.Body.String() != w.Body.String() || len(svc.sent) != 1 {
		t.Fatalf("replay %d %s sent %d", w2.Code, w2.Body, len(svc.sent))
	}
	other := strings.Replace(body, `"plate":1`, `"plate":2`, 1)
	if w3 := doPrint(h, other, goodKey, true); w3.Code != http.StatusConflict {
		t.Fatalf("conflict %d", w3.Code)
	}
}

func TestPrintStartTokenRules(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	for name, body := range map[string]string{"missing": printBodyFor(""), "unknown": printBodyFor("deadbeef")} {
		if w := doPrint(h, body, goodKey+name[:1], true); w.Code != 412 || !strings.Contains(w.Body.String(), "confirm_token_invalid") {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// A token is bound to its file and plate.
	tok := freshToken(t, h)
	other := strings.Replace(printBodyFor(tok), `"plate":1`, `"plate":2`, 1)
	if w := doPrint(h, other, "aaaaaaaaaaaaaaaa", true); w.Code != 412 || len(svc.sent) != 0 {
		t.Fatalf("binding: %d %s", w.Code, w.Body)
	}
	// Single use: a new key with the spent token is refused.
	if w := doPrint(h, printBodyFor(tok), "bbbbbbbbbbbbbbbb", true); w.Code != 202 {
		t.Fatalf("first use: %d %s", w.Code, w.Body)
	}
	if w := doPrint(h, printBodyFor(tok), "cccccccccccccccc", true); w.Code != 412 || len(svc.sent) != 1 {
		t.Fatalf("reuse: %d %s", w.Code, w.Body)
	}
}

func TestPrintStartAuth(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	body := printBodyFor(freshToken(t, h))
	if w := doPrint(h, body, goodKey, false); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "login_required") {
		t.Fatalf("no device token: %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/prints", strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || len(svc.sent) != 0 {
		t.Fatalf("no bearer: %d", w.Code)
	}
}

func TestPrintStartRejections(t *testing.T) {
	cases := []struct {
		name   string
		body   func(tok string) string
		key    string
		mutate func(*fakePrints, map[string]any)
		status int
		want   string
	}{
		{"no key", printBodyFor, "", nil, 400, "invalid_request"},
		{"bad key", printBodyFor, "short", nil, 400, "invalid_request"},
		{"bad body", func(string) string { return `{"name":1}` }, goodKey, nil, 400, "invalid_request"},
		{"duplicate keys", func(tok string) string {
			return strings.Replace(printBodyFor(tok), `"plate":1`, `"plate":1,"plate":2`, 1)
		}, goodKey, nil, 400, "invalid_request"},
		{"wrong case", func(tok string) string { return strings.Replace(printBodyFor(tok), `"plate"`, `"Plate"`, 1) }, goodKey, nil, 400, "invalid_request"},
		{"bed", func(tok string) string { return strings.Replace(printBodyFor(tok), "true", "false", 1) }, goodKey, nil, 412, "bed_not_confirmed"},
		{"busy", printBodyFor, goodKey, func(_ *fakePrints, s map[string]any) { s["print"].(map[string]any)["gcode_state"] = "RUNNING" }, 412, "printer_busy"},
		{"file missing", printBodyFor, goodKey, func(f *fakePrints, _ map[string]any) { f.metaErr = files.ErrNotFound }, 404, "not_found"},
		{"fetching", printBodyFor, goodKey, func(f *fakePrints, _ map[string]any) { f.metaErr = files.ErrFetching }, 503, "busy"},
		{"model", printBodyFor, goodKey, func(f *fakePrints, _ map[string]any) { f.meta.PrinterModel = "C12" }, 412, "wrong_printer_model"},
		{"mapping", func(tok string) string {
			return `{"name":"a.3mf","plate":1,"bed_clear_confirmed":true,"confirm_token":"` + tok + `","mapping":[{"filament_id":9,"ams_id":0,"slot_id":0}]}`
		}, goodKey, nil, 422, "mapping_incomplete"},
		{"send precondition", printBodyFor, goodKey, func(f *fakePrints, _ map[string]any) { f.sendErr = printer.Precondition("tray_empty") }, 412, "tray_empty"},
		{"send down", printBodyFor, goodKey, func(f *fakePrints, _ map[string]any) { f.sendErr = io.ErrClosedPipe }, 502, "printer_unavailable"},
		{"too big", func(string) string { return `{"name":"` + strings.Repeat("a", 9000) + `"}` }, goodKey, nil, 413, "too_large"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, st := newPrints(), okPrintState()
			h := printServer(t, svc, st)
			tok := freshToken(t, h) // token first, then things change like in real life (st is shared with the store)
			if c.mutate != nil {
				c.mutate(svc, st)
			}
			w := doPrint(h, c.body(tok), c.key, true)
			if w.Code != c.status || !strings.Contains(w.Body.String(), c.want) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if len(svc.sent) > 0 && !strings.HasPrefix(c.name, "send") {
				t.Fatal("must not send")
			}
		})
	}
}

func TestPrintStartStaleAndPlateMissing(t *testing.T) {
	store := printer.NewStore()
	store.SetConnected(true)
	store.ApplyReport(map[string]any{"print": okPrintState()["print"], "msg": float64(0)}, time.Now().Add(-time.Hour))
	svc := newPrints()
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{Prints: svc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if w := doPrint(h, printBodyFor("x"), goodKey, true); w.Code != 412 || !strings.Contains(w.Body.String(), "state_stale") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	h2 := printServer(t, newPrints(), okPrintState())
	body := strings.Replace(printBodyFor(freshToken(t, h2)), `"plate":1`, `"plate":3`, 1)
	if w := doPrint(h2, body, goodKey, true); w.Code != 412 { // the token is bound to plate 1
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPrintStartFailedKeyCanRetry(t *testing.T) {
	svc := newPrints()
	svc.sendErr = printer.Precondition("tray_empty")
	h := printServer(t, svc, okPrintState())
	body := printBodyFor(freshToken(t, h))
	if w := doPrint(h, body, goodKey, true); w.Code != 412 {
		t.Fatalf("%d", w.Code)
	}
	svc.sendErr = nil
	// A failed start frees its key (no 409). The token was spent and the limiter slot used by the attempt that reached the printer.
	w := doPrint(h, body, goodKey, true)
	if w.Code == http.StatusConflict || w.Code == http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPrintStartRateLimit(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	if w := startOK(t, h, goodKey); w.Code != 202 {
		t.Fatalf("%d", w.Code)
	}
	w := startOK(t, h, "fedcba9876543210")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || len(svc.sent) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestPrintStartConcurrent(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	const n = 8
	bodies := make([]string, n)
	for i := range bodies {
		bodies[i] = printBodyFor(freshToken(t, h))
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	codes := map[int]int{}
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := doPrint(h, bodies[i], "key-concurrent-"+strings.Repeat(string(rune('a'+i)), 4), true)
			mu.Lock()
			codes[w.Code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	svc2 := len(svc.sent)
	if codes[http.StatusAccepted] != 1 || svc2 != 1 {
		t.Fatalf("exactly one start expected, codes %v sent %d", codes, svc2)
	}
}

func TestPrintStartSendTimeCheckDiffers(t *testing.T) {
	printer.EnablePrintStart(true)
	t.Cleanup(func() { printer.EnablePrintStart(false) })
	store := printer.NewStore()
	store.SetConnected(true)
	store.ApplyReport(map[string]any{"print": okPrintState()["print"], "msg": float64(0)}, time.Now())
	svc := newPrints()
	svc.check = func(r printer.Request) error {
		// The printer reports the spool gone between validation and send.
		store.ApplyReport(map[string]any{"print": map[string]any{"ams": map[string]any{"ams": []any{map[string]any{"id": "0", "tray": []any{
			map[string]any{"id": "0", "tray_type": "", "state": 10}}}}}}}, time.Now())
		spec, _ := printer.Lookup(r.Action)
		state := store.Snapshot().State
		if err := spec.Pre(state); err != nil {
			return err
		}
		return spec.Check(state, r.Params)
	}
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{Prints: svc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := startOK(t, h, goodKey)
	if w.Code != 412 || !strings.Contains(w.Body.String(), "tray_empty") || len(svc.sent) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestStartGuard(t *testing.T) {
	var g startGuard
	now := time.Unix(100, 0)
	idle := map[string]any{"print": map[string]any{"gcode_state": "FINISH"}}
	running := map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}
	if !g.claim(idle, now) {
		t.Fatal("first claim")
	}
	if g.claim(idle, now.Add(time.Minute)) {
		t.Fatal("must stay pending while the printer still reports idle")
	}
	if !g.claim(running, now.Add(time.Minute)) {
		t.Fatal("printer left idle: guard lifts (the busy gate takes over)")
	}
	if g.claim(idle, now.Add(time.Minute+time.Second)) {
		t.Fatal("claimed again")
	}
	if !g.claim(idle, now.Add(time.Minute+pendingWindow)) {
		t.Fatal("window passed")
	}
	g.release()
	if !g.claim(idle, now.Add(time.Minute+pendingWindow)) {
		t.Fatal("released")
	}
}

func doPreview(h http.Handler, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/prints/preview?"+query, bytes.NewReader(nil))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(deviceTokenHeader, testDevice)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPrintPreviewNeedsDeviceToken(t *testing.T) {
	h := printServer(t, newPrints(), okPrintState())
	r := httptest.NewRequest(http.MethodGet, "/api/v1/prints/preview?name=a.3mf&plate=1", nil)
	r.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "confirm_token") {
		t.Fatalf("viewer preview %d %s", w.Code, w.Body)
	}
}

func TestPrintPreviewQuotaAndExhaustion(t *testing.T) {
	h := printServer(t, newPrints(), okPrintState())
	const perOwner = 16
	for i := range perOwner {
		if w := doPreviewAs(h, testDevice, "name=a.3mf&plate=1", fmt.Sprintf("10.0.0.%d:1", i)); w.Code != 200 {
			t.Fatalf("%d: %d %s", i, w.Code, w.Body)
		}
	}
	w := doPreviewAs(h, testDevice, "name=a.3mf&plate=1", "10.0.1.1:1")
	if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), `"confirm_token"`) {
		t.Fatalf("exhausted device must get 503, got %d %s", w.Code, w.Body)
	}
	if w := doPreviewAs(h, testDevice2, "name=a.3mf&plate=1", "10.0.1.2:1"); w.Code != 200 {
		t.Fatalf("other device %d %s", w.Code, w.Body)
	}
}

func doPreviewAs(h http.Handler, device, query, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/prints/preview?"+query, nil)
	r.RemoteAddr = remote
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(deviceTokenHeader, device)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPrintPreview(t *testing.T) {
	svc := newPrints()
	h := printServer(t, svc, okPrintState())
	w := doPreview(h, "name=a.3mf&plate=1")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ams_id":0`) || len(svc.sent) != 0 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for q, code := range map[string]int{"name=a.3mf&plate=x": 400, "name=a.3mf&plate=0": 400, "name=../a.3mf&plate=1": 400, "name=a.3mf&plate=4": 404} {
		if w := doPreview(h, q); w.Code != code {
			t.Errorf("%s: %d %s", q, w.Code, w.Body)
		}
	}
	svc.metaErr = files.ErrFetching
	if w := doPreview(h, "name=a.3mf&plate=1"); w.Code != 503 {
		t.Fatalf("fetching %d", w.Code)
	}
}

func TestPrintPreviewRateLimited(t *testing.T) {
	h := printServer(t, newPrints(), okPrintState())
	var last int
	for range previewRequests + 1 {
		last = doPreview(h, "name=a.3mf&plate=1").Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("last %d", last)
	}
}

func TestInfoPrintStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		svc  *fakePrints
		want bool
	}{{"on", newPrints(), true}, {"start off", func() *fakePrints { p := newPrints(); p.start = false; return p }(), false},
		{"feature off", func() *fakePrints { p := newPrints(); p.on = false; return p }(), false}} {
		rec := doAs(printServer(t, tc.svc, map[string]any{"print": map[string]any{}}), http.MethodGet, "/api/v1/info", testToken, "", "")
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if m["print_start"] != tc.want {
			t.Errorf("%s: print_start = %v, want %v", tc.name, m["print_start"], tc.want)
		}
	}
}
