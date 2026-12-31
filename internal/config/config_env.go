// Package config loads and validates gateway configuration from YAML and environment.
package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

func applyDiagnosticsEnv(c *Config) {
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_ENABLED")); v != "" {
		c.Diagnostics.Enabled = parseBool(v)
	}
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_LOG_PATH")); v != "" {
		c.Diagnostics.LogPath = v
	}
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_MAX_BYTES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Diagnostics.MaxBytes = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_MAX_FILES")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Diagnostics.MaxFiles = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_WINDOW_SECONDS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Diagnostics.WindowSeconds = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("GATEWAY_DIAG_FLUSH_SECONDS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Diagnostics.FlushSeconds = n
		}
	}
}

// applyVKEnv reads VK bootstrap settings from GATEWAY_VK_* (primary) or VK_*
// environment names. Secrets stay in the process environment.
func applyVKEnv(c *Config) {
	pick := func(names ...string) string {
		for _, name := range names {
			if v := strings.TrimSpace(os.Getenv(name)); v != "" {
				return v
			}
		}
		return ""
	}
	if v := pick("GATEWAY_VK_ENABLED", "VK_ENABLED"); v != "" {
		c.Integrations.VK.Enabled = parseBool(v)
	}
	if v := pick("GATEWAY_VK_ACCESS_TOKEN", "VK_ACCESS_TOKEN"); v != "" {
		c.Integrations.VK.AccessToken = v
	}
	if v := pick("GATEWAY_VK_GROUP_ID", "VK_GROUP_ID"); v != "" {
		c.Integrations.VK.GroupID = v
	}
	if v := pick("GATEWAY_VK_CONFIRMATION", "VK_CONFIRMATION"); v != "" {
		c.Integrations.VK.Confirmation = v
	}
	if os.Getenv("GATEWAY_VK_ENABLED") == "" && os.Getenv("VK_ENABLED") == "" && c.Integrations.VK.Configured() {
		c.Integrations.VK.Enabled = true
	}
}

// applySentryEnv reads Sentry settings from SENTRY_* (as used by the
// deployment .env) and GATEWAY_SENTRY_* overrides. Secret values stay in the
// process environment and are never echoed in logs or API responses.
func applySentryEnv(c *Config) {
	pick := func(names ...string) string {
		for _, name := range names {
			if v := strings.TrimSpace(os.Getenv(name)); v != "" {
				return v
			}
		}
		return ""
	}
	if v := pick("GATEWAY_SENTRY_ENABLED", "SENTRY_ENABLED"); v != "" {
		c.Sentry.Enabled = parseBool(v)
	}
	if v := pick("GATEWAY_SENTRY_ORG", "SENTRY_ORG"); v != "" {
		c.Sentry.Org = v
	}
	if v := pick("GATEWAY_SENTRY_ORG_ID", "SENTRY_ORG_ID"); v != "" {
		c.Sentry.OrgID = v
	}
	if v := pick("GATEWAY_SENTRY_PROJECT", "SENTRY_PROJECT"); v != "" {
		c.Sentry.Project = v
	}
	if v := pick("GATEWAY_SENTRY_PROJECT_ID", "SENTRY_PROJECT_ID"); v != "" {
		c.Sentry.ProjectID = v
	}
	if v := pick("GATEWAY_SENTRY_REGION", "SENTRY_REGION"); v != "" {
		c.Sentry.Region = strings.ToLower(v)
	}
	if v := pick("GATEWAY_SENTRY_API_URL", "SENTRY_API_URL"); v != "" {
		c.Sentry.APIURL = strings.TrimRight(v, "/") + "/"
	}
	if v := pick("GATEWAY_SENTRY_AUTH_TOKEN", "SENTRY_AUTH_TOKEN"); v != "" {
		c.Sentry.AuthToken = v
	}
	if v := pick("GATEWAY_SENTRY_DSN", "SENTRY_DSN"); v != "" {
		c.Sentry.DSN = v
	}
	// Auto-enable the lookup when credentials are supplied and no explicit
	// switch disabled it.
	if os.Getenv("GATEWAY_SENTRY_ENABLED") == "" && os.Getenv("SENTRY_ENABLED") == "" && c.Sentry.Configured() {
		c.Sentry.Enabled = true
	}
}

