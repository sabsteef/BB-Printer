package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"lanbridge/internal/makerworld"
)

const (
	codeUpstream     = "upstream_unavailable"
	mwRequests       = 20 // resolve and import requests per client per mwWindow
	mwWindow         = time.Minute
	maxMakerWorldURL = 2048
)

// MakerWorldService backs /api/v1/makerworld/* and /api/v1/settings/makerworld. The token is write-only.
type MakerWorldService interface {
	Feature
	Resolve(ctx context.Context, rawURL string) (makerworld.Model, error)
	StartImport(instanceID int64) (makerworld.ImportJob, error)
	ImportStatus(id string) (makerworld.ImportJob, bool)
	TokenSet() bool
	SetToken(token string) error
}

type makerWorldHandlers struct {
	svc  MakerWorldService
	rate *clientLimiter
}

func (s *server) registerMakerWorld(mux *router) {
	if !enabled(s.opts.MakerWorld) {
		return
	}
	h := &makerWorldHandlers{svc: s.opts.MakerWorld, rate: newClientLimiter(mwRequests, mwWindow, time.Now)}
	mux.Handle("GET /api/v1/makerworld/models", s.auth(s.deviceAuth(h.limited(h.resolve))))
	mux.Handle("POST /api/v1/makerworld/imports", s.auth(h.limited(h.start)))
	mux.Handle("GET /api/v1/makerworld/imports/{id}", s.auth(s.deviceAuth(http.HandlerFunc(h.status))))
	mux.Handle("GET /api/v1/settings/makerworld", s.auth(http.HandlerFunc(h.getToken)))
	mux.Handle("PUT /api/v1/settings/makerworld", s.auth(h.limited(h.putToken)))
	s.registerMakerWorldBrowse(mux, h)
}

func (h *makerWorldHandlers) limited(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.rate.allow(clientKey(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(mwWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		next(w, r)
	})
}

func (h *makerWorldHandlers) resolve(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("url")
	if len(raw) > maxMakerWorldURL {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "link too long")
		return
	}
	m, err := h.svc.Resolve(r.Context(), raw)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *makerWorldHandlers) start(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InstanceID int64 `json:"instance_id"`
	}
	if err := decodeStrict(w, r, maxCommandBody, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	j, err := h.svc.StartImport(body.InstanceID)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/makerworld/imports/"+j.ID)
	writeJSON(w, http.StatusAccepted, j)
}

func (h *makerWorldHandlers) status(w http.ResponseWriter, r *http.Request) {
	j, ok := h.svc.ImportStatus(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound, "unknown import")
		return
	}
	writeJSON(w, http.StatusOK, j)
}

type makerWorldSettings struct {
	TokenSet bool `json:"token_set"`
}

func (h *makerWorldHandlers) getToken(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, makerWorldSettings{TokenSet: h.svc.TokenSet()})
}

// putToken stores the access token; an empty token clears it. The value is never returned.
func (h *makerWorldHandlers) putToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeStrict(w, r, 8<<10, &body); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	if err := h.svc.SetToken(body.Token); err != nil {
		if errors.Is(err, makerworld.ErrInvalid) {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid token")
		} else {
			writeError(w, http.StatusInternalServerError, codeInternal, "could not store token")
		}
		return
	}
	writeJSON(w, http.StatusOK, makerWorldSettings{TokenSet: h.svc.TokenSet()})
}

func (h *makerWorldHandlers) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, makerworld.ErrBadURL), errors.Is(err, makerworld.ErrInvalid):
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "not a MakerWorld model link")
	case errors.Is(err, makerworld.ErrNoToken):
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "token_missing", "set a MakerWorld access token first")
	case errors.Is(err, makerworld.ErrTokenRejected):
		writeErrorReason(w, http.StatusPreconditionFailed, codePreconditionFailed, "token_rejected", "MakerWorld rejected the access token")
	case errors.Is(err, makerworld.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, "model not found")
	case errors.Is(err, makerworld.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, codeBusy, "an import is already running")
	case errors.Is(err, makerworld.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "MakerWorld is rate limiting; try again later")
	default:
		writeError(w, http.StatusBadGateway, codeUpstream, "MakerWorld is not reachable")
	}
}

// deviceAuth requires a valid device token on a GET: these routes spend the stored MakerWorld token.
func (s *server) deviceAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get(deviceTokenHeader)
		if _, err := s.authn.Authenticate(token); err != nil {
			s.writeDeviceError(w, token, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}
