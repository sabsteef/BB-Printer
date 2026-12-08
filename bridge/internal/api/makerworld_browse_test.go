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
	"time"

	"bbprinter/internal/makerworld"
	"bbprinter/internal/printer"
)

type fakeBrowse struct {
	fakeMW
	lastQuery string
	lastLogin makerworld.LoginRequest
	status    string
	lastWidth int
	detail    makerworld.Detail
}

func (f *fakeBrowse) Feed(_ context.Context, kind string, o, l int) (makerworld.Page, error) {
	return makerworld.Page{Items: []makerworld.Card{{ID: 1, Title: kind}}, Offset: o}, f.err
}
func (f *fakeBrowse) Search(_ context.Context, q, sort string, o, l int) (makerworld.Page, error) {
	f.lastQuery = q + "|" + sort
	return makerworld.Page{Items: []makerworld.Card{}}, f.err
}
func (f *fakeBrowse) Model(context.Context, int64) (makerworld.Detail, error) { return f.detail, f.err }
func (f *fakeBrowse) Favorites(context.Context, int, int) (makerworld.Page, error) {
	return makerworld.Page{Items: []makerworld.Card{}}, f.err
}
func (f *fakeBrowse) SetFavorite(context.Context, int64, bool) error { return f.err }
func (f *fakeBrowse) Image(_ context.Context, raw string, w int) (makerworld.Image, error) {
	f.lastWidth = w
	if f.err != nil {
		return makerworld.Image{}, f.err
	}
	return makerworld.Image{Type: "image/png", Data: []byte("PNG")}, nil
}
func (f *fakeBrowse) Navs(context.Context) ([]makerworld.Nav, error) {
	return []makerworld.Nav{{Key: "Foryou", Name: "For you"}}, f.err
}
func (f *fakeBrowse) Login(_ context.Context, r makerworld.LoginRequest) (string, error) {
	f.lastLogin = r
	return f.status, f.err
}
func (f *fakeBrowse) Logout() error { f.token = ""; return nil }

func browseServer(f *fakeBrowse, store *printer.Store) http.Handler {
	return New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{MakerWorld: f}, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestBrowseRoutesNeedDeviceLogin(t *testing.T) {
	h := browseServer(&fakeBrowse{status: "ok"}, printer.NewStore())
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/v1/makerworld/feed?kind=trending", ""},
		{"GET", "/api/v1/makerworld/search?q=a", ""},
		{"GET", "/api/v1/makerworld/models/1", ""},
		{"GET", "/api/v1/makerworld/favorites", ""},
		{"POST", "/api/v1/makerworld/favorites/1", ""},
		{"DELETE", "/api/v1/makerworld/favorites/1", ""},
		{"GET", "/api/v1/makerworld/images?url=x", ""},
		{"POST", "/api/v1/makerworld/login", `{"account":"a","password":"b"}`},
		{"DELETE", "/api/v1/makerworld/login", ""},
	} {
		if w := mwDo(h, c.method, c.path, c.body, false); w.Code != http.StatusForbidden {
			t.Errorf("%s %s without device token = %d", c.method, c.path, w.Code)
		}
	}
}

func TestBrowseValidation(t *testing.T) {
	h := browseServer(&fakeBrowse{}, printer.NewStore())
	for path, want := range map[string]int{
		"/api/v1/makerworld/feed?kind=trending":                   200,
		"/api/v1/makerworld/feed?kind=recommended&limit=30":       200,
		"/api/v1/makerworld/feed?kind=evil":                       400,
		"/api/v1/makerworld/feed?kind=category_400":               200,
		"/api/v1/makerworld/feed?kind=category_1234567":           400,
		"/api/v1/makerworld/navs":                                 200,
		"/api/v1/makerworld/feed":                                 400,
		"/api/v1/makerworld/feed?kind=trending&limit=31":          400,
		"/api/v1/makerworld/feed?kind=trending&offset=-1":         400,
		"/api/v1/makerworld/feed?kind=trending&offset=abc":        400,
		"/api/v1/makerworld/search?q=benchy&sort=likeCount":       200,
		"/api/v1/makerworld/search?q=":                            400,
		"/api/v1/makerworld/search?q=" + strings.Repeat("a", 400): 400,
		"/api/v1/makerworld/models/12":                            200,
		"/api/v1/makerworld/models/abc":                           400,
		"/api/v1/makerworld/models/0":                             400,
		"/api/v1/makerworld/models/99999999999999999":             400,
		"/api/v1/makerworld/models/1%2F..%2Fx":                    400,
	} {
		if w := mwDo(h, "GET", path, "", true); w.Code != want {
			t.Errorf("%s = %d want %d", path, w.Code, want)
		}
	}
}

