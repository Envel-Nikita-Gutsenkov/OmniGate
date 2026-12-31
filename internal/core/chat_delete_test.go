package core_test

import (
	"testing"

	"private-gateway/internal/adapters"
)

func TestDeleteCachedChatRemovesLocalMessagesAndChat(t *testing.T) {
	env := newAIEnv(t, "telegram")
	const chatID = "chat-delete"
	msg := adapters.Message{
		ID: "m1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "telegram",
		SenderID: "1", SenderName: "Client", Text: "hello", Date: 1700000000,
	}
	if err := env.svc.SaveMessagesForTest(env.ctx, env.acct.ID, chatID, []adapters.Message{msg}); err != nil {
		t.Fatalf("SaveMessagesForTest: %v", err)
	}
	if _, err := env.svc.Store.DB.ExecContext(env.ctx,
		`INSERT INTO chats(account_id, chat_id, data_json, updated_at, last_sync) VALUES(?,?,?,?,?)`,
		env.acct.ID, chatID, `{"id":"chat-delete","title":"Test chat"}`, 1700000000, 1700000000); err != nil {
		t.Fatalf("insert chat: %v", err)
	}

	deleted, err := env.svc.DeleteCachedChat(env.ctx, env.acct.ID, chatID)
	if err != nil {
		t.Fatalf("DeleteCachedChat: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted messages = %d, want 1", deleted)
	}
	var messages, chats int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM messages WHERE account_id=? AND chat_id=?`, env.acct.ID, chatID).Scan(&messages); err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM chats WHERE account_id=? AND chat_id=?`, env.acct.ID, chatID).Scan(&chats); err != nil {
		t.Fatalf("count chats: %v", err)
	}
	if messages != 0 || chats != 0 {
		t.Fatalf("local chat was not fully removed: messages=%d chats=%d", messages, chats)
	}
}
