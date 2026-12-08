package makerworld

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// bEnv is a fake MakerWorld: handlers are registered per test, hits are counted per path.
type bEnv struct {
	svc     *Service
	srv     *httptest.Server
	dir     string
	logs    *bytes.Buffer
	mu      sync.Mutex
	hits    map[string]int
	auth    map[string][]string
	queries map[string][]string
}

func newBEnv(t *testing.T, routes map[string]http.HandlerFunc) *bEnv {
	t.Helper()
	e := &bEnv{hits: map[string]int{}, auth: map[string][]string{}, queries: map[string][]string{}, logs: &bytes.Buffer{}}
	mux := http.NewServeMux()
	for p, h := range routes {
		h := h
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			e.mu.Lock()
			e.hits[r.URL.Path]++
			e.auth[r.URL.Path] = append(e.auth[r.URL.Path], r.Header.Get("Authorization"))
			e.queries[r.URL.Path] = append(e.queries[r.URL.Path], r.URL.RawQuery)
			e.mu.Unlock()
			h(w, r)
		})
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	u, _ := url.Parse(e.srv.URL)
	e.dir = t.TempDir()
	ts, err := NewTokenStore(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(ts.Get)
	c.insecure = true
	c.hosts = map[string]bool{u.Hostname(): true}
	c.imageHosts = map[string]bool{u.Hostname(): true}
	c.base, _ = url.Parse(e.srv.URL + "/v1/")
	c.http = c.buildHTTP(true)
	e.svc = newService(e.dir, &fakeUp{max: 1 << 20}, ts, c, slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return e
}

func (e *bEnv) count(path string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hits[path]
}

func writeJSONBody(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

const hitsBody = `{"total":45,"hits":[
 {"id":1,"title":"<b>Benchy</b>\u0007","cover":"%s/img/a.png","likeCount":"12","downloadCount":340,"printCount":5,"designCreator":{"name":"Maker"}},
 {"id":2,"title":"Evil cover","cover":"https://evil.example/x.png"},
 {"id":0,"title":"skipped"}]}`

func TestFeedAndSearchCacheAndSanitise(t *testing.T) {
	var base string
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/search-service/select/design2": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, strings.ReplaceAll(hitsBody, "%s", base))
		},
		"/v1/search-service/select/design/nav2": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, `{"hits":[{"key":"design:1"},{"key":"design:2"}],"hasMore":true,"seed":7}`)
		},
		"/v1/design-service/design/1": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, `{"id":1,"title":"<b>Benchy</b>\u0007","cover":"`+base+`/img/a.png","likeCount":"12","designCreator":{"name":"Maker"}}`)
		},
		"/v1/design-service/design/2": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, `{"id":2,"title":"Evil cover","cover":"https://evil.example/x.png"}`)
		},
	})
	base = e.srv.URL
	ctx := context.Background()
	p, err := e.svc.Feed(ctx, "trending", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 2 || p.Items[0].Title != "Benchy" || p.Items[0].Likes != 12 || p.Items[0].Author != "Maker" ||
		p.Items[0].CoverURL == "" || p.Items[1].CoverURL != "" || p.NextOffset != 2 {
		t.Fatalf("unexpected page: %+v", p)
	}
	if _, err := e.svc.Feed(ctx, "trending", 0, 2); err != nil {
		t.Fatal(err)
	}
	if n := e.count("/v1/search-service/select/design/nav2"); n != 1 {
		t.Fatalf("expected a cached second call, upstream hits = %d", n)
	}
	// Without a signed-in account the personal feed is empty upstream, so "recommended" serves the cached trending page.
	if p, err := e.svc.Feed(ctx, "recommended", 0, 2); err != nil || len(p.Items) != 2 ||
		e.count("/v1/search-service/select/design/nav2") != 1 {
		t.Fatalf("recommended without account: %v, %d items", err, len(p.Items))
	}
	// Page 2 passes the seed seen on page 1; a category key is a feed too.
	if _, err := e.svc.Feed(ctx, "Trending", 2, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Feed(ctx, "category_400", 0, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Feed(ctx, "category_x", 0, 2); err == nil {
		t.Fatal("bad nav key accepted")
	}
	if got := e.queries["/v1/search-service/select/design/nav2"]; len(got) != 3 || !strings.Contains(got[1], "seed=7") ||
		!strings.Contains(got[2], "navKey=category_400") {
		t.Fatalf("nav2 queries: %v", got)
	}
	if _, err := e.svc.Search(ctx, "  bench\x00y  ", "likeCount", 0, 10); err != nil {
		t.Fatal(err)
	}
}

func TestBrowseRefusesBadInput(t *testing.T) {
	e := newBEnv(t, nil)
	ctx := context.Background()
	for name, err := range map[string]error{
		"kind":       second(e.svc.Feed(ctx, "evil", 0, 10)),
		"limit0":     second(e.svc.Feed(ctx, "trending", 0, 0)),
		"limit big":  second(e.svc.Feed(ctx, "trending", 0, 1000)),
		"offset":     second(e.svc.Feed(ctx, "trending", -1, 10)),
		"empty q":    second(e.svc.Search(ctx, " \t\x00 ", "", 0, 10)),
		"bad sort":   second(e.svc.Search(ctx, "x", "price;drop", 0, 10)),
		"model id 0": second2(e.svc.Model(ctx, 0)),
		"model huge": second2(e.svc.Model(ctx, maxID+1)),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if CleanQuery(strings.Repeat("a", 500)) != strings.Repeat("a", MaxQueryRunes) {
		t.Error("query not capped")
	}
	if _, err := e.svc.Favorites(ctx, 0, 10); !errors.Is(err, ErrNoToken) {
		t.Errorf("favorites without token: %v", err)
	}
	if err := e.svc.SetFavorite(ctx, 5, true); !errors.Is(err, ErrNoToken) {
		t.Errorf("like without token: %v", err)
	}
}

func second(_ Page, err error) error    { return err }
func second2(_ Detail, err error) error { return err }

func TestModelDetailAndH2D(t *testing.T) {
	var base string
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-service/design/42": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, strings.ReplaceAll(`{"id":42,"title":"Box","summary":"<p>Hello <script>alert(1)</script>&amp; bye</p><p>two</p>",
 "cover":"%s/img/c.png","hasLike":true,"likeCount":3,"designCreator":{"name":"Ann","avatar":"%s/img/av.png"},
 "instances":[
  {"id":"7","profileId":70,"title":"0.4 profile","plateCnt":2,"prediction":3600,"weight":"31.5","needAms":true,
   "compatibility":{"devModelName":"Bambu Lab H2D","nozzleDiameter":0.4},
   "otherCompatibility":[{"devModelName":"P1S","nozzleDiameter":0.4}],
   "instanceFilaments":[{"type":"PLA","color":"FF0000FF","name":"Red","usedWeight":12.5},{"type":"PETG","color":"bad<","usedWeight":3}],
   "pictures":[{"url":"%s/img/p1.png"},{"url":"https://evil.example/p.png"}]},
  {"id":8,"profileId":80,"title":"0.8","compatibility":{"devModelName":"H2D Pro","nozzleDiameter":0.8},"otherCompatibility":[{"devModelName":"Bambu Lab H2D","nozzleDiameter":0.8}]},
  {"id":9,"profileId":90,"title":"P1 only","compatibility":{"devModelName":"P1P","nozzleDiameter":0.4}}
 ]}`, "%s", base))
		},
	})
	base = e.srv.URL
	d, err := e.svc.Model(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if d.Description != "Hello & bye\n\ntwo" || strings.Contains(d.Description, "<") {
		t.Fatalf("description %q", d.Description)
	}
	if !d.Favorited || d.Author.Name != "Ann" || len(d.Images) != 2 || len(d.Profiles) != 3 {
		t.Fatalf("detail: %+v", d)
	}
	p := d.Profiles[0]
	if p.Plates != 2 || p.PrintSeconds != 3600 || p.WeightGrams != 31.5 || !p.NeedsAMS || len(p.Filaments) != 2 ||
		p.Filaments[0].Color != "FF0000FF" || p.Filaments[1].Color != "" || len(p.Compatibility) != 2 {
		t.Fatalf("profile: %+v", p)
	}
	flags := func(m Detail) [3]string {
		var out [3]string
		for i, pr := range m.Profiles {
			out[i] = pr.Status
		}
		return out
	}
	if got := flags(MarkH2D(d, []float64{0.4})); got != [3]string{"ready", "reslice_needed", "other_printer"} {
		t.Errorf("0.4 mounted: %v", got)
	}
	if got := flags(MarkH2D(d, []float64{0.8})); got != [3]string{"nozzle_mismatch", "reslice_needed", "other_printer"} {
		t.Errorf("0.8 mounted: %v", got)
	}
	// Unknown nozzles fail closed: never "ready".
	if got := flags(MarkH2D(d, nil)); got[0] != "nozzle_mismatch" || MarkH2D(d, nil).H2DCompatible {
		t.Errorf("unknown nozzles: %v", got)
	}
	if d.Profiles[0].H2DCompatible {
		t.Error("MarkH2D mutated its input")
	}
}

func TestFavoritesLikeAndTokenOnlyToAPI(t *testing.T) {
	var methods []string
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-user-service/my/profile": func(w http.ResponseWriter, r *http.Request) { writeJSONBody(w, 200, `{"uid":"555"}`) },
		"/v1/design-service/favorites/designs/555": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, `{"total":1,"hits":[{"id":9,"title":"Fav"}]}`)
		},
		"/v1/design-service/design/9/like": func(w http.ResponseWriter, r *http.Request) {
			methods = append(methods, r.Method)
			w.WriteHeader(200)
		},
	})
	if err := e.svc.SetToken("tok-1"); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Favorites(context.Background(), 0, 20)
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != 9 || p.NextOffset != 0 {
		t.Fatalf("favorites: %+v %v", p, err)
	}
	if err := e.svc.SetFavorite(context.Background(), 9, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetFavorite(context.Background(), 9, false); err != nil {
		t.Fatal(err)
	}
	if strings.Join(methods, ",") != "POST,DELETE" {
		t.Fatalf("methods %v", methods)
	}
	if a := e.auth["/v1/design-service/favorites/designs/555"]; len(a) != 1 || a[0] != "Bearer tok-1" {
		t.Fatalf("auth %v", a)
	}
}

func TestImageProxyRefusals(t *testing.T) {
	big := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, maxImageBytes+10)...)
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/img/ok.png": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte(pngBytes))
		},
		"/img/fake.png": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("not a png"))
		},
		"/img/svg": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte("<svg/>"))
		},
		"/img/html": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<b>"))
		},
		"/img/big.png": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(big)
		},
		"/img/redir": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://localhost:1/x.png", http.StatusFound)
		},
	})
	if err := e.svc.SetToken("tok-1"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	img, err := e.svc.Image(ctx, e.srv.URL+"/img/ok.png", 400)
	if err != nil || img.Type != "image/png" || string(img.Data) != pngBytes {
		t.Fatalf("ok: %+v %v", img, err)
	}
	if _, err := e.svc.Image(ctx, e.srv.URL+"/img/ok.png", 400); err != nil || e.count("/img/ok.png") != 1 {
		t.Fatalf("cache: hits %d", e.count("/img/ok.png"))
	}
	if q := e.queries["/img/ok.png"]; len(q) != 1 || q[0] != "x-oss-process=image%2Fresize%2Cw_400" {
		t.Fatalf("resize query: %v", q)
	}
	if _, err := e.svc.Image(ctx, e.srv.URL+"/img/ok.png?x-oss-process=image/resize,w_9999", 200); err != nil ||
		e.queries["/img/ok.png"][1] != "x-oss-process=image%2Fresize%2Cw_200" {
		t.Fatalf("existing process not replaced: %v %v", err, e.queries["/img/ok.png"])
	}
	if _, err := e.svc.Image(ctx, e.srv.URL+"/img/ok.png", 777); err == nil {
		t.Fatal("bad width accepted")
	}
	if a := e.auth["/img/ok.png"]; a[0] != "" {
		t.Fatalf("credentials sent to image host: %q", a[0])
	}
	for name, raw := range map[string]string{
		"svg":           e.srv.URL + "/img/svg",
		"bad magic":     e.srv.URL + "/img/fake.png",
		"html":          e.srv.URL + "/img/html",
		"too big":       e.srv.URL + "/img/big.png",
		"redirect away": e.srv.URL + "/img/redir",
		"other host":    "http://localhost:" + strings.Split(e.srv.URL, ":")[2] + "/img/ok.png",
		"scheme":        "ftp://127.0.0.1/img/ok.png",
		"userinfo":      "http://user@" + strings.TrimPrefix(e.srv.URL, "http://") + "/img/ok.png",
		"api host path": "https://api.bambulab.com/v1/user-service/my/profile",
		"empty":         "",
		"garbage":       "::::",
	} {
		if _, err := e.svc.Image(ctx, raw, 0); err == nil {
			t.Errorf("%s: expected refusal", name)
		}
	}
}

func TestDefaultImageHostsAreCDNOnly(t *testing.T) {
	for _, h := range []string{"api.bambulab.com", "makerworld.com", "evil.example"} {
		if imageHosts[h] {
			t.Errorf("%s must not be an image host", h)
		}
	}
	c := newClient(func() string { return "" })
	if c.imageHosts["public-cdn.bblmw.com"] != true {
		t.Error("cdn host missing")
	}
}

// loginServer plays the login endpoints with a fresh RSA key and records what it received.
type loginServer struct {
	key       *rsa.PrivateKey
	need      bool
	tfa       bool
	verify    bool
	deny      bool
	captcha   bool
	pubStatus int
	mu        sync.Mutex
	bodies    []map[string]string
	pwd       atomic.Value
}

func (l *loginServer) routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/v1/user-service/user/security/pubkey": func(w http.ResponseWriter, r *http.Request) {
			if l.pubStatus != 0 {
				w.WriteHeader(l.pubStatus)
				return
			}
			der, _ := x509.MarshalPKIXPublicKey(&l.key.PublicKey)
			pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
			b, _ := json.Marshal(map[string]any{"needEncrypt": l.need, "keyId": "k", "publicKey": pemKey, "challenge": "chal-123"})
			writeJSONBody(w, 200, string(b))
		},
		"/v1/user-service/user/login": func(w http.ResponseWriter, r *http.Request) {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			l.mu.Lock()
			l.bodies = append(l.bodies, in)
			l.mu.Unlock()
			switch {
			case l.captcha:
				writeJSONBody(w, 400, `{"message":"Captcha required"}`)
			case l.deny:
				writeJSONBody(w, 400, `{"message":"wrong"}`)
			case l.tfa && in["code"] == "":
				writeJSONBody(w, 200, `{"loginType":"tfa","tfaKey":"tk-9"}`)
			case l.verify && in["code"] == "":
				writeJSONBody(w, 200, `{"loginType":"verifyCode"}`)
			default:
				writeJSONBody(w, 200, `{"accessToken":"acc-1","refreshToken":"ref-1","expiresIn":7776000}`)
			}
		},
		"/v1/user-service/user/tfa/login": func(w http.ResponseWriter, r *http.Request) {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			l.mu.Lock()
			l.bodies = append(l.bodies, in)
			l.mu.Unlock()
			if in["tfaKey"] != "tk-9" || in["tfaCode"] != "123456" {
				writeJSONBody(w, 400, `{"message":"bad code"}`)
				return
			}
			writeJSONBody(w, 200, `{"accessToken":"acc-2","refreshToken":"ref-2"}`)
		},
		"/v1/user-service/user/sendemail/code": func(w http.ResponseWriter, r *http.Request) { writeJSONBody(w, 200, `{}`) },
	}
}

func newLogin(t *testing.T, mod func(*loginServer)) (*bEnv, *loginServer) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	l := &loginServer{key: key, need: true}
	if mod != nil {
		mod(l)
	}
	return newBEnv(t, l.routes()), l
}

const testPassword = "S3cret-pass-word!"

func TestLoginEncryptsPasswordAndStoresOnlyTokens(t *testing.T) {
	e, l := newLogin(t, nil)
	st, err := e.svc.Login(context.Background(), LoginRequest{Account: "me@example.com", Password: testPassword})
	if err != nil || st != LoginOK {
		t.Fatalf("login: %q %v", st, err)
	}
	b := l.bodies[0]
	if _, plain := b["password"]; plain || b["encryptedPassword"] == "" || b["account"] != "me@example.com" {
		t.Fatalf("body sent: %v", b)
	}
	ct, _ := base64.StdEncoding.DecodeString(b["encryptedPassword"])
	plain, err := rsa.DecryptOAEP(sha256.New(), nil, l.key, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	var inner map[string]string
	_ = json.Unmarshal(plain, &inner)
	if inner["pwd"] != testPassword || inner["challenge"] != "chal-123" {
		t.Fatalf("inner %v", inner)
	}
	if !e.svc.TokenSet() || e.svc.tokens.Refresh() != "ref-1" {
		t.Fatal("tokens not stored")
	}
	// Password never on disk or in logs.
	if strings.Contains(e.logs.String(), testPassword) || strings.Contains(e.logs.String(), b["encryptedPassword"]) {
		t.Fatal("password in logs")
	}
	entries, _ := os.ReadDir(e.dir)
	for _, f := range entries {
		data, _ := os.ReadFile(filepath.Join(e.dir, f.Name()))
		if bytes.Contains(data, []byte(testPassword)) {
			t.Fatalf("password found in %s", f.Name())
		}
		if f.Name() == tokensFile {
			if info, _ := f.Info(); info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode %v", f.Name(), info.Mode().Perm())
			}
		}
	}
	if err := e.svc.Logout(); err != nil || e.svc.TokenSet() || e.svc.tokens.Refresh() != "" {
		t.Fatalf("logout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, tokensFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("token file still there")
	}
}

func TestLoginRefusesPlainPassword(t *testing.T) {
	e, l := newLogin(t, func(l *loginServer) { l.need = false })
	if _, err := e.svc.Login(context.Background(), LoginRequest{Account: "a@b.c", Password: testPassword}); !errors.Is(err, ErrLoginUnsupported) {
		t.Fatalf("want ErrLoginUnsupported, got %v", err)
	}
	if len(l.bodies) != 0 {
		t.Fatal("password was sent without encryption")
	}
}

func TestPendingTFAKeptWhenNoCodeGiven(t *testing.T) {
	e, _ := newLogin(t, func(l *loginServer) { l.tfa = true })
	ctx := context.Background()
	if st, _ := e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword}); st != LoginTFARequired {
		t.Fatal("no tfa step")
	}
	// A call without a code must not burn the pending key.
	_, _ = e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword})
	if st, err := e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword, Code: "123456"}); err != nil || st != LoginOK {
		t.Fatalf("pending key lost: %q %v", st, err)
	}
}

func TestTokensStoredInOneFileAndLegacyMigrated(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, tokenFile), []byte("old-acc\n"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, refreshFile), []byte("old-ref"), 0o600)
	ts, err := NewTokenStore(dir)
	if err != nil || ts.Get() != "old-acc" || ts.Refresh() != "old-ref" {
		t.Fatalf("migrate: %v %q %q", err, ts.Get(), ts.Refresh())
	}
	for _, n := range []string{tokenFile, refreshFile} {
		if _, err := os.Stat(filepath.Join(dir, n)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy %s kept", n)
		}
	}
	info, err := os.Stat(filepath.Join(dir, tokensFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("single file: %v", err)
	}
	ts2, _ := NewTokenStore(dir)
	if ts2.Get() != "old-acc" || ts2.Refresh() != "old-ref" {
		t.Fatal("reload failed")
	}
	_ = ts2.SetPair("", "")
	if _, err := os.Stat(filepath.Join(dir, tokensFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file not removed")
	}
}

func TestLoginKeyFetchFailureFailsClosed(t *testing.T) {
	e, l := newLogin(t, func(l *loginServer) { l.pubStatus = 500 })
	if _, err := e.svc.Login(context.Background(), LoginRequest{Account: "a@b.c", Password: testPassword}); err == nil {
		t.Fatal("expected an error")
	}
	if len(l.bodies) != 0 {
		t.Fatal("password was sent without a key")
	}
}

func TestLoginCaptchaSignals(t *testing.T) {
	for name, mod := range map[string]func(*loginServer){
		"message": func(l *loginServer) { l.captcha = true },
		"gateway": func(l *loginServer) { l.pubStatus = 403 },
	} {
		e, _ := newLogin(t, mod)
		st, err := e.svc.Login(context.Background(), LoginRequest{Account: "a@b.c", Password: testPassword})
		if err != nil || st != LoginCaptchaNeeded || e.svc.TokenSet() {
			t.Errorf("%s: %q %v", name, st, err)
		}
	}
}

func TestLoginTwoFactorAndEmailCode(t *testing.T) {
	e, l := newLogin(t, func(l *loginServer) { l.tfa = true })
	ctx := context.Background()
	st, err := e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword})
	if err != nil || st != LoginTFARequired || e.svc.TokenSet() {
		t.Fatalf("step 1: %q %v", st, err)
	}
	if st, err = e.svc.Login(ctx, LoginRequest{Account: "A@b.c", Password: testPassword, Code: "123456"}); err != nil || st != LoginOK {
		t.Fatalf("step 2: %q %v", st, err)
	}
	if last := l.bodies[len(l.bodies)-1]; last["tfaKey"] != "tk-9" || last["password"] != "" || last["encryptedPassword"] != "" {
		t.Fatalf("tfa body: %v", last)
	}
	if e.svc.tokens.Get() != "acc-2" {
		t.Fatal("token not stored")
	}

	e2, _ := newLogin(t, func(l *loginServer) { l.verify = true })
	if st, err = e2.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword}); err != nil || st != LoginCodeRequired {
		t.Fatalf("verify step 1: %q %v", st, err)
	}
	if e2.count("/v1/user-service/user/sendemail/code") != 1 {
		t.Fatal("email code not requested")
	}
	if st, err = e2.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword, Code: "654321"}); err != nil || st != LoginOK {
		t.Fatalf("verify step 2: %q %v", st, err)
	}
}

func TestLoginWrongCodeAndBadCredentials(t *testing.T) {
	e, _ := newLogin(t, func(l *loginServer) { l.tfa = true })
	ctx := context.Background()
	_, _ = e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword})
	if _, err := e.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword, Code: "000000"}); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("wrong tfa code: %v", err)
	}
	e2, _ := newLogin(t, func(l *loginServer) { l.deny = true })
	if _, err := e2.svc.Login(ctx, LoginRequest{Account: "a@b.c", Password: testPassword}); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("denied: %v", err)
	}
	for _, r := range []LoginRequest{{}, {Account: "a@b.c"}, {Account: strings.Repeat("a", 300), Password: "x"}, {Account: "a\nb", Password: "x"}} {
		if _, err := e2.svc.Login(ctx, r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", r, err)
		}
	}
}

func TestExpiredTokenRefreshesOnce(t *testing.T) {
	var calls atomic.Int32
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-service/design/5": func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Header.Get("Authorization") != "Bearer new-acc" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			writeJSONBody(w, 200, `{"id":5,"title":"T","instances":[]}`)
		},
		"/v1/user-service/user/refreshtoken": func(w http.ResponseWriter, r *http.Request) {
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["refreshToken"] != "old-ref" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			writeJSONBody(w, 200, `{"accessToken":"new-acc","refreshToken":"new-ref"}`)
		},
	})
	if err := e.svc.tokens.SetPair("old-acc", "old-ref"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Model(context.Background(), 5); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || e.svc.tokens.Get() != "new-acc" || e.svc.tokens.Refresh() != "new-ref" {
		t.Fatalf("calls %d tokens %q %q", calls.Load(), e.svc.tokens.Get(), e.svc.tokens.Refresh())
	}
}

func TestPlainTextStripsMarkup(t *testing.T) {
	got := PlainText("<h1>Hi</h1><img src=x onerror=alert(1)>a&lt;b&gt;‮\x00<br>z", 100)
	if strings.ContainsAny(got, "<>‮\x00") && !strings.Contains(got, "a<b>") {
		t.Fatalf("%q", got)
	}
	if strings.Contains(got, "onerror") {
		t.Fatalf("tag survived: %q", got)
	}
	if n := len([]rune(PlainText(strings.Repeat("x", 9000), 100))); n != 100 {
		t.Fatalf("cap %d", n)
	}
}

var _ = io.Discard

const pngBytes = "\x89PNG\r\n\x1a\nDATA"

func TestNavsFiltersAndCaches(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/search-service/homepage/nav": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"navs":[{"name":"Following","key":"Following","type":3},{"name":"For you","key":"Foryou","type":1},
			 {"name":"Trending","key":"Trending","type":2},{"name":"Household\u0007","key":"category_400","type":2},
			 {"name":"Evil","key":"../x","type":2},{"name":"`+strings.Repeat("n", 100)+`","key":"category_800","type":2}]}`)
		},
	})
	for i := 0; i < 2; i++ {
		n, err := e.svc.Navs(context.Background())
		if err != nil || len(n) != 4 || n[0].Key != "Foryou" || n[2].Name != "Household" || len([]rune(n[3].Name)) != maxNavName {
			t.Fatalf("navs: %+v %v", n, err)
		}
	}
	if e.count("/v1/search-service/homepage/nav") != 1 {
		t.Fatal("navs not cached")
	}
}

