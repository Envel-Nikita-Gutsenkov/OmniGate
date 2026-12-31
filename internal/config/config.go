// Package config loads and validates gateway configuration from YAML and environment.
package config

import "strings"

type Config struct {
	Server          ServerConfig          `yaml:"server" json:"server"`
	Security        SecurityConfig        `yaml:"security" json:"security"`
	Synchronization SynchronizationConfig `yaml:"synchronization" json:"synchronization"`
	Scheduler       SchedulerConfig       `yaml:"scheduler" json:"scheduler"`
	Storage         StorageConfig         `yaml:"storage" json:"storage"`
	Relay           RelayConfig           `yaml:"relay" json:"relay"`
	MCP             MCPConfig             `yaml:"mcp" json:"mcp"`
	Public          PublicConfig          `yaml:"public" json:"public"`
	OAuth           OAuthConfig           `yaml:"oauth" json:"oauth"`
	Modules         ModulesConfig         `yaml:"modules" json:"modules"`
	Integrations    IntegrationsConfig    `yaml:"integrations" json:"integrations"`
	Sentry          SentryConfig          `yaml:"sentry" json:"sentry"`
	FortenLog       FortenLogConfig       `yaml:"fortenlog" json:"fortenlog"`
	Diagnostics     DiagnosticsConfig     `yaml:"diagnostics" json:"diagnostics"`
}

// DiagnosticsConfig controls the compact rotating diagnostics log. Warning and
// error records are aggregated per message within WindowSeconds and written once
// per burst/window, with bounded file size and backup count.
type DiagnosticsConfig struct {
	Enabled       bool   `yaml:"enabled" json:"enabled"`
	LogPath       string `yaml:"log_path,omitempty" json:"log_path,omitempty"`
	MaxBytes      int    `yaml:"max_bytes" json:"max_bytes"`
	MaxFiles      int    `yaml:"max_files" json:"max_files"` // backups to keep; current file is extra
	WindowSeconds int    `yaml:"window_seconds" json:"window_seconds"`
	FlushSeconds  int    `yaml:"flush_seconds" json:"flush_seconds"`
}

// SentryConfig configures the read-only Sentry lookup used by the AI
// assistant. The auth token and DSN are secrets: they are loaded from the
// environment, omitted from JSON and stripped by Redacted. The client is
// GET-only.
type SentryConfig struct {
	Enabled   bool   `yaml:"enabled" json:"enabled"`
	Org       string `yaml:"org" json:"org"`
	OrgID     string `yaml:"org_id" json:"org_id"`
	Project   string `yaml:"project" json:"project"`
	ProjectID string `yaml:"project_id" json:"project_id"`
	Region    string `yaml:"region" json:"region"`
	APIURL    string `yaml:"api_url" json:"api_url"`
	AuthToken string `yaml:"auth_token" json:"-"`
	DSN       string `yaml:"dsn" json:"-"`
}

// Configured reports whether the minimum read-only lookup fields are set.
func (s SentryConfig) Configured() bool {
	return strings.TrimSpace(s.Org) != "" && strings.TrimSpace(s.Project) != "" && strings.TrimSpace(s.AuthToken) != ""
}

// FortenLogConfig configures the read-only FortenLog lookup used by the AI
// assistant (https://github.com/Envel-Nikita-Gutsenkov/FortenLog). The token
// is a secret: it is loaded from the environment, omitted from JSON and
// stripped by Redacted. The client is GET-only and uses a read-only API key.
//
// Link templates are optional and fully configurable: FortenLog deployments
// may use different web routes, so no deep-link format is assumed. Templates
// support {project_id}, {issue_id} and {event_id} placeholders and may be
// absolute https URLs or paths relative to UIURL.
type FortenLogConfig struct {
	Enabled            bool   `yaml:"enabled" json:"enabled"`
	BaseURL            string `yaml:"base_url" json:"base_url"`
	Token              string `yaml:"token" json:"-"`
	ProjectID          string `yaml:"project_id" json:"project_id"`
	TimeoutSec         int    `yaml:"timeout_seconds" json:"timeout_seconds"`
	UIURL              string `yaml:"ui_url" json:"ui_url"`
	ProjectURLTemplate string `yaml:"project_url_template" json:"project_url_template"`
	IssueURLTemplate   string `yaml:"issue_url_template" json:"issue_url_template"`
	EventURLTemplate   string `yaml:"event_url_template" json:"event_url_template"`
}

// Configured reports whether the minimum read-only lookup fields are set.
func (f FortenLogConfig) Configured() bool {
	return strings.TrimSpace(f.BaseURL) != "" && strings.TrimSpace(f.Token) != ""
}

