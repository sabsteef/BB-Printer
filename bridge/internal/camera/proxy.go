package camera

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

const (
	Prefix = "/api/v1/camera/"
	// MJPEGContentType is what stream.mjpeg is served as: go2rtc's multipart body, with the multipart type hidden.
	MJPEGContentType = "application/x-mjpeg-multipart"
)

// route says how an app-facing camera path maps onto go2rtc's API.
type route struct {
	path string
	src  string // go2rtc stream the client is pinned to
}

// routes is the allowlist. Live view is MJPEG: go2rtc's HLS output is not a real live playlist
// (it advances only when a segment is fetched and drops the session after 5 s), so AVPlayer cannot play it. Anything else is refused: go2rtc accepts arbitrary sources
// (including exec:), so clients must never control the src parameter.
var routes = map[string]route{
	"frame.jpeg":   {path: "/api/frame.jpeg", src: StreamName},
	"stream.mjpeg": {path: "/api/stream.mjpeg", src: MJPEGStreamName},
}

// NewProxy forwards allow-listed camera requests to go2rtc. Callers must authenticate first.
func NewProxy(base *url.URL) http.Handler {
	rp := &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			target, _ := targetFor(base, pr.In.URL)
			pr.Out.URL = target
			pr.Out.Host = base.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Cookie")
		},
		ModifyResponse: func(resp *http.Response) error {
			// URLSession on iOS parses multipart/x-mixed-replace itself and strips the part headers,
			// so the app could not tell where one frame ends. An opaque type keeps the framing visible.
			if strings.HasPrefix(resp.Header.Get("Content-Type"), "multipart/x-mixed-replace") {
				resp.Header.Set("Content-Type", MJPEGContentType)
			}
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if _, ok := targetFor(base, r.URL); !ok {
			http.NotFound(w, r)
			return
		}
		rp.ServeHTTP(w, r)
	})
}

func targetFor(base *url.URL, in *url.URL) (*url.URL, bool) {
	name, ok := strings.CutPrefix(in.Path, Prefix)
	if !ok {
		return nil, false
	}
	rt, ok := routes[name]
	if !ok {
		return nil, false
	}
	out := apiURL(base, rt.path)
	out.RawQuery = url.Values{"src": {rt.src}}.Encode()
	return out, true
}

// apiURL appends an absolute path to base. url.JoinPath drops the leading slash
// when base has no path, which yields an invalid request line in a reverse proxy.
func apiURL(base *url.URL, path string) *url.URL {
	out := *base
	out.Path = strings.TrimSuffix(base.Path, "/") + path
	out.RawPath = ""
	return &out
}
