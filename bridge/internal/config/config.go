package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

const (
	minTokenLength = 32
)

var (
	hostnamePattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	serialPattern     = regexp.MustCompile(`^[A-Za-z0-9]{8,32}$`)
	accessCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
)

// Config holds process settings. Printer settings are managed through the API and stored in DataDir.
type Config struct {
	Listen  string
	DataDir string
	// Token overrides the generated API token when set.
	Token string
	// Go2RTC is the go2rtc API base URL; nil disables the camera.
	Go2RTC *url.URL
	// RelayListen is where the camera relay listens for go2rtc; RelayAddr is how go2rtc reaches it.
	RelayListen string
	RelayAddr   string
	// SSO configures login through Cloudflare Access; nil disables it.
	SSO *SSO
	// TrustedProxies are reverse proxies whose Cf-Connecting-IP header is believed.
	TrustedProxies []netip.Prefix
	// PrintStart enables POST /api/v1/prints and the project_file command. Temporary operator switch
	// (BRIDGE_PRINT_START=1) for the supervised LIVE test; later replaced by an app setting.
	PrintStart bool
	// Calibration enables POST /api/v1/calibration (BRIDGE_CALIBRATION=1) until the command bits are verified.
	Calibration bool
	// SlicerDir is the job volume shared with the slicer container (BRIDGE_SLICER_DIR); empty disables slicing.
	SlicerDir string
	// AdminListen is the address of the management page (BRIDGE_ADMIN_LISTEN); empty turns it off.
	AdminListen string
}

func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		Listen:      withDefault(getenv("BRIDGE_LISTEN"), ":8080"),
		DataDir:     withDefault(getenv("BRIDGE_DATA_DIR"), "/data"),
		Token:       getenv("BRIDGE_TOKEN"),
		RelayListen: withDefault(getenv("BRIDGE_CAMERA_RELAY_LISTEN"), ":8554"),
		RelayAddr:   withDefault(getenv("BRIDGE_CAMERA_RELAY_ADDR"), "bridge:8554"),
		PrintStart:  getenv("BRIDGE_PRINT_START") == "1",
		Calibration: getenv("BRIDGE_CALIBRATION") == "1",
		SlicerDir:   getenv("BRIDGE_SLICER_DIR"),
		AdminListen: getenv("BRIDGE_ADMIN_LISTEN"),
	}
	if cfg.Token != "" && len(cfg.Token) < minTokenLength {
		return Config{}, fmt.Errorf("BRIDGE_TOKEN must be at least %d characters", minTokenLength)
	}
	if raw := getenv("BRIDGE_GO2RTC_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return Config{}, errors.New("BRIDGE_GO2RTC_URL must be an http(s) URL without credentials")
		}
		cfg.Go2RTC = u
	}
	sso, err := ssoFromEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	cfg.SSO = sso
	if cfg.TrustedProxies, err = trustedProxiesFromEnv(getenv); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

type Printer struct {
	Host       string `json:"host"`
	Serial     string `json:"serial"`
	AccessCode string `json:"access_code"`
}

// Validate checks the printer settings. Errors never include the access code.
func (p Printer) Validate() error {
	if err := validateHost(p.Host); err != nil {
		return err
	}
	if !serialPattern.MatchString(p.Serial) {
		return errors.New("serial must be 8-32 letters or digits")
	}
	if !accessCodePattern.MatchString(p.AccessCode) {
		return errors.New("access code must be 8 letters or digits")
	}
	return nil
}

// lanSuffixes are the hostname suffixes accepted as LAN targets.
var lanSuffixes = []string{".local", ".lan", ".home.arpa"}

// lanNets are the private address ranges the printer may live in.
var lanNets = mustCIDRs("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7", "fe80::/10")

func mustCIDRs(cidrs ...string) []*net.IPNet {
	nets := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		nets[i] = n
	}
	return nets
}

// validateHost accepts only LAN targets, so the bridge cannot be pointed at loopback, link services or the internet.
func validateHost(host string) error {
	if ip := net.ParseIP(host); ip != nil {
		// IPv4-mapped IPv6 literals are refused: they would sidestep the range check.
		if strings.Contains(host, ":") && ip.To4() != nil {
			return errHostNotLAN
		}
		for _, n := range lanNets {
			if n.Contains(ip) {
				return nil
			}
		}
		return errHostNotLAN
	}
	if !hostnamePattern.MatchString(host) {
		return errors.New("host must be an IP address or hostname")
	}
	lower := strings.ToLower(host)
	for _, suffix := range lanSuffixes {
		if strings.HasSuffix(lower, suffix) && len(lower) > len(suffix) {
			return nil
		}
	}
	return errHostNotLAN
}

var errHostNotLAN = errors.New("host must be a private LAN address or a .local, .lan or .home.arpa name")

func withDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
