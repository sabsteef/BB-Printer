package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lanbridge/internal/makerworld"
	"lanbridge/internal/printer"
)

type fakeMW struct {
	token string
	err   error
}

func (f *fakeMW) Enabled() bool { return true }
func (f *fakeMW) Resolve(context.Context, string) (makerworld.Model, error) {
	return makerworld.Model{ModelID: 1, Title: "T", Profiles: []makerworld.Profile{{InstanceID: 7}}}, f.err
}
func (f *fakeMW) StartImport(int64) (makerworld.ImportJob, error) {
	return makerworld.ImportJob{ID: "m_1", State: "downloading"}, f.err
}
func (f *fakeMW) ImportStatus(id string) (makerworld.ImportJob, bool) {
	return makerworld.ImportJob{ID: id}, id == "m_1"
}
func (f *fakeMW) TokenSet() bool { return f.token != "" }
func (f *fakeMW) SetToken(t string) error {
	f.token = t
	return nil
}

func mwDo(h http.Handler, method, path, body string, device bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testToken)
	if device {
		r.Header.Set(deviceTokenHeader, testDevice)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func mwServer(f *fakeMW) http.Handler {
	return New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{MakerWorld: f}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestMakerWorldTokenIsWriteOnly(t *testing.T) {
	f := &fakeMW{}
	h := mwServer(f)
	if w := mwDo(h, "PUT", "/api/v1/settings/makerworld", `{"token":"sekret"}`, false); w.Code != http.StatusForbidden {
		t.Fatalf("PUT without device token = %d", w.Code)
	}
	w := mwDo(h, "PUT", "/api/v1/settings/makerworld", `{"token":"sekret"}`, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), "sekret") || !strings.Contains(w.Body.String(), `"token_set":true`) {
		t.Fatalf("PUT = %d %s", w.Code, w.Body)
	}
	if g := mwDo(h, "GET", "/api/v1/settings/makerworld", "", false); strings.Contains(g.Body.String(), "sekret") || g.Code != 200 {
		t.Fatalf("GET = %d %s", g.Code, g.Body)
	}
}

func TestMakerWorldRoutes(t *testing.T) {
	f := &fakeMW{}
	h := mwServer(f)
	if w := mwDo(h, "GET", "/api/v1/makerworld/models?url=https://makerworld.com/en/models/1", "", false); w.Code != http.StatusForbidden {
		t.Fatalf("resolve without device token = %d", w.Code)
	}
	if w := mwDo(h, "GET", "/api/v1/makerworld/models?url=https://makerworld.com/en/models/1", "", true); w.Code != 200 {
		t.Fatalf("resolve = %d", w.Code)
	}
	if w := mwDo(h, "POST", "/api/v1/makerworld/imports", `{"instance_id":7}`, false); w.Code != http.StatusForbidden {
		t.Fatalf("import without device token = %d", w.Code)
	}
	if w := mwDo(h, "POST", "/api/v1/makerworld/imports", `{"instance_id":7,"x":1}`, true); w.Code != 400 {
		t.Fatalf("unknown field = %d", w.Code)
	}
	if w := mwDo(h, "POST", "/api/v1/makerworld/imports", `{"instance_id":7}`, true); w.Code != 202 {
		t.Fatalf("import = %d", w.Code)
	}
	if w := mwDo(h, "GET", "/api/v1/makerworld/imports/m_1", "", false); w.Code != http.StatusForbidden {
		t.Fatalf("status without device token = %d", w.Code)
	}
	if w := mwDo(h, "GET", "/api/v1/makerworld/imports/nope", "", true); w.Code != 404 {
		t.Fatalf("status = %d", w.Code)
	}
}

func TestMakerWorldErrorMapping(t *testing.T) {
	for err, want := range map[error]int{
		makerworld.ErrBadURL: 400, makerworld.ErrNoToken: 412, makerworld.ErrTokenRejected: 412,
		makerworld.ErrNotFound: 404, makerworld.ErrBusy: 503, makerworld.ErrRateLimited: 429, makerworld.ErrUpstream: 502,
	} {
		w := mwDo(mwServer(&fakeMW{err: err}), "GET", "/api/v1/makerworld/models?url=x", "", true)
		if w.Code != want {
			t.Errorf("%v: %d want %d", err, w.Code, want)
		}
	}
}
