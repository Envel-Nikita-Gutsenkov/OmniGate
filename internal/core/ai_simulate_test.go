package core_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"private-gateway/internal/assistant"
	"private-gateway/internal/core"
)

// assertNoLiveSideEffects checks that a dry-run left the live pipeline
// untouched: no Telegram sends, no drafts, no real messages, no queue rows,
// no daily stats and no AI events.
func assertNoLiveSideEffects(t *testing.T, env *aiEnv) {
	t.Helper()
	if env.tg != nil {
		if n := len(env.tg.customerSends()); n != 0 {
			t.Fatalf("dry-run must not send to customers: %d sends", n)
		}
		if n := len(env.tg.ownerMessages()); n != 0 {
			t.Fatalf("dry-run must not DM the owner: %d DMs", n)
		}
	}
	if n := len(env.drafts()); n != 0 {
		t.Fatalf("dry-run must not create drafts: %+v", env.drafts())
	}
	for _, table := range []string{"messages", "outbox"} {
		var count int
		if err := env.svc.Store.DB.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("dry-run must not write %s: %d rows", table, count)
		}
	}
	reqs, drafts, sent, auto, errs := env.daily()
	if reqs != 0 || drafts != 0 || sent != 0 || auto != 0 || errs != 0 {
		t.Fatalf("dry-run must not bump daily stats: req=%d drafts=%d sent=%d auto=%d errs=%d", reqs, drafts, sent, auto, errs)
	}
	var events int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM ai_events`).Scan(&events); err != nil {
		t.Fatalf("count ai_events: %v", err)
	}
	if events != 0 {
		t.Fatalf("dry-run must not write ai_events: %d", events)
	}
	var decisions int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='decision'`, env.acct.ID).Scan(&decisions); err != nil {
		t.Fatalf("count decision usage: %v", err)
	}
	if decisions != 0 {
		t.Fatalf("dry-run must not record decision usage: %d", decisions)
	}
}

func TestAISimulateDryRunReplyZeroSends(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "What are your opening hours?",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "reply" || res.Reply != "Our hours are 9 to 18." {
		t.Fatalf("unexpected action/reply: %+v", res)
	}
	if res.Reason != "answered from hours fact" || res.Confidence != 0.9 {
		t.Fatalf("unexpected reason/confidence: %+v", res)
	}
	if len(res.Evidence) != 1 || res.Evidence[0] != "K1" {
		t.Fatalf("evidence = %v, want [K1]", res.Evidence)
	}
	if res.Mode != "approval" || res.Model != "test-model" || res.Attempts != 1 {
		t.Fatalf("unexpected mode/model/attempts: %+v", res)
	}
	if res.TokensIn != 11 || res.TokensOut != 7 {
		t.Fatalf("tokens = %d/%d, want 11/7", res.TokensIn, res.TokensOut)
	}
	if len(res.Sources) != 1 || res.Sources[0] != "Opening hours" {
		t.Fatalf("sources = %v, want [Opening hours]", res.Sources)
	}
	if res.Checked != "Opening hours" {
		t.Fatalf("checked = %q", res.Checked)
	}
	if !strings.Contains(res.Checked, "Opening hours") {
		t.Fatalf("checked = %q, want knowledge title", res.Checked)
	}

	assertNoLiveSideEffects(t, env)

	var simRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate'`, env.acct.ID).Scan(&simRows); err != nil {
		t.Fatalf("count simulate usage: %v", err)
	}
	if simRows != 1 {
		t.Fatalf("simulate usage rows = %d, want 1", simRows)
	}
}

func TestAITestSessionUnboundUsesOnlyLinkedSupportChat(t *testing.T) {
	env := newAIEnv(t, "vk")
	if _, err := env.svc.LinkAISharedChat(env.ctx, env.acct.ID, "2000000001", "Example Support", ""); err != nil {
		t.Fatalf("LinkAISharedChat: %v", err)
	}
	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: env.acct.ID})
	if err != nil {
		t.Fatalf("CreateAITestSession: %v", err)
	}
	if sess.ChatID != "2000000001" {
		t.Fatalf("unbound test session chat = %q, want linked support chat 2000000001", sess.ChatID)
	}
}

