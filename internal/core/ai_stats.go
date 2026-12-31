package core

import (
	"context"
	"private-gateway/internal/ai"
	"sort"
	"strings"
	"time"
)

// AIStats is the analytics/dashboard payload of the AI assistant module.
type AIStats struct {
	MasterEnabled    bool   `json:"master_enabled"`
	Enabled          bool   `json:"enabled"`
	Active           bool   `json:"active"`
	Configured       bool   `json:"configured"`
	Provider         string `json:"provider,omitempty"`
	Model            string `json:"model,omitempty"`
	BaseURL          string `json:"base_url,omitempty"`
	HasAPIKey        bool   `json:"has_api_key"`
	APIFormat        string `json:"api_format,omitempty"`
	TimeoutSec       int    `json:"timeout_sec,omitempty"`
	MaxTokens        int    `json:"max_tokens,omitempty"`
	UserAgent        string `json:"user_agent,omitempty"`
	ZDR              bool   `json:"zdr"`
	SystemPrompt     string `json:"system_prompt,omitempty"`
	ResponseRules    string `json:"response_rules,omitempty"`
	VisionEnabled    bool   `json:"vision_enabled"`
	VisionUsePrimary bool   `json:"vision_use_primary"`
	VisionModel      string `json:"vision_model,omitempty"`
	// Fallback provider details (API key is never returned).
	FallbackProvider         string           `json:"fallback_provider,omitempty"`
	FallbackBaseURL          string           `json:"fallback_base_url,omitempty"`
	FallbackModel            string           `json:"fallback_model,omitempty"`
	FallbackAPIFormat        string           `json:"fallback_api_format,omitempty"`
	HasFallbackAPIKey        bool             `json:"has_fallback_api_key"`
	Chain                    []map[string]any `json:"chain"`
	VerifyReply              bool             `json:"verify_reply"`
	VerifyErrors             bool             `json:"verify_system_errors"`
	VerifyHalluc             bool             `json:"verify_hallucinations"`
	VerifyUnsafe             bool             `json:"verify_unsafe"`
	VerifyLeaks              bool             `json:"verify_leaks"`
	VerifyStructure          bool             `json:"verify_structure"`
	VerifyRework             bool             `json:"verify_rework"`
	AgentEnabled             bool             `json:"agent_enabled"`
	AgentTimeoutMs           int              `json:"agent_timeout_ms"`
	AgentToolTimeoutMs       int              `json:"agent_tool_timeout_ms"`
	AgentMaxTokens           int64            `json:"agent_max_tokens"`
	MonthlyTokenLimit        int64            `json:"monthly_token_limit"`
	MonthlyTokensUsed        int64            `json:"monthly_tokens_used"`
	MonthlyRemaining         int64            `json:"monthly_tokens_remaining"`
	MonthlyLimitHit          bool             `json:"monthly_token_limit_exceeded"`
	DefaultModel             string           `json:"default_model"`
	DefaultMonthlyTokenLimit int64            `json:"default_monthly_token_limit"`
	Services                 []AIServiceInfo  `json:"services"`
	PendingDrafts            int              `json:"pending_drafts"`
	ChatSettings             int              `json:"chat_settings"`
	Memories                 int              `json:"memories"`
	Repos                    int              `json:"repos"`
	KnowledgeDocs            int64            `json:"knowledge_docs"`
	Sites                    int              `json:"sites"`
	SitePages                int64            `json:"site_pages"`
	SiteImages               int64            `json:"site_images"`
	KnowledgeItems           int              `json:"knowledge_items"`
	StyleProfiles            int              `json:"style_profiles"`
	Usage                    AIUsageStats     `json:"usage"`
	Counts                   map[string]int64 `json:"counts"`
	Summary                  AISummary        `json:"summary"`
	Daily                    []AIDay          `json:"daily"`
	Events                   []AIEvent        `json:"events"`
	Audit                    []AIAudit        `json:"audit"`
	Drafts                   []AIDraft        `json:"drafts"`
	MemoryList               []AIMemory       `json:"memory_list"`
	RepoList                 []AIRepo         `json:"repo_list"`
	SiteList                 []AISite         `json:"site_list"`
}