func TestBrowseErrorMapping(t *testing.T) {
	for err, want := range map[error]int{
		makerworld.ErrInvalid: 400, makerworld.ErrNoToken: 412, makerworld.ErrNotFound: 404,
		makerworld.ErrRateLimited: 429, makerworld.ErrUpstream: 502, makerworld.ErrBadFile: 502,
	} {
		h := browseServer(&fakeBrowse{fakeMW: fakeMW{err: err}}, printer.NewStore())
		if w := mwDo(h, "GET", "/api/v1/makerworld/favorites", "", true); w.Code != want {
			t.Errorf("%v: %d want %d", err, w.Code, want)
		}
	}
}

func TestModelMarksH2DFromPrinterState(t *testing.T) {
	d := makerworld.Detail{ID: 1, Profiles: []makerworld.ProfileInfo{
		{InstanceID: 1, Compatibility: []makerworld.Compat{{Printer: "Bambu Lab H2D", NozzleDiameter: 0.4}}},
		{InstanceID: 2, Compatibility: []makerworld.Compat{{Printer: "Bambu Lab H2D", NozzleDiameter: 0.8}}},
	}}
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"device": map[string]any{"nozzle": map[string]any{"info": []any{
		map[string]any{"id": float64(0), "diameter": 0.8}, map[string]any{"id": float64(1), "diameter": 0.8}}}}}, time.Now())
	w := mwDo(browseServer(&fakeBrowse{detail: d}, store), "GET", "/api/v1/makerworld/models/1", "", true)
	var got makerworld.Detail
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("%d %v", w.Code, err)
	}
	if got.Profiles[0].H2DCompatible || !got.Profiles[0].NozzleMismatch || !got.Profiles[1].H2DCompatible || !got.H2DCompatible {
		t.Fatalf("flags: %+v", got.Profiles)
	}
}

func TestSearchSanitisesQuery(t *testing.T) {
	f := &fakeBrowse{}
	w := mwDo(browseServer(f, printer.NewStore()), "GET", "/api/v1/makerworld/search?q=%20bench%00y%0A&sort=hotScore", "", true)
	if w.Code != 200 || f.lastQuery != "benchy|hotScore" {
		t.Fatalf("%d %q", w.Code, f.lastQuery)
	}
}

func TestImageProxyHeaders(t *testing.T) {
	w := mwDo(browseServer(&fakeBrowse{}, printer.NewStore()), "GET", "/api/v1/makerworld/images?url=https://public-cdn.bblmw.com/a.png", "", true)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	w = mwDo(browseServer(&fakeBrowse{fakeMW: fakeMW{err: makerworld.ErrInvalid}}, printer.NewStore()), "GET", "/api/v1/makerworld/images?url=http://evil", "", true)
	if w.Code != 400 {
		t.Fatalf("refused image = %d", w.Code)
	}
}

func TestImageWidthParam(t *testing.T) {
	f := &fakeBrowse{}
	h := browseServer(f, printer.NewStore())
	if w := mwDo(h, "GET", "/api/v1/makerworld/images?url=https://public-cdn.bblmw.com/a.png&w=400", "", true); w.Code != 200 || f.lastWidth != 400 {
		t.Fatalf("%d %d", w.Code, f.lastWidth)
	}
	if w := mwDo(h, "GET", "/api/v1/makerworld/images?url=https://public-cdn.bblmw.com/a.png&w=123", "", true); w.Code != 400 {
		t.Fatalf("bad width = %d", w.Code)
	}
}

