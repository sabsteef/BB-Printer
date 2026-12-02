package ntfy

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type seen struct {
	method, path string
	header       http.Header
	body         string
}

// fakeServer answers every request with status and records it. hits is only safe to read once the
// request that caused it has returned.
func fakeServer(t *testing.T, status int) (*httptest.Server, *[]seen) {
	t.Helper()
	var mu sync.Mutex
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, seen{r.Method, r.URL.Path, r.Header.Clone(), string(b)})
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestSendPostsHeadersAndAuth(t *testing.T) {
	srv, got := fakeServer(t, 200)
	cfg := Settings{Server: srv.URL, Topic: "pb", Token: "tk_secret"}
	err := NewClient().Send(context.Background(), cfg, Message{
		Title: "Print klaar", Body: "benchy", Priority: 4, Tags: []string{"white_check_mark"}, Click: "printbridge://printer"})
	if err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.method != "POST" || r.path != "/pb" || r.body != "benchy" {
		t.Fatalf("request = %+v", r)
	}
	for k, want := range map[string]string{"Title": "Print klaar", "Priority": "4", "Tags": "white_check_mark",
		"Click": "printbridge://printer", "Authorization": "Bearer tk_secret"} {
		if r.header.Get(k) != want {
			t.Errorf("header %s = %q, want %q", k, r.header.Get(k), want)
		}
	}
}

func TestSendWithoutTokenSendsNoAuthorization(t *testing.T) {
	srv, got := fakeServer(t, 200)
	if err := NewClient().Send(context.Background(), Settings{Server: srv.URL, Topic: "pb"}, Message{Body: "x", Priority: 3}); err != nil {
		t.Fatal(err)
	}
	if _, ok := (*got)[0].header["Authorization"]; ok {
		t.Fatal("Authorization header sent without a token")
	}
}

func TestSendEncodesNonASCIIAndStripsControls(t *testing.T) {
	srv, got := fakeServer(t, 200)
	err := NewClient().Send(context.Background(), Settings{Server: srv.URL, Topic: "pb"},
		Message{Title: "Printerfout é\r\nX-Evil: 1", Body: "ok", Priority: 3})
	if err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.header.Get("X-Evil") != "" {
		t.Fatal("header injection through the title")
	}
	title, err := new(mime.WordDecoder).DecodeHeader(r.header.Get("Title"))
	if err != nil || title != "Printerfout é X-Evil: 1" {
		t.Fatalf("title = %q (%v), raw %q", title, err, r.header.Get("Title"))
	}
}

func TestSendAttachmentUsesPutWithFilename(t *testing.T) {
	srv, got := fakeServer(t, 200)
	err := NewClient().Send(context.Background(), Settings{Server: srv.URL, Topic: "pb"},
		Message{Title: "Print klaar", Body: "benchy", Priority: 3, Filename: "snapshot.jpg", Attachment: []byte("JPEGDATA")})
	if err != nil {
		t.Fatal(err)
	}
	r := (*got)[0]
	if r.method != "PUT" || r.body != "JPEGDATA" || r.header.Get("Filename") != "snapshot.jpg" || r.header.Get("Message") != "benchy" {
		t.Fatalf("request = %+v", r)
	}
}

func TestSendReportsStatusWithoutBody(t *testing.T) {
	srv, _ := fakeServer(t, 401)
	err := NewClient().Send(context.Background(), Settings{Server: srv.URL, Topic: "pb", Token: "tk_secret"}, Message{Body: "x"})
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 401 || strings.Contains(err.Error(), "tk_secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	target, got := fakeServer(t, 200)
	redirect := httptest.NewServer(http.RedirectHandler(target.URL+"/leak", http.StatusTemporaryRedirect))
	defer redirect.Close()
	err := NewClient().Send(context.Background(), Settings{Server: redirect.URL, Topic: "pb", Token: "tk_secret"}, Message{Body: "x"})
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusTemporaryRedirect || len(*got) != 0 {
		t.Fatalf("redirect followed or not reported: err=%v hits=%d", err, len(*got))
	}
}

func TestSendNotConfigured(t *testing.T) {
	if err := NewClient().Send(context.Background(), Settings{}, Message{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckDial(t *testing.T) {
	cases := []struct {
		addr    string
		lanOnly bool
		ok      bool
	}{
		{"10.0.0.5:80", true, true},
		{"192.168.1.9:80", true, true},
		{"127.0.0.1:80", true, true},
		{"[fd12::1]:80", true, true},
		{"8.8.8.8:80", true, false},
		{"8.8.8.8:443", false, true},
		{"169.254.169.254:80", false, false},
		{"169.254.169.254:80", true, false},
		{"0.0.0.0:80", false, false},
		{"[fe80::1]:80", false, false},
		{"[::ffff:169.254.169.254]:80", false, false},
		{"[::ffff:8.8.8.8]:80", true, false},
		{"224.0.0.1:80", false, false},
		{"example.com:80", false, false},
	}
	for _, c := range cases {
		if err := checkDial(c.addr, c.lanOnly); (err == nil) != c.ok {
			t.Errorf("checkDial(%q, lanOnly=%v) = %v, want ok=%v", c.addr, c.lanOnly, err, c.ok)
		}
	}
}

func TestStrictClientRefusesLoopbackAndInternalNames(t *testing.T) {
	srv, seen := fakeServer(t, 200)
	allowLoopbackForTests = false
	t.Cleanup(func() { allowLoopbackForTests = true })
	for _, server := range []string{srv.URL, "http://go2rtc:1984", "http://localhost:1984", "https://x.internal", "http://foo.localhost"} {
		err := NewClient().Send(context.Background(), Settings{Server: server, Topic: "pb"}, Message{Body: "x"})
		if err == nil {
			t.Errorf("%s: send allowed", server)
		}
	}
	if len(*seen) != 0 {
		t.Fatalf("server was reached: %v", *seen)
	}
	for _, c := range []struct {
		addr string
		ok   bool
	}{{"127.0.0.1:80", false}, {"[::1]:80", false}, {"10.0.0.5:80", true}, {"8.8.8.8:443", true}} {
		if err := checkDial(c.addr, c.addr != "8.8.8.8:443"); (err == nil) != c.ok {
			t.Errorf("checkDial(%q) = %v, want ok=%v", c.addr, err, c.ok)
		}
	}
}
