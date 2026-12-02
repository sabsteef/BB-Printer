package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/files"
	"lanbridge/internal/history"
	"lanbridge/internal/printer"
)

type fakeOptions struct {
	fakeHMSActions
	calibration bool
}

func (f *fakeOptions) CalibrationEnabled() bool { return f.calibration }

func extrasServer(t *testing.T, pr map[string]any, o Options) http.Handler {
	t.Helper()
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": pr}, time.Unix(1, 0))
	return New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, o, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestOptionsRoutesOffWithoutBackend(t *testing.T) {
	h := extrasServer(t, map[string]any{}, Options{})
	for _, p := range []string{"/api/v1/options", "/api/v1/history"} {
		if rec := do(h, http.MethodGet, p, testToken, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", p, rec.Code)
		}
	}
}

func TestGetOptionsShowsUnknownAsNull(t *testing.T) {
	h := extrasServer(t, map[string]any{"sound_enable": true}, Options{Options: &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}, calibration: true}})
	rec := do(h, http.MethodGet, "/api/v1/options", testToken, "")
	if rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	var v optionsView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	got := map[string]*bool{}
	for _, o := range v.Options {
		got[o.Key] = o.Enabled
	}
	if got["sound_enable"] == nil || !*got["sound_enable"] || got["auto_recovery"] != nil {
		t.Fatalf("options %+v", v.Options)
	}
	if len(v.Calibrations) != len(printer.CalibrationKinds) {
		t.Fatalf("calibrations %v", v.Calibrations)
	}
}

func TestOptionsNeedControlLogin(t *testing.T) {
	h := extrasServer(t, map[string]any{}, Options{Options: &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}, calibration: true}})
	rec := doAs(h, http.MethodPost, "/api/v1/options", testToken, "", `{"option":"sound_enable","enabled":true}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no device token: %d", rec.Code)
	}
}

func TestSetOptionAndCalibration(t *testing.T) {
	svc := &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}, calibration: true}
	h := extrasServer(t, map[string]any{"gcode_state": "IDLE"}, Options{Options: svc})
	if rec := do(h, http.MethodPost, "/api/v1/options", testToken, `{"option":"sound_enable","enabled":false}`); rec.Code != http.StatusAccepted {
		t.Fatalf("option: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPost, "/api/v1/options", testToken, `{"option":"sound_enable","x":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if rec := do(h, http.MethodPost, "/api/v1/calibration", testToken, `{"kind":"vibration","confirm":true,"plate_clear":true}`); rec.Code != http.StatusAccepted {
		t.Fatalf("calibration: %d %s", rec.Code, rec.Body)
	}
	if len(svc.sent) != 2 || svc.sent[0].Action != printer.ActionOption || svc.sent[1].Action != printer.ActionCalibrate {
		t.Fatalf("sent %+v", svc.sent)
	}
}

func TestCalibrationRefusalsMapToStatus(t *testing.T) {
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": map[string]any{"gcode_state": "RUNNING"}}, time.Unix(1, 0))
	printer.EnableCalibration(true)
	t.Cleanup(func() { printer.EnableCalibration(false) })
	svc := &checkingOptions{checkingHMS: checkingHMS{store: store}}
	svc.on = true
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{Options: svc}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := do(h, http.MethodPost, "/api/v1/calibration", testToken, `{"kind":"bed_leveling","confirm":true,"plate_clear":true}`)
	var e errorBody
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != http.StatusPreconditionFailed || e.Reason != printer.ReasonBusy {
		t.Fatalf("busy: %d %+v", rec.Code, e)
	}
	if len(svc.sent) != 0 {
		t.Fatal("nothing may reach the printer")
	}
}

type checkingOptions struct{ checkingHMS }

func (*checkingOptions) CalibrationEnabled() bool { return true }

func TestCalibrationRouteOffWhenFlagOff(t *testing.T) {
	svc := &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}}
	h := extrasServer(t, map[string]any{"gcode_state": "IDLE"}, Options{Options: svc})
	if rec := do(h, http.MethodPost, "/api/v1/calibration", testToken, `{"kind":"vibration","confirm":true,"plate_clear":true}`); rec.Code != http.StatusNotFound {
		t.Fatalf("flag off: %d", rec.Code)
	}
	rec := do(h, http.MethodGet, "/api/v1/options", testToken, "")
	var v optionsView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if len(v.Calibrations) != 0 {
		t.Fatalf("calibrations listed while off: %v", v.Calibrations)
	}
	info := do(h, http.MethodGet, "/api/v1/info", testToken, "")
	var iv infoView
	_ = json.Unmarshal(info.Body.Bytes(), &iv)
	if iv.Calibration {
		t.Fatal("info must report calibration off")
	}
}

type fakeHistory struct {
	entries []history.Entry
	png     []byte
	err     error
}

func (f *fakeHistory) Enabled() bool         { return true }
func (f *fakeHistory) List() []history.Entry { return f.entries }
func (f *fakeHistory) Thumbnail(_ context.Context, _ history.Entry) ([]byte, error) {
	return f.png, f.err
}
func (f *fakeHistory) Get(id string) (history.Entry, bool) {
	for _, e := range f.entries {
		if e.ID == id {
			return e, true
		}
	}
	return history.Entry{}, false
}

func TestHistoryEndpoints(t *testing.T) {
	f := &fakeHistory{entries: []history.Entry{{ID: "a", File: "benchy", Result: "success"}}, png: []byte("PNG")}
	h := extrasServer(t, map[string]any{}, Options{History: f})
	rec := do(h, http.MethodGet, "/api/v1/history", testToken, "")
	var v historyView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Entries) != 1 || v.Entries[0].File != "benchy" {
		t.Fatalf("list %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodGet, "/api/v1/history/a/thumbnail.png", testToken, ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("thumb %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/api/v1/history/zz/thumbnail.png", testToken, ""); rec.Code != 404 {
		t.Fatalf("unknown id %d", rec.Code)
	}
	f.err = files.ErrFetching
	if rec := do(h, http.MethodGet, "/api/v1/history/a/thumbnail.png", testToken, ""); rec.Code != http.StatusAccepted {
		t.Fatalf("fetching %d", rec.Code)
	}
	f.err = files.ErrNotFound
	if rec := do(h, http.MethodGet, "/api/v1/history/a/thumbnail.png", testToken, ""); rec.Code != 404 {
		t.Fatalf("missing %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/api/v1/history", "wrong", ""); rec.Code != 401 {
		t.Fatalf("auth %d", rec.Code)
	}
}

func TestGetOptionsHidesUnsupported(t *testing.T) {
	// home_flag bit 18 (sound) set, bits 19 and 25 (tangle, blob) clear.
	h := extrasServer(t, map[string]any{"home_flag": float64(1 << 18)}, Options{Options: &fakeOptions{fakeHMSActions: fakeHMSActions{on: true}}})
	body := do(h, http.MethodGet, "/api/v1/options", testToken, "").Body.String()
	if !strings.Contains(body, `"sound_enable"`) || strings.Contains(body, "filament_tangle_detect") || strings.Contains(body, "nozzle_blob_detect") {
		t.Fatalf("%s", body)
	}
}
