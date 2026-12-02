// Package apns sends Live Activity pushes to Apple's push service over HTTP/2 with token-based
// (ES256 JWT) authentication. It uses only the standard library.
package apns

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"regexp"
)

// MaxP8Bytes is the largest accepted .p8 file. Apple's keys are about 250 bytes.
const MaxP8Bytes = 4 << 10

// Environments name the two APNs hosts.
const (
	EnvSandbox    = "sandbox"
	EnvProduction = "production"
)

var (
	// ErrInvalidKey is returned for anything that is not a PEM encoded ES256 (P-256) private key.
	ErrInvalidKey = errors.New("invalid p8 key")

	appleIDPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	bundlePattern  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,153}[A-Za-z0-9])?$`)
)

// ParseP8 parses an Apple .p8 file (PEM, PKCS#8, P-256). The error never contains key material.
func ParseP8(pemData string) (*ecdsa.PrivateKey, error) {
	if len(pemData) == 0 || len(pemData) > MaxP8Bytes {
		return nil, ErrInvalidKey
	}
	block, _ := pem.Decode([]byte(pemData))
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, ErrInvalidKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrInvalidKey
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, ErrInvalidKey
	}
	return key, nil
}

// Settings are the stored APNs credentials. P8 is write-only: it is never returned or logged.
type Settings struct {
	KeyID       string `json:"key_id"`
	TeamID      string `json:"team_id"`
	BundleID    string `json:"bundle_id"`
	Environment string `json:"environment"`
	P8          string `json:"p8"`
}

// Validate checks every field, including that P8 parses as an ES256 key.
func (s Settings) Validate() error {
	switch {
	case !appleIDPattern.MatchString(s.KeyID):
		return errors.New("key_id must be 10 upper-case letters or digits")
	case !appleIDPattern.MatchString(s.TeamID):
		return errors.New("team_id must be 10 upper-case letters or digits")
	case !bundlePattern.MatchString(s.BundleID):
		return errors.New("bundle_id is not a valid bundle identifier")
	case s.Environment != EnvSandbox && s.Environment != EnvProduction:
		return errors.New("environment must be sandbox or production")
	}
	_, err := ParseP8(s.P8)
	return err
}

// Topic is the apns-topic of Live Activity pushes.
func (s Settings) Topic() string { return s.BundleID + ".push-type.liveactivity" }

// Host is the APNs base URL of the environment.
func (s Settings) Host() string {
	if s.Environment == EnvProduction {
		return "https://api.push.apple.com"
	}
	return "https://api.sandbox.push.apple.com"
}
