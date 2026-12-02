package apns

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type seen struct {
	proto   int
	path    string
	header  http.Header
	payload string
}

// fakeAPNs is an HTTP/2 TLS server answering with scripted statuses.
type fakeAPNs struct {
	srv    *httptest.Server
	mu     sync.Mutex
	reqs   []seen
	script []int // status per request; the last repeats
	reason string
}

func newFakeAPNs(t *testing.T, script ...int) *fakeAPNs {
	t.Helper()
	f := &fakeAPNs{script: script}
	f.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, seen{proto: r.ProtoMajor, path: r.URL.Path, header: r.Header.Clone(), payload: string(body)})
		n := min(len(f.reqs), len(f.script)) - 1
		status, reason := f.script[n], f.reason
		f.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"reason": reason})
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	f.srv.EnableHTTP2 = true
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPNs) requests() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seen(nil), f.reqs...)
}

func (f *fakeAPNs) client(t *testing.T, s Settings, now func() time.Time) *Client {
	t.Helper()
	c, err := NewClient(s, Options{HTTPClient: f.srv.Client(), BaseURL: f.srv.URL, Now: now,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func verifyJWT(t *testing.T, jwt string, pub *ecdsa.PublicKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(strings.TrimPrefix(jwt, "bearer "), ".")
	if len(parts) != 3 {
		t.Fatalf("jwt parts: %d", len(parts))
	}
	dec := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if err := json.Unmarshal(dec(parts[0]), &header); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(dec(parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	sig := dec(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature length %d, want 64 (raw r||s)", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("jwt signature does not verify")
	}
	return header, claims
}

func TestSendSetsHeadersJWTAndPayload(t *testing.T) {
	f := newFakeAPNs(t, 200)
	s, key := testSettings(t)
	now := time.Unix(1_800_000_000, 0)
	c := f.client(t, s, func() time.Time { return now })

	payload := `{"aps":{"event":"update"}}`
	err := c.Send(context.Background(), Push{Token: "ab12", Payload: []byte(payload), Priority: 10, Expiration: 1_800_003_600})
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests: %d", len(reqs))
	}
	r := reqs[0]
	if r.proto != 2 {
		t.Fatalf("protocol HTTP/%d, want 2", r.proto)
	}
	if r.path != "/3/device/ab12" || r.payload != payload {
		t.Fatalf("path %q payload %q", r.path, r.payload)
	}
	want := map[string]string{
		"Apns-Push-Type":  "liveactivity",
		"Apns-Topic":      "com.example.printbridge.push-type.liveactivity",
		"Apns-Priority":   "10",
		"Apns-Expiration": "1800003600",
		"Content-Type":    "application/json",
	}
	for k, v := range want {
		if got := r.header.Get(k); got != v {
			t.Errorf("header %s = %q, want %q", k, got, v)
		}
	}
	header, claims := verifyJWT(t, r.header.Get("Authorization"), &key.PublicKey)
	if header["alg"] != "ES256" || header["kid"] != "ABC123DEFG" {
		t.Fatalf("jwt header %v", header)
	}
	if claims["iss"] != "TEAM123456" || int64(claims["iat"].(float64)) != now.Unix() {
		t.Fatalf("jwt claims %v", claims)
	}
}

func TestJWTIsCachedForFiftyMinutes(t *testing.T) {
	f := newFakeAPNs(t, 200)
	s, _ := testSettings(t)
	now := time.Unix(1_800_000_000, 0)
	c := f.client(t, s, func() time.Time { return now })
	send := func() {
		if err := c.Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5}); err != nil {
			t.Fatal(err)
		}
	}
	send()
	now = now.Add(49 * time.Minute)
	send()
	now = now.Add(2 * time.Minute)
	send()
	reqs := f.requests()
	a, b, c3 := reqs[0].header.Get("Authorization"), reqs[1].header.Get("Authorization"), reqs[2].header.Get("Authorization")
	if a != b {
		t.Fatal("token not reused within 50 minutes")
	}
	if a == c3 {
		t.Fatal("token not refreshed after 50 minutes")
	}
}

func TestRejectionsAndTokenInvalidation(t *testing.T) {
	cases := []struct {
		status  int
		reason  string
		invalid bool
	}{
		{410, "Unregistered", true},
		{400, "BadDeviceToken", true},
		{400, "Unregistered", true},
		{400, "PayloadEmpty", false},
		{403, "InvalidProviderToken", false},
	}
	for _, tc := range cases {
		f := newFakeAPNs(t, tc.status)
		f.reason = tc.reason
		s, _ := testSettings(t)
		err := f.client(t, s, time.Now).Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5})
		var rej *Error
		if !errors.As(err, &rej) || rej.Status != tc.status || rej.Reason != tc.reason {
			t.Fatalf("%d %s: err %v", tc.status, tc.reason, err)
		}
		if IsInvalidToken(err) != tc.invalid {
			t.Errorf("%d %s: IsInvalidToken = %v", tc.status, tc.reason, !tc.invalid)
		}
		if n := len(f.requests()); n != 1 {
			t.Errorf("%d %s: %d requests, non-retryable must not retry", tc.status, tc.reason, n)
		}
	}
	if IsInvalidToken(errors.New("boom")) || IsInvalidToken(nil) {
		t.Fatal("non-APNs errors are not token errors")
	}
}

