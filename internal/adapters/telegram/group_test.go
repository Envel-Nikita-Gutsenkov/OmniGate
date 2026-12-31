package telegram

import (
	"context"
	"encoding/json"
	"testing"
)

func TestSecretaryGroupDetectionAndApprovedMessages(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)

	addUpdate, _ := json.Marshal([]map[string]any{
		{"update_id": 500, "my_chat_member": map[string]any{
			"chat":            map[string]any{"id": -1001234567890, "type": "supergroup", "title": "Example Support"},
			"from":            map[string]any{"id": 100000001, "first_name": "Alex"},
			"date":            1700000300,
			"old_chat_member": map[string]any{"status": "left", "user": map[string]any{"id": 42, "is_bot": true}},
			"new_chat_member": map[string]any{"status": "administrator", "user": map[string]any{"id": 42, "is_bot": true}},
		}},
	})
	ba.handleSecretaryUpdates(context.Background(), addUpdate)

	evs := ba.DrainSecretaryEvents()
	if len(evs) != 1 || evs[0].Kind != "group_connection" || evs[0].ConnectionKind != "group" {
		t.Fatalf("expected group_connection, got %+v", evs)
	}
	if evs[0].ConnectionID != "group:-1001234567890" || evs[0].ChatTitle != "Example Support" {
		t.Fatalf("unexpected group connection: %+v", evs[0])
	}

	msgUpdate, _ := json.Marshal([]map[string]any{
		{"update_id": 501, "message": map[string]any{
			"message_id": 7, "date": 1700000301,
			"chat": map[string]any{"id": -1001234567890, "type": "supergroup", "title": "Example Support"},
			"from": map[string]any{"id": 777, "first_name": "Member"},
			"text": "help needed",
		}},
	})
	ba.handleSecretaryUpdates(context.Background(), msgUpdate)
	evs = ba.DrainSecretaryEvents()
	if len(evs) != 1 || evs[0].Kind != "group_message" || !evs[0].Dropped {
		t.Fatalf("pending group message should be dropped event, got %+v", evs)
	}

	ba.SetSecretaryApproval("group:-1001234567890", "approved")
	ba.handleSecretaryUpdates(context.Background(), msgUpdate)
	evs = ba.DrainSecretaryEvents()
	if len(evs) != 1 || evs[0].Kind != "group_message" || evs[0].Dropped {
		t.Fatalf("approved group message not emitted: %+v", evs)
	}
	if evs[0].Message == nil || evs[0].Message.Text != "help needed" || evs[0].OwnerUserID != 100000001 || evs[0].Message.IsOutgoing {
		t.Fatalf("unexpected group message: %+v", evs[0])
	}
}

func TestSecretaryGroupAutoDetectedFromMessage(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)

	raw, _ := json.Marshal([]map[string]any{
		{"update_id": 510, "message": map[string]any{
			"message_id": 9, "date": 1700000400,
			"chat": map[string]any{"id": -100999, "type": "group", "title": "Support"},
			"from": map[string]any{"id": 888, "first_name": "User"},
			"text": "hello",
		}},
	})
	ba.handleSecretaryUpdates(context.Background(), raw)
	evs := ba.DrainSecretaryEvents()
	if len(evs) != 2 {
		t.Fatalf("expected synthetic group_connection + dropped group_message, got %+v", evs)
	}
	if evs[0].Kind != "group_connection" || evs[0].ConnectionID != "group:-100999" || evs[0].OwnerUserID != 100000001 {
		t.Fatalf("unexpected synthetic connection: %+v", evs[0])
	}
	if evs[1].Kind != "group_message" || !evs[1].Dropped {
		t.Fatalf("expected dropped group message while pending, got %+v", evs[1])
	}
}
