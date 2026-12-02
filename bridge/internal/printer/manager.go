package printer

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"

	"lanbridge/internal/config"
)

var ErrNotConfigured = errors.New("no printer configured")

// Conn is a live printer session.
type Conn interface {
	Send(Request) error
	Close()
}

type Connector func(p config.Printer, tlsCfg *tls.Config, store *Store, log *slog.Logger) (Conn, error)

// DefaultConnector opens a real MQTT session.
func DefaultConnector(p config.Printer, tlsCfg *tls.Config, store *Store, log *slog.Logger) (Conn, error) {
	return Connect(p, tlsCfg, store, log)
}

type PinSource interface {
	Config(name string) *tls.Config
}

// Manager owns the printer settings and the current session, and swaps the session
// when the settings change.
type Manager struct {
	dataDir string
	store   *Store
	pins    PinSource
	log     *slog.Logger
	connect Connector

	mu         sync.Mutex
	printer    config.Printer
	configured bool
	conn       Conn
	onChange   func(config.Printer)
}

// OnChange registers a callback run after each successful (re)configuration. Set it before Start.
// The callback runs while the manager lock is held, so it must not call back into the manager.
func (m *Manager) OnChange(fn func(config.Printer)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = fn
}

func NewManager(dataDir string, store *Store, pins PinSource, log *slog.Logger, connect Connector) *Manager {
	return &Manager{dataDir: dataDir, store: store, pins: pins, log: log, connect: connect}
}

// Start connects to the stored printer, if any.
func (m *Manager) Start() error {
	p, ok, err := config.LoadPrinter(m.dataDir)
	if err != nil || !ok {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.swap(p)
}

// Configure validates and stores new settings, then reconnects.
func (m *Manager) Configure(p config.Printer) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if err := config.SavePrinter(m.dataDir, p); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.swap(p)
}

func (m *Manager) Printer() (config.Printer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.printer, m.configured
}

// Send forwards a request from the public command endpoint; non-public actions are rejected.
func (m *Manager) Send(r Request) error {
	if spec, ok := Lookup(r.Action); ok && !spec.Public {
		return ErrNotPublic
	}
	return m.SendInternal(r)
}

// SendWarn is Send that also returns the warnings built from the snapshot the request was checked against.
func (m *Manager) SendWarn(r Request) ([]string, error) {
	if spec, ok := Lookup(r.Action); ok && !spec.Public {
		return nil, ErrNotPublic
	}
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return nil, ErrNotConfigured
	}
	if ws, ok := conn.(interface {
		SendWarn(Request) ([]string, error)
	}); ok {
		return ws.SendWarn(r)
	}
	return nil, conn.Send(r)
}

// SendInternal forwards a request built by a validating endpoint; it also accepts non-public actions.
func (m *Manager) SendInternal(r Request) error {
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	if conn == nil {
		return ErrNotConfigured
	}
	return conn.Send(r)
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
	}
}

func (m *Manager) swap(p config.Printer) error {
	if m.conn != nil {
		m.conn.Close()
		m.conn = nil
	}
	m.store.Reset()
	pinName := net.JoinHostPort(p.Host, strconv.Itoa(mqttPort))
	conn, err := m.connect(p, m.pins.Config(pinName), m.store, m.log)
	if err != nil {
		return fmt.Errorf("connect printer: %w", err)
	}
	m.conn, m.printer, m.configured = conn, p, true
	m.log.Info("printer configured", "host", p.Host, "serial", p.Serial)
	if m.onChange != nil {
		m.onChange(p)
	}
	return nil
}
