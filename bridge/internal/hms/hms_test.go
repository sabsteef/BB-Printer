package hms

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixturePackage builds a tiny text package for model "094" with made-up texts.
func fixturePackage(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("094/hms.json")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(w, `{"result":0,"data":{
	  "device_hms":{"ver":1,
	    "en":[{"ecode":"0500030000020070","intro":"EN hms text"},{"ecode":"0700200000030001","intro":"EN only"}],
	    "nl":[{"ecode":"0500030000020070","intro":"NL hms tekst"}]},
	  "device_error":{"ver":1,"en":[{"ecode":"0502C03D","intro":"EN error text"}]}}}`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCodesAndSeverity(t *testing.T) {
	if got := HMSCode(0x05000300, 0x00020070); got != "0500030000020070" {
		t.Errorf("HMSCode = %s", got)
	}
	if got := ErrorCode(0x0502C03D); got != "0502C03D" {
		t.Errorf("ErrorCode = %s", got)
	}
	if got := WikiCode("0500030000020070"); got != "0500_0300_0002_0070" {
		t.Errorf("WikiCode = %s", got)
	}
	for code, want := range map[int64]Severity{0x00010000: SeverityFatal, 0x00020070: SeveritySerious, 0x00030001: SeverityCommon, 0x00040000: SeverityInfo, 0x00090000: SeverityUnknown} {
		if got := severityOf(code); got != want {
			t.Errorf("severityOf(%#x) = %s, want %s", code, got, want)
		}
	}
}

func TestCatalogLanguageFallback(t *testing.T) {
	cat, err := Open(fixturePackage(t), "1")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		kind  Kind
		lang  string
		ecode string
		want  string
	}{
		{KindHMS, "nl", "0500030000020070", "NL hms tekst"},
		{KindHMS, "nl", "0700200000030001", "EN only"},
		{KindHMS, "de", "0500030000020070", "EN hms text"},
		{KindPrintError, "nl", "0502c03d", "EN error text"},
		{KindHMS, "nl", "FFFFFFFFFFFFFFFF", ""},
	}
	for _, tc := range cases {
		if got := cat.Text("094", tc.kind, tc.lang, tc.ecode); got != tc.want {
			t.Errorf("Text(%s,%s,%s) = %q, want %q", tc.kind, tc.lang, tc.ecode, got, tc.want)
		}
	}
	if got := cat.Text("999", KindHMS, "en", "0500030000020070"); got != "" {
		t.Errorf("unknown model should yield no text, got %q", got)
	}
}

func TestFromReport(t *testing.T) {
	state := map[string]any{"print": map[string]any{
		"hms":         []any{map[string]any{"attr": float64(0x05000300), "code": float64(0x00020070)}, map[string]any{"attr": "bad"}},
		"print_error": float64(0x0502C03D),
	}}
	lookup := func(kind Kind, ecode string) string { return string(kind) + ":" + ecode }

	got := FromReport(state, lookup)

	if len(got) != 2 {
		t.Fatalf("got %d messages, want 2: %+v", len(got), got)
	}
	if got[0].Code != "0500030000020070" || got[0].Severity != SeveritySerious || got[0].Text != "hms:0500030000020070" || got[0].WikiCode != "0500_0300_0002_0070" {
		t.Errorf("unexpected hms message %+v", got[0])
	}
	if got[1].Kind != KindPrintError || got[1].Code != "0502C03D" {
		t.Errorf("unexpected print_error message %+v", got[1])
	}
	if len(FromReport(map[string]any{"print": map[string]any{"print_error": float64(0)}}, lookup)) != 0 {
		t.Error("print_error 0 must not produce a message")
	}
}

func newTestStore(t *testing.T, dir string, pkg []byte, packageHost func(string) bool) (*Store, *int) {
	t.Helper()
	downloads := 0
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/GetTextPackage.php", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"result":0,"version":202611301633,"url":"%s/pkg.zip"}`, srv.URL)
	})
	mux.HandleFunc("/pkg.zip", func(w http.ResponseWriter, _ *http.Request) {
		downloads++
		w.Write(pkg)
	})
	s := NewStore(dir, slog.New(slog.DiscardHandler))
	s.serviceURL = srv.URL
	s.client = srv.Client()
	s.allowedHost = packageHost
	return s, &downloads
}

func TestStoreRefreshDownloadsOncePersistsAndReloads(t *testing.T) {
	dir := t.TempDir()
	s, downloads := newTestStore(t, dir, fixturePackage(t), func(string) bool { return true })
	// httptest serves plain http; the store requires https for downloads.
	s.allowedHost = func(string) bool { return true }

	err := s.Refresh(context.Background())
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("plain-http package URL must be refused, got %v", err)
	}
	if *downloads != 0 {
		t.Fatal("refused URL must not be downloaded")
	}
}

func TestStoreRefreshWithTLS(t *testing.T) {
	dir := t.TempDir()
	pkg := fixturePackage(t)
	downloads := 0
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	mux.HandleFunc("/GetTextPackage.php", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"result":0,"version":202611301633,"url":"%s/pkg.zip"}`, srv.URL)
	})
	mux.HandleFunc("/pkg.zip", func(w http.ResponseWriter, _ *http.Request) {
		downloads++
		w.Write(pkg)
	})
	s := NewStore(dir, slog.New(slog.DiscardHandler))
	s.serviceURL, s.client = srv.URL, srv.Client()
	s.allowedHost = func(host string) bool { return host == "127.0.0.1" }

	for range 2 {
		if err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if downloads != 1 {
		t.Fatalf("downloads = %d, want 1 (second refresh is up to date)", downloads)
	}
	if got := s.Catalog().Text("094", KindHMS, "nl", "0500030000020070"); got != "NL hms tekst" {
		t.Fatalf("catalog text = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, packageZipName)); err != nil {
		t.Fatal("package not persisted")
	}

	reloaded := NewStore(dir, slog.New(slog.DiscardHandler))
	if err := reloaded.loadCached(); err != nil || reloaded.Catalog().Version() != "202611301633" {
		t.Fatalf("cached package not reloaded: %v", err)
	}
}

func TestStoreRefusesForeignPackageHost(t *testing.T) {
	s, downloads := newTestStore(t, t.TempDir(), fixturePackage(t), func(string) bool { return false })
	if err := s.Refresh(context.Background()); err == nil {
		t.Fatal("package from a non-Bambu host must be refused")
	}
	if *downloads != 0 {
		t.Fatal("refused host must not be contacted for the package")
	}
}

func TestDefaultAllowedHosts(t *testing.T) {
	s := NewStore(t.TempDir(), slog.New(slog.DiscardHandler))
	for host, want := range map[string]bool{"public-cdn.bblmw.com": true, "e.bambulab.com": true, "bblmw.com.evil.net": false, "evil.com": false} {
		if got := s.allowedHost(host); got != want {
			t.Errorf("allowedHost(%s) = %v, want %v", host, got, want)
		}
	}
}
