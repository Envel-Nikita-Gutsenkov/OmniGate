package core_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func (e *aiEnv) seedUsage(tokensIn, tokensOut int64) {
	e.t.Helper()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_usage(ts, account_id, chat_id, kind, model, tokens_in, tokens_out, cached_tokens, latency_ms, detail)
		 VALUES(strftime('%s','now'), ?, '', 'analyze', 'seed', ?, ?, 0, 0, 'seed')`,
		e.acct.ID, tokensIn, tokensOut)
	if err != nil {
		e.t.Fatalf("seed usage: %v", err)
	}
}

func TestAIPipelineMonthlyTokenLimitBlocksCalls(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.patchAIConfig(map[string]any{"monthly_token_limit": 100})
	env.seedUsage(60, 50) // 110 tokens already used this month
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	if env.provider.callCount() != 0 {
		t.Fatalf("provider calls = %d, want 0 over the limit", env.provider.callCount())
	}
	var decisionUsage int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='decision' AND model='test-model'`, env.acct.ID).
		Scan(&decisionUsage); err != nil {
		t.Fatalf("count usage: %v", err)
	}
	if decisionUsage != 0 {
		t.Fatalf("rejected calls must not insert usage rows, got %d", decisionUsage)
	}
	if len(env.drafts()) != 0 {
		t.Fatalf("no draft expected over the limit: %+v", env.drafts())
	}
	found := false
	for _, ev := range env.events("token_limit") {
		if strings.Contains(ev, "monthly AI token limit exceeded") && strings.Contains(ev, "warn") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected token_limit warn event, got %v", env.events("token_limit"))
	}
	_, _, _, _, errs := env.daily()
	if errs != 1 {
		t.Fatalf("daily errors = %d, want 1", errs)
	}
}

func TestAIPipelineMonthlyTokenLimitBelowBudgetCallsProvider(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.patchAIConfig(map[string]any{"monthly_token_limit": 100})
	env.seedUsage(30, 20) // 50 tokens used, still under budget
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 under the limit", env.provider.callCount())
	}
	if len(env.draftsByStatus("pending")) != 1 {
		t.Fatalf("pending drafts = %+v, want 1", env.drafts())
	}
}

func TestAISimulateMonthlyTokenLimitReportsErrorWithoutCalls(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.patchAIConfig(map[string]any{"monthly_token_limit": 10})
	env.seedUsage(8, 8)
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.Mode = "approval" })

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "Hello?",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "error" || !strings.Contains(strings.ToLower(res.Error), "token limit") {
		t.Fatalf("unexpected result: %+v", res)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("provider calls = %d, want 0", env.provider.callCount())
	}
	var simRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate'`, env.acct.ID).Scan(&simRows); err != nil {
		t.Fatalf("count simulate usage: %v", err)
	}
	if simRows != 0 {
		t.Fatalf("simulate usage rows = %d, want 0", simRows)
	}
	assertNoLiveSideEffects(t, env)
}

func TestAIPipelineProviderChainFallsBack(t *testing.T) {
	env := newAIEnv(t, "mock")
	primary := env.provider
	chainProvider := &fakeProvider{}
	chainProvider.srv = httptest.NewServer(chainProvider)
	t.Cleanup(chainProvider.srv.Close)
	primary.respond = func(int, []byte) (int, string) {
		return http.StatusBadRequest, ""
	}
	chainProvider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered by chain", 0.9, "K1")
	}
	env.patchAIConfig(map[string]any{
		"chain": []any{
			map[string]any{
				"provider":   "openai-compatible",
				"base_url":   chainProvider.srv.URL,
				"model":      "chain-model",
				"api_format": "chat",
			},
		},
	})
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	if primary.callCount() != 1 {
		t.Fatalf("primary calls = %d, want 1", primary.callCount())
	}
	if chainProvider.callCount() != 1 {
		t.Fatalf("chain calls = %d, want 1", chainProvider.callCount())
	}
	pending := env.draftsByStatus("pending")
	if len(pending) != 1 || pending[0].DraftText != "Our hours are 9 to 18." {
		t.Fatalf("pending drafts = %+v, want chain reply", pending)
	}
	if !env.hasEvent("provider_chain", "fallback=openai-compatible/chain-model") {
		t.Fatalf("expected provider_chain event, got %v", env.events("provider_chain"))
	}
	var chainRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND model='chain-model' AND detail LIKE '%status=ok%'`, env.acct.ID).
		Scan(&chainRows); err != nil {
		t.Fatalf("count chain usage: %v", err)
	}
	if chainRows != 1 {
		t.Fatalf("chain usage rows = %d, want 1", chainRows)
	}

	// Sanity: ensure the chain entry model was really used by the request body.
	raws := chainProvider.rawBodies()
	if len(raws) != 1 {
		t.Fatalf("chain request bodies = %d, want 1", len(raws))
	}
	var body map[string]any
	_ = json.Unmarshal(raws[0], &body)
	if body["model"] != "chain-model" {
		t.Fatalf("chain request model = %v", body["model"])
	}
}
