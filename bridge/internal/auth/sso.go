package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"sync"
	"time"
)

const (
	ssoCodeTTL  = 60 * time.Second
	maxSSOCodes = 32
)

// ssoCodes holds one-time authorization codes handed to the app after a successful Access login.
// A code is bound to the PKCE challenge and to the nonce the app sent to /sso/start (both must be
// presented again at exchange), expires after 60 seconds, and dies on its first redemption
// attempt, successful or not.
//
// Known limitation: the code comes back through a custom URL scheme (printbridge://), which any
// other app on the phone can also register. The PKCE verifier never leaves the app, so an app
// that steals the code cannot redeem it; the nonce only adds binding to the exact /sso/start
// call. The nonce travels in the browser URL, so it is not a secret against anything that sees
// that URL.
type ssoCodes struct {
	now func() time.Time

	mu    sync.Mutex
	codes map[string]ssoCode
}

type ssoCode struct {
	user      string
	challenge string
	nonce     string
	expires   time.Time
}

func newSSOCodes(now func() time.Time) *ssoCodes {
	return &ssoCodes{now: now, codes: map[string]ssoCode{}}
}

func (c *ssoCodes) issue(user, challenge, nonce string) (string, error) {
	code, err := randomString(32)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, v := range c.codes {
		if !now.Before(v.expires) {
			delete(c.codes, k)
		}
	}
	for len(c.codes) >= maxSSOCodes { // evict the oldest
		var oldest string
		for k, v := range c.codes {
			if oldest == "" || v.expires.Before(c.codes[oldest].expires) {
				oldest = k
			}
		}
		delete(c.codes, oldest)
	}
	c.codes[code] = ssoCode{user: user, challenge: challenge, nonce: nonce, expires: now.Add(ssoCodeTTL)}
	return code, nil
}

// redeem returns the user for a valid code, verifier (RFC 7636 S256) and nonce.
func (c *ssoCodes) redeem(code, verifier, nonce string) (string, bool) {
	c.mu.Lock()
	entry, ok := c.codes[code]
	delete(c.codes, code)
	c.mu.Unlock()
	if !ok || !c.now().Before(entry.expires) {
		return "", false
	}
	sum := sha256.Sum256([]byte(verifier))
	got := base64.RawURLEncoding.EncodeToString(sum[:])
	okChallenge := subtle.ConstantTimeCompare([]byte(got), []byte(entry.challenge))
	okNonce := subtle.ConstantTimeCompare([]byte(nonce), []byte(entry.nonce))
	if okChallenge&okNonce != 1 {
		return "", false
	}
	return entry.user, true
}
