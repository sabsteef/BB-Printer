package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lanbridge/internal/auth"
	"lanbridge/internal/hms"
)

const secretToken = "tk_SUPERSECRET"

type rig struct {
	svc  *Service
	srv  *recorder
	logs *bytes.Buffer
	dir  string
	now  *time.Time
}

// recorder is the fake ntfy server's request log; safe for the background sends of Notify.
type recorder struct {
	mu   sync.Mutex
	list []seen
}

func (r *recorder) all() []seen {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]seen(nil), r.list...)
}

func newRecordingServer(t *testing.T, status int) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.list = append(rec.list, seen{r.Method, r.URL.Path, r.Header.Clone(), string(b)})
		rec.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func newRig(t *testing.T, status int, opts ...func(*Options)) *rig {
	t.Helper()
	srv, rec := newRecordingServer(t, status)
	dir := t.TempDir()
	logs := &bytes.Buffer{}
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	o := Options{DataDir: dir, Log: slog.New(slog.NewTextHandler(logs, nil)), Now: func() time.Time { return clock }}
	for _, f := range opts {
		f(&o)
	}
	svc := NewService(o)
	in := Input{Server: srv.URL, Topic: "pb", Token: str(secretToken), DefaultPriority: 3, Events: DefaultEvents()}
	if _, err := svc.Put(in); err != nil {
		t.Fatal(err)
	}
	return &rig{svc: svc, srv: rec, logs: logs, dir: dir, now: &clock}
}

func TestShortReprintSendsASecondPrintFinished(t *testing.T) {
	r := newRig(t, 200)
	ev := Event{Kind: KindPrintFinished, Job: "benchy"}
	r.svc.Emit(context.Background(), ev)
	r.svc.Emit(context.Background(), ev)
	if n := len(r.srv.all()); n != 2 {
		t.Fatalf("hits = %d, want 2", n)
	}
}

func TestEmitDedupesSameEventForTenMinutes(t *testing.T) {
	r := newRig(t, 200)
	ev := Event{Kind: KindHMSError, Code: "0500_0300_0002_0001", Severity: hms.SeveritySerious}
	r.svc.Emit(context.Background(), ev)
	r.svc.Emit(context.Background(), ev)
	if n := len(r.srv.all()); n != 1 {
		t.Fatalf("hits = %d, want 1", n)
	}
	r.svc.Emit(context.Background(), Event{Kind: KindHMSError, Code: "other", Severity: hms.SeveritySerious})
	if n := len(r.srv.all()); n != 2 {
		t.Fatalf("a different job must send: hits = %d", n)
	}
	*r.now = r.now.Add(cooldown + time.Second)
	r.svc.Emit(context.Background(), ev)
	if n := len(r.srv.all()); n != 3 {
		t.Fatalf("after the cooldown the event must send again: hits = %d", n)
	}
}

func TestEmitFailedSendIsNotRetried(t *testing.T) {
	r := newRig(t, 500)
	ev := Event{Kind: KindHMSError, Code: "c", Severity: hms.SeveritySerious}
	r.svc.Emit(context.Background(), ev)
	r.svc.Emit(context.Background(), ev)
	if n := len(r.srv.all()); n != 1 {
		t.Fatalf("hits = %d, want 1 (no retries)", n)
	}
	if !strings.Contains(r.logs.String(), "ntfy send failed") {
		t.Fatalf("failure not logged: %s", r.logs)
	}
}

func TestEmitRespectsEventSwitchAndConfig(t *testing.T) {
	r := newRig(t, 200)
	r.svc.Emit(context.Background(), Event{Kind: KindPrintStarted, Job: "x"}) // off by default
	if len(r.srv.all()) != 0 {
		t.Fatal("disabled event was sent")
	}
	if err := r.svc.Delete(); err != nil {
		t.Fatal(err)
	}
	r.svc.Emit(context.Background(), Event{Kind: KindPrintFinished, Job: "x"})
	if len(r.srv.all()) != 0 {
		t.Fatal("unconfigured service sent")
	}
}

