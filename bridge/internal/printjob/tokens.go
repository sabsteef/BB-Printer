package printjob

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"sync"
	"time"
)

const (
	// TokenTTL is how long a preview's confirmation token stays valid.
	TokenTTL  = 2 * time.Minute
	maxTokens = 256
	// maxTokensPerOwner keeps one device from filling the shared capacity.
	maxTokensPerOwner = 16
)

// Tokens issues single-use bed-confirmation tokens. A print start must carry one the bridge issued a moment ago for
// the same file and plate, so a replayed or stale request body cannot start a print on its own.
type Tokens struct {
	mu  sync.Mutex
	now func() time.Time
	m   map[string]tokenEntry
}

type tokenEntry struct {
	binding string
	owner   string
	expires time.Time
}

func NewTokens() *Tokens { return &Tokens{now: time.Now, m: map[string]tokenEntry{}} }

// Binding names what a token is valid for.
func Binding(r Request) string {
	st, dir, _ := r.Target()
	return string(st) + "/" + string(dir) + "/" + r.Name + "#" + strconv.Itoa(r.Plate)
}

// Issue returns a new token for a binding, or "" when too many are outstanding.
func (t *Tokens) Issue(binding string) string { return t.IssueFor(binding, "") }

// IssueFor is Issue with a per-owner quota; an empty owner is not limited.
func (t *Tokens) IssueFor(binding, owner string) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	tok := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLocked()
	if len(t.m) >= maxTokens {
		return ""
	}
	if owner != "" {
		n := 0
		for _, e := range t.m {
			if e.owner == owner {
				n++
			}
		}
		if n >= maxTokensPerOwner {
			return ""
		}
	}
	t.m[tok] = tokenEntry{binding: binding, owner: owner, expires: t.now().Add(TokenTTL)}
	return tok
}

// Valid reports whether a token is live for the binding, without using it.
func (t *Tokens) Valid(tok, binding string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[tok]
	return ok && e.binding == binding && t.now().Before(e.expires)
}

// Consume uses a token; it succeeds once per token.
func (t *Tokens) Consume(tok, binding string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.m[tok]
	if !ok {
		return false
	}
	delete(t.m, tok)
	return e.binding == binding && t.now().Before(e.expires)
}

func (t *Tokens) pruneLocked() {
	now := t.now()
	for k, e := range t.m {
		if !now.Before(e.expires) {
			delete(t.m, k)
		}
	}
}
