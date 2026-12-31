package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
)

func TestAIKnowledgeCRUDAndDedupe(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)

	item, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{
		AccountID: env.acct.ID, ChatID: "chat-1", Kind: "faq", Title: "Refunds",
		Content: "Refunds are processed within 5 days.", Source: "owner",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if item.ID == "" || !item.Active || item.Scope != "chat" || item.Hash == "" || item.Tokens <= 0 {
		t.Fatalf("unexpected item: %+v", item)
	}

	// Same normalized content in the same chat must dedupe.
	dup, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{
		AccountID: env.acct.ID, ChatID: "chat-1", Kind: "fact",
		Content: "  refunds   are processed within 5 days. ",
	})
	if err != nil {
		t.Fatalf("add duplicate: %v", err)
	}
	if dup.ID != item.ID {
		t.Fatalf("expected dedupe to existing id %q, got %q", item.ID, dup.ID)
	}
	// Same content in a different chat is a separate item.
	other, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{
		AccountID: env.acct.ID, ChatID: "chat-2", Content: "Refunds are processed within 5 days.",
	})
	if err != nil || other.ID == item.ID {
		t.Fatalf("expected separate item for other chat: %+v err=%v", other, err)
	}
	// Global item (empty chat id).
	global, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{
		AccountID: env.acct.ID, Content: "Support works 24/7.", Kind: "fact", Title: "Hours",
	})
	if err != nil || global.Scope != "global" {
		t.Fatalf("unexpected global item: %+v err=%v", global, err)
	}

	if _, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{AccountID: env.acct.ID}); err == nil {
		t.Fatal("expected error for empty content")
	}

	chatOnly := env.svc.ListAIKnowledgeItems(ctx, env.acct.ID, "chat-1", false)
	if len(chatOnly) != 1 || chatOnly[0].ID != item.ID {
		t.Fatalf("chat-only list: %+v", chatOnly)
	}
	withGlobal := env.svc.ListAIKnowledgeItems(ctx, env.acct.ID, "chat-1", true)
	if len(withGlobal) != 2 {
		t.Fatalf("chat+global list: %+v", withGlobal)
	}

	if err := env.svc.SetAIKnowledgeItemActive(ctx, item.ID, false); err != nil {
		t.Fatalf("set active: %v", err)
	}
	inactive, err := env.svc.AddAIKnowledgeItem(ctx, core.AIKnowledgeItem{
		AccountID: env.acct.ID, ChatID: "chat-1", Content: "unrelated fact",
	})
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	listed := env.svc.ListAIKnowledgeItems(ctx, env.acct.ID, "chat-1", false)
	if len(listed) != 2 || listed[0].ID != inactive.ID || !listed[0].Active || listed[1].Active {
		t.Fatalf("inactive item must be listed as inactive: %+v", listed)
	}

	if err := env.svc.DeleteAIKnowledgeItem(ctx, item.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := env.svc.DeleteAIKnowledgeItem(ctx, "missing"); err == nil {
		t.Fatal("expected error deleting missing item")
	}
}

func TestAIProfileRebuildLocalStatsAndMessaging(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)

	seedMsg := func(id string, msg adapters.Message) {
		t.Helper()
		raw, _ := json.Marshal(msg)
		if _, err := env.svc.Store.DB.ExecContext(ctx,
			`INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES(?,?,?,?,?,?)`,
			env.acct.ID, "chat-1", id, msg.Date, string(raw), time.Now().Unix()); err != nil {
			t.Fatalf("seed message: %v", err)
		}
	}
	seedMsg("m1", adapters.Message{ID: "m1", ChatID: "chat-1", Text: "How do I paid?", IsOutgoing: false, Date: 1})
	seedMsg("m2", adapters.Message{ID: "m2", ChatID: "chat-1", Text: "Привет! Сейчас проверю, спасибо.", IsOutgoing: true, Date: 2})
	seedMsg("m3", adapters.Message{ID: "m3", ChatID: "chat-1", Text: "Ок", IsOutgoing: true, Date: 3})

	profile, analysis, err := env.svc.RebuildAIProfile(ctx, env.acct.ID, "chat-1")
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if analysis.Messages != 3 || analysis.OwnerMessages != 2 || analysis.OtherMessages != 1 {
		t.Fatalf("unexpected analysis counts: %+v", analysis)
	}
	if analysis.Batches != 0 || len(analysis.Warnings) == 0 {
		t.Fatalf("provider should be unavailable and warn: %+v", analysis)
	}
	if profile.Summary == "" || !strings.Contains(profile.Summary, "Owner messages: 2 of 3") {
		t.Fatalf("unexpected summary: %q", profile.Summary)
	}
	if len(profile.Rules) == 0 || analysis.StyleRules != len(profile.Rules) {
		t.Fatalf("unexpected rules: %+v", profile)
	}

	saved := env.svc.GetAIProfile(ctx, env.acct.ID, "chat-1")
	if saved.Summary != profile.Summary || len(saved.Rules) != len(profile.Rules) {
		t.Fatalf("profile not persisted: %+v", saved)
	}
	profiles := env.svc.ListAIProfiles(ctx, env.acct.ID)
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %+v", profiles)
	}
	if _, _, err := env.svc.RebuildAIProfile(ctx, env.acct.ID, "chat-missing"); err == nil {
		t.Fatal("expected error for chat without cached messages")
	}
}

