package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

const goodNew = "a-brand-new-passphrase"

func login(t *testing.T, f *fixture, name string) Credential {
	t.Helper()
	cred, err := f.svc.Login(context.Background(), "owner", f.password, name)
	if err != nil {
		t.Fatal(err)
	}
	return cred
}

func TestListDevicesMarksCurrentAndHidesRevoked(t *testing.T) {
	f := newFixture(t)
	a, b := login(t, f, "A"), login(t, f, "B")
	if err := f.svc.RevokeDevice(context.Background(), b.DeviceID); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.ListDevices(a.Token)
	if err != nil || len(list) != 1 || list[0].ID != a.DeviceID || !list[0].Current || list[0].Method != MethodPassword {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if _, err := f.svc.ListDevices("pbd_unknown"); !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("unknown token: %v", err)
	}
	if _, err := f.svc.ListDevices(b.Token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("revoked token: %v", err)
	}
}

func TestRevokeDeviceFiresHookEventAndIsIdempotent(t *testing.T) {
	f := newFixture(t)
	var hooked []string
	f.svc.onRevoke = func(id string) { hooked = append(hooked, id) }
	cred := login(t, f, "A")
	if err := f.svc.RevokeDevice(context.Background(), cred.DeviceID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RevokeDevice(context.Background(), cred.DeviceID); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if err := f.svc.RevokeDevice(context.Background(), "000000000000"); !errors.Is(err, ErrNoSuchDevice) {
		t.Fatalf("unknown id: %v", err)
	}
	if len(hooked) == 0 || hooked[0] != cred.DeviceID {
		t.Fatalf("hook = %v", hooked)
	}
	if _, err := f.svc.Authenticate(cred.Token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("revoked device still authenticates: %v", err)
	}
}

func TestChangePasswordHappyPathAndOldPasswordStops(t *testing.T) {
	f := newFixture(t)
	cur, other := login(t, f, "A"), login(t, f, "B")
	if err := f.svc.ChangePassword(context.Background(), cur.Token, f.password, goodNew, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(other.Token); err != nil {
		t.Fatalf("other device must stay without the flag: %v", err)
	}
	f.clk.add(2 * time.Minute)
	if _, err := f.svc.Login(context.Background(), "owner", f.password, "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password: %v", err)
	}
	if _, err := f.svc.Login(context.Background(), "owner", goodNew, "x"); err != nil {
		t.Fatalf("new password: %v", err)
	}
}

func TestChangePasswordRevokesOthersOnRequest(t *testing.T) {
	f := newFixture(t)
	cur, other := login(t, f, "A"), login(t, f, "B")
	if err := f.svc.ChangePassword(context.Background(), cur.Token, f.password, goodNew, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(other.Token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("other device: %v", err)
	}
	if _, err := f.svc.Authenticate(cur.Token); err != nil {
		t.Fatalf("own device must stay: %v", err)
	}
}

func TestChangePasswordRejectsWeakAndWrong(t *testing.T) {
	f := newFixture(t)
	cur := login(t, f, "A")
	ctx := context.Background()
	cases := map[string]string{"short": "short", "same": f.password, "name": "owner"}
	for name, next := range cases {
		var weak *WeakPasswordError
		if err := f.svc.ChangePassword(ctx, cur.Token, f.password, next, false); !errors.As(err, &weak) {
			t.Errorf("%s: err = %v, want WeakPasswordError", name, err)
		}
	}
	var weak *WeakPasswordError
	long := make([]byte, 129)
	for i := range long {
		long[i] = 'x'
	}
	if err := f.svc.ChangePassword(ctx, cur.Token, f.password, string(long), false); !errors.As(err, &weak) || weak.Reason != "too_long" {
		t.Errorf("too long: %v", err)
	}
	f.clk.add(2 * time.Minute)
	if err := f.svc.ChangePassword(ctx, cur.Token, "wrong-current-password", goodNew, false); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong current: %v", err)
	}
	if err := f.svc.ChangePassword(ctx, "pbd_nope", f.password, goodNew, false); !errors.Is(err, ErrLoginRequired) {
		t.Errorf("bad token: %v", err)
	}
}

func TestChangePasswordLocksAfterRepeatedWrongCurrent(t *testing.T) {
	f := newFixture(t)
	cur := login(t, f, "A")
	ctx := context.Background()
	var last error
	for i := 0; i < lockAfterFailures; i++ {
		f.clk.add(time.Minute) // stay below the per-client login rate limit
		last = f.svc.ChangePassword(ctx, cur.Token, "wrong-current-password", goodNew, false)
	}
	var locked *LockedError
	if !errors.As(last, &locked) {
		t.Fatalf("want lock after %d failures, got %v", lockAfterFailures, last)
	}
	f.clk.add(time.Minute)
	if err := f.svc.ChangePassword(ctx, cur.Token, f.password, goodNew, false); !errors.As(err, &locked) {
		t.Fatalf("correct password must not bypass the lock: %v", err)
	}
}

func TestChangePasswordRateLimitedAndSSORefused(t *testing.T) {
	f := newFixture(t)
	cur := login(t, f, "A")
	var err error
	for i := 0; i < loginLimit+1; i++ {
		err = f.svc.ChangePassword(context.Background(), cur.Token, f.password, "short", false)
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("want rate limit, got %v", err)
	}
	sso, token, err := f.svc.devices.Issue("sso phone", MethodSSO, "someone@example.org")
	if err != nil || sso.ID == "" {
		t.Fatal(err)
	}
	f.clk.add(2 * time.Minute)
	if err := f.svc.ChangePassword(context.Background(), token, "x", goodNew, false); !errors.Is(err, ErrNotLocalAccount) {
		t.Fatalf("sso device: %v", err)
	}
}