func TestBackoffIsBounded(t *testing.T) {
	f := newFakeAPNs(t, 429, 503, 200)
	s, _ := testSettings(t)
	var sleeps atomic.Int32
	c, err := NewClient(s, Options{HTTPClient: f.srv.Client(), BaseURL: f.srv.URL,
		Sleep: func(context.Context, time.Duration) error { sleeps.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.requests()); n != 3 || sleeps.Load() != 2 {
		t.Fatalf("requests %d sleeps %d, want 3 and 2", n, sleeps.Load())
	}

	always := newFakeAPNs(t, 500)
	always.reason = "InternalServerError"
	c2, _ := NewClient(s, Options{HTTPClient: always.srv.Client(), BaseURL: always.srv.URL,
		Sleep: func(context.Context, time.Duration) error { return nil }})
	err = c2.Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5})
	var rej *Error
	if !errors.As(err, &rej) || rej.Status != 500 || len(always.requests()) != maxAttempts {
		t.Fatalf("err %v after %d requests, want 500 after %d", err, len(always.requests()), maxAttempts)
	}
}

func TestSleepAbortStopsRetries(t *testing.T) {
	f := newFakeAPNs(t, 503)
	s, _ := testSettings(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := f.client(t, s, time.Now).Send(ctx, Push{Token: "ab", Payload: []byte("{}"), Priority: 5})
	if err == nil {
		t.Fatal("expected an error with a cancelled context")
	}
}

func TestExpiredProviderTokenRefreshesOnce(t *testing.T) {
	f := newFakeAPNs(t, 403, 200)
	f.reason = "ExpiredProviderToken"
	s, _ := testSettings(t)
	now := time.Unix(1_800_000_000, 0)
	c := f.client(t, s, func() time.Time { now = now.Add(time.Second); return now })
	if err := c.Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 || reqs[0].header.Get("Authorization") == reqs[1].header.Get("Authorization") {
		t.Fatalf("expected a retry with a fresh token, got %d requests", len(reqs))
	}
}

func TestTransportErrorDoesNotLeakDeviceToken(t *testing.T) {
	s, _ := testSettings(t)
	c, err := NewClient(s, Options{BaseURL: "https://127.0.0.1:1", Sleep: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Send(context.Background(), Push{Token: "deadbeefdevicetoken", Payload: []byte("{}"), Priority: 5})
	if err == nil || strings.Contains(err.Error(), "deadbeefdevicetoken") {
		t.Fatalf("error must exist and hide the device token: %v", err)
	}
}

func TestNewClientRejectsInvalidSettings(t *testing.T) {
	if _, err := NewClient(Settings{}, Options{}); err == nil {
		t.Fatal("empty settings accepted")
	}
}

func TestTooManyProviderTokenUpdatesIsNotRetried(t *testing.T) {
	f := newFakeAPNs(t, 429)
	f.reason = "TooManyProviderTokenUpdates"
	s, _ := testSettings(t)
	err := f.client(t, s, time.Now).Send(context.Background(), Push{Token: "ab", Payload: []byte("{}"), Priority: 5})
	var rej *Error
	if !errors.As(err, &rej) || rej.Reason != "TooManyProviderTokenUpdates" || len(f.requests()) != 1 {
		t.Fatalf("err %v after %d requests", err, len(f.requests()))
	}
}
