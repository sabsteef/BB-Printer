package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Account management for an operator who is already authenticated elsewhere (the admin page). Unlike the
// device-bound calls in manage.go these need no device token, so nothing on the API may reach them.

// UserNames lists the local accounts.
func (s *Service) UserNames() []string { return s.users.Names() }

// AddUser creates a local account.
func (s *Service) AddUser(ctx context.Context, name, password string) error {
	name = normalizeName(name)
	if err := checkNewPassword(password, "", name); err != nil {
		return err
	}
	return s.hashing(ctx, func() error { return s.users.AddWithPassword(name, password) })
}

// SetUserPassword replaces the password of an account and, when revoke is set, revokes its devices.
func (s *Service) SetUserPassword(ctx context.Context, name, password string, revoke bool) error {
	name = normalizeName(name)
	if err := checkNewPassword(password, "", name); err != nil {
		return err
	}
	if err := s.hashing(ctx, func() error { return s.users.SetPassword(name, password) }); err != nil {
		return err
	}
	s.emit(ctx, Event{Kind: EventPasswordChanged, User: name, Method: MethodPassword, Reason: "admin"})
	if revoke {
		return s.revokeOtherDevices(ctx, name, "")
	}
	return nil
}

// ActiveDevices returns the registered devices that are not revoked, oldest first, without token hashes.
func (s *Service) ActiveDevices() ([]Device, error) {
	all, err := s.devices.List()
	if err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(all))
	for _, d := range all {
		if d.Revoked == nil {
			out = append(out, d)
		}
	}
	return out, nil
}

// hashing runs fn in the single slot password hashing uses (CPU cap).
func (s *Service) hashing(ctx context.Context, fn func() error) error {
	select {
	case s.hashSem <- struct{}{}:
		defer func() { <-s.hashSem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return fn()
}

// RemoveAllUsers deletes the accounts in dir under the store lock, so no writer can bring them back.
func RemoveAllUsers(dir string) error {
	unlock, err := lockStore(dir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(filepath.Join(dir, usersFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", usersFile, err)
	}
	return nil
}
