package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"lanbridge/internal/auth"
)

// deviceTokenHeader carries the per-device credential on mutating requests.
const deviceTokenHeader = "X-Device-Token"

// reasonStoreUnavailable marks login_required answers caused by an unreadable device store.
const reasonStoreUnavailable = "store_unavailable"

// guardExempt lists the only mutating routes reachable without a device credential. They still
// need the bridge bearer token; each authenticates the caller its own way (password, SSO code,
// or the device token itself for logout).
var guardExempt = map[string]bool{
	"POST /api/v1/auth/login":  true,
	"POST /api/v1/auth/sso":    true,
	"POST /api/v1/auth/logout": true,
}

// isSafeMethod reports methods that must never change anything.
func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// guard wraps the whole mux. Every request with a non-safe method needs the bridge bearer and a
// valid device token unless it is in guardExempt. New routes are covered without opting in.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSafeMethod(r.Method) || guardExempt[r.Method+" "+r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		// Unpaired callers learn nothing about the control layer.
		if !s.bearerOK(r) {
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "unauthorized")
			return
		}
		token := r.Header.Get(deviceTokenHeader)
		if _, err := s.authn.Authenticate(token); err != nil {
			s.writeDeviceError(w, token, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) writeDeviceError(w http.ResponseWriter, token string, err error) {
	switch {
	case errors.Is(err, auth.ErrDeviceRevoked):
		writeError(w, http.StatusForbidden, codeDeviceRevoked, "this device was revoked")
	case errors.Is(err, auth.ErrStoreUnavailable):
		// Fail closed: without a readable device store no credential can be trusted.
		writeErrorReason(w, http.StatusForbidden, codeLoginRequired, reasonStoreUnavailable, "login required")
	case token == "":
		writeErrorReason(w, http.StatusForbidden, codeLoginRequired, "missing", "login required")
	default:
		writeErrorReason(w, http.StatusForbidden, codeLoginRequired, "invalid", "login required")
	}
}

func (s *server) bearerOK(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	gotHash := sha256.Sum256([]byte(got))
	return ok && subtle.ConstantTimeCompare(gotHash[:], s.tokenHash[:]) == 1
}
