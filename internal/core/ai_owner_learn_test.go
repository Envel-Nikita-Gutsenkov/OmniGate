package core_test

import (
	"strings"
	"testing"

	"private-gateway/internal/adapters"
)

func TestOwnerLearningExtractsKnowledgeAndSkipsDuplicates(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, `{"style_rules":["Отвечать коротко и по делу"],"knowledge":[{"kind":"rule","title":"Тестовый квест","content":"Сервер предустановлен в ExampleApp, адрес вручную не вводится."}]}`
	}
	const chatID = "2000000001"
	if err := env.svc.SaveMessagesForTest(env.ctx, env.acct.ID, chatID, []adapters.Message{
		{ID: "m1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "777", SenderName: "Клиент", Text: "Как подключиться к новогоднему квесту?", IsOutgoing: false},
		{ID: "m2", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "1000000001", SenderName: "Owner", Text: "Нужно установить ExampleApp, сервер уже предустановлен.", IsOutgoing: true},
	}); err != nil {
		t.Fatalf("SaveMessagesForTest: %v", err)
	}

	env.svc.LearnFromOwnerForTest(env.ctx, env.acct.ID, chatID)
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
	items := env.svc.ListAIKnowledgeItems(env.ctx, env.acct.ID, chatID, false)
	found := false
	for _, it := range items {
		if strings.Contains(it.Content, "Сервер предустановлен") {
			found = true
			if it.Source != "owner" {
				t.Fatalf("owner knowledge source = %q, want owner", it.Source)
			}
		}
	}
	if !found {
		t.Fatalf("owner knowledge not saved: %+v", items)
	}
	profile := env.svc.GetAIProfile(env.ctx, env.acct.ID, chatID)
	hasRule := false
	for _, r := range profile.Rules {
		if strings.Contains(r, "коротко") {
			hasRule = true
		}
	}
	if !hasRule {
		t.Fatalf("owner style rule not saved: %+v", profile.Rules)
	}

	// Re-running without new owner messages must not call the model again.
	env.svc.LearnFromOwnerForTest(env.ctx, env.acct.ID, chatID)
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls after repeat = %d, want 1", env.provider.callCount())
	}
}

func TestOwnerLearningUsesConfiguredOwnerID(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, `{"style_rules":[],"knowledge":[{"kind":"rule","title":"Тестовый сервер","content":"Тестовый сервер первый в списке."}]}`
	}
	const chatID = "2000000003"
	if _, err := env.svc.Store.DB.Exec(`INSERT INTO ai_owner_ids(account_id,chat_id,user_id,created_at) VALUES(?,?,?,?)`,
		env.acct.ID, chatID, "1000000001", 1); err != nil {
		t.Fatalf("insert owner id: %v", err)
	}
	if err := env.svc.SaveMessagesForTest(env.ctx, env.acct.ID, chatID, []adapters.Message{
		{ID: "c1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "777", SenderName: "Клиент", Text: "Где тестовый сервер?", IsOutgoing: false},
		{ID: "o1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "1000000001", SenderName: "Owner", Text: "Тестовый сервер первый в списке.", IsOutgoing: false},
	}); err != nil {
		t.Fatalf("SaveMessagesForTest: %v", err)
	}
	env.svc.LearnFromOwnerForTest(env.ctx, env.acct.ID, chatID)
	if env.provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", env.provider.callCount())
	}
	items := env.svc.ListAIKnowledgeItems(env.ctx, env.acct.ID, chatID, false)
	found := false
	for _, it := range items {
		if strings.Contains(it.Content, "Тестовый сервер") {
			found = true
		}
	}
	if !found {
		t.Fatalf("configured owner knowledge not saved: %+v", items)
	}
}

func TestOwnerLearningIgnoresBotEchoesAndCustomers(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, `{"style_rules":[],"knowledge":[]}`
	}
	const chatID = "2000000002"
	if err := env.svc.SaveMessagesForTest(env.ctx, env.acct.ID, chatID, []adapters.Message{
		{ID: "c1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "777", SenderName: "Клиент", Text: "Не запускается ExampleApp", IsOutgoing: false},
		{ID: "b1", ChatID: chatID, AccountID: env.acct.ID, Messenger: "vk", SenderID: "-2000000001", SenderName: "ai бот", Text: "Подсказка дана системой ИИ.", IsOutgoing: true},
	}); err != nil {
		t.Fatalf("SaveMessagesForTest: %v", err)
	}
	env.svc.LearnFromOwnerForTest(env.ctx, env.acct.ID, chatID)
	if env.provider.callCount() != 0 {
		t.Fatalf("provider must not be called for customer/bot-only chat, calls=%d", env.provider.callCount())
	}
}
