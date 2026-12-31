package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/audit"
)

const telegramSecretaryDefaultAllowedUser int64 = 100000001

// TelegramSecretaryConfigInput is the admin-supplied configuration of the
// Telegram Business secretary module. A blank BotToken on an existing account
// keeps the stored token; the token is never returned by any API.
type TelegramSecretaryConfigInput struct {
	AccountID        string
	Name             string
	Enabled          bool
	BotToken         string
	AllowedUserIDs   string
	PollTimeoutSec   int
	LogRetentionDays int
	CacheLimitMB     int
}

// TelegramSecretaryConnection is a business connection or approved channel.
type TelegramSecretaryConnection struct {
	ConnectionID   string `json:"connection_id"`
	Kind           string `json:"kind"`
	OwnerUserID    int64  `json:"owner_user_id"`
	UserChatID     int64  `json:"user_chat_id,omitempty"`
	Username       string `json:"username,omitempty"`
	FirstName      string `json:"first_name,omitempty"`
	LastName       string `json:"last_name,omitempty"`
	ChatID         string `json:"chat_id,omitempty"`
	Title          string `json:"title,omitempty"`
	CanReply       bool   `json:"can_reply"`
	IsEnabled      bool   `json:"is_enabled"`
	ApprovalStatus string `json:"approval_status"`
	ConnectedAt    int64  `json:"connected_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// TelegramSecretaryEvent is one row of the secretary event log.
type TelegramSecretaryEvent struct {
	ID           int64          `json:"id"`
	Ts           int64          `json:"ts"`
	Day          string         `json:"day"`
	Kind         string         `json:"kind"`
	ConnectionID string         `json:"connection_id,omitempty"`
	OwnerUserID  int64          `json:"owner_user_id,omitempty"`
	ChatID       string         `json:"chat_id,omitempty"`
	MessageID    string         `json:"message_id,omitempty"`
	MessageIDs   []string       `json:"message_ids,omitempty"`
	TextPreview  string         `json:"text_preview,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
	Dropped      bool           `json:"dropped"`
}

// TelegramSecretaryDay is one day of aggregated analytics.
type TelegramSecretaryDay struct {
	Day         string `json:"day"`
	Updates     int64  `json:"updates"`
	Messages    int64  `json:"messages"`
	Outgoing    int64  `json:"outgoing"`
	Edits       int64  `json:"edits"`
	Deletes     int64  `json:"deletes"`
	Dropped     int64  `json:"dropped"`
	Connections int64  `json:"connections"`
}

// TelegramSecretaryStats is the read-only dashboard payload for the module.
// It never includes the bot token.
type TelegramSecretaryAudit struct {
	Ts        int64  `json:"ts"`
	Operation string `json:"operation"`
	Result    string `json:"result"`
	Detail    string `json:"detail"`
}

type TelegramSecretaryStats struct {
	Configured         bool                          `json:"configured"`
	AccountID          string                        `json:"account_id,omitempty"`
	Name               string                        `json:"name,omitempty"`
	Status             string                        `json:"status,omitempty"`
	AuthState          string                        `json:"auth_state,omitempty"`
	Enabled            bool                          `json:"enabled"`
	TokenSet           bool                          `json:"token_set"`
	AllowedUserIDs     []int64                       `json:"allowed_user_ids"`
	AllowedUsernames   []string                      `json:"allowed_usernames"`
	PollTimeoutSeconds int                           `json:"poll_timeout_seconds"`
	LogRetentionDays   int                           `json:"log_retention_days"`
	CacheLimitMB       int                           `json:"cache_limit_mb"`
	CacheBytes         int64                         `json:"cache_bytes"`
	UpdateOffset       int64                         `json:"update_offset"`
	LastPollAt         int64                         `json:"last_poll_at"`
	LastError          string                        `json:"last_error,omitempty"`
	PollErrors         int64                         `json:"poll_errors"`
	Connections        []TelegramSecretaryConnection `json:"connections"`
	PendingConnections int                           `json:"pending_connections"`
	Daily              []TelegramSecretaryDay        `json:"daily"`
	Events             []TelegramSecretaryEvent      `json:"events"`
	Audit              []TelegramSecretaryAudit      `json:"audit"`
	Counts             map[string]int64              `json:"counts"`
	LastEvent          *TelegramSecretaryEvent       `json:"last_event,omitempty"`
	Error              string                        `json:"error,omitempty"`
}

func telegramSecretaryAccountOf(acc Account) bool {
	return acc.Messenger == "telegram" && strings.EqualFold(strings.TrimSpace(acc.Config["secretary"]), "true")
}

func parseSecretaryIDList(raw string) []int64 {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := map[int64]bool{}
	out := make([]int64, 0, len(fields))
	for _, f := range fields {
		n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64)
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) == 0 {
		return []int64{telegramSecretaryDefaultAllowedUser}
	}
	return out
}

func normalizeSecretaryUsername(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
}

