// Package auth implements device trust for the bridge: local accounts, SSO through
// Cloudflare Access, lockout, and long-lived revocable per-device credentials.
package auth

import (
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalidCredentials covers unknown user, wrong password and bad SSO code or verifier.
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrRateLimited reports the global login rate limit.
	ErrRateLimited = errors.New("too many login attempts")
	// ErrLoginRequired reports a missing or unknown device credential.
	ErrLoginRequired = errors.New("login required")
	// ErrDeviceRevoked reports a credential that was valid once and has been revoked.
	ErrDeviceRevoked = errors.New("device revoked")
	// ErrSSOUnavailable reports that SSO is off, or that no usable Access JWT or key set is present.
	ErrSSOUnavailable = errors.New("sso unavailable")
	// ErrSSODenied reports a JWT that is invalid or whose user lacks the required group.
	ErrSSODenied = errors.New("sso denied")
	// ErrStoreUnavailable reports that the device store could not be read; control fails closed.
	ErrStoreUnavailable = errors.New("device store unavailable")
	// ErrTooManyDevices reports that the active device limit is reached.
	ErrTooManyDevices = errors.New("too many registered devices")
)

// LockedError reports a locked account and how long the lock still lasts.
type LockedError struct{ RetryAfter time.Duration }

func (e *LockedError) Error() string {
	return fmt.Sprintf("account locked for %d seconds", int(e.RetryAfter.Seconds())+1)
}
