package core_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func (e *aiEnv) patchAIConfig(patch map[string]any) {
	e.t.Helper()
	cfgMap := map[string]any{
		"provider":    "openai-compatible",
		"api_key":     "test-key",
		"base_url":    e.provider.srv.URL,
		"model":       "test-model",
		"api_format":  "chat",
		"timeout_sec": 5,
		"max_tokens":  256,
	}
	for k, v := range patch {
		cfgMap[k] = v
	}
	raw, _ := json.Marshal(cfgMap)
	enc, err := e.svc.Store.Encrypt(string(raw))
	if err != nil {
		e.t.Fatalf("encrypt config: %v", err)
	}
	if err := e.svc.SetSetting("module.ai.config", enc); err != nil {
		e.t.Fatalf("set ai config: %v", err)
	}
}

func TestAIPipelineReplyVerificationPassesNormalReply(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	drafts := env.drafts()
	if len(drafts) != 1 {
		t.Fatalf("drafts = %+v, want 1", drafts)
	}
	d := drafts[0]
	if d.Status != "pending" {
		t.Fatalf("status = %q, want pending: %+v", d.Status, d)
	}
	if d.VerifyStatus != "send" || d.VerifyReason != "" {
		t.Fatalf("verify = %q/%q, want send/empty", d.VerifyStatus, d.VerifyReason)
	}
	if len(d.VerifyChecks) == 0 {
		t.Fatalf("expected verification checks persisted: %+v", d)
	}
	for _, c := range d.VerifyChecks {
		if !c.Passed {
			t.Fatalf("check %q failed for a normal reply: %s", c.ID, c.Reason)
		}
	}
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (verification must not call the provider)", env.provider.callCount())
	}
	reqs, draftsN, sent, autoSent, errs := env.daily()
	if reqs != 1 || draftsN != 1 || sent != 0 || autoSent != 0 || errs != 0 {
		t.Fatalf("unexpected daily stats: req=%d drafts=%d sent=%d auto=%d errors=%d", reqs, draftsN, sent, autoSent, errs)
	}
}

func TestAIPipelineReplyVerificationBlocksSystemError(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.patchAIConfig(map[string]any{"verify_rework": false})
	bad := "Error: context deadline exceeded while contacting the provider."
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", bad, "model echoed an internal error", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.Mode = "auto"; s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "Hello?"))

	drafts := env.drafts()
	if len(drafts) != 1 {
		t.Fatalf("drafts = %+v, want 1 blocked draft", drafts)
	}
	d := drafts[0]
	if d.Status != "blocked" {
		t.Fatalf("status = %q, want blocked: %+v", d.Status, d)
	}
	if d.VerifyStatus != "revise" || !strings.Contains(strings.ToLower(d.VerifyReason), "error") {
		t.Fatalf("verify = %q/%q, want revise with error reason", d.VerifyStatus, d.VerifyReason)
	}
	if d.DraftText != bad {
		t.Fatalf("blocked draft text = %q, want original rejected reply", d.DraftText)
	}
	if d.SentAt != 0 {
		t.Fatalf("blocked draft must never be sent: %+v", d)
	}
	if !env.hasEvent("verify", "warn") {
		t.Fatalf("expected verify warn event, got %v", env.events("verify"))
	}
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
}

func TestAIPipelineReplyVerificationReworkRecovers(t *testing.T) {
	env := newAIEnv(t, "mock")
	bad := "Error: context deadline exceeded while contacting the provider."
	env.provider.respond = func(call int, _ []byte) (int, string) {
		if call == 1 {
			return http.StatusOK, decisionJSON("reply", bad, "model echoed an internal error", 0.9)
		}
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "rewritten reply", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	drafts := env.draftsByStatus("pending")
	if len(drafts) != 1 {
		t.Fatalf("pending drafts = %+v, want 1 reworked draft", drafts)
	}
	d := drafts[0]
	if d.DraftText != "Our hours are 9 to 18." {
		t.Fatalf("draft text = %q, want reworked reply", d.DraftText)
	}
	if d.VerifyStatus != "send" {
		t.Fatalf("verify status = %q, want send", d.VerifyStatus)
	}
	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (initial + single rework)", env.provider.callCount())
	}
	if len(env.draftsByStatus("blocked")) != 0 {
		t.Fatalf("blocked drafts = %+v, want none", env.draftsByStatus("blocked"))
	}
}

func TestAIPipelineReplyVerificationDisabledKeepsLegacyFlow(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.patchAIConfig(map[string]any{"verify_reply": false})
	bad := "Error: context deadline exceeded while contacting the provider."
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", bad, "model echoed an internal error", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.Mode = "approval"; s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	env.run(env.job("12345", "m-1", "Hello?"))

	drafts := env.draftsByStatus("pending")
	if len(drafts) != 1 {
		t.Fatalf("pending drafts = %+v, want 1 when verification disabled", drafts)
	}
	if drafts[0].VerifyStatus != "" {
		t.Fatalf("verify status = %q, want empty when disabled", drafts[0].VerifyStatus)
	}
}

func TestAISimulateReplyVerificationReportsBlockedWithoutSideEffects(t *testing.T) {
	env := newAIEnv(t, "telegram")
	bad := "Error: context deadline exceeded while contacting the provider."
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", bad, "model echoed an internal error", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.Mode = "approval"; s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "Hello?",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "reply" || res.Reply != bad {
		t.Fatalf("unexpected action/reply: %+v", res)
	}
	if res.VerifyStatus != "revise" || !strings.Contains(strings.ToLower(res.VerifyReason), "error") {
		t.Fatalf("verify = %q/%q, want revise with error reason", res.VerifyStatus, res.VerifyReason)
	}
	if len(res.VerifyChecks) == 0 {
		t.Fatalf("expected verification checks in simulate result: %+v", res)
	}
	assertNoLiveSideEffects(t, env)
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
}
