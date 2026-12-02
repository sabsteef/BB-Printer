package apns

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

const (
	requestTimeout = 10 * time.Second
	maxAttempts    = 3
	baseBackoff    = 500 * time.Millisecond
	maxErrBody     = 4 << 10
)

// Push is one Live Activity push. Payload is the complete JSON body ("aps" object included).
type Push struct {
	Token      string
	Payload    []byte
	Priority   int   // 5 routine, 10 immediate
	Expiration int64 // unix seconds; 0 = deliver once, do not store
}

// Error is a rejection by APNs.
type Error struct {
	Status int
	Reason string
}

func (e *Error) Error() string { return fmt.Sprintf("apns: status %d: %s", e.Status, e.Reason) }

// IsInvalidToken reports an error after which the device token must be dropped.
func IsInvalidToken(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Status == http.StatusGone || e.Reason == "BadDeviceToken" || e.Reason == "Unregistered"
}

// Sender is what the tracker needs from a client; tests replace it.
type Sender interface {
	Send(ctx context.Context, p Push) error
}

// Options tune a Client. The zero value is production behaviour.
type Options struct {
	// HTTPClient overrides the transport (tests). Production uses an HTTP/2 TLS 1.2+ client.
	HTTPClient *http.Client
	// BaseURL overrides the APNs host (tests).
	BaseURL string
	Now     func() time.Time
	// Log receives provider events such as a corrupt settings file; nil discards.
	Log *slog.Logger
	// Sleep waits between retries; it must return early when ctx ends (tests).
	Sleep func(ctx context.Context, d time.Duration) error
}

// Client sends pushes for one set of credentials.
type Client struct {
	topic string
	base  string
	http  *http.Client
	sign  *signer
	sleep func(context.Context, time.Duration) error
}

// NewClient validates s and builds a client.
func NewClient(s Settings, o Options) (*Client, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	key, err := ParseP8(s.P8)
	if err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{
			Timeout: requestTimeout,
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			},
		}
	}
	if o.BaseURL == "" {
		o.BaseURL = s.Host()
	}
	if o.Sleep == nil {
		o.Sleep = sleepCtx
	}
	return &Client{
		topic: s.Topic(), base: o.BaseURL, http: o.HTTPClient, sleep: o.Sleep,
		sign: &signer{key: key, keyID: s.KeyID, teamID: s.TeamID, now: o.Now},
	}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Send delivers p. 429 and 5xx are retried with bounded exponential backoff; an expired provider
// token is refreshed once. Any other rejection is returned as *Error at once.
func (c *Client) Send(ctx context.Context, p Push) error {
	refreshed := false
	var last error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := c.sleep(ctx, baseBackoff<<(attempt-1)); err != nil {
				return err
			}
		}
		err := c.once(ctx, p)
		var rej *Error
		switch {
		case err == nil:
			return nil
		case errors.As(err, &rej) && rej.Reason == "ExpiredProviderToken" && !refreshed:
			refreshed = true
			c.sign.invalidate()
			attempt--
			continue
		case errors.As(err, &rej) && rej.Reason == "TooManyProviderTokenUpdates":
			// Retrying only extends the throttle; the next push tries again.
			return err
		case errors.As(err, &rej) && (rej.Status == http.StatusTooManyRequests || rej.Status >= 500):
			last = err
		case errors.As(err, &rej):
			return err
		default: // transport error: retry within the bound
			last = err
		}
	}
	return last
}

func (c *Client) once(ctx context.Context, p Push) error {
	jwt, err := c.sign.get()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/3/device/"+p.Token, bytes.NewReader(p.Payload))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "bearer "+jwt)
	req.Header.Set("apns-push-type", "liveactivity")
	req.Header.Set("apns-topic", c.topic)
	req.Header.Set("apns-priority", strconv.Itoa(p.Priority))
	req.Header.Set("apns-expiration", strconv.FormatInt(p.Expiration, 10))
	req.Header.Set("content-type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error repeats the URL, which holds the device token; report only the cause.
		return fmt.Errorf("apns request failed: %w", errors.Unwrap(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrBody))
		return nil
	}
	var body struct {
		Reason string `json:"reason"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBody))
	_ = json.Unmarshal(data, &body)
	return &Error{Status: resp.StatusCode, Reason: body.Reason}
}
