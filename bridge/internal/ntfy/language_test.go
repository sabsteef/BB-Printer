package ntfy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuildTextsPerLanguage(t *testing.T) {
	cases := []struct {
		ev            Event
		lang          string
		title, bodyIn string
	}{
		{Event{Kind: KindPrintFinished, Job: "benchy"}, "nl", "Print klaar", "benchy"},
		{Event{Kind: KindPrintFinished, Job: "benchy"}, "en", "Print finished", "benchy"},
		{Event{Kind: KindPrintFailed, Stopped: true}, "nl", "Print gestopt", ""},
		{Event{Kind: KindPrintFailed, Stopped: true}, "en", "Print stopped", ""},
		{Event{Kind: KindHMSError, Code: "X1"}, "nl", "Printerfout", "Code X1"},
		{Event{Kind: KindHMSError, Code: "X1"}, "en", "Printer error", "Code X1"},
		{Event{Kind: KindFilamentRunout, Text: "empty", Code: "C"}, "en", "Filament ran out", "empty (C)"},
		{Event{Kind: KindNewDevice, Job: "iPhone"}, "nl", "Nieuw apparaat gekoppeld", "Apparaat: iPhone"},
		{Event{Kind: KindNewDevice, Job: "iPhone"}, "en", "New device paired", "Device: iPhone"},
		{Event{Kind: KindLockout, LockedFor: 5 * time.Minute}, "nl", "Inloggen vergrendeld", "Te veel mislukte inlogpogingen. Vergrendeld voor 5 min."},
		{Event{Kind: KindLockout, LockedFor: 5 * time.Minute}, "en", "Sign-in locked", "Too many failed sign-in attempts. Locked for 5 min."},
		{Event{Kind: KindPrintPaused}, "", "Print paused", ""},
		{Event{Kind: KindPrintPaused}, "fr", "Print paused", ""},
	}
	for _, c := range cases {
		m := c.ev.build(3, c.lang)
		if m.Title != c.title || m.Body != c.bodyIn {
			t.Errorf("%s/%q: got %q / %q, want %q / %q", c.ev.Kind, c.lang, m.Title, m.Body, c.title, c.bodyIn)
		}
	}
	if m := testMessage(3, "nl"); m.Title != "Testmelding" {
		t.Errorf("nl test title %q", m.Title)
	}
	if m := testMessage(3, "en"); m.Title != "Test notification" {
		t.Errorf("en test title %q", m.Title)
	}
}

func TestLanguageSettingRoundTripAndValidation(t *testing.T) {
	dir := t.TempDir()
	svc := NewService(Options{DataDir: dir})
	in := Input{Server: "https://ntfy.example.com", Topic: "pb", DefaultPriority: 3, Language: "nl"}
	v, err := svc.Put(in)
	if err != nil || v.Language != "nl" || svc.Language() != "nl" || svc.Get().Language != "nl" {
		t.Fatalf("put nl: %+v %v", v, err)
	}
	if again := NewService(Options{DataDir: dir}); again.Language() != "nl" {
		t.Fatalf("language not persisted: %q", again.Language())
	}
	in.Language = ""
	if v, err = svc.Put(in); err != nil || v.Language != "en" {
		t.Fatalf("empty must become en: %+v %v", v, err)
	}
	in.Language = "fr"
	if _, err = svc.Put(in); err == nil {
		t.Fatal("unknown language must be rejected")
	}
	raw, _ := json.Marshal(v)
	if !json.Valid(raw) || !strings.Contains(string(raw), `"language":"en"`) {
		t.Fatalf("view JSON lacks language: %s", raw)
	}
}

func TestStoredFileWithoutLanguageLoadsAsEnglish(t *testing.T) {
	dir := t.TempDir()
	old := `{"server":"https://ntfy.example.com","topic":"pb","default_priority":3,"events":{"print_finished":true},"attach_snapshot_on_finish":false}`
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{DataDir: dir})
	if !svc.Get().Configured || svc.Language() != "en" || svc.Get().Language != "en" {
		t.Fatalf("old file: %+v", svc.Get())
	}
}
