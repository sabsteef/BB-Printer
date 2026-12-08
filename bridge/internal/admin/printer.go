package admin

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"lanbridge/internal/config"
	"lanbridge/internal/printer"
)

// PrinterSettings is where the bridge keeps the printer it talks to (*printer.Manager).
type PrinterSettings interface {
	Printer() (config.Printer, bool)
	Configure(p config.Printer) error
}

// PrinterCheck tests a printer before it is saved (*printer.Checker): Handshake only reads the certificate,
// Authenticate sends the access code over a connection pinned to the confirmed fingerprint, Pin stores it.
type PrinterCheck interface {
	Handshake(ctx context.Context, host string) (printer.Peer, error)
	Authenticate(ctx context.Context, p config.Printer, fingerprint string) error
	Pin(host, fingerprint string) error
}

const (
	// pendingWait is how long a checked printer waits for the confirmation of its certificate.
	pendingWait = 5 * time.Minute
	// checkGap is the least time between two printer checks, so the page cannot be used to scan the LAN.
	checkGap = 3 * time.Second
)

// pendingPrinter is a checked printer whose certificate the admin has not confirmed yet. It stays on the server, so
// the access code is typed once and never comes back in the page.
type pendingPrinter struct {
	session     [32]byte
	nonce       string
	printer     config.Printer
	fingerprint string
	mismatch    bool
	at          time.Time
}

// printerView is the printer part of the page.
type printerView struct {
	Host, Serial          string
	Available, Configured bool
	// Confirm is set between the check and the confirmation.
	Confirm *confirmView
}

type confirmView struct {
	Nonce, Host, Serial string
	Fingerprint         []string
	Mismatch            bool
}

func (s *server) printerPart(pending *pendingPrinter) printerView {
	var v printerView
	if s.Printer != nil {
		p, ok := s.Printer.Printer()
		v = printerView{Host: p.Host, Serial: p.Serial, Configured: ok, Available: s.Check != nil}
	}
	if pending != nil {
		v.Confirm = &confirmView{Nonce: pending.nonce, Host: pending.printer.Host, Serial: pending.printer.Serial,
			Fingerprint: fingerprintLines(pending.fingerprint), Mismatch: pending.mismatch}
	}
	return v
}

// checkPrinter reads the certificate of the printer in the form and asks the admin to confirm it. It sends nothing
// to the printer but a TLS handshake.
func (s *server) checkPrinter(w http.ResponseWriter, r *http.Request) {
	if s.Printer == nil || s.Check == nil {
		s.show(w, r, page{Error: "The printer cannot be set up here."})
		return
	}
	p := config.Printer{
		Host:       strings.TrimSpace(r.PostFormValue("host")),
		Serial:     strings.ToUpper(strings.TrimSpace(r.PostFormValue("serial"))),
		AccessCode: strings.TrimSpace(r.PostFormValue("access_code")),
	}
	if err := p.Validate(); err != nil {
		s.show(w, r, page{Error: "Check the printer details: a LAN address, a serial of 8 to 32 letters or digits and an access code of 8 letters or digits."})
		return
	}
	key, _ := sessionKey(r)
	s.mu.Lock()
	tooSoon := s.Now().Sub(s.lastCheck) < checkGap
	if !tooSoon {
		s.lastCheck = s.Now()
	}
	s.mu.Unlock()
	if tooSoon {
		s.show(w, r, page{Error: "Too many attempts. Wait a while and try again."})
		return
	}
	peer, err := s.Check.Handshake(r.Context(), p.Host)
	if err != nil {
		s.printerFail(w, r, err)
		return
	}
	nonce, err := newNonce()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pending := &pendingPrinter{session: key, nonce: nonce, printer: p, fingerprint: peer.Fingerprint, mismatch: peer.Pin == printer.PinMismatch, at: s.Now()}
	s.mu.Lock()
	s.pending = pending
	s.mu.Unlock()
	s.show(w, r, page{pending: pending})
}

// savePrinter logs in on the printer over a connection pinned to the confirmed certificate, then pins it and
// switches the bridge to this printer.
func (s *server) savePrinter(w http.ResponseWriter, r *http.Request) {
	if s.Printer == nil || s.Check == nil {
		s.show(w, r, page{Error: "The printer cannot be set up here."})
		return
	}
	key, _ := sessionKey(r)
	s.mu.Lock()
	pending := s.pending
	if pending != nil && s.Now().Sub(pending.at) >= pendingWait {
		s.pending, pending = nil, nil // forget the access code as soon as it is of no use
	}
	ok := pending != nil && pending.session == key &&
		subtle.ConstantTimeCompare([]byte(pending.nonce), []byte(r.PostFormValue("nonce"))) == 1
	if ok {
		s.pending = nil
	}
	s.mu.Unlock()
	if !ok {
		s.show(w, r, page{Error: "This check has expired. Check the printer again."})
		return
	}
	if s.Busy() {
		s.show(w, r, page{Error: busyText})
		return
	}
	// The printer decides where print files, commands and the camera go, so a session alone may not change it.
	if !s.passwordOK(w, r) {
		return
	}
	p, fp := pending.printer, pending.fingerprint
	if err := s.Check.Authenticate(r.Context(), p, fp); err != nil {
		s.printerFail(w, r, err)
		return
	}
	if s.Busy() { // the password and the login on the printer take a moment
		s.show(w, r, page{Error: busyText})
		return
	}
	if err := s.Check.Pin(p.Host, fp); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Printer.Configure(p); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Warn("admin page: printer set", "host", p.Host, "pin_replaced", pending.mismatch, "fingerprint", fp)
	done(w, r, "printer")
}

func (s *server) printerFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, printer.ErrAccessCodeRejected):
		s.show(w, r, page{Error: "The printer rejected the access code."})
	case errors.Is(err, printer.ErrCertChanged):
		s.show(w, r, page{Error: "The printer shows another certificate than the one you confirmed. Check the printer again."})
	case errors.Is(err, printer.ErrNotLAN):
		s.show(w, r, page{Error: "This name points outside the home network."})
	case errors.Is(err, printer.ErrUnreachable):
		s.show(w, r, page{Error: "The printer does not answer. Check the address and that LAN mode is on."})
	default:
		s.fail(w, r, err)
	}
}

func newNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// fingerprintLines writes a fingerprint as the app does: "AB:CD:..." in lines of 16 bytes.
func fingerprintLines(fp string) []string {
	fp = strings.ToUpper(fp)
	var pairs, lines []string
	for i := 0; i < len(fp); i += 2 {
		pairs = append(pairs, fp[i:min(i+2, len(fp))])
	}
	for i := 0; i < len(pairs); i += 16 {
		lines = append(lines, strings.Join(pairs[i:min(i+16, len(pairs))], ":"))
	}
	return lines
}
