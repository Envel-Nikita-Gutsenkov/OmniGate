package mock

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
)

func newAdapter(t *testing.T) *Adapter {
	t.Helper()
	a, err := New("acct-1", nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a.(*Adapter)
}

func TestStartStopAuthAndHealth(t *testing.T) {
	a := newAdapter(t)
	ctx := context.Background()
	if a.Messenger() != "mock" {
		t.Fatalf("unexpected messenger: %q", a.Messenger())
	}
	if a.AuthState() != adapters.AuthUnauthenticated {
		t.Fatalf("unexpected initial auth: %q", a.AuthState())
	}
	if err := a.HealthCheck(ctx); !errors.Is(err, adapters.ErrNotAuthenticated) {
		t.Fatalf("expected not authenticated, got %v", err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if a.AuthState() != adapters.AuthReady || a.HealthCheck(ctx) != nil {
		t.Fatal("adapter should be ready after start")
	}
	if len(a.Capabilities()) == 0 {
		t.Fatal("capabilities should be advertised")
	}
	info, err := a.GetAccountInfo(ctx)
	if err != nil || info.ID != "acct-1" || info.Messenger != "mock" {
		t.Fatalf("GetAccountInfo: %#v %v", info, err)
	}
	if err := a.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if a.AuthState() != adapters.AuthUnauthenticated {
		t.Fatal("logout should reset auth state")
	}
}

func TestListAndGetChats(t *testing.T) {
	a := newAdapter(t)
	ctx := context.Background()
	chats, err := a.ListChats(ctx, 2, 0)
	if err != nil || len(chats) != 2 {
		t.Fatalf("ListChats: %d %v", len(chats), err)
	}
	if chats[0].AccountID != "acct-1" || chats[0].Messenger != "mock" {
		t.Fatalf("missing derived metadata: %#v", chats[0])
	}
	if empty, err := a.ListChats(ctx, 20, 100); err != nil || len(empty) != 0 {
		t.Fatalf("out-of-range page: %#v %v", empty, err)
	}
	if all, _ := a.ListChats(ctx, 0, -1); len(all) != 5 {
		t.Fatalf("default limit should return all chats, got %d", len(all))
	}
	chat, err := a.GetChat(ctx, "chat-work")
	if err != nil || chat.Title != "Work Team" {
		t.Fatalf("GetChat: %#v %v", chat, err)
	}
	if _, err := a.GetChat(ctx, "missing"); err == nil {
		t.Fatal("expected missing chat error")
	}
	if err := a.MarkAsRead(ctx, "chat-work"); err != nil {
		t.Fatalf("MarkAsRead: %v", err)
	}
	chats, _ = a.ListChats(ctx, 1, 0)
	if chats[0].UnreadCount != 0 {
		t.Fatalf("expected unread count to reset: %#v", chats[0])
	}
	ids := a.SortedChatIDs()
	if len(ids) != 5 || !strings.HasPrefix(ids[0], "chat-") {
		t.Fatalf("SortedChatIDs: %#v", ids)
	}
}

func TestHistorySearchAndPagination(t *testing.T) {
	a := newAdapter(t)
	ctx := context.Background()
	msgs, err := a.GetHistory(ctx, adapters.HistoryRequest{ChatID: "chat-work", Limit: 5})
	if err != nil || len(msgs) != 5 {
		t.Fatalf("GetHistory: %d %v", len(msgs), err)
	}
	if msgs[0].ID != "120" {
		t.Fatalf("history must be newest-first, got %#v", msgs[0])
	}
	older, err := a.GetHistory(ctx, adapters.HistoryRequest{ChatID: "chat-work", BeforeID: "120", Limit: 3})
	if err != nil || len(older) != 3 || older[0].ID != "119" {
		t.Fatalf("BeforeID pagination: %#v %v", older, err)
	}
	found, err := a.SearchMessages(ctx, adapters.HistoryRequest{ChatID: "chat-work", Query: "message 42 ", Limit: 10})
	if err != nil || len(found) != 1 || found[0].ID != "42" {
		t.Fatalf("SearchMessages: %#v %v", found, err)
	}
	none, err := a.SearchMessages(ctx, adapters.HistoryRequest{ChatID: "chat-work", Query: "zzz-no-match"})
	if err != nil || len(none) != 0 {
		t.Fatalf("unexpected search result: %#v %v", none, err)
	}
	now := time.Now()
	recent, err := a.GetHistory(ctx, adapters.HistoryRequest{ChatID: "chat-work", DateFrom: now.Add(-10 * time.Minute), DateTo: now, Limit: 100})
	if err != nil || len(recent) == 0 {
		t.Fatalf("date filter failed: %d %v", len(recent), err)
	}
	for _, m := range recent {
		if m.Date < now.Add(-10*time.Minute).Unix() || m.Date > now.Unix() {
			t.Fatalf("message outside date range: %#v", m)
		}
	}
}

func TestMessageCRUDAndAttachments(t *testing.T) {
	a := newAdapter(t)
	ctx := context.Background()
	msg, err := a.GetMessage(ctx, "chat-work", "15")
	if err != nil || len(msg.Attachments) != 1 {
		t.Fatalf("GetMessage with attachment: %#v %v", msg, err)
	}
	if _, err := a.GetMessage(ctx, "chat-work", "9999"); err == nil {
		t.Fatal("expected missing message error")
	}
	sent, err := a.SendMessage(ctx, adapters.SendRequest{
		ChatID: "chat-new", Text: "hello", ReplyToID: "1", TopicID: "topic",
		AttachmentName: "a.txt", AttachmentMime: "text/plain", AttachmentData: []byte("abc"),
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if sent.ID != "121" || !sent.IsOutgoing || len(sent.Attachments) != 1 || sent.Attachments[0].SizeBytes != 3 {
		t.Fatalf("unexpected sent message: %#v", sent)
	}
	if _, err := a.SendMessage(ctx, adapters.SendRequest{ChatID: "chat-work", Text: "scheduled", ScheduledAt: 123}); err != nil {
		t.Fatalf("scheduled send: %v", err)
	}
	edited, err := a.EditMessage(ctx, "chat-new", sent.ID, "edited")
	if err != nil || edited.Text != "edited" || edited.EditDate == 0 {
		t.Fatalf("EditMessage: %#v %v", edited, err)
	}
	if _, err := a.EditMessage(ctx, "chat-new", "missing", "x"); err == nil {
		t.Fatal("expected edit error")
	}
	if err := a.DeleteMessage(ctx, "chat-new", sent.ID); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	if err := a.DeleteMessage(ctx, "chat-new", sent.ID); err == nil {
		t.Fatal("expected delete error for missing message")
	}
	fwd, err := a.ForwardMessage(ctx, "chat-work", "10", "chat-target")
	if err != nil || fwd.Text == "" {
		t.Fatalf("ForwardMessage: %#v %v", fwd, err)
	}
	if err := a.AddReaction(ctx, "chat-work", "10", "👍"); err != nil {
		t.Fatalf("AddReaction: %v", err)
	}
	got, _ := a.GetMessage(ctx, "chat-work", "10")
	if len(got.Reactions) != 1 || got.Reactions[0].Emoji != "👍" {
		t.Fatalf("reaction not stored: %#v", got.Reactions)
	}
	if err := a.RemoveReaction(ctx, "chat-work", "10"); err != nil {
		t.Fatalf("RemoveReaction: %v", err)
	}
	if err := a.AddReaction(ctx, "chat-work", "missing", "x"); err == nil {
		t.Fatal("expected reaction error")
	}
	data, att, err := a.DownloadAttachment(ctx, "chat-work", "15", "att-15", 1000)
	if err != nil || string(data) != "mock attachment data" || att.ID != "att-15" {
		t.Fatalf("DownloadAttachment: %q %#v %v", data, att, err)
	}
}

func TestMembersContactsAndRateLimit(t *testing.T) {
	a := newAdapter(t)
	ctx := context.Background()
	members, err := a.GetChatMembers(ctx, "chat-work", 10)
	if err != nil || len(members) != 2 {
		t.Fatalf("GetChatMembers: %#v %v", members, err)
	}
	contacts, err := a.GetContacts(ctx, 10)
	if err != nil || len(contacts) != 1 {
		t.Fatalf("GetContacts: %#v %v", contacts, err)
	}

	a.SetRateLimit(time.Minute, "list_chats")
	_, err = a.ListChats(ctx, 5, 0)
	var rl *adapters.RateLimitError
	if !errors.As(err, &rl) || rl.Operation != "list_chats" {
		t.Fatalf("expected rate limit, got %v", err)
	}
	a.ClearRateLimit()
	if _, err := a.ListChats(ctx, 5, 0); err != nil {
		t.Fatalf("rate limit was not cleared: %v", err)
	}

	a.SetFailSend(true)
	_, err = a.SendMessage(ctx, adapters.SendRequest{ChatID: "chat-work", Text: "x"})
	if !errors.As(err, &rl) || rl.Operation != "send_message" {
		t.Fatalf("expected injected send failure, got %v", err)
	}
	a.SetFailSend(false)

	ops := a.UpstreamOps()
	if ops["list_chats"] == 0 || ops["send_message"] == 0 || ops["ratelimit"] == 0 {
		t.Fatalf("unexpected operation counters: %#v", ops)
	}
	a.ResetOps()
	if len(a.UpstreamOps()) != 0 {
		t.Fatal("ResetOps must clear counters")
	}
}

func TestNewWithInitialRateLimitConfig(t *testing.T) {
	raw, err := New("acct-2", map[string]string{"rate_limit_ms": "60000"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	a := raw.(*Adapter)
	_, err = a.GetChat(context.Background(), "chat-work")
	var rl *adapters.RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("expected initial rate limit, got %v", err)
	}
}
