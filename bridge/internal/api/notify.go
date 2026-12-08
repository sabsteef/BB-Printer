package api

import (
	"errors"
	"net/http"
	"regexp"

	"bbprinter/internal/apns"
)

// Limits of the notification routes.
const (
	maxAPNsBody  = 8 << 10
	maxTokenBody = 1 << 10
)

var (
	tokenHexPattern   = regexp.MustCompile(`^[0-9a-fA-F]{64,200}$`)
	activityIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// Token kinds of POST /api/v1/live-activities/tokens.
const (
	tokenKindStart  = "start"
	tokenKindUpdate = "update"
)

// ErrTokenLimit is returned by PutToken when the device holds too many update tokens.
var ErrTokenLimit = errors.New("too many live activity tokens")

// NotifyService backs the Live Activity push routes: the APNs settings and the per-device tokens.
type NotifyService interface {
	Feature
	// APNs returns the stored settings without the key.
	APNs() (apns.Settings, bool)
	// APNsStatus names a suspected problem ("environment_mismatch_suspected") or "".
	APNsStatus() string
	ConfigureAPNs(apns.Settings) error
	ClearAPNs() error
	// PutToken stores a push-to-start (activityID "") or update token for a device.
	PutToken(deviceID, kind, activityID, token string) error
	DeleteToken(deviceID, activityID string) error
}

type apnsView struct {
	Configured  bool   `json:"configured"`
	KeyID       string `json:"key_id,omitempty"`
	TeamID      string `json:"team_id,omitempty"`
	BundleID    string `json:"bundle_id,omitempty"`
	Environment string `json:"environment,omitempty"`
	// Status is set when pushes suggest wrong settings, e.g. "environment_mismatch_suspected".
	Status string `json:"status,omitempty"`
}

type tokenBody struct {
	Kind       string `json:"kind"`
	Token      string `json:"token"`
	ActivityID string `json:"activity_id"`
}

func (s *server) registerNotify(mux *router) {
	if !enabled(s.opts.Notify) {
		return
	}
	mux.Handle("GET /api/v1/settings/apns", s.auth(http.HandlerFunc(s.getAPNs)))
	mux.Handle("PUT /api/v1/settings/apns", s.auth(http.HandlerFunc(s.putAPNs)))
	mux.Handle("DELETE /api/v1/settings/apns", s.auth(http.HandlerFunc(s.deleteAPNs)))
	mux.Handle("POST /api/v1/live-activities/tokens", s.auth(http.HandlerFunc(s.postToken)))
	mux.Handle("DELETE /api/v1/live-activities/tokens/{activity_id}", s.auth(http.HandlerFunc(s.deleteToken)))
}

func (s *server) getAPNs(w http.ResponseWriter, _ *http.Request) {
	cfg, ok := s.opts.Notify.APNs()
	writeJSON(w, http.StatusOK, apnsView{Configured: ok, KeyID: cfg.KeyID, TeamID: cfg.TeamID,
		BundleID: cfg.BundleID, Environment: cfg.Environment, Status: s.opts.Notify.APNsStatus()})
}

// putAPNs stores the APNs credentials. The key is write-only: it is validated, never echoed or logged.
func (s *server) putAPNs(w http.ResponseWriter, r *http.Request) {
	if !s.limits.apns.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	var cfg apns.Settings
	if err := decodeStrict(w, r, maxAPNsBody, &cfg); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	if len(cfg.P8) > apns.MaxP8Bytes {
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "p8 key too large")
		return
	}
	// Validation messages name fields, never values.
	if err := cfg.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if err := s.opts.Notify.ConfigureAPNs(cfg); err != nil {
		s.log.Error("configure apns failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not store apns settings")
		return
	}
	writeJSON(w, http.StatusOK, apnsView{Configured: true, KeyID: cfg.KeyID, TeamID: cfg.TeamID,
		BundleID: cfg.BundleID, Environment: cfg.Environment})
}

func (s *server) deleteAPNs(w http.ResponseWriter, _ *http.Request) {
	if !s.limits.apns.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	if err := s.opts.Notify.ClearAPNs(); err != nil {
		s.log.Error("clear apns failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not remove apns settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// callerDevice resolves the device the guard just authenticated.
func (s *server) callerDevice(r *http.Request) (string, bool) {
	dev, err := s.authn.Lookup(r.Header.Get(deviceTokenHeader))
	return dev.ID, err == nil
}

// allowTokens applies the per-device limit of the token routes.
func (s *server) allowTokens(w http.ResponseWriter, deviceID string) bool {
	if s.limits.tokens.allow(deviceID) {
		return true
	}
	writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
	return false
}

func (s *server) postToken(w http.ResponseWriter, r *http.Request) {
	id, ok := s.callerDevice(r)
	if !ok {
		writeErrorReason(w, http.StatusForbidden, codeLoginRequired, "invalid", "login required")
		return
	}
	if !s.allowTokens(w, id) {
		return
	}
	var body tokenBody
	if err := decodeStrict(w, r, maxTokenBody, &body); err != nil || !tokenHexPattern.MatchString(body.Token) || !validTokenKind(body) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	activity := body.ActivityID
	if body.Kind == tokenKindStart {
		activity = ""
	}
	switch err := s.opts.Notify.PutToken(id, body.Kind, activity, body.Token); {
	case errors.Is(err, ErrTokenLimit):
		writeError(w, http.StatusConflict, codeConflict, "too many live activity tokens; remove one first")
	case err != nil:
		s.log.Error("store live activity token failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not store token")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func validTokenKind(b tokenBody) bool {
	switch b.Kind {
	case tokenKindStart:
		return b.ActivityID == ""
	case tokenKindUpdate:
		return activityIDPattern.MatchString(b.ActivityID)
	}
	return false
}

func (s *server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := s.callerDevice(r)
	if !ok {
		writeErrorReason(w, http.StatusForbidden, codeLoginRequired, "invalid", "login required")
		return
	}
	if !s.allowTokens(w, id) {
		return
	}
	activity := r.PathValue("activity_id")
	if !activityIDPattern.MatchString(activity) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid activity id")
		return
	}
	if err := s.opts.Notify.DeleteToken(id, activity); err != nil {
		s.log.Error("delete live activity token failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not remove token")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
