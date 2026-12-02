package makerworld

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"lanbridge/internal/files"
)

const testSliceInfo = `<?xml version="1.0" encoding="UTF-8"?><config><plate><metadata key="index" value="1"/></plate></config>`

func make3MF(t testing.TB, sliced bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(n, c string) {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(c))
	}
	add("[Content_Types].xml", "<Types/>")
	add("Metadata/slice_info.config", testSliceInfo)
	if sliced {
		add("Metadata/plate_1.gcode", "G28\n")
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type fakeUp struct {
	mu   sync.Mutex
	got  []byte
	name string
	max  int64
	err  error
}

func (f *fakeUp) MaxUploadBytes() int64 { return f.max }
func (f *fakeUp) Upload(_ context.Context, r files.UploadRequest) (files.UploadResult, error) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got, f.name = b, r.Name
	if f.err != nil {
		return files.UploadResult{}, f.err
	}
	return files.UploadResult{Job: files.Job{ID: "u_1", Name: r.Name}}, nil
}

type env struct {
	svc   *Service
	up    *fakeUp
	srv   *httptest.Server
	auths chan string
	file  []byte
	ctype string
	cdn   string // path served as the download
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{up: &fakeUp{max: 1 << 20}, auths: make(chan string, 8), ctype: "application/octet-stream", cdn: "/cdn/f.3mf"}
	e.file = make3MF(t, true)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/design-service/design/42", func(w http.ResponseWriter, r *http.Request) {
		e.auths <- r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":42,"title":"Bench\u0007y","cover":"https://evil.example/x.png","instances":[{"id":"7","profileId":99,"title":"0.2mm"},{"id":8,"profileId":100,"title":"0.4mm"},{"id":0}]}`))
	})
	mux.HandleFunc("/v1/design-service/instance/7/f3mf", func(w http.ResponseWriter, r *http.Request) {
		e.auths <- r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"../Bench y?.3mf","url":"http://` + strings.Replace(r.Host, "127.0.0.1", "localhost", 1) + e.cdn + `"}`))
	})
	mux.HandleFunc("/cdn/f.3mf", func(w http.ResponseWriter, r *http.Request) {
		e.auths <- "cdn:" + r.Header.Get("Authorization")
		w.Header().Set("Content-Type", e.ctype)
		_, _ = w.Write(e.file)
	})
	mux.HandleFunc("/cdn/denied", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	mux.HandleFunc("/cdn/redir", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.example/f.3mf", http.StatusFound)
	})
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	u, _ := url.Parse(e.srv.URL)
	dir := t.TempDir()
	ts, err := NewTokenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(ts.Get)
	c.insecure = true
	c.hosts = map[string]bool{u.Hostname(): true, "localhost": true}
	c.base, _ = url.Parse(e.srv.URL + "/v1/")
	c.http = c.buildHTTP(true)
	e.svc = newService(dir, e.up, ts, c, nil)
	return e
}

func (e *env) wait(t *testing.T, id string) ImportJob {
	t.Helper()
	for i := 0; i < 200; i++ {
		j, _ := e.svc.ImportStatus(id)
		if j.State == StateUploading || j.State == StateFailed {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("import did not finish")
	return ImportJob{}
}

func TestParseModelURL(t *testing.T) {
	cases := []struct {
		in      string
		model   int64
		profile int64
		ok      bool
	}{
		{"https://makerworld.com/en/models/123-cool-thing#profileId-456", 123, 456, true},
		{"https://www.makerworld.com/models/9", 9, 0, true},
		{"http://makerworld.com/en/models/1", 0, 0, false},
		{"https://makerworld.com.evil.com/en/models/1", 0, 0, false},
		{"https://user@makerworld.com/en/models/1", 0, 0, false},
		{"https://makerworld.com:8443/en/models/1", 0, 0, false},
		{"https://makerworld.com/en/users/1", 0, 0, false},
		{"https://makerworld.com/en/models/abc", 0, 0, false},
		{"https://makerworld.com/en/models/0", 0, 0, false},
	}
	for _, c := range cases {
		m, p, err := ParseModelURL(c.in)
		if (err == nil) != c.ok || m != c.model || p != c.profile {
			t.Errorf("%q: got %d %d %v", c.in, m, p, err)
		}
	}
}

func TestResolveSanitizesAndSelectsProfile(t *testing.T) {
	e := newEnv(t)
	m, err := e.svc.Resolve(context.Background(), "https://makerworld.com/en/models/42-x#profileId-100")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Benchy" || m.CoverURL != "" || len(m.Profiles) != 2 || m.SelectedProfileID != 100 || m.Profiles[0].InstanceID != 7 {
		t.Fatalf("unexpected model: %+v", m)
	}
}

func TestImportHappyPathSendsTokenToAPIOnly(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.StartImport(7); !errors.Is(err, ErrNoToken) {
		t.Fatalf("want ErrNoToken, got %v", err)
	}
	if err := e.svc.SetToken("secret-token"); err != nil {
		t.Fatal(err)
	}
	j, err := e.svc.StartImport(7)
	if err != nil {
		t.Fatal(err)
	}
	done := e.wait(t, j.ID)
	if done.State != StateUploading || done.UploadID != "u_1" {
		t.Fatalf("unexpected job: %+v", done)
	}
	if !bytes.Equal(e.up.got, e.file) || e.up.name != "Bench y_.3mf" {
		t.Fatalf("upload mismatch: name %q", e.up.name)
	}
	if a := <-e.auths; a != "Bearer secret-token" {
		t.Fatalf("api auth header = %q", a)
	}
	if a := <-e.auths; a != "cdn:" {
		t.Fatalf("token leaked to CDN: %q", a)
	}
}

func TestImportRejections(t *testing.T) {
	cases := map[string]func(*testing.T, *env){
		"html content type": func(_ *testing.T, e *env) { e.ctype = "text/html" },
		"unsliced 3mf":      func(t *testing.T, e *env) { e.file = make3MF(t, false) },
		"not a zip":         func(_ *testing.T, e *env) { e.file = []byte("hello") },
		"too large":         func(_ *testing.T, e *env) { e.up.max = 10 },
		"redirect off host": func(_ *testing.T, e *env) { e.cdn = "/cdn/redir" },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			mod(t, e)
			_ = e.svc.SetToken("t")
			j, err := e.svc.StartImport(7)
			if err != nil {
				t.Fatal(err)
			}
			if got := e.wait(t, j.ID); got.State != StateFailed || got.Error == nil {
				t.Fatalf("want failure, got %+v", got)
			}
			if e.up.got != nil {
				t.Fatal("rejected file reached the uploader")
			}
		})
	}
}

func TestImportBusyAndInvalid(t *testing.T) {
	e := newEnv(t)
	_ = e.svc.SetToken("t")
	if _, err := e.svc.StartImport(0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
	e.svc.slot <- struct{}{}
	if _, err := e.svc.StartImport(7); !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
}

func TestHostPolicy(t *testing.T) {
	c := newClient(func() string { return "" })
	for raw, ok := range map[string]bool{
		"https://public-cdn.bblmw.com/a.3mf": true,
		"https://api.bambulab.com/v1/x":      true,
		"http://api.bambulab.com/v1/x":       false,
		"https://evil.example/a.3mf":         false,
		"https://api.bambulab.com.evil.io/":  false,
		"https://127.0.0.1/a":                false,
	} {
		u, _ := url.Parse(raw)
		if (c.check(u) == nil) != ok {
			t.Errorf("%s: allowed=%v", raw, !ok)
		}
	}
}

func TestTokenStorePerms(t *testing.T) {
	dir := t.TempDir()
	s, _ := NewTokenStore(dir)
	if err := s.Set("abc"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir + "/" + tokensFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", fi, err)
	}
	s2, _ := NewTokenStore(dir)
	if s2.Get() != "abc" {
		t.Fatal("token not persisted")
	}
	if s.Set("a b") == nil || s.Set(strings.Repeat("x", 5000)) == nil {
		t.Fatal("bad token accepted")
	}
	_ = s.Set("")
	if _, err := os.Stat(dir + "/" + tokensFile); !os.IsNotExist(err) {
		t.Fatal("token file not removed")
	}
}

func TestUploadName(t *testing.T) {
	for in, want := range map[string]string{
		"Cool Model.gcode.3mf": "Cool Model.gcode.3mf",
		"":                     "makerworld-5.3mf",
		"a/b/c":                "c.3mf",
		"...":                  "makerworld-5.3mf",
	} {
		if got := uploadName(in, 5); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestCDNDeniedIsUpstreamNotTokenRejected(t *testing.T) {
	e := newEnv(t)
	e.cdn = "/cdn/denied"
	_ = e.svc.SetToken("t")
	j, _ := e.svc.StartImport(7)
	if got := e.wait(t, j.ID); got.ErrorCode != "upstream" {
		t.Fatalf("code = %q", got.ErrorCode)
	}
}

func TestBlockedNets(t *testing.T) {
	for ip, want := range map[string]bool{"100.64.1.1": true, "100.127.255.1": true, "198.19.0.1": true, "8.8.8.8": false, "100.128.0.1": false} {
		if got := blockedNets.contains(net.ParseIP(ip)); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
}

func TestSweepPartials(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/.mw-123.part"
	_ = os.WriteFile(p, []byte("x"), 0o600)
	sweepPartials(dir)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("partial not removed")
	}
}

func TestStalledDownloadIsCut(t *testing.T) {
	stall := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.(http.Flusher).Flush()
		select {
		case <-stall:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(stall)
	u, _ := url.Parse(srv.URL)
	c := newClient(func() string { return "" })
	c.insecure, c.hosts, c.idleTO = true, map[string]bool{u.Hostname(): true}, 100*time.Millisecond
	c.http = c.buildHTTP(true)
	f, _ := os.CreateTemp(t.TempDir(), "x")
	defer f.Close()
	if _, err := c.downloadTo(context.Background(), srv.URL, f, 1<<20, func(int64) {}); err == nil {
		t.Fatal("stalled body not cut")
	}
}
