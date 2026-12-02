package slicejob

import (
	"crypto/sha256"
	"regexp"
	"time"
)

const (
	keyTTL  = 10 * time.Minute
	maxKeys = 128
)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9-]{16,64}$`)

// ValidKey reports whether an Idempotency-Key header value is acceptable.
func ValidKey(k string) bool { return keyPattern.MatchString(k) }

type keyEntry struct {
	hash [sha256.Size]byte
	id   string
	at   time.Time
}
