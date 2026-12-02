package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validPrinter() Printer {
	return Printer{Host: "192.168.1.50", Serial: "0948AB123456789", AccessCode: "12345678"}
}

func TestFromEnvDefaults(t *testing.T) {
	cfg, err := FromEnv(envFrom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSO != nil || cfg.Listen != ":8080" || cfg.DataDir != "/data" || cfg.Token != "" || cfg.Go2RTC != nil {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	withCamera, err := FromEnv(envFrom(map[string]string{"BRIDGE_GO2RTC_URL": "http://go2rtc:1984"}))
	if err != nil || withCamera.Go2RTC == nil || withCamera.Go2RTC.Host != "go2rtc:1984" {
		t.Fatalf("go2rtc url not parsed: %+v %v", withCamera, err)
	}
}

func TestFromEnvRejectsInvalidValues(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"short token":             {"BRIDGE_TOKEN": "short"},
		"sso partial":             {"BRIDGE_SSO_GROUP": "operators"},
		"sso without idp id":      {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g"},
		"sso optional alone":      {"BRIDGE_SSO_GROUP_CLAIM": "groups"},
		"sso foreign host":        {"BRIDGE_SSO_TEAM_DOMAIN": "evil.example.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "idp-1"},
		"sso team with path":      {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com/x", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "idp-1"},
		"sso bad aud":             {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": "xyz", "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "idp-1"},
		"sso bad idp id":          {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "a b"},
		"sso unsupported claim":   {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "idp-1", "BRIDGE_SSO_GROUP_CLAIM": "custom.roles"},
		"sso tunnel aud equals":   {"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g", "BRIDGE_SSO_IDP_ID": "idp-1", "BRIDGE_SSO_TUNNEL_AUD": ssoAUD},
		"proxies garbage":         {"BRIDGE_TRUSTED_PROXIES": "not-an-ip"},
		"proxies trust everyone":  {"BRIDGE_TRUSTED_PROXIES": "0.0.0.0/0"},
		"go2rtc not http":         {"BRIDGE_GO2RTC_URL": "file:///etc/passwd"},
		"go2rtc with credentials": {"BRIDGE_GO2RTC_URL": "http://u:p@go2rtc:1984"},
		"go2rtc without host":     {"BRIDGE_GO2RTC_URL": "http://"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := FromEnv(envFrom(env)); err == nil {
				t.Error("expected error")
			}
		})
	}
}

const ssoAUD = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestFromEnvSSO(t *testing.T) {
	cfg, err := FromEnv(envFrom(map[string]string{
		"BRIDGE_SSO_TEAM_DOMAIN": "My-Team.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "printbridge",
		"BRIDGE_SSO_IDP_ID": "idp-1",
	}))
	if err != nil || cfg.SSO == nil || cfg.SSO.TeamDomain != "my-team.cloudflareaccess.com" || cfg.SSO.Group != "printbridge" ||
		cfg.SSO.IdPID != "idp-1" || cfg.SSO.GroupClaim != "groups" {
		t.Fatalf("sso not parsed: %+v %v", cfg.SSO, err)
	}
	cfg, err = FromEnv(envFrom(map[string]string{
		"BRIDGE_SSO_TEAM_DOMAIN": "t.cloudflareaccess.com", "BRIDGE_SSO_AUD": ssoAUD, "BRIDGE_SSO_GROUP": "g",
		"BRIDGE_SSO_IDP_ID": "idp-1", "BRIDGE_SSO_GROUP_CLAIM": "oidc_claims.groups",
	}))
	if err != nil || cfg.SSO.GroupClaim != "oidc_claims.groups" {
		t.Fatalf("group claim: %+v %v", cfg.SSO, err)
	}
}

func TestFromEnvTrustedProxies(t *testing.T) {
	cfg, err := FromEnv(envFrom(map[string]string{"BRIDGE_TRUSTED_PROXIES": "172.18.0.0/16, 10.0.0.5 ,::1"}))
	if err != nil || len(cfg.TrustedProxies) != 3 || cfg.TrustedProxies[1].Bits() != 32 {
		t.Fatalf("proxies: %v %v", cfg.TrustedProxies, err)
	}
}

func TestFromEnvIgnoresRemovedReadOnlyFlag(t *testing.T) {
	if _, err := FromEnv(envFrom(map[string]string{"BRIDGE_READ_ONLY": "maybe"})); err != nil {
		t.Fatalf("removed variable must not break startup: %v", err)
	}
}

func TestPrinterValidate(t *testing.T) {
	cases := map[string]func(*Printer){
		"missing host":        func(p *Printer) { p.Host = "" },
		"host with scheme":    func(p *Printer) { p.Host = "http://192.168.1.50" },
		"serial with slash":   func(p *Printer) { p.Serial = "ABC/../x" },
		"short access code":   func(p *Printer) { p.AccessCode = "123" },
		"access code symbols": func(p *Printer) { p.AccessCode = "sec;ret!" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := validPrinter()
			mutate(&p)
			err := p.Validate()
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), p.AccessCode) && p.AccessCode != "" {
				t.Errorf("error leaks access code: %v", err)
			}
		})
	}
	if err := validPrinter().Validate(); err != nil {
		t.Fatalf("valid printer rejected: %v", err)
	}
}

