package apns

import (
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func TestParseP8(t *testing.T) {
	_, good := newKey(t)
	if _, err := ParseP8(good); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	edDER, _ := x509.MarshalPKCS8PrivateKey(edPriv)
	p384 := newCurveKey(t, elliptic.P384())
	cases := map[string]string{
		"empty":     "",
		"garbage":   "not a pem",
		"wrongtype": strings.Replace(good, "PRIVATE KEY", "CERTIFICATE", 2),
		"ed25519":   string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edDER})),
		"p384":      p384,
		"toolarge":  good + strings.Repeat("\n", MaxP8Bytes),
		"badder":    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("xx")})),
	}
	for name, in := range cases {
		_, err := ParseP8(in)
		if err != ErrInvalidKey {
			t.Errorf("%s: err %v, want ErrInvalidKey", name, err)
		}
	}
}

func TestSettingsValidateAndHosts(t *testing.T) {
	s, _ := testSettings(t)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Topic() != "com.example.printbridge.push-type.liveactivity" {
		t.Fatalf("topic %q", s.Topic())
	}
	if s.Host() != "https://api.sandbox.push.apple.com" {
		t.Fatalf("host %q", s.Host())
	}
	s.Environment = EnvProduction
	if s.Host() != "https://api.push.apple.com" {
		t.Fatalf("host %q", s.Host())
	}
	bad := map[string]func(*Settings){
		"key_id":      func(x *Settings) { x.KeyID = "short" },
		"team_id":     func(x *Settings) { x.TeamID = "lowercase12" },
		"bundle_id":   func(x *Settings) { x.BundleID = "bad id!" },
		"environment": func(x *Settings) { x.Environment = "staging" },
		"p8":          func(x *Settings) { x.P8 = "nope" },
	}
	for name, mutate := range bad {
		c := s
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
