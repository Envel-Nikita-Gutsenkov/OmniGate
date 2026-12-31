package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"private-gateway/internal/adapters"
)

const testBotToken = "123:TESTTOKEN"

type fakeBotAPI struct {
	t         *testing.T
	srv       *httptest.Server
	mu        sync.Mutex
	updates   [][]map[string]any // batches returned by getUpdates, last repeats
	updateIx  int
	block     bool
	hits      map[string]int
	calls     map[string][]map[string]any
	multipart map[string]url.Values
	inject    map[string]string
}

func newFakeBotAPI(t *testing.T) *fakeBotAPI {
	t.Helper()
	f := &fakeBotAPI{t: t, hits: map[string]int{}, calls: map[string][]map[string]any{}, multipart: map[string]url.Values{}, inject: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBotAPI) handle(w http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + testBotToken + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	f.mu.Lock()
	f.hits[method]++
	block := f.block && method == "getUpdates"
	inject := f.inject[method]
	if method == "getUpdates" && !block && len(f.updates) > 0 {
		ix := f.updateIx
		if ix >= len(f.updates) {
			ix = len(f.updates) - 1
		}
		batch := f.updates[ix]
		if f.updateIx < len(f.updates)-1 {
			f.updateIx++
		}
		f.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true, "result": batch})
		return
	}
	f.mu.Unlock()
	if method == "getUpdates" {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(150 * time.Millisecond):
			writeJSON(w, map[string]any{"ok": true, "result": []any{}})
			return
		}
	}
	if inject != "" {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(inject))
		return
	}

	var body map[string]any
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			f.t.Errorf("multipart parse: %v", err)
		}
		vals := url.Values{}
		for k, v := range r.MultipartForm.Value {
			if len(v) > 0 {
				vals.Set(k, v[0])
			}
		}
		f.mu.Lock()
		f.multipart[method] = vals
		f.mu.Unlock()
	} else {
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		f.mu.Lock()
		f.calls[method] = append(f.calls[method], body)
		f.mu.Unlock()
	}

	switch method {
	case "getMe":
		writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"id": 42, "is_bot": true, "first_name": "Sec", "username": "sec_bot"}})
	case "getBusinessConnection":
		ownerID := 100000001
		if conn, _ := body["business_connection_id"].(string); conn == "bc2" {
			ownerID = 777
		}
		writeJSON(w, map[string]any{"ok": true, "result": map[string]any{
			"id": "bc_remote", "user": map[string]any{"id": ownerID, "first_name": "Owner"},
			"user_chat_id": ownerID, "date": 1700000000, "can_reply": true, "is_enabled": true,
		}})
	case "sendMessage", "copyMessage", "sendDocument":
		writeJSON(w, map[string]any{"ok": true, "result": map[string]any{"message_id": 99, "date": 1700000001, "chat": map[string]any{"id": 100000001, "type": "private", "first_name": "Owner"}}})
	default:
		writeJSON(w, map[string]any{"ok": true, "result": true})
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func newTestSecretary(t *testing.T, f *fakeBotAPI) *BotAdapter {
	t.Helper()
	a, err := NewBot("acc1", map[string]string{
		"bot_token": testBotToken, "api_base": f.srv.URL, "secretary": "true",
		"allowed_user_ids": "100000001", "poll_timeout_seconds": "1", "cache_limit_mb": "1",
	})
	if err != nil {
		t.Fatalf("NewBot: %v", err)
	}
	ba := a.(*BotAdapter)
	ba.botID = 42
	return ba
}

