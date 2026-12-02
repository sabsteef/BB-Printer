package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"lanbridge/internal/config"
)

const (
	devicesFile        = "devices.json"
	tokenPrefix        = "pbd_"
	maxActiveDevices   = 64
	maxDeviceNameRunes = 40
	lastSeenFlushEvery = 10 * time.Minute
	revokedRetention   = 90 * 24 * time.Hour
)

// Login methods recorded on a device.
const (
	MethodPassword = "password"
	MethodSSO      = "sso"
)

// Device is a registered, trusted app install. Only the hash of its token is stored.
type Device struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Method    string     `json:"method"`
	User      string     `json:"user"`
	TokenHash string     `json:"token_hash"`
	Created   time.Time  `json:"created"`
	LastSeen  time.Time  `json:"last_seen"`
	Revoked   *time.Time `json:"revoked,omitempty"`
}

type devicesDoc struct {
	Version int      `json:"version"`
	Devices []Device `json:"devices"`
}

// Devices is the store behind devices.json. Like Users it re-reads the file when another
// process (the CLI revoking a device) changed it.
type Devices struct {
	dir string
	now func() time.Time
	log *slog.Logger

	mu        sync.Mutex
	stamp     fileStamp
	byHash    map[string]*Device
	flushedAt map[string]time.Time
}

// OpenDevices loads devices.json from dir. A missing file is an empty store; a corrupt one is an error.
func OpenDevices(dir string, now func() time.Time, log *slog.Logger) (*Devices, error) {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d := &Devices{dir: dir, now: now, log: log, flushedAt: map[string]time.Time{}}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.reload(true); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Devices) reload(force bool) error {
	path := filepath.Join(d.dir, devicesFile)
	stamp, err := stampOf(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", devicesFile, err)
	}
	if !force && stamp == d.stamp {
		return nil
	}
	byHash := map[string]*Device{}
	if stamp.exists {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", devicesFile, err)
		}
		var doc devicesDoc
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&doc); err != nil {
			return fmt.Errorf("parse %s: %w", devicesFile, err)
		}
		if doc.Version != 1 {
			return fmt.Errorf("%s: unsupported version %d", devicesFile, doc.Version)
		}
		for i := range doc.Devices {
			dev := doc.Devices[i]
			if dev.ID == "" || len(dev.TokenHash) != sha256.Size*2 {
				return fmt.Errorf("%s: malformed entry", devicesFile)
			}
			byHash[dev.TokenHash] = &dev
		}
	}
	d.byHash, d.stamp = byHash, stamp
	return nil
}

func (d *Devices) save() error {
	doc := devicesDoc{Version: 1, Devices: make([]Device, 0, len(d.byHash))}
	cutoff := d.now().Add(-revokedRetention)
	for hash, dev := range d.byHash {
		if dev.Revoked != nil && dev.Revoked.Before(cutoff) {
			delete(d.byHash, hash)
			continue
		}
		doc.Devices = append(doc.Devices, *dev)
	}
	sort.Slice(doc.Devices, func(i, j int) bool { return doc.Devices[i].Created.Before(doc.Devices[j].Created) })
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := config.WriteSecretFile(d.dir, devicesFile, append(data, '\n')); err != nil {
		return err
	}
	stamp, err := stampOf(filepath.Join(d.dir, devicesFile))
	if err != nil {
		return err
	}
	d.stamp = stamp
	return nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// cleanDeviceName makes a client supplied label safe to store and print.
func cleanDeviceName(name string) string {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) {
		return "unnamed device"
	}
	var b strings.Builder
	n := 0
	for _, r := range name {
		if !unicode.IsPrint(r) {
			continue
		}
		if n++; n > maxDeviceNameRunes {
			break
		}
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return "unnamed device"
	}
	return b.String()
}

