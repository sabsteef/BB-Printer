package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bbprinter/internal/printer"
	"bbprinter/internal/slicejob"
)

type fakeSlices struct {
	startErr *slicejob.Error
	inErr    *slicejob.Error
	started  []slicejob.StartRequest
	keys     map[string][]byte
	name     string
	canceled bool
}

func (f *fakeSlices) Enabled() bool { return true }
func (f *fakeSlices) Presets() slicejob.View {
	return slicejob.View{Presets: []slicejob.PresetView{{ID: "p1", Kind: "process", Name: "P"}}, BedTypes: []string{"cool_plate"}, Available: true}
}
func (f *fakeSlices) AddInput(_ context.Context, name string, body io.Reader) (slicejob.Input, *slicejob.Error) {
	f.name = name
	_, _ = io.Copy(io.Discard, body)
	return slicejob.Input{ID: "in1", Name: name, Kind: "stl", Filaments: 1}, f.inErr
}
func (f *fakeSlices) StartKeyed(key string, body []byte, req slicejob.StartRequest) (slicejob.Snapshot, bool, *slicejob.Error) {
	if f.startErr != nil {
		return slicejob.Snapshot{}, false, f.startErr
	}
	if f.keys == nil {
		f.keys = map[string][]byte{}
	}
	if old, ok := f.keys[key]; ok {
		return slicejob.Snapshot{SliceID: "0123456789abcdef"}, string(old) == string(body), nil
	}
	f.keys[key] = body
	f.started = append(f.started, req)
	return slicejob.Snapshot{SliceID: "0123456789abcdef", State: slicejob.StateQueued}, false, nil
}
func (f *fakeSlices) Status(id string) (slicejob.Snapshot, bool) {
	return slicejob.Snapshot{SliceID: id, State: slicejob.StateSlicing}, id == "0123456789abcdef"
}
func (f *fakeSlices) Cancel(id string) (slicejob.Snapshot, bool) {
	f.canceled = true
	return slicejob.Snapshot{SliceID: id, State: slicejob.StateCanceled}, id == "0123456789abcdef"
}

func slServer(f *fakeSlices) http.Handler {
	return New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Slicer: f}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func slDo(h http.Handler, method, path, body, key string, device bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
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

const (
	goodSlice = `{"source":{"type":"makerworld","instance_id":7},"plate":1,"process_id":"p1","bed_type":"cool_plate","filaments":[{"index":1,"preset_id":"f","tray":{"ams_id":0,"slot_id":1}}]}`
	sliceKey  = "0123456789abcdef0123"
)

func TestSlicerOffByDefault(t *testing.T) {
	h := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, p := range []string{"/api/v1/slicer/presets", "/api/v1/slices/0123456789abcdef"} {
		if w := slDo(h, "GET", p, "", "", true); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d", p, w.Code)
		}
	}
	w := slDo(h, "GET", "/api/v1/info", "", "", false)
	if !strings.Contains(w.Body.String(), `"slicer":false`) {
		t.Errorf("info: %s", w.Body)
	}
}