func TestAITestSessionCRUDAndModeSnapshot(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("chat-1", func(s *core.AIChatSetting) {
		s.Mode = "auto"
	})

	// Empty account fails.
	if _, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{}); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing account, got %v", err)
	}
	// Unknown account fails.
	if _, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: "nope"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown account, got %v", err)
	}

	bound, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{
		AccountID: env.acct.ID, ChatID: "chat-1",
	})
	if err != nil {
		t.Fatalf("create bound session: %v", err)
	}
	if bound.ID == "" || !strings.HasPrefix(bound.ID, "ats-") {
		t.Fatalf("unexpected session id: %q", bound.ID)
	}
	if bound.ModeSnapshot != "auto" {
		t.Fatalf("mode snapshot = %q, want auto", bound.ModeSnapshot)
	}
	if bound.Title != "Test chat" {
		t.Fatalf("default title = %q, want Test chat", bound.Title)
	}
	if bound.CreatedAt == 0 || bound.UpdatedAt == 0 {
		t.Fatalf("timestamps missing: %+v", bound)
	}

	unbound, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{
		AccountID: env.acct.ID, Title: "My support case",
	})
	if err != nil {
		t.Fatalf("create unbound session: %v", err)
	}
	if unbound.ModeSnapshot != "approval" {
		t.Fatalf("unbound mode snapshot = %q, want approval", unbound.ModeSnapshot)
	}
	if unbound.Title != "My support case" {
		t.Fatalf("title = %q", unbound.Title)
	}

	list, err := env.svc.ListAITestSessions(env.ctx, env.acct.ID)
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 sessions, got %d: %+v", len(list), list)
	}
	other, err := env.svc.ListAITestSessions(env.ctx, "other-account")
	if err != nil {
		t.Fatalf("list other account: %v", err)
	}
	if len(other) != 0 {
		t.Fatalf("expected 0 sessions for other account, got %d", len(other))
	}

	got, msgs, err := env.svc.GetAITestSession(env.ctx, bound.ID)
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	if got.ID != bound.ID || got.ModeSnapshot != "auto" || len(msgs) != 0 {
		t.Fatalf("unexpected get result: %+v msgs=%v", got, msgs)
	}
	if _, _, err := env.svc.GetAITestSession(env.ctx, "ats-missing"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing session, got %v", err)
	}

	// Seed a message row directly to ensure delete removes messages too.
	if _, err := env.svc.Store.DB.ExecContext(env.ctx,
		`INSERT INTO ai_test_messages(session_id, role, text, created_at) VALUES(?, 'client', 'hi', 1)`, bound.ID); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	if err := env.svc.DeleteAITestSession(env.ctx, bound.ID); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	var remaining int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_test_messages WHERE session_id=?`, bound.ID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining messages: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("messages not deleted: %d", remaining)
	}
	if _, _, err := env.svc.GetAITestSession(env.ctx, bound.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted session still readable: %v", err)
	}
	if err := env.svc.DeleteAITestSession(env.ctx, bound.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("second delete should be ErrNotFound, got %v", err)
	}
}

func TestAITestSessionHistoryContinuityZeroSends(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{
		AccountID: env.acct.ID, ChatID: "12345",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, _, _, err := env.svc.SendAITestMessage(env.ctx, "ats-missing", "hi", ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing session, got %v", err)
	}
	if _, _, _, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "   ", ""); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for empty text, got %v", err)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("validation errors must not call provider: %d", env.provider.callCount())
	}

	updated, msgs, res, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "What are your opening hours?", "")
	if err != nil {
		t.Fatalf("send first message: %v", err)
	}
	if res.Action != "reply" || res.Reply != "Our hours are 9 to 18." {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "client" || msgs[0].Text != "What are your opening hours?" {
		t.Fatalf("unexpected client row: %+v", msgs[0])
	}
	asst := msgs[1]
	if asst.Role != "assistant" || asst.Text != "Our hours are 9 to 18." || asst.Action != "reply" {
		t.Fatalf("unexpected assistant row: %+v", asst)
	}
	if asst.Reason != "answered from hours fact" || asst.Confidence != 0.9 || asst.Mode != "approval" || asst.Model != "test-model" {
		t.Fatalf("assistant metadata incomplete: %+v", asst)
	}
	if len(asst.Evidence) != 1 || asst.Evidence[0] != "K1" {
		t.Fatalf("assistant evidence = %v", asst.Evidence)
	}
	if len(asst.Sources) != 1 || asst.Sources[0] != "Opening hours" {
		t.Fatalf("assistant sources = %v", asst.Sources)
	}
	if asst.TokensIn != 11 || asst.TokensOut != 7 {
		t.Fatalf("assistant tokens = %d/%d", asst.TokensIn, asst.TokensOut)
	}
	if updated.Title == "Test chat" || !strings.Contains(updated.Title, "opening hours") {
		t.Fatalf("session title should derive from first message: %q", updated.Title)
	}
	if updated.UpdatedAt < sess.UpdatedAt {
		t.Fatalf("session updated_at not bumped: %d < %d", updated.UpdatedAt, sess.UpdatedAt)
	}

	// Raw decision JSON must carry the metadata too.
	var rawJSON string
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT decision_json FROM ai_test_messages WHERE session_id=? AND role='assistant' AND id=?`, sess.ID, asst.ID).Scan(&rawJSON); err != nil {
		t.Fatalf("read assistant decision_json: %v", err)
	}
	var stored core.AISimulateResult
	if err := json.Unmarshal([]byte(rawJSON), &stored); err != nil {
		t.Fatalf("unmarshal decision_json: %v", err)
	}
	if stored.Action != "reply" || stored.Reply != "Our hours are 9 to 18." || stored.Confidence != 0.9 {
		t.Fatalf("unexpected stored decision_json: %+v", stored)
	}

	// Second turn must include the first turn in the prompt history.
	_, msgs2, res2, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "And on Sunday?", "Alice")
	if err != nil {
		t.Fatalf("send second message: %v", err)
	}
	if res2.Action != "reply" {
		t.Fatalf("unexpected second result: %+v", res2)
	}
	if len(msgs2) != 4 {
		t.Fatalf("expected 4 messages, got %d: %+v", len(msgs2), msgs2)
	}
	bodies := env.provider.rawBodies()
	if len(bodies) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(bodies))
	}
	second := string(bodies[1])
	if !strings.Contains(second, "Conversation history") {
		t.Fatalf("second request missing history section: %s", second)
	}
	if !strings.Contains(second, "Assistant: Our hours are 9 to 18.") {
		t.Fatalf("second request missing previous assistant reply: %s", second)
	}
	if !strings.Contains(second, "And on Sunday?") || !strings.Contains(second, "From: Alice") {
		t.Fatalf("second request missing current message/sender: %s", second)
	}
	// First request must not contain the second turn.
	if strings.Contains(string(bodies[0]), "And on Sunday?") {
		t.Fatalf("first request leaked second turn")
	}

	assertNoLiveSideEffects(t, env)
	var simRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate'`, env.acct.ID).Scan(&simRows); err != nil {
		t.Fatalf("count simulate usage: %v", err)
	}
	if simRows != 2 {
		t.Fatalf("simulate usage rows = %d, want 2", simRows)
	}
}

