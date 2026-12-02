// Package camera exposes the printer's RTSPS camera to go2rtc and proxies go2rtc to the app.
package camera

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	dialTimeout = 10 * time.Second
	defaultIdle = 30 * time.Second
)

// TargetFunc returns the printer camera address (host:port), or false when no printer is configured.
type TargetFunc func() (addr string, ok bool)

type PinSource interface {
	Config(name string) *tls.Config
}

// Relay accepts plain TCP (from go2rtc on the internal network) and forwards it over a
// pinned TLS connection to the printer, so the printer certificate is always verified.
type Relay struct {
	target TargetFunc
	pins   PinSource
	log    *slog.Logger
	slots  chan struct{}
	idle   time.Duration
}

func NewRelay(target TargetFunc, pins PinSource, log *slog.Logger, maxConns int) *Relay {
	return &Relay{target: target, pins: pins, log: log, slots: make(chan struct{}, maxConns), idle: defaultIdle}
}

func (r *Relay) Serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go r.handle(ctx, conn)
	}
}

func (r *Relay) handle(ctx context.Context, down net.Conn) {
	defer down.Close()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	default:
		r.log.Warn("camera relay: too many connections")
		return
	}
	addr, ok := r.target()
	if !ok {
		return
	}
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: dialTimeout}, Config: r.pins.Config(addr)}
	up, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		r.log.Warn("camera relay: printer connection failed", "err", err)
		return
	}
	defer up.Close()
	pipe(down, up, r.idle)
}

// pipe connects the go2rtc side a with the printer side b. It returns once either side is done or no bytes moved in
// either direction for idle, closing both. One quiet direction is normal while streaming;
// both quiet means a half-dead connection (e.g. a port forwarder that never forwards FIN).
func pipe(a, b net.Conn, idle time.Duration) {
	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			a.Close()
			b.Close()
		})
	}
	var lastActive atomic.Int64
	lastActive.Store(time.Now().UnixNano())
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(idle / 4)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if time.Since(time.Unix(0, lastActive.Load())) > idle {
					closeBoth()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // client -> printer: RTSP requests, scheme upgraded
		defer wg.Done()
		defer closeBoth()
		_ = rewriteRequests(b, activityReader{a, &lastActive})
	}()
	go func() { // printer -> client: responses and media, untouched
		defer wg.Done()
		defer closeBoth()
		if _, err := io.Copy(a, activityReader{b, &lastActive}); err != nil && !errors.Is(err, net.ErrClosed) {
			return
		}
	}()
	wg.Wait()
	close(done)
}

type activityReader struct {
	r    io.Reader
	last *atomic.Int64
}

func (a activityReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.last.Store(time.Now().UnixNano())
	}
	return n, err
}
