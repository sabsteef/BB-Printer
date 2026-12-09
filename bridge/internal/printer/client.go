package printer

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"bbprinter/internal/config"
)

const (
	mqttPort           = 8883
	publishTimeout     = 5 * time.Second
	minRefreshInterval = 10 * time.Second
	subscribeAttempts  = 3
	maxConnectBackoff  = time.Minute
	// maxStateAge is how old the last report may be before state-dependent actions are refused.
	maxStateAge = 30 * time.Second
	// dryStartMinGap throttles ams_dry_start per unit.
	dryStartMinGap = 30 * time.Second
	// motionMinGap throttles each motion action (jog, home) so a stuck client cannot queue moves.
	motionMinGap = 500 * time.Millisecond
)

var ErrTooSoon = errors.New("refresh requested too soon")

type publisher interface {
	Publish(topic string, payload []byte) error
}

type Client struct {
	serial     string
	accessCode string
	store      *Store
	log        *slog.Logger
	pub        publisher
	now        func() time.Time
	seq        atomic.Uint64

	mu          sync.Mutex
	lastRefresh time.Time
	dryStarts   map[int]time.Time    // last accepted dry start per AMS unit
	motionAt    map[string]time.Time // last accepted motion request per action
	plate       *plateState          // last detected build plate, for logging changes
	caliSig     string               // tray calibrations at the last calibration table request
	caliAskedAt time.Time
	// spawn runs work off the MQTT callback (publishing from inside it can deadlock); tests make it synchronous.
	spawn func(func())

	mqtt      mqtt.Client
	done      chan struct{}
	closeOnce sync.Once
}

func newClient(serial, accessCode string, store *Store, log *slog.Logger, pub publisher) *Client {
	return &Client{
		serial: serial, accessCode: accessCode,
		store: store, log: log, pub: pub, now: time.Now, done: make(chan struct{}),
		spawn: func(f func()) { go f() },
	}
}

// Connect starts an MQTT session to the printer in the background, retrying with backoff
// until the first connection succeeds; paho reconnects automatically after that.
func Connect(p config.Printer, tlsCfg *tls.Config, store *Store, log *slog.Logger) (*Client, error) {
	clientID, err := randomClientID()
	if err != nil {
		return nil, err
	}
	c := newClient(p.Serial, p.AccessCode, store, log, nil)

	opts := mqtt.NewClientOptions().
		AddBroker("ssl://" + net.JoinHostPort(p.Host, strconv.Itoa(mqttPort))).
		SetClientID(clientID).
		SetUsername("bblp").
		SetPassword(p.AccessCode).
		SetTLSConfig(tlsCfg).
		SetProtocolVersion(4).
		SetKeepAlive(60 * time.Second).
		SetConnectTimeout(10 * time.Second).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetMaxReconnectInterval(maxConnectBackoff).
		SetOnConnectHandler(c.onConnect).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			store.SetConnected(false)
			log.Warn("printer connection lost", "err", err)
		})

	c.mqtt = mqtt.NewClient(opts)
	c.pub = pahoPublisher{c.mqtt}
	go c.connectLoop()
	return c, nil
}

func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
		if c.mqtt != nil {
			c.mqtt.Disconnect(250)
		}
	})
}

// Send publishes an allow-listed request. Preconditions are enforced here so no caller can bypass them.
//
// Known race: the state check and the publish are not atomic. A report can change the printer state between the
// two (for example a print starting right after a jog passed the idle check). The window is one MQTT round trip;
// the firmware remains the last line of defence, which is why motion also needs the homed flag and a plate-clear
// confirmation instead of relying on the idle check alone.
func (c *Client) Send(r Request) error {
	_, err := c.SendWarn(r)
	return err
}

