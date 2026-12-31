package viber

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"private-gateway/internal/adapters"
)

func newTestAdapter(t *testing.T, handler http.HandlerFunc) *BotAdapter {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	raw, err := NewBot("viber-1", map[string]string{"auth_token": "secret-token", "api_base": srv.URL})
	if err != nil {
		t.Fatalf("NewBot: %v", err)
	}
	return raw.(*BotAdapter)
}

func TestNewBotValidationAndDefaults(t *testing.T) {
	if _, err := NewBot("id", map[string]string{}); err == nil || !strings.Contains(err.Error(), "auth_token") {
		t.Fatalf("expected auth_token error, got %v", err)
	}
	raw, err := NewBot("id", map[string]string{"auth_token": " tok "})
	if err != nil {
		t.Fatalf("NewBot: %v", err)
	}
	a := raw.(*BotAdapter)
	if a.Messenger() != "viber" {
		t.Fatalf("messenger %q", a.Messenger())
	}
	if a.baseURL != "https://chatapi.viber.com/pa" || a.token != "tok" {
		t.Fatalf("unexpected defaults base=%q token=%q", a.baseURL, a.token)
	}
	caps := a.Capabilities()
	for _, k := range []string{"auth.bot_token", "chats.list", "chats.read_metadata", "messages.send", "export"} {
		if caps[k] != adapters.CapSupported {
			t.Errorf("%s = %s", k, caps[k])
		}
	}
	for _, k := range []string{"messages.edit_own", "messages.delete_own", "messages.react", "contacts.list"} {
		if caps[k] != adapters.CapUnsupported {
			t.Errorf("%s = %s", k, caps[k])
		}
	}
}

func TestStartCallAndAccountInfo(t *testing.T) {
	var starts int
	var mu sync.Mutex
	a := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Viber-Auth-Token"); got != "secret-token" {
			t.Errorf("auth header = %q", got)
		}
		switch r.URL.Path {
		case "/get_account_info":
			mu.Lock()
			starts++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":0,"id":"id","name":"My Bot","uri":"mybot"}`))
		default:
			http.NotFound(w, r)
		}
	})
	if err := a.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if a.AuthState() != adapters.AuthReady {
		t.Fatalf("state = %s", a.AuthState())
	}
	info, err := a.GetAccountInfo(context.Background())
	if err != nil {
		t.Fatalf("GetAccountInfo: %v", err)
	}
	if info.DisplayName != "My Bot" || info.Username != "mybot" || !info.IsBot || info.Messenger != "viber" {
		t.Fatalf("unexpected info %+v", info)
	}
	if err := a.HealthCheck(context.Background()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	a.Stop()
	if err := a.Logout(context.Background()); err != nil || a.AuthState() != adapters.AuthUnauthenticated {
		t.Fatalf("Logout: %v state=%s", err, a.AuthState())
	}
}

func TestCallErrorMapping(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		want       error
		contains   string
	}{
		{"rate-limit-http", http.StatusTooManyRequests, `{}`, new(adapters.RateLimitError), ""},
		{"rate-limit-status", http.StatusOK, `{"status":12,"status_message":"slow down"}`, new(adapters.RateLimitError), ""},
		{"unauthorized", http.StatusUnauthorized, `{}`, adapters.ErrNotAuthenticated, ""},
		{"invalid-json", http.StatusOK, `not-json`, nil, "invalid response"},
		{"api-status", http.StatusOK, `{"status":5,"status_message":"bad"}`, nil, "status 5: bad"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			})
			err := a.call(context.Background(), "send_message", map[string]any{}, nil)
			if err == nil {
				t.Fatal("expected error")
			}
			if tc.want != nil {
				if errors.Is(err, tc.want) {
					return
				}
				var rl *adapters.RateLimitError
				if errors.As(tc.want, &rl) && errors.As(err, &rl) {
					return
				}
				t.Fatalf("error %v does not match %T", err, tc.want)
			}
			if !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("error %q does not contain %q", err, tc.contains)
			}
		})
	}
}

