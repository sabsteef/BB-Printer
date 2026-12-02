package tunnel

import (
	"context"
	"crypto/tls"
	"io"
	"net"
)

// Target is the printer to talk to.
type Target struct{ Host, AccessCode string }

// PinSource returns the pinned TLS config for a name (internal/tlspin.Store).
type PinSource interface {
	Config(name string) *tls.Config
	Pinned(name string) (fingerprint string, ok bool, err error)
}

// Client dials a fresh tunnel session per operation: uploads are rare and a short-lived session keeps no
// state to go stale. Safe for concurrent use.
type Client struct {
	target func() (Target, bool)
	pins   PinSource
}

// NewClient builds a Client. target returns false while no printer is configured.
func NewClient(target func() (Target, bool), pins PinSource) *Client {
	return &Client{target: target, pins: pins}
}

func (c *Client) dial(ctx context.Context) (*Conn, error) {
	t, ok := c.target()
	if !ok {
		return nil, ErrNotConfigured
	}
	// The tunnel presents the same certificate as MQTT (8883), so it is checked against that pin. The pin must
	// already exist: the tunnel never trusts a certificate on first use.
	name := net.JoinHostPort(t.Host, "8883")
	if _, ok, err := c.pins.Pinned(name); err != nil || !ok {
		return nil, ErrNotPinned
	}
	cfg := c.pins.Config(name)
	return Dial(ctx, Config{Addr: net.JoinHostPort(t.Host, Port), TLS: cfg, AccessCode: t.AccessCode})
}

// Storages lists the storages that accept uploads.
func (c *Client) Storages(ctx context.Context) ([]string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.Storages(ctx)
}

// Exists reports whether name is taken on the internal storage.
func (c *Client) Exists(ctx context.Context, name string) (bool, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	return conn.Exists(ctx, StorageEMMC, name)
}

// Upload stores body (exactly size bytes) on the internal storage and returns its md5.
func (c *Client) Upload(ctx context.Context, name string, body io.ReadSeeker, size int64, progress func(int64)) (string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return conn.Upload(ctx, UploadSpec{Storage: StorageEMMC, Name: name, Size: size, Body: body, Progress: progress})
}