// PublicConfig controls the separate internet-facing HTTP listener that
// exposes only OAuth metadata, OAuth endpoints and module MCP endpoints. The
// admin web interface is never mounted on it.
type PublicConfig struct {
	Enabled     bool   `yaml:"enabled" json:"enabled"`
	ListenAddr  string `yaml:"listen_addr" json:"listen_addr"`
	URL         string `yaml:"url" json:"url"`   // public origin, e.g. https://mcp.example.com
	Host        string `yaml:"host" json:"host"` // optional allowed Host header (defaults to URL host)
	TLSCertFile string `yaml:"tls_cert_file" json:"tls_cert_file"`
	TLSKeyFile  string `yaml:"tls_key_file" json:"tls_key_file"`
	// TrustedProxies lists IPs/CIDRs of reverse proxies allowed to supply
	// X-Real-IP / X-Forwarded-For for rate limiting and audit attribution.
	// Forwarding headers from any other peer are ignored. Defaults to loopback.
	TrustedProxies []string `yaml:"trusted_proxies" json:"trusted_proxies"`
}

// OAuthConfig configures the OAuth 2.1 authorization server for MCP.
type OAuthConfig struct {
	Enabled                  bool `yaml:"enabled" json:"enabled"`
	AccessTokenMinutes       int  `yaml:"access_token_minutes" json:"access_token_minutes"`
	RefreshTokenDays         int  `yaml:"refresh_token_days" json:"refresh_token_days"`
	CodeMinutes              int  `yaml:"code_minutes" json:"code_minutes"`
	AllowDynamicRegistration bool `yaml:"allow_dynamic_registration" json:"allow_dynamic_registration"`
	RequireMFA               bool `yaml:"require_mfa" json:"require_mfa"`
}

// ModulesConfig holds master availability switches for optional MCP modules.
// Runtime configuration and per-module tokens are managed in the web UI.
type ModulesConfig struct {
	Browser BrowserModuleConfig `yaml:"browser" json:"browser"`
	Drive   DriveModuleConfig   `yaml:"drive" json:"drive"`
	AI      AIModuleConfig      `yaml:"ai" json:"ai"`
}

type BrowserModuleConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type DriveModuleConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

// AIModuleConfig is the master availability switch for the optional AI
// assistant module. The runtime enable flag and provider config live in the UI.
type AIModuleConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type ServerConfig struct {
	Mode            string   `yaml:"mode" json:"mode"`
	AdminHost       string   `yaml:"admin_host" json:"admin_host"`
	AdminPort       int      `yaml:"admin_port" json:"admin_port"`
	PublicTLSHost   string   `yaml:"public_tls_host" json:"public_tls_host"`
	PublicTLSPort   int      `yaml:"public_tls_port" json:"public_tls_port"`
	MCPPort         int      `yaml:"mcp_port" json:"mcp_port"`
	PublicAdmin     bool     `yaml:"public_admin" json:"public_admin"`
	PublicMCP       bool     `yaml:"public_mcp" json:"public_mcp"`
	TLSCertFile     string   `yaml:"tls_cert_file" json:"tls_cert_file"`
	TLSKeyFile      string   `yaml:"tls_key_file" json:"tls_key_file"`
	AllowedOrigins  []string `yaml:"allowed_origins" json:"allowed_origins"`
	ReadTimeoutSec  int      `yaml:"read_timeout_seconds" json:"read_timeout_seconds"`
	WriteTimeoutSec int      `yaml:"write_timeout_seconds" json:"write_timeout_seconds"`
}

type SecurityConfig struct {
	DefaultPolicy          string `yaml:"default_policy" json:"default_policy"`
	RequireMFA             bool   `yaml:"require_mfa" json:"require_mfa"`
	SessionTimeoutMinutes  int    `yaml:"session_timeout_minutes" json:"session_timeout_minutes"`
	ExternalProcessing     bool   `yaml:"external_processing" json:"external_processing"`
	OutgoingMessages       bool   `yaml:"outgoing_messages" json:"outgoing_messages"`
	RequireApprovalDefault bool   `yaml:"require_approval_default" json:"require_approval_default"`
	MaxLoginAttempts       int    `yaml:"max_login_attempts" json:"max_login_attempts"`
	MaxBodyBytes           int64  `yaml:"max_body_bytes" json:"max_body_bytes"`
}

