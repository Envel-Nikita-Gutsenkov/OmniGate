package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"private-gateway/internal/assistant"
)

// AIDecision is one compact row of the assistant decision journal. It mirrors
// a non-dry-run draft together with the model's reasoning metadata.
type AIDecision struct {
	ID           string                  `json:"id"`
	AccountID    string                  `json:"account_id"`
	ChatID       string                  `json:"chat_id"`
	ChatTitle    string                  `json:"chat_title,omitempty"`
	IncomingText string                  `json:"incoming_text,omitempty"`
	IncomingFrom string                  `json:"incoming_sender,omitempty"`
	DraftText    string                  `json:"draft_text,omitempty"`
	Action       string                  `json:"action"`
	Reason       string                  `json:"reason,omitempty"`
	Confidence   float64                 `json:"confidence"`
	Status       string                  `json:"status"`
	Error        string                  `json:"error,omitempty"`
	Evidence     []string                `json:"evidence,omitempty"`
	Model        string                  `json:"model,omitempty"`
	TokensIn     int                     `json:"tokens_in"`
	TokensOut    int                     `json:"tokens_out"`
	LatencyMs    int                     `json:"latency_ms"`
	CreatedAt    int64                   `json:"created_at"`
	DecidedAt    int64                   `json:"decided_at,omitempty"`
	SentAt       int64                   `json:"sent_at,omitempty"`
	VerifyStatus string                  `json:"verify_status,omitempty"`
	VerifyReason string                  `json:"verify_reason,omitempty"`
	VerifyChecks []assistant.VerifyCheck `json:"verify_checks,omitempty"`
}

// AIDecisionFilter narrows the decision journal query.
type AIDecisionFilter struct {
	AccountID string
	ChatID    string
	Action    string
	Status    string
	Limit     int
}

// ListAIDecisions returns real (non-dry-run) assistant decisions, newest first.
func (s *Service) ListAIDecisions(ctx context.Context, f AIDecisionFilter) []AIDecision {
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 300 {
		limit = 300
	}
	query := `SELECT d.id, d.account_id, d.chat_id, d.incoming_text, d.incoming_sender, d.draft_text,
	                 d.decision, d.reason, d.confidence, d.status, d.error, d.evidence_json,
	                 d.model, d.tokens_in, d.tokens_out, d.latency_ms, d.created_at, d.decided_at, d.sent_at,
	                 d.verify_status, d.verify_reason, d.verify_checks_json
	          FROM ai_drafts d WHERE d.dry_run=0`
	args := []any{}
	if v := strings.TrimSpace(f.AccountID); v != "" {
		query += ` AND d.account_id=?`
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.ChatID); v != "" {
		query += ` AND d.chat_id=?`
		args = append(args, v)
	}
	if v := strings.ToLower(strings.TrimSpace(f.Action)); v != "" {
		if v == "ignore" {
			query += ` AND (d.decision='ignore' OR d.decision='')`
		} else {
			query += ` AND d.decision=?`
			args = append(args, v)
		}
	}
	if v := strings.ToLower(strings.TrimSpace(f.Status)); v != "" {
		query += ` AND d.status=?`
		args = append(args, v)
	}
	query += ` ORDER BY d.created_at DESC, d.id DESC LIMIT ?`
	args = append(args, limit)
	out := []AIDecision{}
	rows, err := s.Store.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d AIDecision
		var evidenceJSON, verifyChecksJSON string
		if rows.Scan(&d.ID, &d.AccountID, &d.ChatID, &d.IncomingText, &d.IncomingFrom, &d.DraftText,
			&d.Action, &d.Reason, &d.Confidence, &d.Status, &d.Error, &evidenceJSON,
			&d.Model, &d.TokensIn, &d.TokensOut, &d.LatencyMs, &d.CreatedAt, &d.DecidedAt, &d.SentAt,
			&d.VerifyStatus, &d.VerifyReason, &verifyChecksJSON) != nil {
			continue
		}
		if d.Action == "" {
			d.Action = "ignore"
		}
		if evidenceJSON != "" && evidenceJSON != "null" {
			_ = json.Unmarshal([]byte(evidenceJSON), &d.Evidence)
		}
		if verifyChecksJSON != "" && verifyChecksJSON != "null" {
			_ = json.Unmarshal([]byte(verifyChecksJSON), &d.VerifyChecks)
		}
		out = append(out, d)
	}
	return out
}

