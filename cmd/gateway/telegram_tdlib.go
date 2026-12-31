//go:build tdlib

package main

import (
	"strings"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/telegram"
)

// newTelegram selects the personal-account TDLib adapter when `tdlib=true`
// (or API credentials are supplied), otherwise the official Bot API adapter.
func newTelegram(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	if strings.EqualFold(cfg["tdlib"], "true") || strings.TrimSpace(cfg["api_id"]) != "" {
		return telegram.NewTDLib(accountID, cfg)
	}
	return telegram.NewBot(accountID, cfg)
}
