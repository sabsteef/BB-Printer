package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lanbridge/internal/config"
)

const (
	testTeam   = "team.cloudflareaccess.com"
	testAUD    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	otherAUD   = "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	testGroup  = "printbridge-operators"
	testIdP    = "11111111-2222-3333-4444-555555555555"
	testNonce  = "nonce-nonce-nonce-0123456789"
	otherNonce = "other-nonce-other-0123456789"
)

var (
	keyOnce sync.Once
	keyA    *rsa.PrivateKey
	keyB    *rsa.PrivateKey
)

func testKeys(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()
	keyOnce.Do(func() {
		var err error
		if keyA, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
		if keyB, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return keyA, keyB
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func jwkOf(kid string, k *rsa.PrivateKey) map[string]string {
	return map[string]string{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": kid,
		"n": b64url(k.N.Bytes()), "e": b64url(big.NewInt(int64(k.E)).Bytes()),
	}
}

// signJWT builds a token; header and claims are maps so tests can break individual fields.
func signJWT(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := b64url(h) + "." + b64url(c)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64url(sig)
}

type jwksServer struct {
	*httptest.Server
	mu      sync.Mutex
	keys    []map[string]string
	hits    atomic.Int32
	status  int
	body    string // overrides keys when set
	redirTo string
}

func newJWKSServer(t *testing.T, keys ...map[string]string) *jwksServer {
	t.Helper()
	s := &jwksServer{keys: keys, status: 200}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.redirTo != "" {
			http.Redirect(w, r, s.redirTo, http.StatusFound)
			return
		}
		w.WriteHeader(s.status)
		if s.body != "" {
			w.Write([]byte(s.body))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": s.keys})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *jwksServer) set(keys ...map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
}

func testVerifier(srv *jwksServer, clk *fakeClock) (*accessVerifier, *jwks) {
	j := newJWKS(testTeam, clk.now)
	j.url = srv.URL
	return &accessVerifier{
		issuer: "https://" + testTeam, aud: testAUD, group: testGroup, groupClaim: claimGroups, idpID: testIdP,
		keys: j, now: clk.now,
	}, j
}

func goodHeader() map[string]any { return map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"} }

func goodClaims(clk *fakeClock) map[string]any {
	return map[string]any{
		"iss": "https://" + testTeam, "aud": []string{testAUD}, "sub": "user-id", "email": "Owner@Example.org",
		"type": "app", "exp": clk.now().Add(time.Hour).Unix(), "iat": clk.now().Add(-time.Minute).Unix(),
		"nbf": clk.now().Add(-time.Minute).Unix(), "groups": []string{"other", testGroup},
		"idp": map[string]any{"id": testIdP, "type": "oidc"},
	}
}

func TestAccessJWTVerification(t *testing.T) {
	a, b := testKeys(t)
	clk := newClock()
	mod := func(f func(h, c map[string]any)) func(*testing.T) (map[string]any, map[string]any) {
		return func(*testing.T) (map[string]any, map[string]any) {
			h, c := goodHeader(), goodClaims(clk)
			f(h, c)
			return h, c
		}
	}
	cases := []struct {
		name    string
		key     *rsa.PrivateKey
		build   func(*testing.T) (map[string]any, map[string]any)
		wantErr string
	}{
		{"valid", a, mod(func(h, c map[string]any) {}), ""},
		{"aud as plain string", a, mod(func(h, c map[string]any) { c["aud"] = testAUD }), ""},
		{"expired", a, mod(func(h, c map[string]any) { c["exp"] = clk.now().Add(-time.Minute).Unix() }), "expired"},
		{"just inside leeway", a, mod(func(h, c map[string]any) { c["exp"] = clk.now().Add(-10 * time.Second).Unix() }), ""},
		{"no exp", a, mod(func(h, c map[string]any) { delete(c, "exp") }), "expired"},
		{"not yet valid", a, mod(func(h, c map[string]any) { c["nbf"] = clk.now().Add(time.Hour).Unix() }), "not yet valid"},
		{"issued in future", a, mod(func(h, c map[string]any) { c["iat"] = clk.now().Add(time.Hour).Unix() }), "not yet valid"},
		{"wrong audience", a, mod(func(h, c map[string]any) { c["aud"] = []string{otherAUD} }), "audience"},
		{"wrong issuer", a, mod(func(h, c map[string]any) { c["iss"] = "https://evil.cloudflareaccess.com" }), "issuer"},
		{"other idp with the same group", a, mod(func(h, c map[string]any) { c["idp"] = map[string]any{"id": "other-idp"} }), "identity provider"},
		{"no idp claim", a, mod(func(h, c map[string]any) { delete(c, "idp") }), "identity provider"},
		{"wrong group", a, mod(func(h, c map[string]any) { c["groups"] = []string{"family"} }), "group"},
		{"no groups at all", a, mod(func(h, c map[string]any) { delete(c, "groups") }), "group"},
		{"group name is a prefix only", a, mod(func(h, c map[string]any) { c["groups"] = []string{testGroup + "-x"} }), "group"},
		{"service token (common_name)", a, mod(func(h, c map[string]any) {
			c["common_name"] = "client-id.access"
			delete(c, "email")
			c["sub"] = ""
		}), "not a user"},
		{"service token claims on a user shaped token", a, mod(func(h, c map[string]any) { c["common_name"] = "client-id.access" }), "not a user"},
		{"no email", a, mod(func(h, c map[string]any) { delete(c, "email") }), "not a user"},
		{"no sub", a, mod(func(h, c map[string]any) { delete(c, "sub") }), "not a user"},
		{"wrong type", a, mod(func(h, c map[string]any) { c["type"] = "org" }), "not a user"},
		{"alg none", a, mod(func(h, c map[string]any) { h["alg"] = "none" }), "algorithm"},
		{"alg HS256", a, mod(func(h, c map[string]any) { h["alg"] = "HS256" }), "algorithm"},
		{"alg RS512", a, mod(func(h, c map[string]any) { h["alg"] = "RS512" }), "algorithm"},
		{"missing kid", a, mod(func(h, c map[string]any) { delete(h, "kid") }), "key id"},
		{"unknown kid", a, mod(func(h, c map[string]any) { h["kid"] = "nope" }), "unknown signing key"},
		{"signed by another key", b, mod(func(h, c map[string]any) {}), "signature"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newJWKSServer(t, jwkOf("k1", a))
			v, _ := testVerifier(srv, clk)
			h, c := tc.build(t)
			id, err := v.verify(context.Background(), signJWT(t, tc.key, h, c))
			if tc.wantErr == "" {
				if err != nil || id.Email != "owner@example.org" {
					t.Fatalf("got %+v %v", id, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

// The group is read from exactly one configured claim path. The same group name under another
// path must not be honoured, or a user could plant it through a claim they control.
func TestAccessJWTGroupClaimPath(t *testing.T) {
	a, _ := testKeys(t)
	clk := newClock()
	place := map[string]func(c map[string]any, groups any){
		claimGroups:     func(c map[string]any, g any) { c["groups"] = g },
		claimCustom:     func(c map[string]any, g any) { c["custom"] = map[string]any{"groups": g} },
		claimOIDCGroups: func(c map[string]any, g any) { c["oidc_claims"] = map[string]any{"groups": g} },
	}
	for configured := range place {
		for actual, put := range place {
			for _, shape := range []any{[]string{testGroup}, testGroup} {
				srv := newJWKSServer(t, jwkOf("k1", a))
				v, _ := testVerifier(srv, clk)
				v.groupClaim = configured
				c := goodClaims(clk)
				delete(c, "groups")
				put(c, shape)
				_, err := v.verify(context.Background(), signJWT(t, a, goodHeader(), c))
				if configured == actual && err != nil {
					t.Errorf("group at %s, configured %s: %v", actual, configured, err)
				}
				if configured != actual && (err == nil || !strings.Contains(err.Error(), "group")) {
					t.Errorf("group at %s must be rejected when %s is configured: %v", actual, configured, err)
				}
			}
		}
	}
	srv := newJWKSServer(t, jwkOf("k1", a))
	v, _ := testVerifier(srv, clk)
	v.groupClaim = "custom.roles"
	if _, err := v.verify(context.Background(), signJWT(t, a, goodHeader(), goodClaims(clk))); err == nil {
		t.Fatal("unsupported claim path must deny")
	}
	v.groupClaim, v.idpID = claimGroups, ""
	if _, err := v.verify(context.Background(), signJWT(t, a, goodHeader(), goodClaims(clk))); err == nil {
		t.Fatal("a verifier without an IdP id must deny everything")
	}
}

func TestAccessJWTMalformed(t *testing.T) {
	a, _ := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t, jwkOf("k1", a))
	v, _ := testVerifier(srv, clk)
	good := signJWT(t, a, goodHeader(), goodClaims(clk))
	parts := strings.Split(good, ".")
	for name, tok := range map[string]string{
		"empty":          "",
		"two parts":      parts[0] + "." + parts[1],
		"four parts":     good + ".x",
		"bad header b64": "!!!." + parts[1] + "." + parts[2],
		"bad sig b64":    parts[0] + "." + parts[1] + ".!!!",
		"oversized":      strings.Repeat("a", maxJWTLength+1),
		"tampered claim": parts[0] + "." + b64url([]byte(`{"iss":"https://`+testTeam+`","aud":"`+testAUD+`","exp":99999999999,"sub":"s","email":"e","type":"app","groups":["`+testGroup+`"]}`)) + "." + parts[2],
	} {
		if _, err := v.verify(context.Background(), tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestJWKSUnknownKidRefetchesOnceAndThrottles(t *testing.T) {
	a, b := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t, jwkOf("old", a))
	v, _ := testVerifier(srv, clk)
	ctx := context.Background()

	h := goodHeader()
	h["kid"] = "old"
	if _, err := v.verify(ctx, signJWT(t, a, h, goodClaims(clk))); err != nil || srv.hits.Load() != 1 {
		t.Fatalf("first verify: %v hits=%d", err, srv.hits.Load())
	}

	// Cloudflare rotates: a token with a new kid arrives. Exactly one refetch finds it.
	srv.set(jwkOf("old", a), jwkOf("new", b))
	clk.add(6 * time.Minute)
	h["kid"] = "new"
	if _, err := v.verify(ctx, signJWT(t, b, h, goodClaims(clk))); err != nil || srv.hits.Load() != 2 {
		t.Fatalf("rotated key: %v hits=%d", err, srv.hits.Load())
	}

	// A flood of unknown kids right after a fetch causes no further fetch, then at most one per minute.
	h["kid"] = "bogus"
	for range 20 {
		if _, err := v.verify(ctx, signJWT(t, a, h, goodClaims(clk))); err == nil {
			t.Fatal("bogus kid accepted")
		}
	}
	if got := srv.hits.Load(); got != 2 {
		t.Fatalf("hits = %d, want 2 (throttled)", got)
	}
	clk.add(time.Minute + time.Second)
	for range 5 {
		v.verify(ctx, signJWT(t, a, h, goodClaims(clk)))
	}
	if got := srv.hits.Load(); got != 3 {
		t.Fatalf("hits after throttle window = %d, want 3", got)
	}
}

func TestJWKSRefreshesHourlyAndKeepsKeysOnFailure(t *testing.T) {
	a, _ := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t, jwkOf("k1", a))
	v, _ := testVerifier(srv, clk)
	ctx := context.Background()
	token := func() string { return signJWT(t, a, goodHeader(), goodClaims(clk)) }

	if _, err := v.verify(ctx, token()); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	v.verify(ctx, token())
	if srv.hits.Load() != 1 {
		t.Fatalf("no refetch expected within the hour, hits=%d", srv.hits.Load())
	}
	// The hourly refresh fails: the last good keys keep working.
	srv.mu.Lock()
	srv.status = 500
	srv.mu.Unlock()
	clk.add(31 * time.Minute)
	if _, err := v.verify(ctx, token()); err != nil {
		t.Fatalf("failed refresh must keep old keys: %v", err)
	}
	if srv.hits.Load() != 2 {
		t.Fatalf("hits=%d", srv.hits.Load())
	}
}

func TestJWKSNoKeysYieldsUnavailable(t *testing.T) {
	a, _ := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t)
	srv.mu.Lock()
	srv.status = 503
	srv.mu.Unlock()
	v, _ := testVerifier(srv, clk)
	if _, err := v.verify(context.Background(), signJWT(t, a, goodHeader(), goodClaims(clk))); !errors.Is(err, errNoKeys) {
		t.Fatalf("got %v", err)
	}
}

func TestJWKSFetchHardening(t *testing.T) {
	a, _ := testKeys(t)
	weak, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	big := `{"keys":[],"pad":"` + strings.Repeat("x", jwksMaxBody) + `"}`
	cases := map[string]func(*jwksServer){
		"oversized body": func(s *jwksServer) { s.body = big },
		"not json":       func(s *jwksServer) { s.body = "<html>" },
		"empty set":      func(s *jwksServer) { s.keys = nil },
		"weak key only":  func(s *jwksServer) { s.keys = []map[string]string{jwkOf("k1", weak)} },
		"redirect refused": func(s *jwksServer) {
			s.redirTo = "https://attacker.example/keys"
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			clk := newClock()
			srv := newJWKSServer(t, jwkOf("k1", a))
			setup(srv)
			v, _ := testVerifier(srv, clk)
			if _, err := v.verify(context.Background(), signJWT(t, a, goodHeader(), goodClaims(clk))); !errors.Is(err, errNoKeys) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestJWKSURLIsPinnedToConfiguredTeam(t *testing.T) {
	j := newJWKS(testTeam, newClock().now)
	if j.url != "https://team.cloudflareaccess.com/cdn-cgi/access/certs" {
		t.Fatalf("url %q", j.url)
	}
}

func TestServiceSSOFlow(t *testing.T) {
	a, _ := testKeys(t)
	clk := newClock()
	srv := newJWKSServer(t, jwkOf("k1", a))
	_, j := testVerifier(srv, clk)
	rec := &recorder{}
	svc, err := New(t.TempDir(), Options{
		SSO:      &config.SSO{TeamDomain: testTeam, AUD: testAUD, Group: testGroup, GroupClaim: "groups", IdPID: testIdP},
		Now:      clk.now,
		Notifier: rec, iterations: testIter, keys: j,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got := svc.LoginMethods(); len(got) != 1 || got[0] != "sso" {
		t.Fatalf("methods %v", got)
	}

	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := b64url(sum[:])
	jwt := signJWT(t, a, goodHeader(), goodClaims(clk))

	code, err := svc.StartSSO(ctx, jwt, challenge, testNonce)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ExchangeSSO(ctx, code, verifier, otherNonce, "iPhone"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong nonce must fail: %v", err)
	}
	if code, err = svc.StartSSO(ctx, jwt, challenge, testNonce); err != nil { // the failed attempt burned the first code
		t.Fatal(err)
	}
	cred, err := svc.ExchangeSSO(ctx, code, verifier, testNonce, "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := svc.Authenticate(cred.Token)
	if err != nil || dev.Method != MethodSSO || dev.User != "owner@example.org" {
		t.Fatalf("device %+v %v", dev, err)
	}
	if _, err := svc.ExchangeSSO(ctx, code, verifier, testNonce, "iPhone"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("code reuse: %v", err)
	}

	// Rejections: wrong group is denied (and emitted, not notified); no JWT means unavailable.
	bad := goodClaims(clk)
	bad["groups"] = []string{"nope"}
	if _, err := svc.StartSSO(ctx, signJWT(t, a, goodHeader(), bad), challenge, testNonce); !errors.Is(err, ErrSSODenied) {
		t.Fatalf("wrong group: %v", err)
	}
	if _, err := svc.StartSSO(ctx, "", challenge, testNonce); !errors.Is(err, ErrSSOUnavailable) {
		t.Fatalf("missing jwt: %v", err)
	}
	if got := rec.kinds(); len(got) != 1 || got[0] != EventNewDevice {
		t.Fatalf("notifications %v", got)
	}
}

func TestSSODisabledWhenUnconfigured(t *testing.T) {
	svc, _ := New(t.TempDir(), Options{iterations: testIter})
	if _, err := svc.StartSSO(context.Background(), "x.y.z", "c", testNonce); !errors.Is(err, ErrSSOUnavailable) {
		t.Fatalf("start: %v", err)
	}
	if _, err := svc.ExchangeSSO(context.Background(), "c", "v", testNonce, "d"); !errors.Is(err, ErrSSOUnavailable) {
		t.Fatalf("exchange: %v", err)
	}
}

func TestPKCEExchange(t *testing.T) {
	clk := newClock()
	codes := newSSOCodes(clk.now)
	// RFC 7636 appendix B vector.
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

	cases := []struct {
		name   string
		redeem func(code string) (string, bool)
		ok     bool
	}{
		{"valid", func(c string) (string, bool) { return codes.redeem(c, verifier, testNonce) }, true},
		{"wrong verifier", func(c string) (string, bool) { return codes.redeem(c, verifier+"x", testNonce) }, false},
		{"wrong nonce", func(c string) (string, bool) { return codes.redeem(c, verifier, otherNonce) }, false},
		{"missing nonce", func(c string) (string, bool) { return codes.redeem(c, verifier, "") }, false},
		{"unknown code", func(c string) (string, bool) { return codes.redeem("nope", verifier, testNonce) }, false},
		{"expired", func(c string) (string, bool) {
			clk.add(ssoCodeTTL + time.Second)
			return codes.redeem(c, verifier, testNonce)
		}, false},
		{"just before expiry", func(c string) (string, bool) {
			clk.add(ssoCodeTTL - time.Second)
			return codes.redeem(c, verifier, testNonce)
		}, true},
		{"single use", func(c string) (string, bool) {
			codes.redeem(c, verifier, testNonce)
			return codes.redeem(c, verifier, testNonce)
		}, false},
		{"failed attempt burns the code", func(c string) (string, bool) {
			codes.redeem(c, "wrong-verifier", testNonce)
			return codes.redeem(c, verifier, testNonce)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, err := codes.issue("owner@example.org", challenge, testNonce)
			if err != nil {
				t.Fatal(err)
			}
			user, ok := tc.redeem(code)
			if ok != tc.ok || (ok && user != "owner@example.org") {
				t.Fatalf("got %q %v", user, ok)
			}
		})
	}
}

func TestSSOCodeStoreIsBounded(t *testing.T) {
	clk := newClock()
	codes := newSSOCodes(clk.now)
	var first string
	for i := range maxSSOCodes + 10 {
		c, _ := codes.issue("u", "c", testNonce)
		if i == 0 {
			first = c
		}
		clk.add(time.Millisecond)
	}
	codes.mu.Lock()
	n := len(codes.codes)
	codes.mu.Unlock()
	if n > maxSSOCodes {
		t.Fatalf("%d codes held", n)
	}
	if _, ok := codes.redeem(first, "x", testNonce); ok {
		t.Fatal("evicted code must not redeem")
	}
}