// SendWarn is Send that also returns the warning codes for the accepted request, built from the same snapshot the
// preconditions ran on (not from a later one).
func (c *Client) SendWarn(r Request) ([]string, error) {
	spec, ok := Lookup(r.Action)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrInvalidAction, r.Action)
	}
	params, state, err := c.checkState(spec, r)
	if err != nil {
		return nil, err
	}
	payload, err := spec.Build(params, strconv.FormatUint(c.seq.Add(1), 10))
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	warnings := Warnings(r, state)
	switch {
	case r.Action == ActionAMSDryStart:
		return warnings, c.publishDryStart(r, body)
	case r.Action == ActionRefresh:
		prev, ok := c.claimRefresh()
		if !ok {
			return nil, ErrTooSoon
		}
		if err := c.pub.Publish(c.topic("request"), body); err != nil {
			c.restoreRefresh(prev)
			return nil, fmt.Errorf("publish %s: %w", r.Action, err)
		}
		return warnings, nil
	case motionActions[r.Action]:
		return warnings, c.publishMotion(r, body)
	}
	if err := c.pub.Publish(c.topic("request"), body); err != nil {
		return nil, fmt.Errorf("publish %s: %w", r.Action, err)
	}
	return warnings, nil
}

// checkState gates state-dependent actions: the printer must be connected with a recent report, then Pre and Check
// both run on ONE snapshot. After a (re)connect the state counts as stale until a full report arrived. Safety
// actions (stop, pause, ams_dry_stop) and actions without Pre/Check are never gated.
// It returns the params to build from (Prepare may fill in derived values) and the snapshot used for the checks.
func (c *Client) checkState(spec Spec, r Request) (json.RawMessage, map[string]any, error) {
	if spec.Safety || (spec.Pre == nil && spec.Check == nil) {
		return r.Params, nil, nil
	}
	snap := c.store.Snapshot()
	switch {
	case !snap.Connected:
		return nil, nil, Precondition(ReasonOffline)
	case !snap.Baseline || snap.UpdatedAt.IsZero() || c.now().Sub(snap.UpdatedAt) > maxStateAge:
		return nil, nil, Precondition(ReasonStale)
	}
	if spec.Pre != nil {
		if err := spec.Pre(snap.State); err != nil {
			return nil, nil, err
		}
	}
	if spec.Check != nil {
		if err := spec.Check(snap.State, r.Params); err != nil {
			return nil, nil, err
		}
	}
	if spec.Prepare != nil {
		params, err := spec.Prepare(snap.State, r.Params)
		return params, snap.State, err
	}
	return r.Params, snap.State, nil
}

// publishMotion enforces the minimum gap per motion action; a failed publish does not start the gap.
func (c *Client) publishMotion(r Request, body []byte) error {
	c.mu.Lock()
	now := c.now()
	prev, had := c.motionAt[r.Action]
	if had && now.Sub(prev) < motionMinGap {
		c.mu.Unlock()
		return Precondition(ReasonTooFast)
	}
	if c.motionAt == nil {
		c.motionAt = map[string]time.Time{}
	}
	c.motionAt[r.Action] = now
	c.mu.Unlock()
	if err := c.pub.Publish(c.topic("request"), body); err != nil {
		c.mu.Lock()
		if had {
			c.motionAt[r.Action] = prev
		} else {
			delete(c.motionAt, r.Action)
		}
		c.mu.Unlock()
		return fmt.Errorf("publish %s: %w", r.Action, err)
	}
	return nil
}

// publishDryStart enforces the per-unit gap between dry starts; a failed publish does not start the gap.
func (c *Client) publishDryStart(r Request, body []byte) error {
	p, err := decodeParams[amsDryStartParams](r.Params)
	if err != nil || p.AMSID == nil {
		return invalid("ams_id is required")
	}
	id := *p.AMSID
	c.mu.Lock()
	now := c.now()
	prev, had := c.dryStarts[id]
	if had && now.Sub(prev) < dryStartMinGap {
		c.mu.Unlock()
		return Precondition(ReasonDryThrottled)
	}
	if c.dryStarts == nil {
		c.dryStarts = map[int]time.Time{}
	}
	c.dryStarts[id] = now
	c.mu.Unlock()
	if err := c.pub.Publish(c.topic("request"), body); err != nil {
		c.mu.Lock()
		if had {
			c.dryStarts[id] = prev
		} else {
			delete(c.dryStarts, id)
		}
		c.mu.Unlock()
		return fmt.Errorf("publish %s: %w", r.Action, err)
	}
	return nil
}

// maxReportBytes bounds one MQTT report; real H2D reports are tens of KB.
const maxReportBytes = 1 << 20

