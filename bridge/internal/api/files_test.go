package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"

	"bbprinter/internal/files"
	"bbprinter/internal/ftps"
	"bbprinter/internal/printer"
	"bbprinter/internal/threemf"
)

// memClient is a tiny in-memory printer storage.
type memClient struct {
	mu    sync.Mutex
	files map[string][]byte
	gate  chan struct{}
}

func (m *memClient) List(dir string) ([]*ftp.Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if dir != "/" && dir != "/cache" && dir != "/model" {
		return nil, &textproto.Error{Code: 550}
	}
	var out []*ftp.Entry
	for p, d := range m.files {
		if path.Dir(p) == dir {
			out = append(out, &ftp.Entry{Name: path.Base(p), Size: uint64(len(d)), Type: ftp.EntryTypeFile, Time: time.Date(2026, 11, 30, 10, 12, 0, 0, time.UTC)})
		}
	}
	if dir == "/" {
		out = append(out, &ftp.Entry{Name: "folder", Type: ftp.EntryTypeFolder})
	}
	return out, nil
}

func (m *memClient) Retr(_ context.Context, p string, w io.Writer) (int64, error) {
	m.mu.Lock()
	d, ok := m.files[p]
	m.mu.Unlock()
	if !ok {
		return 0, &textproto.Error{Code: 550}
	}
	n, err := w.Write(d)
	return int64(n), err
}

func (m *memClient) Rename(from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.files[from]
	if !ok {
		return &textproto.Error{Code: 550}
	}
	m.files[to] = d
	delete(m.files, from)
	return nil
}

func (m *memClient) Stor(_ context.Context, p string, r io.Reader) error {
	if m.gate != nil {
		<-m.gate
	}
	d, err := io.ReadAll(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[p] = d
	return err
}

func (m *memClient) Delete(p string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.files, p)
	return nil
}

func (m *memClient) Ping() error  { return nil }
func (m *memClient) Close() error { return nil }

func (m *memClient) has(p string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.files[p]
	return ok
}

