package api

import (
	"net/http"
	"strings"
	"testing"

	"bbprinter/internal/printer"
)

type warnFake struct {
	fakeSender
	warnings []string
}

func (f *warnFake) SendWarn(r printer.Request) ([]string, error) {
	f.sent = append(f.sent, r)
	return f.warnings, f.err
}

func TestCommandReturnsWarningsFromTheSendSnapshot(t *testing.T) {
	body := `{"action":"bed_temp","params":{"temp":60}}`
	for name, tc := range map[string]struct {
		warnings []string
		want     bool
	}{"with warning": {[]string{"temperature_change_during_print"}, true}, "none": {nil, false}} {
		rec := do(newTestServer(&warnFake{warnings: tc.warnings}, printer.NewStore()), http.MethodPost, "/api/v1/commands", testToken, body)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: status %d", name, rec.Code)
		}
		if got := strings.Contains(rec.Body.String(), "temperature_change_during_print"); got != tc.want {
			t.Errorf("%s: body %s", name, rec.Body.String())
		}
	}
}
