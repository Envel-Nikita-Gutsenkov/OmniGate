package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

// VKStats is a read-only summary of the configured VK community bot account.
// The community access token is only reported as a boolean.
type VKStats struct {
	Configured     bool                 `json:"configured"`
	AccountID      string               `json:"account_id,omitempty"`
	Name           string               `json:"name,omitempty"`
	Status         string               `json:"status,omitempty"`
	AuthState      string               `json:"auth_state,omitempty"`
	GroupID        string               `json:"group_id,omitempty"`
	APIVersion     string               `json:"api_version,omitempty"`
	TokenSet       bool                 `json:"token_set"`
	DisplayName    string               `json:"display_name,omitempty"`
	Username       string               `json:"username,omitempty"`
	CachedChats    int64                `json:"cached_chats"`
	CachedMessages int64                `json:"cached_messages"`
	LastMessage    *TelegramLastMessage `json:"last_message,omitempty"`
	Error          string               `json:"error,omitempty"`
}

// VKConfigInput is the admin-supplied configuration for the VK community bot.
// A blank AccessToken on an existing account keeps the stored token.
type VKConfigInput struct {
	AccountID   string
	Name        string
	GroupID     string
	AccessToken string
	APIVersion  string
}

func validVKVersion(s string) bool {
	if s == "" || len(s) > 16 {
		return false
	}
	hasDigit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case r == '.':
		default:
			return false
		}
	}
	return hasDigit
}

