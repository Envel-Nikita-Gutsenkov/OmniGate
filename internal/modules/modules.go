// Package modules manages optional, disableable MCP modules (browser and
// cloud drive). Each module is gated by a static config switch, a runtime
// enabled flag and its own bearer credential; module settings live in the
// existing settings KV table.
package modules

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/audit"
	"private-gateway/internal/auth"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
)

const (
	Browser = "browser"
	Drive   = "drive"
	AI      = "ai"

	tokenPrefix = "pgw_mod_"
)

var (
	ErrUnknownModule = errors.New("unknown module")
	ErrInvalidConfig = errors.New("invalid module config")

	moduleIDs = []string{Browser, Drive, AI}
	shareName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	extRe     = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)
	ifaceRe   = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
)

// BrowserConfig is the validated runtime configuration of the browser module.
type BrowserConfig struct {
	CDPURL              string   `json:"cdp_url,omitempty"`
	Executable          string   `json:"executable,omitempty"`
	Headless            bool     `json:"headless"`
	UserDataDir         string   `json:"user_data_dir,omitempty"`
	ListMode            string   `json:"list_mode,omitempty"`
	Hosts               []string `json:"hosts,omitempty"`
	AllowedHosts        []string `json:"allowed_hosts,omitempty"`
	AllowPrivateNetwork bool     `json:"allow_private_network"`
	EgressMode          string   `json:"egress_mode,omitempty"`
	DirectInterface     string   `json:"direct_interface,omitempty"`
	DirectProxyURL      string   `json:"direct_proxy_url,omitempty"`
	ProxyHost           string   `json:"proxy_host,omitempty"`
	MaxTimeoutSec       int      `json:"max_timeout_sec"`
	MaxResponseKB       int      `json:"max_response_kb"`
	IdleCloseSec        int      `json:"idle_close_sec"`
}

// DriveShare is one shared local folder.
type DriveShare struct {
	Name              string   `json:"name"`
	Path              string   `json:"path"`
	ReadOnly          bool     `json:"read_only"`
	MaxFileMB         int      `json:"max_file_mb"`
	AllowedExtensions []string `json:"allowed_extensions,omitempty"`
	MaxTotalMB        int      `json:"max_total_mb"`
}

// DriveConfig is the validated runtime configuration of the drive module.
type DriveConfig struct {
	Shares []DriveShare `json:"shares"`
}

// DefaultBrowserConfig returns safe defaults.
func DefaultBrowserConfig() BrowserConfig {
	return BrowserConfig{
		Headless: true, ListMode: "allowlist", EgressMode: "default",
		MaxTimeoutSec: 30, MaxResponseKB: 512, IdleCloseSec: 120,
	}
}

// DefaultDriveConfig returns an empty share list.
func DefaultDriveConfig() DriveConfig { return DriveConfig{Shares: []DriveShare{}} }

