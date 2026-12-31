// Package config loads and validates gateway configuration from YAML and environment.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Load reads YAML (if present) over defaults, then applies environment overrides.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				return cfg, fmt.Errorf("read config: %w", err)
			}
		} else if err := yaml.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("parse config: %w", err)
		}
	}
	applyEnv(&cfg)
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func applyEnv(c *Config) {
	if v := os.Getenv("GATEWAY_DATA_DIR"); v != "" {
		c.Storage.DataDir = v
	}
	if v := os.Getenv("GATEWAY_ADMIN_HOST"); v != "" {
		c.Server.AdminHost = v
	}
	if v := os.Getenv("GATEWAY_ADMIN_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			c.Server.AdminPort = p
		}
	}
	if v := os.Getenv("GATEWAY_MCP_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil {
			c.Server.MCPPort = p
		}
	}
	if v := os.Getenv("GATEWAY_PUBLIC_ADMIN"); v != "" {
		c.Server.PublicAdmin = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_PUBLIC_MCP"); v != "" {
		c.Server.PublicMCP = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_RELAY_ENABLED"); v != "" {
		c.Relay.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_RELAY_ENDPOINT"); v != "" {
		c.Relay.Endpoint = v
	}
	if v := os.Getenv("GATEWAY_RELAY_DOMAIN"); v != "" {
		c.Relay.Domain = v
	}
	if v := os.Getenv("GATEWAY_RELAY_TUNNEL_SECRET"); v != "" {
		c.Relay.TunnelSecret = v
	}
	if v := os.Getenv("GATEWAY_RELAY_PAIRING_TOKEN"); v != "" {
		c.Relay.PairingToken = v
	}
	if v := os.Getenv("GATEWAY_RELAY_FINGERPRINT"); v != "" {
		c.Relay.CertFingerprint = v
	}
	if v := os.Getenv("GATEWAY_TLS_CERT"); v != "" {
		c.Server.TLSCertFile = v
	}
	if v := os.Getenv("GATEWAY_TLS_KEY"); v != "" {
		c.Server.TLSKeyFile = v
	}
	if v := os.Getenv("GATEWAY_MCP_STDIO_TOKEN"); v != "" {
		c.MCP.StdioToken = v
	}
	if v := os.Getenv("GATEWAY_VK_ENABLED"); v != "" {
		c.Integrations.VK.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_VK_ACCESS_TOKEN"); v != "" {
		c.Integrations.VK.AccessToken = strings.TrimSpace(v)
	}
	if v := os.Getenv("GATEWAY_VK_GROUP_ID"); v != "" {
		c.Integrations.VK.GroupID = strings.TrimSpace(v)
	}
	if v := os.Getenv("GATEWAY_VK_CONFIRMATION"); v != "" {
		c.Integrations.VK.Confirmation = strings.TrimSpace(v)
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_ENABLED"); v != "" {
		c.Integrations.Telegram.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_BOT_TOKEN"); v != "" {
		c.Integrations.Telegram.Secretary.BotToken = strings.TrimSpace(v)
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_ENABLED"); v != "" {
		c.Integrations.Telegram.Secretary.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USER_IDS"); v != "" {
		if ids, ok := parseIDList(v); ok {
			c.Integrations.Telegram.Secretary.AllowedUserIDs = ids
		}
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USERNAMES"); v != "" {
		c.Integrations.Telegram.Secretary.AllowedUsernames = parseTelegramUsernames(v)
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_POLL_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			c.Integrations.Telegram.Secretary.PollTimeoutSec = n
		}
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_LOG_RETENTION_DAYS"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			c.Integrations.Telegram.Secretary.LogRetentionDays = n
		}
	}
	if v := os.Getenv("GATEWAY_TELEGRAM_SECRETARY_CACHE_LIMIT_MB"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			c.Integrations.Telegram.Secretary.CacheLimitMB = n
		}
	}
	if v := os.Getenv("GATEWAY_PUBLIC_ENABLED"); v != "" {
		c.Public.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_PUBLIC_LISTEN_ADDR"); v != "" {
		c.Public.ListenAddr = v
	}
	if v := os.Getenv("GATEWAY_PUBLIC_URL"); v != "" {
		c.Public.URL = v
	}
	if v := os.Getenv("GATEWAY_PUBLIC_HOST"); v != "" {
		c.Public.Host = v
	}
	if v := os.Getenv("GATEWAY_PUBLIC_TLS_CERT"); v != "" {
		c.Public.TLSCertFile = v
	}
	if v := os.Getenv("GATEWAY_PUBLIC_TLS_KEY"); v != "" {
		c.Public.TLSKeyFile = v
	}
	if v := os.Getenv("GATEWAY_PUBLIC_TRUSTED_PROXIES"); v != "" {
		c.Public.TrustedProxies = splitList(v)
	}
	if v := os.Getenv("GATEWAY_OAUTH_ENABLED"); v != "" {
		c.OAuth.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_OAUTH_ALLOW_DYNAMIC_REGISTRATION"); v != "" {
		c.OAuth.AllowDynamicRegistration = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_OAUTH_REQUIRE_MFA"); v != "" {
		c.OAuth.RequireMFA = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_OAUTH_ACCESS_TOKEN_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.OAuth.AccessTokenMinutes = n
		}
	}
	if v := os.Getenv("GATEWAY_OAUTH_REFRESH_TOKEN_DAYS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.OAuth.RefreshTokenDays = n
		}
	}
	if v := os.Getenv("GATEWAY_OAUTH_CODE_MINUTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.OAuth.CodeMinutes = n
		}
	}
	if v := os.Getenv("GATEWAY_MODULE_BROWSER_ENABLED"); v != "" {
		c.Modules.Browser.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_MODULE_DRIVE_ENABLED"); v != "" {
		c.Modules.Drive.Enabled = parseBool(v)
	}
	if v := os.Getenv("GATEWAY_MODULE_AI_ENABLED"); v != "" {
		c.Modules.AI.Enabled = parseBool(v)
	}
	applySentryEnv(c)
	applyFortenLogEnv(c)
	applyVKEnv(c)
	applyDiagnosticsEnv(c)
}

// applyDiagnosticsEnv reads GATEWAY_DIAG_* overrides for the rotating
// diagnostics log.
