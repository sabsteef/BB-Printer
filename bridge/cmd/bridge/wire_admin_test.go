package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"lanbridge/internal/admin"
	"lanbridge/internal/auth"
	"lanbridge/internal/config"
	"lanbridge/internal/printer"
)

func TestAdminServerIsOffUnlessConfigured(t *testing.T) {
	srv, err := adminServer(context.Background(), config.Config{DataDir: t.TempDir()}, "t", deps{}, nil, func() {})
	if srv != nil || err != nil {
		t.Fatalf("%v, %v", srv, err)
	}
}

func TestAdminServerAndReset(t *testing.T) {
	dir := t.TempDir()
	store, err := admin.OpenStore(adminDir(dir))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := auth.New(dir, auth.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d := deps{auth: svc, store: printer.NewStore(), log: slog.New(slog.DiscardHandler)}
	srv, err := adminServer(context.Background(), config.Config{DataDir: dir, AdminListen: ":8443"}, "t", d, store, func() {})
	if err != nil || srv == nil || len(srv.TLSConfig.Certificates) != 1 {
		t.Fatalf("%v, %v", srv, err)
	}
	gate, err := auth.New(adminDir(dir), auth.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := gate.AddUser(context.Background(), "admin", "a-long-admin-passphrase"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runAdminCommand(dir, []string{"admin", "reset"}, &out); err != nil || len(gate.UserNames()) != 0 {
		t.Fatalf("reset: %v", err)
	}
	if err := runAdminCommand(dir, []string{"admin"}, &out); err == nil {
		t.Fatal("bad usage accepted")
	}
	if len(svc.UserNames()) != 0 {
		t.Fatal("admin password ended up in the app accounts")
	}
}

func TestRotateTokenReplacesTheStoredToken(t *testing.T) {
	dir := t.TempDir()
	first, _, err := config.Token(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.RotateToken(dir); err != nil {
		t.Fatal(err)
	}
	second, created, err := config.Token(dir, "")
	if err != nil || created || second == first || len(second) != 64 {
		t.Fatalf("created %v, same %v, %v", created, second == first, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "token")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
}

func TestAdminFaultsDoNotStopTheBridge(t *testing.T) {
	dir, log := t.TempDir(), slog.New(slog.DiscardHandler)
	if err := os.MkdirAll(adminDir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"users.json", "settings.json"} {
		if err := os.WriteFile(filepath.Join(adminDir(dir), name), []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	off := config.Config{DataDir: dir, PrintStart: true}
	if _, got := loadAdminSettings(off, log); !got.PrintStart {
		t.Fatal("stored switches counted while the page is off")
	}
	on := off
	on.AdminListen = "127.0.0.1:0"
	store, got := loadAdminSettings(on, log)
	if store == nil || got.PrintStart {
		t.Fatalf("corrupt settings: %+v", got)
	}
	startAdmin(context.Background(), got, "t", deps{store: printer.NewStore(), log: log}, store, func() {})()
}
