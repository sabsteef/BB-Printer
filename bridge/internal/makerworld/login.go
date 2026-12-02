package makerworld

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Login errors.
var (
	ErrBadCredentials = errors.New("makerworld: login refused")
	// ErrLoginUnsupported: the service offered no key to encrypt the password with, and the bridge never sends it plain.
	ErrLoginUnsupported = errors.New("makerworld: login unsupported")
)

// Login outcomes returned to the app.
const (
	LoginOK            = "ok"
	LoginCodeRequired  = "code_required" // emailed verification code needed
	LoginTFARequired   = "tfa_required"  // authenticator code needed
	LoginCaptchaNeeded = "captcha_required"
)

const (
	loginPath    = "user-service/user/login"
	tfaPath      = "user-service/user/tfa/login"
	pubKeyPath   = "user-service/user/security/pubkey"
	emailPath    = "user-service/user/sendemail/code"
	refreshPath  = "user-service/user/refreshtoken"
	pendingTTL   = 5 * time.Minute
	maxPending   = 8
	maxAccount   = 254
	maxPassword  = 256
	maxCodeChars = 16
)

// LoginRequest is what the app sends. Password and Code are used once and never stored or logged.
type LoginRequest struct {
	Account  string
	Password string
	Code     string
}

type pubKeyResp struct {
	NeedEncrypt bool   `json:"needEncrypt"`
	PublicKey   string `json:"publicKey"`
	Challenge   string `json:"challenge"`
}

type loginResp struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	LoginType    string `json:"loginType"`
	TFAKey       string `json:"tfaKey"`
	Message      string `json:"message"`
}

// pendingTFA remembers the second-factor key between two login calls, in memory only.
type pendingTFA struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]pendingEntry
}

type pendingEntry struct {
	key string
	at  time.Time
}

func newPendingTFA(now func() time.Time) *pendingTFA {
	return &pendingTFA{now: now, m: map[string]pendingEntry{}}
}

func (p *pendingTFA) put(account, key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, e := range p.m {
		if p.now().Sub(e.at) > pendingTTL {
			delete(p.m, k)
		}
	}
	if len(p.m) >= maxPending {
		p.m = map[string]pendingEntry{}
	}
	p.m[strings.ToLower(account)] = pendingEntry{key: key, at: p.now()}
}

func (p *pendingTFA) take(account string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	k := strings.ToLower(account)
	e, ok := p.m[k]
	delete(p.m, k)
	if !ok || p.now().Sub(e.at) > pendingTTL {
		return ""
	}
	return e.key
}

// Login signs in to the account. On success only the access and refresh tokens are stored. The password
// is sent once (RSA-encrypted when the service asks for it) and is never kept or logged.
func (s *Service) Login(ctx context.Context, r LoginRequest) (string, error) {
	r.Account, r.Code = strings.TrimSpace(r.Account), strings.TrimSpace(r.Code)
	if r.Account == "" || len(r.Account) > maxAccount || len(r.Code) > maxCodeChars || len(r.Password) > maxPassword ||
		strings.ContainsAny(r.Account+r.Code, "\r\n\x00") {
		return "", ErrInvalid
	}
	if r.Code != "" {
		if tfa := s.pend.take(r.Account); tfa != "" {
			return s.finishLogin(ctx, r.Account, tfaPath, map[string]string{"tfaKey": tfa, "tfaCode": r.Code})
		}
	}
	if r.Password == "" {
		return "", ErrInvalid
	}
	body := map[string]string{"account": r.Account}
	if r.Code != "" {
		body["code"] = r.Code
	}
	if err := s.addPassword(ctx, body, r.Password); err != nil {
		// LIVE: a gateway 403 on the key fetch is taken as a block; the app then offers token paste.
		if errors.Is(err, ErrTokenRejected) {
			return LoginCaptchaNeeded, nil
		}
		return "", err
	}
	return s.finishLogin(ctx, r.Account, loginPath, body)
}

