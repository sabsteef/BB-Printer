package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newDevices(t *testing.T, clk *fakeClock) (*Devices, string) {
	t.Helper()
	dir := t.TempDir()
	d, err := OpenDevices(dir, clk.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d, dir
}

func TestDeviceIssueAuthenticateRevoke(t *testing.T) {
	clk := newClock()
	d, dir := newDevices(t, clk)

	dev, token, err := d.Issue("Alex's iPhone", MethodPassword, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "pbd_") || len(token) < 40 || dev.ID == "" || dev.TokenHash != "" {
		t.Fatalf("bad issue result: %+v %q", dev, token)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, devicesFile))
	if strings.Contains(string(raw), token) || strings.Contains(string(raw), strings.TrimPrefix(token, "pbd_")) {
		t.Fatal("devices.json must hold only the token hash")
	}
	if fi, _ := os.Stat(filepath.Join(dir, devicesFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("devices.json mode %v", fi.Mode())
	}

	got, err := d.Authenticate(token)
	if err != nil || got.ID != dev.ID || got.Name != "Alex's iPhone" || got.Method != MethodPassword {
		t.Fatalf("authenticate: %+v %v", got, err)
	}
	for _, bad := range []string{"", "pbd_", "pbd_" + strings.Repeat("A", 43), token + "x", strings.TrimPrefix(token, "pbd_"), strings.Repeat("a", 500)} {
		if _, err := d.Authenticate(bad); !errors.Is(err, ErrLoginRequired) {
			t.Errorf("token %q: %v", bad, err)
		}
	}

	if _, err := d.Revoke(dev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Authenticate(token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("revoked token: %v", err)
	}
	if _, err := d.Lookup(token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("revoked lookup: %v", err)
	}
	if _, err := d.Revoke(dev.ID); err != nil {
		t.Fatalf("second revoke must be idempotent: %v", err)
	}
	if _, err := d.Revoke("ffffffffffff"); !errors.Is(err, ErrNoSuchDevice) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestDeviceTokensAreUnique(t *testing.T) {
	d, _ := newDevices(t, newClock())
	seen := map[string]bool{}
	for range 20 {
		dev, token, err := d.Issue("x", MethodPassword, "owner")
		if err != nil || seen[token] || seen[dev.ID] {
			t.Fatalf("duplicate token or id: %v", err)
		}
		seen[token], seen[dev.ID] = true, true
	}
}

func TestDeviceCLIRevokeIsSeenByRunningServer(t *testing.T) {
	clk := newClock()
	server, dir := newDevices(t, clk)
	dev, token, _ := server.Issue("phone", MethodSSO, "a@example.org")
	if _, err := server.Authenticate(token); err != nil {
		t.Fatal(err)
	}
	cli, err := OpenDevices(dir, clk.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(time.Second)
	if _, err := cli.Revoke(dev.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Authenticate(token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("server must notice the revocation, got %v", err)
	}
}

func TestDeviceLastSeenIsThrottledToDisk(t *testing.T) {
	clk := newClock()
	d, dir := newDevices(t, clk)
	dev, token, _ := d.Issue("phone", MethodPassword, "owner")
	path := filepath.Join(dir, devicesFile)
	before, _ := os.ReadFile(path)

	clk.add(time.Minute)
	got, _ := d.Authenticate(token)
	if !got.LastSeen.After(dev.LastSeen) {
		t.Fatal("last_seen must advance in memory")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("a use within 10 minutes must not rewrite the file")
	}
	clk.add(11 * time.Minute)
	d.Authenticate(token)
	if after, _ := os.ReadFile(path); string(after) == string(before) {
		t.Fatal("last_seen must be flushed after 10 minutes")
	}
}

func TestDeviceLookupDoesNotTouch(t *testing.T) {
	clk := newClock()
	d, _ := newDevices(t, clk)
	dev, token, _ := d.Issue("phone", MethodPassword, "owner")
	clk.add(time.Hour)
	got, _ := d.Lookup(token)
	if !got.LastSeen.Equal(dev.LastSeen) {
		t.Fatal("Lookup must not record a use")
	}
}

func TestDeviceCapAndNameCleaning(t *testing.T) {
	d, _ := newDevices(t, newClock())
	for range maxActiveDevices {
		if _, _, err := d.Issue("x", MethodPassword, "u"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := d.Issue("x", MethodPassword, "u"); !errors.Is(err, ErrTooManyDevices) {
		t.Fatalf("cap: %v", err)
	}
	list, _ := d.List()
	if _, err := d.Revoke(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Issue("x", MethodPassword, "u"); err != nil {
		t.Fatalf("revoking must free a slot: %v", err)
	}

	cases := map[string]string{
		"":                       "unnamed device",
		"  \t\n ":                "unnamed device",
		"line\nbreak\ttab":       "linebreaktab",
		strings.Repeat("a", 100): strings.Repeat("a", 40),
		"\xff\xfe":               "unnamed device",
		"iPhone van Alex":        "iPhone van Alex",
		"\x1b[31mred\x1b[0m":     "[31mred[0m",
	}
	for in, want := range cases {
		if got := cleanDeviceName(in); got != want {
			t.Errorf("cleanDeviceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRevokedDevicesAreEventuallyPruned(t *testing.T) {
	clk := newClock()
	d, _ := newDevices(t, clk)
	dev, _, _ := d.Issue("old", MethodPassword, "u")
	d.Revoke(dev.ID)
	clk.add(revokedRetention + time.Hour)
	d.Issue("new", MethodPassword, "u") // any save prunes
	list, _ := d.List()
	if len(list) != 1 || list[0].Name != "new" {
		t.Fatalf("list after prune: %+v", list)
	}
}

func TestDevicesCorruptFileFailsLoudly(t *testing.T) {
	for name, content := range map[string]string{
		"not json": "[", "unknown field": `{"version":1,"devices":[],"x":1}`,
		"bad entry": `{"version":1,"devices":[{"id":"a","token_hash":"short"}]}`, "bad version": `{"version":3}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, devicesFile), []byte(content), 0o600)
			if _, err := OpenDevices(dir, nil, nil); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
