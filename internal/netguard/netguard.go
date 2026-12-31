// Package netguard holds shared network safety helpers used by the browser
// module's internal egress proxy and the optional host-network egress sidecar.
package netguard

import "net"

var blockedCIDRs = func() []*net.IPNet {
	var out []*net.IPNet
	for _, cidr := range []string{
		"100.64.0.0/10", // carrier-grade NAT
		"198.18.0.0/15", // benchmarking
		"192.0.0.0/24",  // IETF protocol assignments
		"240.0.0.0/4",   // reserved
		"64:ff9b::/96",  // NAT64
		"2001:db8::/32", // documentation
	} {
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

// IPBlocked reports whether an address is private, loopback, link-local,
// multicast, unspecified or otherwise unsuitable as an outbound destination.
func IPBlocked(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
