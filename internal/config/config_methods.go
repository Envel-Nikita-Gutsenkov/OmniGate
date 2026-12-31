// Package config loads and validates gateway configuration from YAML and environment.
package config

import (
	"path/filepath"
	"time"
)

func (c Config) AbsPath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.Storage.DataDir, p)
}

func (c Config) SessionTimeout() time.Duration {
	return time.Duration(c.Security.SessionTimeoutMinutes) * time.Minute
}

func (c Config) RefreshInterval() time.Duration {
	return time.Duration(c.Scheduler.RefreshIntervalSeconds) * time.Second
}

// Redacted returns a copy safe for export/display: secrets omitted.
func (c Config) Redacted() Config {
	out := c
	out.Relay.TunnelSecret = ""
	out.Relay.PairingToken = ""
	out.MCP.StdioToken = ""
	out.Integrations.Telegram.Secretary.BotToken = ""
	out.Integrations.VK.AccessToken = ""
	out.Integrations.VK.Confirmation = ""
	out.Sentry.AuthToken = ""
	out.Sentry.DSN = ""
	out.FortenLog.Token = ""
	return out
}
