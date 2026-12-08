package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"bbprinter/internal/config"
	"bbprinter/internal/hms"
	"bbprinter/internal/printer"
)

type fakeTexts struct{ calls []string }

func (f *fakeTexts) Text(model string, kind hms.Kind, lang, ecode string) string {
	f.calls = append(f.calls, model+"|"+string(kind)+"|"+lang)
	return "tekst " + ecode
}

func TestHMSEndpointResolvesTextsForPrinterModelAndLanguage(t *testing.T) {
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": map[string]any{
		"hms": []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)}},
	}}, time.Unix(1, 0))
	texts := &fakeTexts{}
	settings := &fakeSettings{p: config.Printer{Serial: "094000000000001"}, configured: true}
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, settings, Options{HMS: texts}, slog.New(slog.DiscardHandler))

	rec := do(h, http.MethodGet, "/api/v1/hms?lang=nl", testToken, "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body hmsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 1 || body.Messages[0].Text != "tekst 0500030000020070" {
		t.Fatalf("unexpected messages %+v", body.Messages)
	}
	if len(texts.calls) != 1 || texts.calls[0] != "094|hms|nl" {
		t.Fatalf("lookup called with %v, want model 094, lang nl", texts.calls)
	}
}

func TestHMSEndpointSanitizesLanguageAndReturnsEmptyList(t *testing.T) {
	texts := &fakeTexts{}
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": map[string]any{"print_error": float64(0x0502C03D)}}, time.Unix(1, 0))
	settings := &fakeSettings{p: config.Printer{Serial: "094000000000001"}, configured: true}
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, settings, Options{HMS: texts}, slog.New(slog.DiscardHandler))

	do(h, http.MethodGet, "/api/v1/hms?lang=../../etc", testToken, "")
	if texts.calls[0] != "094|print_error|en" {
		t.Fatalf("invalid lang must fall back to en, got %v", texts.calls)
	}

	empty := New(testToken, newFakeAuth(), &fakeSender{}, printer.NewStore(), &fakeSettings{}, Options{}, slog.New(slog.DiscardHandler))
	rec := do(empty, http.MethodGet, "/api/v1/hms", testToken, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"messages\":[]}\n" {
		t.Fatalf("expected empty list, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(empty, http.MethodGet, "/api/v1/hms", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("hms without token: %d", rec.Code)
	}
}

func TestHMSEndpointDefaultsToEnglishWhenLangAbsent(t *testing.T) {
	texts := &fakeTexts{}
	store := printer.NewStore()
	store.ApplyReport(map[string]any{"print": map[string]any{"print_error": float64(0x0502C03D)}}, time.Unix(1, 0))
	settings := &fakeSettings{p: config.Printer{Serial: "094000000000001"}, configured: true}
	h := New(testToken, newFakeAuth(), &fakeSender{}, store, settings, Options{HMS: texts}, slog.New(slog.DiscardHandler))

	do(h, http.MethodGet, "/api/v1/hms", testToken, "")
	if len(texts.calls) != 1 || texts.calls[0] != "094|print_error|en" {
		t.Fatalf("absent lang must default to en, got %v", texts.calls)
	}
}
