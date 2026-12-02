package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/auth"
	"lanbridge/internal/printer"
)

func newGuardServer(t *testing.T, fa *fakeAuth) *server {
	t.Helper()
	return newServer(testToken, fa, &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{}, discardLog)
}

func newHandler(fa *fakeAuth) http.Handler {
	return New(testToken, fa, &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{}, discardLog)
}

var wildcard = regexp.MustCompile(`\{[^}]*\}`)

// concretePath turns a mux pattern path into a requestable one.
func concretePath(pattern string) string {
	_, path, _ := strings.Cut(pattern, " ")
	return wildcard.ReplaceAllString(path, "x")
}

func TestGuardCoversEveryMutatingRoute(t *testing.T) {
	s := newGuardServer(t, newFakeAuth())
	// Routes a future feature lane might add; they must be covered without opting in.
	teapot := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	s.routes.Handle("POST /api/v1/future/{id}", teapot)
	s.routes.Handle("DELETE /api/v1/future/{id}", teapot)

	var guarded []string
	for _, pattern := range s.routes.patterns {
		method, _, _ := strings.Cut(pattern, " ")
		if isSafeMethod(method) || guardExempt[pattern] {
			continue
		}
		guarded = append(guarded, pattern)
		path := concretePath(pattern)

		unpaired := doAs(s.handler, method, path, "", testDevice, "{}")
		if unpaired.Code != http.StatusUnauthorized || decodeError(t, unpaired).Code != codeUnauthorized {
			t.Errorf("%s without bearer: %d %s", pattern, unpaired.Code, unpaired.Body.String())
		}
		noDevice := doAs(s.handler, method, path, testToken, "", "{}")
		if noDevice.Code != http.StatusForbidden || decodeError(t, noDevice).Code != codeLoginRequired {
			t.Errorf("%s without device token: %d %s", pattern, noDevice.Code, noDevice.Body.String())
		}
		bad := doAs(s.handler, method, path, testToken, "pbd_nope", "{}")
		if bad.Code != http.StatusForbidden || decodeError(t, bad).Code != codeLoginRequired {
			t.Errorf("%s with unknown device token: %d", pattern, bad.Code)
		}
		revoked := doAs(s.handler, method, path, testToken, testRevokedDevice, "{}")
		if revoked.Code != http.StatusForbidden || decodeError(t, revoked).Code != codeDeviceRevoked {
			t.Errorf("%s with revoked device token: %d %s", pattern, revoked.Code, revoked.Body.String())
		}
	}
	for _, want := range []string{"POST /api/v1/commands", "PUT /api/v1/printer", "POST /api/v1/future/{id}", "DELETE /api/v1/future/{id}"} {
		if !slices.Contains(guarded, want) {
			t.Errorf("route %q was not covered by the enumeration", want)
		}
	}
	if ok := doAs(s.handler, http.MethodPost, "/api/v1/future/7", testToken, testDevice, "{}"); ok.Code != http.StatusTeapot {
		t.Errorf("trusted device must reach new routes, got %d", ok.Code)
	}
}

func TestGuardExemptListIsExact(t *testing.T) {
	want := []string{"POST /api/v1/auth/login", "POST /api/v1/auth/logout", "POST /api/v1/auth/sso"}
	var got []string
	for k := range guardExempt {
		got = append(got, k)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("exempt list changed: %v", got)
	}
	// Every exempt entry is a registered route, and nothing else mutating works without a device token.
	s := newGuardServer(t, newFakeAuth())
	for k := range guardExempt {
		if !slices.Contains(s.routes.patterns, k) {
			t.Errorf("exempt entry %q is not a registered route", k)
		}
	}
	for _, pattern := range s.routes.patterns {
		method, _, _ := strings.Cut(pattern, " ")
		if isSafeMethod(method) || guardExempt[pattern] {
			continue
		}
		if rec := doAs(s.handler, method, concretePath(pattern), testToken, "", "{}"); rec.Code != http.StatusForbidden {
			t.Errorf("%s reachable without device token: %d", pattern, rec.Code)
		}
	}
}

