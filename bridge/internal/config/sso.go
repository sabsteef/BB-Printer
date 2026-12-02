package config

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// SSO is the trust anchor for login through Cloudflare Access. It is read from the environment
// only, so a stolen device credential cannot install a different identity provider.
type SSO struct {
	// TeamDomain is the Access team host, e.g. "myteam.cloudflareaccess.com".
	TeamDomain string
	// AUD is the application audience tag of the dedicated SSO Access application.
	AUD string
	// Group is the group name that must appear in the group claim.
	Group string
	// GroupClaim is the single claim path the group is read from; one of SSOGroupClaims.
	GroupClaim string
	// IdPID is the Access identity provider id the JWT must name (claim idp.id).
	IdPID string
	// TunnelAUD optionally names the audience tag of the main (service token) Access application.
	// A valid JWT for it proves a request came through the tunnel, so Cf-Connecting-IP is trusted.
	TunnelAUD string
}

// DefaultSSOGroupClaim is used when BRIDGE_SSO_GROUP_CLAIM is unset.
const DefaultSSOGroupClaim = "groups"

// SSOGroupClaims is the allow-list of supported group claim paths.
var SSOGroupClaims = []string{"groups", "custom.groups", "oidc_claims.groups"}

var (
	teamDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.cloudflareaccess\.com$`)
	audPattern        = regexp.MustCompile(`^[a-f0-9]{64}$`)
	idpPattern        = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

const maxGroupLength = 128

const ssoTogether = "BRIDGE_SSO_TEAM_DOMAIN, BRIDGE_SSO_AUD, BRIDGE_SSO_GROUP and BRIDGE_SSO_IDP_ID must be set together"

// ssoFromEnv returns nil when no SSO variable is set and an error when only some are. The four
// required variables are all-or-nothing; the optional ones need them.
func ssoFromEnv(getenv func(string) string) (*SSO, error) {
	team := strings.ToLower(strings.TrimSpace(getenv("BRIDGE_SSO_TEAM_DOMAIN")))
	aud := strings.TrimSpace(getenv("BRIDGE_SSO_AUD"))
	group := strings.TrimSpace(getenv("BRIDGE_SSO_GROUP"))
	idp := strings.TrimSpace(getenv("BRIDGE_SSO_IDP_ID"))
	claim := strings.TrimSpace(getenv("BRIDGE_SSO_GROUP_CLAIM"))
	tunnel := strings.TrimSpace(getenv("BRIDGE_SSO_TUNNEL_AUD"))
	if team == "" && aud == "" && group == "" && idp == "" && claim == "" && tunnel == "" {
		return nil, nil
	}
	if team == "" || aud == "" || group == "" || idp == "" {
		return nil, errors.New(ssoTogether)
	}
	if !teamDomainPattern.MatchString(team) {
		return nil, errors.New("BRIDGE_SSO_TEAM_DOMAIN must be a <team>.cloudflareaccess.com hostname")
	}
	if !audPattern.MatchString(aud) {
		return nil, errors.New("BRIDGE_SSO_AUD must be a 64 character hex audience tag")
	}
	if len(group) > maxGroupLength {
		return nil, errors.New("BRIDGE_SSO_GROUP is too long")
	}
	if !idpPattern.MatchString(idp) {
		return nil, errors.New("BRIDGE_SSO_IDP_ID must be 1-64 letters, digits, '.', '_' or '-'")
	}
	if claim == "" {
		claim = DefaultSSOGroupClaim
	}
	if !contains(SSOGroupClaims, claim) {
		return nil, fmt.Errorf("BRIDGE_SSO_GROUP_CLAIM must be one of %s", strings.Join(SSOGroupClaims, ", "))
	}
	if tunnel != "" && (!audPattern.MatchString(tunnel) || tunnel == aud) {
		return nil, errors.New("BRIDGE_SSO_TUNNEL_AUD must be a 64 character hex audience tag different from BRIDGE_SSO_AUD")
	}
	return &SSO{TeamDomain: team, AUD: aud, Group: group, GroupClaim: claim, IdPID: idp, TunnelAUD: tunnel}, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// trustedProxiesFromEnv parses BRIDGE_TRUSTED_PROXIES: comma separated IPs or CIDRs of reverse
// proxies (for example cloudflared) whose Cf-Connecting-IP header may be believed. Matching
// everything (/0) is refused.
func trustedProxiesFromEnv(getenv func(string) string) ([]netip.Prefix, error) {
	raw := strings.TrimSpace(getenv("BRIDGE_TRUSTED_PROXIES"))
	if raw == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		p, err := netip.ParsePrefix(item)
		if err != nil {
			addr, aerr := netip.ParseAddr(item)
			if aerr != nil {
				return nil, errors.New("BRIDGE_TRUSTED_PROXIES must list IP addresses or CIDR ranges")
			}
			p = netip.PrefixFrom(addr, addr.BitLen())
		}
		if p.Bits() == 0 {
			return nil, errors.New("BRIDGE_TRUSTED_PROXIES must not trust every address")
		}
		out = append(out, p.Masked())
	}
	return out, nil
}
