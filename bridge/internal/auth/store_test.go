package auth

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStoreLockIsExclusive(t *testing.T) {
	dir := t.TempDir()
	unlock, err := lockStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan struct{})
	go func() {
		u2, err := lockStore(dir)
		if err != nil {
			t.Error(err)
			return
		}
		close(acquired)
		u2()
	}()
	select {
	case <-acquired:
		t.Fatal("second holder got the lock while the first still had it")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("lock not handed over after release")
	}
}

// Server and CLI are separate Devices handles on one data dir. Interleaved issues and revocations
// must all survive.
func TestServerAndCLIWritesNeverLoseUpdates(t *testing.T) {
	clk := newClock()
	dir := t.TempDir()
	server, err := OpenDevices(dir, clk.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := OpenDevices(dir, clk.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	const n = 20
	ids := make(chan string, n)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range n {
			dev, _, err := server.Issue("phone", MethodPassword, "owner")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- dev.ID
		}
		close(ids)
	}()
	go func() {
		defer wg.Done()
		for id := range ids {
			if _, err := cli.Revoke(id); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()

	fresh, err := OpenDevices(dir, clk.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := fresh.List()
	if len(list) != n {
		t.Fatalf("%d devices on disk, want %d: an issue was lost", len(list), n)
	}
	for _, d := range list {
		if d.Revoked == nil {
			t.Fatalf("device %s lost its revocation", d.ID)
		}
	}
}

// A last_seen flush from the server must not overwrite a revocation the CLI wrote meanwhile.
func TestLastSeenFlushDoesNotUndoRevocation(t *testing.T) {
	clk := newClock()
	dir := t.TempDir()
	server, _ := OpenDevices(dir, clk.now, nil)
	cli, _ := OpenDevices(dir, clk.now, nil)
	dev, token, err := server.Issue("phone", MethodPassword, "owner")
	if err != nil {
		t.Fatal(err)
	}
	other, otherTok, _ := server.Issue("tablet", MethodPassword, "owner")
	if _, err := cli.Revoke(dev.ID); err != nil {
		t.Fatal(err)
	}
	clk.add(lastSeenFlushEvery + time.Minute)
	// The server still holds the old stamp in memory; the next touch must see the revocation.
	if _, err := server.Authenticate(token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("revoked device: %v", err)
	}
	if _, err := server.Authenticate(otherTok); err != nil {
		t.Fatal(err)
	}
	fresh, _ := OpenDevices(dir, clk.now, nil)
	list, _ := fresh.List()
	for _, d := range list {
		if d.ID == dev.ID && d.Revoked == nil {
			t.Fatal("flush undid the revocation")
		}
		if d.ID == other.ID && d.Revoked != nil {
			t.Fatal("wrong device revoked")
		}
	}
}

func TestUnreadableDeviceStoreFailsClosed(t *testing.T) {
	clk := newClock()
	var logs bytes.Buffer
	dir := t.TempDir()
	d, err := OpenDevices(dir, clk.now, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := d.Issue("phone", MethodPassword, "owner")
	if _, err := d.Authenticate(token); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, devicesFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func(string) (Device, error){"authenticate": d.Authenticate, "lookup": d.Lookup} {
		if _, err := call(token); !errors.Is(err, ErrStoreUnavailable) {
			t.Fatalf("%s with a corrupt store must fail closed, got %v", name, err)
		}
	}
	if !bytes.Contains(logs.Bytes(), []byte("level=ERROR")) {
		t.Fatalf("must log at ERROR: %s", logs.String())
	}

	// Recovery: once the file is readable again the (still valid) credential works.
	if err := os.WriteFile(path, mustReadBackup(t, dir, d), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Authenticate(token); err != nil {
		t.Fatalf("after repair: %v", err)
	}
}

// mustReadBackup rebuilds a valid devices.json holding the one device d knows about.
func mustReadBackup(t *testing.T, dir string, d *Devices) []byte {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, devicesFile))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestServiceLogoutReportsUnavailableStore(t *testing.T) {
	f := newFixture(t)
	cred, err := f.svc.Login(t.Context(), "owner", f.password, "x")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, devicesFile), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Logout(t.Context(), cred.Token); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("logout must not pretend to revoke: %v", err)
	}
}

func TestConcurrentUserAddsFromTwoProcessesAllSurvive(t *testing.T) {
	clk := newClock()
	dir := t.TempDir()
	a, _ := openUsers(dir, testIter, clk.now)
	b, _ := openUsers(dir, testIter, clk.now)
	var wg sync.WaitGroup
	for i, u := range []*Users{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 5 {
				if _, err := u.Add(string(rune('a'+i)) + "user" + string(rune('0'+j))); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	fresh, _ := openUsers(dir, testIter, clk.now)
	if got := fresh.Count(); got != 10 {
		t.Fatalf("%d users on disk, want 10", got)
	}
}
