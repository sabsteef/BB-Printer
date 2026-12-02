package auth

import (
	"context"
	"log/slog"
	"time"
)

// EventKind names a security event.
type EventKind string

const (
	// EventNewDevice is emitted when a login registered a new device.
	EventNewDevice EventKind = "new_device"
	// EventLockout is emitted when failed attempts locked a login name.
	EventLockout EventKind = "lockout"
	// EventLoginFailed is emitted for every rejected credential check.
	EventLoginFailed EventKind = "login_failed"
	// EventDeviceRevoked is emitted when a device credential is revoked through the API.
	EventDeviceRevoked EventKind = "device_revoked"
	// EventSSODenied is emitted when an SSO attempt is rejected.
	EventSSODenied EventKind = "sso_denied"
)

// Event is a structured security event. It never carries passwords, tokens, JWTs or codes.
type Event struct {
	Kind       EventKind
	User       string
	Method     string
	DeviceName string
	DeviceID   string
	LockedFor  time.Duration
	// Reason is a short fixed description such as "wrong audience"; never token content.
	Reason string
	At     time.Time
}

// Notifier is the hook for the notification lane. Only EventNewDevice and EventLockout reach it.
// Implementations must not block for long and must not log secrets.
type Notifier interface {
	Notify(ctx context.Context, e Event)
}

func notifies(k EventKind) bool { return k == EventNewDevice || k == EventLockout }

func (s *Service) emit(ctx context.Context, e Event) {
	e.At = s.now()
	attrs := []any{"event", string(e.Kind)}
	if e.User != "" {
		attrs = append(attrs, "user", e.User)
	}
	if e.Method != "" {
		attrs = append(attrs, "method", e.Method)
	}
	if e.DeviceID != "" {
		attrs = append(attrs, "device_id", e.DeviceID, "device_name", e.DeviceName)
	}
	if e.LockedFor > 0 {
		attrs = append(attrs, "locked_for", e.LockedFor.String())
	}
	if e.Reason != "" {
		attrs = append(attrs, "reason", e.Reason)
	}
	level := slog.LevelInfo
	if e.Kind != EventNewDevice {
		level = slog.LevelWarn
	}
	s.log.Log(ctx, level, "auth event", attrs...)
	if s.notifier != nil && notifies(e.Kind) {
		s.notifier.Notify(ctx, e)
	}
}