func TestPrinterHostMustBeLAN(t *testing.T) {
	cases := []struct {
		host string
		ok   bool
	}{
		{"10.0.0.5", true},
		{"10.255.255.255", true},
		{"172.16.0.1", true},
		{"172.31.255.254", true},
		{"192.168.1.50", true},
		{"fd00::5", true},
		{"fc00::1", true},
		{"fe80::1", true},
		{"printer.local", true},
		{"Printer.LAN", true},
		{"printer.home.arpa", true},
		{"a.b.local", true},
		{"11.0.0.1", false},
		{"172.15.0.1", false},
		{"172.32.0.1", false},
		{"192.169.0.1", false},
		{"8.8.8.8", false},
		{"127.0.0.1", false},
		{"0.0.0.0", false},
		{"169.254.169.254", false},
		{"::1", false},
		{"2001:db8::1", false},
		{"fec0::1", false},
		{"::ffff:10.0.0.5", false},
		{"localhost", false},
		{"example.com", false},
		{"local", false},
		{".local", false},
		{"evil.local.example.com", false},
		{"printer.lan.evil.com", false},
		{"notlocal", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			p := validPrinter()
			p.Host = tc.host
			if err := p.Validate(); (err == nil) != tc.ok {
				t.Fatalf("Validate(%q) = %v, want ok=%v", tc.host, err, tc.ok)
			}
		})
	}
}

func TestSaveAndLoadPrinter(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := LoadPrinter(dir); ok || err != nil {
		t.Fatalf("empty dir: ok=%v err=%v", ok, err)
	}
	if err := SavePrinter(dir, validPrinter()); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadPrinter(dir)
	if err != nil || !ok || got != validPrinter() {
		t.Fatalf("roundtrip: %+v ok=%v err=%v", got, ok, err)
	}
	assertMode0600(t, filepath.Join(dir, printerFile))

	bad := validPrinter()
	bad.Host = ""
	if err := SavePrinter(dir, bad); err == nil {
		t.Fatal("invalid printer must not be saved")
	}
}

func TestTokenGeneratedOnceAndPersisted(t *testing.T) {
	dir := t.TempDir()
	first, created, err := Token(dir, "")
	if err != nil || !created || len(first) < minTokenLength {
		t.Fatalf("first: %q created=%v err=%v", first, created, err)
	}
	assertMode0600(t, filepath.Join(dir, tokenFile))
	second, created, err := Token(dir, "")
	if err != nil || created || second != first {
		t.Fatalf("second call should reuse token: created=%v err=%v", created, err)
	}
	env := strings.Repeat("e", 32)
	if got, _, _ := Token(dir, env); got != env {
		t.Fatal("env token should take precedence")
	}
}

func assertMode0600(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("%s mode %v, want 0600", path, info.Mode().Perm())
	}
}

func TestPrintStartSwitch(t *testing.T) {
	for val, want := range map[string]bool{"": false, "0": false, "true": false, "1": true} {
		cfg, err := FromEnv(func(k string) string {
			if k == "BRIDGE_PRINT_START" {
				return val
			}
			return ""
		})
		if err != nil || cfg.PrintStart != want {
			t.Errorf("%q: %v %v", val, cfg.PrintStart, err)
		}
	}
}
