package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"
)

const (
	jwksMaxBody        = 64 << 10
	jwksFetchTimeout   = 5 * time.Second
	jwksRefreshEvery   = time.Hour
	jwksUnknownKidGap  = time.Minute
	jwksEmptyRetryGap  = 10 * time.Second
	minRSAModulusBits  = 2048
	maxRSAExponentBits = 32
)

var (
	errNoKeys     = errors.New("no signing keys available")
	errUnknownKid = errors.New("unknown signing key id")
)

// jwks caches the Access team's public signing keys. Keys come only from
// https://<team>.cloudflareaccess.com/cdn-cgi/access/certs, redirects are refused, and a failed
// refresh keeps the last good keys.
type jwks struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu          sync.Mutex
	keys        map[string]*rsa.PublicKey
	fetchedAt   time.Time
	lastAttempt time.Time
}

func newJWKS(teamDomain string, now func() time.Time) *jwks {
	return &jwks{
		url: "https://" + teamDomain + "/cdn-cgi/access/certs",
		client: &http.Client{
			Timeout:       jwksFetchTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: now,
	}
}

// key returns the key for kid, refreshing the cache hourly and at most once per minute
// when an unknown kid shows up (key rotation).
func (j *jwks) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := j.now()
	_, known := j.keys[kid]
	gap := jwksUnknownKidGap
	if len(j.keys) == 0 {
		gap = jwksEmptyRetryGap
	}
	stale := len(j.keys) == 0 || now.Sub(j.fetchedAt) >= jwksRefreshEvery || !known
	if stale && now.Sub(j.lastAttempt) >= gap {
		j.lastAttempt = now
		if keys, err := j.fetch(ctx); err == nil {
			j.keys, j.fetchedAt = keys, now
		}
	}
	if len(j.keys) == 0 {
		return nil, errNoKeys
	}
	k, ok := j.keys[kid]
	if !ok {
		return nil, errUnknownKid
	}
	return k, nil
}

// cached returns the key for kid from the cache only; it never fetches.
func (j *jwks) cached(kid string) (*rsa.PublicKey, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	k, ok := j.keys[kid]
	return k, ok
}

type jwkSet struct {
	Keys []struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		Alg string `json:"alg"`
		Use string `json:"use"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

func (j *jwks) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, jwksFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, j.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := j.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks: unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, jwksMaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > jwksMaxBody {
		return nil, errors.New("jwks: response too large")
	}
	var set jwkSet
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" || (k.Use != "" && k.Use != "sig") || (k.Alg != "" && k.Alg != "RS256") {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil {
			continue
		}
		mod, exp := new(big.Int).SetBytes(n), new(big.Int).SetBytes(e)
		if mod.BitLen() < minRSAModulusBits || exp.Sign() <= 0 || exp.BitLen() > maxRSAExponentBits {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: mod, E: int(exp.Int64())}
	}
	if len(keys) == 0 {
		return nil, errors.New("jwks: no usable keys")
	}
	return keys, nil
}