// AIUsageKind aggregates ai_usage rows by call kind.
type AIUsageKind struct {
	Kind         string `json:"kind"`
	Calls        int64  `json:"calls"`
	TokensIn     int64  `json:"tokens_in"`
	TokensOut    int64  `json:"tokens_out"`
	CachedTokens int64  `json:"cached_tokens"`
	LatencyMs    int64  `json:"latency_ms"`
}

// AIUsageRow is one recent provider call record.
type AIUsageRow struct {
	Ts           int64  `json:"ts"`
	AccountID    string `json:"account_id,omitempty"`
	ChatID       string `json:"chat_id,omitempty"`
	Kind         string `json:"kind"`
	Model        string `json:"model,omitempty"`
	TokensIn     int    `json:"tokens_in"`
	TokensOut    int    `json:"tokens_out"`
	CachedTokens int    `json:"cached_tokens"`
	LatencyMs    int    `json:"latency_ms"`
}

// AIUsageModel aggregates ai_usage rows by provider and provider model name.
type AIUsageModel struct {
	Provider     string `json:"provider,omitempty"`
	Model        string `json:"model"`
	Calls        int64  `json:"calls"`
	Errors       int64  `json:"errors"`
	TokensIn     int64  `json:"tokens_in"`
	TokensOut    int64  `json:"tokens_out"`
	CachedTokens int64  `json:"cached_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	CacheHitPct  int    `json:"cache_hit_pct"`
	AvgLatencyMs int64  `json:"avg_latency_ms"`
	LastTs       int64  `json:"last_ts"`
	LastError    string `json:"last_error,omitempty"`
}

// AIMonthUsage aggregates ai_usage rows for the current UTC month.
type AIMonthUsage struct {
	Month        string `json:"month"`
	Calls        int64  `json:"calls"`
	Errors       int64  `json:"errors"`
	TokensIn     int64  `json:"tokens_in"`
	TokensOut    int64  `json:"tokens_out"`
	CachedTokens int64  `json:"cached_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	CacheHitPct  int    `json:"cache_hit_pct"`
	AvgLatencyMs int64  `json:"avg_latency_ms"`
}

// AIUsageStats is the aggregate token/latency picture of the assistant.
type AIUsageStats struct {
	Calls        int64          `json:"calls"`
	Errors       int64          `json:"errors"`
	TokensIn     int64          `json:"tokens_in"`
	TokensOut    int64          `json:"tokens_out"`
	CachedTokens int64          `json:"cached_tokens"`
	TotalTokens  int64          `json:"total_tokens"`
	CacheHitPct  int            `json:"cache_hit_pct"`
	AvgLatencyMs int64          `json:"avg_latency_ms"`
	Month        AIMonthUsage   `json:"month"`
	ByModel      []AIUsageModel `json:"by_model"`
	ByKind       []AIUsageKind  `json:"by_kind"`
	Recent       []AIUsageRow   `json:"recent"`
}

// aiCacheHitPct returns cached tokens as a percentage of input tokens,
// clamped to 0..100 so the dashboard never shows a value above 100%.
func aiCacheHitPct(cached, tokensIn int64) int {
	if tokensIn <= 0 || cached <= 0 {
		return 0
	}
	v := cached * 100 / tokensIn
	if v > 100 {
		v = 100
	}
	return int(v)
}

