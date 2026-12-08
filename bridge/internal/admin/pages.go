package admin

import (
	"bytes"
	"html/template"
	"net/http"
	"regexp"
	"strings"
	"time"

	"lanbridge/internal/auth"
)

type device struct{ ID, Name, User, LastSeen string }

type toggle struct {
	Name, Title, Detail string
	On                  bool
}

type page struct {
	Lang          string
	Setup, In     bool
	Error, Notice string
	// Code is a pairing code, shown once.
	Code string

	Users           []string
	Devices         []device
	URL             string
	AccessSet       bool
	Switches        []toggle
	RestartNeeded   bool
	Busy, CanRotate bool
	Printer         printerView

	// pending is a printer checked by this request, shown for confirmation.
	pending *pendingPrinter
}

var (
	userPattern   = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)
	devicePattern = regexp.MustCompile(`^[0-9a-f]{12}$`)
)

// langCookie keeps the language the viewer chose. English is the default, whatever the browser asks for.
const langCookie = "bblang"

func language(r *http.Request) string {
	if c, err := r.Cookie(langCookie); err == nil && c.Value == "nl" {
		return "nl"
	}
	return "en"
}

// setLanguage remembers the chosen language for a year and goes back to the page.
func (s *server) setLanguage(w http.ResponseWriter, r *http.Request) {
	lang := r.PathValue("lang")
	if lang != "nl" {
		lang = "en"
	}
	http.SetCookie(w, &http.Cookie{Name: langCookie, Value: lang, Path: "/", MaxAge: 365 * 24 * 60 * 60,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	notice := ""
	if n, ok := notices[r.URL.Query().Get("done")]; ok {
		notice = n
	}
	s.show(w, r, page{Notice: notice})
}

// notices are the fixed messages a redirect may name.
var notices = map[string]string{
	"user": "The account was added.", "password": "The password was changed.", "device": "The device was revoked.",
	"pairing": "The pairing details were saved.", "switches": "Saved. Restart the bridge to apply it.",
	"restart": "The bridge is restarting. Reload this page in a moment.",
	"rotate":  "The bridge token was replaced and the bridge is restarting. Every device must pair again.",
	"printer": "The printer was saved. The bridge connects to it now.",
}

func done(w http.ResponseWriter, r *http.Request, what string) {
	http.Redirect(w, r, "/?done="+what, http.StatusSeeOther)
}

// show renders the page. p carries what the request produced; the rest is filled in for a signed-in viewer only.
func (s *server) show(w http.ResponseWriter, r *http.Request, p page) {
	p.Lang, p.Setup = language(r), s.pendingSetup()
	p.In = !p.Setup && s.live(r)
	if p.In {
		s.fill(&p)
	}
	t, err := s.tmpl.Clone()
	if err == nil {
		t.Funcs(template.FuncMap{"t": func(key string) string { return translate(p.Lang, key) }})
		var buf bytes.Buffer
		if err = t.Execute(&buf, p); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if p.Error != "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
			}
			_, _ = w.Write(buf.Bytes())
			return
		}
	}
	s.Log.Error("admin page: render", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (s *server) fill(p *page) {
	cfg, run := s.Settings.Get(), s.Running
	next := cfg.Apply(run)
	p.Users = s.Accounts.UserNames()
	list, err := s.Accounts.ActiveDevices()
	if err != nil {
		s.Log.Error("admin page: devices", "err", err)
		p.Error = "The device list could not be read."
	}
	for _, d := range list {
		p.Devices = append(p.Devices, device{ID: d.ID, Name: d.Name, User: d.User, LastSeen: d.LastSeen.Local().Format(time.DateTime)})
	}
	p.URL, p.AccessSet = cfg.PublicURL, cfg.AccessID != ""
	p.Switches = []toggle{
		{"print_start", "Start prints", "The app may start a print after a check and a confirmation.", next.PrintStart},
		{"slicer", "Slice on this server", "Needs the slicer container and the job directory, see the README.", next.SlicerDir != ""},
		{"calibration", "Calibration", "Not tested on a real printer. Moves the toolhead and the bed.", next.Calibration},
	}
	p.RestartNeeded = next.PrintStart != run.PrintStart || next.Calibration != run.Calibration || next.SlicerDir != run.SlicerDir
	p.Busy, p.CanRotate = s.Busy(), s.RotateToken != nil
	p.Printer = s.printerPart(p.pending)
}

func (s *server) addUser(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(r.PostFormValue("name")))
	if !userPattern.MatchString(name) {
		s.show(w, r, page{Error: "A name has 3 to 32 characters: a-z, 0-9, dot, dash or underscore."})
		return
	}
	if err := s.Accounts.AddUser(r.Context(), name, r.PostFormValue("password")); err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("admin page: account added", "user", name)
	done(w, r, "user")
}

func (s *server) userPassword(w http.ResponseWriter, r *http.Request) {
	name := r.PostFormValue("name")
	if !userPattern.MatchString(name) {
		s.fail(w, r, auth.ErrNoSuchUser)
		return
	}
	if err := s.Accounts.SetUserPassword(r.Context(), name, r.PostFormValue("password"), r.PostFormValue("revoke") == "on"); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, "password")
}

