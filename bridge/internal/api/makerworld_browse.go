package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"lanbridge/internal/makerworld"
)

const (
	mwBrowseRequests = 90  // feed, search, model and favourite requests per client per mwWindow
	mwImageRequests  = 300 // picture requests per client per mwWindow
	mwLoginRequests  = 5   // login attempts per client per mwWindow
	maxMWID          = 1 << 40
	defaultPageLimit = 20
)

// MakerWorldBrowser is the browsing, favourites, picture and account side of the MakerWorld service.
// Implementations must keep the account token on the bridge.
type MakerWorldBrowser interface {
	Feed(ctx context.Context, kind string, offset, limit int) (makerworld.Page, error)
	Search(ctx context.Context, query, sort string, offset, limit int) (makerworld.Page, error)
	Model(ctx context.Context, id int64) (makerworld.Detail, error)
	Favorites(ctx context.Context, offset, limit int) (makerworld.Page, error)
	SetFavorite(ctx context.Context, id int64, on bool) error
	Image(ctx context.Context, rawURL string, width int) (makerworld.Image, error)
	Navs(ctx context.Context) ([]makerworld.Nav, error)
	Login(ctx context.Context, req makerworld.LoginRequest) (string, error)
	Logout() error
}

type makerWorldBrowse struct {
	*makerWorldHandlers
	b      MakerWorldBrowser
	browse *clientLimiter
	images *clientLimiter
	login  *clientLimiter // keyed by device id
	cool   *loginCooldownT
	s      *server
}

func (s *server) registerMakerWorldBrowse(mux *router, h *makerWorldHandlers) {
	b, ok := s.opts.MakerWorld.(MakerWorldBrowser)
	if !ok {
		return
	}
	bh := &makerWorldBrowse{
		makerWorldHandlers: h, b: b, s: s,
		browse: newClientLimiter(mwBrowseRequests, mwWindow, time.Now),
		images: newClientLimiter(mwImageRequests, mwWindow, time.Now),
		login:  newClientLimiter(mwLoginRequests, mwWindow, time.Now),
		cool:   newLoginCooldown(time.Now),
	}
	dev := func(l *clientLimiter, f http.HandlerFunc) http.Handler {
		return s.auth(s.deviceAuth(bh.limit(l, f)))
	}
	mux.Handle("GET /api/v1/makerworld/feed", dev(bh.browse, bh.feed))
	mux.Handle("GET /api/v1/makerworld/navs", dev(bh.browse, bh.navs))
	mux.Handle("GET /api/v1/makerworld/search", dev(bh.browse, bh.search))
	mux.Handle("GET /api/v1/makerworld/models/{id}", dev(bh.browse, bh.model))
	mux.Handle("GET /api/v1/makerworld/favorites", dev(bh.browse, bh.favorites))
	mux.Handle("POST /api/v1/makerworld/favorites/{id}", dev(bh.browse, bh.setFavorite(true)))
	mux.Handle("DELETE /api/v1/makerworld/favorites/{id}", dev(bh.browse, bh.setFavorite(false)))
	mux.Handle("GET /api/v1/makerworld/images", dev(bh.images, bh.image))
	mux.Handle("POST /api/v1/makerworld/login", s.auth(s.deviceAuth(bh.limitDevice(bh.login, bh.signIn))))
	mux.Handle("DELETE /api/v1/makerworld/login", dev(bh.browse, bh.signOut))
}

func (h *makerWorldBrowse) limit(l *clientLimiter, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(clientKey(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(mwWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		next(w, r)
	})
}

// deviceID is the id of the device behind the (already checked) device token.
func (h *makerWorldBrowse) deviceID(r *http.Request) string {
	d, err := h.s.authn.Authenticate(r.Header.Get(deviceTokenHeader))
	if err != nil {
		return "unknown"
	}
	return d.ID
}

// limitDevice is limit keyed by device id instead of network address.
func (h *makerWorldBrowse) limitDevice(l *clientLimiter, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.allow(h.deviceID(r)) {
			w.Header().Set("Retry-After", strconv.Itoa(int(mwWindow/time.Second)))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many requests")
			return
		}
		next(w, r)
	})
}

