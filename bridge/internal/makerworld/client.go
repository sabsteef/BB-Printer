package makerworld

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Hosts the bridge talks to. LIVE: the signed-download CDN host is not confirmed; these are the MakerWorld CDN hosts seen on public pages. A download redirected to any
// other host fails closed.
const (
	apiHost      = "api.bambulab.com"
	apiBase      = "https://api.bambulab.com/v1/"
	maxJSONBytes = 2 << 20
	maxRedirects = 3
	apiTimeout   = 15 * time.Second
	downloadIdle = 30 * time.Second
)

var defaultHosts = map[string]bool{
	"makerworld.com":       true,
	"www.makerworld.com":   true,
	apiHost:                true,
	"public-cdn.bblmw.com": true,
	"makerworld.bblmw.com": true,
}

// imageHosts are the only hosts the image proxy and returned image links may use.
var imageHosts = map[string]bool{
	"public-cdn.bblmw.com": true,
	"makerworld.bblmw.com": true,
}

// 3MF bodies come as one of these; HTML or JSON means an error page.
var fileTypes = map[string]bool{
	"": true, "application/octet-stream": true, "binary/octet-stream": true, "model/3mf": true,
	"application/zip": true, "application/x-zip-compressed": true,
	"application/vnd.ms-package.3dmanufacturing-3dmodel+xml": true,
}

// client does the HTTP work under a strict host policy.
type client struct {
	http       *http.Client
	base       *url.URL
	hosts      map[string]bool
	imageHosts map[string]bool
	insecure   bool // tests only: plain http to loopback
	token      func() string
	idleTO     time.Duration // 0 = downloadIdle
}

func (c *client) idle() time.Duration {
	if c.idleTO > 0 {
		return c.idleTO
	}
	return downloadIdle
}

func newClient(token func() string) *client {
	base, _ := url.Parse(apiBase)
	c := &client{base: base, hosts: defaultHosts, imageHosts: imageHosts, token: token}
	c.http = c.buildHTTP(false)
	return c
}

func (c *client) buildHTTP(allowLocal bool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !allowLocal {
		d.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || blockedNets.contains(ip) {
				return fmt.Errorf("blocked address %s", host)
			}
			return nil
		}
	}
	tr := &http.Transport{
		DialContext:           d.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConns:          2,
	}
	return &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return fmt.Errorf("too many redirects")
		}
		return c.checkIn(req.URL, c.hostsFor(req.Context()))
	}}
}

// check enforces https and the host allow-list.
func (c *client) check(u *url.URL) error { return c.checkIn(u, c.hosts) }

type hostsKey struct{}

// hostsFor is the allow-list for a request: the context may narrow it (image fetches), never widen it.
func (c *client) hostsFor(ctx context.Context) map[string]bool {
	if h, ok := ctx.Value(hostsKey{}).(map[string]bool); ok {
		return h
	}
	return c.hosts
}

func (c *client) checkIn(u *url.URL, hosts map[string]bool) error {
	if (u.Scheme != "https" && !(c.insecure && u.Scheme == "http")) || u.User != nil {
		return fmt.Errorf("%w: scheme", ErrUpstream)
	}
	if !hosts[strings.ToLower(u.Hostname())] {
		return fmt.Errorf("%w: host not allowed", ErrUpstream)
	}
	return nil
}

// send performs one request under the host policy and returns the response without judging its status.
// auth adds the stored token, and only when the target is the API host.
func (c *client) send(ctx context.Context, method, rawURL string, body []byte, auth bool) (*http.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: bad url", ErrUpstream)
	}
	if err := c.checkIn(u, c.hostsFor(ctx)); err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, ErrUpstream
	}
	req.Header.Set("User-Agent", "PrintBridge")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if u.Host == c.base.Host {
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-BBL-Language", "en")
		// The token goes to the API host only, never to a CDN or a redirect target.
		if t := c.token(); auth && t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: request failed", ErrUpstream)
	}
	return resp, nil
}

