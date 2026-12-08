package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"bbprinter/internal/admin"
	"bbprinter/internal/auth"
	"bbprinter/internal/config"
	"bbprinter/internal/printer"
)

// restartDelay lets the page's answer reach the browser before the process stops.
const restartDelay = 500 * time.Millisecond

func adminDir(dataDir string) string { return filepath.Join(dataDir, "admin") }

// loadAdminSettings puts the switches stored by the management page on top of cfg. They count only while the page is
// on; unreadable settings switch everything the page controls off rather than falling back to the environment.
func loadAdminSettings(cfg config.Config, log *slog.Logger) (*admin.Store, config.Config) {
	if cfg.AdminListen == "" {
		return nil, cfg
	}
	store, err := admin.OpenStore(adminDir(cfg.DataDir))
	if err != nil {
		log.Error("admin settings unreadable: print start, calibration and slicing are off until they are set again", "err", err)
	}
	out := store.Get().Apply(cfg)
	if out.PrintStart != cfg.PrintStart || out.Calibration != cfg.Calibration || out.SlicerDir != cfg.SlicerDir {
		log.Warn("switches of the admin page win over the environment", "print_start", out.PrintStart, "calibration", out.Calibration, "slicer", out.SlicerDir != "")
	}
	return store, out
}

// startAdmin runs the management page next to the API and returns its stop function. A fault in the page never
// takes the bridge down.
func startAdmin(ctx context.Context, cfg config.Config, token string, d deps, settings *admin.Store, restart func()) func() {
	srv, err := adminServer(ctx, cfg, token, d, settings, restart)
	if err != nil {
		d.log.Error("admin page is off", "err", err)
		return func() {}
	}
	if srv == nil {
		return func() {}
	}
	go func() {
		if err := srv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			d.log.Error("admin page stopped", "err", err)
		}
	}()
	return func() { _ = srv.Close() }
}

// adminServer builds the management page on its own TLS listener; nil when BRIDGE_ADMIN_LISTEN is not set.
func adminServer(ctx context.Context, cfg config.Config, token string, d deps, settings *admin.Store, stop func()) (*http.Server, error) {
	if cfg.AdminListen == "" {
		return nil, nil
	}
	dir := adminDir(cfg.DataDir)
	var notifier auth.Notifier
	if d.ntfy != nil {
		notifier = d.ntfy
	}
	gate, err := auth.New(dir, auth.Options{Notifier: notifier, Log: d.log})
	if err != nil {
		return nil, fmt.Errorf("admin page: %w", err)
	}
	cert, fingerprint, err := admin.LoadCertificate(dir, time.Now())
	if err != nil {
		return nil, err
	}
	o := admin.Options{
		Gate: gate, Accounts: d.auth, Settings: settings, Running: cfg, Log: d.log,
		Pair: func(url, id, secret string) (string, error) {
			if id == "" {
				return encodePairing(url, token, nil)
			}
			return encodePairing(url, token, &accessToken{ClientID: id, ClientSecret: secret})
		},
		Busy:    func() bool { return printState(d.store.Snapshot()).Active },
		Restart: func() { time.AfterFunc(restartDelay, stop) },
	}
	if d.pins != nil && d.manager != nil {
		o.Printer, o.Check = d.manager, printer.NewChecker(d.pins)
	}
	if cfg.Token == "" {
		o.RotateToken = func() error { return config.RotateToken(cfg.DataDir) }
	}
	h, err := admin.New(o)
	if err != nil {
		return nil, fmt.Errorf("admin page: %w", err)
	}
	d.log.Info("admin page listening", "addr", cfg.AdminListen, "certificate_sha256", fingerprint)
	return &http.Server{
		Addr: cfg.AdminListen, Handler: h, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return ctx },
	}, nil
}

const adminUsage = "usage:\n  bridge admin reset   forget the password of the admin page; restart the bridge and choose a new one at once"

// runAdminCommand implements `bridge admin reset`, the way back in after a forgotten admin password.
func runAdminCommand(dataDir string, args []string, out io.Writer) error {
	if len(args) != 2 || args[1] != "reset" {
		return errors.New(adminUsage)
	}
	if err := auth.RemoveAllUsers(adminDir(dataDir)); err != nil {
		return fmt.Errorf("admin reset: %w", err)
	}
	_, err := fmt.Fprintln(out, "admin password removed; restart the bridge, then open the page at once and choose a new password")
	return err
}
