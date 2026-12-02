// Package ntfy sends printer and security events to a user-run ntfy server, which forwards them to the ntfy iPhone app.
package ntfy

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	maxServerLen = 256
	maxTokenLen  = 512

	// DefaultPriority is the ntfy priority of ordinary events.
	DefaultPriority = 3
)

var topicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Events are the per-event switches.
type Events struct {
	PrintStarted   bool `json:"print_started"`
	PrintFinished  bool `json:"print_finished"`
	PrintFailed    bool `json:"print_failed"`
	PrintPaused    bool `json:"print_paused"`
	HMSError       bool `json:"hms_error"`
	HMSWarning     bool `json:"hms_warning"`
	FilamentRunout bool `json:"filament_runout"`
	NewDevice      bool `json:"new_device"`
	Lockout        bool `json:"lockout"`
}

// Enabled reports whether events of kind k are switched on.
func (e Events) Enabled(k Kind) bool {
	switch k {
	case KindPrintStarted:
		return e.PrintStarted
	case KindPrintFinished:
		return e.PrintFinished
	case KindPrintFailed:
		return e.PrintFailed
	case KindPrintPaused:
		return e.PrintPaused
	case KindHMSError:
		return e.HMSError
	case KindHMSWarning:
		return e.HMSWarning
	case KindFilamentRunout:
		return e.FilamentRunout
	case KindNewDevice:
		return e.NewDevice
	case KindLockout:
		return e.Lockout
	}
	return false
}

// DefaultEvents is what an unconfigured bridge reports: the events worth a buzz on the phone.
func DefaultEvents() Events {
	return Events{PrintFinished: true, PrintFailed: true, HMSError: true, FilamentRunout: true, NewDevice: true, Lockout: true}
}

// Settings are the stored settings, including the write-only token.
type Settings struct {
	Server                 string `json:"server"`
	Topic                  string `json:"topic"`
	Token                  string `json:"token,omitempty"`
	DefaultPriority        int    `json:"default_priority"`
	Events                 Events `json:"events"`
	AttachSnapshotOnFinish bool   `json:"attach_snapshot_on_finish"`
	// Language of the message texts: "nl" or "en". Files without it load as "en".
	Language string `json:"language"`
}

// Lang returns the supported language of the settings.
func (s Settings) Lang() string { return NormalizeLang(s.Language) }

// Configured reports whether messages can be sent.
func (s Settings) Configured() bool { return s.Server != "" && s.Topic != "" }

// View is what GET returns: never the token, only whether one is stored.
type View struct {
	Configured             bool   `json:"configured"`
	Server                 string `json:"server"`
	Topic                  string `json:"topic"`
	TokenSet               bool   `json:"token_set"`
	DefaultPriority        int    `json:"default_priority"`
	Events                 Events `json:"events"`
	AttachSnapshotOnFinish bool   `json:"attach_snapshot_on_finish"`
	Language               string `json:"language"`
}

// View hides the token.
func (s Settings) View() View {
	prio := s.DefaultPriority
	if prio == 0 {
		prio = DefaultPriority
	}
	return View{Configured: s.Configured(), Server: s.Server, Topic: s.Topic, TokenSet: s.Token != "",
		DefaultPriority: prio, Events: s.Events, AttachSnapshotOnFinish: s.AttachSnapshotOnFinish, Language: s.Lang()}
}

// Input is the PUT body. Token is tri-state: absent keeps the stored token, "" clears it, anything else replaces it.
type Input struct {
	Server                 string  `json:"server"`
	Topic                  string  `json:"topic"`
	Token                  *string `json:"token"`
	DefaultPriority        int     `json:"default_priority"`
	Events                 Events  `json:"events"`
	AttachSnapshotOnFinish bool    `json:"attach_snapshot_on_finish"`
	// Language is "nl" or "en"; empty means "en". Anything else is rejected.
	Language string `json:"language"`
}