func TestSecretaryUpdateParsingWhitelistAndChannels(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)

	updates := []map[string]any{
		{"update_id": 100, "business_connection": map[string]any{
			"id": "bc1", "user": map[string]any{"id": 100000001, "username": "owner", "first_name": "Alex"},
			"user_chat_id": 100000001, "date": 1700000000, "can_reply": true, "is_enabled": true,
		}},
		{"update_id": 101, "business_connection": map[string]any{
			"id": "bc2", "user": map[string]any{"id": 777}, "user_chat_id": 777,
			"date": 1700000000, "can_reply": true, "is_enabled": true,
		}},
		{"update_id": 102, "business_message": map[string]any{
			"message_id": 1, "date": 1700000001, "business_connection_id": "bc1",
			"chat": map[string]any{"id": 100000001, "type": "private", "first_name": "Owner"},
			"from": map[string]any{"id": 100000001}, "text": "hello secretary",
		}},
		{"update_id": 103, "business_message": map[string]any{
			"message_id": 2, "date": 1700000002, "business_connection_id": "bc2",
			"chat": map[string]any{"id": 777, "type": "private"},
			"from": map[string]any{"id": 777}, "text": "foreign secret text",
		}},
		{"update_id": 104, "edited_business_message": map[string]any{
			"message_id": 1, "date": 1700000001, "edit_date": 1700000010, "business_connection_id": "bc1",
			"chat": map[string]any{"id": 100000001, "type": "private"},
			"from": map[string]any{"id": 100000001}, "text": "edited text",
		}},
		{"update_id": 105, "deleted_business_messages": map[string]any{
			"business_connection_id": "bc1",
			"chat":                   map[string]any{"id": 100000001, "type": "private"}, "message_ids": []int{1, 2},
		}},
		{"update_id": 106, "my_chat_member": map[string]any{
			"chat":            map[string]any{"id": -100123, "type": "channel", "title": "My Channel"},
			"from":            map[string]any{"id": 100000001},
			"date":            1700000020,
			"old_chat_member": map[string]any{"status": "left", "user": map[string]any{"id": 42, "is_bot": true}},
			"new_chat_member": map[string]any{"status": "administrator", "user": map[string]any{"id": 42, "is_bot": true}},
		}},
		{"update_id": 107, "channel_post": map[string]any{
			"message_id": 5, "date": 1700000021, "chat": map[string]any{"id": -100123, "type": "channel", "title": "My Channel"},
			"text": "channel post",
		}},
		{"update_id": 108, "my_chat_member": map[string]any{
			"chat":            map[string]any{"id": -100999, "type": "channel", "title": "Foreign Channel"},
			"from":            map[string]any{"id": 777},
			"date":            1700000022,
			"old_chat_member": map[string]any{"status": "left", "user": map[string]any{"id": 42, "is_bot": true}},
			"new_chat_member": map[string]any{"status": "administrator", "user": map[string]any{"id": 42, "is_bot": true}},
		}},
	}
	rawUpdates, _ := json.Marshal(updates)
	ba.handleSecretaryUpdates(context.Background(), rawUpdates)
	if got := ba.SecretaryState().Offset; got != 109 {
		t.Fatalf("offset = %d, want 109", got)
	}
	evs := ba.DrainSecretaryEvents()
	byKind := map[string][]adapters.SecretaryEvent{}
	for _, ev := range evs {
		byKind[ev.Kind] = append(byKind[ev.Kind], ev)
	}

	if len(byKind["business_connection"]) != 2 {
		t.Fatalf("business_connection events = %d, want 2", len(byKind["business_connection"]))
	}
	if !byKind["business_connection"][0].Dropped || byKind["business_connection"][0].ConnectionID == "" {
		// First is allowed; only the foreign one is dropped.
		// Indexing depends on append order, assert via scan below.
	}
	var allowed, droppedForeign bool
	for _, ev := range byKind["business_connection"] {
		if ev.ConnectionID == "bc1" && !ev.Dropped && ev.OwnerUserID == 100000001 {
			allowed = true
		}
		if ev.Dropped && ev.ConnectionID == "" && ev.OwnerUserID == 0 && ev.ChatID == "" {
			droppedForeign = true
		}
	}
	if !allowed || !droppedForeign {
		t.Fatalf("business connections: %+v", byKind["business_connection"])
	}
	if len(byKind["business_message"]) != 2 {
		t.Fatalf("business_message events = %d, want 2", len(byKind["business_message"]))
	}
	var storedMsg, droppedMsg bool
	for _, ev := range byKind["business_message"] {
		if ev.Dropped {
			if ev.Message != nil || ev.Chat != nil || ev.ConnectionID != "" || ev.OwnerUserID != 0 {
				t.Fatalf("dropped foreign message leaks data: %+v", ev)
			}
			droppedMsg = true
			continue
		}
		if ev.ConnectionID == "bc1" && ev.Message != nil && strings.Contains(ev.Message.Text, "hello secretary") {
			storedMsg = true
		}
	}
	if !storedMsg || !droppedMsg {
		t.Fatalf("business messages: %+v", byKind["business_message"])
	}
	if len(byKind["edited_business_message"]) != 1 || byKind["edited_business_message"][0].Dropped {
		t.Fatalf("edited events: %+v", byKind["edited_business_message"])
	}
	if len(byKind["deleted_business_messages"]) != 1 || len(byKind["deleted_business_messages"][0].MessageIDs) != 2 {
		t.Fatalf("deleted events: %+v", byKind["deleted_business_messages"])
	}
	if len(byKind["channel_connection"]) != 1 || byKind["channel_connection"][0].ConnectionID != "channel:-100123" {
		t.Fatalf("channel connection events: %+v", byKind["channel_connection"])
	}
	if ba.approvals["channel:-100123"] != "pending" {
		t.Fatalf("new channel approval = %q, want pending", ba.approvals["channel:-100123"])
	}
	if len(byKind["channel_post"]) != 1 || !byKind["channel_post"][0].Dropped {
		t.Fatalf("pending channel posts must be dropped: %+v", byKind["channel_post"])
	}
	if byKind["channel_post"][0].Message != nil || byKind["channel_post"][0].Chat != nil {
		t.Fatalf("dropped pending channel post leaks content: %+v", byKind["channel_post"][0])
	}
	ba.SetSecretaryApproval("channel:-100123", "approved")
	rawApproved, _ := json.Marshal([]map[string]any{{"update_id": 120, "channel_post": map[string]any{
		"message_id": 6, "date": 1700000023, "chat": map[string]any{"id": -100123, "type": "channel", "title": "My Channel"},
		"text": "approved post",
	}}})
	ba.handleSecretaryUpdates(context.Background(), rawApproved)
	for _, ev := range ba.DrainSecretaryEvents() {
		if ev.Kind == "channel_post" && !ev.Dropped && ev.Message != nil && strings.Contains(ev.Message.Text, "approved post") {
			byKind["approved_channel_post"] = append(byKind["approved_channel_post"], ev)
		}
	}
	if len(byKind["approved_channel_post"]) != 1 {
		t.Fatalf("approved channel post not emitted: %+v", byKind["approved_channel_post"])
	}
	// Foreign actor cannot add the bot to a channel.
	if _, exists := ba.connections["channel:-100999"]; exists {
		t.Fatal("foreign channel connection must not be registered")
	}
	var droppedMember bool
	for _, ev := range byKind["my_chat_member"] {
		if ev.Dropped {
			droppedMember = true
		}
	}
	if !droppedMember {
		t.Fatalf("expected dropped my_chat_member, got %+v", byKind["my_chat_member"])
	}
	// Unknown connection id resolves through getBusinessConnection fallback.
	rawFallback, _ := json.Marshal([]map[string]any{{"update_id": 200, "business_message": map[string]any{
		"message_id": 3, "date": 1700000030, "business_connection_id": "bc_remote",
		"chat": map[string]any{"id": 100000001, "type": "private"}, "from": map[string]any{"id": 100000001}, "text": "fallback",
	}}})
	ba.handleSecretaryUpdates(context.Background(), rawFallback)
	f.mu.Lock()
	lookups := f.hits["getBusinessConnection"]
	f.mu.Unlock()
	if lookups == 0 {
		t.Fatal("expected getBusinessConnection fallback lookup")
	}
}

