package printjob

import (
	"crypto/sha256"
	"errors"
	"regexp"
	"sync"
	"time"
)

const (
	// KeyTTL is how long a started print is remembered under its Idempotency-Key.
	KeyTTL     = 10 * time.Minute
	maxKeys    = 256
	hashLength = sha256.Size
)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9-]{16,64}$`)

var (
	// ErrKeyConflict means the key was used with another body, or the same request is still in flight.
	ErrKeyConflict = errors.New("idempotency key conflict")
	// ErrKeysFull means too many distinct keys are remembered.
	ErrKeysFull = errors.New("too many remembered idempotency keys")
)

// ValidKey reports whether an Idempotency-Key header value is acceptable.
func ValidKey(k string) bool { return keyPattern.MatchString(k) }

// Result is the remembered answer of a started print.
type Result struct {
	Status      string    `json:"status"`
	SubtaskName string    `json:"subtask_name"`
	Plate       int       `json:"plate"`
	Warnings    []Warning `json:"warnings"`
}

type entry struct {
	hash   [hashLength]byte
	at     time.Time
	done   bool
	result Result
}

// Keys remembers started prints so a retried request over a flaky tunnel never starts a second print.
type Keys struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]*entry
}

func NewKeys() *Keys { return &Keys{now: time.Now, m: map[string]*entry{}} }

// Begin claims key for body. cached is true when the same key and body already completed: the stored Result must be
// returned without sending anything. After a claim the caller must call Finish or Abort.
func (k *Keys) Begin(key string, body []byte) (res Result, cached bool, err error) {
	h := sha256.Sum256(body)
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	for id, e := range k.m {
		if now.Sub(e.at) >= KeyTTL {
			delete(k.m, id)
		}
	}
	if e, ok := k.m[key]; ok {
		if e.hash != h || !e.done {
			return Result{}, false, ErrKeyConflict
		}
		return e.result, true, nil
	}
	if len(k.m) >= maxKeys {
		return Result{}, false, ErrKeysFull
	}
	k.m[key] = &entry{hash: h, at: now}
	return Result{}, false, nil
}

// Finish stores the result of a started print.
func (k *Keys) Finish(key string, r Result) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e, ok := k.m[key]; ok {
		e.done, e.result, e.at = true, r, k.now()
	}
}

// Abort forgets a claim whose print was not started, so the client may retry with the same key.
func (k *Keys) Abort(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e, ok := k.m[key]; ok && !e.done {
		delete(k.m, key)
	}
}