func (c *client) statusErr(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		// Only the API host judges the token; a CDN refusal is an upstream failure.
		if resp.Request.URL.Host == c.base.Host {
			return ErrTokenRejected
		}
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	return nil
}

func (c *client) do(ctx context.Context, rawURL string) (*http.Response, error) {
	resp, err := c.send(ctx, http.MethodGet, rawURL, nil, true)
	if err != nil {
		return nil, err
	}
	if err := c.statusErr(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

// getJSON fetches an API path (relative to the v1 base) and decodes a size-capped JSON body.
func (c *client) getJSON(ctx context.Context, path, query string, out any) error {
	return c.callJSON(ctx, http.MethodGet, path, query, nil, out)
}

// callJSON calls an API path with an optional JSON body. A nil out skips decoding (empty replies).
func (c *client) callJSON(ctx context.Context, method, path, query string, in, out any) error {
	return c.callJSONAuth(ctx, true, method, path, query, in, out)
}

// callJSONAuth is callJSON with control over sending the stored token.
func (c *client) callJSONAuth(ctx context.Context, auth bool, method, path, query string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	var payload []byte
	if in != nil {
		var err error
		if payload, err = json.Marshal(in); err != nil {
			return ErrInvalid
		}
	}
	u := c.base.JoinPath(path)
	u.RawQuery = query
	resp, err := c.send(ctx, method, u.String(), payload, auth)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := c.statusErr(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return decodeBody(resp, out)
}

func decodeBody(resp *http.Response, out any) error {
	if ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); ct != "application/json" {
		return fmt.Errorf("%w: unexpected content type", ErrUpstream)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes+1))
	if err != nil || len(body) > maxJSONBytes {
		return fmt.Errorf("%w: bad body", ErrUpstream)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: bad json", ErrUpstream)
	}
	return nil
}

// downloadTo streams a signed URL into f and returns the byte count. It refuses bodies over max.
func (c *client) downloadTo(ctx context.Context, rawURL string, f io.Writer, max int64, progress func(int64)) (int64, error) {
	resp, err := c.do(ctx, rawURL)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !fileTypes[ct] {
		return 0, fmt.Errorf("%w: content type %q", ErrBadFile, ct)
	}
	if resp.ContentLength > max {
		return 0, ErrTooLarge
	}
	// A body that stalls for downloadIdle is cut by closing it.
	body := &idleReader{r: resp.Body, timer: time.AfterFunc(time.Hour, func() { _ = resp.Body.Close() }), idle: c.idle()}
	defer body.timer.Stop()
	var n int64
	buf := make([]byte, 64<<10)
	for {
		k, rerr := body.Read(buf)
		if k > 0 {
			n += int64(k)
			if n > max {
				return n, ErrTooLarge
			}
			if _, werr := f.Write(buf[:k]); werr != nil {
				return n, werr
			}
			progress(n)
		}
		if rerr == io.EOF {
			return n, nil
		}
		if rerr != nil {
			return n, fmt.Errorf("%w: %v", ErrUpstream, rerr)
		}
	}
}

type netList []*net.IPNet

func (l netList) contains(ip net.IP) bool {
	for _, n := range l {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// blockedNets are ranges IsPrivate misses: CGNAT (also used by Tailscale) and benchmarking.
var blockedNets = func() netList {
	var l netList
	for _, c := range []string{"100.64.0.0/10", "198.18.0.0/15"} {
		_, n, _ := net.ParseCIDR(c)
		l = append(l, n)
	}
	return l
}()

// idleReader fails a read that waits longer than idleTimeout by cancelling the request.
type idleReader struct {
	r     io.Reader
	timer *time.Timer
	idle  time.Duration
}

func (i *idleReader) Read(p []byte) (int, error) {
	i.timer.Reset(i.idle)
	n, err := i.r.Read(p)
	i.timer.Stop()
	return n, err
}

// flexID decodes an id that the service sends as number or string.
type flexID int64

func (f *flexID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexID(n)
	return nil
}
