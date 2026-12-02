package auth

import (
	"context"
	"errors"
	"testing"
)

func TestCheckPasswordRegistersNothing(t *testing.T) {
	f := newFixture(t)
	if name, err := f.svc.CheckPassword(context.Background(), "Owner", f.password); err != nil || name != "owner" {
		t.Fatalf("%q, %v", name, err)
	}
	if _, err := f.svc.CheckPassword(context.Background(), "owner", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if list, err := f.svc.ActiveDevices(); err != nil || len(list) != 0 {
		t.Fatalf("devices = %v, %v", list, err)
	}
}

func TestAdminAccountManagement(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	var weak *WeakPasswordError
	if err := f.svc.AddUser(ctx, "second", "short"); !errors.As(err, &weak) {
		t.Fatalf("short password: %v", err)
	}
	if err := f.svc.AddUser(ctx, "second", ""); !errors.As(err, &weak) {
		t.Fatalf("empty password: %v", err)
	}
	if err := f.svc.AddUser(ctx, " Second ", goodNew); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.AddUser(ctx, "second", goodNew); !errors.Is(err, ErrUserExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if names := f.svc.UserNames(); len(names) != 2 || names[1] != "second" {
		t.Fatalf("names = %v", names)
	}
	if err := f.svc.SetUserPassword(ctx, "nobody", goodNew, false); !errors.Is(err, ErrNoSuchUser) {
		t.Fatalf("unknown account: %v", err)
	}
	cred := login(t, f, "A")
	if err := f.svc.SetUserPassword(ctx, "owner", goodNew, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(cred.Token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("device kept: %v", err)
	}
	if _, err := f.svc.CheckPassword(ctx, "owner", goodNew); err != nil {
		t.Fatalf("new password: %v", err)
	}
}