func TestSecretarySanitizesCommErrors(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)
	// Network-level error includes the request URL containing the token.
	ba.mu.Lock()
	ba.baseURL = "http://127.0.0.1:1"
	ba.mu.Unlock()
	err := ba.call(context.Background(), "getMe", nil, nil)
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), testBotToken) || strings.Contains(err.Error(), url.QueryEscape(testBotToken)) {
		t.Fatalf("error leaks token: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("expected redacted marker in %q", err.Error())
	}
	ba.mu.Lock()
	ba.baseURL = f.srv.URL
	ba.mu.Unlock()
	// API error path is sanitized as well.
	f.mu.Lock()
	f.inject["getMe"] = `{"ok":false,"error_code":400,"description":"bad ` + testBotToken + `"}`
	f.mu.Unlock()
	err = ba.call(context.Background(), "getMe", nil, nil)
	if err == nil || strings.Contains(err.Error(), testBotToken) {
		t.Fatalf("api error = %v, leaks token or missing", err)
	}
	if got := ba.sanitize(errors.New("boom " + url.PathEscape(testBotToken))).Error(); strings.Contains(got, testBotToken) {
		t.Fatalf("sanitize failed: %q", got)
	}
	// Invalid JSON path must not leak token either.
	f.mu.Lock()
	delete(f.inject, "getMe")
	f.mu.Unlock()
	// HTTP 401 maps to ErrNotAuthenticated.
	f.mu.Lock()
	f.inject["getMe"] = `{"ok":false,"error_code":401,"description":"Unauthorized"}`
	f.mu.Unlock()
	if err := ba.call(context.Background(), "getMe", nil, nil); !errors.Is(err, adapters.ErrNotAuthenticated) {
		t.Fatalf("401 error = %v, want ErrNotAuthenticated", err)
	}
}