func validSecretaryUsername(name string) bool {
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

func parseSecretaryUsernames(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		name := normalizeSecretaryUsername(f)
		if !validSecretaryUsername(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func joinSecretaryUsernames(names []string) string {
	return strings.Join(names, ",")
}

func joinSecretaryIDs(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}

func validTelegramToken(token string) bool {
	if token == "" || len(token) > 512 {
		return false
	}
	return !strings.ContainsAny(token, " \t\r\n")
}

func secretaryIntConfig(cfg map[string]string, key string, def, min, max int) int {
	n := def
	if raw := strings.TrimSpace(cfg[key]); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			n = v
		}
	}
	if n < min || n > max {
		return def
	}
	return n
}

func (s *Service) findTelegramSecretaryAccount(ctx context.Context) (*Account, error) {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	var fallback *Account
	for i := range accounts {
		acc := accounts[i]
		if !telegramSecretaryAccountOf(acc) {
			continue
		}
		if fallback == nil {
			cp := acc
			fallback = &cp
		}
		if acc.Status != "error" && acc.AuthState != string(adapters.AuthError) {
			cp := acc
			return &cp, nil
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, ErrNotFound
}

// SaveTelegramSecretaryConfig creates or updates the Telegram secretary account
// and restarts the adapter when configuration changes. A blank token keeps the
// existing encrypted token; it is never logged or returned.
func (s *Service) SaveTelegramSecretaryConfig(ctx context.Context, in TelegramSecretaryConfigInput) (Account, error) {
	token := strings.TrimSpace(in.BotToken)
	if token != "" && !validTelegramToken(token) {
		return Account{}, errors.New("bot_token is invalid or too long")
	}
	allowedRaw := strings.TrimSpace(in.AllowedUserIDs)
	if allowedRaw == "" {
		allowedRaw = strconv.FormatInt(telegramSecretaryDefaultAllowedUser, 10)
	}
	fields := strings.FieldsFunc(allowedRaw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 || len(fields) > 100 {
		return Account{}, errors.New("allowed_user_ids must contain between 1 and 100 user ids or @usernames")
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(fields))
	seenNames := map[string]bool{}
	usernames := make([]string, 0)
	for _, f := range fields {
		token := strings.TrimSpace(f)
		if n, err := strconv.ParseInt(token, 10, 64); err == nil {
			if n <= 0 {
				return Account{}, errors.New("allowed_user_ids must contain positive integer user ids")
			}
			if !seen[n] {
				seen[n] = true
				ids = append(ids, n)
			}
			continue
		}
		name := normalizeSecretaryUsername(token)
		if !validSecretaryUsername(name) {
			return Account{}, errors.New("allowed_user_ids must contain positive integer user ids or valid @usernames (5-32 chars)")
		}
		if !seenNames[name] {
			seenNames[name] = true
			usernames = append(usernames, name)
		}
	}
	if len(ids) == 0 && len(usernames) == 0 {
		return Account{}, errors.New("allowed_user_ids must contain between 1 and 100 user ids")
	}
	poll := in.PollTimeoutSec
	if poll == 0 {
		poll = 30
	}
	if poll < 1 || poll > 60 {
		return Account{}, errors.New("poll_timeout_seconds must be between 1 and 60")
	}
	retention := in.LogRetentionDays
	if retention == 0 {
		retention = 30
	}
	if retention < 1 || retention > 365 {
		return Account{}, errors.New("log_retention_days must be between 1 and 365")
	}
	cache := in.CacheLimitMB
	if cache == 0 {
		cache = 100
	}
	if cache < 1 || cache > 4096 {
		return Account{}, errors.New("cache_limit_mb must be between 1 and 4096")
	}

	var existing *Account
	if id := strings.TrimSpace(in.AccountID); id != "" {
		acc, err := s.GetAccount(ctx, id)
		if err != nil {
			return Account{}, err
		}
		if !telegramSecretaryAccountOf(acc) {
			return Account{}, errors.New("account is not a Telegram secretary account")
		}
		existing = &acc
	} else {
		acc, err := s.findTelegramSecretaryAccount(ctx)
		if err == nil {
			existing = acc
		} else if !errors.Is(err, ErrNotFound) {
			return Account{}, err
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		if existing != nil && existing.Name != "" {
			name = existing.Name
		} else {
			name = "Telegram Secretary"
		}
	}

	if existing == nil {
		if token == "" {
			return Account{}, errors.New("bot_token is required")
		}
		cfg := map[string]string{
			"secretary":            "true",
			"bot_token":            token,
			"allowed_user_ids":     joinSecretaryIDs(ids),
			"allowed_usernames":    joinSecretaryUsernames(usernames),
			"poll_timeout_seconds": strconv.Itoa(poll),
			"log_retention_days":   strconv.Itoa(retention),
			"cache_limit_mb":       strconv.Itoa(cache),
		}
		return s.CreateAccount(ctx, "telegram", name, cfg)
	}

	cfg := make(map[string]string, len(existing.Config)+6)
	for k, v := range existing.Config {
		cfg[k] = v
	}
	cfg["secretary"] = "true"
	cfg["allowed_user_ids"] = joinSecretaryIDs(ids)
	cfg["allowed_usernames"] = joinSecretaryUsernames(usernames)
	cfg["poll_timeout_seconds"] = strconv.Itoa(poll)
	cfg["log_retention_days"] = strconv.Itoa(retention)
	cfg["cache_limit_mb"] = strconv.Itoa(cache)
	if token != "" {
		cfg["bot_token"] = token
	}
	if strings.TrimSpace(cfg["bot_token"]) == "" {
		return Account{}, errors.New("bot_token is required")
	}
	enabled := in.Enabled
	return s.UpdateAccount(ctx, existing.ID, &name, &enabled, nil, cfg)
}

// ensureTelegramSecretaryAccount bootstraps the secretary account from config
// or environment on first start. Existing accounts are never overwritten.
func (s *Service) ensureTelegramSecretaryAccount(ctx context.Context) {
	sec := s.Cfg.Integrations.Telegram.Secretary
	if !s.Cfg.Integrations.Telegram.Enabled || !sec.Enabled {
		return
	}
	token := strings.TrimSpace(sec.BotToken)
	if token == "" || !validTelegramToken(token) || !s.Registry.Has("telegram") {
		return
	}
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if telegramSecretaryAccountOf(acc) {
			return
		}
	}
	ids := sec.AllowedUserIDs
	if len(ids) == 0 {
		ids = []int64{telegramSecretaryDefaultAllowedUser}
	}
	cfg := map[string]string{
		"secretary":            "true",
		"bot_token":            token,
		"allowed_user_ids":     joinSecretaryIDs(ids),
		"allowed_usernames":    joinSecretaryUsernames(sec.AllowedUsernames),
		"poll_timeout_seconds": strconv.Itoa(sec.PollTimeoutSec),
		"log_retention_days":   strconv.Itoa(sec.LogRetentionDays),
		"cache_limit_mb":       strconv.Itoa(sec.CacheLimitMB),
	}
	raw, _ := json.Marshal(cfg)
	enc, err := s.Store.Encrypt(string(raw))
	if err != nil {
		return
	}
	id := "telegram-" + randomHex(6)
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO accounts(id, messenger, name, enabled, locked, config_enc, status, auth_state, created_at, updated_at)
		 VALUES(?,?,?,1,0,?,?,?,?,?)`,
		id, "telegram", "Telegram Secretary", enc, "disconnected", string(adapters.AuthUnauthenticated), now, now)
	if err != nil {
		slog.Warn("bootstrap telegram secretary account failed", "error", err)
	}
}

func (s *Service) loadSecretaryAdapterState(ctx context.Context, accountID string, a adapters.Adapter) {
	if sec, ok := a.(adapters.SecretaryAdapter); ok {
		var offset int64
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT update_offset FROM secretary_state WHERE account_id=?`, accountID).Scan(&offset); err == nil && offset > 0 {
			sec.SetSecretaryOffset(offset)
		}
	}
	seeder, ok := a.(adapters.SecretarySeeder)
	if !ok {
		return
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT connection_id, kind, owner_user_id, user_chat_id, username, first_name, last_name, chat_id, title, can_reply, is_enabled, approval_status, connected_at
		 FROM secretary_connections WHERE account_id=?`, accountID)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var ev adapters.SecretaryEvent
		var kind, approval string
		var canReply, enabled int
		if err := rows.Scan(&ev.ConnectionID, &kind, &ev.OwnerUserID, &ev.UserChatID, &ev.Username, &ev.FirstName, &ev.LastName, &ev.ChatID, &ev.ChatTitle, &canReply, &enabled, &approval, &ev.ConnectedAt); err != nil {
			continue
		}
		ev.Kind = "connection_seed"
		ev.ConnectionKind = kind
		ev.ConnectionStatus = approval
		ev.CanReply = canReply == 1
		ev.IsEnabled = enabled == 1
		seeder.SeedSecretaryConnection(ev)
	}
}

// ---------- Ingestion ----------

func (s *Service) ingestSecretaryEvents(ctx context.Context, accountID string, events []adapters.SecretaryEvent) {
	if len(events) == 0 {
		return
	}
	acc, err := s.GetAccount(ctx, accountID)
	if err != nil {
		return
	}
	allowedList := parseSecretaryIDList(acc.Config["allowed_user_ids"])
	allowed := make(map[int64]bool, len(allowedList))
	for _, id := range allowedList {
		allowed[id] = true
	}
	allowedNames := make(map[string]bool)
	for _, name := range parseSecretaryUsernames(acc.Config["allowed_usernames"]) {
		allowedNames[name] = true
	}
	for _, ev := range events {
		s.ingestSecretaryEvent(ctx, acc, allowed, allowedNames, ev)
	}
}

func truncatePreview(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " "))
	if runes := []rune(text); len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	return text
}

func (s *Service) insertSecretaryEvent(ctx context.Context, accountID, day string, ev adapters.SecretaryEvent, ts int64, dropped bool, preview string, messageIDs []string, details map[string]any) {
	if messageIDs == nil {
		messageIDs = []string{}
	}
	idsJSON, _ := json.Marshal(messageIDs)
	detailsJSON := ""
	if len(details) > 0 {
		raw, _ := json.Marshal(details)
		detailsJSON = string(raw)
	}
	messageID := ""
	if ev.Message != nil {
		messageID = ev.Message.ID
	}
	connID := ""
	owner := int64(0)
	chatID := ""
	if !dropped || ev.ConnectionID != "" && ev.OwnerUserID > 0 {
		connID, owner, chatID = ev.ConnectionID, ev.OwnerUserID, ev.ChatID
		if ev.Message != nil && ev.Message.ChatID != "" {
			chatID = ev.Message.ChatID
		}
	}
	droppedInt := 0
	if dropped {
		droppedInt = 1
	}
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_events(account_id, ts, day, kind, connection_id, owner_user_id, chat_id, message_id, message_ids_json, text_preview, details_json, dropped)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		accountID, ts, day, ev.Kind, connID, owner, chatID, messageID, string(idsJSON), preview, detailsJSON, droppedInt)
	if err != nil {
		slog.Warn("insert secretary event failed", "account", accountID, "error", err)
	}
}

func (s *Service) bumpSecretaryDaily(ctx context.Context, accountID, day string, ev adapters.SecretaryEvent, dropped bool, messageIDs int) {
	var updates, messages, outgoing, edits, deletes, dropN, conns int64
	updates = 1
	if dropped {
		dropN = 1
	} else {
		switch ev.Kind {
		case "business_message", "channel_post", "group_message":
			messages = 1
			if ev.Message != nil && ev.Message.IsOutgoing {
				outgoing = 1
			}
		case "edited_business_message", "edited_channel_post", "edited_group_message":
			edits = 1
		case "deleted_business_messages":
			deletes = int64(messageIDs)
			if deletes < 1 {
				deletes = 1
			}
		case "business_connection", "channel_connection", "group_connection":
			if ev.IsEnabled {
				conns = 1
			}
		}
	}
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_daily_stats(account_id, day, updates, messages, outgoing, edits, deletes, dropped, connections)
		 VALUES(?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(account_id, day) DO UPDATE SET
		   updates=updates+excluded.updates, messages=messages+excluded.messages, outgoing=outgoing+excluded.outgoing,
		   edits=edits+excluded.edits, deletes=deletes+excluded.deletes, dropped=dropped+excluded.dropped,
		   connections=connections+excluded.connections`,
		accountID, day, updates, messages, outgoing, edits, deletes, dropN, conns)
	if err != nil {
		slog.Warn("update secretary daily stats failed", "account", accountID, "error", err)
	}
}

func (s *Service) upsertSecretaryConnection(ctx context.Context, accountID string, ev adapters.SecretaryEvent, kind, defaultApproval string, ts int64) (string, bool) {
	var existing string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT approval_status FROM secretary_connections WHERE account_id=? AND connection_id=?`, accountID, ev.ConnectionID).Scan(&existing)
	approval := defaultApproval
	if err == nil && existing != "" {
		approval = existing
	}
	canReply, enabled := 0, 0
	if ev.CanReply {
		canReply = 1
	}
	if ev.IsEnabled {
		enabled = 1
	}
	_, uerr := s.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_connections(account_id, connection_id, kind, owner_user_id, user_chat_id, username, first_name, last_name, chat_id, title, can_reply, is_enabled, approval_status, connected_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(account_id, connection_id) DO UPDATE SET
		   kind=excluded.kind, owner_user_id=excluded.owner_user_id,
		   user_chat_id=CASE WHEN excluded.user_chat_id!=0 THEN excluded.user_chat_id ELSE secretary_connections.user_chat_id END,
		   username=CASE WHEN excluded.username!='' THEN excluded.username ELSE secretary_connections.username END,
		   first_name=CASE WHEN excluded.first_name!='' THEN excluded.first_name ELSE secretary_connections.first_name END,
		   last_name=CASE WHEN excluded.last_name!='' THEN excluded.last_name ELSE secretary_connections.last_name END,
		   chat_id=CASE WHEN excluded.chat_id!='' THEN excluded.chat_id ELSE secretary_connections.chat_id END,
		   title=CASE WHEN excluded.title!='' THEN excluded.title ELSE secretary_connections.title END,
		   can_reply=excluded.can_reply, is_enabled=excluded.is_enabled,
		   connected_at=CASE WHEN excluded.connected_at>0 THEN excluded.connected_at ELSE secretary_connections.connected_at END,
		   updated_at=excluded.updated_at`,
		accountID, ev.ConnectionID, kind, ev.OwnerUserID, ev.UserChatID, ev.Username, ev.FirstName, ev.LastName,
		ev.ChatID, ev.ChatTitle, canReply, enabled, approval, ev.ConnectedAt, ts)
	if uerr != nil {
		slog.Warn("upsert secretary connection failed", "account", accountID, "error", uerr)
		return approval, false
	}
	return approval, true
}

func (s *Service) secretaryConnectionState(ctx context.Context, accountID, connectionID string) (string, bool) {
	if connectionID == "" {
		return "", false
	}
	var status string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT approval_status FROM secretary_connections WHERE account_id=? AND connection_id=?`, accountID, connectionID).Scan(&status)
	if err != nil {
		return "", false
	}
	return status, true
}

func secretaryUserAllowed(allowed map[int64]bool, allowedNames map[string]bool, ownerID int64, username string) bool {
	if ownerID > 0 && allowed[ownerID] {
		return true
	}
	if name := normalizeSecretaryUsername(username); name != "" && allowedNames[name] {
		return true
	}
	return false
}

func (s *Service) ingestSecretaryEvent(ctx context.Context, acc Account, allowed map[int64]bool, allowedNames map[string]bool, ev adapters.SecretaryEvent) {
	ts := ev.Ts
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	day := time.Unix(ts, 0).UTC().Format("2006-01-02")
	dropped := ev.Dropped
	preview := ""
	messageIDs := ev.MessageIDs
	if messageIDs == nil {
		messageIDs = []string{}
	}
	var details map[string]any
	reason := ""
	if ev.Dropped && ev.Kind == "" {
		ev.Kind = "unknown"
	}

	switch ev.Kind {
	case "business_connection", "channel_connection", "group_connection":
		kind := ev.ConnectionKind
		if kind == "" {
			if ev.Kind == "channel_connection" {
				kind = "channel"
			} else {
				kind = "business"
			}
		}
		if !secretaryUserAllowed(allowed, allowedNames, ev.OwnerUserID, ev.Username) || ev.ConnectionID == "" {
			dropped = true
			reason = "owner_not_whitelisted"
			break
		}
		defaultApproval := "approved"
		if kind == "channel" || kind == "group" {
			defaultApproval = "pending"
		}
		approval, ok := s.upsertSecretaryConnection(ctx, acc.ID, ev, kind, defaultApproval, ts)
		if !ok {
			dropped = true
			reason = "storage_error"
			break
		}
		details = map[string]any{
			"connection_kind": kind,
			"approval_status": approval,
			"is_enabled":      ev.IsEnabled,
			"can_reply":       ev.CanReply,
		}
		if ev.ChatID != "" {
			details["chat_id"] = ev.ChatID
		}
	case "business_message", "edited_business_message", "channel_post", "edited_channel_post", "group_message", "edited_group_message":
		if !secretaryUserAllowed(allowed, allowedNames, ev.OwnerUserID, ev.Username) || ev.Message == nil || ev.Chat == nil {
			dropped = true
			reason = "owner_not_whitelisted_or_incomplete"
			break
		}
		status, exists := s.secretaryConnectionState(ctx, acc.ID, ev.ConnectionID)
		if !exists || status != "approved" {
			dropped = true
			reason = "connection_not_approved"
			if exists {
				details = map[string]any{"approval_status": status}
			}
			break
		}
		chat := *ev.Chat
		msg := *ev.Message
		if err := s.saveChats(ctx, acc.ID, []adapters.Chat{chat}); err != nil {
			slog.Warn("save secretary chat failed", "account", acc.ID, "error", err)
		}
		if err := s.saveMessages(ctx, acc.ID, msg.ChatID, []adapters.Message{msg}); err != nil {
			slog.Warn("save secretary message failed", "account", acc.ID, "error", err)
		}
		preview = truncatePreview(msg.Text)
		details = map[string]any{
			"chat_title": ev.Chat.Title,
			"sender":     msg.SenderName,
			"outgoing":   msg.IsOutgoing,
		}
		if msg.EditDate > 0 {
			details["edit_date"] = msg.EditDate
		}
		// Cache incoming images (bounded by the secretary cache limit).
		s.startSecretaryMediaCache(acc.ID, msg)
		// Learn from the owner's own replies in support chats.
		if s.aiIsOwnerChatMessage(ctx, acc.ID, msg.ChatID, ev.ConnectionID, msg) {
			s.aiScheduleOwnerLearn(acc.ID, msg.ChatID)
		}
		// Feed the optional AI assistant module (approval-mode by default).
		s.enqueueAIForIncoming(ctx, acc.ID, ev)
	case "owner_message":
		if !secretaryUserAllowed(allowed, allowedNames, ev.OwnerUserID, ev.Username) || ev.Message == nil {
			dropped = true
			reason = "owner_not_whitelisted"
			break
		}
		s.handleOwnerMessage(ctx, acc, ev)
		details = map[string]any{"owner": true}
	case "owner_callback":
		if !secretaryUserAllowed(allowed, allowedNames, ev.OwnerUserID, ev.Username) {
			dropped = true
			reason = "owner_not_whitelisted"
			break
		}
		s.handleOwnerCallback(ctx, acc, ev)
		details = map[string]any{"owner": true}
	case "deleted_business_messages":
		if !secretaryUserAllowed(allowed, allowedNames, ev.OwnerUserID, ev.Username) {
			dropped = true
			reason = "owner_not_whitelisted"
			break
		}
		status, exists := s.secretaryConnectionState(ctx, acc.ID, ev.ConnectionID)
		if !exists || status != "approved" {
			dropped = true
			reason = "connection_not_approved"
			break
		}
		chatID := ev.ChatID
		if chatID == "" && ev.Chat != nil {
			chatID = ev.Chat.ID
		}
		for _, id := range ev.MessageIDs {
			_, _ = s.Store.DB.ExecContext(ctx, `DELETE FROM messages WHERE account_id=? AND chat_id=? AND message_id=?`, acc.ID, chatID, id)
			s.removeSecretaryMessageMedia(acc.ID, chatID, id)
		}
		details = map[string]any{"message_ids": ev.MessageIDs}
	default:
		dropped = true
		if reason == "" {
			reason = "unsupported_event"
		}
	}
	if dropped {
		preview = ""
		messageIDs = []string{}
		if reason == "owner_not_whitelisted" || reason == "owner_not_whitelisted_or_incomplete" || reason == "unsupported_event" {
			// Do not retain connection/owner/chat identifiers for rejected events.
			details = map[string]any{"reason": reason}
			s.insertSecretaryEvent(ctx, acc.ID, day, adapters.SecretaryEvent{Kind: ev.Kind}, ts, true, "", nil, details)
		} else {
			// Known whitelisted connection awaiting approval: keep only the reason.
			details = map[string]any{"reason": reason}
			s.insertSecretaryEvent(ctx, acc.ID, day, adapters.SecretaryEvent{Kind: ev.Kind, ConnectionID: ev.ConnectionID}, ts, true, "", nil, details)
		}
		if reason == "owner_not_whitelisted" && (ev.Kind == "owner_message" || ev.Kind == "owner_callback") {
			s.recordSecretarySecurityDenial(ctx, acc.ID, ev.Kind)
		}
		s.bumpSecretaryDaily(ctx, acc.ID, day, ev, true, 0)
		return
	}
	s.insertSecretaryEvent(ctx, acc.ID, day, ev, ts, false, preview, messageIDs, details)
	s.bumpSecretaryDaily(ctx, acc.ID, day, ev, false, len(messageIDs))
}

// recordSecretarySecurityDenial writes a bounded, content-free security audit
// record for unauthorized owner DMs/callbacks. Sender IDs, usernames, chat IDs
// and message text are intentionally never retained; repeats are throttled.
func (s *Service) recordSecretarySecurityDenial(ctx context.Context, accountID, kind string) {
	key := accountID + "|" + kind
	now := time.Now()
	if prev, ok := s.deniedAudit.Load(key); ok {
		if ts, ok := prev.(time.Time); ok && now.Sub(ts) < time.Minute {
			return
		}
	}
	s.deniedAudit.Store(key, now)
	s.Audit.Record(ctx, audit.Event{
		ClientID: "telegram-secretary", AccountID: accountID,
		Operation: "admin.telegram_secretary_security_denied", PolicyDecision: "deny",
		Result: "dropped", ErrorCategory: "whitelist", Detail: "event=" + kind,
	})
}

func (s *Service) saveSecretaryState(ctx context.Context, accountID string, st adapters.SecretaryState) {
	if st.Offset == 0 && st.LastPollAt == 0 && st.PollErrors == 0 && st.Dropped == 0 && st.LastError == "" {
		return
	}
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_state(account_id, update_offset, last_poll_at, last_error, poll_errors, dropped, updated_at)
		 VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(account_id) DO UPDATE SET
		   update_offset=MAX(secretary_state.update_offset, excluded.update_offset),
		   last_poll_at=excluded.last_poll_at, last_error=excluded.last_error,
		   poll_errors=excluded.poll_errors, dropped=excluded.dropped, updated_at=excluded.updated_at`,
		accountID, st.Offset, st.LastPollAt, st.LastError, st.PollErrors, st.Dropped, time.Now().Unix())
	if err != nil {
		slog.Warn("save secretary state failed", "account", accountID, "error", err)
	}
}

