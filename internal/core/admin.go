package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/viberlocal"
	"private-gateway/internal/policies"
)

func requireAdmin(id Identity) error {
	if !id.IsAdmin {
		return errors.New("administrator privileges required")
	}
	return nil
}

// readOnlyChatPermissions are the permissions granted for a read-only chat.
var readOnlyChatPermissions = map[string]policies.Decision{
	"chats.list":              policies.Allow,
	"chats.read_metadata":     policies.Allow,
	"chats.read_history":      policies.Allow,
	"chats.search":            policies.Allow,
	"chats.read_members":      policies.Allow,
	"chats.read_unread_count": policies.Allow,
	"messages.read":           policies.Allow,
	"messages.search":         policies.Allow,
	"attachments.list":        policies.Allow,
	"attachments.download":    policies.Allow,
	"messages.send":           policies.Deny,
	"messages.reply":          policies.Deny,
	"messages.edit_own":       policies.Deny,
	"messages.delete_own":     policies.Deny,
	"messages.delete_others":  policies.Deny,
	"messages.forward":        policies.Deny,
	"messages.react":          policies.Deny,
	"messages.pin":            policies.Deny,
	"messages.schedule":       policies.Deny,
	"attachments.upload":      policies.Deny,
	"attachments.send":        policies.Deny,
	"chats.mark_read":         policies.Deny,
	"chats.manage":            policies.Deny,
}

var readWriteChatPermissions = map[string]policies.Decision{
	"chats.list":              policies.Allow,
	"chats.read_metadata":     policies.Allow,
	"chats.read_history":      policies.Allow,
	"chats.search":            policies.Allow,
	"chats.read_members":      policies.Allow,
	"chats.read_unread_count": policies.Allow,
	"messages.read":           policies.Allow,
	"messages.search":         policies.Allow,
	"attachments.list":        policies.Allow,
	"attachments.download":    policies.Allow,
	"messages.send":           policies.Allow,
	"messages.reply":          policies.Allow,
	"messages.edit_own":       policies.Allow,
	"messages.delete_own":     policies.Allow,
	"messages.delete_others":  policies.Deny,
	"messages.forward":        policies.Allow,
	"messages.react":          policies.Allow,
	"messages.pin":            policies.Allow,
	"messages.schedule":       policies.Allow,
	"attachments.upload":      policies.Allow,
	"attachments.send":        policies.Allow,
	"chats.mark_read":         policies.Allow,
	"chats.manage":            policies.Deny,
}

// ChatAccessLevels lists supported per-chat access presets.
func ChatAccessLevels() map[string]map[string]policies.Decision {
	out := map[string]map[string]policies.Decision{}
	for name, src := range map[string]map[string]policies.Decision{
		"read_only":  readOnlyChatPermissions,
		"read_write": readWriteChatPermissions,
	} {
		cp := make(map[string]policies.Decision, len(src))
		for k, v := range src {
			cp[k] = v
		}
		out[name] = cp
	}
	return out
}