type SynchronizationConfig struct {
	Mode                   string `yaml:"mode" json:"mode"`
	InitialChatLimit       int    `yaml:"initial_chat_limit" json:"initial_chat_limit"`
	InitialMessageLimit    int    `yaml:"initial_message_limit" json:"initial_message_limit"`
	MaxMessagesPerRequest  int    `yaml:"max_messages_per_request" json:"max_messages_per_request"`
	HistoricalBackfill     bool   `yaml:"historical_backfill" json:"historical_backfill"`
	AutomaticMediaDownload bool   `yaml:"automatic_media_download" json:"automatic_media_download"`
	AutomaticReadReceipts  bool   `yaml:"automatic_read_receipts" json:"automatic_read_receipts"`
	AutomaticContactSync   bool   `yaml:"automatic_contact_sync" json:"automatic_contact_sync"`
}

type SchedulerConfig struct {
	HistoryConcurrency     int  `yaml:"history_concurrency" json:"history_concurrency"`
	RefreshIntervalSeconds int  `yaml:"refresh_interval_seconds" json:"refresh_interval_seconds"`
	PersistCooldowns       bool `yaml:"persist_cooldowns" json:"persist_cooldowns"`
	DownloadConcurrency    int  `yaml:"download_concurrency" json:"download_concurrency"`
	RequestsPerMinute      int  `yaml:"requests_per_minute" json:"requests_per_minute"`
	AccountOpsPerMinute    int  `yaml:"account_ops_per_minute" json:"account_ops_per_minute"`
	MaxQueueSize           int  `yaml:"max_queue_size" json:"max_queue_size"`
	RequestTimeoutSeconds  int  `yaml:"request_timeout_seconds" json:"request_timeout_seconds"`
}

type StorageConfig struct {
	DataDir              string `yaml:"data_dir" json:"data_dir"`
	Encrypted            bool   `yaml:"encrypted" json:"encrypted"`
	CacheLimitMB         int    `yaml:"cache_limit_mb" json:"cache_limit_mb"`
	AttachmentLimitMB    int    `yaml:"attachment_limit_mb" json:"attachment_limit_mb"`
	ExportRetentionHours int    `yaml:"export_retention_hours" json:"export_retention_hours"`
	RetentionDays        int    `yaml:"retention_days" json:"retention_days"`
	MaxExportMB          int    `yaml:"max_export_mb" json:"max_export_mb"`
}

type RelayConfig struct {
	Enabled         bool   `yaml:"enabled" json:"enabled"`
	Endpoint        string `yaml:"endpoint" json:"endpoint"`
	Domain          string `yaml:"domain" json:"domain"`
	TunnelSecret    string `yaml:"tunnel_secret" json:"-"`
	PairingToken    string `yaml:"pairing_token" json:"-"`
	CertFingerprint string `yaml:"cert_fingerprint" json:"cert_fingerprint"`
	ListenAddr      string `yaml:"listen_addr" json:"listen_addr"`
	PublicAddr      string `yaml:"public_addr" json:"public_addr"`
	DataDir         string `yaml:"data_dir" json:"data_dir"`
}

type MCPConfig struct {
	Enabled      bool   `yaml:"enabled" json:"enabled"`
	Transport    string `yaml:"transport" json:"transport"`
	RemoteAccess bool   `yaml:"remote_access" json:"remote_access"`
	StdioToken   string `yaml:"stdio_token" json:"-"`
}

type IntegrationsConfig struct {
	Telegram TelegramConfig `yaml:"telegram" json:"telegram"`
	Viber    ViberConfig    `yaml:"viber" json:"viber"`
	VK       VKConfig       `yaml:"vk" json:"vk"`
}

type TelegramConfig struct {
	Enabled      bool                    `yaml:"enabled" json:"enabled"`
	TDLibEnabled bool                    `yaml:"tdlib_enabled" json:"tdlib_enabled"`
	TDLibDir     string                  `yaml:"tdlib_dir" json:"tdlib_dir"`
	Secretary    TelegramSecretaryConfig `yaml:"secretary" json:"secretary"`
}

// TelegramSecretaryConfig configures Telegram Business (Secretary Mode) via the
// official Bot API. Only owners (business connection owners) listed in
// AllowedUserIDs may access the bot; the token is never included in exported
// configuration or logs.
type TelegramSecretaryConfig struct {
	Enabled        bool    `yaml:"enabled" json:"enabled"`
	BotToken       string  `yaml:"bot_token" json:"-"`
	AllowedUserIDs []int64 `yaml:"allowed_user_ids" json:"allowed_user_ids"`
	// AllowedUsernames lists Telegram usernames (without @) allowed to access
	// the bot in addition to numeric AllowedUserIDs.
	AllowedUsernames []string `yaml:"allowed_usernames" json:"allowed_usernames"`
	PollTimeoutSec   int      `yaml:"poll_timeout_seconds" json:"poll_timeout_seconds"`
	LogRetentionDays int      `yaml:"log_retention_days" json:"log_retention_days"`
	CacheLimitMB     int      `yaml:"cache_limit_mb" json:"cache_limit_mb"`
}

