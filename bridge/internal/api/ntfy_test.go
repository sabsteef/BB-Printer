package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/ntfy"
	"lanbridge/internal/printer"
)

const ntfySecret = "tk_NTFYSECRETVALUE"

type fakeNtfy struct {
	ntfy.Settings
	putErr  error
	testErr error
	tests   int
}

func (f *fakeNtfy) Enabled() bool  { return true }
func (f *fakeNtfy) Get() ntfy.View { return f.Settings.View() }
func (f *fakeNtfy) Put(in ntfy.Input) (ntfy.View, error) {
	if f.putErr != nil {
		return ntfy.View{}, f.putErr
	}
	tok := f.Token
	if in.Token != nil {
		tok = *in.Token
	}
	f.Settings = ntfy.Settings{Server: in.Server, Topic: in.Topic, Token: tok, DefaultPriority: in.DefaultPriority,
		Events: in.Events, AttachSnapshotOnFinish: in.AttachSnapshotOnFinish}
	return f.Settings.View(), nil
}
func (f *fakeNtfy) Delete() error { f.Settings = ntfy.Settings{}; return nil }
func (f *fakeNtfy) Test(context.Context) error {
	f.tests++
	return f.testErr
}

func newNtfyRig(t *testing.T) (http.Handler, *fakeNtfy, *bytes.Buffer) {
	t.Helper()
	svc := &fakeNtfy{}
	logs := &bytes.Buffer{}
	s := newServer(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Ntfy: svc},
		slog.New(slog.NewTextHandler(logs, nil)))
	s.limits.ntfy = newLimiter(1000, time.Minute) // the limit has its own test
	return s.handler, svc, logs
}

const ntfyBody = `{"server":"https://ntfy.example.com","topic":"pb","token":"` + ntfySecret + `","default_priority":3,` +
	`"events":{"print_finished":true,"hms_error":true},"attach_snapshot_on_finish":true}`

func TestNtfySettingsRoundTripNeverReturnsToken(t *testing.T) {
	h, _, logs := newNtfyRig(t)
	put := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	if put.Code != http.StatusOK || strings.Contains(put.Body.String(), ntfySecret) {
		t.Fatalf("put: %d %s", put.Code, put.Body)
	}
	get := doAs(h, http.MethodGet, "/api/v1/settings/ntfy", testToken, testDevice, "")
	var v map[string]any
	if err := json.Unmarshal(get.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get.Body.String(), ntfySecret) || v["token_set"] != true || v["configured"] != true {
		t.Fatalf("get: %s", get.Body)
	}
	if _, has := v["token"]; has {
		t.Fatal("GET has a token field")
	}
	ev, _ := v["events"].(map[string]any)
	if ev["print_finished"] != true || ev["print_started"] != false {
		t.Fatalf("events = %v", ev)
	}
	if strings.Contains(logs.String(), ntfySecret) {
		t.Fatal("token in logs")
	}
}

func TestNtfyPutTokenIsTriState(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	omitted := `{"server":"https://ntfy.example.com","topic":"pb2","default_priority":3,"events":{},"attach_snapshot_on_finish":false}`
	if rec := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, omitted); rec.Code != http.StatusOK || svc.Token != ntfySecret {
		t.Fatalf("omitted token must be kept: %d %q", rec.Code, svc.Token)
	}
}

func TestNtfyPutValidationAndStrictBody(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	for name, body := range map[string]string{
		"unknown field": `{"server":"https://a.example","topic":"pb","default_priority":3,"events":{},"x":1}`,
		"unknown event": `{"server":"https://a.example","topic":"pb","default_priority":3,"events":{"nope":true}}`,
		"trailing":      ntfyBody + `{}`,
		"not json":      `nope`,
		"wrong type":    `{"server":1}`,
	} {
		if rec := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	svc.putErr = &ntfy.ValidationError{Msg: "topic must be fine"}
	rec := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "topic must be fine") {
		t.Fatalf("validation: %d %s", rec.Code, rec.Body)
	}
	svc.putErr = errors.New("disk full " + ntfySecret)
	rec = do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "disk full") {
		t.Fatalf("storage error: %d %s", rec.Code, rec.Body)
	}
	huge := `{"server":"` + strings.Repeat("a", 5000) + `"}`
	if rec := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, huge); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge: %d", rec.Code)
	}
}