func (c *Client) HandleReport(payload []byte) error {
	if len(payload) > maxReportBytes {
		return fmt.Errorf("report too large: %d bytes", len(payload))
	}
	var report map[string]any
	if err := json.Unmarshal(payload, &report); err != nil {
		return fmt.Errorf("decode report: %w", err)
	}
	clean, _ := redact(report, c.accessCode).(map[string]any)
	c.logRejections(clean)
	if isCaliReply(clean) {
		if table, ok := caliTable(clean, c.now()); ok {
			c.store.SetExtra(caliStateKey, table)
		}
		return nil
	}
	delete(clean, caliStateKey) // only the sanitized reply may fill it
	c.notePlate(clean)
	c.store.ApplyReport(clean, c.now())
	c.noteCalibrations()
	return nil
}

func (c *Client) connectLoop() {
	backoff := 2 * time.Second
	for {
		token := c.mqtt.Connect()
		token.Wait()
		if token.Error() == nil {
			return
		}
		c.log.Warn("printer connect failed, retrying", "err", token.Error(), "retry_in", backoff)
		select {
		case <-c.done:
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxConnectBackoff)
	}
}

func (c *Client) onConnect(m mqtt.Client) {
	if !c.subscribe(m) {
		c.log.Error("subscribe to printer reports failed; reconnecting")
		go func() {
			m.Disconnect(250)
			c.connectLoop()
		}()
		return
	}
	c.store.ClearBaseline() // stale for control decisions until the pushall response below arrives
	c.forgetCalibrations()  // the full report after the pushall asks for the calibration table again
	c.store.SetConnected(true)
	c.log.Info("printer connected")
	c.mu.Lock()
	c.lastRefresh = time.Time{}
	c.mu.Unlock()
	if err := c.Send(Request{Action: ActionRefresh}); err != nil {
		c.log.Error("initial refresh failed", "err", err)
	}
	// Read-only: the answer carries the firmware version shown by GET /api/v1/info.
	if err := c.Send(Request{Action: ActionVersion}); err != nil {
		c.log.Warn("firmware version request failed", "err", err)
	}
}

func (c *Client) subscribe(m mqtt.Client) bool {
	for attempt := 1; attempt <= subscribeAttempts; attempt++ {
		token := m.Subscribe(c.topic("report"), 1, func(_ mqtt.Client, msg mqtt.Message) {
			if err := c.HandleReport(msg.Payload()); err != nil {
				c.log.Warn("ignoring report", "err", err)
			}
		})
		if token.WaitTimeout(publishTimeout) && token.Error() == nil {
			return true
		}
		c.log.Warn("subscribe attempt failed", "attempt", attempt, "err", token.Error())
		time.Sleep(time.Duration(attempt) * time.Second)
	}
	return false
}

func (c *Client) claimRefresh() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev, now := c.lastRefresh, c.now()
	if !prev.IsZero() && now.Sub(prev) < minRefreshInterval {
		return prev, false
	}
	c.lastRefresh = now
	return prev, true
}

func (c *Client) restoreRefresh(prev time.Time) {
	c.mu.Lock()
	c.lastRefresh = prev
	c.mu.Unlock()
}

func (c *Client) logRejections(report map[string]any) {
	for group, v := range report {
		body, ok := v.(map[string]any)
		if !ok {
			continue
		}
		result, _ := body["result"].(string)
		if result == "" || strings.EqualFold(result, "success") {
			continue
		}
		c.log.Warn("printer rejected command", "group", group, "command", body["command"], "result", result, "reason", body["reason"])
	}
}

func (c *Client) topic(kind string) string { return "device/" + c.serial + "/" + kind }

// redact returns a copy of v with every occurrence of secret in string values replaced.
func redact(v any, secret string) any {
	switch t := v.(type) {
	case string:
		return strings.ReplaceAll(t, secret, "***")
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = redact(x, secret)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = redact(x, secret)
		}
		return out
	default:
		return v
	}
}

type pahoPublisher struct{ c mqtt.Client }

func (p pahoPublisher) Publish(topic string, payload []byte) error {
	token := p.c.Publish(topic, 1, false, payload)
	if !token.WaitTimeout(publishTimeout) {
		return errors.New("publish timed out")
	}
	return token.Error()
}

func randomClientID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("client id: %w", err)
	}
	return "bbprinter-" + hex.EncodeToString(b), nil
}
