// Package core implements the gateway service layer: accounts, authorization,
// lazy cache operations, approvals, outbox and exports.
package core

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/audit"
	"private-gateway/internal/botcmd"
	"private-gateway/internal/config"
	"private-gateway/internal/policies"
	"private-gateway/internal/scheduler"
	"private-gateway/internal/storage"
)

type Account struct {
	ID           string                `json:"id"`
	Messenger    string                `json:"messenger"`
	Name         string                `json:"name"`
	Enabled      bool                  `json:"enabled"`
	Locked       bool                  `json:"locked"`
	Status       string                `json:"status"`
	AuthState    string                `json:"auth_state"`
	CreatedAt    int64                 `json:"created_at"`
	UpdatedAt    int64                 `json:"updated_at"`
	Config       map[string]string     `json:"-"`
	Capabilities adapters.Capabilities `json:"capabilities,omitempty"`
}

type Client struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Enabled   bool            `json:"enabled"`
	IsAdmin   bool            `json:"is_admin"`
	TokenHash string          `json:"-"`
	Token     string          `json:"token,omitempty"`
	Policy    policies.Policy `json:"policy"`
	CreatedAt int64           `json:"created_at"`
	UpdatedAt int64           `json:"updated_at"`
	ExpiresAt int64           `json:"expires_at"`
}

type Identity struct {
	ID      string
	Name    string
	IsAdmin bool
	Policy  *policies.Policy
	ViaMCP  bool
	Network string
}

type EmergencyState struct {
	DisableMCP      bool `json:"disable_mcp"`
	DisableOutgoing bool `json:"disable_outgoing"`
	DisableExternal bool `json:"disable_external"`
	GlobalReadOnly  bool `json:"global_read_only"`
}

type Service struct {
	Cfg      config.Config
	Store    *storage.Store
	Audit    *audit.Logger
	Sched    *scheduler.Manager
	Registry *adapters.Registry

	mu            sync.RWMutex
	adapters      map[string]adapters.Adapter
	emergency     EmergencyState
	exportCancels map[string]context.CancelFunc
	startedAt     time.Time
	instances     sync.WaitGroup
	stopCh        chan struct{}
	metrics       metrics
	bgOnce        sync.Once
	aiQueue       chan AIJob
	aiSem         chan struct{}
	mediaSem      chan struct{}
	deniedAudit   sync.Map

	aiOwnerLimited    *botcmd.Limiter
	aiCallbackLimited *botcmd.Limiter
	aiSentry          aiSentryCache
	aiFortenLog       aiFortenlogCache
	storageMu         sync.Mutex

	aiOwnerLearnMu      sync.Mutex
	aiOwnerLearnPending map[string]bool
}

func New(cfg config.Config, store *storage.Store, reg *adapters.Registry) (*Service, error) {
	s := &Service{
		Cfg: cfg, Store: store, Audit: audit.New(store),
		Sched: scheduler.New(cfg.Scheduler, store), Registry: reg,
		adapters: map[string]adapters.Adapter{}, exportCancels: map[string]context.CancelFunc{},
		startedAt: time.Now(), stopCh: make(chan struct{}),
		aiQueue: make(chan AIJob, 256), aiSem: make(chan struct{}, 4),
		mediaSem:            make(chan struct{}, 2),
		aiOwnerLimited:      botcmd.NewLimiter(30, time.Minute),
		aiCallbackLimited:   botcmd.NewLimiter(60, time.Minute),
		aiOwnerLearnPending: map[string]bool{},
	}
	if raw, err := s.GetSetting("emergency"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &s.emergency)
	}
	s.EnsureAIMemoryFiles(context.Background())
	return s, nil
}

