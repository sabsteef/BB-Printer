package printer

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"lanbridge/internal/config"
	"lanbridge/internal/tlspin"
)

const (
	checkTimeout = 8 * time.Second
	cameraPort   = "322"
)

// Check failures. They never carry the access code.
var (
	ErrUnreachable        = errors.New("printer unreachable")
	ErrCertChanged        = errors.New("printer certificate differs from the confirmed fingerprint")
	ErrAccessCodeRejected = errors.New("printer rejected the access code")
	// ErrNotLAN reports a hostname that resolves outside the private LAN ranges.
	ErrNotLAN = errors.New("host resolves outside the local network")
)

// PinState compares the certificate a host presents with the stored pin.
type PinState string

const (
	PinNew      PinState = "new_host"
	PinMatch    PinState = "match"
	PinMismatch PinState = "mismatch"
)

// Peer is what a bare TLS handshake learned about a host.
type Peer struct {
	Fingerprint string
	Pin         PinState
}

// PinStore is the pin storage the Checker needs. *tlspin.Store implements it.
type PinStore interface {
	Pinned(name string) (string, bool, error)
	Replace(name, fingerprint string) error
	Forget(name string) error
	Observe(record func(fingerprint string)) *tls.Config
	Expect(fingerprint string) *tls.Config
}

// Checker tests a printer connection before it is saved, in two steps so the access code never
// travels over a connection whose certificate nobody confirmed: Handshake only reads the
// certificate, Authenticate sends the access code over a connection pinned to a confirmed fingerprint.
type Checker struct {
	pins        PinStore
	port        string
	timeout     time.Duration
	lookup      func(ctx context.Context, host string) ([]net.IP, error)
	connectMQTT func(ctx context.Context, p config.Printer, tlsCfg *tls.Config, port string, timeout time.Duration) error
}

func NewChecker(pins PinStore) *Checker {
	return &Checker{pins: pins, port: strconv.Itoa(mqttPort), timeout: checkTimeout, connectMQTT: connectOnce, lookup: lookupIPs}
}

func lookupIPs(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// dialHost returns the address to dial for host. A hostname is resolved here and every address
// must be a LAN address, so a .local or .lan name cannot be pointed at an outside machine.
func (c *Checker) dialHost(ctx context.Context, host string) (string, error) {
	if ip := net.ParseIP(host); ip != nil {
		return host, nil
	}
	ips, err := c.lookup(ctx, host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("%w: cannot resolve host", ErrUnreachable)
	}
	for _, ip := range ips {
		if !config.IsLANIP(ip) {
			return "", ErrNotLAN
		}
	}
	return ips[0].String(), nil
}

func (c *Checker) pinName(host string) string { return net.JoinHostPort(host, c.port) }

// Handshake performs a TLS handshake with host and reports the certificate fingerprint and how it
// compares with the stored pin. It sends no application data.
func (c *Checker) Handshake(ctx context.Context, host string) (Peer, error) {
	var fp string
	addr, err := c.dialHost(ctx, host)
	if err != nil {
		return Peer{}, err
	}
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: c.timeout},
		Config:    c.pins.Observe(func(f string) { fp = f }),
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(addr, c.port))
	if err != nil {
		return Peer{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	_ = conn.Close()
	if fp == "" {
		return Peer{}, fmt.Errorf("%w: no certificate", ErrUnreachable)
	}
	stored, ok, err := c.pins.Pinned(c.pinName(host))
	if err != nil {
		return Peer{}, err
	}
	state := PinNew
	if ok {
		state = PinMismatch
		if stored == fp {
			state = PinMatch
		}
	}
	return Peer{Fingerprint: fp, Pin: state}, nil
}

// Authenticate opens an MQTT session pinned to fingerprint, sends the credentials and hangs up.
// It publishes nothing.
func (c *Checker) Authenticate(ctx context.Context, p config.Printer, fingerprint string) error {
	if !tlspin.ValidFingerprint(fingerprint) {
		return errors.New("invalid fingerprint")
	}
	addr, err := c.dialHost(ctx, p.Host)
	if err != nil {
		return err
	}
	p.Host = addr
	return classifyConnectError(c.connectMQTT(ctx, p, c.pins.Expect(fingerprint), c.port, c.timeout))
}

// Pin stores a confirmed fingerprint for host, replacing an older pin. The camera pin of the host
// is dropped so it pins again on its next connection instead of failing on a replaced certificate.
func (c *Checker) Pin(host, fingerprint string) error {
	if err := c.pins.Replace(c.pinName(host), fingerprint); err != nil {
		return err
	}
	return c.pins.Forget(net.JoinHostPort(host, cameraPort))
}

func classifyConnectError(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, tlspin.ErrFingerprintMismatch), strings.Contains(msg, "fingerprint mismatch"):
		return ErrCertChanged
	case strings.Contains(msg, "bad user name or password"), strings.Contains(msg, "not authorized"):
		return ErrAccessCodeRejected
	case errors.Is(err, ErrUnreachable), errors.Is(err, ErrNotLAN):
		return err
	default:
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
}

func connectOnce(ctx context.Context, p config.Printer, tlsCfg *tls.Config, port string, timeout time.Duration) error {
	clientID, err := randomClientID()
	if err != nil {
		return err
	}
	opts := mqtt.NewClientOptions().
		AddBroker("ssl://" + net.JoinHostPort(p.Host, port)).
		SetClientID(clientID).
		SetUsername("bblp").
		SetPassword(p.AccessCode).
		SetTLSConfig(tlsCfg).
		SetProtocolVersion(4).
		SetConnectTimeout(timeout).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false)
	cl := mqtt.NewClient(opts)
	tok := cl.Connect()
	done := make(chan struct{})
	go func() { tok.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		cl.Disconnect(0)
		return fmt.Errorf("%w: %v", ErrUnreachable, ctx.Err())
	case <-time.After(timeout + time.Second):
		cl.Disconnect(0)
		return fmt.Errorf("%w: timeout", ErrUnreachable)
	}
	if err := tok.Error(); err != nil {
		return err
	}
	cl.Disconnect(100)
	return nil
}
