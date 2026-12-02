package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *recorder) Notify(_ context.Context, e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) kinds() []EventKind {
	r.mu.Lock()
	defer r.mu.Unlock()
	var k []EventKind
	for _, e := range r.events {
		k = append(k, e.Kind)
	}
	return k
}

type fixture struct {
	svc      *Service
	clk      *fakeClock
	notes    *recorder
	logs     *bytes.Buffer
	password string
	dir      string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := newClock()
	f := &fixture{clk: clk, notes: &recorder{}, logs: &bytes.Buffer{}}
	f.dir = t.TempDir()
	svc, err := New(f.dir, Options{
		Now: clk.now, Notifier: f.notes, iterations: testIter,
		Log: slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	if f.password, err = svc.users.Add("owner"); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLoginIssuesDeviceCredential(t *testing.T) {
	f := newFixture(t)
	cred, err := f.svc.Login(context.Background(), " Owner ", f.password, "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := f.svc.Authenticate(cred.Token)
	if err != nil || dev.ID != cred.DeviceID || dev.User != "owner" || dev.Method != MethodPassword || dev.Name != "iPhone" {
		t.Fatalf("authenticate: %+v %v", dev, err)
	}
	if got := f.notes.kinds(); len(got) != 1 || got[0] != EventNewDevice {
		t.Fatalf("notifier events %v", got)
	}
	if err := f.svc.Logout(context.Background(), cred.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(cred.Token); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("after logout: %v", err)
	}
	if err := f.svc.Logout(context.Background(), cred.Token); err != nil {
		t.Fatalf("logout must be idempotent: %v", err)
	}
	if err := f.svc.Logout(context.Background(), "garbage"); err != nil {
		t.Fatalf("logout of unknown token: %v", err)
	}
}

func TestLoginMethods(t *testing.T) {
	dir := t.TempDir()
	svc, err := New(dir, Options{iterations: testIter})
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.LoginMethods(); len(got) != 0 {
		t.Fatalf("no users, no sso: %v", got)
	}
	svc.users.Add("owner")
	if got := svc.LoginMethods(); len(got) != 1 || got[0] != "password" {
		t.Fatalf("methods %v", got)
	}
}

func TestLoginFailuresLockoutAndRecovery(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// Keep the global limiter out of the way for this test.
	f.svc.loginWin = newKeyedWindow(1000, time.Minute, f.clk.now)

	for i := range 4 {
		if _, err := f.svc.Login(ctx, "owner", "wrong", "x"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	var locked *LockedError
	if _, err := f.svc.Login(ctx, "owner", "wrong", "x"); !errors.As(err, &locked) || locked.RetryAfter != 15*time.Minute {
		t.Fatalf("5th failure: %v", err)
	}
	// While locked, even the right password is refused and nothing is hashed or issued.
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); !errors.As(err, &locked) {
		t.Fatalf("locked login: %v", err)
	}
	f.clk.add(15*time.Minute + time.Second)
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); err != nil {
		t.Fatalf("login after lock expiry: %v", err)
	}
	if got := f.notes.kinds(); len(got) != 2 || got[0] != EventLockout || got[1] != EventNewDevice {
		t.Fatalf("only lockouts and new devices notify: %v", got)
	}
	// A new lock after a success starts at the base duration again.
	for range 4 {
		f.svc.Login(ctx, "owner", "wrong", "x")
	}
	if _, err := f.svc.Login(ctx, "owner", "wrong", "x"); !errors.As(err, &locked) || locked.RetryAfter != 15*time.Minute {
		t.Fatalf("second lock after success: %v", err)
	}
}

func TestUnknownUserIsIndistinguishableAndLocksLikeARealOne(t *testing.T) {
	f := newFixture(t)
	f.svc.loginWin = newKeyedWindow(1000, time.Minute, f.clk.now)
	ctx := context.Background()
	for i := range 4 {
		if _, err := f.svc.Login(ctx, "ghost", "whatever", "x"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	var locked *LockedError
	if _, err := f.svc.Login(ctx, "ghost", "whatever", "x"); !errors.As(err, &locked) {
		t.Fatalf("unknown user must lock the same way: %v", err)
	}
	if strings.Contains(f.logs.String(), "ghost") {
		t.Fatal("attacker supplied names must not reach the logs")
	}
}

func TestGlobalLoginRateLimit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := range 5 {
		// distinct names so the per-user lockout stays out of the picture
		f.svc.Login(ctx, "user"+string(rune('a'+i)), "x", "x")
	}
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("sixth attempt in a minute: %v", err)
	}
	f.clk.add(time.Minute)
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

func TestLoginLimiterIsPerClient(t *testing.T) {
	f := newFixture(t)
	attacker := WithClientKey(context.Background(), "203.0.113.9")
	owner := WithClientKey(context.Background(), "198.51.100.7")
	for i := range 5 {
		f.svc.Login(attacker, "user"+string(rune('a'+i)), "x", "x")
	}
	if _, err := f.svc.Login(attacker, "owner", "x", "x"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("attacker must be limited: %v", err)
	}
	if _, err := f.svc.Login(owner, "owner", f.password, "x"); err != nil {
		t.Fatalf("one client must not use up another's budget: %v", err)
	}
}

func TestPasswdResetClearsRunningServersLock(t *testing.T) {
	f := newFixture(t)
	f.svc.loginWin = newKeyedWindow(1000, time.Minute, f.clk.now)
	ctx := context.Background()
	var locked *LockedError
	for range 5 {
		f.svc.Login(ctx, "owner", "wrong", "x")
	}
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); !errors.As(err, &locked) {
		t.Fatalf("must be locked: %v", err)
	}
	// The CLI is a second process with its own Users handle on the same data dir.
	cli, err := openUsers(f.dir, testIter, f.clk.now)
	if err != nil {
		t.Fatal(err)
	}
	f.clk.add(time.Second) // make the file stamp differ even on coarse timestamps
	newPassword, err := cli.ResetPassword("owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Login(ctx, "owner", newPassword, "x"); err != nil {
		t.Fatalf("reset must clear the lock and accept the new password: %v", err)
	}
}

func TestLoginRejectsOversizedPasswordWithoutPanicking(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Login(context.Background(), "owner", strings.Repeat("a", 10_000), "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("oversized password: %v", err)
	}
}

func TestLoginHonoursContextWhileWaitingForHashSlot(t *testing.T) {
	f := newFixture(t)
	f.svc.hashSem <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.svc.Login(ctx, "owner", f.password, "x"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestSecretsNeverReachLogsOrNotifications(t *testing.T) {
	f := newFixture(t)
	f.svc.loginWin = newKeyedWindow(1000, time.Minute, f.clk.now)
	ctx := context.Background()
	bad := "Sup3rSecretWrongPassword"
	for range 5 {
		f.svc.Login(ctx, "owner", bad, "phone")
	}
	f.clk.add(time.Hour)
	cred, err := f.svc.Login(ctx, "owner", f.password, "phone")
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Logout(ctx, cred.Token)

	all := f.logs.String()
	for _, e := range f.notes.events {
		all += string(e.Kind) + e.User + e.Method + e.DeviceName + e.DeviceID + e.Reason
	}
	for _, secret := range []string{bad, f.password, cred.Token, strings.TrimPrefix(cred.Token, "pbd_"), "pbkdf2"} {
		if strings.Contains(all, secret) {
			t.Fatalf("secret %q leaked into logs or events", secret)
		}
	}
}

func TestEventsReachNotifierSelectively(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.svc.emit(ctx, Event{Kind: EventLoginFailed})
	f.svc.emit(ctx, Event{Kind: EventSSODenied})
	f.svc.emit(ctx, Event{Kind: EventDeviceRevoked})
	if len(f.notes.kinds()) != 0 {
		t.Fatalf("unexpected notifications: %v", f.notes.kinds())
	}
	f.svc.emit(ctx, Event{Kind: EventLockout, LockedFor: time.Minute})
	f.svc.emit(ctx, Event{Kind: EventNewDevice})
	if got := f.notes.kinds(); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	// nil notifier is fine
	svc, _ := New(t.TempDir(), Options{iterations: testIter})
	svc.emit(ctx, Event{Kind: EventLockout})
}