// Load starts adapters for persisted enabled accounts. Adapter failures are isolated.
func (s *Service) Load(ctx context.Context) error {
	s.ensureTelegramSecretaryAccount(ctx)
	s.ensureVKAccount(ctx)
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return err
	}
	for _, acc := range accounts {
		if !acc.Enabled || acc.Locked {
			continue
		}
		a := acc
		go func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("adapter start panic", "account", a.ID, "panic", r)
					s.setAccountState(context.Background(), a.ID, "error", string(adapters.AuthError))
				}
			}()
			actx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := s.startAccountLocked(actx, a); err != nil {
				slog.Warn("adapter start failed", "account", a.ID, "messenger", a.Messenger, "error", err)
			}
		}()
	}
	return nil
}

func (s *Service) Close() {
	close(s.stopCh)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.adapters {
		a.Stop()
		delete(s.adapters, id)
	}
}

func (s *Service) setAccountState(ctx context.Context, accountID, status, authState string) {
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE accounts SET status=?, auth_state=?, updated_at=? WHERE id=?`,
		status, authState, time.Now().Unix(), accountID)
}

func (s *Service) startAccountLocked(ctx context.Context, acc Account) error {
	adapter, err := s.Registry.Create(acc.Messenger, acc.ID, acc.Config)
	if err != nil {
		s.setAccountState(ctx, acc.ID, "error", string(adapters.AuthError))
		return err
	}
	s.loadSecretaryAdapterState(ctx, acc.ID, adapter)
	if err := adapter.Start(ctx); err != nil {
		adapter.Stop()
		s.setAccountState(ctx, acc.ID, "error", string(adapter.AuthState()))
		return err
	}
	s.mu.Lock()
	if old, ok := s.adapters[acc.ID]; ok {
		old.Stop()
	}
	s.adapters[acc.ID] = adapter
	s.mu.Unlock()
	state := adapter.AuthState()
	status := "connected"
	if state != adapters.AuthReady {
		status = "pending_auth"
	}
	s.setAccountState(ctx, acc.ID, status, string(state))
	return nil
}

func (s *Service) GetAdapter(accountID string) (adapters.Adapter, error) {
	s.mu.RLock()
	a, ok := s.adapters[accountID]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("account %s is not started", accountID)
	}
	return a, nil
}

func (s *Service) scanAccount(scan func(...any) error) (Account, error) {
	var a Account
	var enabled, locked int
	var cfgEnc string
	if err := scan(&a.ID, &a.Messenger, &a.Name, &enabled, &locked, &cfgEnc, &a.Status, &a.AuthState, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return a, err
	}
	a.Enabled = enabled == 1
	a.Locked = locked == 1
	plain, err := s.Store.Decrypt(cfgEnc)
	if err != nil {
		return a, err
	}
	a.Config = map[string]string{}
	if plain != "" {
		_ = json.Unmarshal([]byte(plain), &a.Config)
	}
	return a, nil
}

func (s *Service) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, messenger, name, enabled, locked, config_enc, status, auth_state, created_at, updated_at FROM accounts ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := s.scanAccount(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) GetAccount(ctx context.Context, id string) (Account, error) {
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, messenger, name, enabled, locked, config_enc, status, auth_state, created_at, updated_at FROM accounts WHERE id=?`, id)
	a, err := s.scanAccount(row.Scan)
	if err == sql.ErrNoRows {
		return a, ErrNotFound
	}
	return a, err
}

var ErrNotFound = errors.New("not found")