// ValidationError is a rejected input. Its message names fields, never values.
type ValidationError struct {
	Msg string
	// Code is a machine-readable reason; empty means a plain invalid request.
	Code string
}

// CodeTokenRequired is returned when the server changes but the stored token would be reused.
const CodeTokenRequired = "token_required"

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// apply validates in and returns the settings that replace prev.
func (in Input) apply(prev Settings) (Settings, error) {
	server, err := NormalizeServer(in.Server)
	if err != nil {
		return Settings{}, err
	}
	if !topicPattern.MatchString(in.Topic) {
		return Settings{}, invalid("topic must be 1-64 characters of letters, digits, - and _")
	}
	if in.DefaultPriority < 1 || in.DefaultPriority > 5 {
		return Settings{}, invalid("default_priority must be between 1 and 5")
	}
	if in.Language != "" && in.Language != LangEN && in.Language != LangNL {
		return Settings{}, invalid("language must be \"nl\" or \"en\"")
	}
	token := prev.Token
	if in.Token == nil && prev.Token != "" && server != prev.Server {
		// The stored token must not follow the user's messages to another host.
		return Settings{}, &ValidationError{Code: CodeTokenRequired, Msg: "token opnieuw invullen bij ander serveradres"}
	}
	if in.Token != nil {
		// Pasted tokens often carry a trailing newline or space; those are never part of a token.
		token = strings.TrimFunc(*in.Token, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) })
		if err := validToken(token); err != nil {
			return Settings{}, err
		}
	}
	return Settings{Server: server, Topic: in.Topic, Token: token, DefaultPriority: in.DefaultPriority,
		Events: in.Events, AttachSnapshotOnFinish: in.AttachSnapshotOnFinish, Language: NormalizeLang(in.Language)}, nil
}

func validToken(t string) error {
	if len(t) > maxTokenLen {
		return invalid("token too long")
	}
	for _, r := range t {
		if r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r) {
			return invalid("token contains invalid characters")
		}
	}
	return nil
}

// validate checks stored settings, so a hand-edited file cannot bypass the input rules.
func (s Settings) validate() error {
	_, err := Input{Server: s.Server, Topic: s.Topic, Token: &s.Token, DefaultPriority: s.DefaultPriority}.apply(Settings{})
	return err
}

// NormalizeServer accepts https URLs, and http only toward a private LAN or loopback address.
// A host name over http passes here and is checked again when connecting, against the address it resolves to.
func NormalizeServer(raw string) (string, error) {
	if raw == "" || len(raw) > maxServerLen {
		return "", invalid("server must be an http(s) URL of at most %d characters", maxServerLen)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", invalid("server must be an http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", invalid("server must not contain credentials, query or fragment")
	}
	if !allowLoopbackForTests && internalHostname(u.Hostname()) {
		return "", invalid("server must be a public or LAN host, not this machine or an internal service name")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if addr, err := netip.ParseAddr(u.Hostname()); err == nil && !lanAddr(addr) {
			return "", invalid("http is only allowed toward a private LAN address; use https")
		}
	default:
		return "", invalid("server must start with https:// or http://")
	}
	if strings.ContainsAny(u.Hostname(), " \t\r\n") {
		return "", invalid("server must be an http(s) URL")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// internalHostname reports names that point at the bridge's own machine or compose network: localhost, anything
// under .localhost or .internal, a dotless service name (go2rtc, slicer, bridge, cloudflared) and loopback, unspecified
// or link-local address literals. A real ntfy server is a dotted public or LAN name or a private LAN address.
func internalHostname(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || blockedAddr(addr)
	}
	return h == "" || !strings.Contains(h, ".") ||
		strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal")
}

// lanAddr reports private, unique-local and loopback addresses.
func lanAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback()
}

// blockedAddr lists addresses no ntfy request may reach, whatever the scheme.
func blockedAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast()
}

// ErrNotConfigured is returned when a message is requested before server and topic are set.
var ErrNotConfigured = errors.New("ntfy is not configured")
