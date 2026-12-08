// Package ftps talks to the printer's implicit-TLS FTP server on port 990.
package ftps

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"

	"bbprinter/internal/config"
)

const (
	port        = "990"
	dialTimeout = 10 * time.Second
	// ioTimeout bounds every single read, write and TLS handshake, so an unresponsive printer
	// fails an operation instead of hanging it. It is an idle limit: a steady transfer is never cut off.
	ioTimeout = 30 * time.Second
)

// timeouts are the time limits applied to every FTPS connection.
type timeouts struct{ dial, io time.Duration }

var defaultTimeouts = timeouts{dial: dialTimeout, io: ioTimeout}

// PinSource returns the pinned TLS config for a host:port.
type PinSource interface {
	Config(name string) *tls.Config
}

// Conn is a logged-in FTPS session. It is not safe for concurrent use.
type Conn struct {
	c     *ftp.ServerConn
	conns *connLog
}

// connLog remembers the connections the dial func made: the first is the control connection, the
// latest after it is the current data connection. Closing that one aborts a stuck transfer.
type connLog struct {
	mu      sync.Mutex
	control net.Conn
	latest  net.Conn
}

func (l *connLog) add(c net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.control == nil {
		l.control = c
	}
	l.latest = c
}

// closeData closes the newest data connection, if there is one.
func (l *connLog) closeData() {
	l.mu.Lock()
	c := l.latest
	l.mu.Unlock()
	if c != nil && c != l.control {
		_ = c.Close()
	}
}

// Dial connects with the pinned certificate and logs in with the printer's access code.
func Dial(p config.Printer, pins PinSource) (*Conn, error) {
	return dial(net.JoinHostPort(p.Host, port), tlsConfig(p, pins), p.AccessCode, defaultTimeouts)
}

func dial(addr string, cfg *tls.Config, accessCode string, to timeouts) (*Conn, error) {
	// A custom dial func is used for the control and the data connections alike, so both are wrapped.
	log := &connLog{}
	dialFunc := func(network, address string) (net.Conn, error) {
		raw, err := (&net.Dialer{Timeout: to.dial}).Dial(network, address)
		if err != nil {
			return nil, err
		}
		g := &guardedConn{Conn: tls.Client(raw, cfg), idle: to.io}
		log.add(g)
		return g, nil
	}
	c, err := ftp.Dial(addr, ftp.DialWithDialFunc(dialFunc), ftp.DialWithDisabledEPSV(true))
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := c.Login("bblp", accessCode); err != nil {
		_ = c.Quit()
		return nil, fmt.Errorf("login: %w", err)
	}
	return &Conn{c: c, conns: log}, nil
}

// tlsConfig keys the TLS session cache on the host: the printer requires the data connection
// to resume the control connection's session, and Go would otherwise key on ip:port, which differs per data port.
func tlsConfig(p config.Printer, pins PinSource) *tls.Config {
	cfg := pins.Config(net.JoinHostPort(p.Host, port)).Clone()
	cfg.ServerName = p.Host
	return cfg
}

// ErrInvalidPath is returned for a remote path that is empty or holds control characters.
// FTP is a line protocol, so a CR or LF in a path would inject commands.
var ErrInvalidPath = errors.New("ftps: invalid remote path")

func checkPath(p string) error {
	if p == "" {
		return ErrInvalidPath
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidPath
		}
	}
	return nil
}

func (c *Conn) List(dir string) ([]*ftp.Entry, error) {
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	return c.c.List(dir)
}

// Retr streams the remote file into w and returns the number of bytes copied. When ctx ends the
// data connection is closed, so a stalled transfer returns at once with ctx's cause.
func (c *Conn) Retr(ctx context.Context, path string, w io.Writer) (int64, error) {
	if err := checkPath(path); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, context.Cause(ctx)
	}
	r, err := c.c.Retr(path)
	if err != nil {
		return 0, err
	}
	stop := context.AfterFunc(ctx, c.conns.closeData)
	n, copyErr := io.Copy(w, r)
	if !stop() || ctx.Err() != nil {
		// Aborted: the data connection is gone and the session is unusable; the pool drops it.
		return n, context.Cause(ctx)
	}
	closeErr := r.Close()
	if copyErr != nil {
		return n, copyErr
	}
	return n, closeErr
}

// Stor streams r into the remote file. When ctx ends the data connection is closed and the
// reader is no longer read.
func (c *Conn) Stor(ctx context.Context, path string, r io.Reader) error {
	if err := checkPath(path); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	stop := context.AfterFunc(ctx, c.conns.closeData)
	err := c.c.Stor(path, &ctxReader{ctx: ctx, r: r})
	if !stop() || ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// ctxReader fails reads once ctx has ended.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, context.Cause(c.ctx)
	}
	return c.r.Read(p)
}

// Rename moves a remote file (RNFR/RNTO).
func (c *Conn) Rename(from, to string) error {
	if err := checkPath(from); err != nil {
		return err
	}
	if err := checkPath(to); err != nil {
		return err
	}
	return c.c.Rename(from, to)
}

// Delete removes one remote file.
func (c *Conn) Delete(path string) error {
	if err := checkPath(path); err != nil {
		return err
	}
	return c.c.Delete(path)
}

// Ping checks that the control connection still answers.
func (c *Conn) Ping() error { return c.c.NoOp() }

func (c *Conn) Close() error {
	return c.c.Quit()
}

// guardedConn is a TLS connection that arms a fresh deadline before every read, write and handshake.
// The handshake is lazy, as the ftp library expects for data connections.
type guardedConn struct {
	*tls.Conn
	idle time.Duration
}

func (g *guardedConn) arm() { _ = g.Conn.SetDeadline(time.Now().Add(g.idle)) }

func (g *guardedConn) Read(b []byte) (int, error)  { g.arm(); return g.Conn.Read(b) }
func (g *guardedConn) Write(b []byte) (int, error) { g.arm(); return g.Conn.Write(b) }
func (g *guardedConn) Handshake() error            { g.arm(); return g.Conn.Handshake() }
