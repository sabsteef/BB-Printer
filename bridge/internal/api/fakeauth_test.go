package api

import (
	"context"
	"errors"
	"net/http"

	"lanbridge/internal/auth"
)

const (
	testDevice        = "pbd_valid-device-token"
	testDevice2       = "pbd_second-device-token"
	testRevokedDevice = "pbd_revoked-device-token"
	testStoreDown     = "pbd_store-down-token"
)

// fakeAuth stands in for *auth.Service so API tests do not pay for password hashing.
type fakeAuth struct {
	methods   []string
	loginErr  error
	ssoErr    error
	exchErr   error
	cred      auth.Credential
	loggedOut []string
	lastLogin loginBody
	lastJWT   string
	lastChal  string
	lastNonce string
	lastExch  string
	lastKey   string
}

func newFakeAuth() *fakeAuth {
	return &fakeAuth{methods: []string{"password"}, cred: auth.Credential{DeviceID: "dev1", Token: "pbd_new"}}
}

func (f *fakeAuth) LoginMethods() []string { return f.methods }

func (f *fakeAuth) Login(ctx context.Context, user, pass, name string) (auth.Credential, error) {
	f.lastKey = auth.ClientKeyFromContext(ctx)
	f.lastLogin = loginBody{Username: user, Password: pass, DeviceName: name}
	return f.cred, f.loginErr
}

func (f *fakeAuth) ClientKey(r *http.Request) string { return "client:" + r.RemoteAddr }

func (f *fakeAuth) StartSSO(ctx context.Context, jwt, challenge, nonce string) (string, error) {
	f.lastJWT, f.lastChal, f.lastNonce = jwt, challenge, nonce
	f.lastKey = auth.ClientKeyFromContext(ctx)
	return "code123", f.ssoErr
}

func (f *fakeAuth) ExchangeSSO(_ context.Context, _, _, nonce, _ string) (auth.Credential, error) {
	f.lastExch = nonce
	return f.cred, f.exchErr
}

func (f *fakeAuth) Authenticate(token string) (auth.Device, error) { return f.Lookup(token) }

func (f *fakeAuth) Lookup(token string) (auth.Device, error) {
	switch token {
	case testDevice:
		return auth.Device{ID: "dev1"}, nil
	case testDevice2:
		return auth.Device{ID: "dev2"}, nil
	case testRevokedDevice:
		return auth.Device{}, auth.ErrDeviceRevoked
	case testStoreDown:
		return auth.Device{}, auth.ErrStoreUnavailable
	}
	return auth.Device{}, auth.ErrLoginRequired
}

func (f *fakeAuth) Logout(_ context.Context, token string) error {
	if token == "boom" {
		return errors.New("disk full")
	}
	f.loggedOut = append(f.loggedOut, token)
	return nil
}