func TestAISimulateLearnModeNoProviderCall(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "learn"
	})
	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "hello",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "learn" || res.Reply != "" {
		t.Fatalf("unexpected learn result: %+v", res)
	}
	if !strings.Contains(res.Reason, "learn mode") {
		t.Fatalf("unexpected learn reason: %q", res.Reason)
	}
	if res.Mode != "learn" {
		t.Fatalf("mode = %q, want learn", res.Mode)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("learn mode must not call provider: %d", env.provider.callCount())
	}
	assertNoLiveSideEffects(t, env)
}

func TestAISimulateLowConfidencePolicyEscalates(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Maybe 9 to 18.", "guess", 0.3, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "auto"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "12345",
		Text:      "What are your opening hours?",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "escalate" || res.Reply != "" {
		t.Fatalf("low confidence must downgrade to escalate without reply: %+v", res)
	}
	if !strings.Contains(res.Reason, "confidence") {
		t.Fatalf("reason should mention confidence: %q", res.Reason)
	}
	if res.Mode != "auto" {
		t.Fatalf("mode = %q, want auto", res.Mode)
	}
	assertNoLiveSideEffects(t, env)
}

func TestAISimulateProviderFailureAndInvalidJSON(t *testing.T) {
	t.Run("provider_error", func(t *testing.T) {
		env := newAIEnv(t, "telegram")
		env.provider.respond = func(int, []byte) (int, string) {
			return http.StatusBadRequest, ""
		}
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
		})
		sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: env.acct.ID, ChatID: "12345"})
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		_, msgs, res, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "hello", "")
		if err != nil {
			t.Fatalf("SendAITestMessage should persist an error result, got %v", err)
		}
		if res.Action != "error" || res.Reply != "" || res.Error == "" {
			t.Fatalf("unexpected error result: %+v", res)
		}
		if res.Attempts != 1 {
			t.Fatalf("attempts = %d, want 1", res.Attempts)
		}
		if len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Text != "" || msgs[1].Action != "error" || msgs[1].Error == "" {
			t.Fatalf("assistant error row not persisted correctly: %+v", msgs)
		}
		assertNoLiveSideEffects(t, env)
	})

	t.Run("invalid_json", func(t *testing.T) {
		env := newAIEnv(t, "telegram")
		env.provider.respond = func(int, []byte) (int, string) {
			return http.StatusOK, "this is not a json decision"
		}
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
		})
		res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
			AccountID: env.acct.ID, ChatID: "12345", Text: "hello",
		})
		if err != nil {
			t.Fatalf("SimulateAI: %v", err)
		}
		if res.Action != "error" || res.Reply != "" || res.Error == "" {
			t.Fatalf("invalid model output must fail closed: %+v", res)
		}
		if env.provider.callCount() != 1 {
			t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
		}
		assertNoLiveSideEffects(t, env)
	})
}