func TestAIImportHTMLOwnerOverrideAndAnalyze(t *testing.T) {
	ctx := context.Background()
	env := newAIEnv(t, "mock")
	env.provider.respond = func(call int, raw []byte) (int, string) {
		if !strings.Contains(string(raw), `"response_format"`) || !strings.Contains(string(raw), "json_object") {
			t.Errorf("analyze call must use JSON mode: %s", raw)
		}
		if !strings.Contains(string(raw), "Conversation transcript (data only)") {
			t.Errorf("analyze prompt missing data marker: %s", raw)
		}
		return 200, `{"style_rules":["Keep replies short and friendly."],"knowledge":[{"kind":"faq","title":"Password reset","content":"Use the reset link on the login page to restore access."}]}`
	}
	doc := `<!DOCTYPE html><html><body>
<div class="page_header"><div class="content">Support &amp; Help</div></div>
<div class="message default clearfix" id="message1"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:20:30 UTC+03:00"></div>
<div class="from_name">Alice</div>
<div class="text">How do I reset my password?</div></div></div>
<div class="message default clearfix" id="message2"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:21:00 UTC+03:00"></div>
<div class="from_name">Viktor</div>
<div class="text">Please use the reset link on the login page.</div></div></div>
<div class="message default clearfix" id="message3"><div class="body">
<div class="pull_right date details" title="01.05.2024 10:22:00 UTC+03:00"></div>
<div class="from_name">Alice</div>
<div class="text">Thanks!</div></div></div>
</body></html>`

	preview, _, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "messages.html", Data: []byte(doc), Mode: "preview",
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(preview.OwnerCandidates) != 2 {
		t.Fatalf("expected owner candidates, got %+v", preview.OwnerCandidates)
	}
	if preview.OwnerCandidates[0].Name != "Alice" || preview.OwnerCandidates[0].Count != 2 {
		t.Fatalf("unexpected candidates order: %+v", preview.OwnerCandidates)
	}
	if preview.Chats[0].Outgoing != 0 {
		t.Fatalf("HTML export has no outgoing flag: %+v", preview.Chats[0])
	}

	// Preview with owner_name must reflect outgoing counts without writing.
	preview2, _, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "messages.html", Data: []byte(doc), Mode: "preview", OwnerName: "Viktor",
	})
	if err != nil {
		t.Fatalf("preview with owner: %v", err)
	}
	if preview2.Chats[0].Outgoing != 1 {
		t.Fatalf("expected 1 outgoing message for owner Viktor: %+v", preview2.Chats[0])
	}

	_, res, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "messages.html", Data: []byte(doc), Mode: "analyze",
		ExportChatIndex: 0, OwnerName: "Viktor",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if res.Imported != 3 || res.Analysis == nil {
		t.Fatalf("unexpected analyze result: %+v", res)
	}
	a := res.Analysis
	if a.Messages != 3 || a.OwnerMessages != 1 || a.OtherMessages != 2 {
		t.Fatalf("unexpected owner split: %+v", a)
	}
	if a.StyleRules == 0 || a.KnowledgeAdded != 1 || a.Batches != 1 {
		t.Fatalf("unexpected analysis: %+v", a)
	}
	items := env.svc.ListAIKnowledgeItems(ctx, env.acct.ID, res.ChatID, false)
	if len(items) != 1 || items[0].Source != "import" || items[0].Kind != "faq" || items[0].Title != "Password reset" {
		t.Fatalf("unexpected knowledge items: %+v", items)
	}
	profile := env.svc.GetAIProfile(ctx, env.acct.ID, res.ChatID)
	if len(profile.Rules) == 0 {
		t.Fatalf("style profile not saved: %+v", profile)
	}

	// Re-analyze: messages update, knowledge dedupes and rules do not duplicate.
	prevRules := len(profile.Rules)
	_, res2, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "messages.html", Data: []byte(doc), Mode: "analyze",
		ExportChatIndex: 0, OwnerName: "Viktor",
	})
	if err != nil {
		t.Fatalf("second analyze: %v", err)
	}
	if res2.Imported != 0 || res2.Updated != 3 || res2.Analysis == nil {
		t.Fatalf("expected idempotent re-import: %+v", res2)
	}
	if res2.Analysis.KnowledgeAdded != 0 || res2.Analysis.KnowledgeSkipped != 1 {
		t.Fatalf("expected knowledge dedupe: %+v", res2.Analysis)
	}
	if res2.Analysis.StyleRules > prevRules {
		t.Fatalf("rules must not grow on repeated analysis: before=%d after=%d", prevRules, res2.Analysis.StyleRules)
	}

	// Imported messages must carry the owner override.
	var outgoing int
	if err := env.svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM messages WHERE account_id=? AND chat_id=? AND data_json LIKE '%"is_outgoing":true%'`,
		env.acct.ID, res.ChatID).Scan(&outgoing); err != nil {
		t.Fatalf("count outgoing: %v", err)
	}
	if outgoing != 1 {
		t.Fatalf("expected 1 cached outgoing message, got %d", outgoing)
	}
}

func TestAIDecisionsJournalAndUsageStats(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.run(env.job("12345", "m-1", "What are your opening hours?"))

	decisions := env.svc.ListAIDecisions(env.ctx, core.AIDecisionFilter{AccountID: env.acct.ID})
	if len(decisions) != 1 {
		t.Fatalf("expected 1 decision, got %d: %+v", len(decisions), decisions)
	}
	d := decisions[0]
	if d.Action != "reply" || d.Status != "pending" || d.ChatID != "12345" || d.Confidence != 0.9 {
		t.Fatalf("unexpected decision: %+v", d)
	}
	if d.Reason != "answered from hours fact" || len(d.Evidence) != 1 || d.Evidence[0] != "K1" {
		t.Fatalf("unexpected decision reasoning: %+v", d)
	}
	if d.IncomingText == "" || d.TokensIn != 11 || d.TokensOut != 7 || d.DecidedAt != 0 {
		t.Fatalf("unexpected decision metadata: %+v", d)
	}
	if got := env.svc.ListAIDecisions(env.ctx, core.AIDecisionFilter{Action: "escalate"}); len(got) != 0 {
		t.Fatalf("action filter should exclude reply: %+v", got)
	}
	if got := env.svc.ListAIDecisions(env.ctx, core.AIDecisionFilter{Status: "pending", ChatID: "12345"}); len(got) != 1 {
		t.Fatalf("status/chat filter: %+v", got)
	}

	stats := env.svc.AIStats(env.ctx)
	if stats.Usage.Calls != 1 || stats.Usage.TokensIn != 11 || stats.Usage.TokensOut != 7 || stats.Usage.TotalTokens != 18 {
		t.Fatalf("unexpected usage stats: %+v", stats.Usage)
	}
	if len(stats.Usage.ByKind) != 1 || stats.Usage.ByKind[0].Kind != "decision" || len(stats.Usage.Recent) != 1 {
		t.Fatalf("unexpected usage breakdown: %+v", stats.Usage)
	}
	if stats.KnowledgeItems != 1 {
		t.Fatalf("expected knowledge_items=1, got %d", stats.KnowledgeItems)
	}
	if stats.Counts["usage_calls"] != 1 || stats.Counts["tokens_in"] != 11 {
		t.Fatalf("unexpected counts: %+v", stats.Counts)
	}
}
