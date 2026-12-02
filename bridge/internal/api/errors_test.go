package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"lanbridge/internal/printer"
)

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) errorBody {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body is not JSON: %q", rec.Body.String())
	}
	return body
}

func TestErrorEnvelopeGolden(t *testing.T) {
	cases := []struct {
		name  string
		write func(http.ResponseWriter)
		want  string
	}{
		{"login required", func(w http.ResponseWriter) {
			writeErrorReason(w, http.StatusForbidden, codeLoginRequired, "missing", "login required")
		}, `{"error":"login required","code":"login_required","reason":"missing"}` + "\n"},
		{"with reason", func(w http.ResponseWriter) {
			writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "printer_busy", "precondition failed: printer_busy")
		}, `{"error":"precondition failed: printer_busy","code":"precondition_failed","reason":"printer_busy"}` + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.write(rec)
			if rec.Body.String() != tc.want {
				t.Fatalf("body %q, want %q", rec.Body.String(), tc.want)
			}
			if rec.Header().Get("Content-Type") != "application/json" {
				t.Fatal("error must be JSON")
			}
		})
	}
}

func TestSendErrorStatusAndCode(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
		reason string
	}{
		{printer.ErrInvalidAction, http.StatusBadRequest, codeInvalidAction, ""},
		{printer.ErrNotPublic, http.StatusBadRequest, codeNotPublic, ""},
		{printer.Precondition("not_connected"), http.StatusPreconditionFailed, codePreconditionFailed, "not_connected"},
		{printer.ErrTooSoon, http.StatusTooManyRequests, codeRateLimited, ""},
		{printer.ErrNotConfigured, http.StatusConflict, codeNotConfigured, ""},
		{errUnknown, http.StatusBadGateway, codePrinterUnavailable, ""},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeSendError(rec, tc.err)
			body := decodeError(t, rec)
			if rec.Code != tc.status || body.Code != tc.code || body.Reason != tc.reason || body.Error == "" {
				t.Fatalf("got %d %+v, want %d %s %q", rec.Code, body, tc.status, tc.code, tc.reason)
			}
		})
	}
}

func TestEveryResponseErrorHasACode(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	cases := []struct {
		method, path, token, body string
		status                    int
		code                      string
	}{
		{http.MethodGet, "/api/v1/state", "", "", http.StatusUnauthorized, codeUnauthorized},
		{http.MethodPut, "/api/v1/printer", testToken, `{}`, http.StatusBadRequest, codeInvalidRequest},
		{http.MethodPut, "/api/v1/printer", testToken, `x`, http.StatusTooManyRequests, codeRateLimited},
	}
	for _, tc := range cases {
		rec := do(h, tc.method, tc.path, tc.token, tc.body)
		if rec.Code != tc.status || decodeError(t, rec).Code != tc.code {
			t.Errorf("%s %s: %d %s, want %d %s", tc.method, tc.path, rec.Code, rec.Body.String(), tc.status, tc.code)
		}
	}
}