// ---------- Manual and bulk approvals ----------

func (s *Service) pushSecretaryApproval(connectionID, status string) {
	s.mu.RLock()
	snapshot := make(map[string]adapters.Adapter, len(s.adapters))
	for id, a := range s.adapters {
		snapshot[id] = a
	}
	s.mu.RUnlock()
	for _, a := range snapshot {
		if setter, ok := a.(adapters.SecretaryApprovalSetter); ok {
			setter.SetSecretaryApproval(connectionID, status)
		}
	}
}

// SetTelegramSecretaryConnectionStatus approves or rejects one connection.
func (s *Service) SetTelegramSecretaryConnectionStatus(ctx context.Context, connectionID, status string) (int64, error) {
	connectionID = strings.TrimSpace(connectionID)
	if connectionID == "" {
		return 0, errors.New("connection_id required")
	}
	if status != "approved" && status != "rejected" && status != "pending" {
		return 0, errors.New("status must be approved, rejected or pending")
	}
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE secretary_connections SET approval_status=?, updated_at=? WHERE connection_id=?`,
		status, time.Now().Unix(), connectionID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, ErrNotFound
	}
	s.pushSecretaryApproval(connectionID, status)
	return n, nil
}

// SetAllPendingTelegramSecretaryConnections approves or rejects every pending
// connection (bulk action in the admin UI).
func (s *Service) SetAllPendingTelegramSecretaryConnections(ctx context.Context, status string) (int64, error) {
	if status != "approved" && status != "rejected" {
		return 0, errors.New("status must be approved or rejected")
	}
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT DISTINCT connection_id FROM secretary_connections WHERE approval_status='pending'`)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && id != "" {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE secretary_connections SET approval_status=?, updated_at=? WHERE approval_status='pending'`,
		status, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		s.pushSecretaryApproval(id, status)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ---------- Stats ----------

// TelegramSecretaryStats returns the dashboard payload for the secretary
// module without ever exposing the bot token.
func (s *Service) TelegramSecretaryStats(ctx context.Context) TelegramSecretaryStats {
	secCfg := s.Cfg.Integrations.Telegram.Secretary
	st := TelegramSecretaryStats{
		Enabled:            secCfg.Enabled,
		AllowedUserIDs:     append([]int64(nil), secCfg.AllowedUserIDs...),
		AllowedUsernames:   append([]string(nil), secCfg.AllowedUsernames...),
		PollTimeoutSeconds: secCfg.PollTimeoutSec,
		LogRetentionDays:   secCfg.LogRetentionDays,
		CacheLimitMB:       secCfg.CacheLimitMB,
		Connections:        []TelegramSecretaryConnection{},
		Daily:              []TelegramSecretaryDay{},
		Events:             []TelegramSecretaryEvent{},
		Audit:              []TelegramSecretaryAudit{},
		Counts:             map[string]int64{},
	}
	if len(st.AllowedUserIDs) == 0 {
		st.AllowedUserIDs = []int64{telegramSecretaryDefaultAllowedUser}
	}
	if st.PollTimeoutSeconds <= 0 {
		st.PollTimeoutSeconds = 30
	}
	if st.LogRetentionDays <= 0 {
		st.LogRetentionDays = 30
	}
	if st.CacheLimitMB <= 0 {
		st.CacheLimitMB = 100
	}
	acc, err := s.findTelegramSecretaryAccount(ctx)
	if err != nil {
		st.TokenSet = strings.TrimSpace(secCfg.BotToken) != ""
		st.Error = ""
		return st
	}
	st.Configured = true
	st.AccountID = acc.ID
	st.Name = acc.Name
	st.Enabled = acc.Enabled
	st.Status = acc.Status
	st.AuthState = acc.AuthState
	st.TokenSet = strings.TrimSpace(acc.Config["bot_token"]) != ""
	st.AllowedUserIDs = parseSecretaryIDList(acc.Config["allowed_user_ids"])
	st.AllowedUsernames = parseSecretaryUsernames(acc.Config["allowed_usernames"])
	st.PollTimeoutSeconds = secretaryIntConfig(acc.Config, "poll_timeout_seconds", 30, 1, 60)
	st.LogRetentionDays = secretaryIntConfig(acc.Config, "log_retention_days", 30, 1, 365)
	st.CacheLimitMB = secretaryIntConfig(acc.Config, "cache_limit_mb", 100, 1, 4096)

	if a, aerr := s.GetAdapter(acc.ID); aerr == nil {
		state := a.AuthState()
		st.AuthState = string(state)
		switch state {
		case adapters.AuthReady:
			st.Status = "connected"
		case adapters.AuthError:
			st.Status = "error"
		default:
			st.Status = "pending_auth"
		}
		if sa, ok := a.(adapters.SecretaryAdapter); ok {
			sstate := sa.SecretaryState()
			st.UpdateOffset = sstate.Offset
			st.LastPollAt = sstate.LastPollAt
			st.PollErrors = sstate.PollErrors
		}
	} else if acc.Enabled && !acc.Locked {
		st.Status = "error"
	}

	var lastErr string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT update_offset, last_poll_at, last_error, poll_errors FROM secretary_state WHERE account_id=?`, acc.ID).
		Scan(&st.UpdateOffset, &st.LastPollAt, &lastErr, &st.PollErrors); err == nil {
		st.LastError = lastErr
	}
	if st.LastPollAt == 0 {
		_ = s.Store.DB.QueryRowContext(ctx, `SELECT last_poll_at FROM secretary_state WHERE account_id=?`, acc.ID).Scan(&st.LastPollAt)
	}

	connRows, err := s.Store.DB.QueryContext(ctx,
		`SELECT connection_id, kind, owner_user_id, user_chat_id, username, first_name, last_name, chat_id, title, can_reply, is_enabled, approval_status, connected_at, updated_at
		 FROM secretary_connections WHERE account_id=? ORDER BY CASE approval_status WHEN 'pending' THEN 0 ELSE 1 END, updated_at DESC LIMIT 200`, acc.ID)
	if err == nil {
		for connRows.Next() {
			var c TelegramSecretaryConnection
			var canReply, enabled int
			if err := connRows.Scan(&c.ConnectionID, &c.Kind, &c.OwnerUserID, &c.UserChatID, &c.Username, &c.FirstName, &c.LastName, &c.ChatID, &c.Title, &canReply, &enabled, &c.ApprovalStatus, &c.ConnectedAt, &c.UpdatedAt); err == nil {
				c.CanReply = canReply == 1
				c.IsEnabled = enabled == 1
				if c.ApprovalStatus == "pending" {
					st.PendingConnections++
				}
				st.Connections = append(st.Connections, c)
			}
		}
		connRows.Close()
	}

	// Last 14 days of analytics, zero-filled, ascending for the chart.
	today := time.Now().UTC()
	start := today.AddDate(0, 0, -13)
	byDay := map[string]TelegramSecretaryDay{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT day, updates, messages, outgoing, edits, deletes, dropped, connections
		 FROM secretary_daily_stats WHERE account_id=? AND day >= ? ORDER BY day ASC`, acc.ID, start.Format("2006-01-02"))
	if err == nil {
		for rows.Next() {
			var d TelegramSecretaryDay
			if rows.Scan(&d.Day, &d.Updates, &d.Messages, &d.Outgoing, &d.Edits, &d.Deletes, &d.Dropped, &d.Connections) == nil {
				byDay[d.Day] = d
			}
		}
		rows.Close()
	}
	for i := 0; i < 14; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		if d, ok := byDay[day]; ok {
			st.Daily = append(st.Daily, d)
		} else {
			st.Daily = append(st.Daily, TelegramSecretaryDay{Day: day})
		}
	}
	for _, d := range st.Daily {
		st.Counts["updates"] += d.Updates
		st.Counts["messages"] += d.Messages
		st.Counts["outgoing"] += d.Outgoing
		st.Counts["edits"] += d.Edits
		st.Counts["deletes"] += d.Deletes
		st.Counts["dropped"] += d.Dropped
		st.Counts["connections_events"] += d.Connections
	}

	eventRows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, ts, day, kind, connection_id, owner_user_id, chat_id, message_id, message_ids_json, text_preview, details_json, dropped
		 FROM secretary_events WHERE account_id=? ORDER BY ts DESC, id DESC LIMIT 100`, acc.ID)
	if err == nil {
		for eventRows.Next() {
			var e TelegramSecretaryEvent
			var idsJSON, detailsJSON string
			var dropped int
			if err := eventRows.Scan(&e.ID, &e.Ts, &e.Day, &e.Kind, &e.ConnectionID, &e.OwnerUserID, &e.ChatID, &e.MessageID, &idsJSON, &e.TextPreview, &detailsJSON, &dropped); err != nil {
				continue
			}
			e.Dropped = dropped == 1
			if idsJSON != "" && idsJSON != "[]" {
				_ = json.Unmarshal([]byte(idsJSON), &e.MessageIDs)
			}
			if detailsJSON != "" {
				_ = json.Unmarshal([]byte(detailsJSON), &e.Details)
			}
			st.Events = append(st.Events, e)
		}
		eventRows.Close()
	}
	if len(st.Events) > 0 {
		last := st.Events[0]
		st.LastEvent = &last
	}

	var chatCount, msgCount, eventCount int64
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats WHERE account_id=?`, acc.ID).Scan(&chatCount)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=?`, acc.ID).Scan(&msgCount)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_events WHERE account_id=?`, acc.ID).Scan(&eventCount)
	var msgBytes, chatBytes int64
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM messages WHERE account_id=?`, acc.ID).Scan(&msgBytes)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM chats WHERE account_id=?`, acc.ID).Scan(&chatBytes)
	st.CacheBytes = msgBytes + chatBytes
	st.Counts["chats_cached"] = chatCount
	st.Counts["messages_cached"] = msgCount
	st.Counts["events_total"] = eventCount
	st.Counts["connections_total"] = int64(len(st.Connections))
	st.Counts["pending_connections"] = int64(st.PendingConnections)

	auditRows, aerr := s.Store.DB.QueryContext(ctx,
		`SELECT ts, operation, result, detail FROM audit
		 WHERE operation LIKE 'admin.telegram_secretary%' ORDER BY ts DESC, id DESC LIMIT 20`)
	if aerr == nil {
		for auditRows.Next() {
			var a TelegramSecretaryAudit
			if auditRows.Scan(&a.Ts, &a.Operation, &a.Result, &a.Detail) == nil {
				st.Audit = append(st.Audit, a)
			}
		}
		auditRows.Close()
	}
	return st
}

// ---------- Cleanup ----------

func (s *Service) cleanupSecretary(ctx context.Context, now time.Time, nowUnix int64) {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return
	}
	for _, acc := range accounts {
		if !telegramSecretaryAccountOf(acc) {
			continue
		}
		days := secretaryIntConfig(acc.Config, "log_retention_days", 30, 1, 365)
		cutoff := now.AddDate(0, 0, -days).Unix()
		if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM secretary_events WHERE account_id=? AND ts < ?`, acc.ID, cutoff); err != nil {
			slog.Warn("cleanup secretary events failed", "account", acc.ID, "error", err)
		}
		statsCutoff := now.AddDate(0, 0, -365).Format("2006-01-02")
		if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM secretary_daily_stats WHERE account_id=? AND day < ?`, acc.ID, statsCutoff); err != nil {
			slog.Warn("cleanup secretary daily stats failed", "account", acc.ID, "error", err)
		}
		limitMB := int64(secretaryIntConfig(acc.Config, "cache_limit_mb", 100, 1, 4096))
		s.enforceSecretaryCache(ctx, acc.ID, limitMB<<20)
	}
	_ = nowUnix
}

// enforceSecretaryCache trims the oldest cached messages for a secretary
// account until its stored cache fits within the configured limit.
func (s *Service) enforceSecretaryCache(ctx context.Context, accountID string, limitBytes int64) {
	if limitBytes <= 0 {
		return
	}
	var msgBytes, chatBytes int64
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM messages WHERE account_id=?`, accountID).Scan(&msgBytes)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM chats WHERE account_id=?`, accountID).Scan(&chatBytes)
	mediaBytes := directorySize(s.secretaryMediaAccountDir(accountID))
	if msgBytes+chatBytes+mediaBytes > limitBytes {
		budget := limitBytes - msgBytes - chatBytes
		if budget < 0 {
			budget = 0
		}
		s.enforceSecretaryMediaLimit(accountID, budget)
		mediaBytes = directorySize(s.secretaryMediaAccountDir(accountID))
	}
	used := msgBytes + chatBytes + mediaBytes
	if used <= limitBytes {
		return
	}
	for pass := 0; pass < 100 && used > limitBytes; pass++ {
		rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT chat_id, message_id, LENGTH(data_json) FROM messages WHERE account_id=? ORDER BY date_col ASC, fetched_at ASC LIMIT 500`, accountID)
		if err != nil {
			return
		}
		type victim struct {
			chatID, msgID string
			size          int64
		}
		var victims []victim
		for rows.Next() && used > limitBytes {
			var v victim
			if rows.Scan(&v.chatID, &v.msgID, &v.size) == nil {
				victims = append(victims, v)
				used -= v.size
			}
		}
		rows.Close()
		if len(victims) == 0 {
			return
		}
		tx, err := s.Store.DB.BeginTx(ctx, nil)
		if err != nil {
			return
		}
		for _, v := range victims {
			_, _ = tx.ExecContext(ctx, `DELETE FROM messages WHERE account_id=? AND chat_id=? AND message_id=?`, accountID, v.chatID, v.msgID)
		}
		if err := tx.Commit(); err != nil {
			return
		}
		for _, v := range victims {
			s.removeSecretaryMessageMedia(accountID, v.chatID, v.msgID)
		}
	}
}

