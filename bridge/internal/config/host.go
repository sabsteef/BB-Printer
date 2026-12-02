package config

import "net"

// ValidateHost reports whether host is an acceptable printer target: a private LAN address
// or a .local, .lan or .home.arpa name.
func ValidateHost(host string) error { return validateHost(host) }

// IsLANIP reports whether ip is in a private range the printer may live in. Use it on the
// resolved address of a hostname at dial time, since a name can be pointed anywhere.
func IsLANIP(ip net.IP) bool {
	for _, n := range lanNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
