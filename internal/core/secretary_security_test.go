package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
)

func TestSecretaryNonWhitelistedOwnerDroppedAndAudited(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 30, CacheLimitMB: 100,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	now := time.Now().Unix()
	foreign := &adapters.Message{
		ID: "901", ChatID: "777001", AccountID: acc.ID, Messenger: "telegram",
		SenderID: "777001", SenderName: "Stranger", Text: "unauthorized secret text", Date: now,
	}
	ev := adapters.SecretaryEvent{
		Kind: "owner_message", OwnerUserID: 777001, Username: "stranger",
		Message: foreign, Ts: now,
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{ev})
	// A second unauthorized message inside the throttle window is counted but
	// does not create another audit row.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{ev})

	for _, table := range []string{"messages", "chats", "ai_drafts", "ai_memories"} {
		var n int
		_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE account_id=?`, acc.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("%s rows for unauthorized owner DM = %d, want 0", table, n)
		}
	}
	var dropped, leaked int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND dropped=1`, acc.ID).Scan(&dropped)
	if dropped != 2 {
		t.Fatalf("dropped events = %d, want 2", dropped)
	}
	_ = svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND (owner_user_id!=0 OR chat_id!='' OR text_preview!='' OR connection_id!='' OR details_json LIKE '%stranger%' OR details_json LIKE '%777001%')`,
		acc.ID).Scan(&leaked)
	if leaked != 0 {
		t.Fatalf("unauthorized owner event leaked identifiers/content: %d", leaked)
	}
	var operation, decision, result, category, detail string
	if err := svc.Store.DB.QueryRowContext(ctx,
		`SELECT operation, policy_decision, result, error_category, detail FROM audit WHERE account_id=? ORDER BY id DESC LIMIT 1`,
		acc.ID).Scan(&operation, &decision, &result, &category, &detail); err != nil {
		t.Fatalf("security audit row missing: %v", err)
	}
	if operation != "admin.telegram_secretary_security_denied" || decision != "deny" || result != "dropped" || category != "whitelist" || detail != "event=owner_message" {
		t.Fatalf("unexpected audit row: op=%q decision=%q result=%q category=%q detail=%q", operation, decision, result, category, detail)
	}
	var auditCount int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit WHERE account_id=? AND operation='admin.telegram_secretary_security_denied'`, acc.ID).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("throttled audit rows = %d, want 1", auditCount)
	}

	// Unauthorized callback attempts are also silent, unaudited for content and
	// represented in the audit log without callback data or sender identifiers.
	cb := adapters.SecretaryEvent{Kind: "owner_callback", OwnerUserID: 777001, CallbackID: "cb-1", CallbackData: "approve:123", Ts: now}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{cb})
	var cbLeak int
	_ = svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND (callback_data LIKE '%approve%' OR details_json LIKE '%cb-1%')`, acc.ID).Scan(&cbLeak)
	if cbLeak != 0 {
		t.Fatalf("unauthorized callback leaked data: %d", cbLeak)
	}
	var ops []string
	rows, err := svc.Store.DB.QueryContext(ctx, `SELECT detail FROM audit WHERE account_id=? AND operation='admin.telegram_secretary_security_denied' ORDER BY id`, acc.ID)
	if err != nil {
		t.Fatalf("audit query: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		ops = append(ops, d)
	}
	if len(ops) != 2 || ops[0] != "event=owner_message" || ops[1] != "event=owner_callback" {
		t.Fatalf("security audit details = %v", ops)
	}
	joined := strings.Join(ops, ",")
	if strings.Contains(joined, "777001") || strings.Contains(joined, "stranger") || strings.Contains(joined, "approve") {
		t.Fatalf("security audit leaked identifiers: %s", joined)
	}
}