func TestSlicerInfoAndPresets(t *testing.T) {
	h := slServer(&fakeSlices{})
	if w := slDo(h, "GET", "/api/v1/info", "", "", false); !strings.Contains(w.Body.String(), `"slicer":true`) {
		t.Errorf("info: %s", w.Body)
	}
	w := slDo(h, "GET", "/api/v1/slicer/presets", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"presets"`) || !strings.Contains(w.Body.String(), `"bed_types"`) {
		t.Errorf("presets %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("GET", "/api/v1/slicer/presets", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no bearer = %d", rec.Code)
	}
}

func TestSliceStartRules(t *testing.T) {
	f := &fakeSlices{}
	h := slServer(f)
	if w := slDo(h, "POST", "/api/v1/slices", goodSlice, sliceKey, false); w.Code != http.StatusForbidden {
		t.Fatalf("without device token = %d", w.Code)
	}
	h = slServer(f)
	if w := slDo(h, "POST", "/api/v1/slices", goodSlice, "short", true); w.Code != 400 {
		t.Errorf("bad key = %d", w.Code)
	}
	if w := slDo(h, "POST", "/api/v1/slices", goodSlice, "", true); w.Code != 400 {
		t.Errorf("no key = %d", w.Code)
	}
	h = slServer(f)
	for name, body := range map[string]string{
		"unknown field": `{"plate":1,"bogus":1}`, "trailing": goodSlice + `{}`, "junk": `{`, "wrong type": `{"plate":"x"}`,
	} {
		if w := slDo(h, "POST", "/api/v1/slices", body, sliceKey, true); w.Code != 400 {
			t.Errorf("%s = %d", name, w.Code)
		}
	}
	h = slServer(f)
	if w := slDo(h, "POST", "/api/v1/slices", goodSlice+strings.Repeat(" ", 9000), sliceKey, true); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("big body = %d", w.Code)
	}
	h = slServer(f)
	w := slDo(h, "POST", "/api/v1/slices", goodSlice, sliceKey, true)
	var got map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 202 || got["slice_id"] != "0123456789abcdef" || w.Header().Get("Location") != "/api/v1/slices/0123456789abcdef" {
		t.Fatalf("start = %d %s", w.Code, w.Body)
	}
	if len(f.started) != 1 || f.started[0].Source.InstanceID != 7 || f.started[0].Filaments[0].Tray.SlotID != 1 || f.started[0].BedType != "cool_plate" {
		t.Errorf("decoded %+v", f.started)
	}
	// replay of the same key and body is accepted without a second job
	if w := slDo(h, "POST", "/api/v1/slices", goodSlice, sliceKey, true); w.Code != 202 || len(f.started) != 1 {
		t.Errorf("replay = %d, %d jobs", w.Code, len(f.started))
	}
}

func TestSliceErrorMapping(t *testing.T) {
	for code, want := range map[string]int{
		slicejob.CodeInvalid: 400, slicejob.CodeNotFound: 404, slicejob.CodeBusy: 409, "conflict": 409, "rate_limited": 429,
		slicejob.CodeUnavailable: 503, slicejob.CodeDiskFull: 507, slicejob.CodeTooLarge: 413,
		slicejob.CodeUnknownPreset: 422, slicejob.CodeTooManyColours: 422, slicejob.CodeColourLayout: 422, slicejob.CodeInputInvalid: 422,
		slicejob.CodeTokenMissing: 412, slicejob.CodeInternal: 500, "something_new": 500,
	} {
		h := slServer(&fakeSlices{startErr: &slicejob.Error{Code: code, Msg: "m"}})
		w := slDo(h, "POST", "/api/v1/slices", goodSlice, sliceKey, true)
		if w.Code != want {
			t.Errorf("%s = %d, want %d", code, w.Code, want)
		}
		var b errorBody
		_ = json.Unmarshal(w.Body.Bytes(), &b)
		switch code {
		case slicejob.CodeTokenMissing:
			if b.Code != codePreconditionFailed || b.Reason != "token_missing" {
				t.Errorf("token body %+v", b)
			}
		case "something_new":
			if b.Code != "internal" {
				t.Errorf("unknown codes must not leak: %+v", b)
			}
		default:
			if b.Code != code {
				t.Errorf("%s body %+v", code, b)
			}
		}
	}
}

func TestSliceInputRoute(t *testing.T) {
	f := &fakeSlices{}
	h := slServer(f)
	if w := slDo(h, "POST", "/api/v1/slices/inputs?name=a.stl", "solid", "", false); w.Code != http.StatusForbidden {
		t.Fatalf("without device token = %d", w.Code)
	}
	w := slDo(h, "POST", "/api/v1/slices/inputs?name=a.stl", "solid", "", true)
	if w.Code != 201 || f.name != "a.stl" || !strings.Contains(w.Body.String(), `"input_id":"in1"`) {
		t.Fatalf("input = %d %s", w.Code, w.Body)
	}
	r := httptest.NewRequest("POST", "/api/v1/slices/inputs?name=a.stl", strings.NewReader("x"))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(deviceTokenHeader, testDevice)
	r.Header.Set("Content-Type", "text/html")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("content type = %d", rec.Code)
	}
	r = httptest.NewRequest("POST", "/api/v1/slices/inputs?name=a.stl", strings.NewReader("x"))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(deviceTokenHeader, testDevice)
	r.ContentLength = -1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusLengthRequired {
		t.Errorf("no length = %d", rec.Code)
	}
	r = httptest.NewRequest("POST", "/api/v1/slices/inputs?name=a.stl", strings.NewReader("x"))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(deviceTokenHeader, testDevice)
	r.ContentLength = maxSliceInput + 1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too big = %d", rec.Code)
	}
	f.inErr = &slicejob.Error{Code: slicejob.CodeInputInvalid, Msg: "bad"}
	if w := slDo(h, "POST", "/api/v1/slices/inputs?name=a.stl", "solid", "", true); w.Code != 422 {
		t.Errorf("service error = %d", w.Code)
	}
}

func TestSliceStatusAndCancel(t *testing.T) {
	f := &fakeSlices{}
	h := slServer(f)
	if w := slDo(h, "GET", "/api/v1/slices/0123456789abcdef", "", "", false); w.Code != 200 || !strings.Contains(w.Body.String(), `"slice_id":"0123456789abcdef"`) {
		t.Errorf("status = %d %s", w.Code, w.Body)
	}
	for _, id := range []string{"0123456789abcdee", "nope"} {
		if w := slDo(h, "GET", "/api/v1/slices/"+id, "", "", false); w.Code != 404 {
			t.Errorf("%s = %d", id, w.Code)
		}
	}
	if w := slDo(h, "DELETE", "/api/v1/slices/0123456789abcdef", "", "", false); w.Code != http.StatusForbidden || f.canceled {
		t.Errorf("cancel without device token = %d", w.Code)
	}
	if w := slDo(h, "DELETE", "/api/v1/slices/0123456789abcdef", "", "", true); w.Code != 200 || !f.canceled {
		t.Errorf("cancel = %d", w.Code)
	}
	if w := slDo(h, "DELETE", "/api/v1/slices/ffffffffffffffff", "", "", true); w.Code != 404 {
		t.Errorf("cancel unknown = %d", w.Code)
	}
}

func TestSliceRateLimit(t *testing.T) {
	h := slServer(&fakeSlices{})
	var last int
	for i := 0; i < sliceRequests+1; i++ {
		last = slDo(h, "POST", "/api/v1/slices", goodSlice, sliceKey, true).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("last = %d", last)
	}
}