func validVKToken(s string) bool {
	if s == "" || len(s) > 512 {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n")
}

// ensureVKAccount bootstraps a VK community bot account from environment /
// config credentials when no VK account exists yet. The token is stored
// encrypted in the account config exactly like a UI-saved token.
func (s *Service) ensureVKAccount(ctx context.Context) {
	vkCfg := s.Cfg.Integrations.VK
	if !vkCfg.Enabled || !vkCfg.Configured() || s.Registry == nil || !s.Registry.Has("vk") {
		return
	}
	token := strings.TrimSpace(vkCfg.AccessToken)
	groupID := strings.TrimSpace(vkCfg.GroupID)
	n, err := strconv.ParseInt(groupID, 10, 64)
	if err != nil || n <= 0 || !validVKToken(token) {
		return
	}
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if acc.Messenger == "vk" {
			return
		}
	}
	cfg := map[string]string{"access_token": token, "group_id": groupID}
	raw, _ := json.Marshal(cfg)
	enc, err := s.Store.Encrypt(string(raw))
	if err != nil {
		return
	}
	id := "vk-" + randomHex(6)
	now := time.Now().Unix()
	if _, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO accounts(id, messenger, name, enabled, locked, config_enc, status, auth_state, created_at, updated_at)
		 VALUES(?,?,?,1,0,?,?,?,?,?)`,
		id, "vk", "VK Community", enc, "disconnected", string(adapters.AuthUnauthenticated), now, now); err != nil {
		slog.Warn("bootstrap vk account failed", "error", err)
	}
}

// VKCallbackReply returns the plain VK Callback API response body for an
// incoming callback request. Only the confirmation handshake is supported;
// messages continue to arrive over Bots Long Poll. It returns ok=false when
// the request targets a different community or no confirmation string is set.
func (s *Service) VKCallbackReply(eventType, groupID string) (string, bool) {
	vkCfg := s.Cfg.Integrations.VK
	groupID = strings.TrimSpace(groupID)
	if groupID != "" && strings.TrimSpace(vkCfg.GroupID) != "" && groupID != strings.TrimSpace(vkCfg.GroupID) {
		return "", false
	}
	if strings.EqualFold(strings.TrimSpace(eventType), "confirmation") {
		code := strings.TrimSpace(vkCfg.Confirmation)
		if code == "" {
			return "", false
		}
		return code, true
	}
	return "ok", true
}

// SaveVKConfig creates or updates the VK community bot account. The token and
// group id are stored encrypted in the account config; a blank token on an
// existing account keeps the previously stored one.
func (s *Service) SaveVKConfig(ctx context.Context, in VKConfigInput) (Account, error) {
	groupID := strings.TrimSpace(in.GroupID)
	n, err := strconv.ParseInt(groupID, 10, 64)
	if err != nil || n <= 0 {
		return Account{}, errors.New("group_id must be a positive integer")
	}
	token := strings.TrimSpace(in.AccessToken)
	if token != "" && !validVKToken(token) {
		return Account{}, errors.New("access_token is invalid or too long")
	}
	version := strings.TrimSpace(in.APIVersion)
	if version != "" && !validVKVersion(version) {
		return Account{}, errors.New("api_version is invalid")
	}
	name := strings.TrimSpace(in.Name)

	var existing *Account
	if id := strings.TrimSpace(in.AccountID); id != "" {
		acc, err := s.GetAccount(ctx, id)
		if err != nil {
			return Account{}, err
		}
		if acc.Messenger != "vk" {
			return Account{}, errors.New("account is not a VK account")
		}
		existing = &acc
	} else {
		accounts, err := s.ListAccounts(ctx)
		if err != nil {
			return Account{}, err
		}
		for i := range accounts {
			if accounts[i].Messenger != "vk" {
				continue
			}
			if existing == nil || (existing.Status == "error" && accounts[i].Status != "error") {
				acc := accounts[i]
				existing = &acc
			}
			if accounts[i].Status != "error" {
				break
			}
		}
	}

	if existing == nil {
		if token == "" {
			return Account{}, errors.New("access_token is required")
		}
		if name == "" {
			name = "VK Community"
		}
		cfg := map[string]string{"access_token": token, "group_id": groupID}
		if version != "" {
			cfg["api_version"] = version
		}
		return s.CreateAccount(ctx, "vk", name, cfg)
	}

	cfg := make(map[string]string, len(existing.Config)+3)
	for k, v := range existing.Config {
		cfg[k] = v
	}
	cfg["group_id"] = groupID
	if token != "" {
		cfg["access_token"] = token
	}
	if version != "" {
		cfg["api_version"] = version
	}
	if !validVKToken(strings.TrimSpace(cfg["access_token"])) {
		return Account{}, errors.New("access_token is required")
	}
	if name == "" {
		name = existing.Name
	}
	return s.UpdateAccount(ctx, existing.ID, &name, nil, nil, cfg)
}

// VKStats collects dashboard statistics for the configured VK community bot,
// or a zero value when none exists.
func (s *Service) VKStats(ctx context.Context) VKStats {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return VKStats{Error: err.Error()}
	}
	var acc, fallback *Account
	for i := range accounts {
		if accounts[i].Messenger != "vk" {
			continue
		}
		if fallback == nil {
			fallback = &accounts[i]
		}
		if accounts[i].Status != "error" && accounts[i].AuthState != string(adapters.AuthError) {
			acc = &accounts[i]
			break
		}
	}
	if acc == nil {
		acc = fallback
	}
	if acc == nil {
		return VKStats{}
	}
	st := VKStats{
		Configured: true,
		AccountID:  acc.ID,
		Name:       acc.Name,
		Status:     acc.Status,
		AuthState:  acc.AuthState,
		GroupID:    strings.TrimSpace(acc.Config["group_id"]),
		APIVersion: strings.TrimSpace(acc.Config["api_version"]),
		TokenSet:   strings.TrimSpace(acc.Config["access_token"]) != "",
	}
	if a, aerr := s.GetAdapter(acc.ID); aerr == nil {
		st.AuthState = string(a.AuthState())
		status := "pending_auth"
		switch a.AuthState() {
		case adapters.AuthReady:
			status = "connected"
		case adapters.AuthError:
			status = "error"
		}
		st.Status = status
		if a.AuthState() == adapters.AuthReady {
			ictx, cancel := context.WithTimeout(ctx, 3*time.Second)
			if info, ierr := a.GetAccountInfo(ictx); ierr == nil {
				st.Username = info.Username
				st.DisplayName = info.DisplayName
			}
			cancel()
		}
	} else if acc.Enabled && !acc.Locked {
		st.Error = "adapter is not running"
	}
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats WHERE account_id=?`, acc.ID).Scan(&st.CachedChats)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=?`, acc.ID).Scan(&st.CachedMessages)
	var raw string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT data_json FROM messages WHERE account_id=? ORDER BY date_col DESC, message_id DESC LIMIT 1`, acc.ID).Scan(&raw); err == nil {
		var m adapters.Message
		if json.Unmarshal([]byte(raw), &m) == nil {
			text := strings.TrimSpace(m.Text)
			if runes := []rune(text); len(runes) > 80 {
				text = string(runes[:80]) + "…"
			}
			st.LastMessage = &TelegramLastMessage{
				ID: m.ID, ChatID: m.ChatID, Date: m.Date, Text: text,
				IsOutgoing: m.IsOutgoing, HasAttachment: len(m.Attachments) > 0,
			}
		}
	}
	return st
}