// applyFortenLogEnv reads FortenLog settings from GATEWAY_FORTENLOG_* (primary)
// or FORTENLOG_* environment names. The API token stays in the process
// environment and is never echoed in logs or API responses.
func applyFortenLogEnv(c *Config) {
	pick := func(names ...string) string {
		for _, name := range names {
			if v := strings.TrimSpace(os.Getenv(name)); v != "" {
				return v
			}
		}
		return ""
	}
	if v := pick("GATEWAY_FORTENLOG_ENABLED", "FORTENLOG_ENABLED"); v != "" {
		c.FortenLog.Enabled = parseBool(v)
	}
	if v := pick("GATEWAY_FORTENLOG_BASE_URL", "FORTENLOG_BASE_URL"); v != "" {
		c.FortenLog.BaseURL = v
	}
	if v := pick("GATEWAY_FORTENLOG_TOKEN", "FORTENLOG_TOKEN"); v != "" {
		c.FortenLog.Token = v
	}
	if v := pick("GATEWAY_FORTENLOG_PROJECT_ID", "FORTENLOG_PROJECT_ID"); v != "" {
		c.FortenLog.ProjectID = v
	}
	if v := pick("GATEWAY_FORTENLOG_TIMEOUT_SECONDS", "FORTENLOG_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.FortenLog.TimeoutSec = n
		}
	}
	if v := pick("GATEWAY_FORTENLOG_UI_URL", "FORTENLOG_UI_URL"); v != "" {
		c.FortenLog.UIURL = v
	}
	if v := pick("GATEWAY_FORTENLOG_PROJECT_URL_TEMPLATE", "FORTENLOG_PROJECT_URL_TEMPLATE"); v != "" {
		c.FortenLog.ProjectURLTemplate = v
	}
	if v := pick("GATEWAY_FORTENLOG_ISSUE_URL_TEMPLATE", "FORTENLOG_ISSUE_URL_TEMPLATE"); v != "" {
		c.FortenLog.IssueURLTemplate = v
	}
	if v := pick("GATEWAY_FORTENLOG_EVENT_URL_TEMPLATE", "FORTENLOG_EVENT_URL_TEMPLATE"); v != "" {
		c.FortenLog.EventURLTemplate = v
	}
	// Auto-enable the lookup when credentials are supplied and no explicit
	// switch disabled it.
	if os.Getenv("GATEWAY_FORTENLOG_ENABLED") == "" && os.Getenv("FORTENLOG_ENABLED") == "" && c.FortenLog.Configured() {
		c.FortenLog.Enabled = true
	}
}

// splitList splits a comma/semicolon/whitespace separated list, dropping empty
// entries while preserving order.
func splitList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// validateTrustedProxies rejects malformed IP/CIDR entries and catch-all
// prefixes (0.0.0.0/0, ::/0), which would make forwarding headers trustable
// from any public peer.
func validateTrustedProxies(entries []string) error {
	if len(entries) > 64 {
		return fmt.Errorf("public.trusted_proxies has too many entries (max 64)")
	}
	for _, raw := range entries {
		e := strings.TrimSpace(raw)
		if e == "" {
			return fmt.Errorf("public.trusted_proxies contains an empty entry")
		}
		if strings.Contains(e, "/") {
			ip, ipnet, err := net.ParseCIDR(e)
			if err != nil || ip == nil {
				return fmt.Errorf("invalid public.trusted_proxies entry %q", raw)
			}
			if ones, _ := ipnet.Mask.Size(); ones == 0 {
				return fmt.Errorf("public.trusted_proxies entry %q must not be a catch-all prefix", raw)
			}
			continue
		}
		if net.ParseIP(e) == nil {
			return fmt.Errorf("invalid public.trusted_proxies entry %q", raw)
		}
	}
	return nil
}

// parseIDList parses a comma/space separated list of positive Telegram user
// ids, deduplicating while preserving order.
func parseIDList(s string) ([]int64, bool) {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 {
		return nil, false
	}
	out := make([]int64, 0, len(fields))
	seen := map[int64]bool{}
	for _, f := range fields {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil || n <= 0 {
			return nil, false
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, true
}

func normalizeTelegramUsername(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
}

func validTelegramUsername(name string) bool {
	if len(name) < 5 || len(name) > 32 {
		return false
	}
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_') {
			return false
		}
	}
	return true
}

func parseTelegramUsernames(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		name := normalizeTelegramUsername(f)
		if !validTelegramUsername(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
