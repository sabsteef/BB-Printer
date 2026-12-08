package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"bbprinter/internal/api"
	"bbprinter/internal/apns"
	"bbprinter/internal/auth"
	"bbprinter/internal/config"
	"bbprinter/internal/liveactivity"
	"bbprinter/internal/printer"
)

func testP8(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestWireNotifyIsOffWithoutTokenStore(t *testing.T) {
	got, err := wireNotify(context.Background(), config.Config{DataDir: t.TempDir()}, deps{store: printer.NewStore()})
	if err != nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestWireNotifyBackendStoresSettingsAndTokens(t *testing.T) {
	dir := t.TempDir()
	tokens, err := liveactivity.OpenStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc, err := wireNotify(ctx, config.Config{DataDir: dir}, deps{store: printer.NewStore(), tokens: tokens, log: slog.New(slog.DiscardHandler)})
	if err != nil || svc == nil || !svc.Enabled() {
		t.Fatalf("wire: %v %v", svc, err)
	}
	if _, ok := svc.APNs(); ok {
		t.Fatal("fresh backend must be unconfigured")
	}
	s := apns.Settings{KeyID: "ABC123DEFG", TeamID: "TEAM123456", BundleID: "com.example.app", Environment: "sandbox", P8: testP8(t)}
	if err := svc.ConfigureAPNs(s); err != nil {
		t.Fatal(err)
	}
	if got, ok := svc.APNs(); !ok || got.P8 != "" || got.KeyID != s.KeyID {
		t.Fatalf("APNs() = %+v %v", got, ok)
	}
	tok := strings.Repeat("a", 64)
	if err := svc.PutToken("dev1", "start", "", tok); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		if err := svc.PutToken("dev1", "update", id, tok); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.PutToken("dev1", "update", "a5", tok); !errors.Is(err, api.ErrTokenLimit) {
		t.Fatalf("limit: %v", err)
	}
	if err := svc.DeleteToken("dev1", "a1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearAPNs(); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.APNs(); ok {
		t.Fatal("clear failed")
	}
}

func TestRevokingDeviceDeletesItsLiveActivityTokens(t *testing.T) {
	dir := t.TempDir()
	tokens, err := liveactivity.OpenStore(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := auth.New(dir, auth.Options{OnRevoke: dropTokensOnRevoke(tokens, slog.New(slog.DiscardHandler))})
	if err != nil {
		t.Fatal(err)
	}
	users, err := auth.OpenUsers(dir)
	if err != nil {
		t.Fatal(err)
	}
	password, err := users.Add("owner")
	if err != nil {
		t.Fatal(err)
	}
	cred, err := svc.Login(context.Background(), "owner", password, "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Login(context.Background(), "owner", password, "iPad")
	if err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("b", 64)
	_ = tokens.SetStart(cred.DeviceID, tok)
	_ = tokens.SetUpdate(cred.DeviceID, "act", tok)
	_ = tokens.SetStart(other.DeviceID, tok)

	if err := svc.Logout(context.Background(), cred.Token); err != nil {
		t.Fatal(err)
	}
	ids := tokens.DeviceIDs()
	if len(ids) != 1 || ids[0] != other.DeviceID {
		t.Fatalf("tokens after revoke: %v", ids)
	}
}