func (s *Service) CreateAccount(ctx context.Context, messenger, name string, cfg map[string]string) (Account, error) {
	if cfg == nil {
		cfg = map[string]string{}
	}
	switch messenger {
	case "mock":
		if !s.Cfg.Integrations.Telegram.Enabled && !s.Cfg.Integrations.Viber.Enabled {
			// mock remains available for local development/testing
		}
	case "telegram":
		if !s.Cfg.Integrations.Telegram.Enabled {
			return Account{}, errors.New("telegram integration disabled")
		}
	case "viber":
		if !s.Cfg.Integrations.Viber.Enabled {
			return Account{}, errors.New("viber integration disabled")
		}
	case "viber-local":
		if !s.Cfg.Integrations.Viber.Enabled {
			return Account{}, errors.New("viber integration disabled")
		}
	case "vk":
		if !s.Cfg.Integrations.VK.Enabled {
			return Account{}, errors.New("vk integration disabled")
		}
	default:
		return Account{}, fmt.Errorf("unsupported messenger %q", messenger)
	}
	if !s.Registry.Has(messenger) {
		return Account{}, fmt.Errorf("messenger %q adapter is not built into this binary", messenger)
	}
	id := messenger + "-" + randomHex(6)
	cfgJSON, _ := json.Marshal(cfg)
	enc, err := s.Store.Encrypt(string(cfgJSON))
	if err != nil {
		return Account{}, err
	}
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO accounts(id, messenger, name, enabled, locked, config_enc, status, auth_state, created_at, updated_at)
		 VALUES(?,?,?,1,0,?,?,?,?,?)`,
		id, messenger, name, enc, "disconnected", string(adapters.AuthUnauthenticated), now, now)
	if err != nil {
		return Account{}, err
	}
	acc, _ := s.GetAccount(ctx, id)
	// Attempt initial connection; failure is recorded on the account, not fatal.
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.startAccountLocked(sctx, acc); err != nil {
		acc, _ = s.GetAccount(ctx, id)
	}
	return acc, nil
}

func (s *Service) UpdateAccount(ctx context.Context, id string, name *string, enabled, locked *bool, cfg map[string]string) (Account, error) {
	acc, err := s.GetAccount(ctx, id)
	if err != nil {
		return acc, err
	}
	if name != nil && strings.TrimSpace(*name) != "" {
		acc.Name = strings.TrimSpace(*name)
	}
	if enabled != nil {
		acc.Enabled = *enabled
	}
	if locked != nil {
		acc.Locked = *locked
	}
	if cfg != nil {
		if acc.Messenger == "viber-local" {
			if strings.TrimSpace(cfg["hexkey"]) == "" {
				if old := strings.TrimSpace(acc.Config["hexkey"]); old != "" {
					merged := make(map[string]string, len(cfg)+1)
					for k, v := range cfg {
						merged[k] = v
					}
					merged["hexkey"] = old
					cfg = merged
				}
			}
		}
		if acc.Messenger == "telegram" && strings.TrimSpace(cfg["bot_token"]) == "" {
			if old := strings.TrimSpace(acc.Config["bot_token"]); old != "" {
				merged := make(map[string]string, len(cfg)+1)
				for k, v := range cfg {
					merged[k] = v
				}
				merged["bot_token"] = old
				cfg = merged
			}
		}
		if acc.Messenger == "vk" {
			if strings.TrimSpace(cfg["access_token"]) == "" {
				if old := strings.TrimSpace(acc.Config["access_token"]); old != "" {
					merged := make(map[string]string, len(cfg)+1)
					for k, v := range cfg {
						merged[k] = v
					}
					merged["access_token"] = old
					cfg = merged
				}
			}
		}
		acc.Config = cfg
	}
	cfgJSON, _ := json.Marshal(acc.Config)
	enc, err := s.Store.Encrypt(string(cfgJSON))
	if err != nil {
		return acc, err
	}
	enabledInt, lockedInt := 0, 0
	if acc.Enabled {
		enabledInt = 1
	}
	if acc.Locked {
		lockedInt = 1
	}
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx,
		`UPDATE accounts SET name=?, enabled=?, locked=?, config_enc=?, updated_at=? WHERE id=?`,
		acc.Name, enabledInt, lockedInt, enc, now, id)
	if err != nil {
		return acc, err
	}
	if !acc.Enabled || acc.Locked {
		s.mu.Lock()
		if a, ok := s.adapters[id]; ok {
			a.Stop()
			delete(s.adapters, id)
		}
		s.mu.Unlock()
		s.setAccountState(ctx, id, "disabled", string(adapters.AuthUnauthenticated))
	} else if _, err := s.GetAdapter(id); err != nil || cfg != nil {
		s.mu.Lock()
		if a, ok := s.adapters[id]; ok {
			a.Stop()
			delete(s.adapters, id)
		}
		s.mu.Unlock()
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		_ = s.startAccountLocked(sctx, acc)
	}
	return s.GetAccount(ctx, id)
}

func (s *Service) DeleteAccount(ctx context.Context, id string) error {
	s.mu.Lock()
	if a, ok := s.adapters[id]; ok {
		a.Stop()
		delete(s.adapters, id)
	}
	s.mu.Unlock()
	// Remember export file names so they can be removed after the DB delete.
	var exportFiles []string
	if reqs, err := s.Store.DB.QueryContext(ctx, `SELECT file_path FROM exports WHERE account_id=? AND file_path != ''`, id); err == nil {
		for reqs.Next() {
			var p string
			if reqs.Scan(&p) == nil && p != "" {
				exportFiles = append(exportFiles, p)
			}
		}
		reqs.Close()
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM accounts WHERE id=?`,
		`DELETE FROM chats WHERE account_id=?`,
		`DELETE FROM messages WHERE account_id=?`,
		`DELETE FROM approvals WHERE account_id=?`,
		`DELETE FROM outbox WHERE account_id=?`,
		`DELETE FROM exports WHERE account_id=?`,
		`DELETE FROM cooldowns WHERE account_id=?`,
		`DELETE FROM refresh_state WHERE account_id=?`,
		`DELETE FROM secretary_connections WHERE account_id=?`,
		`DELETE FROM secretary_state WHERE account_id=?`,
		`DELETE FROM secretary_events WHERE account_id=?`,
		`DELETE FROM secretary_daily_stats WHERE account_id=?`,
		`DELETE FROM ai_chat_settings WHERE account_id=?`,
		`DELETE FROM ai_drafts WHERE account_id=?`,
		`DELETE FROM ai_memories WHERE account_id=?`,
		`DELETE FROM ai_daily_stats WHERE account_id=?`,
		`DELETE FROM ai_events WHERE account_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, p := range exportFiles {
		if !filepath.IsAbs(p) {
			p = filepath.Join(s.Store.DataDir, p)
		}
		_ = os.Remove(p)
	}
	_ = os.RemoveAll(s.secretaryMediaAccountDir(id))
	return nil
}

func (s *Service) RestartAccount(ctx context.Context, id string) (Account, error) {
	acc, err := s.GetAccount(ctx, id)
	if err != nil {
		return acc, err
	}
	if !acc.Enabled || acc.Locked {
		return acc, errors.New("account disabled or locked")
	}
	s.mu.Lock()
	if a, ok := s.adapters[id]; ok {
		a.Stop()
		delete(s.adapters, id)
	}
	s.mu.Unlock()
	err = s.startAccountLocked(ctx, acc)
	acc, _ = s.GetAccount(ctx, id)
	return acc, err
}

func (s *Service) LogoutAccount(ctx context.Context, id string) error {
	acc, err := s.GetAccount(ctx, id)
	if err != nil {
		return err
	}
	if a, err := s.GetAdapter(id); err == nil {
		_ = a.Logout(ctx)
	}
	// Revoke local session-related configuration secrets while keeping metadata.
	// Personal Telegram keeps api_id/api_hash/phone_number: those identify the
	// application and login target, not the authorization session, and are
	// needed to sign in again from the admin UI.
	personalTelegram := isPersonalTelegramAccount(acc)
	for k := range acc.Config {
		switch k {
		case "bot_token", "auth_token", "password":
			delete(acc.Config, k)
		case "access_token":
			if acc.Messenger == "vk" {
				delete(acc.Config, k)
			}
		case "api_hash", "phone_number":
			if !personalTelegram {
				delete(acc.Config, k)
			}
		}
	}
	_, _ = s.UpdateAccount(ctx, id, nil, nil, nil, acc.Config)
	s.setAccountState(ctx, id, "disconnected", string(adapters.AuthUnauthenticated))
	return nil
}

// SubmitAuthCode / SubmitAuthPassword submit interactive TDLib authentication.
func (s *Service) SubmitAuthCode(ctx context.Context, accountID, code string) error {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return err
	}
	auth, ok := a.(adapters.Authenticator)
	if !ok {
		return adapters.ErrUnsupported
	}
	if err := auth.SubmitCode(ctx, code); err != nil {
		return err
	}
	s.refreshAuthState(ctx, accountID, a)
	return nil
}

func (s *Service) SubmitAuthPassword(ctx context.Context, accountID, password string) error {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return err
	}
	auth, ok := a.(adapters.Authenticator)
	if !ok {
		return adapters.ErrUnsupported
	}
	if err := auth.SubmitPassword(ctx, password); err != nil {
		return err
	}
	s.refreshAuthState(ctx, accountID, a)
	return nil
}

func (s *Service) RequestAuthQR(ctx context.Context, accountID string) (string, error) {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return "", err
	}
	auth, ok := a.(adapters.Authenticator)
	if !ok {
		return "", adapters.ErrUnsupported
	}
	return auth.RequestQR(ctx)
}

func (s *Service) refreshAuthState(ctx context.Context, accountID string, a adapters.Adapter) {
	state := a.AuthState()
	status := "connected"
	if state != adapters.AuthReady {
		status = "pending_auth"
	}
	s.setAccountState(ctx, accountID, status, string(state))
}

func (s *Service) AccountCapabilities(ctx context.Context, accountID string) (adapters.Capabilities, error) {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return nil, err
	}
	return a.Capabilities(), nil
}

func (s *Service) Emergency() EmergencyState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.emergency
}

func (s *Service) SetEmergency(ctx context.Context, em EmergencyState) error {
	s.mu.Lock()
	s.emergency = em
	s.mu.Unlock()
	raw, _ := json.Marshal(em)
	return s.SetSetting("emergency", string(raw))
}

func (s *Service) GetSetting(key string) (string, error) {
	var v string
	err := s.Store.DB.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Service) SetSetting(key, value string) error {
	_, err := s.Store.DB.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
	 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func (s *Service) GetClient(ctx context.Context, id string) (Client, error) {
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, name, enabled, token_hash, is_admin, policy_json, created_at, updated_at, expires_at FROM clients WHERE id=?`, id)
	c, err := s.scanClient(row.Scan)
	if err == sql.ErrNoRows {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Service) scanClient(scan func(...any) error) (Client, error) {
	var c Client
	var enabled, isAdmin int
	var policyJSON string
	if err := scan(&c.ID, &c.Name, &enabled, &c.TokenHash, &isAdmin, &policyJSON, &c.CreatedAt, &c.UpdatedAt, &c.ExpiresAt); err != nil {
		return c, err
	}
	c.Enabled = enabled == 1
	c.IsAdmin = isAdmin == 1
	p, err := policies.UnmarshalPolicy([]byte(policyJSON))
	if err != nil {
		// Invalid policy fails closed.
		c.Policy = policies.Policy{Version: 1, Enabled: false}
	} else {
		c.Policy = p
	}
	return c, nil
}

