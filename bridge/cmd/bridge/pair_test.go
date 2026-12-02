package main

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func decodePairing(t *testing.T, code string) map[string]string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(code)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPairingCodeWithAccessToken(t *testing.T) {
	code, err := pairingCode("https://bridge.example.com/", "tok", strings.NewReader(`{"client_id":"id.access","client_secret":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	m := decodePairing(t, code)
	if m["url"] != "https://bridge.example.com" || m["token"] != "tok" || m["cf_id"] != "id.access" || m["cf_secret"] != "s" {
		t.Fatalf("payload = %v", m)
	}
}

func TestPairingCodeWithoutAccessToken(t *testing.T) {
	code, err := pairingCode("http://192.168.1.5:8080", "tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	if m := decodePairing(t, code); len(m) != 2 {
		t.Fatalf("payload = %v, want only url and token", m)
	}
}

func TestPairingCodeRejects(t *testing.T) {
	cases := []struct {
		name, url, access string
	}{
		{"no scheme", "bridge.example.com", ""},
		{"ftp", "ftp://bridge.example.com", ""},
		{"credentials", "https://u:p@bridge.example.com", ""},
		{"query", "https://bridge.example.com?x=1", ""},
		{"half token", "https://bridge.example.com", `{"client_id":"id"}`},
		{"not json", "https://bridge.example.com", `nope`},
		{"too large", "https://bridge.example.com", strings.Repeat(" ", maxAccessFile+1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var access *strings.Reader
			if c.access != "" {
				access = strings.NewReader(c.access)
			}
			var err error
			if access != nil {
				_, err = pairingCode(c.url, "tok", access)
			} else {
				_, err = pairingCode(c.url, "tok", nil)
			}
			if err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
