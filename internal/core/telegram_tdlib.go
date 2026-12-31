package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

// TelegramLastMessage is a compact preview of the newest cached Telegram message.
type TelegramLastMessage struct {
	ID            string `json:"id"`
	ChatID        string `json:"chat_id"`
	Date          int64  `json:"date"`
	Text          string `json:"text"`
	IsOutgoing    bool   `json:"is_outgoing"`
	HasAttachment bool   `json:"has_attachment"`
}

// TelegramPersonalStats is a read-only summary of the personal Telegram
// (TDLib) account for the admin dashboard. Secrets (api_hash, session database
// keys) are only reported as booleans, never as values.
type TelegramPersonalStats struct {
	Configured     bool                 `json:"configured"`
	AccountID      string               `json:"account_id,omitempty"`
	Name           string               `json:"name,omitempty"`
	Status         string               `json:"status,omitempty"`
	AuthState      string               `json:"auth_state,omitempty"`
	Username       string               `json:"username,omitempty"`
	DisplayName    string               `json:"display_name,omitempty"`
	Phone          string               `json:"phone,omitempty"`
	APIIDSet       bool                 `json:"api_id_set"`
	APIHashSet     bool                 `json:"api_hash_set"`
	PhoneSet       bool                 `json:"phone_set"`
	UseQR          bool                 `json:"use_qr,omitempty"`
	DBSizeBytes    int64                `json:"db_size_bytes"`
	CachedChats    int64                `json:"cached_chats"`
	CachedMessages int64                `json:"cached_messages"`
	LastMessage    *TelegramLastMessage `json:"last_message,omitempty"`
	Error          string               `json:"error,omitempty"`
}

// TelegramPersonalConfigInput is the admin-supplied configuration for the
// personal Telegram account. Empty secret fields on an existing account keep
// the stored values, so the UI can update non-secret settings without
// re-entering the API hash.
type TelegramPersonalConfigInput struct {
	AccountID   string
	Name        string
	APIID       string
	APIHash     string
	PhoneNumber string
	DatabaseDir string
	UseQR       bool
}