// secretaryChatContext resolves the business connection for an outgoing chat
// and returns a context carrying business_connection_id. Non-secretary accounts
// are returned unchanged.
func (s *Service) secretaryChatContext(ctx context.Context, acc Account, chatID string) (context.Context, error) {
	if !telegramSecretaryAccountOf(acc) {
		return ctx, nil
	}
	connID, kind, status, err := s.secretaryConnectionForChat(ctx, acc.ID, chatID)
	if err != nil {
		return ctx, err
	}
	if status != "approved" {
		return ctx, fmt.Errorf("telegram secretary: connection is not approved (%s)", status)
	}
	if !s.secretaryOwnerAllowed(acc, connID) {
		return ctx, errors.New("telegram secretary: connection owner is not whitelisted")
	}
	if kind == "channel" || kind == "group" {
		return ctx, nil
	}
	return adapters.WithBusinessConnectionID(ctx, connID), nil
}

// secretaryOutboxContext resolves the business connection context for an
// outgoing outbox operation on a secretary account.
func (s *Service) secretaryOutboxContext(ctx context.Context, accountID string, req OutgoingRequest) (context.Context, error) {
	acc, err := s.GetAccount(ctx, accountID)
	if err != nil {
		return ctx, err
	}
	if !telegramSecretaryAccountOf(acc) {
		return ctx, nil
	}
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		return ctx, errors.New("telegram secretary: target chat is required")
	}
	return s.secretaryChatContext(ctx, acc, chatID)
}