func TestLoginEndpoint(t *testing.T) {
	f := &fakeBrowse{status: "code_required"}
	h := browseServer(f, printer.NewStore())
	w := mwDo(h, "POST", "/api/v1/makerworld/login", `{"account":"me@example.com","password":"pw-123","code":"9"}`, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"code_required"`) || strings.Contains(w.Body.String(), "pw-123") ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if f.lastLogin.Account != "me@example.com" || f.lastLogin.Password != "pw-123" || f.lastLogin.Code != "9" {
		t.Fatalf("passed on: %+v", f.lastLogin)
	}
	if w := mwDo(h, "POST", "/api/v1/makerworld/login", `{"account":"a","password":"b","extra":1}`, true); w.Code != 400 {
		t.Fatalf("unknown field = %d", w.Code)
	}
	bad := browseServer(&fakeBrowse{fakeMW: fakeMW{err: makerworld.ErrBadCredentials}}, printer.NewStore())
	w = mwDo(bad, "POST", "/api/v1/makerworld/login", `{"account":"a","password":"secret-pw"}`, true)
	if w.Code != 422 || strings.Contains(w.Body.String(), "secret-pw") {
		t.Fatalf("bad credentials = %d %s", w.Code, w.Body)
	}
	for i := 0; i < 6; i++ {
		w = mwDo(h, "POST", "/api/v1/makerworld/login", `{"account":"a","password":"b"}`, true)
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("login not rate limited: %d", w.Code)
	}
}

func TestLogoutClearsToken(t *testing.T) {
	f := &fakeBrowse{fakeMW: fakeMW{token: "x"}}
	w := mwDo(browseServer(f, printer.NewStore()), "DELETE", "/api/v1/makerworld/login", "", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"token_set":false`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

var _ = httptest.NewRecorder

func TestLoginRateLimitIsPerDevice(t *testing.T) {
	h := browseServer(&fakeBrowse{status: "ok"}, printer.NewStore())
	do := func(dev string) int {
		r := httptest.NewRequest("POST", "/api/v1/makerworld/login", strings.NewReader(`{"account":"a","password":"b"}`))
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set(deviceTokenHeader, dev)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < mwLoginRequests; i++ {
		do(testDevice)
	}
	if do(testDevice) != http.StatusTooManyRequests {
		t.Fatal("device 1 not limited")
	}
	if c := do(testDevice2); c != 200 {
		t.Fatalf("device 2 shares the limit: %d", c)
	}
}

func TestLoginCooldownAfterFailures(t *testing.T) {
	now := time.Now()
	c := newLoginCooldown(func() time.Time { return now })
	for i := 0; i < loginMaxFailures-1; i++ {
		c.fail("d")
	}
	if c.blocked("d") != 0 {
		t.Fatal("blocked too early")
	}
	c.fail("d")
	if w := c.blocked("d"); w <= 14*time.Minute {
		t.Fatalf("lockout %v", w)
	}
	if c.blocked("other") != 0 {
		t.Fatal("other device blocked")
	}
	now = now.Add(loginCooldown + time.Second)
	if c.blocked("d") != 0 {
		t.Fatal("lockout did not end")
	}
	c.fail("d")
	c.reset("d")
	if c.fails["d"] != 0 {
		t.Fatal("reset failed")
	}
}

func TestLoginUnsupportedMapping(t *testing.T) {
	h := browseServer(&fakeBrowse{fakeMW: fakeMW{err: makerworld.ErrLoginUnsupported}}, printer.NewStore())
	w := mwDo(h, "POST", "/api/v1/makerworld/login", `{"account":"a","password":"b"}`, true)
	if w.Code != http.StatusNotImplemented || !strings.Contains(w.Body.String(), "login_unsupported") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
