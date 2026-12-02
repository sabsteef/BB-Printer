package auth

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"
)

// EventPasswordChanged is emitted when an account changed its own password.
const EventPasswordChanged EventKind = "password_changed"

// Errors of ChangePassword beyond the login errors.
var (
	// ErrNotLocalAccount reports a device that did not log in with a local account (SSO).
	ErrNotLocalAccount = errors.New("device has no local account")
)

// WeakPasswordError reports why a new password was refused. Reason is a stable code.
type WeakPasswordError struct{ Reason string }

func (e *WeakPasswordError) Error() string { return "password refused: " + e.Reason }

// DeviceInfo is the public view of a registered device. It never carries the token hash.
type DeviceInfo struct {
	ID       string
	Name     string
	Method   string
	Created  time.Time
	LastSeen time.Time
	Current  bool
}

// ListDevices returns the active devices, oldest first; currentToken marks the caller's own.
func (s *Service) ListDevices(currentToken string) ([]DeviceInfo, error) {
	cur, err := s.devices.Lookup(currentToken)
	if err != nil {
		return nil, err
	}
	all, err := s.devices.List()
	if err != nil {
		return nil, err
	}
	out := make([]DeviceInfo, 0, len(all))
	for _, d := range all {
		if d.Revoked != nil {
			continue
		}
		out = append(out, DeviceInfo{ID: d.ID, Name: d.Name, Method: d.Method, Created: d.Created, LastSeen: d.LastSeen, Current: d.ID == cur.ID})
	}
	return out, nil
}

// RevokeDevice revokes a device by id. Revoking twice is fine; an unknown id gives ErrNoSuchDevice.
func (s *Service) RevokeDevice(ctx context.Context, id string) error {
	dev, err := s.devices.Revoke(id)
	if err != nil {
		return err
	}
	s.afterRevoke(ctx, dev)
	return nil
}

func (s *Service) afterRevoke(ctx context.Context, dev Device) {
	if s.onRevoke != nil {
		s.onRevoke(dev.ID)
	}
	s.emit(ctx, Event{Kind: EventDeviceRevoked, User: dev.User, Method: dev.Method, DeviceID: dev.ID, DeviceName: dev.Name})
}

func checkNewPassword(next, current, username string) error {
	switch {
	case !utf8.ValidString(next):
		return &WeakPasswordError{"invalid"}
	case utf8.RuneCountInString(next) < MinPasswordLength:
		return &WeakPasswordError{"too_short"}
	case len(next) > 128:
		return &WeakPasswordError{"too_long"}
	case next == username:
		return &WeakPasswordError{"same_as_username"}
	case next == current:
		return &WeakPasswordError{"same_as_current"}
	}
	return nil
}

// ChangePassword changes the password of the local account behind the calling device. The current
// password is checked first and shares the login rate limit and lockout, so a stolen device token
// cannot be used to guess it. With revokeOthers every other device of the account is revoked.
func (s *Service) ChangePassword(ctx context.Context, token, current, next string, revokeOthers bool) error {
	dev, err := s.devices.Lookup(token)
	if err != nil {
		return err
	}
	if dev.Method != MethodPassword {
		return ErrNotLocalAccount
	}
	if !s.loginWin.allow(ClientKeyFromContext(ctx)) {
		return ErrRateLimited
	}
	usr, known := s.users.Lookup(dev.User)
	if !known {
		return ErrNoSuchUser
	}
	key := usr.Name
	if remaining, locked := s.lock.check(key, usr.Hash); locked {
		return &LockedError{RetryAfter: remaining}
	}
	if err := checkNewPassword(next, current, usr.Name); err != nil {
		return err
	}
	ok, err := s.verifyAccount(ctx, usr, true, current)
	if err != nil {
		return err
	}
	if !ok {
		s.emit(ctx, Event{Kind: EventLoginFailed, User: usr.Name, Method: MethodPassword, Reason: "password change"})
		if d, locked := s.lock.fail(key, usr.Hash); locked {
			s.emit(ctx, Event{Kind: EventLockout, User: usr.Name, Method: MethodPassword, LockedFor: d})
			return &LockedError{RetryAfter: d}
		}
		return ErrInvalidCredentials
	}
	s.lock.success(key)
	if err := s.setPassword(ctx, usr.Name, next); err != nil {
		return err
	}
	s.emit(ctx, Event{Kind: EventPasswordChanged, User: usr.Name, Method: MethodPassword, DeviceID: dev.ID, DeviceName: dev.Name})
	if revokeOthers {
		return s.revokeOtherDevices(ctx, usr.Name, dev.ID)
	}
	return nil
}

// setPassword hashes under the same single-slot semaphore as verification (CPU cap).
func (s *Service) setPassword(ctx context.Context, name, password string) error {
	select {
	case s.hashSem <- struct{}{}:
		defer func() { <-s.hashSem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.users.SetPassword(name, password)
}

func (s *Service) revokeOtherDevices(ctx context.Context, user, keepID string) error {
	all, err := s.devices.List()
	if err != nil {
		return err
	}
	for _, d := range all {
		if d.Revoked != nil || d.User != user || d.ID == keepID {
			continue
		}
		dev, err := s.devices.Revoke(d.ID)
		if err != nil {
			return err
		}
		s.afterRevoke(ctx, dev)
	}
	return nil
}
