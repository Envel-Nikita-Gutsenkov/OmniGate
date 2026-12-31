package core

import (
	"errors"

	"private-gateway/internal/adapters"
	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

const (
	aiConfigKey        = "module.ai.config"
	aiEnabledKey       = "module.ai.enabled"
	aiApprovalModeAuto = "auto"
	aiApprovalModeWait = "approval"
	aiModeLearn        = "learn"
)

var aiErrDisabled = errors.New("AI module is disabled or not configured")

// AIJob is an async generation request queued by the secretary ingestion path.
type AIJob struct {
	AccountID      string
	ChatID         string
	ConnectionID   string
	ConnectionKind string
	Message        adapters.Message
	// VisionNote is the optional description of incoming image attachments.
	VisionNote string
	// TestSessionID is set for virtual test-chat turns so tools can re-read
	// images stored with the session instead of calling an adapter.
	TestSessionID string
	// TestImages carries image parts from the current test-chat turn, so the
	// agent can re-check an attachment before the turn is persisted.
	TestImages []ai.ImagePart
}

// AIChatSetting is the per-chat AI assistant configuration.
type AIChatSetting struct {
	AccountID        string             `json:"account_id"`
	ChatID           string             `json:"chat_id"`
	Enabled          bool               `json:"enabled"`
	Mode             string             `json:"mode"`
	ApprovalMode     string             `json:"approval_mode"`
	Triggers         assistant.Triggers `json:"triggers"`
	KnowledgeScope   string             `json:"knowledge_scope"`
	SystemPrompt     string             `json:"system_prompt"`
	ResponseRules    string             `json:"response_rules"`
	ContextNotes     string             `json:"context_notes"`
	ModelOverride    string             `json:"model_override"`
	AlwaysStore      bool               `json:"always_store"`
	Tags             []string           `json:"tags"`
	SentryEnabled    bool               `json:"sentry_enabled"`
	FortenLogEnabled bool               `json:"fortenlog_enabled"`
	UpdatedAt        int64              `json:"updated_at"`
	HasSetting       bool               `json:"has_setting"`
	triggersInvalid  bool               `json:"-"`
}

// AIChatInfo is a cached chat combined with its effective AI settings.
type AIChatInfo struct {
	AccountID        string             `json:"account_id"`
	AccountName      string             `json:"account_name,omitempty"`
	ChatID           string             `json:"chat_id"`
	Title            string             `json:"title,omitempty"`
	Type             string             `json:"type,omitempty"`
	ConnectionID     string             `json:"connection_id,omitempty"`
	Enabled          bool               `json:"enabled"`
	Mode             string             `json:"mode"`
	ApprovalMode     string             `json:"approval_mode"`
	Triggers         assistant.Triggers `json:"triggers"`
	KnowledgeScope   string             `json:"knowledge_scope"`
	AlwaysStore      bool               `json:"always_store"`
	Tags             []string           `json:"tags"`
	SentryEnabled    bool               `json:"sentry_enabled"`
	FortenLogEnabled bool               `json:"fortenlog_enabled"`
	HasSetting       bool               `json:"has_setting"`
	UpdatedAt        int64              `json:"updated_at"`
	triggersInvalid  bool               `json:"-"`
}

// AIMemory is one learned rule/fact/context injected into prompts.
type AIMemory struct {
	ID        string `json:"id"`
	Scope     string `json:"scope"`
	AccountID string `json:"account_id,omitempty"`
	ChatID    string `json:"chat_id,omitempty"`
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	Source    string `json:"source"`
	Active    bool   `json:"active"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// AIRepo is a GitHub documentation source. Token is never returned.
type AIRepo struct {
	ID         string `json:"id"`
	Repo       string `json:"repo"`
	Branch     string `json:"branch,omitempty"`
	GroupID    string `json:"group_id,omitempty"`
	HasToken   bool   `json:"has_token"`
	Enabled    bool   `json:"enabled"`
	DocsCount  int64  `json:"docs_count"`
	LastSyncAt int64  `json:"last_sync_at"`
	LastError  string `json:"last_error,omitempty"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
}

// AIDraft is a generated reply awaiting approval or already sent/rejected.
type AIDraft struct {
	ID                string                  `json:"id"`
	AccountID         string                  `json:"account_id"`
	ChatID            string                  `json:"chat_id"`
	ChatTitle         string                  `json:"chat_title,omitempty"`
	ConnectionID      string                  `json:"connection_id,omitempty"`
	ConnectionKind    string                  `json:"connection_kind,omitempty"`
	IncomingMessageID string                  `json:"incoming_message_id,omitempty"`
	IncomingText      string                  `json:"incoming_text,omitempty"`
	IncomingSender    string                  `json:"incoming_sender,omitempty"`
	DraftText         string                  `json:"draft_text"`
	Model             string                  `json:"model,omitempty"`
	Auto              bool                    `json:"auto"`
	Status            string                  `json:"status"`
	Error             string                  `json:"error,omitempty"`
	OwnerMessageID    string                  `json:"owner_message_id,omitempty"`
	CreatedAt         int64                   `json:"created_at"`
	UpdatedAt         int64                   `json:"updated_at"`
	DecidedAt         int64                   `json:"decided_at,omitempty"`
	SentAt            int64                   `json:"sent_at,omitempty"`
	Decision          string                  `json:"decision"`
	Reason            string                  `json:"reason"`
	Confidence        float64                 `json:"confidence"`
	Evidence          []string                `json:"evidence"`
	TokensIn          int                     `json:"tokens_in"`
	TokensOut         int                     `json:"tokens_out"`
	LatencyMs         int                     `json:"latency_ms"`
	DryRun            bool                    `json:"dry_run"`
	VerifyStatus      string                  `json:"verify_status,omitempty"`
	VerifyReason      string                  `json:"verify_reason,omitempty"`
	VerifyChecks      []assistant.VerifyCheck `json:"verify_checks,omitempty"`
	VisionNote        string                  `json:"vision_note,omitempty"`
}

// AIDay is one day of AI assistant analytics.
type AIDay struct {
	Day       string `json:"day"`
	Requests  int64  `json:"requests"`
	Drafts    int64  `json:"drafts"`
	Approved  int64  `json:"approved"`
	Rejected  int64  `json:"rejected"`
	Sent      int64  `json:"sent"`
	AutoSent  int64  `json:"autosent"`
	Errors    int64  `json:"errors"`
	Feedbacks int64  `json:"feedbacks"`
}

// AIEvent is one row of the AI assistant log.
type AIEvent struct {
	ID        int64  `json:"id"`
	Ts        int64  `json:"ts"`
	AccountID string `json:"account_id,omitempty"`
	ChatID    string `json:"chat_id,omitempty"`
	Kind      string `json:"kind"`
	Status    string `json:"status,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// AIAudit is an audit log row restricted to AI operations.
type AIAudit struct {
	Ts        int64  `json:"ts"`
	Operation string `json:"operation"`
	Result    string `json:"result"`
	Detail    string `json:"detail,omitempty"`
}

// AISummary is a plain-language roll-up of the AI assistant metrics. It is
// intentionally separate from raw counters so the UI and bot can show numbers
// that mean the same thing everywhere.
type AISummary struct {
	Requests     int64 `json:"requests"`
	Drafts       int64 `json:"drafts"`
	Approved     int64 `json:"approved"`
	Rejected     int64 `json:"rejected"`
	Sent         int64 `json:"sent"`
	AutoSent     int64 `json:"autosent"`
	Errors       int64 `json:"errors"`
	Feedbacks    int64 `json:"feedbacks"`
	Pending      int   `json:"pending"`
	Today        AIDay `json:"today"`
	DraftRatePct int   `json:"draft_rate_pct"`
	ApprovalPct  int   `json:"approval_rate_pct"`
	AutoSentPct  int   `json:"autosent_rate_pct"`
}

// AIServiceInfo describes one configured AI provider endpoint (primary or
// fallback) together with its live status and usage statistics. API keys are
// never included, only a boolean showing whether one is stored.
type AIServiceInfo struct {
	Role         string `json:"role"` // "primary", "fallback" or "chain"
	ChainIndex   int    `json:"chain_index,omitempty"`
	Provider     string `json:"provider,omitempty"`
	BaseURL      string `json:"base_url,omitempty"`
	Model        string `json:"model,omitempty"`
	Format       string `json:"format,omitempty"`
	Enabled      bool   `json:"enabled"`
	Configured   bool   `json:"configured"`
	HasAPIKey    bool   `json:"has_api_key"`
	Active       bool   `json:"active"`
	FallbackUsed bool   `json:"fallback_used"`
	LastError    string `json:"last_error,omitempty"`
	LastUsedAt   int64  `json:"last_used_at,omitempty"`
	Calls        int64  `json:"calls"`
	Errors       int64  `json:"errors"`
	TokensIn     int64  `json:"tokens_in"`
	TokensOut    int64  `json:"tokens_out"`
	CachedTokens int64  `json:"cached_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	CacheHitPct  int    `json:"cache_hit_pct"`
}