func sliced3MF(t testing.TB, sliced bool) []byte {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	add("Metadata/slice_info.config", []byte(`<config><plate><metadata key="index" value="1"/><metadata key="printer_model_id" value="O1D"/>
<metadata key="prediction" value="3120"/><object identify_id="101" name="Benchy"/>
<filament id="1" type="PLA" color="#f2c230" used_m="4.7" used_g="14.2"/></plate></config>`))
	add("Metadata/plate_1.png", img.Bytes())
	if sliced {
		add("Metadata/plate_1.gcode", []byte("G28\n"))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type filesRig struct {
	h      http.Handler
	mem    *memClient
	svc    *files.Service
	absent bool
	ps     atomic.Pointer[files.PrintState]
}

func newFilesRig(t *testing.T) *filesRig {
	t.Helper()
	r := &filesRig{mem: &memClient{files: map[string][]byte{}}}
	pool := ftps.NewPool(func() (ftps.Client, error) { return r.mem, nil }, ftps.PoolOptions{BusyWait: 100 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	svc, err := files.New(ctx, files.Options{
		DataDir: t.TempDir(), Pool: pool, Limits: threemf.DefaultLimits(), MaxUploadBytes: 1 << 20,
		StoragePresent: func() (bool, bool) { return !r.absent, true },
		FreeBytes:      func(string) (uint64, error) { return 1 << 40, nil },
		Printing: func() files.PrintState {
			if p := r.ps.Load(); p != nil {
				return *p
			}
			return files.PrintState{}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	r.h = New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Files: svc}, discardLog)
	return r
}

func (r *filesRig) get(path string) *httptest.ResponseRecorder {
	return do(r.h, http.MethodGet, path, testToken, "")
}

func (r *filesRig) put(path string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set(deviceTokenHeader, testDevice)
	req.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	return rec
}

func (r *filesRig) uploadDone(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := r.get("/api/v1/files/uploads/" + id)
		var j map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &j)
		if j["state"] == "done" || j["state"] == "failed" {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("upload never finished: %s", rec.Body.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d (%s), want %d", rec.Code, rec.Body.String(), status)
	}
	if got := decodeError(t, rec).Code; got != code {
		t.Fatalf("code %q, want %q", got, code)
	}
}

func TestFilesRoutesAreOffWithoutBackend(t *testing.T) {
	rec := do(newHandler(newFakeAuth()), http.MethodGet, "/api/v1/files", testToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
}

func TestFilesRequireBearerAndMutationsNeedDeviceToken(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/a.3mf"] = []byte("a")
	for _, p := range []string{"/api/v1/files", "/api/v1/files/usb/root/a.3mf", "/api/v1/files/usb/root/a.3mf/meta", "/api/v1/files/uploads/u_1"} {
		if rec := do(r.h, http.MethodGet, p, "", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without bearer: %d", p, rec.Code)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/files/usb/root/a.3mf"},
		{http.MethodPut, "/api/v1/files/usb/a.3mf"},
	} {
		rec := doAs(r.h, tc.method, tc.path, testToken, "", "x")
		wantError(t, rec, http.StatusForbidden, codeLoginRequired)
	}
	if !r.mem.has("/a.3mf") {
		t.Fatal("unauthenticated delete went through")
	}
}

func TestFilesList(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/benchy.gcode.3mf"] = []byte("abc")
	r.mem.files["/cache/c.3mf"] = []byte("c")

	rec := r.get("/api/v1/files?storage=usb&dir=root")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body struct {
		Storage string `json:"storage"`
		Dir     string `json:"dir"`
		Files   []struct {
			Name      string `json:"name"`
			Size      int    `json:"size"`
			Modified  string `json:"modified"`
			Kind      string `json:"kind"`
			Printable *bool  `json:"printable"`
		} `json:"files"`
		FreeBytes *int64 `json:"free_bytes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Storage != "usb" || body.Dir != "root" || len(body.Files) != 1 || body.Files[0].Name != "benchy.gcode.3mf" ||
		body.Files[0].Size != 3 || body.Files[0].Kind != "3mf" || body.Files[0].Modified != "2026-11-30T10:12:00Z" || body.FreeBytes != nil {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"printable":null`) || !strings.Contains(rec.Body.String(), `"free_bytes":null`) {
		t.Fatalf("unknown values must be explicit nulls: %s", rec.Body.String())
	}
	if rec := r.get("/api/v1/files"); rec.Code != http.StatusOK {
		t.Fatalf("defaults to usb/root: %d", rec.Code)
	}
	if rec := r.get("/api/v1/files?dir=cache"); !strings.Contains(rec.Body.String(), "c.3mf") {
		t.Fatalf("cache dir: %s", rec.Body.String())
	}
}

func TestFilesListErrors(t *testing.T) {
	r := newFilesRig(t)
	for _, q := range []string{"?dir=nope", "?dir=..", "?storage=internal", "?storage=usb%2F..", "?dir=root%2F..%2F"} {
		wantError(t, r.get("/api/v1/files"+q), http.StatusBadRequest, codeInvalidRequest)
	}
	r.absent = true
	rec := r.get("/api/v1/files")
	wantError(t, rec, http.StatusPreconditionFailed, codePreconditionFailed)
	if decodeError(t, rec).Reason != "no_storage" {
		t.Fatalf("reason = %q", decodeError(t, rec).Reason)
	}
}

func TestFilesDownload(t *testing.T) {
	r := newFilesRig(t)
	body := bytes.Repeat([]byte("q"), 5000)
	r.mem.files["/vaas_ø.gcode.3mf"] = body
	r.mem.files["/clip.mp4"] = []byte("video")
	r.mem.files["/data.bin"] = []byte("bin")

	rec := r.get("/api/v1/files/usb/root/vaas_%C3%B8.gcode.3mf")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("status %d, %d bytes", rec.Code, rec.Body.Len())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "model/3mf" || h.Get("Content-Length") != "5000" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", h)
	}
	cd := h.Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "filename*=utf-8''vaas_%C3%B8.gcode.3mf") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if ct := r.get("/api/v1/files/usb/root/clip.mp4").Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("mp4 type %q", ct)
	}
	if ct := r.get("/api/v1/files/usb/root/data.bin").Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("bin type %q", ct)
	}
}

func TestFilesDownloadAndDeleteRejectBadTargets(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/a.3mf"] = []byte("secret")
	cases := []struct {
		name   string
		method string
		path   string
		status int
		code   string
	}{
		{"encoded slash", "GET", "/api/v1/files/usb/root/..%2Fa.3mf", 400, codeInvalidRequest},
		{"encoded slash in dir", "GET", "/api/v1/files/usb/..%2Froot/a.3mf", 400, codeInvalidRequest},
		{"encoded backslash", "GET", "/api/v1/files/usb/root/a%5Cb.3mf", 400, codeInvalidRequest},
		{"encoded crlf", "GET", "/api/v1/files/usb/root/a.3mf%0D%0ADELE%20x", 400, codeInvalidRequest},
		{"encoded nul", "GET", "/api/v1/files/usb/root/a%00.3mf", 400, codeInvalidRequest},
		{"hidden", "GET", "/api/v1/files/usb/root/.env", 400, codeInvalidRequest},
		{"unknown dir", "GET", "/api/v1/files/usb/etc/a.3mf", 400, codeInvalidRequest},
		{"unknown storage", "GET", "/api/v1/files/internal/root/a.3mf", 400, codeInvalidRequest},
		{"missing file", "GET", "/api/v1/files/usb/root/zzz.3mf", 404, codeNotFound},
		{"delete traversal", "DELETE", "/api/v1/files/usb/cache/..%2Fa.3mf", 400, codeInvalidRequest},
		{"delete in model", "DELETE", "/api/v1/files/usb/model/a.3mf", 400, codeInvalidRequest},
		{"delete missing", "DELETE", "/api/v1/files/usb/root/zzz.3mf", 404, codeNotFound},
		{"delete folder", "DELETE", "/api/v1/files/usb/root/folder", 400, codeInvalidRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, do(r.h, tc.method, tc.path, testToken, ""), tc.status, tc.code)
		})
	}
	// Dot segments are cleaned by the mux; whatever it answers, it must never serve or delete a file.
	for _, p := range []string{"/api/v1/files/usb/root/../root/a.3mf", "/api/v1/files/usb/root/%2e%2e/a.3mf"} {
		if rec := r.get(p); rec.Code == http.StatusOK && rec.Body.Len() > 0 && !bytes.Equal(rec.Body.Bytes(), []byte("secret")) {
			t.Errorf("unexpected body for %s", p)
		}
	}
	if !r.mem.has("/a.3mf") {
		t.Fatal("a refused delete removed the file")
	}
}

