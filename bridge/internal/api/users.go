package api

import (
	"errors"
	"net/http"

	"bbprinter/internal/auth"
)

const (
	reasonNotLocalAccount = "not_local_account"
	maxPasswordBody       = 1 << 10
)

type passwordBody struct {
	Current            string `json:"current"`
	New                string `json:"new"`
	RevokeOtherDevices bool   `json:"revoke_other_devices"`
}

// changePassword changes the password of the account behind the calling device.
func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	if !s.limits.manage.allow() {
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
		return
	}
	var body passwordBody
	if err := decodeStrict(w, r, maxPasswordBody, &body); err != nil || body.Current == "" || body.New == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}
	err := s.devices.ChangePassword(s.clientCtx(r), r.Header.Get(deviceTokenHeader), body.Current, body.New, body.RevokeOtherDevices)
	var weak *auth.WeakPasswordError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.As(err, &weak):
		writeErrorReason(w, http.StatusBadRequest, codeInvalidRequest, weak.Reason, "new password refused")
	case errors.Is(err, auth.ErrNotLocalAccount), errors.Is(err, auth.ErrNoSuchUser):
		writeErrorReason(w, http.StatusForbidden, codeInvalidAction, reasonNotLocalAccount, "this device has no local account")
	case errors.Is(err, auth.ErrLoginRequired), errors.Is(err, auth.ErrDeviceRevoked), errors.Is(err, auth.ErrStoreUnavailable):
		s.writeDeviceError(w, r.Header.Get(deviceTokenHeader), err)
	default:
		s.writeAuthError(w, err)
	}
}
