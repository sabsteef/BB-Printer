package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	maxJWTLength = 8 << 10
	jwtLeeway    = 30 * time.Second
)

// keySource resolves signing keys by kid.
type keySource interface {
	// key may refresh the key set (at most once a minute) when kid is unknown.
	key(ctx context.Context, kid string) (*rsa.PublicKey, error)
	// cached never fetches.
	cached(kid string) (*rsa.PublicKey, bool)
}

// Supported group claim paths; they mirror config.SSOGroupClaims.
const (
	claimGroups     = "groups"
	claimCustom     = "custom.groups"
	claimOIDCGroups = "oidc_claims.groups"
)

// accessVerifier validates Cloudflare Access user JWTs for the dedicated SSO application.
type accessVerifier struct {
	issuer string
	aud    string
	// tunnelAUD optionally names the main Access application, for trustedTunnel only.
	tunnelAUD string
	group     string
	// groupClaim is the one claim path the group is read from; idpID the identity provider the
	// JWT must name. An empty idpID rejects every token (fail closed).
	groupClaim string
	idpID      string
	keys       keySource
	now        func() time.Time
}

// accessIdentity is the verified user.
type accessIdentity struct{ Email string }

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	*a = many
	return nil
}

type jwtClaims struct {
	Iss        string          `json:"iss"`
	Aud        audience        `json:"aud"`
	Sub        string          `json:"sub"`
	Email      string          `json:"email"`
	Type       string          `json:"type"`
	CommonName string          `json:"common_name"`
	Exp        *float64        `json:"exp"`
	Nbf        *float64        `json:"nbf"`
	Iat        *float64        `json:"iat"`
	Groups     json.RawMessage `json:"groups"`
	Custom     struct {
		Groups json.RawMessage `json:"groups"`
	} `json:"custom"`
	OIDC struct {
		Groups json.RawMessage `json:"groups"`
	} `json:"oidc_claims"`
	IdP struct {
		ID string `json:"id"`
	} `json:"idp"`
}

// groupsAt returns the claim at exactly one supported path; any other path yields nothing.
func (c jwtClaims) groupsAt(path string) json.RawMessage {
	switch path {
	case claimGroups:
		return c.Groups
	case claimCustom:
		return c.Custom.Groups
	case claimOIDCGroups:
		return c.OIDC.Groups
	}
	return nil
}

// parsedJWT is a structurally valid token: three base64url parts, a header that parses, alg
// RS256 and a kid. Nothing is verified yet.
type parsedJWT struct {
	signingInput string
	payload      string
	sig          []byte
	kid          string
}

// parseJWT is the cheap structural check; it does no cryptography and no network access.
func parseJWT(token string) (parsedJWT, error) {
	if len(token) > maxJWTLength {
		return parsedJWT{}, errors.New("token too large")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return parsedJWT{}, errors.New("malformed token")
	}
	var hdr jwtHeader
	if err := decodeSegment(parts[0], &hdr); err != nil {
		return parsedJWT{}, errors.New("malformed token header")
	}
	if hdr.Alg != "RS256" {
		return parsedJWT{}, errors.New("unsupported signing algorithm")
	}
	if hdr.Kid == "" {
		return parsedJWT{}, errors.New("missing key id")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return parsedJWT{}, errors.New("malformed signature")
	}
	return parsedJWT{signingInput: parts[0] + "." + parts[1], payload: parts[1], sig: sig, kid: hdr.Kid}, nil
}

func (p parsedJWT) checkSignature(pub *rsa.PublicKey) error {
	digest := sha256.Sum256([]byte(p.signingInput))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], p.sig); err != nil {
		return errors.New("signature mismatch")
	}
	return nil
}

// precheck is the structural gate in front of the rate limiter: the token must parse and name a
// key we know. An unknown kid may trigger one JWKS refetch per minute (inside keys.key); requests
// that fail here are not counted by the limiter.
func (v *accessVerifier) precheck(ctx context.Context, token string) error {
	p, err := parseJWT(token)
	if err != nil {
		return err
	}
	_, err = v.keys.key(ctx, p.kid)
	return err
}

// verify checks signature first, then every claim. Any failure is an error describing the
// reason without echoing token content.
func (v *accessVerifier) verify(ctx context.Context, token string) (accessIdentity, error) {
	p, err := parseJWT(token)
	if err != nil {
		return accessIdentity{}, err
	}
	pub, err := v.keys.key(ctx, p.kid)
	if err != nil {
		return accessIdentity{}, err
	}
	if err := p.checkSignature(pub); err != nil {
		return accessIdentity{}, err
	}
	var c jwtClaims
	if err := decodeSegment(p.payload, &c); err != nil {
		return accessIdentity{}, errors.New("malformed token claims")
	}
	return v.checkClaims(c)
}

// trustedTunnel reports whether token is a genuine, unexpired Access JWT for one of the
// configured applications. It uses cached keys only and never fetches. A request carrying one
// has been through Cloudflare Access, so its Cf-Connecting-IP header can be believed.
func (v *accessVerifier) trustedTunnel(token string) bool {
	p, err := parseJWT(token)
	if err != nil {
		return false
	}
	pub, ok := v.keys.cached(p.kid)
	if !ok || p.checkSignature(pub) != nil {
		return false
	}
	var c jwtClaims
	if decodeSegment(p.payload, &c) != nil || c.Iss != v.issuer || c.Exp == nil {
		return false
	}
	if !contains(c.Aud, v.aud) && (v.tunnelAUD == "" || !contains(c.Aud, v.tunnelAUD)) {
		return false
	}
	return v.now().Add(-jwtLeeway).Before(unix(*c.Exp))
}

func decodeSegment(seg string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func (v *accessVerifier) checkClaims(c jwtClaims) (accessIdentity, error) {
	now := v.now()
	if c.Iss != v.issuer {
		return accessIdentity{}, errors.New("wrong issuer")
	}
	if !contains(c.Aud, v.aud) {
		return accessIdentity{}, errors.New("wrong audience")
	}
	if c.Exp == nil || !now.Add(-jwtLeeway).Before(unix(*c.Exp)) {
		return accessIdentity{}, errors.New("token expired")
	}
	for _, ts := range []*float64{c.Nbf, c.Iat} {
		if ts != nil && unix(*ts).After(now.Add(jwtLeeway)) {
			return accessIdentity{}, errors.New("token not yet valid")
		}
	}
	// Service-token JWTs carry common_name and no user identity; only user JWTs may pass.
	if c.CommonName != "" || c.Type != "app" || c.Sub == "" || c.Email == "" {
		return accessIdentity{}, errors.New("not a user token")
	}
	// The group is only meaningful for one identity provider: another IdP could assert the same
	// group name for its own users.
	if v.idpID == "" || c.IdP.ID != v.idpID {
		return accessIdentity{}, errors.New("wrong identity provider")
	}
	if !groupContains(v.group, c.groupsAt(v.groupClaim)) {
		return accessIdentity{}, fmt.Errorf("user lacks required group")
	}
	return accessIdentity{Email: strings.ToLower(c.Email)}, nil
}

func unix(f float64) time.Time { return time.Unix(int64(f), 0) }

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// groupContains accepts the claim as a JSON array of strings or a single string.
func groupContains(group string, raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil && contains(many, group) {
		return true
	}
	var one string
	return json.Unmarshal(raw, &one) == nil && one == group
}
