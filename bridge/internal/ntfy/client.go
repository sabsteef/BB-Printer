package ntfy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const requestTimeout = 10 * time.Second

// Message is one notification. A non-nil Attachment makes the request a PUT of the file.
type Message struct {
	Title    string
	Body     string
	Priority int
	Tags     []string
	Click    string
	Filename string
	// Attachment is the file content, sent as the request body.
	Attachment []byte
}

// StatusError is a non-2xx answer from the ntfy server.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("ntfy server answered HTTP %d", e.Code) }

// Client posts messages. The zero value is not usable; use NewClient.
type Client struct {
	https *http.Client
	http  *http.Client
}

// NewClient builds a client that never follows redirects (so the token cannot leak to another host),
// ignores proxy environment variables, and checks every connection's address before it is used.
func NewClient() *Client {
	return &Client{https: newHTTPClient(false), http: newHTTPClient(true)}
}

// allowLoopbackForTests lets tests serve ntfy on 127.0.0.1. Production never sets it.
var allowLoopbackForTests bool

func newHTTPClient(lanOnly bool) *http.Client {
	dialer := &net.Dialer{Timeout: requestTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		return checkDial(address, lanOnly)
	}}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, _, err := net.SplitHostPort(address); err != nil || (!allowLoopbackForTests && internalHostname(host)) {
			return nil, errors.New("ntfy: address not allowed")
		}
		return dialer.DialContext(ctx, network, address)
	}
	return &http.Client{
		Timeout:       requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dial,
			TLSHandshakeTimeout: requestTimeout,
			DisableKeepAlives:   true,
		},
	}
}

// checkDial runs on the resolved address, so DNS tricks cannot lead a LAN-only request elsewhere.
func checkDial(address string, lanOnly bool) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return errors.New("ntfy: bad address")
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return errors.New("ntfy: bad address")
	}
	if blockedAddr(addr) || (!allowLoopbackForTests && addr.Unmap().IsLoopback()) {
		return errors.New("ntfy: address not allowed")
	}
	if lanOnly && !lanAddr(addr) {
		return errors.New("ntfy: http is only allowed toward a private LAN address")
	}
	return nil
}

// Send delivers m to cfg's server and topic.
func (c *Client) Send(ctx context.Context, cfg Settings, m Message) error {
	if !cfg.Configured() {
		return ErrNotConfigured
	}
	u, err := url.Parse(cfg.Server)
	if err != nil {
		return errors.New("ntfy: invalid server")
	}
	target := u.JoinPath(cfg.Topic).String()
	method, body := http.MethodPost, io.Reader(strings.NewReader(clean(m.Body)))
	if m.Attachment != nil {
		method, body = http.MethodPut, bytes.NewReader(m.Attachment)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return errors.New("ntfy: invalid request")
	}
	h := req.Header
	h.Set("User-Agent", "printbridge")
	if m.Title != "" {
		h.Set("Title", encodeHeader(m.Title))
	}
	h.Set("Priority", strconv.Itoa(min(max(m.Priority, 1), 5)))
	if len(m.Tags) > 0 {
		h.Set("Tags", strings.Join(m.Tags, ","))
	}
	if m.Click != "" {
		h.Set("Click", m.Click)
	}
	if m.Attachment != nil {
		h.Set("Filename", m.Filename)
		h.Set("Message", encodeHeader(m.Body))
	}
	if cfg.Token != "" {
		h.Set("Authorization", "Bearer "+cfg.Token)
	}
	client := c.https
	if u.Scheme == "http" {
		client = c.http
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("send to ntfy: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return &StatusError{Code: resp.StatusCode}
	}
	return nil
}

// clean drops control characters other than newline, so user-controlled text cannot inject headers.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// encodeHeader makes a header value ASCII-safe with RFC 2047, which ntfy decodes.
func encodeHeader(s string) string {
	s = strings.ReplaceAll(clean(s), "\n", " ")
	for _, r := range s {
		if r > unicode.MaxASCII {
			return mime.QEncoding.Encode("utf-8", s)
		}
	}
	return s
}
