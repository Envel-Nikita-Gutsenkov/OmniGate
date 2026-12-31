package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func TestAIChatSettingsDefaultsAndValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	def, err := env.svc.GetAIChatSetting(ctx, env.acct.ID, "12345")
	if err != nil {
		t.Fatalf("GetAIChatSetting default: %v", err)
	}
	if !def.Enabled || def.ApprovalMode != "approval" || def.HasSetting {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	saved, err := env.svc.SaveAIChatSetting(ctx, core.AIChatSetting{
		AccountID: env.acct.ID, ChatID: "12345", Enabled: true, ApprovalMode: "auto",
		SystemPrompt: "Be brief.", ResponseRules: "Never promise deadlines.", ContextNotes: "VIP client",
	})
	if err != nil {
		t.Fatalf("SaveAIChatSetting: %v", err)
	}
	if saved.ApprovalMode != "auto" || !saved.HasSetting {
		t.Fatalf("unexpected saved: %+v", saved)
	}

	// Empty mode falls back to approval (safe default).
	saved2, err := env.svc.SaveAIChatSetting(ctx, core.AIChatSetting{AccountID: env.acct.ID, ChatID: "777", Enabled: true})
	if err != nil {
		t.Fatalf("SaveAIChatSetting default mode: %v", err)
	}
	if saved2.ApprovalMode != "approval" {
		t.Fatalf("expected approval default, got %q", saved2.ApprovalMode)
	}

	if _, err := env.svc.SaveAIChatSetting(ctx, core.AIChatSetting{AccountID: env.acct.ID, ChatID: "1", ApprovalMode: "yolo"}); err == nil {
		t.Fatal("expected invalid approval mode error")
	}
	if _, err := env.svc.SaveAIChatSetting(ctx, core.AIChatSetting{AccountID: "missing", ChatID: "1"}); err == nil {
		t.Fatal("expected missing account error")
	}

	chats := env.svc.ListAIChats(ctx, env.acct.ID)
	found := false
	for _, c := range chats {
		if c.ChatID == "12345" && c.HasSetting && c.ApprovalMode == "auto" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected saved chat in ListAIChats: %+v", chats)
	}
}

func TestAIMemoriesLifecycle(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	if _, err := env.svc.AddAIMemory(ctx, "global", "", "", "rule", "   ", "test"); err == nil {
		t.Fatal("expected empty content error")
	}
	if _, err := env.svc.AddAIMemory(ctx, "weird", "", "", "rule", "x", "test"); err == nil {
		t.Fatal("expected invalid scope error")
	}
	if _, err := env.svc.AddAIMemory(ctx, "chat", env.acct.ID, "", "rule", "x", "test"); err == nil {
		t.Fatal("expected chat scope requiring chat id")
	}

	global, err := env.svc.AddAIMemory(ctx, "global", "", "", "rule", "Never mention discounts.", "owner_dm")
	if err != nil {
		t.Fatalf("AddAIMemory global: %v", err)
	}
	chatMem, err := env.svc.AddAIMemory(ctx, "chat", env.acct.ID, "12345", "fact", "Client prefers English.", "manual")
	if err != nil {
		t.Fatalf("AddAIMemory chat: %v", err)
	}
	mems := env.svc.ListAIMemories(ctx)
	if len(mems) != 2 {
		t.Fatalf("expected 2 memories, got %d", len(mems))
	}

	if err := env.svc.SetAIMemoryActive(ctx, chatMem.ID, false); err != nil {
		t.Fatalf("SetAIMemoryActive: %v", err)
	}
	for _, m := range env.svc.ListAIMemories(ctx) {
		if m.ID == chatMem.ID && m.Active {
			t.Fatal("memory should be inactive")
		}
	}
	if err := env.svc.DeleteAIMemory(ctx, global.ID); err != nil {
		t.Fatalf("DeleteAIMemory: %v", err)
	}
	if got := env.svc.ListAIMemories(ctx); len(got) != 1 {
		t.Fatalf("expected 1 memory after delete, got %d", len(got))
	}
	if err := env.svc.DeleteAIMemory(ctx, "missing"); err == nil {
		t.Fatal("expected error deleting missing memory")
	}
}