// AIStats assembles the analytics and management payload for the UI.
func (s *Service) AIStats(ctx context.Context) AIStats {
	cfg, master, enabled, _ := s.AIModuleState(ctx)
	out := AIStats{
		MasterEnabled: master, Enabled: enabled,
		Active:     master && enabled && cfg.APIKey != "" && cfg.Model != "",
		Configured: cfg.APIKey != "" && cfg.Model != "",
		Provider:   cfg.Provider, Model: cfg.Model, BaseURL: cfg.BaseURL,
		HasAPIKey: cfg.APIKey != "", APIFormat: cfg.ResolveFormat(),
		TimeoutSec: cfg.TimeoutSec, MaxTokens: cfg.MaxTokens, UserAgent: cfg.UserAgent, ZDR: cfg.ZDR,
		SystemPrompt: cfg.SystemPrompt, ResponseRules: cfg.ResponseRules,
		VisionEnabled: cfg.VisionEnabled, VisionUsePrimary: cfg.VisionUsePrimary, VisionModel: cfg.VisionModel,
		FallbackProvider: cfg.FallbackProvider, FallbackBaseURL: cfg.FallbackBaseURL,
		FallbackModel: cfg.FallbackModel, FallbackAPIFormat: cfg.FallbackAPIFormat,
		HasFallbackAPIKey:        cfg.FallbackAPIKey != "",
		Chain:                    cfg.PublicChain(),
		VerifyReply:              cfg.VerifyReply,
		VerifyErrors:             cfg.VerifySystemErrors,
		VerifyHalluc:             cfg.VerifyHallucinations,
		VerifyUnsafe:             cfg.VerifyUnsafe,
		VerifyLeaks:              cfg.VerifyLeaks,
		VerifyStructure:          cfg.VerifyStructure,
		VerifyRework:             cfg.VerifyRework,
		AgentEnabled:             cfg.AgentEnabled,
		AgentTimeoutMs:           cfg.AgentTimeoutMs,
		AgentToolTimeoutMs:       cfg.AgentToolTimeoutMs,
		AgentMaxTokens:           cfg.AgentMaxTokens,
		MonthlyTokenLimit:        cfg.MonthlyTokenLimit,
		DefaultModel:             ai.DefaultModel,
		DefaultMonthlyTokenLimit: ai.DefaultMonthlyTokenLimit,
		Counts:                   map[string]int64{}, Daily: []AIDay{}, Events: []AIEvent{}, Audit: []AIAudit{},
		Services: []AIServiceInfo{},
	}
	if cfg.PublicChain() == nil {
		out.Chain = []map[string]any{}
	}
	if used, uerr := s.aiMonthlyTokensUsed(ctx); uerr == nil {
		out.MonthlyTokensUsed = used
		if cfg.MonthlyTokenLimit > 0 {
			if used >= cfg.MonthlyTokenLimit {
				out.MonthlyLimitHit = true
				out.MonthlyRemaining = 0
			} else {
				out.MonthlyRemaining = cfg.MonthlyTokenLimit - used
			}
		}
	}
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT status, COUNT(*) FROM ai_drafts GROUP BY status`)
	if err == nil {
		for rows.Next() {
			var st string
			var n int64
			if rows.Scan(&st, &n) == nil {
				out.Counts["draft_"+st] = n
				if st == "pending" {
					out.PendingDrafts = int(n)
				}
			}
		}
		rows.Close()
	}
	var n int
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_chat_settings WHERE enabled=1`).Scan(&n)
	out.ChatSettings = n
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_memories WHERE active=1`).Scan(&n)
	out.Memories = n
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_repos`).Scan(&n)
	out.Repos = n
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(docs_count),0) FROM ai_repos`).Scan(&out.KnowledgeDocs)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_sites`).Scan(&n)
	out.Sites = n
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(pages_count),0) FROM ai_sites`).Scan(&out.SitePages)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(images_count),0) FROM ai_sites`).Scan(&out.SiteImages)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_knowledge_items WHERE active=1`).Scan(&out.KnowledgeItems)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_style_profiles`).Scan(&out.StyleProfiles)
	out.Usage = s.aiUsageStats(ctx)
	out.Services = s.aiServiceInfos(ctx, cfg, master, enabled, out.Usage)
	out.Counts["cache_hit_pct"] = int64(out.Usage.CacheHitPct)
	out.Counts["tokens_month"] = out.Usage.Month.TotalTokens
	out.Counts["usage_errors"] = out.Usage.Errors
	var totalRequests, totalDrafts, totalApproved, totalRejected, totalSent, totalAutoSent, totalErrors, totalFeedbacks int64
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(requests),0), COALESCE(SUM(drafts),0), COALESCE(SUM(approved),0), COALESCE(SUM(rejected),0),
		        COALESCE(SUM(sent),0), COALESCE(SUM(autosent),0), COALESCE(SUM(errors),0), COALESCE(SUM(feedbacks),0)
		 FROM ai_daily_stats`).Scan(&totalRequests, &totalDrafts, &totalApproved, &totalRejected, &totalSent, &totalAutoSent, &totalErrors, &totalFeedbacks)
	out.Counts["requests"] = totalRequests
	out.Counts["drafts_total"] = totalDrafts
	out.Counts["approved"] = totalApproved
	out.Counts["rejected"] = totalRejected
	out.Counts["sent"] = totalSent
	out.Counts["autosent"] = totalAutoSent
	out.Counts["errors"] = totalErrors
	out.Counts["feedbacks"] = totalFeedbacks
	out.Counts["memories"] = int64(out.Memories)
	out.Counts["repos"] = int64(out.Repos)
	out.Counts["sites"] = int64(out.Sites)
	out.Counts["site_pages"] = out.SitePages
	out.Counts["site_images"] = out.SiteImages
	out.Counts["knowledge_items"] = int64(out.KnowledgeItems)
	out.Counts["style_profiles"] = int64(out.StyleProfiles)
	out.Counts["usage_calls"] = out.Usage.Calls
	out.Counts["tokens_in"] = out.Usage.TokensIn
	out.Counts["tokens_out"] = out.Usage.TokensOut
	out.Counts["cached_tokens"] = out.Usage.CachedTokens

	drows, derr := s.Store.DB.QueryContext(ctx,
		`SELECT day, SUM(requests), SUM(drafts), SUM(approved), SUM(rejected), SUM(sent), SUM(autosent), SUM(errors), SUM(feedbacks)
		 FROM ai_daily_stats GROUP BY day ORDER BY day DESC LIMIT 14`)
	if derr == nil {
		for drows.Next() {
			var d AIDay
			if drows.Scan(&d.Day, &d.Requests, &d.Drafts, &d.Approved, &d.Rejected, &d.Sent, &d.AutoSent, &d.Errors, &d.Feedbacks) == nil {
				out.Daily = append(out.Daily, d)
			}
		}
		drows.Close()
		sort.SliceStable(out.Daily, func(i, j int) bool { return out.Daily[i].Day < out.Daily[j].Day })
	}
	erows, eerr := s.Store.DB.QueryContext(ctx,
		`SELECT id, ts, account_id, chat_id, kind, status, detail FROM ai_events ORDER BY ts DESC LIMIT 60`)
	if eerr == nil {
		for erows.Next() {
			var e AIEvent
			if erows.Scan(&e.ID, &e.Ts, &e.AccountID, &e.ChatID, &e.Kind, &e.Status, &e.Detail) == nil {
				out.Events = append(out.Events, e)
			}
		}
		erows.Close()
	}
	arows, aerr := s.Store.DB.QueryContext(ctx,
		`SELECT ts, operation, result, detail FROM audit WHERE operation LIKE 'ai.%' OR operation LIKE 'admin.ai%' ORDER BY ts DESC LIMIT 30`)
	if aerr == nil {
		for arows.Next() {
			var a AIAudit
			if arows.Scan(&a.Ts, &a.Operation, &a.Result, &a.Detail) == nil {
				out.Audit = append(out.Audit, a)
			}
		}
		arows.Close()
	}
	out.Drafts = s.ListAIDrafts(ctx, "", 100)
	out.MemoryList = s.ListAIMemories(ctx)
	out.RepoList = s.ListAIRepos(ctx)
	out.SiteList = s.ListAISites(ctx)
	today := time.Now().UTC().Format("2006-01-02")
	sum := AISummary{
		Requests: totalRequests, Drafts: totalDrafts, Approved: totalApproved, Rejected: totalRejected,
		Sent: totalSent, AutoSent: totalAutoSent, Errors: totalErrors, Feedbacks: totalFeedbacks,
		Pending: out.PendingDrafts,
	}
	for _, d := range out.Daily {
		if d.Day == today {
			sum.Today = d
			break
		}
	}
	sum.DraftRatePct = aiPercent(totalDrafts, totalRequests)
	sum.ApprovalPct = aiPercent(totalApproved, totalApproved+totalRejected)
	sum.AutoSentPct = aiPercent(totalAutoSent, totalSent)
	out.Summary = sum
	return out
}

func aiPercent(part, total int64) int {
	if total <= 0 || part <= 0 {
		return 0
	}
	v := part * 100 / total
	if v > 100 {
		v = 100
	}
	return int(v)
}

// aiServiceInfos builds the dashboard view of the configured AI endpoints:
// the primary provider always, the fallback only when fully configured. Usage
// counters are matched by provider and model from the aggregate stats; rows
// recorded before provider attribution existed (empty provider) fall back to
// model-only matching for backwards compatibility.
func (s *Service) aiServiceInfos(ctx context.Context, cfg ai.Config, master, enabled bool, usage AIUsageStats) []AIServiceInfo {
	type usageKey struct{ provider, model string }
	keyFor := func(provider, model string) usageKey {
		return usageKey{
			provider: strings.ToLower(strings.TrimSpace(provider)),
			model:    strings.TrimSpace(model),
		}
	}
	byProviderModel := map[usageKey]AIUsageModel{}
	byLegacyModel := map[string]AIUsageModel{}
	for _, m := range usage.ByModel {
		key := keyFor(m.Provider, m.Model)
		if key.provider == "" {
			byLegacyModel[key.model] = m
		} else {
			byProviderModel[key] = m
		}
	}
	lookup := func(provider, model string) AIUsageModel {
		key := keyFor(provider, model)
		if m, ok := byProviderModel[key]; ok {
			return m
		}
		return byLegacyModel[key.model]
	}
	fill := func(si *AIServiceInfo, m AIUsageModel) {
		si.Calls = m.Calls
		si.Errors = m.Errors
		si.TokensIn = m.TokensIn
		si.TokensOut = m.TokensOut
		si.CachedTokens = m.CachedTokens
		si.TotalTokens = m.TotalTokens
		si.CacheHitPct = m.CacheHitPct
		si.LastUsedAt = m.LastTs
		si.LastError = m.LastError
	}
	primaryConfigured := cfg.APIKey != "" && cfg.Model != ""
	primary := AIServiceInfo{
		Role:       "primary",
		Provider:   cfg.Provider,
		BaseURL:    cfg.BaseURL,
		Model:      cfg.Model,
		Format:     cfg.ResolveFormat(),
		Enabled:    enabled,
		HasAPIKey:  cfg.APIKey != "",
		Configured: primaryConfigured,
		Active:     master && enabled && primaryConfigured,
	}
	fill(&primary, lookup(cfg.Provider, cfg.Model))
	out := []AIServiceInfo{primary}
	// The legacy single fallback is only consulted when no provider chain is
	// configured (see aiCompleteJSONWith), so it must not appear as an active
	// service alongside chain entries.
	if fcfg, ok := cfg.FallbackConfig(); ok && len(cfg.Chain) == 0 {
		fb := AIServiceInfo{
			Role:      "fallback",
			Provider:  fcfg.Provider,
			BaseURL:   fcfg.BaseURL,
			Model:     fcfg.Model,
			Format:    fcfg.ResolveFormat(),
			Enabled:   enabled,
			HasAPIKey: fcfg.APIKey != "",
		}
		fb.Configured = fb.HasAPIKey
		fb.Active = master && enabled && primaryConfigured && fb.Configured
		fill(&fb, lookup(fcfg.Provider, fcfg.Model))
		// A fallback is "used" once a fallback attempt/answer was recorded.
		var fbEvents int
		_ = s.Store.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM ai_events WHERE kind='provider_fallback'`).Scan(&fbEvents)
		if fbEvents > 0 && strings.TrimSpace(fcfg.Model) != strings.TrimSpace(cfg.Model) {
			fb.FallbackUsed = true
		} else if fb.Calls > 0 && strings.TrimSpace(fcfg.Model) != strings.TrimSpace(cfg.Model) {
			fb.FallbackUsed = true
		}
		out = append(out, fb)
	}
	if len(cfg.Chain) > 0 {
		// Chain entries follow the primary in order. Usage is attributed by
		// provider+model, but a service pair already reported earlier is skipped
		// so the same endpoint is never double-counted in the dashboard.
		claimed := map[usageKey]bool{keyFor(cfg.Provider, cfg.Model): true}
		for i, cc := range cfg.ChainConfigs() {
			mkey := strings.TrimSpace(cc.Model)
			ukey := keyFor(cc.Provider, cc.Model)
			ci := AIServiceInfo{
				Role:       "chain",
				ChainIndex: i + 1,
				Provider:   cc.Provider,
				BaseURL:    cc.BaseURL,
				Model:      cc.Model,
				Format:     cc.ResolveFormat(),
				Enabled:    enabled,
				HasAPIKey:  cc.APIKey != "",
			}
			ci.Configured = ci.HasAPIKey && mkey != ""
			ci.Active = master && enabled && primaryConfigured && ci.Configured
			if !claimed[ukey] {
				fill(&ci, lookup(cc.Provider, cc.Model))
				claimed[ukey] = true
			}
			var chainEvents int
			_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_events WHERE kind='provider_chain'`).Scan(&chainEvents)
			if chainEvents > 0 && mkey != strings.TrimSpace(cfg.Model) {
				ci.FallbackUsed = true
			}
			out = append(out, ci)
		}
	}
	return out
}
