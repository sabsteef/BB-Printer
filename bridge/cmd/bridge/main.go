package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"lanbridge/internal/api"
	"lanbridge/internal/auth"
	"lanbridge/internal/camera"
	"lanbridge/internal/config"
	"lanbridge/internal/hms"
	"lanbridge/internal/liveactivity"
	"lanbridge/internal/ntfy"
	"lanbridge/internal/printer"
	"lanbridge/internal/probe"
	"lanbridge/internal/tlspin"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log, os.Args[1:]); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, args []string) error {
	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if os.Getenv("BRIDGE_READ_ONLY") != "" {
		log.Warn("BRIDGE_READ_ONLY is ignored: control now requires a registered device; remove it from the environment")
	}
	if len(args) > 0 && (args[0] == "user" || args[0] == "device") {
		return runAccountCommand(cfg.DataDir, args, os.Stdout)
	}
	if len(args) > 0 && args[0] == "admin" {
		return runAdminCommand(cfg.DataDir, args, os.Stdout)
	}
	token, created, err := config.Token(cfg.DataDir, cfg.Token)
	if err != nil {
		return err
	}
	if created {
		log.Warn("generated a new API token; show it with: bridge token")
	}
	pins, err := tlspin.NewStore(filepath.Join(cfg.DataDir, "pins"), log)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve(ctx, cfg, token, pins, log)
	case "token":
		fmt.Println(token)
		return nil
	case "pair":
		// bridge pair <public-url> [-]: with "-" the Cloudflare Access token JSON is read from stdin,
		// e.g. docker compose exec -T bridge /bridge pair https://host - < cf-access.json
		if len(args) < 2 || len(args) > 3 || (len(args) == 3 && args[2] != "-") {
			return errors.New("usage: bridge pair <public-url> [-]   (\"-\" reads cf-access.json from stdin)")
		}
		var access io.Reader
		if len(args) == 3 {
			access = os.Stdin
		}
		code, err := pairingCode(args[1], token, access)
		if err != nil {
			return err
		}
		fmt.Println(code)
		return nil
	case "probe":
		p, ok, err := config.LoadPrinter(cfg.DataDir)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("no printer configured; set it via PUT /api/v1/printer first")
		}
		probe.Run(ctx, cfg.DataDir, p, pins, os.Stdout, log)
		return nil
	default:
		return fmt.Errorf("unknown command %q (use serve, token, pair, probe, user, device or admin)", cmd)
	}
}

func serve(ctx context.Context, cfg config.Config, token string, pins *tlspin.Store, log *slog.Logger) error {
	adminSettings, cfg := loadAdminSettings(cfg, log)
	ctx, restart := context.WithCancel(ctx)
	defer restart()
	store := printer.NewStore()
	tokens, err := liveactivity.OpenStore(cfg.DataDir, log)
	if err != nil {
		return err
	}
	ntfySvc := ntfy.NewService(ntfy.Options{DataDir: cfg.DataDir, Log: log, Snapshot: ntfySnapshot(cfg)})
	authSvc, err := auth.New(cfg.DataDir, auth.Options{Notifier: ntfySvc, SSO: cfg.SSO, TrustedProxies: cfg.TrustedProxies, OnRevoke: dropTokensOnRevoke(tokens, log), Log: log})
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	manager := printer.NewManager(cfg.DataDir, store, pins, log, printer.DefaultConnector)
	cameraHandler, err := startCamera(ctx, cfg, manager, pins, log)
	if err != nil {
		return err
	}
	if err := manager.Start(); err != nil {
		return err
	}
	defer manager.Close()

	hmsTexts := hms.NewStore(filepath.Join(cfg.DataDir, "hms"), log)
	go hmsTexts.Run(ctx)
	var hidden sync.Map // codes already logged
	hms.SetTextless(func(ecode string) bool {
		p, ok := manager.Printer()
		if !ok || !hmsTexts.Textless(hms.ModelOf(p.Serial), ecode) {
			return false
		}
		if _, seen := hidden.LoadOrStore(ecode, true); !seen {
			log.Info("hms: code without text does not block a print", "code", ecode)
		}
		return true
	})

	d := deps{manager: manager, store: store, pins: pins, auth: authSvc, tokens: tokens, ntfy: ntfySvc, hmsTexts: hmsTexts, log: log}
	opts, err := wireOptions(ctx, cfg, d, api.Options{Camera: cameraHandler, HMS: hmsTexts})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.New(token, authSvc, manager, store, manager, opts, log),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       60 * time.Second,
		// Request contexts end on shutdown so open event streams don't stall it.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	defer startAdmin(ctx, cfg, token, d, adminSettings, restart)()
	log.Info("bridge listening", "addr", cfg.Listen, "login_methods", authSvc.LoginMethods())

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// startCamera runs the pinned RTSPS relay and keeps go2rtc's stream in sync with the
// configured printer. It returns nil when no go2rtc URL is configured.
func startCamera(ctx context.Context, cfg config.Config, manager *printer.Manager, pins *tlspin.Store, log *slog.Logger) (http.Handler, error) {
	if cfg.Go2RTC == nil {
		log.Info("camera disabled (BRIDGE_GO2RTC_URL not set)")
		return nil, nil
	}
	ln, err := net.Listen("tcp", cfg.RelayListen)
	if err != nil {
		return nil, fmt.Errorf("camera relay: %w", err)
	}
	target := func() (string, bool) {
		p, ok := manager.Printer()
		return net.JoinHostPort(p.Host, "322"), ok
	}
	relay := camera.NewRelay(target, pins, log, 4)
	go func() {
		if err := relay.Serve(ctx, ln); err != nil {
			log.Error("camera relay stopped", "err", err)
		}
	}()
	g2r := camera.NewGo2RTC(cfg.Go2RTC, cfg.RelayAddr, log)
	manager.OnChange(func(p config.Printer) { go g2r.SyncWithRetry(ctx, p) })
	go g2r.Watch(ctx, manager.Printer, 30*time.Second)
	return camera.NewProxy(cfg.Go2RTC), nil
}
