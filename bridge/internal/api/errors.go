package api

import (
	"errors"
	"net/http"

	"lanbridge/internal/printer"
)

// Stable machine-readable error codes. Clients switch on these, never on the message.
const (
	codeUnauthorized       = "unauthorized"
	codeLoginRequired      = "login_required"
	codeInvalidCredentials = "invalid_credentials"
	codeLocked             = "locked"
	codeDeviceRevoked      = "device_revoked"
	codeSSOUnavailable     = "sso_unavailable"
	codeSSODenied          = "sso_denied"
	codeInvalidRequest     = "invalid_request"
	codeInvalidAction      = "invalid_action"
	codeNotPublic          = "not_public"
	codeRateLimited        = "rate_limited"
	codeNotConfigured      = "not_configured"
	codePreconditionFailed = "precondition_failed"
	codeNotFound           = "not_found"
	codeConflict           = "conflict"
	codeTooLarge           = "too_large"
	codeUnsupportedMedia   = "unsupported_media"
	codePrinterUnavailable = "printer_unavailable"
	codeBusy               = "busy"
	codeNotifyFailed       = "notify_failed"
	codeInternal           = "internal"
	codePartialResult      = "partial_result"
)

// errorBody is the JSON shape of every error response. Reason refines precondition_failed and login_required.
type errorBody struct {
	Error  string `json:"error"`
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody{Error: msg, Code: code})
}

func writeErrorReason(w http.ResponseWriter, status int, code, reason, msg string) {
	writeJSON(w, status, errorBody{Error: msg, Code: code, Reason: reason})
}

// writeSendError maps an error from sending a printer request. It reports whether the error was unexpected.
func writeSendError(w http.ResponseWriter, err error) (unexpected bool) {
	var pre *printer.PreconditionError
	switch {
	case errors.As(err, &pre):
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, pre.Reason, err.Error())
	case errors.Is(err, printer.ErrNotPublic):
		writeError(w, http.StatusBadRequest, codeNotPublic, err.Error())
	case errors.Is(err, printer.ErrInvalidAction):
		writeError(w, http.StatusBadRequest, codeInvalidAction, err.Error())
	case errors.Is(err, printer.ErrTooSoon):
		writeError(w, http.StatusTooManyRequests, codeRateLimited, err.Error())
	case errors.Is(err, printer.ErrNotConfigured):
		writeError(w, http.StatusConflict, codeNotConfigured, err.Error())
	default:
		writeError(w, http.StatusBadGateway, codePrinterUnavailable, "printer did not accept the command")
		return true
	}
	return false
}