// ParseBrowserConfig decodes and validates a browser module config map.
func ParseBrowserConfig(in map[string]any) (BrowserConfig, error) {
	cfg := DefaultBrowserConfig()
	if len(in) > 0 {
		raw, _ := json.Marshal(in)
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
	}
	cfg.CDPURL = strings.TrimSpace(cfg.CDPURL)
	cfg.Executable = strings.TrimSpace(cfg.Executable)
	cfg.UserDataDir = strings.TrimSpace(cfg.UserDataDir)
	if cfg.CDPURL != "" && !strings.HasPrefix(cfg.CDPURL, "http://") && !strings.HasPrefix(cfg.CDPURL, "https://") {
		return cfg, fmt.Errorf("%w: cdp_url must be http:// or https://", ErrInvalidConfig)
	}
	if strings.Contains(cfg.CDPURL, "@") {
		return cfg, fmt.Errorf("%w: cdp_url must not contain credentials", ErrInvalidConfig)
	}
	if cfg.MaxTimeoutSec <= 0 || cfg.MaxTimeoutSec > 120 {
		return cfg, fmt.Errorf("%w: max_timeout_sec must be 1..120", ErrInvalidConfig)
	}
	if cfg.MaxResponseKB <= 0 || cfg.MaxResponseKB > 4096 {
		return cfg, fmt.Errorf("%w: max_response_kb must be 1..4096", ErrInvalidConfig)
	}
	if cfg.IdleCloseSec <= 0 || cfg.IdleCloseSec > 3600 {
		return cfg, fmt.Errorf("%w: idle_close_sec must be 1..3600", ErrInvalidConfig)
	}
	mode, err := normalizeListMode(cfg.ListMode)
	if err != nil {
		return cfg, err
	}
	cfg.ListMode = mode
	rawHosts := cfg.Hosts
	if len(rawHosts) == 0 {
		rawHosts = cfg.AllowedHosts
	}
	cleaned, err := cleanHostList(rawHosts)
	if err != nil {
		return cfg, err
	}
	// Keep allowed_hosts as a backwards-compatible mirror of the canonical
	// hosts list so older admin clients keep showing existing entries.
	cfg.Hosts = cleaned
	cfg.AllowedHosts = cleaned
	egress, err := normalizeEgressMode(cfg.EgressMode)
	if err != nil {
		return cfg, err
	}
	cfg.EgressMode = egress
	cfg.DirectInterface = strings.TrimSpace(cfg.DirectInterface)
	if cfg.DirectInterface != "" && (!ifaceRe.MatchString(cfg.DirectInterface) || cfg.DirectInterface == "." || cfg.DirectInterface == "..") {
		return cfg, fmt.Errorf("%w: direct_interface must be a valid interface name (max 15 chars)", ErrInvalidConfig)
	}
	cfg.DirectProxyURL = strings.TrimSpace(cfg.DirectProxyURL)
	if cfg.DirectProxyURL != "" {
		u, err := url.Parse(cfg.DirectProxyURL)
		if err != nil || u.Scheme != "http" || u.Host == "" || u.Hostname() == "" {
			return cfg, fmt.Errorf("%w: direct_proxy_url must be http://host:port", ErrInvalidConfig)
		}
		if u.User != nil {
			return cfg, fmt.Errorf("%w: direct_proxy_url must not contain credentials", ErrInvalidConfig)
		}
		if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return cfg, fmt.Errorf("%w: direct_proxy_url must not contain a path, query or fragment", ErrInvalidConfig)
		}
	}
	if cfg.EgressMode == "direct" && cfg.DirectInterface == "" && cfg.DirectProxyURL == "" {
		return cfg, fmt.Errorf("%w: direct egress requires direct_interface or direct_proxy_url", ErrInvalidConfig)
	}
	cfg.ProxyHost = strings.TrimSpace(cfg.ProxyHost)
	if cfg.ProxyHost != "" && net.ParseIP(cfg.ProxyHost) == nil {
		return cfg, fmt.Errorf("%w: proxy_host must be an IP address", ErrInvalidConfig)
	}
	if cfg.Executable != "" && !filepath.IsAbs(cfg.Executable) {
		return cfg, fmt.Errorf("%w: executable must be an absolute path", ErrInvalidConfig)
	}
	if cfg.UserDataDir != "" && !filepath.IsAbs(cfg.UserDataDir) {
		return cfg, fmt.Errorf("%w: user_data_dir must be an absolute path", ErrInvalidConfig)
	}
	return cfg, nil
}

func normalizeListMode(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "allowlist", "whitelist", "allow":
		return "allowlist", nil
	case "blacklist", "denylist", "blocklist":
		return "blacklist", nil
	default:
		return "", fmt.Errorf("%w: list_mode must be allowlist or blacklist", ErrInvalidConfig)
	}
}

func normalizeEgressMode(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "default", "vpn":
		return "default", nil
	case "direct", "bypass", "bypass_vpn":
		return "direct", nil
	default:
		return "", fmt.Errorf("%w: egress_mode must be default or direct", ErrInvalidConfig)
	}
}

