package browser

import (
	"context"
	"errors"
	"net"
	"testing"

	"private-gateway/internal/modules"
)

func TestValidateURLSecurity(t *testing.T) {
	ctx := context.Background()
	cfg := modules.DefaultBrowserConfig()
	// Resolve localhost names to loopback to exercise SSRF blocking.
	bad := []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"chrome://settings",
		"data:text/html,hi",
		"http://user:pass@example.com/",
		"http://127.0.0.1/",
		"http://[::1]/",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"ftp://example.com/",
	}
	for _, raw := range bad {
		if _, err := validateURL(ctx, cfg, raw); err == nil {
			t.Errorf("validateURL(%q) must fail with default config", raw)
		}
	}
	// A public literal IP avoids depending on DNS in unit tests.
	if _, err := validateURL(ctx, cfg, "https://8.8.8.8/path?q=1"); err != nil {
		t.Errorf("public https URL rejected: %v", err)
	}
	cfg.AllowedHosts = []string{"example.com", "127.0.0.1"}
	if _, err := validateURL(ctx, cfg, "https://example.com/"); err != nil {
		t.Errorf("allowed host rejected: %v", err)
	}
	if _, err := validateURL(ctx, cfg, "https://evil.example.com.attacker.test/"); err == nil {
		t.Errorf("host outside allowlist must be rejected")
	}
	cfg.AllowPrivateNetwork = true
	if _, err := validateURL(ctx, cfg, "http://127.0.0.1:8080/"); err != nil {
		t.Errorf("loopback should be allowed only with explicit opt-in: %v", err)
	}
}

func TestHostPolicyAllowlistAndBlocklist(t *testing.T) {
	ctx := context.Background()

	allow := modules.DefaultBrowserConfig()
	allow.AllowPrivateNetwork = true
	allow.ListMode = "allowlist"
	allow.Hosts = []string{"example.com"}
	for _, raw := range []string{"https://example.com/", "https://sub.example.com/path"} {
		if _, err := validateURL(ctx, allow, raw); err != nil {
			t.Errorf("allowlisted %q rejected: %v", raw, err)
		}
	}
	if _, err := validateURL(ctx, allow, "https://other.example.net/"); err == nil {
		t.Errorf("host outside allowlist must be rejected")
	}

	deny := modules.DefaultBrowserConfig()
	deny.AllowPrivateNetwork = true
	deny.ListMode = "blacklist"
	deny.Hosts = []string{"example.com"}
	if _, err := validateURL(ctx, deny, "https://example.com/"); err == nil {
		t.Errorf("blacklisted host must be rejected")
	}
	if _, err := validateURL(ctx, deny, "https://sub.example.com/"); err == nil {
		t.Errorf("blacklisted suffix must be rejected")
	}
	if _, err := validateURL(ctx, deny, "https://other.example.net/"); err != nil {
		t.Errorf("host outside blocklist must be allowed: %v", err)
	}

	empty := modules.DefaultBrowserConfig()
	empty.AllowPrivateNetwork = true
	if _, err := validateURL(ctx, empty, "https://anything.example.net/"); err != nil {
		t.Errorf("empty allowlist must allow public hosts: %v", err)
	}
}

func TestProxyDestinationPolicy(t *testing.T) {
	ctx := context.Background()
	p := &localProxy{}

	cfg := modules.DefaultBrowserConfig()
	cfg.ListMode = "blacklist"
	cfg.Hosts = []string{"blocked.example"}
	if _, err := p.dialDestination(ctx, cfg, "blocked.example", "443"); !errors.Is(err, errProxyPolicy) {
		t.Errorf("blocklisted destination must fail with policy error, got %v", err)
	}

	cfg = modules.DefaultBrowserConfig()
	if _, err := p.dialDestination(ctx, cfg, "127.0.0.1", "80"); !errors.Is(err, errProxyPolicy) {
		t.Errorf("loopback destination must fail with policy error, got %v", err)
	}
	if _, err := p.dialDestination(ctx, cfg, "10.0.0.1", "80"); !errors.Is(err, errProxyPolicy) {
		t.Errorf("private destination must fail with policy error, got %v", err)
	}

	cfg.AllowPrivateNetwork = true
	cfg.Hosts = []string{"127.0.0.1"}
	conn, err := p.dialDestination(ctx, cfg, "127.0.0.1", "1")
	if conn != nil {
		_ = conn.Close()
	}
	if errors.Is(err, errProxyPolicy) {
		t.Errorf("private destination with opt-in must not fail policy: %v", err)
	}
}

func TestIPBlockedRanges(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.169.254", "::1", "fc00::1", "fe80::1", "0.0.0.0"} {
		if !ipBlocked(net.ParseIP(s)) {
			t.Errorf("ip %s should be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if ipBlocked(net.ParseIP(s)) {
			t.Errorf("ip %s should be allowed", s)
		}
	}
}
