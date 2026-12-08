package api

import (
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

	"bbprinter/internal/auth"
	"bbprinter/internal/config"
	"bbprinter/internal/printer"
)

type fakeMgmt struct {
	*fakeAuth
	devices   []auth.DeviceInfo
	revoked   []string
	revokeErr error
	pwErr     error
	pwArgs    []string
	pwOthers  bool
}

func (f *fakeMgmt) ListDevices(token string) ([]auth.DeviceInfo, error) {
	out := make([]auth.DeviceInfo, len(f.devices))
	for i, d := range f.devices {
		d.Current = (token == testDevice && d.ID == "dev1") || (token == testDevice2 && d.ID == "dev2")
		out[i] = d
	}
	return out, nil
}

func (f *fakeMgmt) RevokeDevice(_ context.Context, id string) error {
	f.revoked = append(f.revoked, id)
	return f.revokeErr
}

func (f *fakeMgmt) ChangePassword(_ context.Context, token, cur, next string, others bool) error {
	f.pwArgs, f.pwOthers = []string{token, cur, next}, others
	return f.pwErr
}

func newMgmtServer(m *fakeMgmt, settings PrinterSettings, opts Options) http.Handler {
	return New(testToken, m, &fakeSender{}, printer.NewStore(), settings, opts, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func newMgmt() *fakeMgmt {
	t0 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	return &fakeMgmt{fakeAuth: newFakeAuth(), devices: []auth.DeviceInfo{
		{ID: "aaaaaaaaaaaa", Name: "iPhone", Method: "password", Created: t0, LastSeen: t0},
		{ID: "dev1", Name: "iPad", Method: "sso", Created: t0, LastSeen: t0},
	}}
}

func TestDevicesListNeedsDeviceLoginAndHidesSecrets(t *testing.T) {
	h := newMgmtServer(newMgmt(), &fakeSettings{}, Options{})
	rec := doAs(h, http.MethodGet, "/api/v1/devices", testToken, "", "")
	if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != codeLoginRequired {
		t.Fatalf("no device token: %d %s", rec.Code, rec.Body)
	}
	if rec := doAs(h, http.MethodGet, "/api/v1/devices", "", testDevice, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no bearer: %d", rec.Code)
	}
	if rec := doAs(h, http.MethodGet, "/api/v1/devices", testToken, testRevokedDevice, ""); decodeError(t, rec).Code != codeDeviceRevoked {
		t.Fatalf("revoked: %s", rec.Body)
	}
	rec = doAs(h, http.MethodGet, "/api/v1/devices", testToken, testDevice, "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "hash") || strings.Contains(rec.Body.String(), "token") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	var body struct {
		Devices []deviceView `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Devices) != 2 {
		t.Fatalf("decode: %v %s", err, rec.Body)
	}
	if body.Devices[0].Current || !body.Devices[1].Current || body.Devices[1].Method != "sso" {
		t.Fatalf("current flag wrong: %+v", body.Devices)
	}
}

func TestRevokeDevice(t *testing.T) {
	m := newMgmt()
	h := newMgmtServer(m, &fakeSettings{}, Options{})
	if rec := doAs(h, http.MethodDelete, "/api/v1/devices/aaaaaaaaaaaa", testToken, "", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("without device login: %d", rec.Code)
	}
	if rec := do(h, http.MethodDelete, "/api/v1/devices/aaaaaaaaaaaa", testToken, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	if len(m.revoked) != 1 || m.revoked[0] != "aaaaaaaaaaaa" {
		t.Fatalf("revoked = %v", m.revoked)
	}
	if rec := do(h, http.MethodDelete, "/api/v1/devices/..%2Fx", testToken, ""); rec.Code != http.StatusNotFound || len(m.revoked) != 1 {
		t.Fatalf("malformed id reached the backend: %d %v", rec.Code, m.revoked)
	}
	m.revokeErr = auth.ErrNoSuchDevice
	if rec := do(h, http.MethodDelete, "/api/v1/devices/bbbbbbbbbbbb", testToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	m.revokeErr = errors.New("disk full")
	if rec := do(h, http.MethodDelete, "/api/v1/devices/bbbbbbbbbbbb", testToken, ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("store error: %d", rec.Code)
	}
}

func TestManagementRoutesOffWithoutDeviceManager(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	if rec := doAs(h, http.MethodGet, "/api/v1/devices", testToken, testDevice, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("devices: %d", rec.Code)
	}
}

func TestChangePasswordMapping(t *testing.T) {
	body := `{"current":"old-password-1234","new":"new-password-1234","revoke_other_devices":true}`
	cases := []struct {
		name string
		err  error
		code int
		want string
	}{
		{"ok", nil, http.StatusNoContent, ""},
		{"wrong", auth.ErrInvalidCredentials, http.StatusUnauthorized, codeInvalidCredentials},
		{"locked", &auth.LockedError{RetryAfter: time.Minute}, http.StatusTooManyRequests, codeLocked},
		{"rate", auth.ErrRateLimited, http.StatusTooManyRequests, codeRateLimited},
		{"weak", &auth.WeakPasswordError{Reason: "too_short"}, http.StatusBadRequest, codeInvalidRequest},
		{"sso", auth.ErrNotLocalAccount, http.StatusForbidden, codeInvalidAction},
		{"revoked", auth.ErrDeviceRevoked, http.StatusForbidden, codeDeviceRevoked},
		{"boom", errors.New("x"), http.StatusInternalServerError, codeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newMgmt()
			m.pwErr = tc.err
			rec := do(newMgmtServer(m, &fakeSettings{}, Options{}), http.MethodPut, "/api/v1/users/me/password", testToken, body)
			if rec.Code != tc.code {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.code, rec.Body)
			}
			if tc.want != "" && decodeError(t, rec).Code != tc.want {
				t.Fatalf("code %s, want %s", decodeError(t, rec).Code, tc.want)
			}
			if tc.name == "weak" && decodeError(t, rec).Reason != "too_short" {
				t.Fatalf("reason missing: %s", rec.Body)
			}
			if strings.Contains(rec.Body.String(), "password-1234") {
				t.Fatalf("password echoed: %s", rec.Body)
			}
			if tc.name == "ok" && (m.pwArgs[0] != testDevice || m.pwArgs[1] != "old-password-1234" || !m.pwOthers) {
				t.Fatalf("args = %v %v", m.pwArgs, m.pwOthers)
			}
		})
	}
}

func TestChangePasswordValidationAndGuard(t *testing.T) {
	h := newMgmtServer(newMgmt(), &fakeSettings{}, Options{})
	for _, body := range []string{`{}`, `{"current":"x"}`, `{"current":"a","new":"b","extra":1}`, `nope`} {
		if rec := do(h, http.MethodPut, "/api/v1/users/me/password", testToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", body, rec.Code)
		}
	}
	if rec := doAs(h, http.MethodPut, "/api/v1/users/me/password", testToken, "", `{"current":"a","new":"b"}`); rec.Code != http.StatusForbidden {
		t.Errorf("no device login: %d", rec.Code)
	}
}

type fakeChecker struct {
	peer       printer.Peer
	hsErr      error
	authErr    error
	pinned     [][2]string
	authCalled []config.Printer
}

func (f *fakeChecker) Handshake(context.Context, string) (printer.Peer, error) {
	return f.peer, f.hsErr
}
func (f *fakeChecker) Authenticate(_ context.Context, p config.Printer, _ string) error {
	f.authCalled = append(f.authCalled, p)
	return f.authErr
}
func (f *fakeChecker) Pin(host, fp string) error {
	f.pinned = append(f.pinned, [2]string{host, fp})
	return nil
}

const fp1 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func checkServer(chk *fakeChecker, settings PrinterSettings) http.Handler {
	return newMgmtServer(newMgmt(), settings, Options{PrinterCheck: chk})
}

func TestCheckHandshakeStageSendsNoAccessCode(t *testing.T) {
	chk := &fakeChecker{peer: printer.Peer{Fingerprint: fp1, Pin: printer.PinNew}}
	h := checkServer(chk, &fakeSettings{})
	rec := do(h, http.MethodPost, "/api/v1/printer/check", testToken, `{"host":"10.0.0.9","serial":"0948AB123456789"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fp1) || !strings.Contains(rec.Body.String(), `"new_host"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(chk.authCalled) != 0 {
		t.Fatal("access code used before the fingerprint was confirmed")
	}
}

func TestCheckAuthStageUsesStoredCodeAndMapsErrors(t *testing.T) {
	settings := &fakeSettings{p: config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}, configured: true}
	body := `{"host":"10.0.0.5","serial":"0948AB123456789","fingerprint":"` + fp1 + `"}`
	cases := []struct {
		err    error
		code   int
		reason string
	}{
		{nil, http.StatusOK, ""},
		{printer.ErrAccessCodeRejected, http.StatusUnprocessableEntity, reasonAccessCodeRejected},
		{printer.ErrCertChanged, http.StatusConflict, reasonCertChanged},
		{printer.ErrUnreachable, http.StatusBadGateway, reasonUnreachable},
	}
	for _, tc := range cases {
		chk := &fakeChecker{authErr: tc.err, peer: printer.Peer{Fingerprint: fp1, Pin: printer.PinMatch}}
		rec := do(checkServer(chk, settings), http.MethodPost, "/api/v1/printer/check", testToken, body)
		if rec.Code != tc.code {
			t.Fatalf("%v: %d %s", tc.err, rec.Code, rec.Body)
		}
		if tc.reason != "" && decodeError(t, rec).Reason != tc.reason {
			t.Fatalf("reason %q, want %q", decodeError(t, rec).Reason, tc.reason)
		}
		if len(chk.authCalled) != 1 || chk.authCalled[0].AccessCode != "Ab12Cd34" {
			t.Fatalf("stored code not used: %+v", chk.authCalled)
		}
		if strings.Contains(rec.Body.String(), "Ab12Cd34") {
			t.Fatal("access code leaked")
		}
	}
}

func TestCheckNeverSendsStoredCodeToAnotherHostOrCertificate(t *testing.T) {
	settings := &fakeSettings{p: config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}, configured: true}
	rogue := `{"host":"10.0.0.99","serial":"0948AB123456789","fingerprint":"` + fp1 + `"}`
	chk := &fakeChecker{peer: printer.Peer{Fingerprint: fp1, Pin: printer.PinNew}}
	rec := do(checkServer(chk, settings), http.MethodPost, "/api/v1/printer/check", testToken, rogue)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Reason != reasonAccessCodeRequired || len(chk.authCalled) != 0 {
		t.Fatalf("other host: %d %s", rec.Code, rec.Body)
	}
	same := `{"host":"10.0.0.5","serial":"0948AB123456789","fingerprint":"` + fp1 + `"}`
	for name, peer := range map[string]printer.Peer{
		"mismatching pin":   {Fingerprint: fp1, Pin: printer.PinMismatch},
		"unpinned":          {Fingerprint: fp1, Pin: printer.PinNew},
		"other fingerprint": {Fingerprint: strings.Repeat("b", 64), Pin: printer.PinMatch},
	} {
		chk := &fakeChecker{peer: peer}
		rec := do(checkServer(chk, settings), http.MethodPost, "/api/v1/printer/check", testToken, same)
		if rec.Code != http.StatusConflict || len(chk.authCalled) != 0 {
			t.Fatalf("%s: %d %s called=%d", name, rec.Code, rec.Body, len(chk.authCalled))
		}
	}
	// An explicit code may go to a new host, over the fingerprint the user confirmed.
	chk = &fakeChecker{}
	explicit := `{"host":"10.0.0.99","serial":"0948AB123456789","access_code":"Zz99Yy88","fingerprint":"` + fp1 + `"}`
	if rec := do(checkServer(chk, settings), http.MethodPost, "/api/v1/printer/check", testToken, explicit); rec.Code != http.StatusOK || chk.authCalled[0].AccessCode != "Zz99Yy88" {
		t.Fatalf("explicit code: %d %s", rec.Code, rec.Body)
	}
}

func TestCheckValidationAndAvailability(t *testing.T) {
	h := checkServer(&fakeChecker{}, &fakeSettings{})
	for name, body := range map[string]string{
		"public host":   `{"host":"example.com","serial":"0948AB123456789"}`,
		"bad fp":        `{"host":"10.0.0.9","serial":"0948AB123456789","fingerprint":"xyz"}`,
		"no code":       `{"host":"10.0.0.9","serial":"0948AB123456789","fingerprint":"` + fp1 + `"}`,
		"unknown field": `{"host":"10.0.0.9","x":1}`,
	} {
		if rec := do(h, http.MethodPost, "/api/v1/printer/check", testToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	off := newMgmtServer(newMgmt(), &fakeSettings{}, Options{})
	if rec := do(off, http.MethodPost, "/api/v1/printer/check", testToken, `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("check without checker: %d", rec.Code)
	}
	if rec := doAs(h, http.MethodPost, "/api/v1/printer/check", testToken, "", `{}`); rec.Code != http.StatusForbidden {
		t.Errorf("check without device login: %d", rec.Code)
	}
}

func TestCheckIsRateLimited(t *testing.T) {
	h := checkServer(&fakeChecker{peer: printer.Peer{Fingerprint: fp1}}, &fakeSettings{})
	var last int
	for range 8 {
		last = do(h, http.MethodPost, "/api/v1/printer/check", testToken, `{"host":"10.0.0.9"}`).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("last = %d", last)
	}
}

func TestPutPrinterKeepsStoredCodeAndReportsIt(t *testing.T) {
	settings := &fakeSettings{p: config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}, configured: true}
	h := checkServer(&fakeChecker{peer: printer.Peer{Fingerprint: fp1, Pin: printer.PinMatch}}, settings)
	rec := do(h, http.MethodPut, "/api/v1/printer", testToken, `{"host":"10.0.0.5","serial":"0948AB1234567AA"}`)
	if rec.Code != http.StatusOK || settings.p.Serial != "0948AB1234567AA" || settings.p.AccessCode != "Ab12Cd34" {
		t.Fatalf("%d %s %+v", rec.Code, rec.Body, settings.p)
	}
	if !strings.Contains(rec.Body.String(), `"access_code_set":true`) || strings.Contains(rec.Body.String(), "Ab12Cd34") {
		t.Fatalf("view: %s", rec.Body)
	}
	if g := do(h, http.MethodGet, "/api/v1/printer", testToken, ""); !strings.Contains(g.Body.String(), `"access_code_set":true`) {
		t.Fatalf("get: %s", g.Body)
	}
	empty := checkServer(&fakeChecker{}, &fakeSettings{})
	rec = do(empty, http.MethodPut, "/api/v1/printer", testToken, `{"host":"10.0.0.6","serial":"0948AB123456789"}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Reason != reasonAccessCodeRequired {
		t.Fatalf("first setup without code: %d %s", rec.Code, rec.Body)
	}
	if g := do(empty, http.MethodGet, "/api/v1/printer", testToken, ""); !strings.Contains(g.Body.String(), `"access_code_set":false`) {
		t.Fatalf("get empty: %s", g.Body)
	}
}

func TestPutPrinterNeverReusesCodeForAnotherHostOrPin(t *testing.T) {
	stored := config.Printer{Host: "10.0.0.5", Serial: "0948AB123456789", AccessCode: "Ab12Cd34"}
	put := func(chk *fakeChecker, body string) (*httptest.ResponseRecorder, *fakeSettings) {
		settings := &fakeSettings{p: stored, configured: true}
		return do(checkServer(chk, settings), http.MethodPut, "/api/v1/printer", testToken, body), settings
	}
	match := &fakeChecker{peer: printer.Peer{Fingerprint: fp1, Pin: printer.PinMatch}}
	rec, settings := put(match, `{"host":"10.0.0.99","serial":"0948AB123456789","pin_sha256":"`+fp1+`"}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Reason != reasonAccessCodeRequired || settings.p != stored {
		t.Fatalf("host change without code: %d %s", rec.Code, rec.Body)
	}
	rec, settings = put(match, `{"host":"10.0.0.99","serial":"0948AB123456789","access_code":"Zz99Yy88"}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Reason != reasonPinRequired || settings.p != stored {
		t.Fatalf("host change without pin must not fall back to TOFU: %d %s", rec.Code, rec.Body)
	}
	rec, settings = put(match, `{"host":"10.0.0.99","serial":"0948AB123456789","access_code":"Zz99Yy88","pin_sha256":"`+fp1+`"}`)
	if rec.Code != http.StatusOK || settings.p.Host != "10.0.0.99" || settings.p.AccessCode != "Zz99Yy88" {
		t.Fatalf("explicit host change: %d %s", rec.Code, rec.Body)
	}
	for _, pin := range []printer.PinState{printer.PinMismatch, printer.PinNew} {
		chk := &fakeChecker{peer: printer.Peer{Fingerprint: fp1, Pin: pin}}
		rec, settings = put(chk, `{"host":"10.0.0.5","serial":"0948AB123456789","pin_sha256":"`+fp1+`"}`)
		if rec.Code != http.StatusConflict || settings.p != stored || len(chk.pinned) != 0 {
			t.Fatalf("stored code with %s pin: %d %s", pin, rec.Code, rec.Body)
		}
	}
}

func TestPutPrinterPinsConfirmedFingerprint(t *testing.T) {
	put := func(chk *fakeChecker, settings *fakeSettings, pin string) *httptest.ResponseRecorder {
		body := `{"host":"10.0.0.6","serial":"0948AB123456789","access_code":"Ab12Cd34","pin_sha256":"` + pin + `"}`
		return do(checkServer(chk, settings), http.MethodPut, "/api/v1/printer", testToken, body)
	}
	chk := &fakeChecker{peer: printer.Peer{Fingerprint: fp1}}
	settings := &fakeSettings{}
	if rec := put(chk, settings, fp1); rec.Code != http.StatusOK || len(chk.pinned) != 1 || chk.pinned[0] != [2]string{"10.0.0.6", fp1} {
		t.Fatalf("confirmed pin: %d %s %v", rec.Code, rec.Body, chk.pinned)
	}
	changed := &fakeChecker{peer: printer.Peer{Fingerprint: strings.Repeat("b", 64)}}
	settings = &fakeSettings{}
	if rec := put(changed, settings, fp1); rec.Code != http.StatusConflict || settings.configured || len(changed.pinned) != 0 {
		t.Fatalf("changed cert must block saving: %d %s", rec.Code, rec.Body)
	}
	down := &fakeChecker{hsErr: printer.ErrUnreachable}
	if rec := put(down, &fakeSettings{}, fp1); rec.Code != http.StatusBadGateway {
		t.Fatalf("unreachable: %d", rec.Code)
	}
	if rec := put(chk, &fakeSettings{}, "nothex"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad fingerprint: %d", rec.Code)
	}
	noChecker := newMgmtServer(newMgmt(), &fakeSettings{}, Options{})
	rec := do(noChecker, http.MethodPut, "/api/v1/printer", testToken, `{"host":"10.0.0.6","serial":"0948AB123456789","access_code":"Ab12Cd34","pin_sha256":"`+fp1+`"}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Reason != reasonPinUnsupported {
		t.Fatalf("pin without checker: %d %s", rec.Code, rec.Body)
	}
}
