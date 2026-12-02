package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"lanbridge/internal/config"
	"lanbridge/internal/hms"
	"lanbridge/internal/printer"
)

const (
	maxStreams         = 8
	heartbeatInterval  = 25 * time.Second
	streamWriteTimeout = 10 * time.Second
)

type Sender interface {
	Send(printer.Request) error
}

type StateSource interface {
	Snapshot() printer.Snapshot
	Subscribe() (<-chan printer.Snapshot, func())
}

type PrinterSettings interface {
	Printer() (config.Printer, bool)
	Configure(config.Printer) error
}

// HMSTexts resolves printer error codes to readable text.
type HMSTexts interface {
	Text(model string, kind hms.Kind, lang, ecode string) string
}

// Options are the optional backends; nil fields disable the matching endpoints.
// Each feature backend's interface and routes live in that feature's own file.
type Options struct {
	Camera         http.Handler
	HMS            HMSTexts
	Files          FileService
	Prints         PrintService
	HMSActions     HMSActionService
	Notify         NotifyService
	Ntfy           NtfyService
	BridgeSettings BridgeSettingsService
	MakerWorld     MakerWorldService
	Slicer         SliceService
	// PrinterCheck tests a printer connection and pins its certificate; nil disables /printer/check.
	PrinterCheck PrinterChecker
	Options      OptionsService
	History      HistoryService
}

type server struct {
	tokenHash [32]byte
	authn     Authenticator
	devices   DeviceManager
	sender    Sender
	state     StateSource
	settings  PrinterSettings
	opts      Options
	limits    limits
	streams   chan struct{}
	log       *slog.Logger
	routes    *router
	handler   http.Handler
}

func New(token string, authn Authenticator, sender Sender, state StateSource, settings PrinterSettings, opts Options, log *slog.Logger) http.Handler {
	return newServer(token, authn, sender, state, settings, opts, log).handler
}

func newServer(token string, authn Authenticator, sender Sender, state StateSource, settings PrinterSettings, opts Options, log *slog.Logger) *server {
	s := &server{
		tokenHash: sha256.Sum256([]byte(token)),
		authn:     authn,
		sender:    sender,
		state:     state,
		settings:  settings,
		opts:      opts,
		limits:    newLimits(),
		streams:   make(chan struct{}, maxStreams),
		log:       log,
	}
	mux := newRouter()
	s.routes = mux
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.Handle("GET /api/v1/info", s.auth(http.HandlerFunc(s.info)))
	mux.Handle("GET /api/v1/state", s.auth(http.HandlerFunc(s.snapshot)))
	mux.Handle("GET /api/v1/events", s.auth(http.HandlerFunc(s.events)))
	mux.Handle("POST /api/v1/commands", s.auth(http.HandlerFunc(s.command)))
	mux.Handle("GET /api/v1/hms", s.auth(http.HandlerFunc(s.hmsMessages)))
	if opts.Camera != nil {
		mux.Handle("GET /api/v1/camera/", s.auth(opts.Camera))
	}
	s.registerAuth(mux)
	s.registerFiles(mux)
	s.registerPrints(mux)
	s.registerHMSActions(mux)
	s.registerNotify(mux)
	s.registerNtfy(mux)
	s.registerBridgeSettings(mux)
	s.registerMakerWorld(mux)
	s.registerSlices(mux)
	s.registerPrinterCheck(mux)
	s.registerManagement(mux)
	s.registerOptions(mux)
	s.registerDeviceSettings(mux)
	s.registerHistory(mux)
	s.handler = securityHeaders(s.guard(mux))
	return s
}

func (s *server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.bearerOK(r) {
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) snapshot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.state.Snapshot())
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		writeError(w, http.StatusServiceUnavailable, codeBusy, "too many open streams")
		return
	}
	rc := http.NewResponseController(w)
	// The server-wide ReadTimeout would otherwise cancel this long-lived request.
	if err := rc.SetReadDeadline(time.Time{}); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")

	updates, cancel := s.state.Subscribe()
	defer cancel()
	send := func(write func() error) bool {
		// A client that stops reading must not pin this goroutine forever.
		if rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout)) != nil || write() != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(func() error { return writeEvent(w, s.state.Snapshot()) }) {
		return
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case snap, open := <-updates:
			if !open || !send(func() error { return writeEvent(w, snap) }) {
				return
			}
		case <-heartbeat.C:
			if !send(func() error { _, err := fmt.Fprint(w, ": ping\n\n"); return err }) {
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, snap printer.Snapshot) error {
	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: state\ndata: %s\n\n", data)
	return err
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
