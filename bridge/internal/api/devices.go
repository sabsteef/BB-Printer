package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"bbprinter/internal/auth"
)

// DeviceManager lists and revokes registered devices and changes local passwords.
// *auth.Service implements it; the routes are off when the Authenticator does not.
type DeviceManager interface {
	ListDevices(currentToken string) ([]auth.DeviceInfo, error)
	RevokeDevice(ctx context.Context, id string) error
	ChangePassword(ctx context.Context, token, current, next string, revokeOthers bool) error
}

var deviceIDPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

type deviceView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen"`
	Method   string    `json:"method"`
	Current  bool      `json:"current"`
}

func (s *server) registerManagement(mux *router) {
	dm, ok := s.authn.(DeviceManager)
	if !ok {
		return
	}
	s.devices = dm
	mux.Handle("GET /api/v1/devices", s.auth(http.HandlerFunc(s.listDevices)))
	mux.Handle("DELETE /api/v1/devices/{id}", s.auth(http.HandlerFunc(s.revokeDevice)))
	mux.Handle("PUT /api/v1/users/me/password", s.auth(http.HandlerFunc(s.changePassword)))
}

// listDevices is a GET, which the guard lets through, so it demands the device token itself.
func (s *server) listDevices(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get(deviceTokenHeader)
	if _, err := s.authn.Lookup(token); err != nil {
		s.writeDeviceError(w, token, err)
		return
	}
	list, err := s.devices.ListDevices(token)
	if err != nil {
		s.writeDeviceError(w, token, err)
		return
	}
	out := make([]deviceView, 0, len(list))
	for _, d := range list {
		out = append(out, deviceView{ID: d.ID, Name: d.Name, Created: d.Created, LastSeen: d.LastSeen, Method: d.Method, Current: d.Current})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

func (s *server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	if !s.limits.manage.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	id := r.PathValue("id")
	if !deviceIDPattern.MatchString(id) {
		writeError(w, http.StatusNotFound, codeNotFound, "no such device")
		return
	}
	switch err := s.devices.RevokeDevice(r.Context(), id); {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, auth.ErrNoSuchDevice):
		writeError(w, http.StatusNotFound, codeNotFound, "no such device")
	default:
		s.log.Error("revoke device failed", "err", err)
		writeError(w, http.StatusInternalServerError, codeInternal, "could not revoke device")
	}
}