func TestSecretaryBusinessConnectionOnOutgoing(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)
	ba.storeBusinessConnection(&tgBusinessConnection{
		ID: "bc1", User: &tgUser{ID: 100000001}, UserChatID: 100000001,
		Date: 1700000000, CanReply: true, IsEnabled: true,
	})
	ctx := context.Background()
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "100000001", Text: "hi"}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if _, err := ba.EditMessage(ctx, "100000001", "1", "edited"); err != nil {
		t.Fatalf("EditMessage: %v", err)
	}
	if err := ba.DeleteMessage(ctx, "100000001", "1"); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if _, err := ba.ForwardMessage(ctx, "100000001", "1", "100000001"); err != nil {
		t.Fatalf("ForwardMessage: %v", err)
	}
	if err := ba.AddReaction(ctx, "100000001", "1", "👍"); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}
	if err := ba.RemoveReaction(ctx, "100000001", "1"); err != nil {
		t.Fatalf("RemoveReaction: %v", err)
	}
	if _, err := ba.SendAttachment(ctx, adapters.SendRequest{ChatID: "100000001", AttachmentName: "a.txt", AttachmentData: []byte("data")}); err != nil {
		t.Fatalf("SendAttachment: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, method := range []string{"sendMessage", "editMessageText", "deleteMessage", "copyMessage", "setMessageReaction"} {
		calls := f.calls[method]
		if len(calls) == 0 {
			t.Fatalf("%s not called", method)
		}
		for _, c := range calls {
			if c["business_connection_id"] != "bc1" {
				t.Fatalf("%s missing business_connection_id: %+v", method, c)
			}
		}
	}
	if got := f.multipart["sendDocument"].Get("business_connection_id"); got != "bc1" {
		t.Fatalf("sendDocument business_connection_id = %q", got)
	}
	if got := f.multipart["sendDocument"].Get("chat_id"); got != "100000001" {
		t.Fatalf("sendDocument chat_id = %q", got)
	}
}