// The signed-in personal feed only lists keys ("design:<id>"); the bridge fills the cards from design details.
func TestPersonalFeedResolvesDesignKeys(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-recommend-service/my/for-you": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"hits":[{"key":"design:11","type":0},{"key":"post:5"},{"key":"design:22"}],"hasMore":true}`))
		},
		"/v1/design-service/design/11": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":11,"title":"Benchy","likeCount":3}`))
		},
		"/v1/design-service/design/22": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":22,"title":"Clip"}`))
		},
	})
	if err := e.svc.tokens.SetPair("acc", "ref"); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 2 || p.Items[0].ID != 11 || p.Items[1].Title != "Clip" || p.NextOffset != 3 {
		t.Fatalf("unexpected page: %+v", p)
	}
}

// Live shape 2026-12-08: the personal feed answers 400 "field seed is not set" without a seed, and lists keys
// as "design_<id>".
func TestPersonalFeedSendsSeedAndReadsUnderscoreKeys(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-recommend-service/my/for-you": func(w http.ResponseWriter, r *http.Request) {
			if !r.URL.Query().Has("seed") {
				writeJSONBody(w, 400, `{"message":"field \"seed\" is not set"}`)
				return
			}
			writeJSONBody(w, 200, `{"hits":[{"key":"design_11","type":0},{"key":"post_5","type":1},{"key":"design_22","type":0}],"hasMore":true}`)
		},
		"/v1/design-service/design/11": func(w http.ResponseWriter, _ *http.Request) { writeJSONBody(w, 200, `{"id":11,"title":"Benchy"}`) },
		"/v1/design-service/design/22": func(w http.ResponseWriter, _ *http.Request) { writeJSONBody(w, 200, `{"id":22,"title":"Clip"}`) },
	})
	if err := e.svc.tokens.SetPair("acc", "ref"); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "Foryou" || len(p.Items) != 2 || p.Items[0].ID != 11 || p.Items[1].ID != 22 {
		t.Fatalf("want the personal feed, got source %q: %+v", p.Source, p.Items)
	}
}