func (s *Service) aiUsageStats(ctx context.Context) AIUsageStats {
	out := AIUsageStats{ByKind: []AIUsageKind{}, ByModel: []AIUsageModel{}, Recent: []AIUsageRow{}}
	if rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT kind, COUNT(*), COALESCE(SUM(tokens_in),0), COALESCE(SUM(tokens_out),0),
		        COALESCE(SUM(cached_tokens),0), COALESCE(SUM(latency_ms),0)
		 FROM ai_usage GROUP BY kind ORDER BY COUNT(*) DESC LIMIT 20`); err == nil {
		for rows.Next() {
			var k AIUsageKind
			if rows.Scan(&k.Kind, &k.Calls, &k.TokensIn, &k.TokensOut, &k.CachedTokens, &k.LatencyMs) == nil {
				out.Calls += k.Calls
				out.TokensIn += k.TokensIn
				out.TokensOut += k.TokensOut
				out.CachedTokens += k.CachedTokens
				out.AvgLatencyMs += k.LatencyMs
				out.ByKind = append(out.ByKind, k)
			}
		}
		rows.Close()
	}
	out.TotalTokens = out.TokensIn + out.TokensOut
	out.CacheHitPct = aiCacheHitPct(out.CachedTokens, out.TokensIn)
	if out.Calls > 0 {
		out.AvgLatencyMs /= out.Calls
	}
	// Per-provider-model totals with error count, cache hit rate and latest
	// failure. Grouping by provider keeps an old error from one provider from
	// being shown on another provider that happens to use the same model id.
	if rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT m.model, m.provider, COUNT(*), COALESCE(SUM(m.tokens_in),0), COALESCE(SUM(m.tokens_out),0),
		        COALESCE(SUM(m.cached_tokens),0), COALESCE(SUM(m.latency_ms),0), MAX(m.ts),
		        COALESCE(SUM(CASE WHEN m.detail LIKE '%status=error%' THEN 1 ELSE 0 END),0),
		        COALESCE((SELECT u2.detail FROM ai_usage u2 WHERE u2.model=m.model AND u2.provider=m.provider AND u2.detail LIKE '%status=error%' ORDER BY u2.ts DESC, u2.id DESC LIMIT 1),'')
		 FROM ai_usage m GROUP BY m.model, m.provider ORDER BY COUNT(*) DESC LIMIT 50`); err == nil {
		for rows.Next() {
			var m AIUsageModel
			var latency int64
			if rows.Scan(&m.Model, &m.Provider, &m.Calls, &m.TokensIn, &m.TokensOut, &m.CachedTokens, &latency, &m.LastTs, &m.Errors, &m.LastError) == nil {
				m.TotalTokens = m.TokensIn + m.TokensOut
				m.CacheHitPct = aiCacheHitPct(m.CachedTokens, m.TokensIn)
				if m.Calls > 0 {
					m.AvgLatencyMs = latency / m.Calls
				}
				out.Errors += m.Errors
				if len(m.LastError) > 200 {
					m.LastError = m.LastError[:200]
				}
				out.ByModel = append(out.ByModel, m)
			}
		}
		rows.Close()
	}
	// Current UTC month totals.
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
	out.Month = AIMonthUsage{Month: now.Format("2006-01")}
	var monthLatency int64
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(tokens_in),0), COALESCE(SUM(tokens_out),0),
		        COALESCE(SUM(cached_tokens),0), COALESCE(SUM(latency_ms),0),
		        COALESCE(SUM(CASE WHEN detail LIKE '%status=error%' THEN 1 ELSE 0 END),0)
		 FROM ai_usage WHERE ts >= ?`, monthStart).Scan(
		&out.Month.Calls, &out.Month.TokensIn, &out.Month.TokensOut,
		&out.Month.CachedTokens, &monthLatency, &out.Month.Errors)
	out.Month.TotalTokens = out.Month.TokensIn + out.Month.TokensOut
	out.Month.CacheHitPct = aiCacheHitPct(out.Month.CachedTokens, out.Month.TokensIn)
	if out.Month.Calls > 0 {
		out.Month.AvgLatencyMs = monthLatency / out.Month.Calls
	}
	if rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT ts, account_id, chat_id, kind, model, tokens_in, tokens_out, cached_tokens, latency_ms
		 FROM ai_usage ORDER BY ts DESC, id DESC LIMIT 20`); err == nil {
		for rows.Next() {
			var r AIUsageRow
			if rows.Scan(&r.Ts, &r.AccountID, &r.ChatID, &r.Kind, &r.Model, &r.TokensIn, &r.TokensOut, &r.CachedTokens, &r.LatencyMs) == nil {
				out.Recent = append(out.Recent, r)
			}
		}
		rows.Close()
	}
	return out
}