// SetChatAccess grants or restricts a client's access to one specific chat.
// The chat is added to allowed_chats (rejected if explicitly denied) and the
// per-chat permission map is set to the chosen preset or custom map.
// Supported levels: "none", "read_only", "read_write", "custom".
func (s *Service) SetChatAccess(ctx context.Context, admin Identity, clientID, chatID, level string, custom map[string]policies.Decision) (Client, error) {
	if err := requireAdmin(admin); err != nil {
		return Client{}, err
	}
	chatID = strings.TrimSpace(chatID)
	level = strings.ToLower(strings.TrimSpace(level))
	if chatID == "" {
		return Client{}, fmt.Errorf("%w: chat_id required", ErrInvalidInput)
	}
	client, err := s.GetClient(ctx, clientID)
	if err != nil {
		return client, err
	}
	p := client.Policy.Clone()
	p.Normalize()
	if p.ChatPermissions == nil {
		p.ChatPermissions = map[string]map[string]policies.Decision{}
	}
	if containsStr(p.DeniedChats, chatID) {
		return client, fmt.Errorf("%w: chat is in denied_chats; remove it from denied_chats first", ErrInvalidInput)
	}
	switch level {
	case "read_only":
		p.ChatPermissions[chatID] = clonePermissionMap(readOnlyChatPermissions)
	case "read_write":
		p.ChatPermissions[chatID] = clonePermissionMap(readWriteChatPermissions)
	case "none":
		denyAll := make(map[string]policies.Decision, len(policies.KnownPermissions))
		for _, op := range policies.KnownPermissions {
			denyAll[op] = policies.Deny
		}
		p.ChatPermissions[chatID] = denyAll
	case "custom":
		if len(custom) == 0 {
			return client, fmt.Errorf("%w: custom permissions required", ErrInvalidInput)
		}
		p.ChatPermissions[chatID] = map[string]policies.Decision{}
		for op, d := range custom {
			p.ChatPermissions[chatID][op] = policies.Decision(strings.ToLower(strings.TrimSpace(string(d))))
		}
	default:
		return client, fmt.Errorf("%w: unknown access level %q", ErrInvalidInput, level)
	}
	if p.ChatPermissions == nil {
		p.ChatPermissions = map[string]map[string]policies.Decision{}
	}
	if !containsStr(p.AllowedChats, chatID) {
		p.AllowedChats = append(p.AllowedChats, chatID)
	}
	p.Permissions = ensurePermissionsMap(p.Permissions)
	// Per-chat ops are only reached via explicit grants; base permissions
	// remain as configured for other chats.
	p.Version++
	if err := p.Validate(); err != nil {
		return client, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	updated, err := s.saveClientPolicy(ctx, admin, client, p)
	if err != nil {
		return client, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients.chat_access", level, "ok", 1, 0, "", "client="+clientID+" chat="+chatID))
	return updated, nil
}

// RemoveChatAccess removes a chat from a client's allowed chats and per-chat overrides.
func (s *Service) RemoveChatAccess(ctx context.Context, admin Identity, clientID, chatID string) (Client, error) {
	if err := requireAdmin(admin); err != nil {
		return Client{}, err
	}
	client, err := s.GetClient(ctx, clientID)
	if err != nil {
		return client, err
	}
	p := client.Policy.Clone()
	filtered := p.AllowedChats[:0]
	for _, c := range p.AllowedChats {
		if c != chatID {
			filtered = append(filtered, c)
		}
	}
	p.AllowedChats = filtered
	delete(p.ChatPermissions, chatID)
	p.Version++
	if err := p.Validate(); err != nil {
		return client, err
	}
	updated, err := s.saveClientPolicy(ctx, admin, client, p)
	if err != nil {
		return client, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients.chat_access", "remove", "ok", 1, 0, "", "client="+clientID+" chat="+chatID))
	return updated, nil
}

func clonePermissionMap(in map[string]policies.Decision) map[string]policies.Decision {
	out := make(map[string]policies.Decision, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func ensurePermissionsMap(in map[string]policies.Decision) map[string]policies.Decision {
	if in == nil {
		return map[string]policies.Decision{}
	}
	return in
}

// ClientInput creates or updates an MCP/API client.
type ClientInput struct {
	Name      string           `json:"name"`
	Enabled   *bool            `json:"enabled,omitempty"`
	IsAdmin   bool             `json:"is_admin,omitempty"`
	ExpiresAt int64            `json:"expires_at,omitempty"`
	Policy    *policies.Policy `json:"policy,omitempty"`
	Profile   string           `json:"profile,omitempty"`
}

// CreateClient creates a client and returns its bearer token once.
func (s *Service) CreateClient(ctx context.Context, admin Identity, in ClientInput) (Client, string, error) {
	if err := requireAdmin(admin); err != nil {
		return Client{}, "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Client{}, "", fmt.Errorf("%w: name required", ErrInvalidInput)
	}
	var p policies.Policy
	switch {
	case in.Policy != nil:
		p = in.Policy.Clone()
	case in.Profile != "":
		profiles := policies.Profiles()
		base, ok := profiles[strings.ToUpper(strings.TrimSpace(in.Profile))]
		if !ok {
			return Client{}, "", fmt.Errorf("%w: unknown profile %q", ErrInvalidInput, in.Profile)
		}
		p = base
	default:
		p = policies.Profiles()["CUSTOM"]
	}
	p.Version = 1
	p.Normalize()
	if err := p.Validate(); err != nil {
		return Client{}, "", fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if p.Profile == "" {
		p.Profile = "CUSTOM"
	}
	token := "pgw_" + randomTokenHex(32)
	id := "cli-" + randomTokenHex(6)
	now := time.Now().Unix()
	enabled := 1
	if in.Enabled != nil && !*in.Enabled {
		enabled = 0
	}
	isAdmin := 0
	if in.IsAdmin {
		isAdmin = 1
	}
	policyJSON, err := json.Marshal(p)
	if err != nil {
		return Client{}, "", err
	}
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO clients(id, name, enabled, token_hash, is_admin, policy_json, created_at, updated_at, expires_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		id, name, enabled, hashToken(token), isAdmin, string(policyJSON), now, now, in.ExpiresAt)
	if err != nil {
		return Client{}, "", err
	}
	c, err := s.GetClient(ctx, id)
	if err != nil {
		return c, "", err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients", "create", "ok", 1, 0, "", "client="+id))
	return c, token, nil
}

// UpdateClient updates metadata, status, expiry or policy of a client.
func (s *Service) UpdateClient(ctx context.Context, admin Identity, id string, in ClientInput) (Client, error) {
	if err := requireAdmin(admin); err != nil {
		return Client{}, err
	}
	c, err := s.GetClient(ctx, id)
	if err != nil {
		return c, err
	}
	if strings.TrimSpace(in.Name) != "" {
		c.Name = strings.TrimSpace(in.Name)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.ExpiresAt != 0 {
		c.ExpiresAt = in.ExpiresAt
	}
	if in.Profile != "" && in.Policy == nil {
		p, err := policies.ApplyProfile(&c.Policy, in.Profile)
		if err != nil {
			return c, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		c.Policy = p
	}
	if in.Policy != nil {
		p := in.Policy.Clone()
		p.Version = c.Policy.Version + 1
		if p.Version < 1 {
			p.Version = 1
		}
		p.Normalize()
		if err := p.Validate(); err != nil {
			return c, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if p.Profile == "" {
			p.Profile = "CUSTOM"
		}
		c.Policy = p
	}
	return s.updateClientRow(ctx, admin, c)
}

// PutClientPolicy replaces a client's policy after validation.
func (s *Service) PutClientPolicy(ctx context.Context, admin Identity, id string, p policies.Policy) (Client, error) {
	if err := requireAdmin(admin); err != nil {
		return Client{}, err
	}
	c, err := s.GetClient(ctx, id)
	if err != nil {
		return c, err
	}
	p.Normalize()
	if p.Profile == "" {
		p.Profile = "CUSTOM"
	}
	p.Version = c.Policy.Version + 1
	if err := p.Validate(); err != nil {
		return c, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	return s.saveClientPolicy(ctx, admin, c, p)
}

func (s *Service) saveClientPolicy(ctx context.Context, admin Identity, c Client, p policies.Policy) (Client, error) {
	c.Policy = p
	return s.updateClientRow(ctx, admin, c)
}

func (s *Service) updateClientRow(ctx context.Context, admin Identity, c Client) (Client, error) {
	policyJSON, err := json.Marshal(c.Policy)
	if err != nil {
		return c, err
	}
	enabled, isAdmin := 0, 0
	if c.Enabled {
		enabled = 1
	}
	if c.IsAdmin {
		isAdmin = 1
	}
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx,
		`UPDATE clients SET name=?, enabled=?, is_admin=?, policy_json=?, updated_at=?, expires_at=? WHERE id=?`,
		c.Name, enabled, isAdmin, string(policyJSON), now, c.ExpiresAt, c.ID)
	if err != nil {
		return c, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients", "update", "ok", 1, 0, "", "client="+c.ID))
	return s.GetClient(ctx, c.ID)
}

// RotateClientToken issues a fresh bearer token and invalidates the old one.
func (s *Service) RotateClientToken(ctx context.Context, admin Identity, id string) (string, error) {
	if err := requireAdmin(admin); err != nil {
		return "", err
	}
	if _, err := s.GetClient(ctx, id); err != nil {
		return "", err
	}
	token := "pgw_" + randomTokenHex(32)
	_, err := s.Store.DB.ExecContext(ctx, `UPDATE clients SET token_hash=?, updated_at=? WHERE id=?`,
		hashToken(token), time.Now().Unix(), id)
	if err != nil {
		return "", err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients", "rotate_token", "ok", 1, 0, "", "client="+id))
	return token, nil
}

// DeleteClient removes a client, revokes its token immediately and detaches
// any storage vault assignments so a future client reusing the id cannot
// inherit access.
func (s *Service) DeleteClient(ctx context.Context, admin Identity, id string) error {
	if err := requireAdmin(admin); err != nil {
		return err
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_vault_clients WHERE client_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM clients WHERE id=?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.clients", "delete", "ok", 1, 0, "", "client="+id))
	return nil
}

// PolicyRecord is a reusable named policy stored in the policies table.
type PolicyRecord struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Profile   string          `json:"profile"`
	Config    policies.Policy `json:"config"`
	IsDefault bool            `json:"is_default"`
	Version   int             `json:"version"`
	UpdatedAt int64           `json:"updated_at"`
}

func (s *Service) ListPolicies(ctx context.Context) ([]PolicyRecord, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, name, profile, config_json, is_default, version, updated_at FROM policies ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PolicyRecord
	for rows.Next() {
		var p PolicyRecord
		var cfg string
		var isDef int
		if err := rows.Scan(&p.ID, &p.Name, &p.Profile, &cfg, &isDef, &p.Version, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.IsDefault = isDef == 1
		_ = json.Unmarshal([]byte(cfg), &p.Config)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) GetPolicy(ctx context.Context, id string) (PolicyRecord, error) {
	var p PolicyRecord
	var cfg string
	var isDef int
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, name, profile, config_json, is_default, version, updated_at FROM policies WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Profile, &cfg, &isDef, &p.Version, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.IsDefault = isDef == 1
	_ = json.Unmarshal([]byte(cfg), &p.Config)
	return p, nil
}

// SavePolicy creates or updates a named policy template.
func (s *Service) SavePolicy(ctx context.Context, admin Identity, p PolicyRecord) (PolicyRecord, error) {
	if err := requireAdmin(admin); err != nil {
		return p, err
	}
	if strings.TrimSpace(p.Name) == "" {
		return p, fmt.Errorf("%w: name required", ErrInvalidInput)
	}
	p.Config.Normalize()
	if p.Config.Profile == "" {
		p.Config.Profile = "CUSTOM"
	}
	if err := p.Config.Validate(); err != nil {
		return p, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if p.ID == "" {
		p.ID = "pol-" + randomTokenHex(6)
		p.Version = 1
	}
	existing, err := s.GetPolicy(ctx, p.ID)
	if err == nil && p.Version <= existing.Version {
		p.Version = existing.Version + 1
	}
	cfg, _ := json.Marshal(p.Config)
	now := time.Now().Unix()
	isDef := 0
	if p.IsDefault {
		isDef = 1
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE policies SET is_default=0`)
	}
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO policies(id, name, profile, config_json, is_default, version, updated_at) VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, profile=excluded.profile, config_json=excluded.config_json,
		   is_default=excluded.is_default, version=excluded.version, updated_at=excluded.updated_at`,
		p.ID, p.Name, p.Config.Profile, string(cfg), isDef, p.Version, now)
	if err != nil {
		return p, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.policies", "save", "ok", 1, 0, "", "policy="+p.ID))
	return s.GetPolicy(ctx, p.ID)
}

func (s *Service) DeletePolicy(ctx context.Context, admin Identity, id string) error {
	if err := requireAdmin(admin); err != nil {
		return err
	}
	_, err := s.Store.DB.ExecContext(ctx, `DELETE FROM policies WHERE id=?`, id)
	return err
}

// SystemStats is the data returned by dashboard and diagnostics endpoints.
type SystemStats struct {
	Version       string                 `json:"version"`
	GoVersion     string                 `json:"go_version"`
	UptimeSeconds int64                  `json:"uptime_seconds"`
	StartedAt     int64                  `json:"started_at"`
	Counts        map[string]int64       `json:"counts"`
	DBSizeBytes   int64                  `json:"db_size_bytes"`
	StorageBytes  int64                  `json:"storage_bytes"`
	Memory        map[string]any         `json:"memory"`
	Metrics       map[string]int64       `json:"metrics"`
	Cooldowns     []map[string]any       `json:"cooldowns,omitempty"`
	Viber         *viberlocal.Stats      `json:"viber,omitempty"`
	Telegram      *TelegramPersonalStats `json:"telegram_personal,omitempty"`
	VK            *VKStats               `json:"vk,omitempty"`
}

// Stats collects bounded system statistics for the dashboard.
func (s *Service) Stats(ctx context.Context) SystemStats {
	st := SystemStats{
		Version: "1.0.0", GoVersion: runtime.Version(),
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
		StartedAt:     s.startedAt.Unix(),
		Counts:        map[string]int64{},
	}
	queries := map[string]string{
		"accounts":          `SELECT COUNT(*) FROM accounts`,
		"clients":           `SELECT COUNT(*) FROM clients`,
		"chats_cached":      `SELECT COUNT(*) FROM chats`,
		"messages_cached":   `SELECT COUNT(*) FROM messages`,
		"approvals_pending": `SELECT COUNT(*) FROM approvals WHERE status='pending'`,
		"outbox_queued":     `SELECT COUNT(*) FROM outbox WHERE status IN ('queued','pending_approval')`,
		"exports":           `SELECT COUNT(*) FROM exports`,
		"audit_events":      `SELECT COUNT(*) FROM audit`,
	}
	for k, q := range queries {
		var n int64
		if err := s.Store.DB.QueryRowContext(ctx, q).Scan(&n); err == nil {
			st.Counts[k] = n
		}
	}
	if fi, err := osStat(s.Cfg.AbsPath("gateway.db")); err == nil {
		st.DBSizeBytes = fi
	}
	if n, err := dirSize(s.Cfg.Storage.DataDir); err == nil {
		st.StorageBytes = n
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	st.Memory = map[string]any{
		"alloc_bytes":      ms.Alloc,
		"heap_inuse_bytes": ms.HeapInuse,
		"sys_bytes":        ms.Sys,
		"num_gc":           ms.NumGC,
	}
	st.Metrics = map[string]int64{
		"cache_hits":      s.metrics.cacheHits.Load(),
		"cache_misses":    s.metrics.cacheMisses.Load(),
		"upstream_calls":  s.metrics.upstreamCalls.Load(),
		"denied":          s.metrics.denied.Load(),
		"approval_needed": s.metrics.approvalNeeded.Load(),
		"rate_limits":     s.metrics.rateLimits.Load(),
		"deduped":         s.metrics.deduped.Load(),
	}
	if cds, err := s.Sched.ActiveCooldowns(ctx); err == nil {
		for _, cd := range cds {
			st.Cooldowns = append(st.Cooldowns, map[string]any{
				"account_id": cd.AccountID, "operation": cd.Operation, "until": cd.Until, "reason": cd.Reason,
			})
		}
	}
	if vs := s.ViberLocalStats(ctx); vs.Configured {
		v := vs
		st.Viber = &v
	}
	if ts := s.TelegramPersonalStats(ctx); ts.Configured {
		tg := ts
		st.Telegram = &tg
	}
	if vs := s.VKStats(ctx); vs.Configured {
		v := vs
		st.VK = &v
	}
	return st
}

// Diagnostics returns per-account adapter state and capability information.
type AccountDiagnostics struct {
	Account      Account            `json:"account"`
	Running      bool               `json:"running"`
	AdapterState string             `json:"adapter_state,omitempty"`
	Capabilities map[string]string  `json:"capabilities,omitempty"`
	Cooldown     *schedulerCooldown `json:"cooldown,omitempty"`
	Healthy      bool               `json:"healthy"`
}

type schedulerCooldown struct {
	Operation string `json:"operation"`
	Until     string `json:"until"`
	Reason    string `json:"reason"`
}

func (s *Service) Diagnostics(ctx context.Context) ([]AccountDiagnostics, error) {
	return s.DiagnosticsAccounts(ctx, nil)
}

// DiagnosticsAccounts returns diagnostics for the requested account ids, or
// every account when ids is empty. Scoping to the visible page avoids running
// health checks for accounts that are not currently displayed.
func (s *Service) DiagnosticsAccounts(ctx context.Context, ids []string) ([]AccountDiagnostics, error) {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		wanted := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				wanted[id] = struct{}{}
			}
		}
		filtered := accounts[:0]
		for _, acc := range accounts {
			if _, ok := wanted[acc.ID]; ok {
				filtered = append(filtered, acc)
			}
		}
		accounts = filtered
	}
	var out []AccountDiagnostics
	for _, acc := range accounts {
		d := AccountDiagnostics{Account: acc}
		if a, err := s.GetAdapter(acc.ID); err == nil {
			d.Running = true
			d.AdapterState = string(a.AuthState())
			d.Capabilities = map[string]string{}
			for k, v := range a.Capabilities() {
				d.Capabilities[k] = string(v)
			}
			if err := a.HealthCheck(ctx); err == nil && a.AuthState() == adapters.AuthReady {
				d.Healthy = true
			}
		} else {
			d.Running = false
			d.Capabilities = map[string]string{}
		}
		if cd, err := s.Sched.Cooldown(ctx, acc.ID, "all"); err == nil && cd != nil {
			d.Cooldown = &schedulerCooldown{Operation: cd.Operation, Until: cd.Until.Format(time.RFC3339), Reason: cd.Reason}
		}
		out = append(out, d)
	}
	return out, nil
}

func osStat(path string) (int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total, err
}