func TestAIDraftEditAndReject(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	id := "draft-1"
	_, err := env.svc.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_drafts(id, account_id, chat_id, chat_title, incoming_message_id, incoming_text, incoming_sender, draft_text, model, auto, status, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, env.acct.ID, "12345", "Support", "m1", "Hi", "Client", "Hello!", "test-model", 0, "pending", 1, 1)
	if err != nil {
		t.Fatalf("insert draft: %v", err)
	}

	edited, err := env.svc.EditAIDraft(ctx, id, "  Hello, how can I help?  ")
	if err != nil {
		t.Fatalf("EditAIDraft: %v", err)
	}
	if edited.DraftText != "Hello, how can I help?" || edited.Status != "pending" {
		t.Fatalf("unexpected edited draft: %+v", edited)
	}
	if _, err := env.svc.EditAIDraft(ctx, id, "   "); err == nil {
		t.Fatal("expected empty text error")
	}

	rejected, err := env.svc.RejectAIDraft(ctx, id, "test")
	if err != nil {
		t.Fatalf("RejectAIDraft: %v", err)
	}
	if rejected.Status != "rejected" {
		t.Fatalf("expected rejected, got %q", rejected.Status)
	}
	if _, err := env.svc.EditAIDraft(ctx, id, "late edit"); err == nil {
		t.Fatal("expected edit on decided draft to fail")
	}
	if _, err := env.svc.RejectAIDraft(ctx, id, "test"); err == nil {
		t.Fatal("expected second reject to fail")
	}

	stats := env.svc.AIStats(ctx)
	found := false
	for _, d := range stats.Drafts {
		if d.ID == id && d.Status == "rejected" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected rejected draft in stats: %+v", stats.Drafts)
	}
}

func TestAIStatsSummaryIsClearAndSeparated(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO ai_daily_stats(account_id, day, requests, drafts, approved, rejected, sent, autosent, errors, feedbacks) VALUES('a','2026-01-01', 10, 8, 3, 1, 6, 2, 1, 4)`,
		`INSERT INTO ai_daily_stats(account_id, day, requests, drafts, approved, rejected, sent, autosent, errors, feedbacks) VALUES('a','2026-01-02', 2, 2, 1, 0, 1, 0, 0, 1)`,
		`INSERT INTO ai_drafts(id, account_id, chat_id, draft_text, status, created_at, updated_at) VALUES('d1','a','c1','x','pending',1,1)`,
	} {
		if _, err := env.svc.Store.DB.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	st := env.svc.AIStats(ctx)
	if st.Summary.Requests != 12 || st.Summary.Drafts != 10 || st.Summary.Sent != 7 || st.Summary.AutoSent != 2 {
		t.Fatalf("unexpected summary totals: %+v", st.Summary)
	}
	if st.Summary.Approved != 4 || st.Summary.Rejected != 1 || st.Summary.Pending != 1 {
		t.Fatalf("manual decisions and pending must stay separate: %+v", st.Summary)
	}
	if st.Summary.DraftRatePct != 83 || st.Summary.ApprovalPct != 80 || st.Summary.AutoSentPct != 28 {
		t.Fatalf("unexpected rates: %+v", st.Summary)
	}
	if st.Counts["approved"] != 4 || st.Counts["sent"] != 7 || st.Counts["draft_pending"] != 1 {
		t.Fatalf("raw counts must expose manual approvals, total sent and pending separately: %+v", st.Counts)
	}
}

func TestAIImportPreviewApplyIdempotent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	export := map[string]any{
		"personal_information": map[string]any{"user_id": 100000001},
		"chats": map[string]any{"list": []any{
			map[string]any{
				"name": "Support chat", "type": "personal_chat", "id": 12345,
				"messages": []any{
					map[string]any{"id": 1, "type": "message", "date_unixtime": "1714557600", "from": "Client", "from_id": "user777", "text": "Hello"},
					map[string]any{"id": 2, "type": "message", "date_unixtime": "1714557700", "from": "Owner", "from_id": "user100000001", "text": "Hi there"},
					map[string]any{"id": 3, "type": "service", "text": "ignored"},
				},
			},
		}},
	}
	data, _ := json.Marshal(export)

	preview, _, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "result.json", Data: data, Mode: "preview",
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(preview.Chats) != 1 || preview.Chats[0].Messages != 2 || preview.TotalMsgs != 2 {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	_, res, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "result.json", Data: data, Mode: "apply",
		ExportChatIndex: 0, Purpose: "support history",
	})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Imported != 2 || res.ChatID == "" || res.Title != "Support chat" {
		t.Fatalf("unexpected import result: %+v", res)
	}

	_, res2, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "result.json", Data: data, Mode: "apply",
		ExportChatIndex: 0,
	})
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if res2.Imported != 0 || res2.Updated != 2 {
		t.Fatalf("import must be idempotent, got: %+v", res2)
	}

	if _, _, err := env.svc.ImportTelegramExport(ctx, core.AIImportInput{
		AccountID: env.acct.ID, Filename: "result.json", Data: []byte("nope"), Mode: "preview",
	}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid input error, got %v", err)
	}
}