func TestEmitPriorities(t *testing.T) {
	r := newRig(t, 200)
	for _, ev := range []Event{
		{Kind: KindPrintFinished, Job: "a"},
		{Kind: KindPrintFailed, Job: "a"},
		{Kind: KindHMSError, Code: "0500_0300_0001_0001", Severity: hms.SeverityFatal},
		{Kind: KindHMSError, Code: "0500_0300_0002_0001", Severity: hms.SeveritySerious},
		{Kind: KindLockout, Subject: "u", LockedFor: 15 * time.Minute},
	} {
		r.svc.Emit(context.Background(), ev)
	}
	var got []string
	for _, h := range r.srv.all() {
		got = append(got, h.header.Get("Priority"))
	}
	if strings.Join(got, ",") != "3,4,5,4,5" {
		t.Fatalf("priorities = %v", got)
	}
}

func TestEmitTruncatesJobNameAndKeepsSecretsOut(t *testing.T) {
	r := newRig(t, 200)
	r.svc.Emit(context.Background(), Event{Kind: KindPrintFinished, Job: strings.Repeat("é", 200)})
	body := r.srv.all()[0].body
	if n := len([]rune(body)); n != maxJobRunes {
		t.Fatalf("job name has %d runes, want %d", n, maxJobRunes)
	}
	if strings.Contains(r.logs.String(), secretToken) {
		t.Fatal("token in logs")
	}
}

func TestSnapshotAttachedOnFinishOnlyWhenEnabledAndSmall(t *testing.T) {
	frame := []byte("JPEG")
	r := newRig(t, 200, func(o *Options) {
		o.Snapshot = func(context.Context) ([]byte, error) { return frame, nil }
	})
	cfg := r.svc.Get()
	in := Input{Server: cfg.Server, Topic: cfg.Topic, DefaultPriority: 3, Events: DefaultEvents()}

	r.svc.Emit(context.Background(), Event{Kind: KindPrintFinished, Job: "off"})
	if h := r.srv.all()[0]; h.method != "POST" {
		t.Fatalf("snapshot attached while disabled: %s", h.method)
	}

	in.AttachSnapshotOnFinish = true
	if _, err := r.svc.Put(in); err != nil {
		t.Fatal(err)
	}
	r.svc.Emit(context.Background(), Event{Kind: KindPrintFinished, Job: "on"})
	if h := r.srv.all()[1]; h.method != "PUT" || h.body != "JPEG" || h.header.Get("Filename") == "" {
		t.Fatalf("attachment request = %+v", h)
	}
	r.svc.Emit(context.Background(), Event{Kind: KindHMSError, Code: "c", Severity: hms.SeverityFatal})
	if h := r.srv.all()[2]; h.method != "POST" {
		t.Fatal("snapshot attached to a non-finish event")
	}

	r.svc.snapshot = func(context.Context) ([]byte, error) { return bytes.Repeat([]byte("x"), maxSnapshotBytes+1), nil }
	r.svc.Emit(context.Background(), Event{Kind: KindPrintFailed, Job: "big"})
	if h := r.srv.all()[3]; h.method != "POST" || len(h.body) > 100 {
		t.Fatal("oversized snapshot was attached")
	}

	r.svc.snapshot = func(context.Context) ([]byte, error) { return nil, errors.New("camera down") }
	r.svc.Emit(context.Background(), Event{Kind: KindPrintFailed, Job: "nocam"})
	if h := r.srv.all()[4]; h.method != "POST" {
		t.Fatal("message must still go out without a frame")
	}
}

