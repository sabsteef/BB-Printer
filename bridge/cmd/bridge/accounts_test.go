package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"bbprinter/internal/api"
	"bbprinter/internal/auth"
	"bbprinter/internal/config"
	"bbprinter/internal/printer"
)

var passwordLine = regexp.MustCompile(`: ([A-Z2-7]{20})\n$`)

func runCLI(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	return runCLIIn(t, dir, "", false, args...)
}

// runCLIIn runs a command with fake stdin; tty simulates a terminal (echo-off hook is a no-op).
func runCLIIn(t *testing.T, dir, stdin string, tty bool, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runAccountCommandIO(dir, args, accountIO{
		inRead: strings.NewReader(stdin), out: &out, isTTY: tty,
		noEcho: func(fn func() error) error { return fn() },
	})
	return out.String(), err
}

const goodPW = "correct horse battery"

func TestUserCommands(t *testing.T) {
	dir := t.TempDir()
	out, err := runCLI(t, dir, "user", "add", "--generate", "owner")
	if err != nil || !passwordLine.MatchString(out) {
		t.Fatalf("add: %q %v", out, err)
	}
	password := passwordLine.FindStringSubmatch(out)[1]
	raw, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	if strings.Contains(string(raw), password) {
		t.Fatal("password stored in clear")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "users.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if _, err := runCLI(t, dir, "user", "add", "--generate", "owner"); err == nil {
		t.Fatal("duplicate add must fail")
	}
	out2, err := runCLI(t, dir, "user", "passwd", "--generate", "owner")
	if err != nil || !passwordLine.MatchString(out2) || passwordLine.FindStringSubmatch(out2)[1] == password {
		t.Fatalf("passwd: %q %v", out2, err)
	}
	if _, err := runCLI(t, dir, "user", "passwd", "ghost"); err == nil {
		t.Fatal("passwd of unknown user must fail")
	}
	list, err := runCLI(t, dir, "user", "list")
	if err != nil || list != "owner\n" {
		t.Fatalf("list: %q %v", list, err)
	}
	if strings.Contains(list, "pbkdf2") {
		t.Fatal("list must show names only")
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"user"}, {"user", "add"}, {"user", "remove", "x"}, {"device", "revoke"}, {"device", "x"}} {
		if _, err := runCLI(t, t.TempDir(), args...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// End to end: CLI creates the account, a device registers over HTTP, controls, and the CLI revokes it.
func TestRegisterControlAndRevokeEndToEnd(t *testing.T) {
	dir := t.TempDir()
	out, err := runCLI(t, dir, "user", "add", "--generate", "owner")
	if err != nil {
		t.Fatal(err)
	}
	password := passwordLine.FindStringSubmatch(out)[1]

	svc, err := auth.New(dir, auth.Options{})
	if err != nil {
		t.Fatal(err)
	}
	const bridgeToken = "bridge-token-bridge-token-bridge-xx"
	h := api.New(bridgeToken, svc, senderFunc(func(printer.Request) error { return nil }), printer.NewStore(), settingsStub{}, api.Options{}, slog.New(slog.DiscardHandler))
	call := func(method, path, device, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bridgeToken)
		if device != "" {
			req.Header.Set("X-Device-Token", device)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := call("POST", "/api/v1/commands", "", `{"action":"pause"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("control without device: %d", rec.Code)
	}
	if rec := call("POST", "/api/v1/auth/login", "", `{"username":"owner","password":"wrong","device_name":"phone"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	rec := call("POST", "/api/v1/auth/login", "", `{"username":"owner","password":"`+password+`","device_name":"phone"}`)
	var cred struct {
		DeviceID    string `json:"device_id"`
		DeviceToken string `json:"device_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cred); err != nil || rec.Code != 200 || cred.DeviceToken == "" {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("POST", "/api/v1/commands", cred.DeviceToken, `{"action":"pause"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("control with device: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("GET", "/api/v1/info", cred.DeviceToken, ""); !strings.Contains(rec.Body.String(), `"device_trusted":true`) {
		t.Fatalf("info: %s", rec.Body.String())
	}

	list, err := runCLI(t, dir, "device", "list")
	if err != nil || !strings.Contains(list, cred.DeviceID) || !strings.Contains(list, "phone") || !strings.Contains(list, "active") {
		t.Fatalf("device list: %q %v", list, err)
	}
	if strings.Contains(list, cred.DeviceToken) {
		t.Fatal("device list must not print tokens")
	}
	if _, err := runCLI(t, dir, "device", "revoke", cred.DeviceID); err != nil {
		t.Fatal(err)
	}
	rec = call("POST", "/api/v1/commands", cred.DeviceToken, `{"action":"pause"}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"device_revoked"`) {
		t.Fatalf("after revoke: %d %s", rec.Code, rec.Body.String())
	}
	if list, _ := runCLI(t, dir, "device", "list"); !strings.Contains(list, "revoked") {
		t.Fatalf("device list after revoke: %q", list)
	}
	if _, err := runCLI(t, dir, "device", "revoke", "doesnotexist"); err == nil {
		t.Fatal("unknown id must fail")
	}
}

type senderFunc func(printer.Request) error

func (f senderFunc) Send(r printer.Request) error { return f(r) }

type settingsStub struct{}

func (settingsStub) Printer() (config.Printer, bool) { return config.Printer{}, false }
func (settingsStub) Configure(config.Printer) error  { return nil }

func TestPasswordFromPipe(t *testing.T) {
	dir := t.TempDir()
	out, err := runCLIIn(t, dir, goodPW+"\n", false, "user", "add", "owner")
	if err != nil || strings.Contains(out, goodPW) {
		t.Fatalf("add: %q %v", out, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	if strings.Contains(string(raw), goodPW) {
		t.Fatal("password stored in clear")
	}
	users, _ := auth.OpenUsers(dir)
	if _, ok := users.Lookup("owner"); !ok {
		t.Fatal("account missing")
	}
	out, err = runCLIIn(t, dir, "another long password", false, "user", "passwd", "owner")
	if err != nil || strings.Contains(out, "another") {
		t.Fatalf("passwd: %q %v", out, err)
	}
}

func TestPasswordTooShortOrMissing(t *testing.T) {
	dir := t.TempDir()
	if out, err := runCLIIn(t, dir, "short\n", false, "user", "add", "owner"); err == nil || strings.Contains(out+err.Error(), "short\n") {
		t.Fatalf("short: %q %v", out, err)
	}
	if _, err := runCLIIn(t, dir, "", false, "user", "add", "owner"); err == nil {
		t.Fatal("empty stdin must fail")
	}
	if list, _ := runCLI(t, dir, "user", "list"); list != "" {
		t.Fatalf("no account must be created: %q", list)
	}
}

func TestPasswordTTYPromptAndMismatch(t *testing.T) {
	dir := t.TempDir()
	out, err := runCLIIn(t, dir, goodPW+"\n"+goodPW+"\n", true, "user", "add", "owner")
	if err != nil || !strings.Contains(out, "Wachtwoord:") || !strings.Contains(out, "Herhaal wachtwoord:") || strings.Contains(out, goodPW) {
		t.Fatalf("tty add: %q %v", out, err)
	}
	out, err = runCLIIn(t, dir, goodPW+"\nsomething else long\n", true, "user", "passwd", "owner")
	if err == nil || !strings.Contains(err.Error(), "match") || strings.Contains(out+err.Error(), goodPW) {
		t.Fatalf("mismatch: %q %v", out, err)
	}
}

func TestGenerateWarnsAndIgnoresStdin(t *testing.T) {
	out, err := runCLIIn(t, t.TempDir(), "ignored-password-xx\n", false, "user", "add", "--generate", "owner")
	if err != nil || !strings.Contains(out, "WARNING") || !passwordLine.MatchString(out) || strings.Contains(out, "ignored") {
		t.Fatalf("generate: %q %v", out, err)
	}
}