type ClientPage struct {
	Clients []Client       `json:"clients"`
	Total   int            `json:"total"`
	Counts  map[string]int `json:"counts"`
}

// ListClientsPage returns a filtered, paginated client list. Filter is one of
// "" (all), "active", "disabled" or "expired".
func (s *Service) ListClientsPage(ctx context.Context, filter, search string, limit, offset int) (ClientPage, error) {
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	now := time.Now().Unix()
	where := ` WHERE 1=1`
	args := []any{}
	if q := strings.ToLower(strings.TrimSpace(search)); q != "" {
		q = strings.ReplaceAll(q, `\`, `\\`)
		q = strings.ReplaceAll(q, `%`, `\%`)
		q = strings.ReplaceAll(q, `_`, `\_`)
		where += ` AND LOWER(COALESCE(name,'')||' '||id||' '||COALESCE(policy_json,'')) LIKE ? ESCAPE '\'`
		args = append(args, "%"+q+"%")
	}
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "active":
		where += ` AND enabled=1 AND (expires_at=0 OR expires_at > ?)`
		args = append(args, now)
	case "disabled":
		where += ` AND enabled=0`
	case "expired":
		where += ` AND expires_at > 0 AND expires_at <= ?`
		args = append(args, now)
	}
	page := ClientPage{Clients: []Client{}, Counts: map[string]int{}}
	var all, active, disabled, expired, total int
	countSQL := `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN enabled=1 AND (expires_at=0 OR expires_at > ?) THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN enabled=0 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN expires_at > 0 AND expires_at <= ? THEN 1 ELSE 0 END),0)
		FROM clients` + where
	countArgs := append([]any{now, now}, args...)
	if err := s.Store.DB.QueryRowContext(ctx, countSQL, countArgs...).Scan(&all, &active, &disabled, &expired); err != nil {
		return page, err
	}
	page.Counts = map[string]int{"all": all, "active": active, "disabled": disabled, "expired": expired}
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "active":
		total = active
	case "disabled":
		total = disabled
	case "expired":
		total = expired
	default:
		total = all
	}
	page.Total = total
	listSQL := `SELECT id, name, enabled, token_hash, is_admin, policy_json, created_at, updated_at, expires_at FROM clients` + where + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.Store.DB.QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		c, err := s.scanClient(rows.Scan)
		if err != nil {
			return page, err
		}
		page.Clients = append(page.Clients, c)
	}
	return page, rows.Err()
}

