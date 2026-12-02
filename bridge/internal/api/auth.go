package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"lanbridge/internal/auth"
	"lanbridge/internal/printer"
)

// Authenticator is the login and device-credential backend. *auth.Service implements it.
type Authenticator interface {
	LoginMethods() []string
	Login(ctx context.Context, username, password, deviceName string) (auth.Credential, error)
	// ClientKey names the client of a request for per-client rate limiting.
	ClientKey(r *http.Request) string
	StartSSO(ctx context.Context, jwt, challenge, nonce string) (string, error)
	ExchangeSSO(ctx context.Context, code, verifier, nonce, deviceName string) (auth.Credential, error)
	Authenticate(token string) (auth.Device, error)
	Lookup(token string) (auth.Device, error)
	Logout(ctx context.Context, token string) error
}

const (
	maxAuthBody     = 1 << 10
	ssoCallbackBase = "printbridge://sso"
)

var (
	challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	statePattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	noncePattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
	verifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

type loginBody struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
}

type ssoBody struct {
	Code       string `json:"code"`
	Verifier   string `json:"verifier"`
	Nonce      string `json:"nonce"`
	DeviceName string `json:"device_name"`
}

type credentialView struct {
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
}

func (s *server) registerAuth(mux *router) {
	mux.Handle("POST /api/v1/auth/login", s.auth(http.HandlerFunc(s.login)))
	mux.Handle("POST /api/v1/auth/sso", s.auth(http.HandlerFunc(s.ssoExchange)))
	mux.Handle("POST /api/v1/auth/logout", s.auth(http.HandlerFunc(s.logout)))
	// The browser leg of SSO carries no bridge token; its Cloudflare Access JWT is the credential.
	mux.HandleFunc("GET /sso/start", s.ssoStart)
}

// clientCtx carries the rate-limit key of the caller into the auth service.
func (s *server) clientCtx(r *http.Request) context.Context {
	return auth.WithClientKey(r.Context(), s.authn.ClientKey(r))
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var body loginBody
	if err := decodeStrict(w, r, maxAuthBody, &body); err != nil || body.Username == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	cred, err := s.authn.Login(s.clientCtx(r), body.Username, body.Password, body.DeviceName)
	s.writeCredential(w, cred, err)
}

func (s *server) ssoExchange(w http.ResponseWriter, r *http.Request) {
	var body ssoBody
	if err := decodeStrict(w, r, maxAuthBody, &body); err != nil || body.Code == "" || !verifierPattern.MatchString(body.Verifier) || !noncePattern.MatchString(body.Nonce) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	cred, err := s.authn.ExchangeSSO(s.clientCtx(r), body.Code, body.Verifier, body.Nonce, body.DeviceName)
	s.writeCredential(w, cred, err)
}

func (s *server) writeCredential(w http.ResponseWriter, cred auth.Credential, err error) {
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, credentialView{DeviceID: cred.DeviceID, DeviceToken: cred.Token})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.authn.Logout(r.Context(), r.Header.Get(deviceTokenHeader)); err != nil {
		s.log.Error("logout failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not revoke device")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) ssoStart(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	challenge, state, nonce := q.Get("challenge"), q.Get("state"), q.Get("nonce")
	if !challengePattern.MatchString(challenge) || !statePattern.MatchString(state) || !noncePattern.MatchString(nonce) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid challenge, state or nonce")
		return
	}
	code, err := s.authn.StartSSO(s.clientCtx(r), auth.AccessJWT(r), challenge, nonce)
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	cb := url.Values{"code": {code}, "state": {state}}
	w.Header().Set("Location", ssoCallbackBase+"?"+cb.Encode())
	w.WriteHeader(http.StatusFound)
}

// writeAuthError maps auth package errors to the stable error codes.
func (s *server) writeAuthError(w http.ResponseWriter, err error) {
	var locked *auth.LockedError
	switch {
	case errors.As(err, &locked):
		secs := int(locked.RetryAfter.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, codeLocked, "too many failed attempts; try again later")
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, codeInvalidCredentials, "invalid credentials")
	case errors.Is(err, auth.ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many login attempts")
	case errors.Is(err, auth.ErrSSOUnavailable):
		writeError(w, http.StatusServiceUnavailable, codeSSOUnavailable, "sso is not available")
	case errors.Is(err, auth.ErrSSODenied):
		writeError(w, http.StatusForbidden, codeSSODenied, "sso login denied")
	case errors.Is(err, auth.ErrTooManyDevices):
		writeError(w, http.StatusConflict, codeConflict, "too many registered devices; revoke one first")
	default:
		s.log.Error("auth request failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "login failed")
	}
}

type infoView struct {
	LoginMethods  []string `json:"login_methods"`
	DeviceTrusted bool     `json:"device_trusted"`
	// PrintStart is true only when POST /api/v1/prints is registered (BRIDGE_PRINT_START on).
	PrintStart bool `json:"print_start"`
	// Calibration is true only when POST /api/v1/calibration is registered (BRIDGE_CALIBRATION on).
	Calibration bool `json:"calibration"`
	// Slicer is true only when BRIDGE_SLICER_DIR is set and the slice routes are registered.
	Slicer bool `json:"slicer"`
	// Firmware is the printer firmware version from get_version; omitted until the printer has answered.
	Firmware string `json:"firmware,omitempty"`
}

func (s *server) info(w http.ResponseWriter, r *http.Request) {
	_, err := s.authn.Lookup(r.Header.Get(deviceTokenHeader))
	writeJSON(w, http.StatusOK, infoView{LoginMethods: s.authn.LoginMethods(), DeviceTrusted: err == nil,
		PrintStart:  enabled(s.opts.Prints) && s.opts.Prints.StartEnabled(),
		Calibration: enabled(s.opts.Options) && s.opts.Options.CalibrationEnabled(),
		Slicer:      enabled(s.opts.Slicer), Firmware: printer.FirmwareVersion(s.state.Snapshot().State)})
}