// Real design-detail shape (live-checked 2026-11-30): compatibility and plates under extention.modelInfo.
func TestLiveProfileShapeStatuses(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-service/design/5": func(w http.ResponseWriter, r *http.Request) {
			writeJSONBody(w, 200, `{"id":5,"title":"Live","instances":[
 {"id":1,"profileId":10,"title":"h2d 0.8","prediction":7200,"weight":55.5,"needAms":true,
  "extention":{"modelInfo":{"compatibility":{"devModelName":"O1D","devProductName":"H2D","nozzleDiameter":0.8},
   "plates":[{"index":1,"name":"a"},{"index":2,"name":"b"},{"index":3,"name":"c"}]}},
  "instanceFilaments":[{"type":"PLA","color":"00FF00","usedG":20.5,"usedM":6.8}]},
 {"id":2,"profileId":20,"title":"h2d 0.4","extention":{"modelInfo":{"compatibility":{"devModelName":"O1D","devProductName":"H2D","nozzleDiameter":0.4}}}},
 {"id":3,"profileId":30,"title":"a1","extention":{"modelInfo":{"compatibility":{"devModelName":"N2S","devProductName":"A1","nozzleDiameter":0.4},
   "otherCompatibility":[{"devModelName":"O1D","devProductName":"H2D","nozzleDiameter":0.4}]}}},
 {"id":4,"profileId":40,"title":"a1 only","extention":{"modelInfo":{"compatibility":{"devModelName":"N2S","devProductName":"A1","nozzleDiameter":0.4},
   "otherCompatibility":[{"devModelName":"C12","devProductName":"P1S","nozzleDiameter":0.4}]}}}]}`)
		},
	})
	d, err := e.svc.Model(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	p := d.Profiles[0]
	if p.Plates != 3 || p.PrintSeconds != 7200 || p.WeightGrams != 55.5 || len(p.Filaments) != 1 || p.Filaments[0].Grams != 20.5 ||
		p.PrinterName != "H2D" || p.NozzleDiameter != 0.8 {
		t.Fatalf("profile: %+v", p)
	}
	var got []string
	for _, pr := range MarkH2D(d, []float64{0.8, 0.8}).Profiles {
		got = append(got, pr.Status)
	}
	if strings.Join(got, ",") != "ready,nozzle_mismatch,reslice_needed,other_printer" {
		t.Fatalf("statuses: %v", got)
	}
	if m := MarkH2D(d, []float64{0.8}); m.Profiles[2].PrinterName != "A1" || m.Profiles[2].NozzleDiameter != 0.4 {
		t.Fatalf("sliced-for info: %+v", m.Profiles[2])
	}
}

