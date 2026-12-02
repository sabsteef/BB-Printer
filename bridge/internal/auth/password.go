package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// DefaultIterations follows the OWASP guidance for PBKDF2-HMAC-SHA256.
	DefaultIterations = 600_000
	maxIterations     = 10_000_000
	saltLength        = 16
	keyLength         = 32
	hashPrefix        = "$pbkdf2-sha256$i="
)

var (
	b64         = base64.RawStdEncoding
	base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)
)

// hashPassword returns a PHC-style encoded hash with a fresh random salt.
func hashPassword(password string, iterations int) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, keyLength)
	if err != nil {
		return "", fmt.Errorf("derive key: %w", err)
	}
	return hashPrefix + strconv.Itoa(iterations) + "$" + b64.EncodeToString(salt) + "$" + b64.EncodeToString(key), nil
}

type parsedHash struct {
	iterations int
	salt, key  []byte
}

// parseHash rejects anything but the exact format, including iteration counts below minIterations,
// so a tampered users file cannot weaken verification.
func parseHash(encoded string, minIterations int) (parsedHash, error) {
	rest, ok := strings.CutPrefix(encoded, hashPrefix)
	if !ok {
		return parsedHash{}, errors.New("unsupported hash format")
	}
	parts := strings.Split(rest, "$")
	if len(parts) != 3 {
		return parsedHash{}, errors.New("malformed hash")
	}
	iter, err := strconv.Atoi(parts[0])
	if err != nil || iter < minIterations || iter > maxIterations {
		return parsedHash{}, errors.New("hash iteration count out of range")
	}
	salt, err := b64.DecodeString(parts[1])
	if err != nil || len(salt) != saltLength {
		return parsedHash{}, errors.New("malformed hash salt")
	}
	key, err := b64.DecodeString(parts[2])
	if err != nil || len(key) != keyLength {
		return parsedHash{}, errors.New("malformed hash key")
	}
	return parsedHash{iterations: iter, salt: salt, key: key}, nil
}

// verifyPassword compares in constant time. A malformed hash never verifies.
func verifyPassword(password, encoded string, minIterations int) bool {
	h, err := parseHash(encoded, minIterations)
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, h.salt, h.iterations, keyLength)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, h.key) == 1
}

// generatePassword returns a random password of about 100 bits (20 base32 characters).
func generatePassword() (string, error) {
	buf := make([]byte, 13)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate password: %w", err)
	}
	return base32NoPad.EncodeToString(buf)[:20], nil
}
