package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/auth"
	"lanbridge/internal/config"
)

const password = "a-long-admin-passphrase"

type rig struct {
	t         *testing.T
	dir       string
	h         http.Handler
	accounts  *auth.Service
	settings  *Store
	now       time.Time
	log       strings.Builder
	cookie    *http.Cookie
	busy      bool
	busyAfter int // the n-th check onwards reports busy when set
	checks    int
	restarts  int
	rotations int
	remote    string
	header    http.Header
	printer   *fakePrinter
	check     *fakeCheck
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), now: time.Now(), remote: "192.168.1.9:5000", header: http.Header{},
		printer: &fakePrinter{}, check: &fakeCheck{fingerprint: strings.Repeat("ab", 32)}}
	gate, err := auth.New(filepath.Join(r.dir, "admin"), auth.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.accounts, err = auth.New(r.dir, auth.Options{}); err != nil {
		t.Fatal(err)
	}
	if r.settings, err = OpenStore(filepath.Join(r.dir, "admin")); err != nil {
		t.Fatal(err)
	}
	r.h, err = New(Options{
		Gate: gate, Accounts: r.accounts, Settings: r.settings, Running: config.Config{PrintStart: true},
		Pair:        func(u, id, secret string) (string, error) { return "CODE|" + u + "|" + id + "|" + secret, nil },
		RotateToken: func() error { r.rotations++; return nil },
		Restart:     func() { r.restarts++ }, Busy: func() bool {
			r.checks++
			return r.busy || (r.busyAfter > 0 && r.checks > r.busyAfter)
		},
		Log: slog.New(slog.NewTextHandler(&r.log, nil)), Now: func() time.Time { return r.now },
		Printer: r.printer, Check: r.check,
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rig) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	r.t.Helper()
	req := httptest.NewRequest(method, "https://nas.local:8443"+path, strings.NewReader(form.Encode()))
	req.RemoteAddr = r.remote
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	if r.cookie != nil {
		req.AddCookie(r.cookie)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, req)
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName && c.MaxAge >= 0 {
			r.cookie = c
		}
	}
	return w
}

func signedIn(t *testing.T) *rig {
	r := newRig(t)
	w := r.do("POST", "/setup", url.Values{"password": {password}, "again": {password}})
	if w.Code != http.StatusSeeOther || r.cookie == nil {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	return r
}

func TestSetupWorksOnce(t *testing.T) {
	r := newRig(t)
	for name, form := range map[string]url.Values{
		"short":    {"password": {"short"}, "again": {"short"}},
		"mismatch": {"password": {password}, "again": {password + "x"}},
	} {
		if w := r.do("POST", "/setup", form); w.Code != http.StatusUnprocessableEntity || r.cookie != nil {
			t.Fatalf("%s: %d", name, w.Code)
		}
	}
	r.header = http.Header{"Sec-Fetch-Site": {"cross-site"}}
	if w := r.do("POST", "/setup", url.Values{"password": {password}, "again": {password}}); w.Code != http.StatusForbidden {
		t.Fatalf("setup from another site: %d", w.Code)
	}
	r.header = nil
	if w := r.do("POST", "/setup", url.Values{"password": {password}, "again": {password}}); w.Code != http.StatusSeeOther || r.cookie == nil {
		t.Fatalf("setup: %d", w.Code)
	}
	r.cookie = nil
	r.do("POST", "/setup", url.Values{"password": {"another-passphrase"}, "again": {"another-passphrase"}})
	if r.cookie != nil {
		t.Fatal("setup worked twice")
	}
	if w := r.do("POST", "/login", url.Values{"admin_password": {password}}); w.Code != http.StatusSeeOther || r.cookie == nil {
		t.Fatalf("login: %d", w.Code)
	}
}

func TestRemovedAccountDoesNotReopenSetupWhileRunning(t *testing.T) {
	r := signedIn(t)
	if err := auth.RemoveAllUsers(filepath.Join(r.dir, "admin")); err != nil {
		t.Fatal(err)
	}
	r.cookie = nil
	if r.do("POST", "/setup", url.Values{"password": {password}, "again": {password}}); r.cookie != nil {
		t.Fatal("setup reopened")
	}
}

func TestCookieIsHardened(t *testing.T) {
	c := signedIn(t).cookie
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" {
		t.Fatalf("cookie %+v", c)
	}
}

