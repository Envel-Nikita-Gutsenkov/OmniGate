package netguard

import (
	"net"
	"testing"
)

func TestIPBlockedRejectsUnsafeDestinations(t *testing.T) {
	blocked := []string{
		"", "127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.1.1", "100.64.0.1", "198.18.0.1", "192.0.0.1", "240.0.0.1",
		"224.0.0.1", "0.0.0.0", "::1", "fc00::1", "fe80::1", "ff02::1",
		"2001:db8::1", "64:ff9b::1",
	}
	for _, raw := range blocked {
		var ip net.IP
		if raw != "" {
			ip = net.ParseIP(raw)
		}
		if !IPBlocked(ip) {
			t.Errorf("expected %q to be blocked", raw)
		}
	}
}

func TestIPBlockedAllowsPublicDestinations(t *testing.T) {
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		ip := net.ParseIP(raw)
		if IPBlocked(ip) {
			t.Errorf("expected %s to be allowed", raw)
		}
	}
}
