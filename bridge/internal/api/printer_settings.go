package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"bbprinter/internal/config"
	"bbprinter/internal/printer"
	"bbprinter/internal/tlspin"
)

// Reasons refining invalid_request, conflict and printer_unavailable answers of the printer routes.
const (
	reasonAccessCodeRequired = "access_code_required"
	reasonAccessCodeRejected = "access_code_rejected"
	reasonCertChanged        = "cert_changed"
	reasonUnreachable        = "unreachable"
	reasonPinRequired        = "pin_required"
	reasonPinUnsupported     = "pin_unsupported"
	reasonBadFingerprint     = "bad_fingerprint"
	checkTimeoutTotal        = 20 * time.Second
)

// PrinterChecker tests a printer connection and stores confirmed certificate pins.
// *printer.Checker implements it.
type PrinterChecker interface {
	Handshake(ctx context.Context, host string) (printer.Peer, error)
	Authenticate(ctx context.Context, p config.Printer, fingerprint string) error
	Pin(host, fingerprint string) error
}

type printerView struct {
	Configured    bool   `json:"configured"`
	Host          string `json:"host,omitempty"`
	Serial        string `json:"serial,omitempty"`
	AccessCodeSet bool   `json:"access_code_set"`
}

type printerBody struct {
	Host   string `json:"host"`
	Serial string `json:"serial"`
	// AccessCode is write-only; empty keeps the stored code.
	AccessCode string `json:"access_code"`
	// PinSHA256 is the certificate fingerprint the user confirmed after a check; it is pinned on save.
	PinSHA256 string `json:"pin_sha256"`
}

type checkBody struct {
	Host        string `json:"host"`
	Serial      string `json:"serial"`
	AccessCode  string `json:"access_code"`
	Fingerprint string `json:"fingerprint"`
}

type checkView struct {
	Fingerprint string `json:"fingerprint"`
	// PinState is new_host, match or mismatch (the host presents another certificate than the stored pin).
	PinState string `json:"pin_state"`
	// AccessCodeOK is set once the access code was tried, which only happens for a confirmed fingerprint.
	AccessCodeOK bool `json:"access_code_ok"`
}

func (s *server) registerPrinterCheck(mux *router) {
	mux.Handle("GET /api/v1/printer", s.auth(http.HandlerFunc(s.getPrinter)))
	mux.Handle("PUT /api/v1/printer", s.auth(http.HandlerFunc(s.putPrinter)))
	if s.opts.PrinterCheck != nil {
		mux.Handle("POST /api/v1/printer/check", s.auth(http.HandlerFunc(s.checkPrinter)))
	}
}

func (s *server) getPrinter(w http.ResponseWriter, _ *http.Request) {
	p, ok := s.settings.Printer()
	writeJSON(w, http.StatusOK, printerView{Configured: ok, Host: p.Host, Serial: p.Serial, AccessCodeSet: ok && p.AccessCode != ""})
}

// storedCodeFor returns the stored access code only when host is the host it belongs to. A code
// is never reused for another host, so a device login cannot make the bridge hand it to a rogue machine.
func (s *server) storedCodeFor(host string) (string, bool) {
	cur, ok := s.settings.Printer()
	if !ok || cur.AccessCode == "" || !strings.EqualFold(cur.Host, host) {
		return "", false
	}
	return cur.AccessCode, true
}

// reuseAllowed also demands that the host still presents the pinned certificate before the stored
// code may travel to it. It writes the error response itself.
func (s *server) reuseAllowed(w http.ResponseWriter, r *http.Request, host, fingerprint string) bool {
	chk := s.opts.PrinterCheck
	if chk == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeoutTotal)
	defer cancel()
	peer, err := chk.Handshake(ctx, host)
	if err != nil {
		s.writeCheckError(w, err)
		return false
	}
	if peer.Pin != printer.PinMatch || (fingerprint != "" && peer.Fingerprint != fingerprint) {
		writeErrorReason(w, http.StatusConflict, codeConflict, reasonCertChanged, "enter the access code again to trust this certificate")
		return false
	}
	return true
}