// Issue registers a device and returns it with its one-time plaintext token.
func (d *Devices) Issue(name, method, user string) (Device, string, error) {
	secret, err := randomString(32)
	if err != nil {
		return Device{}, "", fmt.Errorf("generate device token: %w", err)
	}
	idBytes := make([]byte, 6)
	if _, err := rand.Read(idBytes); err != nil {
		return Device{}, "", fmt.Errorf("generate device id: %w", err)
	}
	token := tokenPrefix + secret
	now := d.now().UTC()
	dev := Device{
		ID: hex.EncodeToString(idBytes), Name: cleanDeviceName(name), Method: method, User: user,
		TokenHash: hashToken(token), Created: now, LastSeen: now,
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	unlock, err := lockStore(d.dir)
	if err != nil {
		return Device{}, "", err
	}
	defer unlock()
	if err := d.reload(true); err != nil {
		return Device{}, "", err
	}
	active := 0
	for _, existing := range d.byHash {
		if existing.Revoked == nil {
			active++
		}
	}
	if active >= maxActiveDevices {
		return Device{}, "", ErrTooManyDevices
	}
	d.byHash[dev.TokenHash] = &dev
	if err := d.save(); err != nil {
		delete(d.byHash, dev.TokenHash)
		return Device{}, "", err
	}
	d.flushedAt[dev.ID] = now
	return dev.public(), token, nil
}

// public returns a copy without the token hash.
func (dev Device) public() Device {
	dev.TokenHash = ""
	return dev
}

// Lookup resolves a token without recording use. Unknown tokens give ErrLoginRequired,
// revoked ones ErrDeviceRevoked.
func (d *Devices) Lookup(token string) (Device, error) {
	return d.find(token, false)
}

// Authenticate resolves a token and records the use (last_seen, flushed to disk at most every 10 minutes).
func (d *Devices) Authenticate(token string) (Device, error) {
	return d.find(token, true)
}

func (d *Devices) find(token string, touch bool) (Device, error) {
	if !strings.HasPrefix(token, tokenPrefix) || len(token) > 128 {
		return Device{}, ErrLoginRequired
	}
	hash := hashToken(token)
	d.mu.Lock()
	defer d.mu.Unlock()
	// Fail closed: with an unreadable store a revocation could be hidden behind stale data.
	if err := d.reload(false); err != nil {
		d.log.Error("device store unreadable; rejecting device tokens", "err", err)
		return Device{}, ErrStoreUnavailable
	}
	dev, ok := d.byHash[hash]
	if !ok {
		return Device{}, ErrLoginRequired
	}
	if dev.Revoked != nil {
		return Device{}, ErrDeviceRevoked
	}
	if touch {
		now := d.now().UTC()
		dev.LastSeen = now
		if now.Sub(d.flushedAt[dev.ID]) >= lastSeenFlushEvery {
			if err := d.flushLastSeen(hash, now); err != nil {
				if errors.Is(err, ErrStoreUnavailable) || errors.Is(err, ErrDeviceRevoked) || errors.Is(err, ErrLoginRequired) {
					return Device{}, err
				}
				d.log.Warn("could not persist device last_seen", "err", err)
			}
		}
	}
	return dev.public(), nil
}

// flushLastSeen persists a use under the store lock. It re-reads the file first, so a revocation
// written by the CLI since the last read is neither lost nor ignored. Caller holds d.mu.
func (d *Devices) flushLastSeen(hash string, now time.Time) error {
	unlock, err := lockStore(d.dir)
	if err != nil {
		return err
	}
	defer unlock()
	if err := d.reload(true); err != nil {
		d.log.Error("device store unreadable; rejecting device tokens", "err", err)
		return ErrStoreUnavailable
	}
	cur, ok := d.byHash[hash]
	if !ok {
		return ErrLoginRequired
	}
	if cur.Revoked != nil {
		return ErrDeviceRevoked
	}
	cur.LastSeen = now
	if err := d.save(); err != nil {
		return err
	}
	d.flushedAt[cur.ID] = now
	return nil
}

// ErrNoSuchDevice is returned when revoking an unknown id.
var ErrNoSuchDevice = errors.New("no such device")

// Revoke disables a device by id. Revoking twice is not an error.
func (d *Devices) Revoke(id string) (Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	unlock, err := lockStore(d.dir)
	if err != nil {
		return Device{}, err
	}
	defer unlock()
	if err := d.reload(true); err != nil {
		return Device{}, err
	}
	for _, dev := range d.byHash {
		if dev.ID != id {
			continue
		}
		if dev.Revoked == nil {
			now := d.now().UTC()
			dev.Revoked = &now
			if err := d.save(); err != nil {
				dev.Revoked = nil
				return Device{}, err
			}
		}
		return dev.public(), nil
	}
	return Device{}, ErrNoSuchDevice
}

// List returns all devices, oldest first.
func (d *Devices) List() ([]Device, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.reload(false); err != nil {
		return nil, err
	}
	out := make([]Device, 0, len(d.byHash))
	for _, dev := range d.byHash {
		out = append(out, dev.public())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}
