package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
)

func insertHistoryMessage(t *testing.T, svc *Service, accountID, chatID string, m adapters.Message) {
	t.Helper()
	if m.ID == "" {
		m.ID = fmt.Sprintf("m-%d-%s", m.Date, m.SenderName)
	}
	m.AccountID = accountID
	m.ChatID = chatID
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	if _, err := svc.Store.DB.Exec(
		`INSERT OR REPLACE INTO messages(account_id,chat_id,message_id,date_col,data_json,fetched_at) VALUES(?,?,?,?,?,?)`,
		accountID, chatID, m.ID, m.Date, string(raw), m.Date,
	); err != nil {
		t.Fatalf("insert message: %v", err)
	}
}

func TestHistoryKeepsSameSenderAndAssistantTurnsInBusyChat(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	const accountID, chatID = "vk-test", "chat-busy"
	base := int64(1_800_000_000)

	insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
		ID: "q1", SenderID: "u1", SenderName: "Клиент А", Text: "Не могу подключиться к серверу", Date: base + 1,
	})
	insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
		ID: "other1", SenderID: "u2", SenderName: "Клиент Б", Text: "Другой вопрос", Date: base + 3,
	})
	if _, err := svc.Store.DB.Exec(
		`INSERT INTO ai_drafts(id,account_id,chat_id,draft_text,status,created_at,updated_at,decided_at,sent_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		"draft-ask", accountID, chatID, "Уточните, пожалуйста, к какому курсу вы подключаетесь?", "sent",
		base+4, base+4, base+4, base+4,
	); err != nil {
		t.Fatalf("insert draft: %v", err)
	}
	for i := 0; i < 30; i++ {
		insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
			ID:         fmt.Sprintf("other-%02d", i),
			SenderID:   "u3",
			SenderName: "Клиент В",
			Text:       fmt.Sprintf("Постороннее сообщение %d", i),
			Date:       base + 10 + int64(i),
		})
	}

	current := adapters.Message{SenderID: "u1", SenderName: "Клиент А", Text: "да", Date: base + 100}
	lines, transcript, _ := svc.aiLoadAssistantHistoryFor(ctx, accountID, chatID, "", current, 24, 12000)
	if !strings.Contains(transcript, "Не могу подключиться к серверу") {
		t.Fatalf("history lost the sender's earlier question:\n%s", transcript)
	}
	if !strings.Contains(transcript, "Уточните, пожалуйста, к какому курсу") {
		t.Fatalf("history lost the sent assistant question:\n%s", transcript)
	}
	if !strings.Contains(transcript, "Assistant: Уточните") {
		t.Fatalf("sent draft must be labeled as Assistant:\n%s", transcript)
	}
	// Chronological order: the sender's message must come before the assistant draft.
	if strings.Index(transcript, "Не могу подключиться к серверу") > strings.Index(transcript, "Уточните, пожалуйста") {
		t.Fatalf("history is not chronological:\n%s", transcript)
	}
	if len(lines) < 3 {
		t.Fatalf("expected context lines, got %d", len(lines))
	}
}

func TestHistoryKeepsAttachmentOnlyMessageAndVisionNote(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	const accountID, chatID = "vk-test", "chat-photo"
	base := int64(1_800_200_000)

	insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
		ID: "img1", SenderID: "u1", SenderName: "Клиент А", Date: base + 1,
		Attachments: []adapters.Attachment{{ID: "a1", Type: "image", FileName: "photo.png", MimeType: "image/png"}},
	})
	if _, err := svc.Store.DB.Exec(
		`INSERT INTO ai_drafts(id,account_id,chat_id,incoming_message_id,draft_text,status,created_at,updated_at,vision_note)
			 VALUES(?,?,?,?,?,?,?,?,?)`,
		"draft-vision", accountID, chatID, "img1", "На скриншоте список серверов: Europe #2, Asia #3.", "sent",
		base+2, base+2, "На скриншоте список серверов: Europe #2, Asia #3.",
	); err != nil {
		t.Fatalf("insert draft: %v", err)
	}

	current := adapters.Message{SenderID: "u1", SenderName: "Клиент А", Text: "В видео теперь не подключается к серверу 2", Date: base + 10}
	_, transcript, _ := svc.aiLoadAssistantHistoryFor(ctx, accountID, chatID, "", current, 24, 12000)
	if !strings.Contains(transcript, "[Attachment: photo (photo.png)]") {
		t.Fatalf("history lost attachment-only message:\n%s", transcript)
	}
	if !strings.Contains(transcript, "Image description: На скриншоте список серверов") {
		t.Fatalf("history lost persisted vision description:\n%s", transcript)
	}
}

func TestHistoryFallsBackToEarlierReplyForLegacyAttachment(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	const accountID, chatID = "vk-test", "chat-photo-legacy"
	base := int64(1_800_300_000)

	insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
		ID: "85", SenderID: "u1", SenderName: "Евгения", Date: base + 1,
		Attachments: []adapters.Attachment{{ID: "a1", Type: "photo"}},
	})
	if _, err := svc.Store.DB.Exec(
		`INSERT INTO ai_drafts(id,account_id,chat_id,incoming_message_id,draft_text,status,created_at,updated_at)
			 VALUES(?,?,?,?,?,?,?,?)`,
		"draft-legacy", accountID, chatID, "85", "На скриншоте видно, что доступны тестовый сервер и сервер Фоксфорд.", "sent",
		base+2, base+2,
	); err != nil {
		t.Fatalf("insert draft: %v", err)
	}

	current := adapters.Message{SenderID: "u1", SenderName: "Евгения", Text: "В видео говорили зайти на сервер 2", Date: base + 10}
	_, transcript, _ := svc.aiLoadAssistantHistoryFor(ctx, accountID, chatID, "", current, 24, 12000)
	if !strings.Contains(transcript, "Earlier assistant reply about this image: На скриншоте видно") {
		t.Fatalf("legacy attachment context missing from history:\n%s", transcript)
	}
}

func TestHistoryDeduplicatesObservedEchoOfSentDraft(t *testing.T) {
	svc, ctx := newSiteTestService(t)
	const accountID, chatID = "vk-test", "chat-dedupe"
	base := int64(1_800_100_000)

	text := "Уточните, к какому курсу вы подключаетесь?"
	insertHistoryMessage(t, svc, accountID, chatID, adapters.Message{
		ID: "echo", SenderID: "ai-assistant", SenderName: "Assistant", Text: text, Date: base + 5,
	})
	if _, err := svc.Store.DB.Exec(
		`INSERT INTO ai_drafts(id,account_id,chat_id,draft_text,status,created_at,updated_at,decided_at,sent_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		"draft-dup", accountID, chatID, text, "sent", base+4, base+5, base+4, base+5,
	); err != nil {
		t.Fatalf("insert draft: %v", err)
	}

	_, transcript, _ := svc.aiLoadAssistantHistoryFor(ctx, accountID, chatID, "", adapters.Message{SenderName: "Клиент"}, 24, 12000)
	if got := strings.Count(transcript, text); got != 1 {
		t.Fatalf("duplicate sent draft in history: count=%d\n%s", got, transcript)
	}
}
