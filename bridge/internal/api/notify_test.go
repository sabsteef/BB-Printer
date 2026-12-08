package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"bbprinter/internal/apns"
	"bbprinter/internal/printer"
)

const (
	p8Marker = "SUPERSECRETKEYMATERIAL"
	validTok = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type tokenCall struct{ device, kind, activity, token string }

type fakeNotify struct {
	cfg       apns.Settings
	has       bool
	configErr error
	putErr    error
	puts      []tokenCall
	deleted   []tokenCall
	cleared   bool
	status    string
}

func (f *fakeNotify) Enabled() bool { return true }
func (f *fakeNotify) APNs() (apns.Settings, bool) {
	c := f.cfg
	c.P8 = ""
	return c, f.has
}
func (f *fakeNotify) APNsStatus() string { return f.status }
func (f *fakeNotify) ConfigureAPNs(s apns.Settings) error {
	if f.configErr != nil {
		return f.configErr
	}
	f.cfg, f.has = s, true
	return nil
}
func (f *fakeNotify) ClearAPNs() error { f.cleared, f.has = true, false; return nil }
func (f *fakeNotify) PutToken(d, k, a, t string) error {
	f.puts = append(f.puts, tokenCall{d, k, a, t})
	return f.putErr
}
func (f *fakeNotify) DeleteToken(d, a string) error {
	f.deleted = append(f.deleted, tokenCall{device: d, activity: a})
	return nil
}

type notifyRig struct {
	h    http.Handler
	svc  *fakeNotify
	logs *bytes.Buffer
}

func newNotifyRig(t *testing.T) *notifyRig {
	t.Helper()
	svc := &fakeNotify{}
	logs := &bytes.Buffer{}
	h := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Notify: svc},
		slog.New(slog.NewTextHandler(logs, nil)))
	return &notifyRig{h: h, svc: svc, logs: logs}
}

func validAPNsBody(t *testing.T) string {
	t.Helper()
	_, p8 := apnsTestKey(t)
	b, _ := json.Marshal(apns.Settings{KeyID: "ABC123DEFG", TeamID: "TEAM123456", BundleID: "com.example.app", Environment: "sandbox", P8: p8})
	return string(b)
}

