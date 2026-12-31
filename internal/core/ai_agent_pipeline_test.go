package core_test

import (
	"net/http"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func setupAgentEnv(t *testing.T) *aiEnv {
	t.Helper()
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-launcher", "12345", "faq", "Приложение не запускается", "Проверьте установку Runtime и папку игры.")
	env.seedKnowledge("k-crash", "12345", "faq", "Краш игры", "Отключите оптимизацию в окне сбоя после падения.")
	return env
}

func agentTwoCallRespond(call int, raw []byte) (int, string) {
	if call == 1 {
		return http.StatusOK, decisionJSON("escalate", "", "no matching knowledge in first pass", 0.2)
	}
	return http.StatusOK, decisionJSON("reply", "Отключите оптимизацию в окне сбоя.", "answered from investigation finding", 0.9, "K1")
}

func TestAIPipelineEscalationOwnerDMIsConcise(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-launcher", "12345", "faq", "Приложение не запускается", "Проверьте установку Runtime и папку игры.")
	env.seedKnowledge("k-crash", "12345", "faq", "Краш игры", "Отключите оптимизацию в окне сбоя после падения.")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("escalate", "", "no matching knowledge", 0.2)
	}
	env.seedConnection("conn-1", "12345", "business", "owner", 777, "approved")

	job := env.job("12345", "m-concise", "приложение вылетает при запуске")
	job.ConnectionID = "conn-1"
	job.ConnectionKind = "business"
	env.run(job)

	dms := env.tg.ownerMessages()
	if len(dms) != 1 {
		t.Fatalf("expected 1 owner DM, got %d", len(dms))
	}
	text := dms[0].text
	if !strings.Contains(text, "AI escalation") || !strings.Contains(text, "What was checked:") {
		t.Fatalf("unexpected owner DM: %s", text)
	}
	if !strings.Contains(text, "Investigation:") {
		t.Fatalf("expected concise investigation summary in owner DM: %s", text)
	}
	if !strings.Contains(text, "Отключите оптимизацию") {
		t.Fatalf("expected finding from seeded knowledge in owner DM: %s", text)
	}
	for _, bad := range []string{"Suggested next steps", "rounds=", "hits=", "steps=", "status=", "ms="} {
		if strings.Contains(text, bad) {
			t.Fatalf("owner DM must stay concise, found %q: %s", bad, text)
		}
	}
}

func TestAIPipelineAgentStageAnswersFromInvestigation(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = agentTwoCallRespond

	env.run(env.job("12345", "m-agent", "приложение вылетает при запуске"))

	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (initial + investigation round)", env.provider.callCount())
	}
	drafts := env.drafts()
	if len(drafts) != 1 {
		t.Fatalf("expected 1 draft, got %d: %+v", len(drafts), drafts)
	}
	d := drafts[0]
	if d.Status != "pending" || d.Decision != "reply" || d.DraftText != "Отключите оптимизацию в окне сбоя." {
		t.Fatalf("unexpected draft: %+v", d)
	}
	if !env.hasEvent("agent", "answered") {
		t.Fatalf("expected agent event with stop=answered, got %v", env.events("agent"))
	}
	if !env.hasEvent("agent_step", "tool=knowledge") {
		t.Fatalf("expected agent_step event for the knowledge tool, got %v", env.events("agent_step"))
	}

	raws := env.provider.rawBodies()
	if len(raws) != 2 {
		t.Fatalf("provider bodies = %d, want 2", len(raws))
	}
	first, second := string(raws[0]), string(raws[1])
	if strings.Contains(first, "Investigation round 1") {
		t.Fatalf("first provider call must not include an investigation note")
	}
	if !strings.Contains(second, "Investigation round 1") {
		t.Fatalf("second provider call must include the investigation note")
	}
	if !strings.Contains(second, "Краш игры") {
		t.Fatalf("second provider call must include the newly found crash guidance")
	}
}

