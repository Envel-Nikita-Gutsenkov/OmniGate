package main

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestValidIface(t *testing.T) {
	for _, name := range []string{"wlp2s0", "eth0", "wg0", "br-abc123"} {
		if !validIface(name) {
			t.Errorf("interface %q must be accepted", name)
		}
	}
	for _, name := range []string{"", ".", "..", "too-long-interface-name", "with space", "with/slash"} {
		if validIface(name) {
			t.Errorf("interface %q must be rejected", name)
		}
	}
}

func TestValidHostAndSplitTarget(t *testing.T) {
	for _, host := range []string{"example.com", "sub.example.com", "203.0.113.10", "2001:db8::1", "my_host"} {
		if !validHost(host) {
			t.Errorf("host %q must be accepted", host)
		}
	}
	for _, host := range []string{"", "bad host", "http://example.com", "example.com/path", "user@example.com"} {
		if validHost(host) {
			t.Errorf("host %q must be rejected", host)
		}
	}
	host, port, err := splitTarget("[2001:db8::1]:443")
	if err != nil || host != "2001:db8::1" || port != "443" {
		t.Fatalf("splitTarget ipv6: host=%q port=%q err=%v", host, port, err)
	}
	host, port, err = splitTarget("Example.COM.:8443")
	if err != nil || host != "example.com" || port != "8443" {
		t.Fatalf("splitTarget hostname: host=%q port=%q err=%v", host, port, err)
	}
}

func TestDialTargetBlocksPrivate(t *testing.T) {
	ctx := context.Background()
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "::1"} {
		if _, err := dialTarget(ctx, "", host, "80"); !errors.Is(err, errPolicy) {
			t.Errorf("target %s must be blocked with policy error, got %v", host, err)
		}
	}
	// A blocked IP literal returns before any socket is opened.
	if ip := net.ParseIP("127.0.0.1"); ip == nil {
		t.Fatal("failed to parse test IP")
	}
}