// addPassword puts the password in body, RSA-encrypted per the service's public key. Without a key (fetch
// failure or needEncrypt=false) nothing is sent.
func (s *Service) addPassword(ctx context.Context, body map[string]string, password string) error {
	var pk pubKeyResp
	if err := s.c.callJSONAuth(ctx, false, http.MethodGet, pubKeyPath, "", nil, &pk); err != nil {
		return err
	}
	if !pk.NeedEncrypt {
		// LIVE: the official app sends the password plain in this case. The bridge refuses: it would put the password on
		// the wire unencrypted on the strength of one response field.
		return ErrLoginUnsupported
	}
	enc, err := encryptPassword(password, pk.PublicKey, pk.Challenge)
	if err != nil {
		return fmt.Errorf("%w: key", ErrUpstream)
	}
	body["encryptedPassword"] = enc
	return nil
}

// encryptPassword builds base64(RSA-OAEP-SHA256({"pwd","challenge"})), the format the official app sends.
func encryptPassword(password, pubKey, challenge string) (string, error) {
	if pubKey == "" || challenge == "" {
		return "", ErrUpstream
	}
	der := []byte(pubKey)
	if blk, _ := pem.Decode([]byte(strings.TrimSpace(pubKey))); blk != nil {
		der = blk.Bytes
	} else if d, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKey)); err == nil {
		der = d
	}
	var key *rsa.PublicKey
	if k, err := x509.ParsePKIXPublicKey(der); err == nil {
		key, _ = k.(*rsa.PublicKey)
	} else if k, err := x509.ParsePKCS1PublicKey(der); err == nil {
		key = k
	}
	if key == nil {
		return "", ErrUpstream
	}
	plain, err := json.Marshal(map[string]string{"pwd": password, "challenge": challenge})
	if err != nil {
		return "", err
	}
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key, plain, nil)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ct), nil
}

func (s *Service) finishLogin(ctx context.Context, account, path string, body map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	payload, _ := json.Marshal(body)
	u := s.c.base.JoinPath(path)
	resp, err := s.c.send(ctx, http.MethodPost, u.String(), payload, false)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var lr loginResp
	decodeErr := decodeBody(resp, &lr)
	// LIVE: how the service signals a captcha is unconfirmed; text and 403 are the signals used here.
	if resp.StatusCode == http.StatusForbidden || looksLikeCaptcha(lr.Message) {
		return LoginCaptchaNeeded, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrRateLimited
	}
	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return "", ErrBadCredentials
	}
	if decodeErr != nil {
		return "", decodeErr
	}
	switch {
	case lr.AccessToken != "":
		if err := s.tokens.SetPair(lr.AccessToken, lr.RefreshToken); err != nil {
			return "", err
		}
		s.cache.clear()
		return LoginOK, nil
	case strings.EqualFold(lr.LoginType, "tfa") && lr.TFAKey != "":
		s.pend.put(account, lr.TFAKey)
		return LoginTFARequired, nil
	case strings.EqualFold(lr.LoginType, "verifyCode"):
		// LIVE: the body of the send-code call is inferred, not confirmed.
		if err := s.c.callJSONAuth(ctx, false, http.MethodPost, emailPath, "", map[string]string{"email": account, "type": "codeLogin"}, nil); err != nil {
			return "", err
		}
		return LoginCodeRequired, nil
	}
	return "", ErrBadCredentials
}

func looksLikeCaptcha(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "captcha") || strings.Contains(m, "geetest") || strings.Contains(m, "slider")
}

// Logout forgets the stored tokens.
func (s *Service) Logout() error {
	err := s.tokens.SetPair("", "")
	s.cache.clear()
	return err
}

// refresh trades the refresh token for new tokens. used is the access token that was rejected; when another
// call already replaced it, nothing more is needed.
func (s *Service) refresh(ctx context.Context, used string) error {
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	if s.tokens.Get() != used {
		return nil
	}
	rt := s.tokens.Refresh()
	if rt == "" {
		return ErrTokenRejected
	}
	var out loginResp
	if err := s.c.callJSONAuth(ctx, false, http.MethodPost, refreshPath, "", map[string]string{"refreshToken": rt}, &out); err != nil {
		return err
	}
	if out.AccessToken == "" {
		return ErrTokenRejected
	}
	next := out.RefreshToken
	if next == "" {
		next = rt
	}
	return s.tokens.SetPair(out.AccessToken, next)
}
