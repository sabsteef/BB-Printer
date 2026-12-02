package auth

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ConnectingIPHeader is the header Cloudflare sets to the real client address.
const ConnectingIPHeader = "Cf-Connecting-IP"

type clientKeyType struct{}

// WithClientKey returns a context carrying the key the per-client rate limiters use.
func WithClientKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, clientKeyType{}, key)
}

// ClientKeyFromContext returns the key set by WithClientKey, or "".
func ClientKeyFromContext(ctx context.Context) string {
	k, _ := ctx.Value(clientKeyType{}).(string)
	return k
}

// ClientKey names the client of a request for rate limiting. Behind the tunnel every request
// arrives from the proxy, so the remote address alone would put all clients in one bucket (and
// let one attacker exhaust it for the owner). Cf-Connecting-IP is believed only when the request
// provably came through Cloudflare: its connection comes from a configured trusted proxy, or it
// carries a genuine Access JWT. Anything else is keyed by the remote address, so a spoofed header
// can neither dodge a limit nor frame someone else.
func (s *Service) ClientKey(r *http.Request) string {
	remote := remoteAddr(r.RemoteAddr)
	raw := strings.TrimSpace(r.Header.Get(ConnectingIPHeader))
	if raw == "" {
		return remote
	}
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return remote
	}
	if s.fromTrustedProxy(remote) || s.viaTunnel(r) {
		return ip.Unmap().String()
	}
	return remote
}

func (s *Service) fromTrustedProxy(remote string) bool {
	addr, err := netip.ParseAddr(remote)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range s.trustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

func (s *Service) viaTunnel(r *http.Request) bool {
	if s.sso == nil {
		return false
	}
	token := r.Header.Get(AccessJWTHeader)
	return token != "" && s.sso.trustedTunnel(token)
}

// remoteAddr returns the host part of an address, unmapped, or the input when it has no port.
func remoteAddr(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().String()
	}
	return host
}
