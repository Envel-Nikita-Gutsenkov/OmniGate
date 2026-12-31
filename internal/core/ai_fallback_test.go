package core_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
)

func newFallbackProvider(t *testing.T) *fakeProvider {
	t.Helper()
	fp := &fakeProvider{}
	fp.srv = httptest.NewServer(fp)
	t.Cleanup(fp.srv.Close)
	return fp
}

func TestAIPipelineFallbackOnPrimaryFailure(t *testing.T) {
	env := newAIEnv(t, "mock")
	fb := newFallbackProvider(t)
	fb.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Fallback answer.", "answered via fallback", 0.9, "K1")
	}
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusBadRequest, ""
	}
	env.setModuleConfig(map[string]any{
		"fallback_provider":   "openai-compatible",
		"fallback_base_url":   fb.srv.URL,
		"fallback_api_key":    "fallback-key",
		"fallback_model":      "fallback-model",
		"fallback_api_format": "chat",
	})
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.run(env.job("12345", "m-fb", "What are your opening hours?"))

	if env.provider.callCount() != 1 {
		t.Fatalf("primary calls = %d, want 1", env.provider.callCount())
	}
	if fb.callCount() != 1 {
		t.Fatalf("fallback calls = %d, want 1", fb.callCount())
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].DraftText != "Fallback answer." {
		t.Fatalf("expected fallback draft, got %+v", drafts)
	}
	if !env.hasEvent("provider_fallback", "fallback=openai-compatible/fallback-model") {
		t.Fatalf("expected provider_fallback event: %v", env.events("provider_fallback"))
	}
	var primaryRows, fallbackRows, fallbackErrRows int
	_ = env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE model='test-model' AND detail LIKE '%status=error%'`).Scan(&primaryRows)
	_ = env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE model='fallback-model' AND detail LIKE '%status=ok%'`).Scan(&fallbackRows)
	_ = env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE model='fallback-model' AND detail LIKE '%status=error%'`).Scan(&fallbackErrRows)
	if primaryRows != 1 || fallbackRows != 1 || fallbackErrRows != 0 {
		t.Fatalf("usage rows primaryErr=%d fallbackOK=%d fallbackErr=%d", primaryRows, fallbackRows, fallbackErrRows)
	}
	// Stats must expose both services and mark the fallback as used.
	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) != 2 {
		t.Fatalf("expected 2 services, got %+v", stats.Services)
	}
	primary, fallback := stats.Services[0], stats.Services[1]
	if primary.Role != "primary" || primary.Model != "test-model" || !primary.Active || primary.Errors != 1 {
		t.Fatalf("unexpected primary service: %+v", primary)
	}
	if primary.LastError == "" {
		t.Fatalf("primary service should record last error: %+v", primary)
	}
	if fallback.Role != "fallback" || fallback.Model != "fallback-model" || !fallback.Active || !fallback.FallbackUsed {
		t.Fatalf("unexpected fallback service: %+v", fallback)
	}
	if fallback.Calls != 1 || fallback.TokensIn != 11 || fallback.TokensOut != 7 || fallback.Errors != 0 {
		t.Fatalf("unexpected fallback usage: %+v", fallback)
	}
}

func TestAIPipelineFallbackNotCalledWhenPrimarySucceeds(t *testing.T) {
	env := newAIEnv(t, "mock")
	fb := newFallbackProvider(t)
	fb.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Should not be used.", "never", 0.9, "K1")
	}
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Primary answer.", "answered", 0.9, "K1")
	}
	env.setModuleConfig(map[string]any{
		"fallback_provider": "openai-compatible",
		"fallback_base_url": fb.srv.URL,
		"fallback_model":    "fallback-model",
	})
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.run(env.job("12345", "m-ok", "What are your opening hours?"))

	if fb.callCount() != 0 {
		t.Fatalf("fallback must not be called on success, calls=%d", fb.callCount())
	}
	if drafts := env.drafts(); len(drafts) != 1 || drafts[0].DraftText != "Primary answer." {
		t.Fatalf("unexpected drafts: %+v", drafts)
	}
	if len(env.events("provider_fallback")) != 0 {
		t.Fatalf("no fallback event expected: %v", env.events("provider_fallback"))
	}
	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) != 2 || stats.Services[1].FallbackUsed {
		t.Fatalf("fallback should not be marked used: %+v", stats.Services)
	}
}

func TestAIPipelineNoFallbackFailsClosed(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusBadRequest, ""
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
	})
	env.run(env.job("12345", "m-nofb", "trigger a provider failure"))

	if len(env.drafts()) != 0 {
		t.Fatalf("failure without fallback must not create drafts: %+v", env.drafts())
	}
	if len(env.events("provider_fallback")) != 0 {
		t.Fatalf("unexpected provider_fallback event")
	}
	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) != 1 || stats.Services[0].Role != "primary" {
		t.Fatalf("only primary service expected: %+v", stats.Services)
	}
}

func TestAIServiceAndUsageStats(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.setModuleConfig(map[string]any{
		"fallback_provider": "openai-compatible",
		"fallback_base_url": "https://fallback.example.test/v1",
		"fallback_model":    "fallback-model",
	})
	now := time.Now().UTC()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
	prevMonth := monthStart - 24*3600
	// Seed usage rows: two models in the current month, one from the previous
	// month and one failed call with an error detail.
	seed := func(ts int64, model string, in, out, cached int, detail string) {
		if _, err := env.svc.Store.DB.ExecContext(env.ctx,
			`INSERT INTO ai_usage(ts, account_id, chat_id, kind, model, tokens_in, tokens_out, cached_tokens, latency_ms, detail)
			 VALUES(?,?,?,?,?,?,?,?,?,?)`,
			ts, env.acct.ID, "chat-1", "decision", model, in, out, cached, 100, detail); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
	}
	seed(monthStart+10, "test-model", 1000, 100, 500, "attempt=1 status=ok")
	seed(monthStart+20, "test-model", 500, 50, 0, "attempt=1 status=error boom")
	seed(monthStart+30, "fallback-model", 200, 20, 50, "attempt=1 status=ok")
	seed(prevMonth, "test-model", 400, 40, 100, "attempt=1 status=ok")

	stats := env.svc.AIStats(env.ctx)
	u := stats.Usage
	if u.Calls != 4 || u.TokensIn != 2100 || u.TokensOut != 210 || u.TotalTokens != 2310 {
		t.Fatalf("unexpected usage totals: %+v", u)
	}
	if u.CachedTokens != 650 || u.Errors != 1 {
		t.Fatalf("unexpected cached/errors: %+v", u)
	}
	// 650 cached of 2100 input = 30%.
	if u.CacheHitPct != 30 {
		t.Fatalf("cache_hit_pct = %d, want 30", u.CacheHitPct)
	}
	if len(u.ByModel) != 2 {
		t.Fatalf("expected 2 models, got %+v", u.ByModel)
	}
	var primaryModel, fallbackModel core.AIUsageModel
	for _, m := range u.ByModel {
		switch m.Model {
		case "test-model":
			primaryModel = m
		case "fallback-model":
			fallbackModel = m
		}
	}
	if primaryModel.Calls != 3 || primaryModel.TokensIn != 1900 || primaryModel.CachedTokens != 600 ||
		primaryModel.Errors != 1 || primaryModel.CacheHitPct != 31 || primaryModel.LastError == "" {
		t.Fatalf("unexpected primary model stats: %+v", primaryModel)
	}
	if fallbackModel.Calls != 1 || fallbackModel.TokensIn != 200 || fallbackModel.CacheHitPct != 25 || fallbackModel.Errors != 0 {
		t.Fatalf("unexpected fallback model stats: %+v", fallbackModel)
	}
	// Current month excludes the previous-month row: 3 calls, 1700 in, 170 out.
	if u.Month.Calls != 3 || u.Month.TokensIn != 1700 || u.Month.TokensOut != 170 ||
		u.Month.TotalTokens != 1870 || u.Month.CachedTokens != 550 || u.Month.Errors != 1 || u.Month.CacheHitPct != 32 {
		t.Fatalf("unexpected month stats: %+v", u.Month)
	}
	if len(u.Month.Month) != 7 || u.Month.Month[4] != '-' {
		t.Fatalf("unexpected month label %q", u.Month.Month)
	}
	if len(stats.Services) != 2 {
		t.Fatalf("expected 2 services, got %+v", stats.Services)
	}
	primary, fallback := stats.Services[0], stats.Services[1]
	if primary.Role != "primary" || primary.Provider != "openai-compatible" || primary.Model != "test-model" ||
		primary.Calls != 3 || primary.Errors != 1 || primary.CacheHitPct != 31 || primary.LastError == "" || !primary.Active {
		t.Fatalf("unexpected primary service: %+v", primary)
	}
	if fallback.Role != "fallback" || fallback.Model != "fallback-model" || fallback.Calls != 1 ||
		fallback.CacheHitPct != 25 || fallback.HasAPIKey != true || !fallback.Active {
		t.Fatalf("unexpected fallback service: %+v", fallback)
	}
	if stats.Counts["cache_hit_pct"] != 30 || stats.Counts["tokens_month"] != 1870 || stats.Counts["usage_errors"] != 1 {
		t.Fatalf("unexpected counts: %+v", stats.Counts)
	}
}

func TestAIServiceStatsAttributedByProvider(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.setModuleConfig(map[string]any{
		"provider":   "openai-compatible",
		"base_url":   "https://new.example.test/v1",
		"model":      "shared-model",
		"api_format": "chat",
		"chain": []any{map[string]any{
			"provider":   "commandcode",
			"model":      "shared-model",
			"api_format": "chat",
		}},
	})
	now := time.Now().UTC().Unix()
	seed := func(ts int64, provider, model string, in, out int, detail string) {
		t.Helper()
		if _, err := env.svc.Store.DB.ExecContext(env.ctx,
			`INSERT INTO ai_usage(ts, account_id, chat_id, kind, provider, model, tokens_in, tokens_out, cached_tokens, latency_ms, detail)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			ts, env.acct.ID, "chat-1", "decision", provider, model, in, out, 0, 100, detail); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
	}
	seed(now-100, "commandcode", "shared-model", 10, 1, "attempt=1 status=error provider commandcode returned HTTP 401")
	seed(now-50, "openai-compatible", "shared-model", 100, 20, "attempt=1 status=ok")

	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) != 2 {
		t.Fatalf("expected primary and chain services, got %+v", stats.Services)
	}
	primary, chain := stats.Services[0], stats.Services[1]
	if primary.Provider != "openai-compatible" || primary.Calls != 1 || primary.TokensIn != 100 ||
		primary.Errors != 0 || primary.LastError != "" {
		t.Fatalf("primary must not inherit another provider's error: %+v", primary)
	}
	if chain.Role != "chain" || chain.Provider != "commandcode" || chain.Calls != 1 ||
		chain.Errors != 1 || !strings.Contains(chain.LastError, "HTTP 401") {
		t.Fatalf("chain must keep its own error and usage: %+v", chain)
	}
	var sawCommand, sawOpenAI bool
	for _, m := range stats.Usage.ByModel {
		switch m.Provider {
		case "commandcode":
			sawCommand = m.Model == "shared-model" && m.Calls == 1 && m.Errors == 1 && strings.Contains(m.LastError, "HTTP 401")
		case "openai-compatible":
			sawOpenAI = m.Model == "shared-model" && m.Calls == 1 && m.Errors == 0 && m.LastError == ""
		}
	}
	if !sawCommand || !sawOpenAI {
		t.Fatalf("ByModel must split the same model by provider: %+v", stats.Usage.ByModel)
	}
}

