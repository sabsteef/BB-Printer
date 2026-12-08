package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"bbprinter/internal/config"
)

type ssoFixture struct {
	svc *Service
	clk *fakeClock
	srv *jwksServer
	jwt string
	ctx context.Context
}

func newSSOFixture(t *testing.T, mod func(*Options)) *ssoFixture {
	t.Helper()
	a, _ := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t, jwkOf("k1", a))
	_, j := testVerifier(srv, clk)
	o := Options{
		SSO: &config.SSO{TeamDomain: testTeam, AUD: testAUD, Group: testGroup, GroupClaim: "groups", IdPID: testIdP, TunnelAUD: otherAUD},
		Now: clk.now, iterations: testIter, keys: j,
	}
	if mod != nil {
		mod(&o)
	}
	svc, err := New(t.TempDir(), o)
	if err != nil {
		t.Fatal(err)
	}
	return &ssoFixture{svc: svc, clk: clk, srv: srv, jwt: signJWT(t, a, goodHeader(), goodClaims(clk)), ctx: context.Background()}
}

func challengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return b64url(sum[:])
}

func TestSSOStartLimiterCountsOnlyStructurallyValidRequests(t *testing.T) {
	f := newSSOFixture(t, nil)
	a, b := testKeys(t)
	ch := challengeFor(strings.Repeat("v", 43))

	// Garbage that fails the structural check, and tokens naming an unknown key, are free.
	unknown := goodHeader()
	unknown["kid"] = "nope"
	for range ssoStartLimit * 3 {
		for _, bad := range []string{"garbage", "a.b.c", signJWT(t, b, unknown, goodClaims(f.clk))} {
			if _, err := f.svc.StartSSO(f.ctx, bad, ch, testNonce); !errors.Is(err, ErrSSODenied) {
				t.Fatalf("structural failure must be denied, not limited: %v", err)
			}
		}
	}
	if _, err := f.svc.StartSSO(f.ctx, f.jwt, ch, testNonce); err != nil {
		t.Fatalf("owner must still get through after garbage: %v", err)
	}

	// Structurally valid tokens (known kid) with a bad signature do count.
	forged := signJWT(t, b, goodHeader(), goodClaims(f.clk))
	var limited bool
	for range ssoStartLimit + 2 {
		if _, err := f.svc.StartSSO(f.ctx, forged, ch, testNonce); errors.Is(err, ErrRateLimited) {
			limited = true
		}
	}
	if !limited {
		t.Fatal("forged-signature requests must hit the limiter")
	}
	_ = a
}

func TestSSOUnknownKidTriggersAtMostOneRefetchPerMinute(t *testing.T) {
	f := newSSOFixture(t, nil)
	_, b := testKeys(t)
	ch := challengeFor(strings.Repeat("v", 43))
	if _, err := f.svc.StartSSO(f.ctx, f.jwt, ch, testNonce); err != nil { // warms the cache
		t.Fatal(err)
	}
	base := f.srv.hits.Load()
	h := goodHeader()
	h["kid"] = "rotating"
	tok := signJWT(t, b, h, goodClaims(f.clk))
	f.clk.add(2 * time.Minute)
	for range 30 {
		f.svc.StartSSO(f.ctx, tok, ch, testNonce)
	}
	if got := f.srv.hits.Load() - base; got != 1 {
		t.Fatalf("%d refetches within a minute, want 1", got)
	}
	f.clk.add(61 * time.Second)
	f.svc.StartSSO(f.ctx, tok, ch, testNonce)
	if got := f.srv.hits.Load() - base; got != 2 {
		t.Fatalf("%d refetches after a minute, want 2", got)
	}
}

func TestSSOStartAndExchangeHaveSeparateLimiters(t *testing.T) {
	f := newSSOFixture(t, nil)
	verifier := strings.Repeat("v", 43)
	ch := challengeFor(verifier)
	wellFormed := strings.Repeat("c", 43)
	for range ssoExchangeLimit {
		f.svc.ExchangeSSO(f.ctx, wellFormed, verifier, testNonce, "x")
	}
	if _, err := f.svc.ExchangeSSO(f.ctx, wellFormed, verifier, testNonce, "x"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("exchange limiter: %v", err)
	}
	if _, err := f.svc.StartSSO(f.ctx, f.jwt, ch, testNonce); err != nil {
		t.Fatalf("exhausted exchange limiter must not block /sso/start: %v", err)
	}
}

func TestSSOExchangeMalformedInputIsNotCounted(t *testing.T) {
	f := newSSOFixture(t, nil)
	verifier := strings.Repeat("v", 43)
	for range ssoExchangeLimit * 3 {
		for _, c := range [][3]string{{"short", verifier, testNonce}, {strings.Repeat("c", 43), "short", testNonce}, {strings.Repeat("c", 43), verifier, "x"}} {
			if _, err := f.svc.ExchangeSSO(f.ctx, c[0], c[1], c[2], "x"); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("malformed exchange: %v", err)
			}
		}
	}
	code, err := f.svc.StartSSO(f.ctx, f.jwt, challengeFor(verifier), testNonce)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ExchangeSSO(f.ctx, code, verifier, testNonce, "x"); err != nil {
		t.Fatalf("budget must be intact: %v", err)
	}
}

func TestSSOLimitersArePerClient(t *testing.T) {
	f := newSSOFixture(t, nil)
	ch := challengeFor(strings.Repeat("v", 43))
	a, b := testKeys(t)
	_ = a
	forged := signJWT(t, b, goodHeader(), goodClaims(f.clk))
	attacker := WithClientKey(f.ctx, "203.0.113.9")
	for range ssoStartLimit + 1 {
		f.svc.StartSSO(attacker, forged, ch, testNonce)
	}
	if _, err := f.svc.StartSSO(attacker, f.jwt, ch, testNonce); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("attacker must be limited: %v", err)
	}
	if _, err := f.svc.StartSSO(WithClientKey(f.ctx, "198.51.100.7"), f.jwt, ch, testNonce); err != nil {
		t.Fatalf("owner is a different client: %v", err)
	}
}

