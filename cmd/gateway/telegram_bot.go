//go:build !tdlib

package main

import (
	"errors"
	"strings"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/telegram"
)

// newTelegram creates the official Telegram Bot API adapter. Personal-account
// TDLib support is only present in binaries built with `-tags tdlib`.
func newTelegram(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	if strings.EqualFold(cfg["tdlib"], "true") || strings.TrimSpace(cfg["api_id"]) != "" {
		return nil, errors.New("personal Telegram (TDLib) adapter is not built into this binary; use the official bot token adapter or build with -tags tdlib")
	}
	return telegram.NewBot(accountID, cfg)
}