// SaveTelegramPersonal creates the personal Telegram account or updates the
// existing one in place, storing api_id/api_hash encrypted in the account
// config. A bad key never deletes the previous working configuration.
func (s *Service) SaveTelegramPersonal(ctx context.Context, in TelegramPersonalConfigInput) (Account, error) {
	apiID := strings.TrimSpace(in.APIID)
	apiHash := strings.TrimSpace(in.APIHash)
	if apiID != "" {
		n, err := strconv.ParseInt(apiID, 10, 64)
		if err != nil || n <= 0 {
			return Account{}, errors.New("api_id must be a positive integer")
		}
	}
	if len(apiHash) > 256 {
		return Account{}, errors.New("api_hash is too long")
	}
	phone := strings.TrimSpace(in.PhoneNumber)
	if len(phone) > 64 {
		return Account{}, errors.New("phone_number is too long")
	}
	dbDir := strings.TrimSpace(in.DatabaseDir)
	if len(dbDir) > 1024 || strings.ContainsRune(dbDir, 0) {
		return Account{}, errors.New("database_dir is invalid")
	}
	name := strings.TrimSpace(in.Name)

	var existing *Account
	if id := strings.TrimSpace(in.AccountID); id != "" {
		acc, err := s.GetAccount(ctx, id)
		if err != nil {
			return Account{}, err
		}
		if acc.Messenger != "telegram" {
			return Account{}, errors.New("account is not a Telegram account")
		}
		existing = &acc
	} else {
		accounts, err := s.ListAccounts(ctx)
		if err != nil {
			return Account{}, err
		}
		for i := range accounts {
			if !isPersonalTelegramAccount(accounts[i]) {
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
		if apiID == "" || apiHash == "" {
			return Account{}, errors.New("api_id and api_hash are required")
		}
		if name == "" {
			name = "Personal Telegram"
		}
		cfg := map[string]string{"tdlib": "true", "api_id": apiID, "api_hash": apiHash}
		if phone != "" {
			cfg["phone_number"] = phone
		}
		if dbDir != "" {
			cfg["database_dir"] = dbDir
		}
		if in.UseQR {
			cfg["use_qr"] = "true"
		}
		return s.CreateAccount(ctx, "telegram", name, cfg)
	}

	cfg := make(map[string]string, len(existing.Config)+6)
	for k, v := range existing.Config {
		cfg[k] = v
	}
	cfg["tdlib"] = "true"
	if apiID != "" {
		cfg["api_id"] = apiID
	}
	if apiHash != "" {
		cfg["api_hash"] = apiHash
	}
	if strings.TrimSpace(cfg["api_id"]) == "" || strings.TrimSpace(cfg["api_hash"]) == "" {
		return Account{}, errors.New("api_id and api_hash are required")
	}
	if phone != "" {
		cfg["phone_number"] = phone
	}
	if dbDir != "" {
		cfg["database_dir"] = dbDir
	}
	if in.UseQR {
		cfg["use_qr"] = "true"
	} else {
		delete(cfg, "use_qr")
	}
	if name == "" {
		name = existing.Name
	}
	return s.UpdateAccount(ctx, existing.ID, &name, nil, nil, cfg)
}

// TelegramPersonalStats collects dashboard statistics for the configured
// personal Telegram account, or a zero value when none exists.
func (s *Service) TelegramPersonalStats(ctx context.Context) TelegramPersonalStats {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return TelegramPersonalStats{Error: err.Error()}
	}
	var acc, fallback *Account
	for i := range accounts {
		if !isPersonalTelegramAccount(accounts[i]) {
			continue
		}
		if fallback == nil {
			fallback = &accounts[i]
		}
		// Prefer an account that is not in a persistent startup error state, so
		// a mistyped earlier attempt does not mask a working personal account.
		if accounts[i].Status != "error" && accounts[i].AuthState != string(adapters.AuthError) {
			acc = &accounts[i]
			break
		}
	}
	if acc == nil {
		acc = fallback
	}
	if acc == nil {
		return TelegramPersonalStats{}
	}
	st := TelegramPersonalStats{
		Configured: true,
		AccountID:  acc.ID,
		Name:       acc.Name,
		Status:     acc.Status,
		AuthState:  acc.AuthState,
		APIIDSet:   strings.TrimSpace(acc.Config["api_id"]) != "",
		APIHashSet: strings.TrimSpace(acc.Config["api_hash"]) != "",
		PhoneSet:   strings.TrimSpace(acc.Config["phone_number"]) != "",
		UseQR:      strings.EqualFold(strings.TrimSpace(acc.Config["use_qr"]), "true"),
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
				st.Phone = info.Phone
			}
			cancel()
		}
	} else if acc.Enabled && !acc.Locked {
		st.Error = "adapter is not running"
	}
	st.DBSizeBytes = telegramDBSize(s.Cfg.Storage.DataDir, acc)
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

func telegramDBSize(dataDir string, acc *Account) int64 {
	if acc == nil {
		return 0
	}
	dir := strings.TrimSpace(acc.Config["database_dir"])
	if dir == "" {
		base := strings.TrimSpace(acc.Config["tdlib_dir"])
		if base == "" {
			base = filepath.Join("data", "tdlib")
		}
		dir = filepath.Join(base, acc.ID)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if size, err := dirSize(dir); err == nil {
		return size
	}
	// The adapter resolves relative paths against the process directory; also
	// check relative to the configured data directory in case they differ.
	if !filepath.IsAbs(dir) && dataDir != "" {
		if size, err := dirSize(filepath.Join(dataDir, dir)); err == nil {
			return size
		}
	}
	if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
		return fi.Size()
	}
	return 0
}