func TestHandleUpdateDrainAndHistory(t *testing.T) {
	a := &BotAdapter{accountID: "viber-1", chats: map[string]adapters.Chat{}, messages: map[string][]adapters.Message{}}
	a.HandleUpdate(map[string]any{"event": "delivered", "sender": map[string]any{"id": "u1"}})
	a.HandleUpdate(map[string]any{"event": "message"}) // no sender
	a.HandleUpdate(map[string]any{"event": "message", "sender": map[string]any{"id": ""}})
	a.HandleUpdate(map[string]any{
		"event": "message", "timestamp": float64(1700000000000),
		"sender":  map[string]any{"id": "u1", "name": "Alice"},
		"message": map[string]any{"text": "first"},
	})
	a.HandleUpdate(map[string]any{
		"event": "seen", "timestamp": float64(1700000001000),
		"sender": map[string]any{"id": "u2"},
	})
	a.HandleUpdate(map[string]any{
		"event": "message", "timestamp": float64(1700000002000),
		"sender":  map[string]any{"id": "u1", "name": "Alice"},
		"message": map[string]any{"text": "second"},
	})
	chats, msgs := a.DrainObserved()
	if len(chats) != 3 || len(msgs) != 2 {
		t.Fatalf("drained chats=%d msgs=%d", len(chats), len(msgs))
	}
	if chats[0].Title != "Alice" || chats[1].Title != "u2" || chats[0].AccountID != "viber-1" {
		t.Fatalf("unexpected chats %+v", chats)
	}
	if chats2, msgs2 := a.DrainObserved(); len(chats2) != 0 || len(msgs2) != 0 {
		t.Fatalf("second drain not empty")
	}
	hist, err := a.GetHistory(context.Background(), adapters.HistoryRequest{ChatID: "u1", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 || hist[0].Text != "second" {
		t.Fatalf("unexpected history %+v", hist)
	}
	chat, err := a.GetChat(context.Background(), "u1")
	if err != nil || chat.Title != "Alice" {
		t.Fatalf("GetChat: %+v %v", chat, err)
	}
	if _, err := a.GetChat(context.Background(), "missing"); err == nil {
		t.Fatal("expected missing chat error")
	}
	if list, err := a.ListChats(context.Background(), 1, 0); err != nil || len(list) != 1 {
		t.Fatalf("ListChats: %+v %v", list, err)
	}
	if list, err := a.ListChats(context.Background(), 10, 10); err != nil || len(list) != 0 {
		t.Fatalf("ListChats offset: %+v %v", list, err)
	}
	if _, err := a.SearchMessages(context.Background(), adapters.HistoryRequest{}); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("SearchMessages: %v", err)
	}
}

func TestSendMessageAndUnsupportedOperations(t *testing.T) {
	var payload map[string]any
	a := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/send_message" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = w.Write([]byte(`{"status":0,"message_token":123}`))
	})
	a.senderName = "Bot"
	msg, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "u1", Text: "hi", ReplyToID: "m1"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if msg.Text != "hi" || !msg.IsOutgoing || msg.ReplyToID != "m1" || msg.SenderName != "Bot" {
		t.Fatalf("unexpected sent message %+v", msg)
	}
	if payload["receiver"] != "u1" || payload["text"] != "hi" || payload["tracking_data"] != "reply:m1" {
		t.Fatalf("unexpected payload %+v", payload)
	}
	sender, _ := payload["sender"].(map[string]any)
	if sender["name"] != "Bot" {
		t.Fatalf("sender name = %v", sender)
	}
	if _, err := a.SendMessage(context.Background(), adapters.SendRequest{ChatID: "u1", AttachmentName: "x.png"}); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("expected unsupported attachment error, got %v", err)
	}
	if _, err := a.EditMessage(context.Background(), "", "", ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("EditMessage: %v", err)
	}
	if err := a.DeleteMessage(context.Background(), "", ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if _, err := a.ForwardMessage(context.Background(), "", "", ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("ForwardMessage: %v", err)
	}
	if err := a.AddReaction(context.Background(), "", "", ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("AddReaction: %v", err)
	}
	if err := a.RemoveReaction(context.Background(), "", ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("RemoveReaction: %v", err)
	}
	if err := a.MarkAsRead(context.Background(), ""); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("MarkAsRead: %v", err)
	}
	if _, err := a.GetChatMembers(context.Background(), "", 10); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("GetChatMembers: %v", err)
	}
	if _, err := a.GetContacts(context.Background(), 10); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("GetContacts: %v", err)
	}
	if _, _, err := a.DownloadAttachment(context.Background(), "", "", "", 1); !errors.Is(err, adapters.ErrUnsupported) {
		t.Fatalf("DownloadAttachment: %v", err)
	}
}
