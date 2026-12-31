package modules

import (
	"context"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/storage"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Public.Enabled = true
	cfg.Public.URL = "https://mcp.example.test"
	cfg.Modules.Browser.Enabled = true
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := core.New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	return New(svc, cfg)
}

func TestDriveShareReadOnlyByDefault(t *testing.T) {
	parsed, err := ParseDriveConfig(map[string]any{
		"shares": []any{
			map[string]any{"name": "docs", "path": t.TempDir(), "max_file_mb": 4, "max_total_mb": 16},
		},
	})
	if err != nil {
		t.Fatalf("ParseDriveConfig: %v", err)
	}
	if len(parsed.Shares) != 1 || !parsed.Shares[0].ReadOnly {
		t.Fatalf("expected share to be read-only by default, got %+v", parsed.Shares)
	}
	parsed, err = ParseDriveConfig(map[string]any{
		"shares": []any{
			map[string]any{"name": "docs", "path": t.TempDir(), "read_only": false, "max_file_mb": 4, "max_total_mb": 16},
		},
	})
	if err != nil {
		t.Fatalf("ParseDriveConfig: %v", err)
	}
	if parsed.Shares[0].ReadOnly {
		t.Fatalf("explicit read_only=false must be honoured")
	}
}

func TestParseBrowserConfigListsAndEgress(t *testing.T) {
	cfg, err := ParseBrowserConfig(map[string]any{
		"list_mode":        "blacklist",
		"hosts":            []any{" Example.COM ", "example.com", "sub.example.org."},
		"egress_mode":      "bypass",
		"direct_interface": "wlp2s0",
		"direct_proxy_url": "",
		"proxy_host":       "172.17.0.2",
	})
	if err != nil {
		t.Fatalf("ParseBrowserConfig: %v", err)
	}
	if cfg.ListMode != "blacklist" {
		t.Fatalf("expected blacklist, got %q", cfg.ListMode)
	}
	if len(cfg.Hosts) != 2 || cfg.Hosts[0] != "example.com" || cfg.Hosts[1] != "sub.example.org" {
		t.Fatalf("hosts not normalized/deduped: %+v", cfg.Hosts)
	}
	if len(cfg.AllowedHosts) != 2 || cfg.AllowedHosts[0] != "example.com" {
		t.Fatalf("legacy allowed_hosts must mirror hosts: %+v", cfg.AllowedHosts)
	}
	if cfg.EgressMode != "direct" || cfg.DirectInterface != "wlp2s0" {
		t.Fatalf("egress not normalized: mode=%q iface=%q", cfg.EgressMode, cfg.DirectInterface)
	}
	if cfg.ProxyHost != "172.17.0.2" {
		t.Fatalf("proxy_host not kept: %q", cfg.ProxyHost)
	}

	legacy, err := ParseBrowserConfig(map[string]any{"allowed_hosts": []any{"Legacy.Example"}})
	if err != nil {
		t.Fatalf("legacy allowed_hosts: %v", err)
	}
	if legacy.ListMode != "allowlist" || legacy.EgressMode != "default" {
		t.Fatalf("expected allowlist/default defaults, got %q/%q", legacy.ListMode, legacy.EgressMode)
	}
	if len(legacy.Hosts) != 1 || legacy.Hosts[0] != "legacy.example" {
		t.Fatalf("legacy hosts not imported: %+v", legacy.Hosts)
	}

	directProxy, err := ParseBrowserConfig(map[string]any{
		"egress_mode": "direct", "direct_proxy_url": "http://172.17.0.1:8898",
	})
	if err != nil || directProxy.EgressMode != "direct" {
		t.Fatalf("direct proxy config: %v (mode=%q)", err, directProxy.EgressMode)
	}
}

func TestParseBrowserConfigRejectsInvalidListsAndEgress(t *testing.T) {
	bad := []map[string]any{
		{"list_mode": "greylist"},
		{"hosts": []any{"example.com/path"}},
		{"egress_mode": "vpn-only"},
		{"egress_mode": "direct"},
		{"egress_mode": "direct", "direct_interface": "."},
		{"egress_mode": "direct", "direct_interface": "an-interface-name-way-too-long"},
		{"egress_mode": "direct", "direct_proxy_url": "https://172.17.0.1:8898"},
		{"egress_mode": "direct", "direct_proxy_url": "http://user:pass@172.17.0.1:8898"},
		{"egress_mode": "direct", "direct_proxy_url": "http://172.17.0.1:8898/path"},
		{"egress_mode": "direct", "direct_proxy_url": "http://172.17.0.1:8898?x=1"},
		{"proxy_host": "not-an-ip"},
	}
	for _, in := range bad {
		if _, err := ParseBrowserConfig(in); err == nil {
			t.Errorf("ParseBrowserConfig(%v) must fail", in)
		}
	}
}

func TestModuleTokenLifecycle(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	st, err := m.Get(ctx, Browser)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if st.HasToken || st.Enabled {
		t.Fatalf("fresh module must have no token and be disabled: %+v", st)
	}
	if _, err := m.Set(ctx, Browser, true, map[string]any{"max_timeout_sec": 20}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	tok, err := m.RotateToken(ctx, Browser)
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if !m.VerifyCredential(ctx, Browser, tok) {
		t.Fatalf("rotated token must verify")
	}
	if m.VerifyCredential(ctx, Drive, tok) {
		t.Fatalf("token must not verify for another module")
	}
	if _, err := m.Active(ctx, Browser); err != nil {
		t.Fatalf("Active after enable: %v", err)
	}
	if _, err := m.RotateToken(ctx, Browser); err != nil {
		t.Fatalf("rotate again: %v", err)
	}
	if m.VerifyCredential(ctx, Browser, tok) {
		t.Fatalf("old token must stop verifying after rotation")
	}
	if err := m.RevokeToken(ctx, Browser); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := m.Active(ctx, Browser); err == nil {
		t.Fatalf("module without token must not be active")
	}
	if err := m.RevokeToken(ctx, "unknown"); err == nil {
		t.Fatalf("unknown module must fail")
	}
}
