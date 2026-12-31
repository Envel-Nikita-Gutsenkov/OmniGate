package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	c := Default()
	if c.Server.Mode != "local" || c.Server.AdminHost != "127.0.0.1" || c.Server.AdminPort != 8787 {
		t.Fatalf("unexpected server defaults: %+v", c.Server)
	}
	if c.Server.MCPPort != 8788 || c.Server.PublicTLSPort != 8443 {
		t.Fatalf("unexpected ports: %+v", c.Server)
	}
	if c.Security.DefaultPolicy != "deny" || c.Security.ExternalProcessing || !c.Security.RequireApprovalDefault {
		t.Fatalf("unexpected security defaults: %+v", c.Security)
	}
	if c.Security.OutgoingMessages {
		t.Fatalf("outgoing messages must default off")
	}
	if c.Synchronization.Mode != "manual_refresh" {
		t.Fatalf("unexpected sync default: %q", c.Synchronization.Mode)
	}
	if !c.Storage.Encrypted || c.Storage.DataDir != "/data" {
		t.Fatalf("unexpected storage defaults: %+v", c.Storage)
	}
	if !c.Scheduler.PersistCooldowns || c.Scheduler.RequestsPerMinute != 120 {
		t.Fatalf("unexpected scheduler defaults: %+v", c.Scheduler)
	}
	if c.Relay.Enabled || !c.MCP.Enabled || c.MCP.Transport != "stdio" {
		t.Fatalf("unexpected relay/mcp defaults: %+v %+v", c.Relay, c.MCP)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
}

func TestLoadYAMLOverridesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := `server:
  mode: private_network
  admin_host: 0.0.0.0
  admin_port: 9999
security:
  require_mfa: true
  max_login_attempts: 3
storage:
  data_dir: /tmp/custom-data
  encrypted: false
scheduler:
  refresh_interval_seconds: 120
mcp:
  stdio_token: yaml-token
relay:
  enabled: true
  tunnel_secret: yaml-secret
  pairing_token: yaml-pair
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write yaml: %v", err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Server.Mode != "private_network" || c.Server.AdminHost != "0.0.0.0" || c.Server.AdminPort != 9999 {
		t.Fatalf("yaml server overrides not applied: %+v", c.Server)
	}
	if !c.Security.RequireMFA || c.Security.MaxLoginAttempts != 3 {
		t.Fatalf("yaml security overrides not applied: %+v", c.Security)
	}
	if c.Storage.DataDir != "/tmp/custom-data" || c.Storage.Encrypted {
		t.Fatalf("yaml storage overrides not applied: %+v", c.Storage)
	}
	if c.Scheduler.RefreshIntervalSeconds != 120 {
		t.Fatalf("yaml scheduler override not applied: %d", c.Scheduler.RefreshIntervalSeconds)
	}
	if c.MCP.StdioToken != "yaml-token" || c.Relay.TunnelSecret != "yaml-secret" || c.Relay.PairingToken != "yaml-pair" {
		t.Fatalf("yaml secrets not loaded: %+v %+v", c.MCP, c.Relay)
	}
	// Untouched defaults remain.
	if c.Server.MCPPort != 8788 || c.Security.DefaultPolicy != "deny" {
		t.Fatalf("defaults lost when loading yaml: %+v %+v", c.Server, c.Security)
	}

	// Missing file falls back to defaults.
	c2, err := Load(filepath.Join(dir, "does-not-exist.yaml"))
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if c2.Server.AdminPort != 8787 {
		t.Fatalf("missing file should yield defaults, got %+v", c2.Server)
	}

	// Invalid YAML fails.
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("server: [unterminated"), 0o600); err != nil {
		t.Fatalf("write bad yaml: %v", err)
	}
	if _, err := Load(badPath); err == nil {
		t.Fatalf("expected parse error for invalid yaml")
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("GATEWAY_DATA_DIR", "/tmp/env-data")
	t.Setenv("GATEWAY_ADMIN_HOST", "10.0.0.5")
	t.Setenv("GATEWAY_ADMIN_PORT", "9100")
	t.Setenv("GATEWAY_MCP_PORT", "9200")
	t.Setenv("GATEWAY_PUBLIC_MCP", "yes")
	t.Setenv("GATEWAY_RELAY_ENABLED", "true")
	t.Setenv("GATEWAY_RELAY_ENDPOINT", "wss://relay.example")
	t.Setenv("GATEWAY_RELAY_DOMAIN", "example.test")
	t.Setenv("GATEWAY_RELAY_TUNNEL_SECRET", "env-secret")
	t.Setenv("GATEWAY_RELAY_PAIRING_TOKEN", "env-pair")
	t.Setenv("GATEWAY_RELAY_FINGERPRINT", "AA:BB")
	t.Setenv("GATEWAY_TLS_CERT", "/tmp/cert.pem")
	t.Setenv("GATEWAY_TLS_KEY", "/tmp/key.pem")
	t.Setenv("GATEWAY_MCP_STDIO_TOKEN", "env-stdio")

	c, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Storage.DataDir != "/tmp/env-data" {
		t.Fatalf("data dir env: %q", c.Storage.DataDir)
	}
	if c.Server.AdminHost != "10.0.0.5" || c.Server.AdminPort != 9100 || c.Server.MCPPort != 9200 {
		t.Fatalf("server env not applied: %+v", c.Server)
	}
	if !c.Server.PublicMCP {
		t.Fatalf("GATEWAY_PUBLIC_MCP not applied")
	}
	if !c.Relay.Enabled || c.Relay.Endpoint != "wss://relay.example" || c.Relay.Domain != "example.test" ||
		c.Relay.TunnelSecret != "env-secret" || c.Relay.PairingToken != "env-pair" || c.Relay.CertFingerprint != "AA:BB" {
		t.Fatalf("relay env not applied: %+v", c.Relay)
	}
	if c.Server.TLSCertFile != "/tmp/cert.pem" || c.Server.TLSKeyFile != "/tmp/key.pem" {
		t.Fatalf("tls env not applied: %+v", c.Server)
	}
	if c.MCP.StdioToken != "env-stdio" {
		t.Fatalf("mcp token env not applied: %q", c.MCP.StdioToken)
	}
}

func TestAIModuleDefaultsAndEnv(t *testing.T) {
	c := Default()
	if c.Modules.AI.Enabled {
		t.Fatalf("AI module must be optional/disabled by default")
	}
	t.Setenv("GATEWAY_MODULE_AI_ENABLED", "true")
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.Modules.AI.Enabled {
		t.Fatalf("GATEWAY_MODULE_AI_ENABLED not applied")
	}
}

func TestTelegramSecretaryDefaultsEnvAndValidation(t *testing.T) {
	c := Default()
	sec := c.Integrations.Telegram.Secretary
	if !sec.Enabled || len(sec.AllowedUserIDs) != 1 || sec.AllowedUserIDs[0] != DefaultTelegramSecretaryUserID {
		t.Fatalf("unexpected secretary defaults: %+v", sec)
	}
	if sec.PollTimeoutSec != 30 || sec.LogRetentionDays != 30 || sec.CacheLimitMB != 100 {
		t.Fatalf("unexpected secretary limits: %+v", sec)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default secretary config should validate: %v", err)
	}
	t.Setenv("GATEWAY_TELEGRAM_ENABLED", "true")
	t.Setenv("GATEWAY_TELEGRAM_BOT_TOKEN", "unit-test-token")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_ENABLED", "true")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USER_IDS", "100000001, 42,42")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USERNAMES", "@exampleuser, exampleuser")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_POLL_TIMEOUT_SECONDS", "45")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_LOG_RETENTION_DAYS", "14")
	t.Setenv("GATEWAY_TELEGRAM_SECRETARY_CACHE_LIMIT_MB", "64")
	loaded, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ls := loaded.Integrations.Telegram.Secretary
	if !ls.Enabled || len(ls.AllowedUserIDs) != 2 || ls.AllowedUserIDs[0] != 100000001 || ls.AllowedUserIDs[1] != 42 {
		t.Fatalf("env whitelist not applied: %+v", ls.AllowedUserIDs)
	}
	if len(ls.AllowedUsernames) != 1 || ls.AllowedUsernames[0] != "exampleuser" {
		t.Fatalf("env username whitelist not applied: %+v", ls.AllowedUsernames)
	}
	if ls.PollTimeoutSec != 45 || ls.LogRetentionDays != 14 || ls.CacheLimitMB != 64 {
		t.Fatalf("env limits not applied: %+v", ls)
	}
	if loaded.Integrations.Telegram.Secretary.BotToken != "unit-test-token" {
		t.Fatalf("env token not applied")
	}
	red := loaded.Redacted()
	if red.Integrations.Telegram.Secretary.BotToken != "" {
		t.Fatalf("redacted config leaked secretary token")
	}
	for _, mutate := range []func(*TelegramSecretaryConfig){
		func(s *TelegramSecretaryConfig) { s.PollTimeoutSec = 61 },
		func(s *TelegramSecretaryConfig) { s.LogRetentionDays = 400 },
		func(s *TelegramSecretaryConfig) { s.CacheLimitMB = 5000 },
		func(s *TelegramSecretaryConfig) { s.AllowedUserIDs = []int64{0} },
		func(s *TelegramSecretaryConfig) { s.AllowedUserIDs = []int64{-5} },
	} {
		bad := Default()
		mutate(&bad.Integrations.Telegram.Secretary)
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected validation error for %+v", bad.Integrations.Telegram.Secretary)
		}
	}
}

func TestTrustedProxiesDefaultsEnvAndValidation(t *testing.T) {
	c := Default()
	if len(c.Public.TrustedProxies) != 2 || c.Public.TrustedProxies[0] != "127.0.0.0/8" || c.Public.TrustedProxies[1] != "::1/128" {
		t.Fatalf("default trusted proxies = %v, want loopback only", c.Public.TrustedProxies)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}

	t.Setenv("GATEWAY_PUBLIC_TRUSTED_PROXIES", "127.0.0.0/8, 10.20.0.1/32;172.17.0.1 192.0.2.10")
	loaded, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"127.0.0.0/8", "10.20.0.1/32", "172.17.0.1", "192.0.2.10"}
	if len(loaded.Public.TrustedProxies) != len(want) {
		t.Fatalf("env trusted proxies = %v, want %v", loaded.Public.TrustedProxies, want)
	}
	for i := range want {
		if loaded.Public.TrustedProxies[i] != want[i] {
			t.Fatalf("env trusted proxies = %v, want %v", loaded.Public.TrustedProxies, want)
		}
	}

	bad := [][]string{
		{"0.0.0.0/0"},
		{"::/0"},
		{""},
		{"10.0.0.300"},
		{"not-an-ip"},
		{"10.0.0.0/33"},
	}
	for _, entries := range bad {
		c := Default()
		c.Public.TrustedProxies = entries
		if err := c.Validate(); err == nil {
			t.Errorf("Validate accepted trusted proxies %v", entries)
		}
	}

	// An explicit empty list trusts no forwarding headers but remains valid.
	c = Default()
	c.Public.TrustedProxies = nil
	if err := c.Validate(); err != nil {
		t.Errorf("nil trusted proxies should validate: %v", err)
	}
}

func TestEnvInvalidPortIgnored(t *testing.T) {
	t.Setenv("GATEWAY_ADMIN_PORT", "not-a-number")
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Server.AdminPort != 8787 {
		t.Fatalf("invalid env port should be ignored, got %d", c.Server.AdminPort)
	}
}

func TestValidateRejectsInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"external_processing", func(c *Config) { c.Security.ExternalProcessing = true }, "external processing"},
		{"bad_server_mode", func(c *Config) { c.Server.Mode = "bogus" }, "server.mode"},
		{"admin_port_zero", func(c *Config) { c.Server.AdminPort = 0 }, "admin_port"},
		{"admin_port_high", func(c *Config) { c.Server.AdminPort = 70000 }, "admin_port"},
		{"mcp_port_low", func(c *Config) { c.Server.MCPPort = 0 }, "mcp_port"},
		{"public_admin_no_origins", func(c *Config) { c.Server.PublicAdmin = true }, "allowed_origins"},
		{"bad_sync_mode", func(c *Config) { c.Synchronization.Mode = "weird" }, "synchronization.mode"},
		{"chat_limit_zero", func(c *Config) { c.Synchronization.InitialChatLimit = 0 }, "initial_chat_limit"},
		{"chat_limit_high", func(c *Config) { c.Synchronization.InitialChatLimit = 101 }, "initial_chat_limit"},
		{"msg_limit_high", func(c *Config) { c.Synchronization.MaxMessagesPerRequest = 501 }, "max_messages_per_request"},
		{"history_concurrency", func(c *Config) { c.Scheduler.HistoryConcurrency = 9 }, "history_concurrency"},
		{"empty_data_dir", func(c *Config) { c.Storage.DataDir = "" }, "data_dir"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := Default()
			tc.mutate(&c)
			err := c.Validate()
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}

	// PublicAdmin with explicit allowed_origins is valid.
	c := Default()
	c.Server.PublicAdmin = true
	c.Server.AllowedOrigins = []string{"https://admin.example"}
	if err := c.Validate(); err != nil {
		t.Fatalf("public admin with origins should validate: %v", err)
	}

	// Validate fills safe zero-value timeouts/defaults.
	z := Default()
	z.Security.SessionTimeoutMinutes = 0
	z.Security.MaxBodyBytes = 0
	z.Server.ReadTimeoutSec = 0
	z.Server.WriteTimeoutSec = 0
	if err := z.Validate(); err != nil {
		t.Fatalf("Validate zero defaults: %v", err)
	}
	if z.Security.SessionTimeoutMinutes != 15 || z.Security.MaxBodyBytes <= 0 ||
		z.Server.ReadTimeoutSec != 15 || z.Server.WriteTimeoutSec != 60 {
		t.Fatalf("defaults not filled: %+v %+v", z.Security, z.Server)
	}
}

func TestSentryConfigEnvValidationAndRedaction(t *testing.T) {
	c := Default()
	if c.Sentry.Enabled || c.Sentry.Configured() {
		t.Fatalf("sentry must be disabled by default: %+v", c.Sentry)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}

	t.Setenv("SENTRY_AUTH_TOKEN", "unit-test-sentry-token")
	t.Setenv("SENTRY_DSN", "https://public@example.ingest.de.sentry.io/123")
	t.Setenv("SENTRY_ORG", "example-org")
	t.Setenv("SENTRY_ORG_ID", "1234567890123456")
	t.Setenv("SENTRY_PROJECT", "node")
	t.Setenv("SENTRY_PROJECT_ID", "1234567890123457")
	t.Setenv("SENTRY_REGION", "DE")
	t.Setenv("SENTRY_API_URL", "https://de.sentry.io/api/0")
	loaded, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := loaded.Sentry
	if !s.Enabled || !s.Configured() {
		t.Fatalf("sentry should auto-enable with credentials: %+v", s)
	}
	if s.Org != "example-org" || s.Project != "node" || s.OrgID != "1234567890123456" || s.ProjectID != "1234567890123457" {
		t.Fatalf("sentry metadata not applied: %+v", s)
	}
	if s.Region != "de" || s.APIURL != "https://de.sentry.io/api/0/" {
		t.Fatalf("sentry region/api not normalized: %+v", s)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatalf("valid sentry config rejected: %v", err)
	}
	red := loaded.Redacted()
	if red.Sentry.AuthToken != "" || red.Sentry.DSN != "" {
		t.Fatalf("redacted sentry leaked credentials: %+v", red.Sentry)
	}
	if s.AuthToken == "" || s.DSN == "" {
		t.Fatalf("redaction mutated original sentry config")
	}

	explicitOff := loaded
	t.Setenv("GATEWAY_SENTRY_ENABLED", "false")
	if off, err := Load(""); err != nil {
		t.Fatalf("Load explicit off: %v", err)
	} else if off.Sentry.Enabled {
		t.Fatalf("explicit disabled sentry was auto-enabled")
	}
	_ = explicitOff

	bad := Default()
	for _, mutate := range []func(*SentryConfig){
		func(s *SentryConfig) { s.Enabled = true; s.Org = "example-org"; s.Project = "node" },
		func(s *SentryConfig) { s.Enabled = true; s.Org = "bad org!"; s.Project = "node"; s.AuthToken = "x" },
		func(s *SentryConfig) {
			s.Enabled = true
			s.Org = "example-org"
			s.Project = "node"
			s.AuthToken = "x"
			s.APIURL = "http://insecure.example/api/0/"
		},
	} {
		c := bad
		mutate(&c.Sentry)
		if err := c.Validate(); err == nil {
			t.Fatalf("expected sentry validation error for %+v", c.Sentry)
		}
	}
}

func TestFortenLogConfigEnvValidationAndRedaction(t *testing.T) {
	c := Default()
	if c.FortenLog.Enabled || c.FortenLog.Configured() {
		t.Fatalf("fortenlog must be disabled by default: %+v", c.FortenLog)
	}
	if c.FortenLog.TimeoutSec != 12 {
		t.Fatalf("default fortenlog timeout = %d, want 12", c.FortenLog.TimeoutSec)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}

	t.Setenv("FORTENLOG_BASE_URL", "https://fortenlog.example/v1/")
	t.Setenv("FORTENLOG_TOKEN", "flpat_unit_test_token")
	t.Setenv("FORTENLOG_PROJECT_ID", "proj_123")
	t.Setenv("FORTENLOG_UI_URL", "https://fortenlog.example/ui/")
	t.Setenv("FORTENLOG_PROJECT_URL_TEMPLATE", "https://fortenlog.example/ui/projects/{project_id}")
	t.Setenv("FORTENLOG_ISSUE_URL_TEMPLATE", "/issues/{issue_id}")
	t.Setenv("FORTENLOG_EVENT_URL_TEMPLATE", "https://fortenlog.example/ui/e/{event_id}")
	loaded, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	fl := loaded.FortenLog
	if !fl.Enabled || !fl.Configured() {
		t.Fatalf("fortenlog should auto-enable with credentials: %+v", fl)
	}
	if fl.BaseURL != "https://fortenlog.example/v1" || fl.UIURL != "https://fortenlog.example/ui" {
		t.Fatalf("fortenlog URLs not normalized: %+v", fl)
	}
	if fl.ProjectID != "proj_123" || fl.ProjectURLTemplate == "" || fl.IssueURLTemplate != "/issues/{issue_id}" {
		t.Fatalf("fortenlog settings not applied: %+v", fl)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatalf("valid fortenlog config rejected: %v", err)
	}
	red := loaded.Redacted()
	if red.FortenLog.Token != "" {
		t.Fatalf("redacted fortenlog leaked token: %+v", red.FortenLog)
	}
	if fl.Token == "" {
		t.Fatalf("redaction mutated original fortenlog config")
	}

	t.Setenv("GATEWAY_FORTENLOG_ENABLED", "false")
	if off, err := Load(""); err != nil {
		t.Fatalf("Load explicit off: %v", err)
	} else if off.FortenLog.Enabled {
		t.Fatalf("explicit disabled fortenlog was auto-enabled")
	}

	bad := Default()
	for _, mutate := range []func(*FortenLogConfig){
		func(f *FortenLogConfig) { f.Enabled = true },
		func(f *FortenLogConfig) { f.Enabled = true; f.BaseURL = "http://insecure.example"; f.Token = "x" },
		func(f *FortenLogConfig) {
			f.Enabled = true
			f.BaseURL = "https://fortenlog.example"
			f.Token = "x"
			f.ProjectID = "bad id!"
		},
		func(f *FortenLogConfig) {
			f.Enabled = true
			f.BaseURL = "https://fortenlog.example"
			f.Token = "x"
			f.IssueURLTemplate = "/issues/{unknown}"
		},
		func(f *FortenLogConfig) {
			f.Enabled = true
			f.BaseURL = "https://fortenlog.example"
			f.Token = "x"
			f.IssueURLTemplate = "/issues/{issue_id}"
		},
	} {
		c := bad
		mutate(&c.FortenLog)
		if err := c.Validate(); err == nil {
			t.Fatalf("expected fortenlog validation error for %+v", c.FortenLog)
		}
	}
}

func TestDiagnosticsConfigDefaultsEnvAndValidation(t *testing.T) {
	c := Default()
	if !c.Diagnostics.Enabled || c.Diagnostics.MaxBytes != 256<<10 || c.Diagnostics.MaxFiles != 3 || c.Diagnostics.WindowSeconds != 600 || c.Diagnostics.FlushSeconds != 30 {
		t.Fatalf("unexpected diagnostics defaults: %+v", c.Diagnostics)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("default diagnostics config invalid: %v", err)
	}
	t.Setenv("GATEWAY_DIAG_ENABLED", "false")
	t.Setenv("GATEWAY_DIAG_LOG_PATH", "logs/diag.log")
	t.Setenv("GATEWAY_DIAG_MAX_BYTES", "65536")
	t.Setenv("GATEWAY_DIAG_MAX_FILES", "5")
	t.Setenv("GATEWAY_DIAG_WINDOW_SECONDS", "120")
	t.Setenv("GATEWAY_DIAG_FLUSH_SECONDS", "15")
	loaded, err := Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	d := loaded.Diagnostics
	if d.Enabled || d.LogPath != "logs/diag.log" || d.MaxBytes != 65536 || d.MaxFiles != 5 || d.WindowSeconds != 120 || d.FlushSeconds != 15 {
		t.Fatalf("diagnostics env not applied: %+v", d)
	}
	if got := loaded.AbsPath(d.LogPath); got != filepath.Join(loaded.Storage.DataDir, "logs/diag.log") {
		t.Fatalf("AbsPath = %q", got)
	}
	for _, mutate := range []func(*DiagnosticsConfig){
		func(d *DiagnosticsConfig) { d.MaxBytes = 100 },
		func(d *DiagnosticsConfig) { d.MaxFiles = 100 },
		func(d *DiagnosticsConfig) { d.WindowSeconds = 1 },
		func(d *DiagnosticsConfig) { d.FlushSeconds = 1 },
		func(d *DiagnosticsConfig) { d.WindowSeconds = 10; d.FlushSeconds = 60 },
	} {
		bad := Default()
		mutate(&bad.Diagnostics)
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected diagnostics validation error for %+v", bad.Diagnostics)
		}
	}
}

func TestSessionTimeoutAndRefreshInterval(t *testing.T) {
	c := Default()
	if got := c.SessionTimeout(); got.String() != "15m0s" {
		t.Fatalf("default SessionTimeout = %v, want 15m", got)
	}
	if got := c.RefreshInterval(); got.String() != "1m0s" {
		t.Fatalf("default RefreshInterval = %v, want 1m", got)
	}

	c.Security.SessionTimeoutMinutes = 45
	c.Scheduler.RefreshIntervalSeconds = 90
	if got := c.SessionTimeout(); got.String() != "45m0s" {
		t.Fatalf("custom SessionTimeout = %v, want 45m", got)
	}
	if got := c.RefreshInterval(); got.String() != "1m30s" {
		t.Fatalf("custom RefreshInterval = %v, want 90s", got)
	}

	// Redacted returns a safe structural copy.
	r := c.Redacted()
	if r.Security.SessionTimeoutMinutes != 45 || r.Scheduler.RefreshIntervalSeconds != 90 {
		t.Fatalf("Redacted altered non-secret config: %+v %+v", r.Security, r.Scheduler)
	}
	if r.AbsPath("rel.db") != "/data/rel.db" {
		t.Fatalf("AbsPath relative = %q", r.AbsPath("rel.db"))
	}
	if r.AbsPath("/tmp/abs.db") != "/tmp/abs.db" {
		t.Fatalf("AbsPath absolute = %q", r.AbsPath("/tmp/abs.db"))
	}
}

func TestRedactedStripsSecrets(t *testing.T) {
	c := Default()
	c.Relay.TunnelSecret = "super-secret-tunnel"
	c.Relay.PairingToken = "super-secret-pairing"
	c.MCP.StdioToken = "super-secret-stdio"
	c.Relay.Endpoint = "wss://relay.example"
	c.MCP.Transport = "http"

	r := c.Redacted()
	if r.Relay.TunnelSecret != "" || r.Relay.PairingToken != "" || r.MCP.StdioToken != "" {
		t.Fatalf("secrets not stripped: %+v %+v", r.Relay, r.MCP)
	}
	if r.Relay.Endpoint != "wss://relay.example" || r.MCP.Transport != "http" {
		t.Fatalf("non-secret fields altered: %+v %+v", r.Relay, r.MCP)
	}
	// Original is not mutated.
	if c.Relay.TunnelSecret == "" || c.Relay.PairingToken == "" || c.MCP.StdioToken == "" {
		t.Fatalf("Redacted mutated original config")
	}
}
