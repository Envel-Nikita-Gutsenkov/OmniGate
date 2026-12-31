package telegram

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
)

func TestSecretaryOwnerDMActionsAndDropUnlisted(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)

	raw, _ := json.Marshal([]map[string]any{
		{"update_id": 300, "message": map[string]any{
			"message_id": 11, "date": 1700000100,
			"chat": map[string]any{"id": 100000001, "type": "private"},
			"from": map[string]any{"id": 100000001, "first_name": "Alex"},
			"text": "remember: be concise",
		}},
		{"update_id": 301, "message": map[string]any{
			"message_id": 12, "date": 1700000101,
			"chat": map[string]any{"id": 777, "type": "private"},
			"from": map[string]any{"id": 777},
			"text": "foreign owner dm text",
		}},
		{"update_id": 302, "callback_query": map[string]any{
			"id": "cb1", "from": map[string]any{"id": 100000001},
			"data": "approve:draft-1",
			"message": map[string]any{
				"message_id": 99, "date": 1700000102,
				"chat": map[string]any{"id": 100000001, "type": "private"},
				"text": "draft",
			},
		}},
		{"update_id": 303, "callback_query": map[string]any{
			"id": "cb2", "from": map[string]any{"id": 777}, "data": "approve:draft-2",
		}},
		// Foreign DM in a private chat whose id differs from the sender is still dropped.
		{"update_id": 304, "message": map[string]any{
			"message_id": 13, "date": 1700000103,
			"chat": map[string]any{"id": 777, "type": "private"},
			"from": map[string]any{"id": 100000001},
			"text": "spoofed",
		}},
	})
	ba.handleSecretaryUpdates(context.Background(), raw)
	if got := ba.SecretaryState().Offset; got != 305 {
		t.Fatalf("offset = %d, want 305", got)
	}
	var ownerMsg, ownerCb, droppedMsg, droppedCb int
	for _, ev := range ba.DrainSecretaryEvents() {
		switch ev.Kind {
		case "owner_message":
			if ev.Dropped {
				if ev.Message != nil || ev.Chat != nil || ev.OwnerUserID != 0 || ev.ChatID != "" {
					t.Fatalf("dropped owner_message leaks data: %+v", ev)
				}
				droppedMsg++
				continue
			}
			if ev.OwnerUserID != 100000001 || ev.Message == nil || ev.Message.Text != "remember: be concise" {
				t.Fatalf("owner_message event = %+v", ev)
			}
			ownerMsg++
		case "owner_callback":
			if ev.Dropped {
				if ev.OwnerUserID != 0 || ev.CallbackID != "" || ev.CallbackData != "" {
					t.Fatalf("dropped owner_callback leaks data: %+v", ev)
				}
				droppedCb++
				continue
			}
			if ev.OwnerUserID != 100000001 || ev.CallbackID != "cb1" || ev.CallbackData != "approve:draft-1" {
				t.Fatalf("owner_callback event = %+v", ev)
			}
			ownerCb++
		}
	}
	if ownerMsg != 1 || droppedMsg != 2 || ownerCb != 1 || droppedCb != 1 {
		t.Fatalf("owner events counts ownerMsg=%d droppedMsg=%d ownerCb=%d droppedCb=%d", ownerMsg, droppedMsg, ownerCb, droppedCb)
	}

	// Owner DM uses plain private chat_id and inline buttons; never business_connection_id.
	msg, err := ba.SendOwnerDM(context.Background(), 100000001, "confirm?", [][]adapters.OwnerButton{
		{{Text: "Approve", Data: "approve:draft-1"}, {Text: "Reject", Data: "reject:draft-1"}},
	})
	if err != nil {
		t.Fatalf("SendOwnerDM: %v", err)
	}
	if msg.ID != "99" {
		t.Fatalf("SendOwnerDM message id = %q", msg.ID)
	}
	f.mu.Lock()
	sendCalls := f.calls["sendMessage"]
	editCalls := f.calls["editMessageText"]
	answerCalls := f.calls["answerCallbackQuery"]
	f.mu.Unlock()
	if len(sendCalls) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sendCalls))
	}
	call := sendCalls[0]
	if call["chat_id"] != "100000001" {
		t.Fatalf("owner chat_id = %v", call["chat_id"])
	}
	if _, has := call["business_connection_id"]; has {
		t.Fatalf("owner DM must not carry business_connection_id: %v", call)
	}
	rm, _ := call["reply_markup"].(map[string]any)
	rows, _ := rm["inline_keyboard"].([]any)
	if len(rows) != 1 {
		t.Fatalf("inline keyboard = %v", call["reply_markup"])
	}
	firstRow, _ := rows[0].([]any)
	if len(firstRow) != 2 {
		t.Fatalf("inline keyboard row = %v", rows[0])
	}
	b0, _ := firstRow[0].(map[string]any)
	if b0["callback_data"] != "approve:draft-1" {
		t.Fatalf("button data = %v", b0)
	}
	if _, err := ba.SendOwnerDM(context.Background(), 777, "nope", nil); err == nil {
		t.Fatal("SendOwnerDM allowed non-whitelisted owner")
	}

	if err := ba.EditOwnerDM(context.Background(), 100000001, "99", "sent", nil); err != nil {
		t.Fatalf("EditOwnerDM: %v", err)
	}
	if err := ba.AnswerCallback(context.Background(), "cb1", "approved"); err != nil {
		t.Fatalf("AnswerCallback: %v", err)
	}
	f.mu.Lock()
	editCalls = f.calls["editMessageText"]
	answerCalls = f.calls["answerCallbackQuery"]
	f.mu.Unlock()
	if len(editCalls) != 1 || editCalls[0]["message_id"] != "99" {
		t.Fatalf("editMessageText calls = %v", editCalls)
	}
	if _, has := editCalls[0]["business_connection_id"]; has {
		t.Fatalf("edit owner DM must not carry business_connection_id")
	}
	if len(answerCalls) != 1 || answerCalls[0]["callback_query_id"] != "cb1" || answerCalls[0]["text"] != "approved" {
		t.Fatalf("answerCallbackQuery calls = %v", answerCalls)
	}

	// Errors must not echo the bot token.
	f.mu.Lock()
	f.inject["sendMessage"] = `{"ok":false,"description":"blocked for bot` + testBotToken + `"}`
	f.mu.Unlock()
	if _, err := ba.SendOwnerDM(context.Background(), 100000001, "x", nil); err == nil || strings.Contains(err.Error(), testBotToken) {
		t.Fatalf("send error = %v, token must be redacted", err)
	}
}