func cleanHostList(in []string) ([]string, error) {
	cleaned := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, h := range in {
		h = strings.ToLower(strings.TrimSpace(h))
		h = strings.TrimSuffix(h, ".")
		if h == "" {
			continue
		}
		if strings.ContainsAny(h, "/ :?#@") {
			return nil, fmt.Errorf("%w: invalid host %q", ErrInvalidConfig, h)
		}
		if !seen[h] {
			seen[h] = true
			cleaned = append(cleaned, h)
		}
	}
	return cleaned, nil
}

// ParseDriveConfig decodes and validates a drive module config map. A share
// is read-only unless it explicitly sets read_only=false.
func ParseDriveConfig(in map[string]any) (DriveConfig, error) {
	cfg := DefaultDriveConfig()
	if len(in) > 0 {
		type rawShare struct {
			Name              string   `json:"name"`
			Path              string   `json:"path"`
			ReadOnly          *bool    `json:"read_only"`
			MaxFileMB         int      `json:"max_file_mb"`
			AllowedExtensions []string `json:"allowed_extensions"`
			MaxTotalMB        int      `json:"max_total_mb"`
		}
		raw := struct {
			Shares []rawShare `json:"shares"`
		}{}
		enc, _ := json.Marshal(in)
		if err := json.Unmarshal(enc, &raw); err != nil {
			return cfg, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
		for _, rs := range raw.Shares {
			ro := true
			if rs.ReadOnly != nil {
				ro = *rs.ReadOnly
			}
			cfg.Shares = append(cfg.Shares, DriveShare{
				Name: rs.Name, Path: rs.Path, ReadOnly: ro,
				MaxFileMB: rs.MaxFileMB, AllowedExtensions: rs.AllowedExtensions,
				MaxTotalMB: rs.MaxTotalMB,
			})
		}
	}
	if cfg.Shares == nil {
		cfg.Shares = []DriveShare{}
	}
	if len(cfg.Shares) > 16 {
		return cfg, fmt.Errorf("%w: at most 16 shares", ErrInvalidConfig)
	}
	seen := map[string]bool{}
	for i := range cfg.Shares {
		s := &cfg.Shares[i]
		s.Name = strings.TrimSpace(s.Name)
		s.Path = filepath.Clean(strings.TrimSpace(s.Path))
		if !shareName.MatchString(s.Name) {
			return cfg, fmt.Errorf("%w: share name must match [a-z0-9][a-z0-9_-]{0,31}", ErrInvalidConfig)
		}
		if seen[s.Name] {
			return cfg, fmt.Errorf("%w: duplicate share name %q", ErrInvalidConfig, s.Name)
		}
		seen[s.Name] = true
		if s.Path == "." || s.Path == "" || !filepath.IsAbs(s.Path) {
			return cfg, fmt.Errorf("%w: share %q path must be absolute", ErrInvalidConfig, s.Name)
		}
		if s.MaxFileMB <= 0 || s.MaxFileMB > 2048 {
			return cfg, fmt.Errorf("%w: share %q max_file_mb must be 1..2048", ErrInvalidConfig, s.Name)
		}
		if s.MaxTotalMB <= 0 || s.MaxTotalMB > 10240 {
			return cfg, fmt.Errorf("%w: share %q max_total_mb must be 1..10240", ErrInvalidConfig, s.Name)
		}
		exts := make([]string, 0, len(s.AllowedExtensions))
		for _, e := range s.AllowedExtensions {
			e = strings.ToLower(strings.TrimSpace(e))
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			if !extRe.MatchString(e) {
				return cfg, fmt.Errorf("%w: share %q invalid extension %q", ErrInvalidConfig, s.Name, e)
			}
			exts = append(exts, e)
		}
		s.AllowedExtensions = exts
	}
	return cfg, nil
}

// State is the non-secret view of a module returned to the admin UI.
type State struct {
	ID            string         `json:"id"`
	MasterEnabled bool           `json:"master_enabled"`
	Enabled       bool           `json:"enabled"`
	HasToken      bool           `json:"has_token"`
	TokenCreated  int64          `json:"token_created_at"`
	Config        map[string]any `json:"config"`
	Endpoint      string         `json:"endpoint,omitempty"`
	Active        bool           `json:"active"`
}

// Manager exposes module configuration, credentials and gating.
type Manager struct {
	svc *core.Service
	cfg config.Config
	now func() time.Time

	mu      sync.Mutex
	plugins map[string]Plugin

	handlersOnce sync.Once
	handlers     map[string]http.Handler
}

func New(svc *core.Service, cfg config.Config) *Manager {
	return &Manager{svc: svc, cfg: cfg, now: time.Now, plugins: map[string]Plugin{}}
}

func (m *Manager) IDs() []string {
	ids := append([]string(nil), moduleIDs...)
	ids = append(ids, m.pluginIDs()...)
	return ids
}

func (m *Manager) MasterEnabled(id string) bool {
	switch id {
	case Browser:
		return m.cfg.Modules.Browser.Enabled
	case Drive:
		return m.cfg.Modules.Drive.Enabled
	case AI:
		return m.cfg.Modules.AI.Enabled
	}
	if p, ok := m.plugin(id); ok && p.MasterEnabled != nil {
		return p.MasterEnabled(m.cfg)
	}
	return false
}

// Endpoint returns the public MCP endpoint for the module when a public URL is set.
func (m *Manager) Endpoint(id string) string {
	if m.cfg.Public.URL == "" || id == AI {
		return ""
	}
	return strings.TrimRight(m.cfg.Public.URL, "/") + "/" + id + "/mcp"
}

func (m *Manager) settingKey(id, suffix string) (string, error) {
	if !m.knownID(id) {
		return "", ErrUnknownModule
	}
	return "module." + id + "." + suffix, nil
}

func (m *Manager) readSetting(id, suffix string) (string, error) {
	key, err := m.settingKey(id, suffix)
	if err != nil {
		return "", err
	}
	return m.svc.GetSetting(key)
}

func (m *Manager) writeSetting(id, suffix, value string) error {
	key, err := m.settingKey(id, suffix)
	if err != nil {
		return err
	}
	return m.svc.SetSetting(key, value)
}

// Get returns the non-secret state of a module.
func (m *Manager) Get(ctx context.Context, id string) (State, error) {
	if !m.knownID(id) {
		return State{}, ErrUnknownModule
	}
	st := State{ID: id, MasterEnabled: m.MasterEnabled(id), Endpoint: m.Endpoint(id), Config: map[string]any{}}
	if v, _ := m.readSetting(id, "enabled"); v == "1" {
		st.Enabled = true
	}
	if h, _ := m.readSetting(id, "token_hash"); h != "" {
		st.HasToken = true
	}
	if ts, _ := m.readSetting(id, "token_at"); ts != "" {
		var at int64
		fmt.Sscanf(ts, "%d", &at)
		st.TokenCreated = at
	}
	if raw, _ := m.readSetting(id, "config"); raw != "" {
		if plain, err := m.svc.Store.Decrypt(raw); err == nil && plain != "" {
			_ = json.Unmarshal([]byte(plain), &st.Config)
		}
	}
	if id == Browser {
		cfg, _ := ParseBrowserConfig(st.Config)
		st.Config = configToMap(cfg)
	} else if id == AI {
		cfg, _ := ai.ParseConfig(st.Config)
		st.Config = cfg.PublicMap()
		st.HasToken = cfg.APIKey != ""
		st.Active = st.MasterEnabled && st.Enabled && st.HasToken && cfg.Model != ""
	} else if id == Drive {
		cfg, _ := ParseDriveConfig(st.Config)
		st.Config = configToMap(cfg)
	} else {
		p, ok := m.plugin(id)
		if !ok {
			return State{}, ErrUnknownModule
		}
		if len(st.Config) == 0 && p.DefaultConfig != nil {
			st.Config = p.DefaultConfig()
		}
		if st.Config == nil {
			st.Config = map[string]any{}
		}
		if p.ParseConfig != nil {
			if norm, err := p.ParseConfig(st.Config); err == nil && norm != nil {
				st.Config = norm
			} else if err != nil && p.DefaultConfig != nil {
				st.Config = p.DefaultConfig()
			}
		}
	}
	if id != AI {
		st.Active = st.MasterEnabled && st.Enabled && st.HasToken
	}
	return st, nil
}

func configToMap(v any) map[string]any {
	raw, _ := json.Marshal(v)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

// Set validates and stores the runtime enabled flag and config for a module.
func (m *Manager) Set(ctx context.Context, id string, enabled bool, cfgMap map[string]any) (State, error) {
	if !m.knownID(id) {
		return State{}, ErrUnknownModule
	}
	var normalized any
	switch id {
	case Browser:
		c, err := ParseBrowserConfig(cfgMap)
		if err != nil {
			return State{}, err
		}
		normalized = c
	case Drive:
		c, err := ParseDriveConfig(cfgMap)
		if err != nil {
			return State{}, err
		}
		normalized = c
	case AI:
		c, err := ai.ParseConfig(cfgMap)
		if err != nil {
			return State{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
		// An empty API key on update keeps the previously saved key.
		prev, prevErr := m.aiConfig(ctx)
		if strings.TrimSpace(c.APIKey) == "" && prevErr == nil {
			c.APIKey = prev.APIKey
		}
		// The fallback API key follows the same write-only semantics.
		if strings.TrimSpace(c.FallbackAPIKey) == "" && prevErr == nil {
			c.FallbackAPIKey = prev.FallbackAPIKey
		}
		// Chain entry keys are write-only too: a blank key keeps the previous
		// secret for the same chain entry (matched structurally first, then by
		// position when the provider/base URL still line up).
		if len(c.Chain) > 0 && prevErr == nil {
			for i := range c.Chain {
				if strings.TrimSpace(c.Chain[i].APIKey) != "" {
					continue
				}
				for _, pe := range prev.Chain {
					if pe.APIKey != "" && pe.Provider == c.Chain[i].Provider && pe.BaseURL == c.Chain[i].BaseURL && pe.Model == c.Chain[i].Model {
						c.Chain[i].APIKey = pe.APIKey
						break
					}
				}
				if c.Chain[i].APIKey == "" && i < len(prev.Chain) && prev.Chain[i].APIKey != "" &&
					prev.Chain[i].Provider == c.Chain[i].Provider && prev.Chain[i].BaseURL == c.Chain[i].BaseURL {
					c.Chain[i].APIKey = prev.Chain[i].APIKey
				}
			}
		}
		normalized = c
	default:
		p, ok := m.plugin(id)
		if !ok {
			return State{}, ErrUnknownModule
		}
		c := cfgMap
		if c == nil {
			c = map[string]any{}
		}
		if p.ParseConfig != nil {
			norm, err := p.ParseConfig(c)
			if err != nil {
				return State{}, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
			}
			c = norm
		}
		if c == nil {
			c = map[string]any{}
		}
		normalized = c
	}
	raw, _ := json.Marshal(normalized)
	enc, err := m.svc.Store.Encrypt(string(raw))
	if err != nil {
		return State{}, err
	}
	if err := m.writeSetting(id, "config", enc); err != nil {
		return State{}, err
	}
	flag := "0"
	if enabled {
		flag = "1"
	}
	if err := m.writeSetting(id, "enabled", flag); err != nil {
		return State{}, err
	}
	m.svc.Audit.Record(ctx, audit.Event{
		ClientID: "admin", Operation: "modules.update", PolicyDecision: "admin", Result: "ok",
		Records: 1, Detail: fmt.Sprintf("module=%s enabled=%t", id, enabled), Timestamp: m.now().Unix(),
	})
	return m.Get(ctx, id)
}

// RotateToken generates a fresh module credential, stores only its hash and
// returns the plaintext credential once.
func (m *Manager) RotateToken(ctx context.Context, id string) (string, error) {
	if id != Browser && id != Drive && !m.isPlugin(id) {
		return "", ErrUnknownModule
	}
	plain := tokenPrefix + id + "_" + auth.RandomToken(32)
	if err := m.writeSetting(id, "token_hash", auth.HashToken(plain)); err != nil {
		return "", err
	}
	if err := m.writeSetting(id, "token_at", fmt.Sprint(m.now().Unix())); err != nil {
		return "", err
	}
	m.svc.Audit.Record(ctx, audit.Event{
		ClientID: "admin", Operation: "modules.credential.rotate", PolicyDecision: "admin", Result: "ok",
		Records: 1, Detail: "module=" + id, Timestamp: m.now().Unix(),
	})
	return plain, nil
}

// RevokeToken removes the module credential.
func (m *Manager) RevokeToken(ctx context.Context, id string) error {
	if id != Browser && id != Drive && !m.isPlugin(id) {
		return ErrUnknownModule
	}
	if err := m.writeSetting(id, "token_hash", ""); err != nil {
		return err
	}
	_ = m.writeSetting(id, "token_at", "")
	m.svc.Audit.Record(ctx, audit.Event{
		ClientID: "admin", Operation: "modules.credential.revoke", PolicyDecision: "admin", Result: "ok",
		Records: 1, Detail: "module=" + id, Timestamp: m.now().Unix(),
	})
	return nil
}

// Active reports whether the module can currently serve requests.
func (m *Manager) Active(ctx context.Context, id string) (State, error) {
	st, err := m.Get(ctx, id)
	if err != nil {
		return st, err
	}
	if !st.Active {
		return st, errors.New("module is not active")
	}
	return st, nil
}

// VerifyCredential checks a presented module credential in constant time.
func (m *Manager) VerifyCredential(ctx context.Context, id, presented string) bool {
	if !strings.HasPrefix(presented, tokenPrefix+id+"_") {
		return false
	}
	st, err := m.Active(ctx, id)
	if err != nil || !st.HasToken {
		return false
	}
	want, _ := m.readSetting(id, "token_hash")
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(auth.HashToken(presented))) == 1
}

// EmergencyDisabled reports whether the global emergency switch blocks remote
// module access.
func (m *Manager) EmergencyDisabled() bool {
	em := m.svc.Emergency()
	return em.DisableMCP || em.DisableExternal
}

// aiConfig loads the decrypted AI module config without exposing the API key.
func (m *Manager) aiConfig(ctx context.Context) (ai.Config, error) {
	raw, _ := m.readSetting(AI, "config")
	cfgMap := map[string]any{}
	if raw != "" {
		if plain, err := m.svc.Store.Decrypt(raw); err == nil && plain != "" {
			_ = json.Unmarshal([]byte(plain), &cfgMap)
		}
	}
	return ai.ParseConfig(cfgMap)
}

// AIConfig returns the effective AI module config including the API key for
// internal API test calls. Callers must never serialize it to responses.
func (m *Manager) AIConfig(ctx context.Context) (ai.Config, error) { return m.aiConfig(ctx) }

// Browser returns the effective browser config (defaults if unset).
func (m *Manager) Browser(ctx context.Context) (BrowserConfig, error) {
	st, err := m.Get(ctx, Browser)
	if err != nil {
		return BrowserConfig{}, err
	}
	return ParseBrowserConfig(st.Config)
}

// Drive returns the effective drive config (defaults if unset).
func (m *Manager) Drive(ctx context.Context) (DriveConfig, error) {
	st, err := m.Get(ctx, Drive)
	if err != nil {
		return DriveConfig{}, err
	}
	return ParseDriveConfig(st.Config)
}

// Audit records a module tool event. Detail must not contain credentials or
// other sensitive values; it is truncated to keep audit rows compact.
func (m *Manager) Audit(ctx context.Context, id, op, result, detail string) {
	if len(detail) > 300 {
		detail = detail[:300]
	}
	m.svc.Audit.Record(ctx, audit.Event{
		ClientID: "module:" + id, Operation: op, PolicyDecision: "module",
		Result: result, Records: 1, Detail: detail, Timestamp: m.now().Unix(),
	})
}
