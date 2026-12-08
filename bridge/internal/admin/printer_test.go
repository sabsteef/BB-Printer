package admin

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lanbridge/internal/config"
	"lanbridge/internal/printer"
)

type fakePrinter struct {
	p          config.Printer
	configured bool
	saves      int
}

func (f *fakePrinter) Printer() (config.Printer, bool) { return f.p, f.configured }
func (f *fakePrinter) Configure(p config.Printer) error {
	f.p, f.configured = p, true
	f.saves++
	return nil
}

type fakeCheck struct {
	fingerprint string
	pin         printer.PinState
	authErr     error
	authed      []config.Printer
	pinned      map[string]string
}

func (f *fakeCheck) Handshake(context.Context, string) (printer.Peer, error) {
	pin := f.pin
	if pin == "" {
		pin = printer.PinNew
	}
	return printer.Peer{Fingerprint: f.fingerprint, Pin: pin}, nil
}

func (f *fakeCheck) Authenticate(_ context.Context, p config.Printer, fp string) error {
	if fp != f.fingerprint {
		return printer.ErrCertChanged
	}
	f.authed = append(f.authed, p)
	return f.authErr
}

func (f *fakeCheck) Pin(host, fp string) error {
	if f.pinned == nil {
		f.pinned = map[string]string{}
	}
	f.pinned[host] = fp
	return nil
}

var nonceField = regexp.MustCompile(`name="nonce" value="([0-9a-f]{32})"`)

func printerForm() url.Values {
	return url.Values{"host": {"192.168.1.50"}, "serial": {"abcd1234efgh"}, "access_code": {"12345678"}}
}

func save(nonce string) url.Values {
	return url.Values{"nonce": {nonce}, "admin_password": {password}}
}

func checked(t *testing.T, r *rig) string {
	t.Helper()
	r.now = r.now.Add(checkGap)
	w := r.do("POST", "/printer/check", printerForm())
	if w.Code != http.StatusOK {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	if strings.Contains(body, "12345678") {
		t.Fatal("the access code came back in the page")
	}
	if !strings.Contains(body, "AB:AB:AB") {
		t.Fatal("fingerprint not shown")
	}
	m := nonceField.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no confirmation form: %s", body)
	}
	return m[1]
}

func TestPrinterCheckSendsNoCodeUntilConfirmed(t *testing.T) {
	r := signedIn(t)
	nonce := checked(t, r)
	if len(r.check.authed) != 0 || r.printer.saves != 0 {
		t.Fatal("access code sent or printer saved before the confirmation")
	}
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusSeeOther {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	want := config.Printer{Host: "192.168.1.50", Serial: "ABCD1234EFGH", AccessCode: "12345678"}
	if r.printer.p != want || len(r.check.authed) != 1 || r.check.pinned["192.168.1.50"] != r.check.fingerprint {
		t.Fatalf("saved %+v, authed %v, pinned %v", r.printer.p, r.check.authed, r.check.pinned)
	}
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity || r.printer.saves != 1 {
		t.Fatalf("a confirmation works only once: %d", w.Code)
	}
}

func TestPrinterSaveRefusals(t *testing.T) {
	r := signedIn(t)
	if w := r.do("POST", "/printer/save", save(strings.Repeat("0", 32))); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown nonce: %d", w.Code)
	}
	nonce := checked(t, r)
	r.now = r.now.Add(pendingWait + time.Second)
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expired: %d", w.Code)
	}
	nonce = checked(t, r)
	r.busy = true
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity || r.printer.saves != 0 {
		t.Fatalf("busy: %d", w.Code)
	}
	r.busy = false
	r.check.authErr = printer.ErrAccessCodeRejected
	nonce = checked(t, r)
	w := r.do("POST", "/printer/save", save(nonce))
	if w.Code != http.StatusUnprocessableEntity || r.printer.saves != 0 || len(r.check.pinned) != 0 {
		t.Fatalf("rejected code: %d saves=%d pinned=%v", w.Code, r.printer.saves, r.check.pinned)
	}
}

func TestPrinterCheckValidatesAndNeedsASession(t *testing.T) {
	r := signedIn(t)
	for name, form := range map[string]url.Values{
		"public host": {"host": {"8.8.8.8"}, "serial": {"abcd1234"}, "access_code": {"12345678"}},
		"short code":  {"host": {"192.168.1.50"}, "serial": {"abcd1234"}, "access_code": {"123"}},
		"bad serial":  {"host": {"192.168.1.50"}, "serial": {"ab"}, "access_code": {"12345678"}},
	} {
		if w := r.do("POST", "/printer/check", form); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	r.cookie = nil
	if w := r.do("POST", "/printer/check", printerForm()); w.Code != http.StatusSeeOther {
		t.Fatalf("without a session: %d", w.Code)
	}
}

func TestPrinterMismatchIsWarned(t *testing.T) {
	r := signedIn(t)
	r.check.pin = printer.PinMismatch
	w := r.do("POST", "/printer/check", printerForm())
	if !strings.Contains(w.Body.String(), "another certificate than the one stored") {
		t.Fatalf("no warning: %s", w.Body)
	}
}

func TestPrinterSaveNeedsTheAdminPassword(t *testing.T) {
	r := signedIn(t)
	nonce := checked(t, r)
	w := r.do("POST", "/printer/save", url.Values{"nonce": {nonce}, "admin_password": {"wrong-password-here"}})
	if w.Code != http.StatusUnprocessableEntity || len(r.check.authed) != 0 || r.printer.saves != 0 {
		t.Fatalf("wrong password: %d authed=%d", w.Code, len(r.check.authed))
	}
}

func TestPrinterCheckBelongsToItsSession(t *testing.T) {
	r := signedIn(t)
	nonce := checked(t, r)
	mine := r.cookie
	r.cookie = nil
	if w := r.do("POST", "/login", url.Values{"admin_password": {password}}); w.Code != http.StatusSeeOther || r.cookie == nil || r.cookie.Value == mine.Value {
		t.Fatalf("second session: %d", w.Code)
	}
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity || r.printer.saves != 0 {
		t.Fatalf("another session used the check: %d", w.Code)
	}
	r.cookie = mine
	nonce = checked(t, r)
	r.do("POST", "/logout", nil)
	r.cookie = nil
	r.do("POST", "/login", url.Values{"admin_password": {password}})
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("check survived the logout: %d", w.Code)
	}
}

func TestPrinterChecksAreSpacedOut(t *testing.T) {
	r := signedIn(t)
	checked(t, r)
	w := r.do("POST", "/printer/check", printerForm())
	if w.Code != http.StatusUnprocessableEntity || nonceField.MatchString(w.Body.String()) {
		t.Fatalf("second check at once: %d", w.Code)
	}
}

func TestPrinterSaveRefusedWhenAPrintStartsMeanwhile(t *testing.T) {
	r := signedIn(t)
	nonce := checked(t, r)
	r.checks, r.busyAfter = 0, 1 // idle at the first look, busy after the login on the printer
	if w := r.do("POST", "/printer/save", save(nonce)); w.Code != http.StatusUnprocessableEntity || r.printer.saves != 0 || len(r.check.pinned) != 0 {
		t.Fatalf("saved while a print started: %d", w.Code)
	}
}