func TestFilesDelete(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/a.3mf"] = []byte("a")
	rec := do(r.h, http.MethodDelete, "/api/v1/files/usb/root/a.3mf", testToken, "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if r.mem.has("/a.3mf") {
		t.Fatal("file not deleted")
	}
}

func TestFilesUploadFlow(t *testing.T) {
	r := newFilesRig(t)
	data := sliced3MF(t, true)
	rec := r.put("/api/v1/files/usb/benchy.gcode.3mf", data, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var acc struct {
		UploadID string `json:"upload_id"`
		Name     string `json:"name"`
		State    string `json:"state"`
		Meta     struct {
			Name   string `json:"name"`
			Plates []struct {
				Index  int  `json:"index"`
				Sliced bool `json:"sliced"`
			} `json:"plates"`
			Nozzles []float64 `json:"nozzle_diameters"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &acc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(acc.UploadID, "u_") || acc.Name != "benchy.gcode.3mf" || acc.State != "transferring" ||
		acc.Meta.Name != "benchy.gcode.3mf" || len(acc.Meta.Plates) != 1 || !acc.Meta.Plates[0].Sliced {
		t.Fatalf("body = %s", rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/api/v1/files/uploads/"+acc.UploadID {
		t.Fatalf("Location = %q", loc)
	}
	j := r.uploadDone(t, acc.UploadID)
	if j["state"] != "done" || j["error"] != nil || j["bytes_total"] != float64(len(data)) || j["bytes_sent"] != float64(len(data)) {
		t.Fatalf("job = %v", j)
	}
	if !bytes.Equal(r.mem.files["/benchy.gcode.3mf"], data) {
		t.Fatal("printer storage does not hold the file")
	}
}

func TestFilesUploadErrors(t *testing.T) {
	good := sliced3MF(t, true)
	cases := []struct {
		name   string
		path   string
		body   []byte
		hdr    map[string]string
		setup  func(*filesRig)
		status int
		code   string
	}{
		{"not a zip", "/api/v1/files/usb/x.3mf", []byte("plain text, not a zip"), nil, nil, 415, codeUnsupportedMedia},
		{"unsliced", "/api/v1/files/usb/x.3mf", sliced3MF(t, false), nil, nil, 422, codeInvalidRequest},
		{"wrong extension", "/api/v1/files/usb/x.zip", good, nil, nil, 400, codeInvalidRequest},
		{"encoded traversal name", "/api/v1/files/usb/..%2Fx.3mf", good, nil, nil, 400, codeInvalidRequest},
		{"encoded crlf name", "/api/v1/files/usb/x.3mf%0D%0ADELE%20y", good, nil, nil, 400, codeInvalidRequest},
		{"hidden name", "/api/v1/files/usb/.x.3mf", good, nil, nil, 400, codeInvalidRequest},
		{"unknown storage", "/api/v1/files/internal/x.3mf", good, nil, nil, 400, codeInvalidRequest},
		{"wrong content type", "/api/v1/files/usb/x.3mf", good, map[string]string{"Content-Type": "text/html"}, nil, 415, codeUnsupportedMedia},
		{"declared too large", "/api/v1/files/usb/x.3mf", bytes.Repeat([]byte("a"), 1<<20+1), nil, nil, 413, codeTooLarge},
		{"exists", "/api/v1/files/usb/x.3mf", good, nil, func(r *filesRig) { r.mem.files["/x.3mf"] = []byte("old") }, 409, codeConflict},
		{"exists with if-none-match", "/api/v1/files/usb/x.3mf?overwrite=true", good, map[string]string{"If-None-Match": "*"},
			func(r *filesRig) { r.mem.files["/x.3mf"] = []byte("old") }, 409, codeConflict},
		{"no storage", "/api/v1/files/usb/x.3mf", good, nil, func(r *filesRig) { r.absent = true }, 412, codePreconditionFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newFilesRig(t)
			if tc.setup != nil {
				tc.setup(r)
			}
			wantError(t, r.put(tc.path, tc.body, tc.hdr), tc.status, tc.code)
			time.Sleep(20 * time.Millisecond) // a wrongly accepted transfer would land by now
			for p, d := range r.mem.files {
				if p != "/x.3mf" || string(d) != "old" {
					t.Fatalf("a rejected upload reached the printer: %s", p)
				}
			}
		})
	}
}

func TestFilesUploadRequiresLength(t *testing.T) {
	r := newFilesRig(t)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/files/usb/x.3mf", io.NopCloser(bytes.NewReader(sliced3MF(t, true))))
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set(deviceTokenHeader, testDevice)
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusLengthRequired, codeInvalidRequest)
}

func TestFilesUploadBodyLargerThanDeclaredIsRejected(t *testing.T) {
	r := newFilesRig(t)
	good := sliced3MF(t, true)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/files/usb/x.3mf", bytes.NewReader(good))
	req.ContentLength = int64(len(good)) - 10
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set(deviceTokenHeader, testDevice)
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusBadRequest, codeInvalidRequest)
}

func TestFilesUploadOverwriteAndBusy(t *testing.T) {
	r := newFilesRig(t)
	good := sliced3MF(t, true)
	r.mem.files["/x.3mf"] = []byte("old")
	r.mem.gate = make(chan struct{})

	rec := r.put("/api/v1/files/usb/x.3mf?overwrite=true", good, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("overwrite: %d %s", rec.Code, rec.Body.String())
	}
	var acc struct {
		UploadID string `json:"upload_id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &acc)
	wantError(t, r.put("/api/v1/files/usb/y.3mf", good, nil), http.StatusServiceUnavailable, codeBusy)
	close(r.mem.gate)
	if j := r.uploadDone(t, acc.UploadID); j["state"] != "done" {
		t.Fatalf("job = %v", j)
	}
}

func TestFilesUploadStatusUnknown(t *testing.T) {
	r := newFilesRig(t)
	wantError(t, r.get("/api/v1/files/uploads/u_nope"), http.StatusNotFound, codeNotFound)
}

func TestFilesMetaAndThumbnail(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/benchy.gcode.3mf"] = sliced3MF(t, true)
	const meta = "/api/v1/files/usb/root/benchy.gcode.3mf/meta"

	first := r.get(meta)
	if first.Code != http.StatusAccepted || first.Header().Get("Retry-After") == "" || !strings.Contains(first.Body.String(), `"fetching"`) {
		t.Fatalf("first: %d %s", first.Code, first.Body.String())
	}
	var rec *httptest.ResponseRecorder
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec = r.get(meta)
		if rec.Code != http.StatusAccepted || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("meta: %d %s", rec.Code, rec.Body.String())
	}
	var m struct {
		Name         string    `json:"name"`
		PrinterModel string    `json:"printer_model"`
		Nozzles      []float64 `json:"nozzle_diameters"`
		Plates       []struct {
			Index       int `json:"index"`
			PredictionS int `json:"prediction_s"`
			Objects     []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"objects"`
			Filaments []struct {
				Type  string  `json:"type"`
				Color string  `json:"color"`
				UsedG float64 `json:"used_g"`
			} `json:"filaments"`
		} `json:"plates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "benchy.gcode.3mf" || m.PrinterModel != "O1D" || len(m.Plates) != 1 || m.Plates[0].Index != 1 ||
		m.Plates[0].PredictionS != 3120 || m.Plates[0].Objects[0].ID != 101 || m.Plates[0].Filaments[0].Type != "PLA" {
		t.Fatalf("meta body = %s", rec.Body.String())
	}

	th := r.get("/api/v1/files/usb/root/benchy.gcode.3mf/plates/1/thumbnail.png")
	if th.Code != http.StatusOK || th.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("thumbnail: %d %s", th.Code, th.Header().Get("Content-Type"))
	}
	if _, err := png.Decode(th.Body); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		plate  string
		status int
		code   string
	}{{"2", 404, codeNotFound}, {"0", 400, codeInvalidRequest}, {"-1", 400, codeInvalidRequest}, {"abc", 400, codeInvalidRequest}, {"99999", 400, codeInvalidRequest}} {
		wantError(t, r.get("/api/v1/files/usb/root/benchy.gcode.3mf/plates/"+tc.plate+"/thumbnail.png"), tc.status, tc.code)
	}
	wantError(t, r.get("/api/v1/files/usb/root/nope.3mf/meta"), http.StatusNotFound, codeNotFound)
	wantError(t, r.get("/api/v1/files/usb/root/..%2Fa.3mf/meta"), http.StatusBadRequest, codeInvalidRequest)
}

func TestFilesErrorMapping(t *testing.T) {
	h := &fileHandlers{log: discardLog}
	cases := []struct {
		err    error
		status int
		code   string
		reason string
	}{
		{fmt.Errorf("%w: bad", files.ErrInvalid), 400, codeInvalidRequest, ""},
		{files.ErrNotFound, 404, codeNotFound, ""},
		{files.ErrExists, 409, codeConflict, ""},
		{files.ErrTooLarge, 413, codeTooLarge, ""},
		{files.ErrUnsupported, 415, codeUnsupportedMedia, ""},
		{files.ErrNotSliced, 422, codeInvalidRequest, ""},
		{fmt.Errorf("%w: zip bomb", files.ErrBadArchive), 422, codeInvalidRequest, ""},
		{fmt.Errorf("%w: upload running", files.ErrBusy), 503, codeBusy, ""},
		{files.ErrInUse, 412, codePreconditionFailed, "file_in_use"},
		{files.ErrClientTooSlow, 408, codeRequestTimeout, ""},
		{files.ErrTooSlow, 504, codePrinterUnavailable, ""},
		{files.ErrNoStorage, 412, codePreconditionFailed, "no_storage"},
		{files.ErrNotConfigured, 409, codeNotConfigured, ""},
		{files.ErrUnavailable, 502, codePrinterUnavailable, ""},
		{errors.New("boom with secrets"), 500, codeInternal, ""},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		h.fail(rec, tc.err)
		wantError(t, rec, tc.status, tc.code)
		if got := decodeError(t, rec); got.Reason != tc.reason || strings.Contains(got.Error, "secrets") {
			t.Errorf("%v: reason %q, message %q", tc.err, got.Reason, got.Error)
		}
	}
}

func TestFilesDeleteAndOverwriteRefuseTheFilePrinting(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/benchy.gcode.3mf"] = []byte("a")
	r.ps.Store(&files.PrintState{Active: true, Files: []string{"benchy"}})

	rec := do(r.h, http.MethodDelete, "/api/v1/files/usb/root/benchy.gcode.3mf", testToken, "")
	wantError(t, rec, http.StatusPreconditionFailed, codePreconditionFailed)
	if got := decodeError(t, rec).Reason; got != "file_in_use" {
		t.Fatalf("reason = %q", got)
	}
	up := r.put("/api/v1/files/usb/benchy.gcode.3mf?overwrite=true", sliced3MF(t, true), nil)
	wantError(t, up, http.StatusPreconditionFailed, codePreconditionFailed)
	if got := decodeError(t, up).Reason; got != "file_in_use" {
		t.Fatalf("upload reason = %q", got)
	}
	if !r.mem.has("/benchy.gcode.3mf") {
		t.Fatal("the printing file was touched")
	}
	r.ps.Store(&files.PrintState{})
	if rec := do(r.h, http.MethodDelete, "/api/v1/files/usb/root/benchy.gcode.3mf", testToken, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("after the print: %d", rec.Code)
	}
}

func TestFilesDeleteOfOtherKindsIsRefused(t *testing.T) {
	r := newFilesRig(t)
	r.mem.files["/notes.txt"] = []byte("a")
	wantError(t, do(r.h, http.MethodDelete, "/api/v1/files/usb/root/notes.txt", testToken, ""), http.StatusBadRequest, codeInvalidRequest)
	if !r.mem.has("/notes.txt") {
		t.Fatal("deleted")
	}
}

func TestMetaAndThumbnailAreRateLimitedPerClient(t *testing.T) {
	r := newFilesRig(t)
	paths := []string{"/api/v1/files/usb/root/nope.3mf/meta", "/api/v1/files/usb/root/nope.3mf/plates/1/thumbnail.png"}
	var limited int
	for i := range heavyRequests + 10 {
		rec := r.get(paths[i%2])
		if rec.Code == http.StatusTooManyRequests {
			limited++
			if rec.Header().Get("Retry-After") == "" || decodeError(t, rec).Code != codeRateLimited {
				t.Fatalf("limit response = %d %s", rec.Code, rec.Body.String())
			}
		}
	}
	if limited != 10 {
		t.Fatalf("limited %d requests, want 10 beyond the allowance of %d", limited, heavyRequests)
	}
	// other routes are not affected
	if rec := r.get("/api/v1/files"); rec.Code != http.StatusOK {
		t.Fatalf("listing limited: %d", rec.Code)
	}
}

func TestClientLimiterIsPerClientAndBounded(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	l := newClientLimiter(2, time.Second, func() time.Time { return now })
	for range 2 {
		if !l.allow("a") {
			t.Fatal("within allowance")
		}
	}
	if l.allow("a") || !l.allow("b") {
		t.Fatal("a must be limited, b must not")
	}
	now = now.Add(time.Second)
	if !l.allow("a") {
		t.Fatal("window did not reset")
	}
	for i := range maxTrackedClients * 2 {
		l.allow(fmt.Sprintf("c%d", i))
	}
	if len(l.byClient) > maxTrackedClients {
		t.Fatalf("tracking %d clients", len(l.byClient))
	}
	now = now.Add(time.Minute)
	l.allow("fresh")
	if len(l.byClient) > 2 {
		t.Fatalf("idle clients not pruned: %d", len(l.byClient))
	}
}