func (s *Service) secretaryConnectionForChat(ctx context.Context, accountID, chatID string) (string, string, string, error) {
	// Prefer the connection recorded with the cached chat.
	var raw string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT data_json FROM chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&raw); err == nil {
		var chat adapters.Chat
		if json.Unmarshal([]byte(raw), &chat) == nil && chat.BusinessConnectionID != "" {
			var kind, status string
			if err := s.Store.DB.QueryRowContext(ctx,
				`SELECT kind, approval_status FROM secretary_connections WHERE account_id=? AND connection_id=?`,
				accountID, chat.BusinessConnectionID).Scan(&kind, &status); err == nil {
				return chat.BusinessConnectionID, kind, status, nil
			}
		}
	}
	var connID, kind, status string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT connection_id, kind, approval_status FROM secretary_connections
		 WHERE account_id=? AND (chat_id=? OR CAST(user_chat_id AS TEXT)=?)
		 ORDER BY updated_at DESC LIMIT 1`, accountID, chatID, chatID).Scan(&connID, &kind, &status)
	if err == sql.ErrNoRows {
		return "", "", "", errors.New("telegram secretary: chat has no known connection")
	}
	if err != nil {
		return "", "", "", err
	}
	return connID, kind, status, nil
}

func (s *Service) secretaryOwnerAllowed(acc Account, connectionID string) bool {
	var owner int64
	var username string
	if err := s.Store.DB.QueryRow(`SELECT owner_user_id, COALESCE(username,'') FROM secretary_connections WHERE account_id=? AND connection_id=?`, acc.ID, connectionID).Scan(&owner, &username); err != nil {
		return false
	}
	return secretaryAccountAllows(acc, owner, username)
}

func secretaryAccountAllows(acc Account, ownerID int64, username string) bool {
	for _, id := range parseSecretaryIDList(acc.Config["allowed_user_ids"]) {
		if ownerID > 0 && id == ownerID {
			return true
		}
	}
	if name := normalizeSecretaryUsername(username); name != "" {
		for _, allowed := range parseSecretaryUsernames(acc.Config["allowed_usernames"]) {
			if allowed == name {
				return true
			}
		}
	}
	return false
}
