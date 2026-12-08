package admin

import (
	"context"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"bbprinter/internal/auth"
	"bbprinter/internal/config"
)

const (
	adminUser   = "admin"
	maxFormBody = 8 << 10
	// pageWait bounds one request, password hashing included.
	pageWait = 20 * time.Second
)

//go:embed web
var web embed.FS

// Accounts is the bridge's own account and device store (*auth.Service).
type Accounts interface {
	UserNames() []string
	AddUser(ctx context.Context, name, password string) error
	SetUserPassword(ctx context.Context, name, password string, revoke bool) error
	ActiveDevices() ([]auth.Device, error)
	RevokeDevice(ctx context.Context, id string) error
}

// Options are the parts of the bridge the page manages.
type Options struct {
	// Gate holds the admin password: an auth.Service on its own directory, separate from the app accounts.
	Gate     *auth.Service
	Accounts Accounts
	Settings *Store
	// Running is the configuration this process started with.
	Running config.Config
	// Pair builds a pairing code; id and secret may be empty.
	Pair func(url, id, secret string) (string, error)
	// RotateToken replaces the bridge token on disk; nil when the token comes from the environment.
	RotateToken func() error
	// Restart stops the process so that Docker starts it again.
	Restart func()
	// Printer and Check set up the printer; the printer part is hidden when either is nil.
	Printer PrinterSettings
	Check   PrinterCheck
	// Busy reports a print in progress.
	Busy func() bool
	Log  *slog.Logger
	Now  func() time.Time
}

type server struct {
	Options
	sessions *sessions
	tmpl     *template.Template

	mu        sync.Mutex
	setupOpen bool            // no admin password yet: the first visitor on the home network chooses it
	pending   *pendingPrinter // a checked printer waiting for the confirmation of its certificate
	lastCheck time.Time       // the last printer check, see checkGap
}

// New returns the page's handler. Setup is open only when there was no admin password at start.
func New(o Options) (http.Handler, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	s := &server{Options: o, sessions: newSessions(o.Now)}
	tmpl, err := template.New("page.html").Funcs(template.FuncMap{"t": func(string) string { return "" }}).ParseFS(web, "web/page.html")
	if err != nil {
		return nil, err
	}
	s.tmpl = tmpl
	if len(o.Gate.UserNames()) == 0 {
		s.setupOpen = true
		o.Log.Warn("admin page: no password yet; open the page now and choose one")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /lang/{lang}", s.setLanguage)
	mux.HandleFunc("GET /style.css", s.asset("web/style.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /copy.js", s.asset("web/copy.js", "text/javascript; charset=utf-8"))
	for path, h := range map[string]http.HandlerFunc{
		"/logout": s.logout, "/users/add": s.addUser, "/users/password": s.userPassword, "/devices/revoke": s.revokeDevice,
		"/pairing/settings": s.pairingSettings, "/pairing/code": s.pairingCode, "/switches": s.switches,
		"/token/rotate": s.rotateToken, "/restart": s.restart, "/password": s.ownPassword,
		"/printer/check": s.checkPrinter, "/printer/save": s.savePrinter,
	} {
		mux.HandleFunc("POST "+path, s.signedIn(h))
	}
	return s.protect(http.NewCrossOriginProtection().Handler(mux)), nil
}

// protect keeps everything but the home network out and sets the security headers.
func (s *server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !homeNetwork(r) {
			http.Error(w, "only available on the home network", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
		ctx, cancel := context.WithTimeout(r.Context(), pageWait)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(auth.WithClientKey(ctx, remoteIP(r))))
	})
}

var tailscale = netip.MustParsePrefix("100.64.0.0/10")

// homeNetwork refuses anything that came through Cloudflare and any sender outside the private ranges.
func homeNetwork(r *http.Request) bool {
	for name := range r.Header {
		if strings.HasPrefix(name, "Cf-") || name == "Cdn-Loop" {
			return false
		}
	}
	ip := net.ParseIP(remoteIP(r))
	if ip == nil {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	return ip.IsLoopback() || config.IsLANIP(ip) || (ok && tailscale.Contains(addr.Unmap()))
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *server) asset(name, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := web.ReadFile(name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write(data)
	}
}

func (s *server) signedIn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.live(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		next(w, r)
	}
}

// live reports a valid session of an admin account that still exists (`bridge admin reset` removes it).
func (s *server) live(r *http.Request) bool {
	return len(s.Gate.UserNames()) > 0 && s.sessions.valid(r)
}

func (s *server) pendingSetup() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setupOpen
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	if !s.pendingSetup() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if pw := r.PostFormValue("password"); pw != r.PostFormValue("again") {
		s.show(w, r, page{Error: "The two passwords differ."})
		return
	} else if err := s.Gate.AddUser(r.Context(), adminUser, pw); err != nil {
		s.fail(w, r, err)
		return
	}
	s.mu.Lock()
	s.setupOpen = false
	s.mu.Unlock()
	s.Log.Info("admin page: password set")
	s.startSession(w, r)
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if s.pendingSetup() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if s.passwordOK(w, r) {
		s.startSession(w, r)
	}
}

// passwordOK checks the admin password of the form; on failure it has shown the page.
func (s *server) passwordOK(w http.ResponseWriter, r *http.Request) bool {
	if _, err := s.Gate.CheckPassword(r.Context(), adminUser, r.PostFormValue("admin_password")); err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request) {
	cookie, err := s.sessions.start()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if key, ok := sessionKey(r); ok {
		s.mu.Lock()
		if s.pending != nil && s.pending.session == key {
			s.pending = nil
		}
		s.mu.Unlock()
	}
	s.sessions.end(r)
	http.SetCookie(w, clearCookie())
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// fail shows the page with a message for err; unknown errors are logged and shown as a general one.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var locked *auth.LockedError
	var weak *auth.WeakPasswordError
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.show(w, r, page{Error: "The admin password is wrong."})
	case errors.Is(err, auth.ErrRateLimited), errors.As(err, &locked):
		s.show(w, r, page{Error: "Too many attempts. Wait a while and try again."})
	case errors.As(err, &weak):
		s.show(w, r, page{Error: "Choose a password of at least 12 characters that differs from the name."})
	case errors.Is(err, auth.ErrUserExists):
		s.show(w, r, page{Error: "This name already exists."})
	case errors.Is(err, auth.ErrNoSuchUser), errors.Is(err, auth.ErrNoSuchDevice):
		s.show(w, r, page{Error: "This no longer exists."})
	default:
		s.Log.Error("admin page", "path", r.URL.Path, "err", err)
		s.show(w, r, page{Error: "That did not work. See the log of the bridge."})
	}
}