func TestNtfyDeleteAndAuth(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	if rec := do(h, http.MethodDelete, "/api/v1/settings/ntfy", testToken, ""); rec.Code != http.StatusNoContent || svc.Server != "" {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/api/v1/settings/ntfy", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("get without bearer: %d", rec.Code)
	}
	for _, m := range []string{http.MethodPut, http.MethodDelete} {
		if rec := doAs(h, m, "/api/v1/settings/ntfy", testToken, "", ntfyBody); rec.Code != http.StatusForbidden {
			t.Errorf("%s without device login: %d", m, rec.Code)
		}
	}
	if rec := doAs(h, http.MethodPost, "/api/v1/settings/ntfy/test", testToken, "", ""); rec.Code != http.StatusForbidden {
		t.Errorf("test without device login: %d", rec.Code)
	}
}

func TestNtfyTestRouteMapsErrorsAndIsRateLimited(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	if rec := do(h, http.MethodPost, "/api/v1/settings/ntfy/test", testToken, ""); rec.Code != http.StatusNoContent || svc.tests != 1 {
		t.Fatalf("test: %d", rec.Code)
	}
	if rec := do(h, http.MethodPost, "/api/v1/settings/ntfy/test", testToken, ""); rec.Code != http.StatusTooManyRequests || svc.tests != 1 {
		t.Fatalf("second test must be limited: %d", rec.Code)
	}
	for err, want := range map[error]struct {
		status int
		code   string
	}{
		ntfy.ErrNotConfigured:        {http.StatusConflict, codeNotConfigured},
		&ntfy.StatusError{Code: 401}: {http.StatusBadGateway, codeNotifyFailed},
	} {
		h, svc, _ := newNtfyRig(t)
		svc.testErr = err
		rec := do(h, http.MethodPost, "/api/v1/settings/ntfy/test", testToken, "")
		if rec.Code != want.status || decodeError(t, rec).Code != want.code {
			t.Errorf("%v: %d %s", err, rec.Code, rec.Body)
		}
	}
}

func TestNtfyRoutesAreOffWithoutService(t *testing.T) {
	h := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{}, slog.New(slog.DiscardHandler))
	if rec := doAs(h, http.MethodGet, "/api/v1/settings/ntfy", testToken, testDevice, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestNtfyMutatingRoutesAreGuarded(t *testing.T) {
	svc := &fakeNtfy{}
	s := newServer(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Ntfy: svc}, slog.New(slog.DiscardHandler))
	for _, want := range []string{"PUT /api/v1/settings/ntfy", "DELETE /api/v1/settings/ntfy", "POST /api/v1/settings/ntfy/test"} {
		if !slices.Contains(s.routes.patterns, want) || guardExempt[want] {
			t.Errorf("%s missing or exempt from the device-login guard", want)
		}
	}
}

func TestNtfySettingsWritesAreRateLimited(t *testing.T) {
	svc := &fakeNtfy{}
	h := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{Ntfy: svc}, slog.New(slog.DiscardHandler))
	var last int
	for range 6 {
		last = do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("sixth write: %d", last)
	}
}

func TestNtfyGetNeedsDeviceLogin(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	svc.Topic = "secret-topic"
	for name, device := range map[string]string{"missing": "", "unknown": "pbd_nope"} {
		rec := doAs(h, http.MethodGet, "/api/v1/settings/ntfy", testToken, device, "")
		if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != codeLoginRequired || strings.Contains(rec.Body.String(), "secret-topic") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestNtfyPutTokenRequiredHasOwnCode(t *testing.T) {
	h, svc, _ := newNtfyRig(t)
	svc.putErr = &ntfy.ValidationError{Code: ntfy.CodeTokenRequired, Msg: "token opnieuw invullen bij ander serveradres"}
	rec := do(h, http.MethodPut, "/api/v1/settings/ntfy", testToken, ntfyBody)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != "token_required" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