func TestGuardTreatsUnusualMethodsAndPathVariantsAsMutating(t *testing.T) {
	h := newHandler(newFakeAuth())
	for _, m := range []string{http.MethodPatch, http.MethodTrace, "PROPFIND"} {
		if rec := doAs(h, m, "/api/v1/commands", testToken, "", "{}"); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", m, rec.Code)
		}
	}
	if rec := doAs(h, http.MethodPost, "/api/v1/auth/login/", testToken, "", "{}"); rec.Code != http.StatusForbidden {
		t.Errorf("login path variant must not be exempt: %d", rec.Code)
	}
}

func TestTrustedDeviceMayStopAndPause(t *testing.T) {
	sender := &fakeSender{}
	h := newTestServer(sender, printer.NewStore())
	for _, a := range []string{"pause", "stop", "resume"} {
		if rec := do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"`+a+`"}`); rec.Code != http.StatusAccepted {
			t.Errorf("%s: %d %s", a, rec.Code, rec.Body.String())
		}
	}
	if len(sender.sent) != 3 {
		t.Fatalf("sent %d, want 3", len(sender.sent))
	}
}

func TestUnreadableDeviceStoreFailsClosedWithReason(t *testing.T) {
	rec := doAs(newHandler(newFakeAuth()), http.MethodPost, "/api/v1/commands", testToken, testStoreDown, "{}")
	body := decodeError(t, rec)
	if rec.Code != http.StatusForbidden || body.Code != codeLoginRequired || body.Reason != "store_unavailable" {
		t.Fatalf("got %d %+v", rec.Code, body)
	}
	info := doAs(newHandler(newFakeAuth()), http.MethodGet, "/api/v1/info", testToken, testStoreDown, "")
	if !strings.Contains(info.Body.String(), `"device_trusted":false`) {
		t.Fatalf("info must not report trust: %s", info.Body.String())
	}
}

func TestInfoFields(t *testing.T) {
	fa := newFakeAuth()
	fa.methods = []string{"password", "sso"}
	h := newHandler(fa)
	for _, tc := range []struct {
		device  string
		trusted bool
	}{{"", false}, {"pbd_nope", false}, {testRevokedDevice, false}, {testDevice, true}} {
		rec := doAs(h, http.MethodGet, "/api/v1/info", testToken, tc.device, "")
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if m["device_trusted"] != tc.trusted {
			t.Errorf("device %q: device_trusted = %v", tc.device, m["device_trusted"])
		}
		if !slices.Equal(toStrings(m["login_methods"]), []string{"password", "sso"}) {
			t.Errorf("login_methods = %v", m["login_methods"])
		}
		if strings.Contains(rec.Body.String(), "read_only") {
			t.Errorf("read_only must be gone: %s", rec.Body.String())
		}
	}
	if rec := doAs(h, http.MethodGet, "/api/v1/info", "", testDevice, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("info without bearer: %d", rec.Code)
	}
}

func TestInfoFirmware(t *testing.T) {
	store := printer.NewStore()
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, &fakeSettings{}, Options{}, discardLog)
	get := func() map[string]any {
		var m map[string]any
		if err := json.Unmarshal(doAs(h, http.MethodGet, "/api/v1/info", testToken, "", "").Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if _, ok := get()["firmware"]; ok {
		t.Fatal("firmware must be absent before the printer answers")
	}
	store.ApplyReport(map[string]any{"info": map[string]any{"command": "get_version", "module": []any{
		map[string]any{"name": "ota", "sw_ver": "01.02.03.04"}}}}, time.Now())
	if got := get()["firmware"]; got != "01.02.03.04" {
		t.Fatalf("firmware = %v", got)
	}
}

func toStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, e := range list {
		out = append(out, e.(string))
	}
	return out
}

func TestLoginHandler(t *testing.T) {
	cases := []struct {
		name    string
		bearer  string
		body    string
		err     error
		status  int
		code    string
		retry   bool
		wantDev bool
	}{
		{"ok", testToken, `{"username":"owner","password":"pw","device_name":"iPhone"}`, nil, 200, "", false, true},
		{"no bearer", "", `{"username":"owner","password":"pw"}`, nil, 401, codeUnauthorized, false, false},
		{"invalid credentials", testToken, `{"username":"o","password":"x"}`, auth.ErrInvalidCredentials, 401, codeInvalidCredentials, false, false},
		{"locked", testToken, `{"username":"o","password":"x"}`, &auth.LockedError{RetryAfter: 90 * time.Second}, 429, codeLocked, true, false},
		{"rate limited", testToken, `{"username":"o","password":"x"}`, auth.ErrRateLimited, 429, codeRateLimited, true, false},
		{"device cap", testToken, `{"username":"o","password":"x"}`, auth.ErrTooManyDevices, 409, codeConflict, false, false},
		{"missing password", testToken, `{"username":"o"}`, nil, 400, codeInvalidRequest, false, false},
		{"unknown field", testToken, `{"username":"o","password":"x","admin":true}`, nil, 400, codeInvalidRequest, false, false},
		{"not json", testToken, `x`, nil, 400, codeInvalidRequest, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fa := newFakeAuth()
			fa.loginErr = tc.err
			rec := doAs(newHandler(fa), http.MethodPost, "/api/v1/auth/login", tc.bearer, "", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.code != "" && decodeError(t, rec).Code != tc.code {
				t.Fatalf("code %q, want %q", decodeError(t, rec).Code, tc.code)
			}
			if tc.retry && rec.Header().Get("Retry-After") == "" {
				t.Error("missing Retry-After")
			}
			if tc.wantDev {
				var body map[string]string
				_ = json.Unmarshal(rec.Body.Bytes(), &body)
				if body["device_id"] != "dev1" || body["device_token"] != "pbd_new" || len(body) != 2 {
					t.Fatalf("response %v", body)
				}
				if fa.lastLogin.DeviceName != "iPhone" {
					t.Fatalf("device name not passed: %+v", fa.lastLogin)
				}
			}
		})
	}
}

func TestLockedRetryAfterRoundsUp(t *testing.T) {
	fa := newFakeAuth()
	fa.loginErr = &auth.LockedError{RetryAfter: 1500 * time.Millisecond}
	rec := doAs(newHandler(fa), http.MethodPost, "/api/v1/auth/login", testToken, "", `{"username":"o","password":"x"}`)
	if rec.Header().Get("Retry-After") != "2" {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
}

func TestLogout(t *testing.T) {
	fa := newFakeAuth()
	h := newHandler(fa)
	if rec := doAs(h, http.MethodPost, "/api/v1/auth/logout", "", testDevice, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("logout without bearer: %d", rec.Code)
	}
	if rec := doAs(h, http.MethodPost, "/api/v1/auth/logout", testToken, testDevice, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", rec.Code)
	}
	if !slices.Equal(fa.loggedOut, []string{testDevice}) {
		t.Fatalf("logged out %v", fa.loggedOut)
	}
	if rec := doAs(h, http.MethodPost, "/api/v1/auth/logout", testToken, "boom", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("logout failure: %d", rec.Code)
	}
}

const (
	validChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	validNonce     = "nonce-nonce-nonce-0123456789"
)

func TestSSOStart(t *testing.T) {
	cases := []struct {
		name     string
		query    string
		err      error
		status   int
		code     string
		location string
	}{
		{"ok", "challenge=" + validChallenge + "&state=abc_DEF-1&nonce=" + validNonce, nil, 302, "", "printbridge://sso?code=code123&state=abc_DEF-1"},
		{"short challenge", "challenge=abc&state=s&nonce=" + validNonce, nil, 400, codeInvalidRequest, ""},
		{"missing state", "challenge=" + validChallenge + "&nonce=" + validNonce, nil, 400, codeInvalidRequest, ""},
		{"state with injection", "challenge=" + validChallenge + "&state=a%26code%3Dx&nonce=" + validNonce, nil, 400, codeInvalidRequest, ""},
		{"missing nonce", "challenge=" + validChallenge + "&state=s", nil, 400, codeInvalidRequest, ""},
		{"short nonce", "challenge=" + validChallenge + "&state=s&nonce=abc", nil, 400, codeInvalidRequest, ""},
		{"unavailable", "challenge=" + validChallenge + "&state=s&nonce=" + validNonce, auth.ErrSSOUnavailable, 503, codeSSOUnavailable, ""},
		{"denied", "challenge=" + validChallenge + "&state=s&nonce=" + validNonce, auth.ErrSSODenied, 403, codeSSODenied, ""},
		{"rate limited", "challenge=" + validChallenge + "&state=s&nonce=" + validNonce, auth.ErrRateLimited, 429, codeRateLimited, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fa := newFakeAuth()
			fa.ssoErr = tc.err
			req := httptest.NewRequest(http.MethodGet, "/sso/start?"+tc.query, nil)
			req.Header.Set(auth.AccessJWTHeader, "jwt.value.here")
			rec := httptest.NewRecorder()
			newHandler(fa).ServeHTTP(rec, req) // no bearer: the Access JWT is the credential
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.code != "" && decodeError(t, rec).Code != tc.code {
				t.Fatalf("code %q", decodeError(t, rec).Code)
			}
			if rec.Header().Get("Location") != tc.location {
				t.Fatalf("Location %q, want %q", rec.Header().Get("Location"), tc.location)
			}
			if tc.status == 302 && (fa.lastJWT != "jwt.value.here" || fa.lastChal != validChallenge || fa.lastNonce != validNonce || fa.lastKey != "client:192.0.2.1:1234") {
				t.Fatalf("service got jwt %q challenge %q", fa.lastJWT, fa.lastChal)
			}
		})
	}
}

func TestSSOExchange(t *testing.T) {
	verifier := strings.Repeat("a", 43)
	cases := []struct {
		name   string
		body   string
		err    error
		status int
		code   string
	}{
		{"ok", `{"code":"c","verifier":"` + verifier + `","nonce":"` + validNonce + `","device_name":"iPhone"}`, nil, 200, ""},
		{"bad verifier shape", `{"code":"c","verifier":"short","nonce":"` + validNonce + `"}`, nil, 400, codeInvalidRequest},
		{"missing nonce", `{"code":"c","verifier":"` + verifier + `"}`, nil, 400, codeInvalidRequest},
		{"invalid", `{"code":"c","verifier":"` + verifier + `","nonce":"` + validNonce + `"}`, auth.ErrInvalidCredentials, 401, codeInvalidCredentials},
		{"unavailable", `{"code":"c","verifier":"` + verifier + `","nonce":"` + validNonce + `"}`, auth.ErrSSOUnavailable, 503, codeSSOUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fa := newFakeAuth()
			fa.exchErr = tc.err
			rec := doAs(newHandler(fa), http.MethodPost, "/api/v1/auth/sso", testToken, "", tc.body)
			if rec.Code != tc.status || (tc.code != "" && decodeError(t, rec).Code != tc.code) {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
	if rec := doAs(newHandler(newFakeAuth()), http.MethodPost, "/api/v1/auth/sso", "", "", `{"code":"c","verifier":"`+verifier+`","nonce":"`+validNonce+`"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sso exchange needs pairing bearer: %d", rec.Code)
	}
}

func TestLoginPassesClientKeyToService(t *testing.T) {
	fa := newFakeAuth()
	rec := doAs(newHandler(fa), http.MethodPost, "/api/v1/auth/login", testToken, "", `{"username":"owner","password":"pw"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	if fa.lastKey != "client:192.0.2.1:1234" {
		t.Fatalf("login did not carry the client key: %q", fa.lastKey)
	}
}