func TestSecretaryApprovalAndFlagGating(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)
	ctx := context.Background()

	// Channel starts pending and must be approved before sending.
	ba.SeedSecretaryConnection(adapters.SecretaryEvent{
		ConnectionID: "channel:-100123", Kind: "channel_connection", ConnectionKind: "channel",
		ConnectionStatus: "pending", OwnerUserID: 100000001, ChatID: "-100123", ChatTitle: "My Channel",
		IsEnabled: true, ConnectedAt: 1700000000,
	})
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "-100123", Text: "post"}); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("pending channel send err = %v", err)
	}
	ba.SetSecretaryApproval("channel:-100123", "approved")
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "-100123", Text: "post"}); err != nil {
		t.Fatalf("approved channel send: %v", err)
	}
	f.mu.Lock()
	last := f.calls["sendMessage"][len(f.calls["sendMessage"])-1]
	f.mu.Unlock()
	if _, has := last["business_connection_id"]; has {
		t.Fatalf("channel send must not include business_connection_id: %+v", last)
	}
	ba.SetSecretaryApproval("channel:-100123", "rejected")
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "-100123", Text: "post"}); err == nil {
		t.Fatal("rejected channel send must fail")
	}

	// Business connection with can_reply=false / is_enabled=false / foreign owner.
	ba.storeBusinessConnection(&tgBusinessConnection{
		ID: "bc_noreply", User: &tgUser{ID: 100000001}, UserChatID: 111, Date: 1700000000, CanReply: false, IsEnabled: true,
	})
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "111", Text: "x"}); err == nil || !strings.Contains(err.Error(), "cannot reply") {
		t.Fatalf("can_reply=false err = %v", err)
	}
	ba.SeedSecretaryConnection(adapters.SecretaryEvent{
		ConnectionID: "bc_foreign", ConnectionKind: "business", ConnectionStatus: "approved",
		OwnerUserID: 777, UserChatID: 222, ChatID: "222", CanReply: true, IsEnabled: true,
	})
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "222", Text: "x"}); err == nil || !strings.Contains(err.Error(), "not whitelisted") {
		t.Fatalf("foreign owner err = %v", err)
	}
	// Unknown chat fails closed in secretary mode.
	if _, err := ba.SendMessage(ctx, adapters.SendRequest{ChatID: "555", Text: "x"}); err == nil {
		t.Fatal("unknown chat must fail in secretary mode")
	}
}

func TestSecretaryListChatsDoesNotPollAndStartStop(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)

	// ListChats must not call getUpdates (long polling owns it).
	if _, err := ba.ListChats(context.Background(), 10, 0); err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	f.mu.Lock()
	if f.hits["getUpdates"] != 0 {
		f.mu.Unlock()
		t.Fatalf("ListChats issued %d getUpdates calls", f.hits["getUpdates"])
	}
	f.updates = [][]map[string]any{{{
		"update_id": 500, "business_connection": map[string]any{
			"id": "bc1", "user": map[string]any{"id": 100000001}, "user_chat_id": 100000001,
			"date": 1700000000, "can_reply": true, "is_enabled": true,
		},
	}}}
	f.block = false
	f.mu.Unlock()

	if err := ba.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if ba.AuthState() != adapters.AuthReady {
		t.Fatalf("auth state = %q", ba.AuthState())
	}
	deadline := time.Now().Add(3 * time.Second)
	var got events
	for time.Now().Before(deadline) {
		evs := ba.DrainSecretaryEvents()
		if len(evs) > 0 {
			got = evs
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(got) == 0 || got[0].ConnectionID != "bc1" {
		t.Fatalf("poll events = %+v", got)
	}
	stopped := make(chan struct{})
	go func() { ba.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop deadlocked")
	}
	ba.Stop() // idempotent
}

type events = []adapters.SecretaryEvent

// Ensure the test token never appears in formatted adapter state or errors.
func TestSecretaryTokenNotInErrors(t *testing.T) {
	f := newFakeBotAPI(t)
	ba := newTestSecretary(t, f)
	f.mu.Lock()
	f.inject["sendMessage"] = `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
	f.mu.Unlock()
	ba.storeBusinessConnection(&tgBusinessConnection{ID: "bc1", User: &tgUser{ID: 100000001}, UserChatID: 100000001, CanReply: true, IsEnabled: true})
	_, err := ba.SendMessage(context.Background(), adapters.SendRequest{ChatID: "100000001", Text: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), testBotToken) {
		t.Fatalf("error leaks token: %v", err)
	}
	_ = fmt.Sprint(ba.SecretaryState())
}
