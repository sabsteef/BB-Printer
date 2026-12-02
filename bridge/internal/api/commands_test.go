package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"testing"

	"lanbridge/internal/printer"
)

var (
	errUnknown = errors.New("publish timed out")
	discardLog = slog.New(slog.DiscardHandler)
)

func TestCommandBodyForwardsParams(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantAction string
		wantParams string
	}{
		{"no params", `{"action":"pause"}`, "pause", ``},
		{"null params", `{"action":"pause","params":null}`, "pause", ``},
		{"null params with legacy level", `{"action":"speed","params":null,"level":3}`, "speed", `{"level":3}`},
		{"empty params", `{"action":"pause","params":{}}`, "pause", `{}`},
		{"speed", `{"action":"speed","params":{"level":3}}`, "speed", `{"level":3}`},
		{"light", `{"action":"light","params":{"node":"chamber_light","on":true}}`, "light", `{"node":"chamber_light","on":true}`},
		{"legacy speed", `{"action":"speed","level":3}`, "speed", `{"level":3}`},
		{"legacy light", `{"action":"light","node":"chamber_light","on":false}`, "light", `{"node":"chamber_light","on":false}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sender := &fakeSender{}
			rec := do(newTestServer(sender, printer.NewStore()), http.MethodPost, "/api/v1/commands", testToken, tc.body)
			if rec.Code != http.StatusAccepted || len(sender.sent) != 1 {
				t.Fatalf("status %d (%s)", rec.Code, rec.Body.String())
			}
			got := sender.sent[0]
			if got.Action != tc.wantAction || !sameJSON(t, got.Params, tc.wantParams) {
				t.Fatalf("forwarded %s %s, want %s %s", got.Action, got.Params, tc.wantAction, tc.wantParams)
			}
		})
	}
}

func TestCommandBodyRejectsMalformedInput(t *testing.T) {
	for name, body := range map[string]string{
		"params and legacy fields": `{"action":"speed","params":{"level":3},"level":3}`,
		"params not an object":     `{"action":"speed","params":3}`,
		"raw gcode field":          `{"action":"pause","gcode":"G28"}`,
		"two objects":              `{"action":"pause"}{"action":"stop"}`,
	} {
		t.Run(name, func(t *testing.T) {
			sender := &fakeSender{}
			rec := do(newTestServer(sender, printer.NewStore()), http.MethodPost, "/api/v1/commands", testToken, body)
			if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != codeInvalidRequest || len(sender.sent) != 0 {
				t.Fatalf("status %d %s, sent %v", rec.Code, rec.Body.String(), sender.sent)
			}
		})
	}
}

func TestMalformedBodyDoesNotEchoInternalError(t *testing.T) {
	rec := do(newTestServer(&fakeSender{}, printer.NewStore()), http.MethodPost, "/api/v1/commands", testToken,
		`{"action":"speed","params":{"level":3},"level":3}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Error != "invalid request body" {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

// buildingSender builds the MQTT payload like the printer client does, so wire bodies can be compared end to end.
type buildingSender struct{ payloads []map[string]any }

func (b *buildingSender) Send(r printer.Request) error {
	payload, err := printer.Build(r, 7)
	if err != nil {
		return err
	}
	b.payloads = append(b.payloads, payload)
	return nil
}

func TestLegacyFlatBodiesProduceSamePayloadAsParams(t *testing.T) {
	cases := []struct{ name, legacy, current string }{
		{"speed", `{"action":"speed","level":3}`, `{"action":"speed","params":{"level":3}}`},
		{"light off", `{"action":"light","node":"chamber_light","on":false}`, `{"action":"light","params":{"node":"chamber_light","on":false}}`},
		{"light on", `{"action":"light","node":"heatbed_light","on":true}`, `{"action":"light","params":{"node":"heatbed_light","on":true}}`},
		{"speed with null params", `{"action":"speed","params":null,"level":2}`, `{"action":"speed","params":{"level":2}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var payloads [2]map[string]any
			for i, body := range []string{tc.legacy, tc.current} {
				sender := &buildingSender{}
				rec := do(newTestServer(sender, printer.NewStore()), http.MethodPost, "/api/v1/commands", testToken, body)
				if rec.Code != http.StatusAccepted || len(sender.payloads) != 1 {
					t.Fatalf("body %s: status %d %s", body, rec.Code, rec.Body.String())
				}
				payloads[i] = sender.payloads[0]
			}
			if !reflect.DeepEqual(payloads[0], payloads[1]) {
				t.Fatalf("legacy %v != current %v", payloads[0], payloads[1])
			}
		})
	}
}

func TestPauseAlsoBypassesRateLimit(t *testing.T) {
	h := newTestServer(&fakeSender{}, printer.NewStore())
	for range 10 {
		do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"version"}`)
	}
	rec := do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"pause","params":{}}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pause must not be rate limited, got %d", rec.Code)
	}
	limited := do(h, http.MethodPost, "/api/v1/commands", testToken, `{"action":"resume"}`)
	if limited.Code != http.StatusTooManyRequests || decodeError(t, limited).Code != codeRateLimited {
		t.Fatalf("resume should be rate limited, got %d %s", limited.Code, limited.Body.String())
	}
}

func sameJSON(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	if want == "" {
		return len(got) == 0
	}
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal([]byte(want), &b) != nil {
		return false
	}
	ga, _ := json.Marshal(a)
	gb, _ := json.Marshal(b)
	return string(ga) == string(gb)
}