func TestEveryActionNeedsASession(t *testing.T) {
	r := signedIn(t)
	r.cookie = nil
	for _, path := range []string{"/logout", "/users/add", "/users/password", "/devices/revoke", "/pairing/settings", "/pairing/code", "/switches", "/token/rotate", "/restart", "/password"} {
		w := r.do("POST", path, url.Values{"admin_password": {password}, "name": {"intruder"}, "password": {password}, "again": {password}, "url": {"https://evil.example.com"}})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	if len(r.accounts.UserNames()) != 0 || r.settings.Get() != (Settings{}) || r.restarts+r.rotations != 0 {
		t.Fatal("an action ran without a session")
	}
	if body := r.do("GET", "/", nil).Body.String(); strings.Contains(body, "/users/add") {
		t.Fatal("management shown without a session")
	}
}

func TestOnlyTheHomeNetwork(t *testing.T) {
	r := newRig(t)
	for remote, want := range map[string]int{
		"192.168.1.9:1": 200, "10.0.0.5:1": 200, "127.0.0.1:1": 200, "100.100.1.1:1": 200, "[fd00::1]:1": 200,
		"8.8.8.8:1": 403, "[2001:db8::1]:1": 403, "garbage": 403,
	} {
		r.remote = remote
		if w := r.do("GET", "/", nil); w.Code != want {
			t.Errorf("%s: %d, want %d", remote, w.Code, want)
		}
	}
	r.remote = "172.18.0.4:1" // cloudflared on the Docker network
	for _, name := range []string{"Cf-Ray", "Cf-Connecting-Ip", "Cf-Access-Jwt-Assertion", "Cdn-Loop"} {
		r.header = http.Header{name: {"x"}}
		if w := r.do("GET", "/", nil); w.Code != 403 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
}

func TestCrossSitePostsAreRefused(t *testing.T) {
	r := signedIn(t)
	r.header = http.Header{"Sec-Fetch-Site": {"cross-site"}}
	if w := r.do("POST", "/restart", nil); w.Code != http.StatusForbidden || r.restarts != 0 {
		t.Fatalf("cross-site: %d", w.Code)
	}
	r.header = http.Header{"Sec-Fetch-Site": nil, "Origin": {"https://evil.example.com"}}
	if w := r.do("POST", "/restart", nil); w.Code != http.StatusForbidden || r.restarts != 0 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
}

func TestSessionExpires(t *testing.T) {
	r := signedIn(t)
	for range 9 { // used every 14 minutes: alive until the absolute limit
		r.now = r.now.Add(14 * time.Minute)
		r.do("GET", "/", nil)
	}
	if w := r.do("POST", "/restart", nil); w.Header().Get("Location") != "/" {
		t.Fatal("session outlived two hours")
	}
	r = signedIn(t)
	r.now = r.now.Add(idleTimeout)
	if w := r.do("POST", "/restart", nil); w.Header().Get("Location") != "/" || r.restarts != 0 {
		t.Fatal("idle session still works")
	}
}

func TestLogoutAndPasswordChangeEndSessions(t *testing.T) {
	r := signedIn(t)
	old := r.cookie
	r.do("POST", "/logout", nil)
	r.cookie = old
	r.do("POST", "/restart", nil)
	if r.restarts != 0 {
		t.Fatal("session works after signing out")
	}
	r = signedIn(t)
	if w := r.do("POST", "/password", url.Values{"admin_password": {"wrong-password"}, "password": {"another-passphrase"}, "again": {"another-passphrase"}}); w.Code != 422 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	r.do("POST", "/password", url.Values{"admin_password": {password}, "password": {"another-passphrase"}, "again": {"another-passphrase"}})
	r.do("POST", "/restart", nil)
	if r.restarts != 0 {
		t.Fatal("session survived the password change")
	}
}

func TestLoginLocksAfterFailures(t *testing.T) {
	r := signedIn(t)
	r.cookie = nil
	for range 5 {
		r.do("POST", "/login", url.Values{"admin_password": {"wrong-password"}})
	}
	r.remote = "192.168.1.77:1" // another client does not get around the lock
	if w := r.do("POST", "/login", url.Values{"admin_password": {password}}); w.Code != 422 || r.cookie != nil {
		t.Fatalf("locked login: %d", w.Code)
	}
}

func TestAccountsAndDevices(t *testing.T) {
	r, ctx := signedIn(t), context.Background()
	if w := r.do("POST", "/users/add", url.Values{"name": {"Alex"}, "password": {password}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	for _, name := range []string{"al", "../x", "<b>"} {
		if w := r.do("POST", "/users/add", url.Values{"name": {name}, "password": {password}}); w.Code != 422 {
			t.Errorf("%q: %d", name, w.Code)
		}
	}
	cred, err := r.accounts.Login(ctx, "alex", password, "<script>x</script>")
	if err != nil {
		t.Fatal(err)
	}
	body := r.do("GET", "/", nil).Body.String()
	if !strings.Contains(body, cred.DeviceID) || strings.Contains(body, "<script>x") || strings.Contains(body, cred.Token) {
		t.Fatal("device list wrong or not escaped")
	}
	r.do("POST", "/devices/revoke", url.Values{"id": {cred.DeviceID}})
	if _, err := r.accounts.Authenticate(cred.Token); !errors.Is(err, auth.ErrDeviceRevoked) {
		t.Fatalf("not revoked: %v", err)
	}
	if w := r.do("POST", "/devices/revoke", url.Values{"id": {"../../x"}}); w.Code != 422 {
		t.Fatalf("bad id: %d", w.Code)
	}
	if w := r.do("POST", "/users/password", url.Values{"name": {"alex"}, "password": {"a-second-passphrase"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("password: %d", w.Code)
	}
	if _, err := r.accounts.CheckPassword(ctx, "alex", "a-second-passphrase"); err != nil {
		t.Fatal(err)
	}
}

func TestPairingSecretIsWriteOnlyAndTheCodeNeedsThePassword(t *testing.T) {
	r := signedIn(t)
	save := func(u, id, secret string) int {
		return r.do("POST", "/pairing/settings", url.Values{"url": {u}, "access_id": {id}, "access_secret": {secret}, "admin_password": {password}}).Code
	}
	for _, bad := range []string{"", "http://printer.example.com", "https://u:p@x.example.com", "https://x.example.com/?q=1", "ftp://x", "javascript:alert(1)"} {
		if code := save(bad, "", ""); code != 422 {
			t.Errorf("%q: %d", bad, code)
		}
	}
	if w := r.do("POST", "/pairing/settings", url.Values{"url": {"https://evil.example.com"}}); w.Code != 422 || r.settings.Get().PublicURL != "" {
		t.Fatalf("address changed without the password: %d", w.Code)
	}
	if code := save("https://x.example.com", "only-id", ""); code != 422 {
		t.Fatalf("half a token: %d", code)
	}
	if code := save("https://x.example.com/", "the-id", "the-secret"); code != http.StatusSeeOther {
		t.Fatalf("save: %d", code)
	}
	if save("https://x.example.com", "", ""); r.settings.Get().AccessSecret != "the-secret" {
		t.Fatal("empty fields dropped the token")
	}
	if body := r.do("GET", "/", nil).Body.String(); strings.Contains(body, "the-secret") || strings.Contains(body, "the-id") {
		t.Fatal("service token shown")
	}
	if w := r.do("POST", "/pairing/code", url.Values{"admin_password": {"wrong-password"}}); w.Code != 422 || strings.Contains(w.Body.String(), "CODE|") {
		t.Fatalf("code without password: %d", w.Code)
	}
	w := r.do("POST", "/pairing/code", url.Values{"admin_password": {password}})
	if !strings.Contains(w.Body.String(), "CODE|https://x.example.com|the-id|the-secret") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("code: %d", w.Code)
	}
	r.remote = "192.168.1.10:1" // five password checks a minute per client
	r.do("POST", "/pairing/settings", url.Values{"url": {"https://x.example.com"}, "access_drop": {"on"}, "admin_password": {password}})
	if r.settings.Get().AccessID != "" {
		t.Fatal("token not removed")
	}
	if strings.Contains(r.log.String(), "the-secret") || strings.Contains(r.log.String(), "CODE|") || strings.Contains(r.log.String(), password) {
		t.Fatal("secret in the log")
	}
	info, err := os.Stat(filepath.Join(r.dir, "admin", settingsFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings file: %v %v", info, err)
	}
}

func TestSwitchesApplyAfterRestart(t *testing.T) {
	r := signedIn(t)
	r.do("POST", "/switches", url.Values{"slicer": {"on"}})
	got := r.settings.Get().Apply(config.Config{PrintStart: true, Calibration: true})
	if got.PrintStart || got.Calibration || got.SlicerDir != SlicerDir {
		t.Fatalf("applied: %+v", got)
	}
	if body := r.do("GET", "/", nil).Body.String(); !strings.Contains(body, "waiting for a restart") {
		t.Fatal("no restart hint")
	}
	again, err := OpenStore(filepath.Join(r.dir, "admin"))
	if err != nil || again.Get().Slicer == nil || !*again.Get().Slicer {
		t.Fatalf("reopened: %+v, %v", again, err)
	}
	if env := (Settings{}).Apply(config.Config{PrintStart: true, SlicerDir: "/x"}); !env.PrintStart || env.SlicerDir != "/x" {
		t.Fatalf("unset switches must leave the environment alone: %+v", env)
	}
}

func TestNoRestartDuringAPrint(t *testing.T) {
	r := signedIn(t)
	r.busy = true
	if w := r.do("POST", "/restart", nil); w.Code != 422 {
		t.Fatalf("restart: %d", w.Code)
	}
	if w := r.do("POST", "/token/rotate", url.Values{"admin_password": {password}}); w.Code != 422 || r.restarts+r.rotations != 0 {
		t.Fatalf("rotate: %d", w.Code)
	}
	r.busy = false
	if r.do("POST", "/token/rotate", url.Values{"admin_password": {"wrong-password"}}); r.rotations != 0 {
		t.Fatal("rotated without the password")
	}
	r.do("POST", "/token/rotate", url.Values{"admin_password": {password}})
	if r.rotations != 1 || r.restarts != 1 {
		t.Fatalf("rotations %d restarts %d", r.rotations, r.restarts)
	}
	if r.do("POST", "/restart", nil); r.restarts != 2 {
		t.Fatal("no restart")
	}
}

func TestCorruptSettingsSwitchEverythingOff(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, settingsFile), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err == nil || store == nil {
		t.Fatalf("%v, %v", store, err)
	}
	if got := store.Get().Apply(config.Config{PrintStart: true, Calibration: true, SlicerDir: "/x"}); got.PrintStart || got.Calibration || got.SlicerDir != "" {
		t.Fatalf("fell back to the environment: %+v", got)
	}
	if aside, _ := filepath.Glob(filepath.Join(dir, settingsFile+".corrupt-*")); len(aside) != 1 {
		t.Fatalf("not set aside: %v", aside)
	}
}

func TestRemovedAdminAccountEndsTheSession(t *testing.T) {
	r := signedIn(t)
	if err := auth.RemoveAllUsers(filepath.Join(r.dir, "admin")); err != nil {
		t.Fatal(err)
	}
	if r.do("POST", "/restart", nil); r.restarts != 0 {
		t.Fatal("session outlived the account")
	}
	if strings.Contains(r.do("GET", "/", nil).Body.String(), "/users/add") {
		t.Fatal("management still shown")
	}
}

func TestPrintStartingDuringThePasswordCheckStopsRotation(t *testing.T) {
	r := signedIn(t)
	r.busyAfter = 1
	r.do("POST", "/token/rotate", url.Values{"admin_password": {password}})
	if r.rotations+r.restarts != 0 {
		t.Fatal("rotated while busy")
	}
}

func TestEveryFixedTextHasDutch(t *testing.T) {
	src, err := web.ReadFile("web/page.html")
	if err != nil {
		t.Fatal(err)
	}
	keys := regexp.MustCompile(`\{\{t "([^"]+)"\}\}`).FindAllStringSubmatch(string(src), -1)
	for _, f := range []string{"pages.go", "server.go"} {
		code, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, regexp.MustCompile(`Error: "([^"]+)"`).FindAllStringSubmatch(string(code), -1)...)
	}
	for _, k := range keys {
		if dutch[k[1]] == "" {
			t.Errorf("no Dutch text: %q", k[1])
		}
	}
	for _, n := range notices {
		if dutch[n] == "" {
			t.Errorf("no Dutch text: %q", n)
		}
	}
	r := newRig(t)
	r.header = http.Header{"Accept-Language": {"nl-NL,nl;q=0.9"}}
	if body := r.do("GET", "/", nil).Body.String(); !strings.Contains(body, "Choose the password of this page.") || !strings.Contains(body, `<html lang="en">`) {
		t.Fatal("English must be the default, whatever the browser asks for")
	}
	w := r.do("GET", "/lang/nl", nil)
	var lang *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == langCookie {
			lang = c
		}
	}
	if w.Code != http.StatusSeeOther || lang == nil || lang.Value != "nl" || !lang.Secure || !lang.HttpOnly {
		t.Fatalf("choose Dutch: %d %+v", w.Code, lang)
	}
	r.header = http.Header{"Cookie": {langCookie + "=nl"}}
	if body := r.do("GET", "/", nil).Body.String(); !strings.Contains(body, "Kies het wachtwoord van deze pagina.") || !strings.Contains(body, `<html lang="nl">`) {
		t.Fatal("not Dutch after choosing it")
	}
	r.header = http.Header{"Cookie": {langCookie + "=fr"}}
	if body := r.do("GET", "/", nil).Body.String(); !strings.Contains(body, `<html lang="en">`) {
		t.Fatal("an unknown language must fall back to English")
	}
}

func TestCertificateIsKeptAndRenewed(t *testing.T) {
	dir, now := t.TempDir(), time.Now()
	_, first, err := LoadCertificate(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, again, err := LoadCertificate(dir, now.Add(time.Hour)); err != nil || again != first {
		t.Fatalf("certificate changed: %v", err)
	}
	if _, next, err := LoadCertificate(dir, now.Add(certLifetime)); err != nil || next == first {
		t.Fatalf("not renewed: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, certFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v %v", info, err)
	}
}