func TestTestSendsRegardlessOfSwitchesAndReportsFailure(t *testing.T) {
	r := newRig(t, 200)
	if err := r.svc.Test(context.Background()); err != nil || len(r.srv.all()) != 1 {
		t.Fatalf("test: %v hits=%d", err, len(r.srv.all()))
	}
	bad := newRig(t, 403)
	var se *StatusError
	if err := bad.svc.Test(context.Background()); !errors.As(err, &se) {
		t.Fatalf("err = %v", err)
	}
	if err := NewService(Options{DataDir: t.TempDir()}).Test(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

func TestGetNeverReturnsTokenAndPutKeepsIt(t *testing.T) {
	r := newRig(t, 200)
	v := r.svc.Get()
	raw, _ := json.Marshal(v)
	if !v.TokenSet || strings.Contains(string(raw), secretToken) || strings.Contains(string(raw), `"token"`) {
		t.Fatalf("view leaks token: %s", raw)
	}
	in := Input{Server: v.Server, Topic: "pb2", DefaultPriority: 2, Events: v.Events}
	if _, err := r.svc.Put(in); err != nil {
		t.Fatal(err)
	}
	if r.svc.store.get().Token != secretToken {
		t.Fatal("omitted token must keep the stored one")
	}
	in.Token = str("")
	if view, _ := r.svc.Put(in); view.TokenSet {
		t.Fatal("empty token must clear it")
	}
	if strings.Contains(r.logs.String(), secretToken) {
		t.Fatal("token in logs")
	}
}

func TestSettingsFileIs0600AndPersists(t *testing.T) {
	r := newRig(t, 200)
	fi, err := os.Stat(filepath.Join(r.dir, fileName))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stat: %v %v", fi, err)
	}
	again := NewService(Options{DataDir: r.dir})
	if v := again.Get(); !v.Configured || !v.TokenSet {
		t.Fatalf("not persisted: %+v", v)
	}
	if err := r.svc.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, fileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file not removed")
	}
}

func TestCorruptSettingsFileDoesNotStopTheBridge(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":       "{not json",
		"public http":   `{"server":"http://8.8.8.8","topic":"pb","default_priority":3}`,
		"bad topic":     `{"server":"https://x.example","topic":"a b","default_priority":3}`,
		"unknown shape": `[1,2,3]`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		svc := NewService(Options{DataDir: dir})
		if v := svc.Get(); v.Configured {
			t.Errorf("%s: configured from a corrupt file", name)
		}
		matches, _ := filepath.Glob(filepath.Join(dir, fileName+".corrupt-*"))
		if len(matches) != 1 {
			t.Errorf("%s: corrupt file not set aside", name)
		}
		svc.Emit(context.Background(), Event{Kind: KindPrintFinished}) // must not panic
		if _, err := svc.Put(Input{Server: "https://ntfy.example.com", Topic: "pb", DefaultPriority: 3}); err != nil {
			t.Errorf("%s: cannot reconfigure: %v", name, err)
		}
	}
}

func TestUnconfiguredGetReportsDefaults(t *testing.T) {
	v := NewService(Options{DataDir: t.TempDir()}).Get()
	if v.Configured || v.TokenSet || v.DefaultPriority != DefaultPriority || !v.Events.PrintFinished || v.Events.PrintStarted {
		t.Fatalf("defaults = %+v", v)
	}
}

func TestNotifyMapsAuthEvents(t *testing.T) {
	r := newRig(t, 200)
	r.svc.Notify(context.Background(), auth.Event{Kind: auth.EventLoginFailed}) // ignored
	r.svc.Notify(context.Background(), auth.Event{Kind: auth.EventNewDevice, DeviceName: "iPhone", DeviceID: "d1"})
	r.svc.Notify(context.Background(), auth.Event{Kind: auth.EventLockout, User: "alex", LockedFor: 15 * time.Minute})
	deadline := time.Now().Add(3 * time.Second)
	for len(r.srv.all()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	got := r.srv.all()
	if len(got) != 2 {
		t.Fatalf("hits = %d, want 2", len(got))
	}
	for _, h := range got {
		if h.header.Get("Priority") < "4" || strings.Contains(h.body, "alex") {
			t.Errorf("security message wrong: prio=%s body=%q", h.header.Get("Priority"), h.body)
		}
	}
}

func TestConcurrentPutsKeepTheTokenRules(t *testing.T) {
	r := newRig(t, 200)
	v := r.svc.Get()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := Input{Server: v.Server, Topic: "pb", DefaultPriority: 1 + i%5, Events: v.Events}
			_, _ = r.svc.Put(in)
		}()
	}
	wg.Wait()
	if r.svc.store.get().Token != secretToken {
		t.Fatal("token lost in concurrent puts")
	}
}