// paging reads offset and limit; anything not a plain number in range is refused.
func paging(r *http.Request) (offset, limit int, ok bool) {
	q := r.URL.Query()
	limit = defaultPageLimit
	var err error
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil {
			return 0, 0, false
		}
	}
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil {
			return 0, 0, false
		}
	}
	if offset < 0 || offset > makerworld.MaxOffset || limit < 1 || limit > makerworld.MaxPageLimit {
		return 0, 0, false
	}
	return offset, limit, true
}

func modelID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0 && id <= maxMWID
}

func (h *makerWorldBrowse) bad(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request")
}

func (h *makerWorldBrowse) feed(w http.ResponseWriter, r *http.Request) {
	offset, limit, ok := paging(r)
	kind := r.URL.Query().Get("kind")
	if !ok || !validFeedKind(kind) {
		h.bad(w)
		return
	}
	p, err := h.b.Feed(r.Context(), kind, offset, limit)
	h.reply(w, p, err)
}

func validFeedKind(k string) bool {
	return k == "recommended" || k == "trending" || makerworld.ValidNavKey(k)
}

func (h *makerWorldBrowse) navs(w http.ResponseWriter, r *http.Request) {
	n, err := h.b.Navs(r.Context())
	if err != nil {
		h.failBrowse(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	writeJSON(w, http.StatusOK, n)
}

func (h *makerWorldBrowse) search(w http.ResponseWriter, r *http.Request) {
	offset, limit, ok := paging(r)
	q := r.URL.Query()
	text := makerworld.CleanQuery(q.Get("q"))
	if !ok || text == "" || len(q.Get("q")) > 4*makerworld.MaxQueryRunes {
		h.bad(w)
		return
	}
	p, err := h.b.Search(r.Context(), text, q.Get("sort"), offset, limit)
	h.reply(w, p, err)
}

func (h *makerWorldBrowse) model(w http.ResponseWriter, r *http.Request) {
	id, ok := modelID(r)
	if !ok {
		h.bad(w)
		return
	}
	d, err := h.b.Model(r.Context(), id)
	if err != nil {
		h.failBrowse(w, err)
		return
	}
	writeJSON(w, http.StatusOK, makerworld.MarkH2D(d, mountedNozzles(h.s.state.Snapshot().State)))
}

func (h *makerWorldBrowse) favorites(w http.ResponseWriter, r *http.Request) {
	offset, limit, ok := paging(r)
	if !ok {
		h.bad(w)
		return
	}
	p, err := h.b.Favorites(r.Context(), offset, limit)
	h.reply(w, p, err)
}

func (h *makerWorldBrowse) setFavorite(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := modelID(r)
		if !ok {
			h.bad(w)
			return
		}
		if err := h.b.SetFavorite(r.Context(), id, on); err != nil {
			h.failBrowse(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "favorited": on})
	}
}

func (h *makerWorldBrowse) image(w http.ResponseWriter, r *http.Request) {
	width := 0
	if v := r.URL.Query().Get("w"); v != "" {
		var err error
		if width, err = strconv.Atoi(v); err != nil || !makerworld.ValidImageWidth(width) {
			h.bad(w)
			return
		}
	}
	img, err := h.b.Image(r.Context(), r.URL.Query().Get("url"), width)
	if err != nil {
		h.failBrowse(w, err)
		return
	}
	w.Header().Set("Content-Type", img.Type)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Content-Length", strconv.Itoa(len(img.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img.Data)
}

func (h *makerWorldBrowse) signIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Account  string `json:"account"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeStrict(w, r, 4<<10, &body); err != nil {
		h.bad(w)
		return
	}
	dev := h.deviceID(r)
	if wait := h.cool.blocked(dev); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "too many failed logins; try again later")
		return
	}
	status, err := h.b.Login(r.Context(), makerworld.LoginRequest{Account: body.Account, Password: body.Password, Code: body.Code})
	if err != nil {
		h.loginFailed(w, r, err)
		return
	}
	h.cool.reset(h.deviceID(r))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "token_set": h.svc.TokenSet()})
}

// loginFailed counts refused logins towards the device's cooldown, then answers.
func (h *makerWorldBrowse) loginFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, makerworld.ErrBadCredentials) {
		h.cool.fail(h.deviceID(r))
	}
	h.failBrowse(w, err)
}

func (h *makerWorldBrowse) signOut(w http.ResponseWriter, _ *http.Request) {
	if err := h.b.Logout(); err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "could not clear token")
		return
	}
	writeJSON(w, http.StatusOK, makerWorldSettings{TokenSet: h.svc.TokenSet()})
}

func (h *makerWorldBrowse) reply(w http.ResponseWriter, p makerworld.Page, err error) {
	if err != nil {
		h.failBrowse(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *makerWorldBrowse) failBrowse(w http.ResponseWriter, err error) {
	// Errors carry only a sentinel and an upstream status code, never tokens or upstream bodies.
	h.s.log.Warn("makerworld request failed", "err", err)
	switch {
	case errors.Is(err, makerworld.ErrInvalid):
		h.bad(w)
	case errors.Is(err, makerworld.ErrLoginUnsupported):
		writeError(w, http.StatusNotImplemented, "login_unsupported", "this MakerWorld login cannot be done safely from the bridge; paste a token instead")
	case errors.Is(err, makerworld.ErrBadCredentials):
		writeError(w, http.StatusUnprocessableEntity, codeInvalidCredentials, "MakerWorld refused the login")
	case errors.Is(err, makerworld.ErrBadFile), errors.Is(err, makerworld.ErrTooLarge):
		writeError(w, http.StatusBadGateway, codeUpstream, "not a usable picture")
	default:
		h.fail(w, err)
	}
}

// mountedNozzles reads the nozzle diameters from the printer report: print.device.nozzle.info[].diameter, with
// print.nozzle_diameter (number or numeric string) as fallback. Unknown state gives an empty list.
func mountedNozzles(state map[string]any) []float64 {
	pr, _ := state["print"].(map[string]any)
	if pr == nil {
		pr = state // tolerate a bare print section
	}
	var out []float64
	if dev, ok := pr["device"].(map[string]any); ok {
		if noz, ok := dev["nozzle"].(map[string]any); ok {
			if info, ok := noz["info"].([]any); ok {
				for _, n := range info {
					if m, ok := n.(map[string]any); ok {
						if d := diameter(m["diameter"]); d > 0 {
							out = append(out, d)
						}
					}
				}
			}
		}
	}
	if len(out) == 0 {
		if d := diameter(pr["nozzle_diameter"]); d > 0 {
			out = append(out, d)
		}
	}
	return out
}

func diameter(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return 0
}

const (
	loginMaxFailures = 5
	loginCooldown    = 15 * time.Minute
)

// loginCooldown locks a device out of MakerWorld login for 15 minutes after 5 refused logins in a row.
type loginCooldownT struct {
	mu    sync.Mutex
	now   func() time.Time
	fails map[string]int
	until map[string]time.Time
}

func newLoginCooldown(now func() time.Time) *loginCooldownT {
	return &loginCooldownT{now: now, fails: map[string]int{}, until: map[string]time.Time{}}
}

// blocked returns the remaining lockout, or 0.
func (c *loginCooldownT) blocked(dev string) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u, ok := c.until[dev]; ok {
		if wait := u.Sub(c.now()); wait > 0 {
			return wait
		}
		delete(c.until, dev)
		delete(c.fails, dev)
	}
	return 0
}

func (c *loginCooldownT) fail(dev string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fails[dev]++; c.fails[dev] >= loginMaxFailures {
		c.until[dev] = c.now().Add(loginCooldown)
	}
}

func (c *loginCooldownT) reset(dev string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.fails, dev)
	delete(c.until, dev)
}