func TestAISimulateTriggerSkip(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.Triggers = assistant.Triggers{KeywordsSkip: []string{"spam"}}
	})
	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID, ChatID: "12345", Text: "buy spam now",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "skipped" || res.Reply != "" {
		t.Fatalf("expected skipped result: %+v", res)
	}
	if !strings.Contains(res.Reason, "keywords_skip") {
		t.Fatalf("reason = %q, want keywords_skip", res.Reason)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("trigger skip must not call provider: %d", env.provider.callCount())
	}
	assertNoLiveSideEffects(t, env)
}

func TestAISimulateModuleDisabled(t *testing.T) {
	env := newAIEnv(t, "telegram")
	if err := env.svc.SetSetting("module.ai.enabled", "0"); err != nil {
		t.Fatalf("disable module: %v", err)
	}
	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID, Text: "hello",
	})
	if err != nil {
		t.Fatalf("SimulateAI should return an error result, got err %v", err)
	}
	if res.Action != "error" || res.Reply != "" || !strings.Contains(res.Reason, "disabled") {
		t.Fatalf("unexpected disabled result: %+v", res)
	}
	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: env.acct.ID})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, _, _, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "hello", ""); err == nil {
		t.Fatalf("expected error sending to session while module disabled")
	}
	var msgs int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_test_messages WHERE session_id=?`, sess.ID).Scan(&msgs); err != nil {
		t.Fatalf("count test messages: %v", err)
	}
	if msgs != 0 {
		t.Fatalf("disabled module must not persist test messages: %d", msgs)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("disabled module must not call provider: %d", env.provider.callCount())
	}
	assertNoLiveSideEffects(t, env)
}

func testPNGBytes() []byte {
	return []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
}

func TestAISimulateTestChatVisionAttachments(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.setModuleConfig(map[string]any{"vision_enabled": true, "vision_model": "vision-model"})
	env.provider.respond = func(_ int, raw []byte) (int, string) {
		if strings.Contains(string(raw), "vision-model") {
			return http.StatusOK, "Screenshot shows a red error dialog."
		}
		return http.StatusOK, decisionJSON("reply", "Вижу ошибку на скриншоте, проверьте Runtime.", "answered from knowledge", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-java", "12345", "fact", "Runtime", "Runtime installs from https://old.example.com/runtime.html.")

	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: env.acct.ID, ChatID: "12345"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	img := core.AITestImage{Name: "error.png", Mime: "image/png", Data: base64.StdEncoding.EncodeToString(testPNGBytes())}
	_, msgs, res, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "look at this", "Alice", img)
	if err != nil {
		t.Fatalf("SendAITestMessage with image: %v", err)
	}
	if res.Action != "reply" || res.VisionNote != "Screenshot shows a red error dialog." {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Images) != 1 || res.Images[0].Name != "error.png" || res.Images[0].Mime != "image/png" {
		t.Fatalf("unexpected result images: %+v", res.Images)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d: %+v", len(msgs), msgs)
	}
	if len(msgs[0].Images) != 1 || msgs[0].Images[0].Name != "error.png" {
		t.Fatalf("client row must persist image metadata: %+v", msgs[0])
	}
	if msgs[1].VisionNote != "Screenshot shows a red error dialog." {
		t.Fatalf("assistant row must persist vision_note: %+v", msgs[1])
	}

	bodies := env.provider.rawBodies()
	if len(bodies) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(bodies))
	}
	if !strings.Contains(string(bodies[0]), "vision-model") || !strings.Contains(string(bodies[0]), "image_url") {
		t.Fatalf("first call must be the vision call with image part: %s", string(bodies[0]))
	}
	if !strings.Contains(string(bodies[1]), "Attachment description") || !strings.Contains(string(bodies[1]), "red error dialog") {
		t.Fatalf("decision prompt must include the vision note: %s", string(bodies[1]))
	}

	// Image-only turns are accepted and keep an [image: ...] trace in history.
	_, msgs2, res2, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "", "", img)
	if err != nil {
		t.Fatalf("image-only SendAITestMessage: %v", err)
	}
	if res2.Action != "reply" || len(msgs2) != 4 {
		t.Fatalf("unexpected image-only result: %+v msgs=%d", res2, len(msgs2))
	}
	bodies = env.provider.rawBodies()
	if len(bodies) != 4 {
		t.Fatalf("provider calls = %d, want 4", len(bodies))
	}
	if !strings.Contains(string(bodies[3]), "[image: error.png]") {
		t.Fatalf("decision prompt must carry the image trace: %s", string(bodies[3]))
	}

	assertNoLiveSideEffects(t, env)
	var visionRows, simRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate_vision' AND model='vision-model'`, env.acct.ID).Scan(&visionRows); err != nil {
		t.Fatalf("count simulate_vision usage: %v", err)
	}
	if visionRows != 2 {
		t.Fatalf("simulate_vision usage rows = %d, want 2", visionRows)
	}
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='simulate'`, env.acct.ID).Scan(&simRows); err != nil {
		t.Fatalf("count simulate usage: %v", err)
	}
	if simRows != 2 {
		t.Fatalf("simulate usage rows = %d, want 2", simRows)
	}
}

func TestAISimulateTestChatRemembersImageSummaryAndRechecksImage(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.setModuleConfig(map[string]any{"vision_enabled": true, "vision_model": "vision-model"})
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-java", "12345", "fact", "Runtime memory", "Увеличьте максимум ОЗУ в настройках Runtime.")
	visionCalls := 0
	env.provider.respond = func(_ int, raw []byte) (int, string) {
		body := string(raw)
		if strings.Contains(body, "vision-model") {
			visionCalls++
			if visionCalls == 1 {
				return http.StatusOK, "На скриншоте вкладка Runtime: Memory limit 512 MB."
			}
			return http.StatusOK, "Повторный просмотр: вкладка Runtime, поле Memory limit 512 MB и кнопка сброса."
		}
		if strings.Contains(body, "перепроверь картинку") {
			if strings.Contains(body, "Image re-check") || strings.Contains(body, "Повторный просмотр") {
				return http.StatusOK, decisionJSON("reply", "Memory limit 512 MB, увеличьте его.", "answered after image re-check", 0.9, "K1")
			}
			return http.StatusOK, decisionJSON("escalate", "", "need to re-check the image", 0.4)
		}
		if strings.Contains(body, "Почему не подключается") {
			return http.StatusOK, decisionJSON("reply", "По скриншоту видно ограничение ОЗУ.", "answered from conversation history", 0.9, "K1")
		}
		return http.StatusOK, decisionJSON("reply", "Проверьте настройки Runtime.", "answered from vision note", 0.9, "K1")
	}

	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{AccountID: env.acct.ID, ChatID: "12345"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	img := core.AITestImage{Name: "java.png", Mime: "image/png", Data: base64.StdEncoding.EncodeToString(testPNGBytes())}
	_, msgs, res1, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "Посмотри скриншот", "Alice", img)
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if res1.Action != "reply" || res1.VisionNote == "" || len(msgs) != 2 {
		t.Fatalf("unexpected first turn: %+v msgs=%d", res1, len(msgs))
	}
	var storedImages int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx, `SELECT COUNT(*) FROM ai_test_images WHERE session_id=?`, sess.ID).Scan(&storedImages); err != nil {
		t.Fatalf("count test images: %v", err)
	}
	if storedImages != 1 {
		t.Fatalf("stored test images = %d, want 1", storedImages)
	}

	// A follow-up without an image must still see the earlier text and the
	// stored image description, not just an [image: name] marker.
	_, msgs2, res2, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "Почему не подключается?", "Alice")
	if err != nil {
		t.Fatalf("follow-up turn: %v", err)
	}
	if res2.Action != "reply" || len(msgs2) != 4 {
		t.Fatalf("unexpected follow-up result: %+v msgs=%d", res2, len(msgs2))
	}
	bodies := env.provider.rawBodies()
	followPrompt := string(bodies[len(bodies)-1])
	if !strings.Contains(followPrompt, "Посмотри скриншот") {
		t.Fatalf("follow-up prompt lost conversation history: %s", followPrompt)
	}
	if !strings.Contains(followPrompt, "На скриншоте вкладка Runtime") {
		t.Fatalf("follow-up prompt lost image summary: %s", followPrompt)
	}

	// When the first attempt escalates, the investigation stage re-opens the
	// stored image with a focused vision prompt and uses that finding.
	_, _, res3, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "перепроверь картинку", "Alice")
	if err != nil {
		t.Fatalf("recheck turn: %v", err)
	}
	if res3.Action != "reply" || !strings.Contains(res3.Reply, "512 MB") {
		t.Fatalf("unexpected recheck result: %+v", res3)
	}
	foundImageStep := false
	for _, st := range res3.AgentSteps {
		if st.Tool == "image" && st.Status == "ok" {
			foundImageStep = true
		}
	}
	if !foundImageStep {
		t.Fatalf("expected image re-check step, got %+v", res3.AgentSteps)
	}
	var sawRecheck bool
	for _, b := range env.provider.rawBodies() {
		if strings.Contains(string(b), "Повторный просмотр") {
			sawRecheck = true
		}
	}
	if !sawRecheck {
		t.Fatalf("expected focused vision re-check prompt with stored test image")
	}
	if n := len(env.drafts()); n != 0 {
		t.Fatalf("test chat must not create live drafts: %d", n)
	}
}

func TestAISimulateTestImageValidationAndVisionDisabled(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.saveChat("12345", func(s *core.AIChatSetting) { s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-java", "12345", "fact", "Runtime", "Runtime installs from https://old.example.com/runtime.html.")
	good := core.AITestImage{Name: "ok.png", Mime: "image/png", Data: base64.StdEncoding.EncodeToString(testPNGBytes())}

	three := []core.AITestImage{good, good, good}
	badCases := []struct {
		name   string
		text   string
		images []core.AITestImage
		want   string
	}{
		{"too many images", "hi", three, "too many images"},
		{"empty text and images", "   ", nil, "text or images are required"},
		{"bad base64", "hi", []core.AITestImage{{Name: "x.png", Mime: "image/png", Data: "!!!not-base64!!!"}}, "invalid base64"},
		{"not an image", "hi", []core.AITestImage{{Name: "x.txt", Mime: "text/plain", Data: base64.StdEncoding.EncodeToString([]byte("hello world"))}}, "not a supported image"},
		{"too large", "hi", []core.AITestImage{{Name: "big.png", Mime: "image/png", Data: base64.StdEncoding.EncodeToString(append(testPNGBytes(), make([]byte, 5<<20)...))}}, "exceeds"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
				AccountID: env.acct.ID, ChatID: "12345", Text: tc.text, Images: tc.images,
			})
			if !errors.Is(err, core.ErrInvalidInput) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrInvalidInput containing %q", err, tc.want)
			}
		})
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("validation errors must not call the provider: %d", env.provider.callCount())
	}

	// Vision disabled (default config) is reported as an error action, not a crash.
	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID, ChatID: "12345", Text: "look", Images: []core.AITestImage{good},
	})
	if err != nil {
		t.Fatalf("SimulateAI vision disabled: %v", err)
	}
	if res.Action != "error" || !strings.Contains(strings.ToLower(res.Reason), "vision") {
		t.Fatalf("expected vision-disabled error action, got %+v", res)
	}
	if env.provider.callCount() != 0 {
		t.Fatalf("vision-disabled check must not call the provider: %d", env.provider.callCount())
	}
	assertNoLiveSideEffects(t, env)
}

func TestAIHistoryAutoCompactionBudget(t *testing.T) {
	// Small histories are left untouched.
	small := []assistant.HistoryLine{{When: "01-02 10:00", Who: "Client", Text: "hello"}}
	kept, dropped := core.CompactAIHistoryForTest(small, 100000)
	if dropped != 0 || len(kept) != 1 {
		t.Fatalf("small history must not be compacted: dropped=%d lines=%d", dropped, len(kept))
	}
	// History over budget drops the oldest lines and keeps the newest plus a summary.
	var lines []assistant.HistoryLine
	for i := 0; i < 400; i++ {
		lines = append(lines, assistant.HistoryLine{
			When: "01-02 10:00", Who: "Client",
			Text: strings.Repeat("x", 2000),
		})
	}
	kept, dropped = core.CompactAIHistoryForTest(lines, 1000)
	if dropped == 0 || len(kept) >= len(lines) {
		t.Fatalf("large history must compact: dropped=%d kept=%d", dropped, len(kept))
	}
	if !strings.Contains(kept[0].Text, "auto-compacted") || kept[0].Who != "System" {
		t.Fatalf("expected summary line first, got %+v", kept[0])
	}
	total := 0
	for _, ln := range kept {
		total += core.AIEstimateTokensForTest(ln.Text)
	}
	if total > 1200 {
		t.Fatalf("compacted history still too large: %d tokens", total)
	}
	if _, droppedZero := core.CompactAIHistoryForTest(lines, 0); droppedZero != 0 {
		t.Fatalf("budget <= 0 must disable compaction")
	}
}