// putPrinter stores new printer settings. The access code is write-only: it is never returned.
func (s *server) putPrinter(w http.ResponseWriter, r *http.Request) {
	if !s.limits.printer.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	var body printerBody
	if err := decodeStrict(w, r, maxCommandBody, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	p := config.Printer{Host: body.Host, Serial: body.Serial, AccessCode: body.AccessCode}
	reused := false
	if p.AccessCode == "" {
		code, ok := s.storedCodeFor(p.Host)
		if !ok {
			writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonAccessCodeRequired, "access code required")
			return
		}
		p.AccessCode, reused = code, true
	}
	if err := p.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if s.opts.PrinterCheck != nil && body.PinSHA256 == "" {
		// A new host is never trusted on first use at save time: the user confirmed its certificate first.
		if cur, ok := s.settings.Printer(); !ok || !strings.EqualFold(cur.Host, p.Host) {
			writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonPinRequired, "confirm the printer certificate first")
			return
		}
	}
	if reused && !s.reuseAllowed(w, r, p.Host, "") {
		return
	}
	if body.PinSHA256 != "" && !s.pinConfirmed(w, r, p.Host, body.PinSHA256) {
		return
	}
	if err := s.settings.Configure(p); err != nil {
		s.log.Error("configure printer failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not apply printer settings")
		return
	}
	writeJSON(w, http.StatusOK, printerView{Configured: true, Host: p.Host, Serial: p.Serial, AccessCodeSet: true})
}

// pinConfirmed checks that host still presents the fingerprint the user confirmed, then pins it.
// It writes the error response itself and reports whether saving may go on.
func (s *server) pinConfirmed(w http.ResponseWriter, r *http.Request, host, fingerprint string) bool {
	if s.opts.PrinterCheck == nil {
		writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonPinUnsupported, "certificate pinning is not available")
		return false
	}
	if !tlspin.ValidFingerprint(fingerprint) {
		writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonBadFingerprint, "invalid fingerprint")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeoutTotal)
	defer cancel()
	peer, err := s.opts.PrinterCheck.Handshake(ctx, host)
	if err != nil {
		s.writeCheckError(w, err)
		return false
	}
	if peer.Fingerprint != fingerprint {
		writeErrorReason(w, http.StatusConflict, codeConflict, reasonCertChanged, "printer certificate changed since it was confirmed")
		return false
	}
	if err := s.opts.PrinterCheck.Pin(host, fingerprint); err != nil {
		s.log.Error("pin printer certificate failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not store certificate pin")
		return false
	}
	return true
}

// checkPrinter tests a connection without saving anything. Without a fingerprint it only does a TLS
// handshake and reports the certificate; the access code is sent only once the caller names the
// fingerprint it confirmed, and then only over a connection pinned to exactly that certificate.
func (s *server) checkPrinter(w http.ResponseWriter, r *http.Request) {
	if !s.limits.check.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	var body checkBody
	if err := decodeStrict(w, r, maxCommandBody, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	if err := config.ValidateHost(body.Host); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), checkTimeoutTotal)
	defer cancel()
	if body.Fingerprint == "" {
		peer, err := s.opts.PrinterCheck.Handshake(ctx, body.Host)
		if err != nil {
			s.writeCheckError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, checkView{Fingerprint: peer.Fingerprint, PinState: string(peer.Pin)})
		return
	}
	if !tlspin.ValidFingerprint(body.Fingerprint) {
		writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonBadFingerprint, "invalid fingerprint")
		return
	}
	p := config.Printer{Host: body.Host, Serial: body.Serial, AccessCode: body.AccessCode}
	if p.AccessCode == "" {
		code, ok := s.storedCodeFor(p.Host)
		if !ok {
			writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, reasonAccessCodeRequired, "access code required")
			return
		}
		if !s.reuseAllowed(w, r, p.Host, body.Fingerprint) {
			return
		}
		p.AccessCode = code
	}
	if err := p.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if err := s.opts.PrinterCheck.Authenticate(ctx, p, body.Fingerprint); err != nil {
		s.writeCheckError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, checkView{Fingerprint: body.Fingerprint, PinState: string(printer.PinMatch), AccessCodeOK: true})
}

func (s *server) writeCheckError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, printer.ErrCertChanged):
		writeErrorReason(w, http.StatusConflict, codeConflict, reasonCertChanged, "printer certificate differs from the confirmed one")
	case errors.Is(err, printer.ErrAccessCodeRejected):
		writeErrorReason(w, http.StatusUnprocessableEntity, codeInvalidRequest, reasonAccessCodeRejected, "printer rejected the access code")
	case errors.Is(err, printer.ErrNotLAN):
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
	case errors.Is(err, printer.ErrUnreachable):
		writeErrorReason(w, http.StatusBadGateway, codePrinterUnavailable, reasonUnreachable, "printer unreachable")
	default:
		s.log.Error("printer check failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "printer check failed")
	}
}