// For you falls back to Trending without an account or on an empty first page; the page says which feed it is, so
// the app does not show two identical tabs without saying why.
func TestFeedSaysWhichFeedItServes(t *testing.T) {
	var navKeys []string
	personal := 0
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/search-service/select/design/nav2": func(w http.ResponseWriter, r *http.Request) {
			navKeys = append(navKeys, r.URL.Query().Get("navKey"))
			writeJSONBody(w, 200, `{"hits":[{"key":"design:11"}],"hasMore":false}`)
		},
		"/v1/design-recommend-service/my/for-you": func(w http.ResponseWriter, _ *http.Request) {
			personal++
			writeJSONBody(w, 200, `{"hits":[],"hasMore":false}`)
		},
		"/v1/design-service/design/11": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"id":11,"title":"Benchy"}`)
		},
	})
	anon, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil || anon.Source != "Trending" {
		t.Fatalf("anonymous: %+v %v", anon, err)
	}
	if err := e.svc.tokens.SetPair("acc", "ref"); err != nil {
		t.Fatal(err)
	}
	empty, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil || empty.Source != "Trending" || len(empty.Items) != 1 {
		t.Fatalf("empty personal feed: %+v %v", empty, err)
	}
	trending, _ := e.svc.Feed(context.Background(), "trending", 0, 3)
	if trending.Source != "Trending" {
		t.Fatalf("trending: %+v", trending)
	}
	if personal != 1 || slices.Contains(navKeys, "Foryou") {
		t.Fatalf("personal endpoint calls %d, nav2 keys %v; want my/for-you once and never nav2 Foryou", personal, navKeys)
	}
}

// The personal feed comes from design-recommend-service/my/for-you, not from nav2; a failing call falls
// back to Trending instead of an error page.
func TestPersonalFeedErrorFallsBackToTrending(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/search-service/select/design/nav2": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"hits":[{"key":"design:11"}],"hasMore":false}`)
		},
		"/v1/design-recommend-service/my/for-you": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 500, `{"error":"boom"}`)
		},
		"/v1/design-service/design/11": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"id":11,"title":"Benchy"}`)
		},
	})
	if err := e.svc.tokens.SetPair("acc", "ref"); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil || p.Source != "Trending" || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestPersonalFeedSaysForYou(t *testing.T) {
	e := newBEnv(t, map[string]http.HandlerFunc{
		"/v1/design-recommend-service/my/for-you": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"hits":[{"key":"design:11"}],"hasMore":false}`)
		},
		"/v1/design-service/design/11": func(w http.ResponseWriter, _ *http.Request) {
			writeJSONBody(w, 200, `{"id":11,"title":"Benchy"}`)
		},
	})
	if err := e.svc.tokens.SetPair("acc", "ref"); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.Feed(context.Background(), "recommended", 0, 3)
	if err != nil || p.Source != "Foryou" {
		t.Fatalf("%+v %v", p, err)
	}
}