func TestAIServiceListPrefersChainOverLegacyFallback(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.setModuleConfig(map[string]any{
		"fallback_provider": "openai-compatible",
		"fallback_base_url": "https://legacy-fallback.example.test/v1",
		"fallback_model":    "legacy-fallback-model",
		"chain": []any{map[string]any{
			"provider":   "commandcode",
			"model":      "chain-model",
			"api_format": "chat",
		}},
	})
	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) != 2 {
		t.Fatalf("expected primary and chain only, got %+v", stats.Services)
	}
	if stats.Services[0].Role != "primary" || stats.Services[1].Role != "chain" ||
		stats.Services[1].Model != "chain-model" {
		t.Fatalf("unexpected services with chain configured: %+v", stats.Services)
	}
	for _, svc := range stats.Services {
		if svc.Role == "fallback" {
			t.Fatalf("legacy fallback must be hidden when chain exists: %+v", svc)
		}
	}
}

func TestAIServiceNotConfiguredWhenNoKey(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.setModuleConfig(map[string]any{"api_key": "", "base_url": "https://primary.example.test/v1"})
	stats := env.svc.AIStats(env.ctx)
	if len(stats.Services) == 0 {
		t.Fatalf("expected primary service entry")
	}
	p := stats.Services[0]
	if p.Configured || p.Active || p.HasAPIKey {
		t.Fatalf("service must be unconfigured without key: %+v", p)
	}
	if !strings.Contains(p.BaseURL, "primary.example.test") {
		t.Fatalf("base url missing: %+v", p)
	}
	_ = context.Background()
}