const DefaultTelegramSecretaryUserID int64 = 100000001

type ViberConfig struct {
	Enabled    bool `yaml:"enabled" json:"enabled"`
	ImportOnly bool `yaml:"import_only" json:"import_only"`
}

type VKConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Bootstrap settings: when AccessToken and GroupID are supplied via env
	// (GATEWAY_VK_ACCESS_TOKEN / GATEWAY_VK_GROUP_ID) OmniGate creates the VK
	// community bot account on startup. The admin UI path stores the token
	// encrypted in the account instead. AccessToken and Confirmation are
	// secrets and never serialized or returned by the API.
	AccessToken  string `yaml:"access_token,omitempty" json:"-"`
	GroupID      string `yaml:"group_id,omitempty" json:"group_id,omitempty"`
	Confirmation string `yaml:"confirmation,omitempty" json:"-"`
}

// Configured reports whether bootstrap VK credentials are present.
func (v VKConfig) Configured() bool {
	return strings.TrimSpace(v.AccessToken) != "" && strings.TrimSpace(v.GroupID) != ""
}

func Default() Config {
	return Config{
		Server: ServerConfig{
			Mode: "local", AdminHost: "127.0.0.1", AdminPort: 8787,
			PublicTLSHost: "127.0.0.1", PublicTLSPort: 8443, MCPPort: 8788,
			PublicAdmin: false, PublicMCP: false, ReadTimeoutSec: 15, WriteTimeoutSec: 60,
		},
		Security: SecurityConfig{
			DefaultPolicy: "deny", RequireMFA: false, SessionTimeoutMinutes: 15,
			ExternalProcessing: false, OutgoingMessages: false, RequireApprovalDefault: true,
			MaxLoginAttempts: 5, MaxBodyBytes: 4 << 20,
		},
		Synchronization: SynchronizationConfig{
			Mode: "manual_refresh", InitialChatLimit: 20, InitialMessageLimit: 20,
			MaxMessagesPerRequest: 50, HistoricalBackfill: false,
			AutomaticMediaDownload: false, AutomaticReadReceipts: false, AutomaticContactSync: false,
		},
		Scheduler: SchedulerConfig{
			HistoryConcurrency: 1, RefreshIntervalSeconds: 60, PersistCooldowns: true,
			DownloadConcurrency: 1, RequestsPerMinute: 120, AccountOpsPerMinute: 60,
			MaxQueueSize: 256, RequestTimeoutSeconds: 30,
		},
		Storage: StorageConfig{
			DataDir: "/data", Encrypted: true, CacheLimitMB: 1024,
			AttachmentLimitMB: 512, ExportRetentionHours: 24, RetentionDays: 30, MaxExportMB: 256,
		},
		Relay: RelayConfig{Enabled: false},
		MCP:   MCPConfig{Enabled: true, Transport: "stdio", RemoteAccess: false},
		Public: PublicConfig{
			Enabled: false, ListenAddr: "127.0.0.1:8789",
			TrustedProxies: []string{"127.0.0.0/8", "::1/128"},
		},
		OAuth: OAuthConfig{
			Enabled: false, AccessTokenMinutes: 60, RefreshTokenDays: 30,
			CodeMinutes: 5, AllowDynamicRegistration: true,
		},
		Modules: ModulesConfig{},
		Integrations: IntegrationsConfig{
			Telegram: TelegramConfig{
				Enabled: true,
				Secretary: TelegramSecretaryConfig{
					Enabled:          true,
					AllowedUserIDs:   []int64{DefaultTelegramSecretaryUserID},
					PollTimeoutSec:   30,
					LogRetentionDays: 30,
					CacheLimitMB:     100,
				},
			},
			Viber: ViberConfig{Enabled: true},
			VK:    VKConfig{Enabled: true},
		},
		Sentry: SentryConfig{Region: "de", APIURL: "https://sentry.io/api/0/"},
		FortenLog: FortenLogConfig{
			TimeoutSec: 12,
		},
		Diagnostics: DiagnosticsConfig{
			Enabled: true, MaxBytes: 256 << 10, MaxFiles: 3,
			WindowSeconds: 600, FlushSeconds: 30,
		},
	}
}

// Load reads YAML (if present) over defaults, then applies environment overrides.