func TestAIPipelineAgentNoNewFindingsSkipsProvider(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("escalate", "", "no idea", 0.1)
	}

	env.run(env.job("12345", "m-nofind", "qwerty zxcvbn asdfgh"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (round with no new findings must not call provider)", env.provider.callCount())
	}
	if !env.hasEvent("agent", "no_new_findings") {
		t.Fatalf("expected agent stop=no_new_findings, got %v", env.events("agent"))
	}
	steps := env.events("agent_step")
	if len(steps) != 8 {
		t.Fatalf("expected 8 tool agent_step events, got %d: %v", len(steps), steps)
	}
	for _, ev := range steps {
		if strings.Contains(ev, "tool=provider") {
			t.Fatalf("provider step must not be logged when no new findings, got %v", steps)
		}
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "escalated" {
		t.Fatalf("expected escalated draft, got %+v", drafts)
	}
}

func TestAIPipelineAgentTokenBudgetStops(t *testing.T) {
	env := setupAgentEnv(t)
	env.setModuleConfig(map[string]any{"agent_max_tokens": 1})
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("escalate", "", "first pass", 0.2)
	}

	env.run(env.job("12345", "m-budget", "приложение вылетает при запуске"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (budget stops the agent stage)", env.provider.callCount())
	}
	if !env.hasEvent("agent", "stop=token_budget") || !env.hasEvent("agent", "rounds=0") {
		t.Fatalf("expected agent stop=token_budget with rounds=0, got %v", env.events("agent"))
	}
	if n := len(env.events("agent_step")); n != 0 {
		t.Fatalf("no tools must run when budget is already exhausted, got %d events: %v", n, env.events("agent_step"))
	}
}

func TestAIPipelineAgentDisabled(t *testing.T) {
	env := setupAgentEnv(t)
	env.setModuleConfig(map[string]any{"agent_enabled": false})
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("escalate", "", "no answer", 0.2)
	}

	env.run(env.job("12345", "m-agent-off", "приложение вылетает при запуске"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 when the agent is disabled", env.provider.callCount())
	}
	if n := len(env.events("agent")); n != 0 {
		t.Fatalf("disabled agent must not emit agent events, got %d: %v", n, env.events("agent"))
	}
	if n := len(env.events("agent_step")); n != 0 {
		t.Fatalf("disabled agent must not run tools, got %d events: %v", n, env.events("agent_step"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "escalated" {
		t.Fatalf("expected escalated draft with agent disabled, got %+v", drafts)
	}
}

func TestAIPipelineAgentProviderErrorEscalates(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = func(call int, _ []byte) (int, string) {
		if call == 1 {
			return http.StatusOK, decisionJSON("escalate", "", "no matching knowledge in first pass", 0.2)
		}
		return http.StatusBadRequest, ""
	}

	env.run(env.job("12345", "m-agent-err", "приложение вылетает при запуске"))

	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (initial + investigation round)", env.provider.callCount())
	}
	if !env.hasEvent("agent", "stop=provider_error") {
		t.Fatalf("expected agent stop=provider_error, got %v", env.events("agent"))
	}
	if !env.hasEvent("agent_step", "round=1 attempts=") {
		t.Fatalf("expected failed provider agent_step, got %v", env.events("agent_step"))
	}
	if env.hasEvent("agent_step", "tool=provider action=") {
		t.Fatalf("failed provider call must not be logged as a successful provider step: %v", env.events("agent_step"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "escalated" || drafts[0].Decision != "escalate" {
		t.Fatalf("expected escalated draft after agent provider error, got %+v", drafts)
	}
}

func TestAIPipelineAgentNotNeededForCleanReply(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "direct answer", 0.9, "K1")
	}

	env.run(env.job("12345", "m-clean", "What are your hours?"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
	if n := len(env.events("agent")); n != 0 {
		t.Fatalf("agent must not run for a clean reply, got %d events: %v", n, env.events("agent"))
	}
	if n := len(env.events("agent_step")); n != 0 {
		t.Fatalf("agent tools must not run for a clean reply, got %d events: %v", n, env.events("agent_step"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Decision != "reply" || drafts[0].Status != "pending" {
		t.Fatalf("unexpected drafts: %+v", drafts)
	}
}

func TestAIPipelineGroundsValuesFromTrustedContext(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
		s.SystemPrompt = "Официальная страница Runtime: https://example.com/runtime.html"
	})
	if _, err := env.svc.CreateAIMemoryFile(env.ctx, core.AIMemoryFile{
		Title:   "Версия приложения",
		Content: "Актуальная версия приложения: 3.2.10.",
		Scope:   "global",
	}); err != nil {
		t.Fatalf("CreateAIMemoryFile: %v", err)
	}
	env.seedKnowledge("k-java", "12345", "faq", "Runtime", "Установите Runtime 21 для запуска приложения.")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Скачайте Runtime здесь: https://example.com/runtime.html (приложение версии 3.2.10).", "grounded in trusted context", 0.9, "K1")
	}

	env.run(env.job("12345", "m-ground", "Как установить Runtime?"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
	if len(env.events("agent")) != 0 {
		t.Fatalf("trusted context must ground the reply without an agent stage, got %v", env.events("agent"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Decision != "reply" || drafts[0].Status != "pending" {
		t.Fatalf("unexpected drafts: %+v", drafts)
	}
	if !strings.Contains(drafts[0].DraftText, "https://example.com/runtime.html") || !strings.Contains(drafts[0].DraftText, "3.2.10") {
		t.Fatalf("reply lost trusted values: %q", drafts[0].DraftText)
	}
}

func TestAIPipelineRejectedDecisionTriggersAgent(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = func(call int, raw []byte) (int, string) {
		if call == 1 {
			return http.StatusOK, decisionJSON("reply", "Скачайте Runtime с https://evil.example/java", "unverified link", 0.8, "K1")
		}
		return http.StatusOK, decisionJSON("reply", "Отключите оптимизацию в окне сбоя.", "answered after investigation", 0.9, "K1")
	}

	env.run(env.job("12345", "m-reject", "приложение вылетает при запуске"))

	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (rejected first decision + investigation round)", env.provider.callCount())
	}
	if !env.hasEvent("decision", "error") {
		t.Fatalf("expected decision error event, got %v", env.events("decision"))
	}
	if !env.hasEvent("agent", "answered") {
		t.Fatalf("expected agent answered after rejected decision, got %v", env.events("agent"))
	}
	if !env.hasEvent("agent_step", "tool=knowledge") {
		t.Fatalf("expected knowledge tool event, got %v", env.events("agent_step"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "pending" || drafts[0].Decision != "reply" || drafts[0].DraftText != "Отключите оптимизацию в окне сбоя." {
		t.Fatalf("unexpected draft after agent answer: %+v", drafts)
	}
	raws := env.provider.rawBodies()
	if len(raws) != 2 {
		t.Fatalf("provider bodies = %d, want 2", len(raws))
	}
	second := string(raws[1])
	if !strings.Contains(second, "Investigation round 1") || !strings.Contains(second, "Краш игры") {
		t.Fatalf("investigation round prompt missing findings")
	}
}

func TestAIPipelineRejectedDecisionWithoutFindingsEscalates(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Скачайте Runtime с https://evil.example/java", "unverified link", 0.8)
	}

	env.run(env.job("12345", "m-reject-esc", "qwerty zxcvbn asdfgh"))

	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1 (no new findings must not retry provider)", env.provider.callCount())
	}
	if !env.hasEvent("decision", "error") {
		t.Fatalf("expected decision error event, got %v", env.events("decision"))
	}
	if !env.hasEvent("agent", "no_new_findings") {
		t.Fatalf("expected agent stop=no_new_findings, got %v", env.events("agent"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "escalated" {
		t.Fatalf("expected escalated draft after rejected decision without findings, got %+v", drafts)
	}
}

func TestAIPipelineTechnicalLeakTriggersAgentAnswer(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = func(call int, raw []byte) (int, string) {
		if call == 1 {
			return http.StatusOK, decisionJSON("reply", "Вызовите resetState() и перезапустите приложение.", "model leaked an internal call", 0.9)
		}
		return http.StatusOK, decisionJSON("reply", "Отключите оптимизацию в окне сбоя.", "answered from investigation finding", 0.9, "K1")
	}

	env.run(env.job("12345", "m-leak", "приложение вылетает при запуске"))

	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (rejected leak + investigation round)", env.provider.callCount())
	}
	if !env.hasEvent("decision", "technical internals") {
		t.Fatalf("expected decision rejection for technical internals, got %v", env.events("decision"))
	}
	if !env.hasEvent("agent", "answered") {
		t.Fatalf("expected agent answered after technical-leak rejection, got %v", env.events("agent"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "pending" || drafts[0].Decision != "reply" || drafts[0].DraftText != "Отключите оптимизацию в окне сбоя." {
		t.Fatalf("unexpected draft after agent answer: %+v", drafts)
	}
	if len(env.draftsByStatus("blocked")) != 0 {
		t.Fatalf("blocked drafts = %+v, want none", env.draftsByStatus("blocked"))
	}
}

func TestAIPipelineTechnicalLeakEscalatesWithoutSendingLeak(t *testing.T) {
	env := setupAgentEnv(t)
	leakReply := "```js\nresetState()\n```"
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", leakReply, "model kept leaking code", 0.9)
	}

	env.run(env.job("12345", "m-leak-esc", "приложение вылетает при запуске"))

	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2 (initial + investigation round)", env.provider.callCount())
	}
	if !env.hasEvent("decision", "technical internals") {
		t.Fatalf("expected decision rejection for technical internals, got %v", env.events("decision"))
	}
	if !env.hasEvent("agent", "stop=provider_error") {
		t.Fatalf("expected agent stop=provider_error after rejected investigation reply, got %v", env.events("agent"))
	}
	if len(env.draftsByStatus("pending")) != 0 || len(env.draftsByStatus("blocked")) != 0 {
		t.Fatalf("leak must never create pending/blocked drafts: pending=%+v blocked=%+v", env.draftsByStatus("pending"), env.draftsByStatus("blocked"))
	}
	drafts := env.drafts()
	if len(drafts) != 1 || drafts[0].Status != "escalated" || drafts[0].Decision != "escalate" || drafts[0].DraftText != "" {
		t.Fatalf("expected a single escalated draft without reply text, got %+v", drafts)
	}
	if !env.hasEvent("escalation", "ok") {
		t.Fatalf("expected escalation event, got %v", env.events("escalation"))
	}
	if strings.Contains(drafts[0].DraftText, "resetState") || strings.Contains(drafts[0].DraftText, "```") {
		t.Fatalf("escalated draft must not carry leaked code: %+v", drafts[0])
	}
}

func TestAISimulateRejectedDecisionInvestigates(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = func(call int, raw []byte) (int, string) {
		if call == 1 {
			return http.StatusOK, decisionJSON("reply", "Скачайте Runtime с https://evil.example/java", "unverified link", 0.8, "K1")
		}
		return http.StatusOK, decisionJSON("reply", "Отключите оптимизацию в окне сбоя.", "answered after investigation", 0.9, "K1")
	}
	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "приложение вылетает при запуске",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "reply" || !strings.Contains(res.Reply, "Отключите оптимизацию") {
		t.Fatalf("unexpected simulate result: action=%q reply=%q reason=%q err=%q", res.Action, res.Reply, res.Reason, res.Error)
	}
	if res.Attempts != 2 {
		t.Fatalf("simulate attempts = %d, want 2", res.Attempts)
	}
	if len(res.AgentSteps) < 6 {
		t.Fatalf("expected >=6 agent steps, got %d: %+v", len(res.AgentSteps), res.AgentSteps)
	}
	assertNoLiveSideEffects(t, env)
}

func TestAISimulateAgentStageDryRun(t *testing.T) {
	env := setupAgentEnv(t)
	env.provider.respond = agentTwoCallRespond

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "приложение вылетает при запуске",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "reply" || !strings.Contains(res.Reply, "Отключите оптимизацию") {
		t.Fatalf("unexpected simulate action/reply: %+v", res)
	}
	if res.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", res.Attempts)
	}
	if len(res.AgentSteps) < 7 {
		t.Fatalf("agent steps = %d, want at least 7 (6 tools + provider)", len(res.AgentSteps))
	}
	foundKnowledge, foundProvider := false, false
	for _, st := range res.AgentSteps {
		if st.Tool == "knowledge" && st.New > 0 {
			foundKnowledge = true
		}
		if st.Tool == "provider" && st.Status == "ok" {
			foundProvider = true
		}
	}
	if !foundKnowledge || !foundProvider {
		t.Fatalf("expected knowledge step with new findings and provider ok step, got %+v", res.AgentSteps)
	}
	if !strings.Contains(res.Checked, "Краш игры") {
		t.Fatalf("checked = %q, want to include crash knowledge title", res.Checked)
	}

	assertNoLiveSideEffects(t, env)

	var simRows, otherRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate'`, env.acct.ID).Scan(&simRows); err != nil {
		t.Fatalf("count simulate usage: %v", err)
	}
	if simRows != 2 {
		t.Fatalf("simulate usage rows = %d, want 2 (initial + investigation round)", simRows)
	}
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind<>'simulate'`, env.acct.ID).Scan(&otherRows); err != nil {
		t.Fatalf("count other usage: %v", err)
	}
	if otherRows != 0 {
		t.Fatalf("simulate must not record non-simulate usage, got %d", otherRows)
	}
}