func TestAPNsSettingsRoundTripNeverReturnsKey(t *testing.T) {
	r := newNotifyRig(t)
	if rec := do(r.h, http.MethodGet, "/api/v1/settings/apns", testToken, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("initial GET: %d %s", rec.Code, rec.Body)
	}
	rec := do(r.h, http.MethodPut, "/api/v1/settings/apns", testToken, validAPNsBody(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	var v apnsView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || !v.Configured || v.KeyID != "ABC123DEFG" || v.Environment != "sandbox" {
		t.Fatalf("PUT body %s", rec.Body)
	}
	get := do(r.h, http.MethodGet, "/api/v1/settings/apns", testToken, "")
	for _, body := range []string{rec.Body.String(), get.Body.String(), r.logs.String()} {
		if strings.Contains(body, "BEGIN") || strings.Contains(body, "p8") || strings.Contains(body, "PRIVATE") {
			t.Fatalf("key material or field leaked: %q", body)
		}
	}
	if !strings.Contains(get.Body.String(), `"bundle_id":"com.example.app"`) {
		t.Fatalf("GET %s", get.Body)
	}
	if del := do(r.h, http.MethodDelete, "/api/v1/settings/apns", testToken, ""); del.Code != http.StatusNoContent || !r.svc.cleared {
		t.Fatalf("DELETE: %d", del.Code)
	}
}

func TestAPNsSettingsRejectsBadInput(t *testing.T) {
	good := validAPNsBody(t)
	var m map[string]any
	_ = json.Unmarshal([]byte(good), &m)
	with := func(k string, v any) string {
		c := map[string]any{}
		for kk, vv := range m {
			c[kk] = vv
		}
		c[k] = v
		b, _ := json.Marshal(c)
		return string(b)
	}
	badP8 := "-----BEGIN PRIVATE KEY-----\n" + p8Marker + "\n-----END PRIVATE KEY-----"
	cases := map[string]struct {
		body string
		want int
	}{
		"unknown field":   {with("extra", 1), 400},
		"bad key id":      {with("key_id", "x"), 400},
		"bad environment": {with("environment", "dev"), 400},
		"bad bundle":      {with("bundle_id", "a b"), 400},
		"unparseable p8":  {with("p8", badP8), 400},
		"huge p8":         {with("p8", strings.Repeat("A", apns.MaxP8Bytes+1)), 413},
		"huge body":       {with("p8", strings.Repeat("A", maxAPNsBody)), 413},
		"not json":        {"{", 400},
		"trailing":        {good + "{}", 400},
	}
	for name, tc := range cases {
		r := newNotifyRig(t)
		rec := do(r.h, http.MethodPut, "/api/v1/settings/apns", testToken, tc.body)
		if rec.Code != tc.want {
			t.Errorf("%s: %d, want %d (%s)", name, rec.Code, tc.want, rec.Body)
		}
		if strings.Contains(rec.Body.String(), p8Marker) || strings.Contains(r.logs.String(), p8Marker) {
			t.Errorf("%s: key material leaked", name)
		}
		if r.svc.has {
			t.Errorf("%s: stored despite rejection", name)
		}
	}
}

func TestAPNsStoreFailureIsInternalAndQuiet(t *testing.T) {
	r := newNotifyRig(t)
	r.svc.configErr = errors.New("disk full")
	rec := do(r.h, http.MethodPut, "/api/v1/settings/apns", testToken, validAPNsBody(t))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestAPNsRoutesNeedBearerAndDeviceToken(t *testing.T) {
	r := newNotifyRig(t)
	body := validAPNsBody(t)
	if rec := do(r.h, http.MethodGet, "/api/v1/settings/apns", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET without bearer: %d", rec.Code)
	}
	if rec := doAs(r.h, http.MethodPut, "/api/v1/settings/apns", testToken, "", body); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT without device token: %d", rec.Code)
	}
	if rec := doAs(r.h, http.MethodDelete, "/api/v1/settings/apns", testToken, testRevokedDevice, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE with revoked device: %d", rec.Code)
	}
	if rec := doAs(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, "", `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("POST token without device token: %d", rec.Code)
	}
	if r.svc.has || len(r.svc.puts) != 0 {
		t.Fatal("unauthenticated call changed state")
	}
}

func TestPostTokenBindsToCallingDevice(t *testing.T) {
	r := newNotifyRig(t)
	start := do(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, `{"kind":"start","token":"`+strings.ToUpper(validTok)+`"}`)
	upd := do(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, `{"kind":"update","token":"`+validTok+`","activity_id":"ACT-1"}`)
	if start.Code != http.StatusNoContent || upd.Code != http.StatusNoContent {
		t.Fatalf("codes %d %d (%s %s)", start.Code, upd.Code, start.Body, upd.Body)
	}
	if len(r.svc.puts) != 2 {
		t.Fatalf("puts %+v", r.svc.puts)
	}
	if got := r.svc.puts[0]; got.device != "dev1" || got.kind != "start" || got.activity != "" {
		t.Fatalf("start call %+v", got)
	}
	if got := r.svc.puts[1]; got.device != "dev1" || got.kind != "update" || got.activity != "ACT-1" {
		t.Fatalf("update call %+v", got)
	}
}

func TestPostTokenValidation(t *testing.T) {
	long := strings.Repeat("a", 201)
	cases := map[string]string{
		"short token":    `{"kind":"start","token":"abcd"}`,
		"non-hex":        `{"kind":"start","token":"` + strings.Repeat("z", 64) + `"}`,
		"too long":       `{"kind":"start","token":"` + long + `"}`,
		"unknown kind":   `{"kind":"alert","token":"` + validTok + `"}`,
		"update no id":   `{"kind":"update","token":"` + validTok + `"}`,
		"update bad id":  `{"kind":"update","token":"` + validTok + `","activity_id":"../x"}`,
		"start with id":  `{"kind":"start","token":"` + validTok + `","activity_id":"x"}`,
		"unknown field":  `{"kind":"start","token":"` + validTok + `","device_id":"other"}`,
		"empty":          ``,
		"oversized body": `{"kind":"start","token":"` + validTok + `","pad":"` + strings.Repeat("a", maxTokenBody) + `"}`,
	}
	for name, body := range cases {
		r := newNotifyRig(t)
		rec := do(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, body)
		if rec.Code != http.StatusBadRequest || len(r.svc.puts) != 0 {
			t.Errorf("%s: %d puts=%d", name, rec.Code, len(r.svc.puts))
		}
	}
}

func TestPostTokenLimitAndErrors(t *testing.T) {
	r := newNotifyRig(t)
	r.svc.putErr = ErrTokenLimit
	rec := do(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, `{"kind":"update","token":"`+validTok+`","activity_id":"a"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), codeConflict) {
		t.Fatalf("limit: %d %s", rec.Code, rec.Body)
	}
	r.svc.putErr = errors.New("disk full")
	rec = do(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, `{"kind":"start","token":"`+validTok+`"}`)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Fatalf("store error: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(r.logs.String(), validTok) {
		t.Fatal("device token logged")
	}
}

func TestDeleteTokenIsScopedToCaller(t *testing.T) {
	r := newNotifyRig(t)
	if rec := do(r.h, http.MethodDelete, "/api/v1/live-activities/tokens/ACT-1", testToken, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if len(r.svc.deleted) != 1 || r.svc.deleted[0].device != "dev1" || r.svc.deleted[0].activity != "ACT-1" {
		t.Fatalf("deleted %+v", r.svc.deleted)
	}
	if rec := do(r.h, http.MethodDelete, "/api/v1/live-activities/tokens/bad%20id", testToken, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", rec.Code)
	}
}

func TestNotifyRoutesAreRateLimited(t *testing.T) {
	r := newNotifyRig(t)
	body := validAPNsBody(t)
	var last int
	for i := 0; i < 6; i++ {
		last = do(r.h, http.MethodPut, "/api/v1/settings/apns", testToken, body).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("6th PUT: %d, want 429", last)
	}
	tokenBody := `{"kind":"start","token":"` + validTok + `"}`
	post := func(device string) int {
		return doAs(r.h, http.MethodPost, "/api/v1/live-activities/tokens", testToken, device, tokenBody).Code
	}
	for i := 0; i < 30; i++ {
		if c := post(testDevice); c != http.StatusNoContent {
			t.Fatalf("POST %d: %d", i, c)
		}
	}
	if c := post(testDevice); c != http.StatusTooManyRequests {
		t.Fatalf("31st POST: %d, want 429", c)
	}
	// The limit is per device: another device is unaffected.
	if c := post(testDevice2); c != http.StatusNoContent {
		t.Fatalf("second device throttled by the first: %d", c)
	}
	if c := doAs(r.h, http.MethodDelete, "/api/v1/live-activities/tokens/a", testToken, testDevice, "").Code; c != http.StatusTooManyRequests {
		t.Fatalf("DELETE shares the device limit: %d", c)
	}
}

func TestNotifyRoutesAbsentWithoutBackend(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	if rec := do(h, http.MethodGet, "/api/v1/settings/apns", testToken, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("disabled feature: %d", rec.Code)
	}
}

func TestGetAPNsExposesSuspectedProblem(t *testing.T) {
	r := newNotifyRig(t)
	r.svc.status = "environment_mismatch_suspected"
	rec := do(r.h, http.MethodGet, "/api/v1/settings/apns", testToken, "")
	if !strings.Contains(rec.Body.String(), `"status":"environment_mismatch_suspected"`) {
		t.Fatalf("GET %s", rec.Body)
	}
}