func TestSSORejectsOtherIdPAndMisplacedGroup(t *testing.T) {
	a, _ := testKeys(t)
	f := newSSOFixture(t, nil)
	ch := challengeFor(strings.Repeat("v", 43))

	otherIdP := goodClaims(f.clk) // matching group, different identity provider
	otherIdP["idp"] = map[string]any{"id": "attacker-idp"}
	if _, err := f.svc.StartSSO(f.ctx, signJWT(t, a, goodHeader(), otherIdP), ch, testNonce); !errors.Is(err, ErrSSODenied) {
		t.Fatalf("other IdP with matching group: %v", err)
	}

	wrongPath := goodClaims(f.clk) // group present, but not in the configured claim
	delete(wrongPath, "groups")
	wrongPath["custom"] = map[string]any{"groups": []string{testGroup}}
	if _, err := f.svc.StartSSO(f.ctx, signJWT(t, a, goodHeader(), wrongPath), ch, testNonce); !errors.Is(err, ErrSSODenied) {
		t.Fatalf("group in a non-configured path: %v", err)
	}
	if _, err := f.svc.StartSSO(f.ctx, f.jwt, ch, testNonce); err != nil {
		t.Fatalf("control: valid token must pass: %v", err)
	}
}

func TestSSOExchangeNonceBinding(t *testing.T) {
	f := newSSOFixture(t, nil)
	verifier := strings.Repeat("v", 43)
	code, err := f.svc.StartSSO(f.ctx, f.jwt, challengeFor(verifier), testNonce)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ExchangeSSO(f.ctx, code, verifier, otherNonce, "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("code with another nonce: %v", err)
	}
	if _, err := f.svc.ExchangeSSO(f.ctx, code, verifier, testNonce, "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("a failed attempt must burn the code: %v", err)
	}
	if _, err := f.svc.StartSSO(f.ctx, f.jwt, challengeFor(verifier), "short"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("malformed nonce at start: %v", err)
	}
}

func req(remote string, hdr map[string]string) *http.Request {
	r, _ := http.NewRequest(http.MethodPost, "http://bridge/x", nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestClientKey(t *testing.T) {
	a, b := testKeys(t)
	f := newSSOFixture(t, func(o *Options) {
		o.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.18.0.0/16")}
	})
	good := f.jwt
	tunnelClaims := goodClaims(f.clk)
	tunnelClaims["aud"] = []string{otherAUD}
	tunnelClaims["common_name"] = "client-id.access" // service-token JWT of the main app
	delete(tunnelClaims, "email")
	tunnelTok := signJWT(t, a, goodHeader(), tunnelClaims)
	expired := goodClaims(f.clk)
	expired["exp"] = f.clk.now().Add(-time.Hour).Unix()
	wrongAud := goodClaims(f.clk)
	wrongAud["aud"] = []string{strings.Repeat("e", 64)}
	unknown := goodHeader()
	unknown["kid"] = "nope"

	cases := []struct {
		name   string
		remote string
		hdr    map[string]string
		want   string
	}{
		{"no header", "203.0.113.9:5555", nil, "203.0.113.9"},
		{"spoofed header from the internet", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7"}, "203.0.113.9"},
		{"trusted proxy", "172.18.0.4:5555", map[string]string{ConnectingIPHeader: "198.51.100.7"}, "198.51.100.7"},
		{"trusted proxy, garbage header", "172.18.0.4:5555", map[string]string{ConnectingIPHeader: "not-an-ip"}, "172.18.0.4"},
		{"untrusted proxy range", "172.19.0.4:5555", map[string]string{ConnectingIPHeader: "198.51.100.7"}, "172.19.0.4"},
		{"valid SSO user JWT", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: good}, "198.51.100.7"},
		{"valid tunnel service-token JWT", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "2001:db8::1", AccessJWTHeader: tunnelTok}, "2001:db8::1"},
		{"JWT signed by another key", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: signJWT(t, b, goodHeader(), goodClaims(f.clk))}, "203.0.113.9"},
		{"expired JWT", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: signJWT(t, a, goodHeader(), expired)}, "203.0.113.9"},
		{"JWT for another audience", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: signJWT(t, a, goodHeader(), wrongAud)}, "203.0.113.9"},
		{"JWT with unknown kid", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: signJWT(t, a, unknown, goodClaims(f.clk))}, "203.0.113.9"},
		{"JWT garbage", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: "x.y.z"}, "203.0.113.9"},
		{"cookie is not enough", "203.0.113.9:5555", map[string]string{ConnectingIPHeader: "198.51.100.7", "Cookie": AccessJWTCookie + "=" + good}, "203.0.113.9"},
		{"ipv4-mapped remote", "[::ffff:203.0.113.9]:5555", nil, "203.0.113.9"},
	}
	// Warm the key cache the way a first real request would; ClientKey never fetches.
	if _, err := f.svc.StartSSO(f.ctx, good, challengeFor(strings.Repeat("v", 43)), testNonce); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		if got := f.svc.ClientKey(req(tc.remote, tc.hdr)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	// SSO off and no proxies: the header is never believed.
	plain, _ := New(t.TempDir(), Options{iterations: testIter})
	if got := plain.ClientKey(req("203.0.113.9:1", map[string]string{ConnectingIPHeader: "198.51.100.7", AccessJWTHeader: good})); got != "203.0.113.9" {
		t.Fatalf("got %q", got)
	}
}
