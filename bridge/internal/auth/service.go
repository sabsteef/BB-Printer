package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"lanbridge/internal/config"
)

const (
	maxPasswordLength = 256
	maxLockKeyLength  = 64
	// Per client and minute. Login, SSO start and SSO exchange each have their own budget.
	loginLimit       = 5
	ssoStartLimit    = 10
	ssoExchangeLimit = 10
	limitWindow      = time.Minute
	// AccessJWTHeader is the header Cloudflare Access adds to requests it let through.
	AccessJWTHeader = "Cf-Access-Jwt-Assertion"
	// AccessJWTCookie is the cookie fallback carrying the same JWT.
	AccessJWTCookie = "CF_Authorization"
)

// Options configures a Service. The zero value is valid: SSO off, no notifier, discard logs.
type Options struct {
	SSO      *config.SSO
	Notifier Notifier
	// OnRevoke runs after a device was revoked through Logout, so other stores can drop its data.
	OnRevoke func(deviceID string)
	Log      *slog.Logger
	// TrustedProxies are reverse proxies whose Cf-Connecting-IP header is believed.
	TrustedProxies []netip.Prefix
	// Now overrides the clock (tests).
	Now func() time.Time

	iterations int
	keys       keySource
}

// Credential is what a successful login returns. Token is shown once and never stored in clear.
type Credential struct {
	DeviceID string
	Token    string
}

// Service ties accounts, lockout, SSO and device credentials together.
type Service struct {
	users    *Users
	devices  *Devices
	lock     *lockout
	loginWin *keyedWindow
	startWin *keyedWindow
	exchWin  *keyedWindow
	sso      *accessVerifier
	codes    *ssoCodes
	notifier Notifier
	onRevoke func(deviceID string)
	log      *slog.Logger
	now      func() time.Time

	trustedProxies []netip.Prefix

	hashSem   chan struct{}
	dummyOnce sync.Once
	dummyHash string
}

// New opens the stores in dir and builds the service.
func New(dir string, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.iterations == 0 {
		o.iterations = DefaultIterations
	}
	users, err := openUsers(dir, o.iterations, o.Now)
	if err != nil {
		return nil, err
	}
	devices, err := OpenDevices(dir, o.Now, o.Log)
	if err != nil {
		return nil, err
	}
	s := &Service{
		users: users, devices: devices, lock: newLockout(o.Now),
		loginWin:       newKeyedWindow(loginLimit, limitWindow, o.Now),
		startWin:       newKeyedWindow(ssoStartLimit, limitWindow, o.Now),
		exchWin:        newKeyedWindow(ssoExchangeLimit, limitWindow, o.Now),
		trustedProxies: o.TrustedProxies,
		codes:          newSSOCodes(o.Now),
		notifier:       o.Notifier, onRevoke: o.OnRevoke, log: o.Log, now: o.Now,
		hashSem: make(chan struct{}, 1),
	}
	if o.SSO != nil {
		keys := o.keys
		if keys == nil {
			keys = newJWKS(o.SSO.TeamDomain, o.Now)
		}
		claim := o.SSO.GroupClaim
		if claim == "" {
			claim = claimGroups
		}
		s.sso = &accessVerifier{
			issuer: "https://" + o.SSO.TeamDomain, aud: o.SSO.AUD, tunnelAUD: o.SSO.TunnelAUD,
			group: o.SSO.Group, groupClaim: claim, idpID: o.SSO.IdPID,
			keys: keys, now: o.Now,
		}
	}
	return s, nil
}

// LoginMethods lists the ways a device can currently register.
func (s *Service) LoginMethods() []string {
	methods := []string{}
	if s.users.Count() > 0 {
		methods = append(methods, MethodPassword)
	}
	if s.sso != nil {
		methods = append(methods, MethodSSO)
	}
	return methods
}

// Login checks a local account and registers the calling device.
func (s *Service) Login(ctx context.Context, username, password, deviceName string) (Credential, error) {
	name, err := s.CheckPassword(ctx, username, password)
	if err != nil {
		return Credential{}, err
	}
	return s.register(ctx, deviceName, MethodPassword, name)
}

// CheckPassword verifies a local account under the login rate limit and lockout, and returns its name.
// It registers nothing.
func (s *Service) CheckPassword(ctx context.Context, username, password string) (string, error) {
	if !s.loginWin.allow(ClientKeyFromContext(ctx)) {
		return "", ErrRateLimited
	}
	name := normalizeName(username)
	key := name
	if len(key) > maxLockKeyLength {
		key = key[:maxLockKeyLength]
	}
	usr, known := s.users.Lookup(name)
	// The account's hash identifies its credentials: a reset (`bridge user passwd`) clears the lock.
	fp := ""
	if known {
		fp = usr.Hash
	}
	if remaining, locked := s.lock.check(key, fp); locked {
		return "", &LockedError{RetryAfter: remaining}
	}
	ok, err := s.verifyAccount(ctx, usr, known, password)
	if err != nil {
		return "", err
	}
	if !ok {
		logUser := "(unknown)"
		if known {
			logUser = usr.Name
		}
		s.emit(ctx, Event{Kind: EventLoginFailed, User: logUser, Method: MethodPassword})
		if d, locked := s.lock.fail(key, fp); locked {
			s.emit(ctx, Event{Kind: EventLockout, User: logUser, Method: MethodPassword, LockedFor: d})
			return "", &LockedError{RetryAfter: d}
		}
		return "", ErrInvalidCredentials
	}
	s.lock.success(key)
	return usr.Name, nil
}

