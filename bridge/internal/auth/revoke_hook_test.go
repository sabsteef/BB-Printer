package auth

import (
	"context"
	"testing"
)

func TestLogoutCallsOnRevokeAndDeviceActiveTracksRevocation(t *testing.T) {
	f := newFixture(t)
	var got []string
	f.svc.onRevoke = func(id string) { got = append(got, id) }
	cred, err := f.svc.Login(context.Background(), "owner", f.password, "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.svc.DeviceActive(cred.DeviceID); err != nil || !ok {
		t.Fatalf("active before logout: %v %v", ok, err)
	}
	if err := f.svc.Logout(context.Background(), cred.Token); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != cred.DeviceID {
		t.Fatalf("onRevoke calls %v", got)
	}
	if ok, err := f.svc.DeviceActive(cred.DeviceID); err != nil || ok {
		t.Fatalf("active after logout: %v %v", ok, err)
	}
	if ok, err := f.svc.DeviceActive("nope"); err != nil || ok {
		t.Fatalf("unknown device: %v %v", ok, err)
	}
	// An unknown token revokes nothing and must not fire the hook.
	_ = f.svc.Logout(context.Background(), "garbage")
	if len(got) != 1 {
		t.Fatalf("hook fired for unknown token: %v", got)
	}
}
