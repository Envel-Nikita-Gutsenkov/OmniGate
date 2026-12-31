package core_test

import (
	"testing"
	"time"
)

func TestOwnerNotifyTargetRoutesVKChatToLinkedTelegramOwner(t *testing.T) {
	env := newAIEnv(t, "vk")
	tgAcct, err := env.svc.CreateAccount(env.ctx, "telegram", "Secretary TG", map[string]string{
		"secretary":        "true",
		"allowed_user_ids": "777",
	})
	if err != nil {
		t.Fatalf("create telegram account: %v", err)
	}
	now := time.Now().Unix()
	if _, err := env.svc.Store.DB.ExecContext(env.ctx,
		`INSERT INTO secretary_connections(account_id, connection_id, kind, owner_user_id, user_chat_id, username, chat_id, title, can_reply, is_enabled, approval_status, connected_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,'Support',1,1,'approved',?,?)`,
		tgAcct.ID, "conn-tg", "telegram", 777, 777, "owner", "-1001234567890", now, now); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	g, err := env.svc.LinkAISharedChat(env.ctx, env.acct.ID, "2000000001", "Support VK", "")
	if err != nil {
		t.Fatalf("link VK chat: %v", err)
	}
	if _, err := env.svc.LinkAISharedChat(env.ctx, tgAcct.ID, "-1001234567890", "Support TG", g.ID); err != nil {
		t.Fatalf("link TG chat: %v", err)
	}

	accID, owner, username := env.svc.AIOwnerNotifyTargetForTest(env.ctx, env.acct.ID, "2000000001", "")
	if accID != tgAcct.ID || owner != 777 || username != "owner" {
		t.Fatalf("got (%q,%d,%q), want (%q,777,owner)", accID, owner, username, tgAcct.ID)
	}
}