func (s *Service) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, name, enabled, token_hash, is_admin, policy_json, created_at, updated_at, expires_at FROM clients ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Client
	for rows.Next() {
		c, err := s.scanClient(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AuthenticateClient resolves a bearer token to a client identity. Revoked,
// disabled, expired or unknown tokens are rejected immediately.
func (s *Service) AuthenticateClient(ctx context.Context, token string) (Identity, error) {
	if token == "" {
		return Identity{}, errors.New("missing token")
	}
	hash := hashToken(token)
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, name, enabled, token_hash, is_admin, policy_json, created_at, updated_at, expires_at FROM clients WHERE token_hash=?`, hash)
	c, err := s.scanClient(row.Scan)
	if err != nil || subtle.ConstantTimeCompare([]byte(c.TokenHash), []byte(hash)) != 1 {
		return Identity{}, errors.New("invalid token")
	}
	if !c.Enabled {
		return Identity{}, errors.New("client disabled")
	}
	if c.ExpiresAt > 0 && time.Now().Unix() > c.ExpiresAt {
		return Identity{}, errors.New("client credential expired")
	}
	p := c.Policy.Clone()
	return Identity{ID: c.ID, Name: c.Name, IsAdmin: c.IsAdmin, Policy: &p}, nil
}

// ClientIdentity resolves an enabled, non-expired client record into an MCP
// identity. It is used by OAuth access tokens that are bound to a client.
func (s *Service) ClientIdentity(ctx context.Context, clientID string) (Identity, error) {
	c, err := s.GetClient(ctx, clientID)
	if err != nil {
		return Identity{}, err
	}
	if !c.Enabled {
		return Identity{}, errors.New("client disabled")
	}
	if c.ExpiresAt > 0 && time.Now().Unix() > c.ExpiresAt {
		return Identity{}, errors.New("client credential expired")
	}
	if c.IsAdmin {
		return Identity{}, errors.New("administrator tokens cannot be used for MCP")
	}
	p := c.Policy.Clone()
	return Identity{ID: c.ID, Name: c.Name, IsAdmin: false, Policy: &p}, nil
}

func isMutation(op string) bool {
	switch op {
	case "messages.send", "messages.reply", "messages.edit_own", "messages.delete_own",
		"messages.delete_others", "messages.forward", "messages.react", "messages.pin",
		"messages.schedule", "attachments.send", "chats.mark_read", "chats.manage",
		"account.manage", "account.logout", "account.sessions.revoke",
		"contacts.create", "contacts.modify", "contacts.delete",
		"exports.create", "exports.delete", "admin.accounts", "admin.policies",
		"admin.clients", "admin.configuration", "admin.backups", "admin.relay":
		return true
	}
	return false
}

func isOutgoing(op string) bool {
	switch op {
	case "messages.send", "messages.reply", "messages.edit_own", "messages.delete_own",
		"messages.delete_others", "messages.forward", "messages.react", "messages.pin",
		"messages.schedule", "attachments.send":
		return true
	}
	return false
}

type PolicyError struct {
	Operation string
	Result    policies.Result
}

func (e *PolicyError) Error() string {
	return fmt.Sprintf("operation %s denied: %s", e.Operation, strings.Join(e.Result.Reasons, "; "))
}

// Authorize validates account state and evaluates policy for an operation.
func (s *Service) Authorize(ctx context.Context, id Identity, in policies.Input) (policies.Result, error) {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	em := s.Emergency()
	if em.GlobalReadOnly && isMutation(in.Operation) {
		return policies.Result{Decision: policies.Deny, Reasons: []string{"global read-only mode active"}}, &PolicyError{Operation: in.Operation, Result: policies.Result{Decision: policies.Deny, Reasons: []string{"global read-only mode active"}}}
	}
	if em.DisableOutgoing && isOutgoing(in.Operation) {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"outgoing operations disabled"}}
		return r, &PolicyError{Operation: in.Operation, Result: r}
	}
	if em.DisableExternal && (in.Operation == "processing.external" || in.Operation == "processing.ai") {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"external processing disabled"}}
		return r, &PolicyError{Operation: in.Operation, Result: r}
	}
	if in.AccountID != "" {
		acc, err := s.GetAccount(ctx, in.AccountID)
		if err == nil {
			if !acc.Enabled || acc.Locked {
				r := policies.Result{Decision: policies.Deny, Reasons: []string{"account disabled or locked"}}
				return r, &PolicyError{Operation: in.Operation, Result: r}
			}
			if acc.Messenger == "viber" && in.Operation == "messages.send" && len(acc.Config) == 0 {
				// no-op placeholder; capability checks handle unsupported operations
			}
		}
	}
	policy := id.Policy
	if policy == nil {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"missing policy"}}
		return r, &PolicyError{Operation: in.Operation, Result: r}
	}
	res := policies.Evaluate(policy, in)
	if res.Decision == policies.Deny {
		return res, &PolicyError{Operation: in.Operation, Result: res}
	}
	// Outgoing operations are never silently allowed when global safe defaults are off.
	if isOutgoing(in.Operation) && !s.Cfg.Security.OutgoingMessages && res.Decision == policies.Allow {
		res.Decision = policies.RequireApproval
		res.Reasons = append(res.Reasons, "outgoing_messages disabled: approval required")
	}
	if isOutgoing(in.Operation) && !id.IsAdmin && !s.Cfg.Security.RequireApprovalDefault && res.Decision == policies.Allow {
		// admin may disable default approval explicitly; policy still governs
	}
	return res, nil
}

func randomHex(n int) string {
	return randomTokenHex(n)
}

func hashToken(token string) string {
	return authHash(token)
}

var _ = slog.Default