// verifyAccount always spends one hash computation, so unknown names cost the same as wrong passwords.
func (s *Service) verifyAccount(ctx context.Context, usr User, known bool, password string) (bool, error) {
	select {
	case s.hashSem <- struct{}{}:
		defer func() { <-s.hashSem }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if len(password) > maxPasswordLength {
		password = password[:maxPasswordLength]
		known = false
	}
	if !known {
		verifyPassword(password, s.dummy(), s.users.minIterations)
		return false, nil
	}
	return s.users.verify(usr, password), nil
}

func (s *Service) dummy() string {
	s.dummyOnce.Do(func() {
		s.dummyHash, _ = hashPassword("dummy-password-for-timing", s.users.iterations)
	})
	return s.dummyHash
}

func (s *Service) register(ctx context.Context, deviceName, method, user string) (Credential, error) {
	dev, token, err := s.devices.Issue(deviceName, method, user)
	if err != nil {
		return Credential{}, err
	}
	s.emit(ctx, Event{Kind: EventNewDevice, User: user, Method: method, DeviceID: dev.ID, DeviceName: dev.Name})
	return Credential{DeviceID: dev.ID, Token: token}, nil
}

var (
	codeShape     = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	nonceShape    = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
	verifierShape = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// StartSSO verifies the Access JWT of the browser leg and returns a one-time code bound to the
// PKCE challenge and the nonce. Only requests that pass a cheap structural check (parseable JWT
// with a known signing key) count against the rate limit, so garbage cannot burn the owner's budget.
func (s *Service) StartSSO(ctx context.Context, jwt, challenge, nonce string) (string, error) {
	if s.sso == nil || jwt == "" {
		return "", ErrSSOUnavailable
	}
	if !nonceShape.MatchString(nonce) {
		return "", ErrInvalidCredentials
	}
	if err := s.sso.precheck(ctx, jwt); err != nil {
		if errors.Is(err, errNoKeys) {
			return "", ErrSSOUnavailable
		}
		return "", ErrSSODenied
	}
	if !s.startWin.allow(ClientKeyFromContext(ctx)) {
		return "", ErrRateLimited
	}
	id, err := s.sso.verify(ctx, jwt)
	if errors.Is(err, errNoKeys) {
		return "", ErrSSOUnavailable
	}
	if err != nil {
		s.emit(ctx, Event{Kind: EventSSODenied, Method: MethodSSO, Reason: err.Error()})
		return "", ErrSSODenied
	}
	return s.codes.issue(id.Email, challenge, nonce)
}

// ExchangeSSO redeems a one-time code with its PKCE verifier and nonce and registers the device.
// Malformed input is rejected before the rate limiter counts it.
func (s *Service) ExchangeSSO(ctx context.Context, code, verifier, nonce, deviceName string) (Credential, error) {
	if s.sso == nil {
		return Credential{}, ErrSSOUnavailable
	}
	if !codeShape.MatchString(code) || !verifierShape.MatchString(verifier) || !nonceShape.MatchString(nonce) {
		return Credential{}, ErrInvalidCredentials
	}
	if !s.exchWin.allow(ClientKeyFromContext(ctx)) {
		return Credential{}, ErrRateLimited
	}
	user, ok := s.codes.redeem(code, verifier, nonce)
	if !ok {
		return Credential{}, ErrInvalidCredentials
	}
	return s.register(ctx, deviceName, MethodSSO, user)
}

// Authenticate resolves a device token and records the use.
func (s *Service) Authenticate(token string) (Device, error) { return s.devices.Authenticate(token) }

// Lookup resolves a device token without recording the use.
func (s *Service) Lookup(token string) (Device, error) { return s.devices.Lookup(token) }

// Logout revokes the device that owns token. An unknown or already revoked token is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	dev, err := s.devices.Lookup(token)
	if errors.Is(err, ErrStoreUnavailable) {
		return err
	}
	if err != nil {
		return nil
	}
	if _, err := s.devices.Revoke(dev.ID); err != nil {
		return err
	}
	if s.onRevoke != nil {
		s.onRevoke(dev.ID)
	}
	s.emit(ctx, Event{Kind: EventDeviceRevoked, User: dev.User, Method: dev.Method, DeviceID: dev.ID, DeviceName: dev.Name})
	return nil
}

// DeviceActive reports whether id names a registered device that is not revoked. It also sees
// devices revoked offline with `bridge device revoke`.
func (s *Service) DeviceActive(id string) (bool, error) {
	list, err := s.devices.List()
	if err != nil {
		return false, err
	}
	for _, d := range list {
		if d.ID == id {
			return d.Revoked == nil, nil
		}
	}
	return false, nil
}

// AccessJWT extracts the Access JWT from a request: header first, cookie as fallback.
func AccessJWT(r *http.Request) string {
	if v := r.Header.Get(AccessJWTHeader); v != "" {
		return v
	}
	if c, err := r.Cookie(AccessJWTCookie); err == nil {
		return c.Value
	}
	return ""
}