func (s *server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("id")
	if !devicePattern.MatchString(id) {
		s.fail(w, r, auth.ErrNoSuchDevice)
		return
	}
	if err := s.Accounts.RevokeDevice(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, "device")
}

// pairingSettings stores the address and the Cloudflare service token. The token is write-only: empty fields keep
// the stored one, and the checkbox removes it.
func (s *server) pairingSettings(w http.ResponseWriter, r *http.Request) {
	address, err := cleanURL(r.PostFormValue("url"))
	if err != nil {
		s.show(w, r, page{Error: "Give the address as https://name, or http:// for an address on your home network."})
		return
	}
	id, okID := cleanKey(r.PostFormValue("access_id"))
	secret, okSecret := cleanKey(r.PostFormValue("access_secret"))
	if !okID || !okSecret || (id == "") != (secret == "") {
		s.show(w, r, page{Error: "Fill in both parts of the Cloudflare service token, or neither."})
		return
	}
	// The address decides where the app sends its keys, so a session alone may not change it.
	if !s.passwordOK(w, r) {
		return
	}
	drop := r.PostFormValue("access_drop") == "on"
	err = s.Settings.Update(func(c Settings) Settings {
		c.PublicURL = address
		if drop {
			c.AccessID, c.AccessSecret = "", ""
		} else if id != "" {
			c.AccessID, c.AccessSecret = id, secret
		}
		return c
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Warn("admin page: pairing details changed")
	done(w, r, "pairing")
}

func (s *server) pairingCode(w http.ResponseWriter, r *http.Request) {
	cfg := s.Settings.Get()
	if cfg.PublicURL == "" {
		s.show(w, r, page{Error: "Save the address of the bridge first."})
		return
	}
	if !s.passwordOK(w, r) {
		return
	}
	code, err := s.Pair(cfg.PublicURL, cfg.AccessID, cfg.AccessSecret)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("admin page: pairing code shown")
	s.show(w, r, page{Code: code})
}

func (s *server) switches(w http.ResponseWriter, r *http.Request) {
	on := func(name string) *bool { v := r.PostFormValue(name) == "on"; return &v }
	err := s.Settings.Update(func(c Settings) Settings {
		c.PrintStart, c.Calibration, c.Slicer = on("print_start"), on("calibration"), on("slicer")
		return c
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.Log.Info("admin page: switches saved")
	done(w, r, "switches")
}

const busyText = "A print is running. Wait until it is finished."

func (s *server) rotateToken(w http.ResponseWriter, r *http.Request) {
	if s.RotateToken == nil {
		s.show(w, r, page{Error: "The token comes from BRIDGE_TOKEN and cannot be replaced here."})
		return
	}
	if s.Busy() {
		s.show(w, r, page{Error: busyText})
		return
	}
	if !s.passwordOK(w, r) {
		return
	}
	if s.Busy() { // checking the password takes a moment
		s.show(w, r, page{Error: busyText})
		return
	}
	if err := s.RotateToken(); err != nil {
		s.Log.Error("admin page: replace token", "err", err)
		s.show(w, r, page{Error: "Replacing the token failed. It may have changed already; check after the next restart."})
		return
	}
	s.Log.Warn("admin page: bridge token replaced")
	done(w, r, "rotate")
	s.Restart()
}

func (s *server) restart(w http.ResponseWriter, r *http.Request) {
	if s.Busy() {
		s.show(w, r, page{Error: busyText})
		return
	}
	s.Log.Warn("admin page: restart")
	done(w, r, "restart")
	s.Restart()
}

// ownPassword changes the admin password and signs every session out.
func (s *server) ownPassword(w http.ResponseWriter, r *http.Request) {
	if pw := r.PostFormValue("password"); pw != r.PostFormValue("again") {
		s.show(w, r, page{Error: "The two passwords differ."})
		return
	} else if !s.passwordOK(w, r) {
		return
	} else if err := s.Gate.SetUserPassword(r.Context(), adminUser, pw, false); err != nil {
		s.fail(w, r, err)
		return
	}
	s.sessions.endAll()
	done(w, r, "password")
}
