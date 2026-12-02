package apns

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderStoresSecretFileAndNeverReturnsKey(t *testing.T) {
	dir := t.TempDir()
	p, err := NewProvider(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Status(); ok || p.Sender() != nil {
		t.Fatal("fresh provider must be unconfigured")
	}
	s, _ := testSettings(t)
	if err := p.Configure(s); err != nil {
		t.Fatal(err)
	}
	st, ok := p.Status()
	if !ok || st.P8 != "" || st.KeyID != s.KeyID || st.BundleID != s.BundleID || st.Environment != s.Environment {
		t.Fatalf("status %+v", st)
	}
	if p.Sender() == nil || !p.Enabled() {
		t.Fatal("configured provider must expose a sender")
	}
	info, err := os.Stat(filepath.Join(dir, "apns.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("apns.json: %v %v", info, err)
	}

	reloaded, err := NewProvider(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Status(); !ok || reloaded.Sender() == nil {
		t.Fatal("settings did not survive a restart")
	}
	if err := reloaded.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.Status(); ok || reloaded.Sender() != nil {
		t.Fatal("clear must unconfigure")
	}
	if err := reloaded.Clear(); err != nil {
		t.Fatalf("clearing twice: %v", err)
	}
}

func TestProviderRejectsInvalidAndCorruptSettings(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProvider(dir, Options{})
	s, _ := testSettings(t)
	s.P8 = "-----BEGIN PRIVATE KEY-----\nsecretsecret\n-----END PRIVATE KEY-----"
	err := p.Configure(s)
	if err == nil || strings.Contains(err.Error(), "secretsecret") {
		t.Fatalf("invalid key: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "apns.json")); statErr == nil {
		t.Fatal("invalid settings must not be written")
	}

	for name, content := range map[string]string{"junk": "{not json", "invalid": `{"key_id":"x"}`} {
		d := t.TempDir()
		_ = os.WriteFile(filepath.Join(d, "apns.json"), []byte(content), 0o600)
		var logs strings.Builder
		p, err := NewProvider(d, Options{Log: slog.New(slog.NewTextHandler(&logs, nil))})
		if err != nil {
			t.Fatalf("%s: corrupt file must not stop the bridge: %v", name, err)
		}
		if _, ok := p.Status(); ok || p.Sender() != nil {
			t.Errorf("%s: push must be unconfigured", name)
		}
		if matches, _ := filepath.Glob(filepath.Join(d, "apns.json.corrupt-*")); len(matches) != 1 {
			t.Errorf("%s: file not kept aside", name)
		}
		if strings.Contains(logs.String(), "not json") || !strings.Contains(logs.String(), "kept_as") {
			t.Errorf("%s: log %q", name, logs.String())
		}
	}
}

func TestConfigureSameKeyKeepsProviderToken(t *testing.T) {
	p, _ := NewProvider(t.TempDir(), Options{})
	s, _ := testSettings(t)
	if err := p.Configure(s); err != nil {
		t.Fatal(err)
	}
	first := p.client.sign
	s.Environment = EnvProduction
	if err := p.Configure(s); err != nil {
		t.Fatal(err)
	}
	if p.client.sign != first {
		t.Fatal("same key must keep the cached signer")
	}
	if p.client.base != "https://api.push.apple.com" {
		t.Fatalf("environment not applied: %s", p.client.base)
	}
	other, _ := testSettings(t)
	if err := p.Configure(other); err != nil {
		t.Fatal(err)
	}
	if p.client.sign == first {
		t.Fatal("new key must get a new signer")
	}
	if p.Changed().IsZero() {
		t.Fatal("Changed not recorded")
	}
}
