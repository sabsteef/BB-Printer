package api

import (
	"context"
	"errors"
	"net/http"

	"bbprinter/internal/ntfy"
)

const maxNtfyBody = 4 << 10

// NtfyService backs /api/v1/settings/ntfy: where push messages go and which events send one.
type NtfyService interface {
	Feature
	Get() ntfy.View
	// Put replaces the settings; a *ntfy.ValidationError means the input was rejected.
	Put(ntfy.Input) (ntfy.View, error)
	Delete() error
	// Test sends a test message regardless of the event switches.
	Test(ctx context.Context) error
}

func (s *server) registerNtfy(mux *router) {
	if !enabled(s.opts.Ntfy) {
		return
	}
	mux.Handle("GET /api/v1/settings/ntfy", s.auth(http.HandlerFunc(s.getNtfy)))
	mux.Handle("PUT /api/v1/settings/ntfy", s.auth(http.HandlerFunc(s.putNtfy)))
	mux.Handle("DELETE /api/v1/settings/ntfy", s.auth(http.HandlerFunc(s.deleteNtfy)))
	mux.Handle("POST /api/v1/settings/ntfy/test", s.auth(http.HandlerFunc(s.testNtfy)))
}

// getNtfy needs a device login: on a public ntfy server the topic acts as a password.
func (s *server) getNtfy(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get(deviceTokenHeader)
	if _, err := s.authn.Authenticate(token); err != nil {
		s.writeDeviceError(w, token, err)
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Ntfy.Get())
}

// putNtfy stores the settings. The token is write-only: it is never echoed or logged.
func (s *server) putNtfy(w http.ResponseWriter, r *http.Request) {
	if !s.limits.ntfy.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	var in ntfy.Input
	if err := decodeStrict(w, r, maxNtfyBody, &in); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	view, err := s.opts.Ntfy.Put(in)
	var bad *ntfy.ValidationError
	switch {
	case errors.As(err, &bad):
		code := codeInvalidRequest
		if bad.Code != "" {
			code = bad.Code
		}
		writeError(w, http.StatusBadRequest, code, bad.Msg)
	case err != nil:
		s.log.Error("store ntfy settings failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not store ntfy settings")
	default:
		writeJSON(w, http.StatusOK, view)
	}
}

func (s *server) deleteNtfy(w http.ResponseWriter, _ *http.Request) {
	if !s.limits.ntfy.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	if err := s.opts.Ntfy.Delete(); err != nil {
		s.log.Error("remove ntfy settings failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not remove ntfy settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) testNtfy(w http.ResponseWriter, r *http.Request) {
	if !s.limits.ntfyTest.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	switch err := s.opts.Ntfy.Test(r.Context()); {
	case errors.Is(err, ntfy.ErrNotConfigured):
		writeError(w, http.StatusConflict, codeNotConfigured, "ntfy is not configured")
	case err != nil:
		s.log.Warn("ntfy test failed", "err", err)
		writeError(w, http.StatusBadGateway, codeNotifyFailed, "the ntfy server did not accept the message")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
