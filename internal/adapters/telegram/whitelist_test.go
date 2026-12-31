package telegram

import (
	"context"
	"encoding/json"
	"testing"

	"private-gateway/internal/adapters"
)

func TestSecretaryUsernameWhitelistMatchesOwnerDM(t *testing.T) {
	f := newFakeBotAPI(t)
	a, err := NewBot("acc1", map[string]string{
		"bot_token": testBotToken, "api_base": f.srv.URL, "secretary": "true",
		"allowed_user_ids": "100000001", "allowed_usernames": "exampleuser", "poll_timeout_seconds": "1", "cache_limit_mb": "1",
	})
	if err != nil {
		t.Fatalf("NewBot: %v", err)
	}
	ba := a.(*BotAdapter)
	ba.botID = 42

	raw, _ := json.Marshal([]map[string]any{
		{"update_id": 400, "message": map[string]any{
			"message_id": 21, "date": 1700000200,
			"chat": map[string]any{"id": 555001, "type": "private"},
			"from": map[string]any{"id": 555001, "username": "exampleuser", "first_name": "R"},
			"text": "hello from username owner",
		}},
		{"update_id": 401, "message": map[string]any{
			"message_id": 22, "date": 1700000201,
			"chat": map[string]any{"id": 555002, "type": "private"},
			"from": map[string]any{"id": 555002, "username": "stranger", "first_name": "S"},
			"text": "should be dropped",
		}},
	})
	ba.handleSecretaryUpdates(context.Background(), raw)
	var accepted, dropped int
	for _, ev := range ba.DrainSecretaryEvents() {
		if ev.Kind != "owner_message" {
			continue
		}
		if ev.Dropped {
			if ev.OwnerUserID != 0 || ev.Message != nil {
				t.Fatalf("dropped event leaks data: %+v", ev)
			}
			dropped++
			continue
		}
		if ev.OwnerUserID != 555001 || ev.Username != "exampleuser" {
			t.Fatalf("accepted event = %+v", ev)
		}
		accepted++
	}
	if accepted != 1 || dropped != 1 {
		t.Fatalf("accepted=%d dropped=%d", accepted, dropped)
	}
	// Once seen, the numeric id is cached and can receive owner DMs.
	if _, err := ba.SendOwnerDM(context.Background(), 555001, "hi", [][]adapters.OwnerButton{{{Text: "ok", Data: "ok"}}}); err != nil {
		t.Fatalf("SendOwnerDM for username-whitelisted owner: %v", err)
	}
}
