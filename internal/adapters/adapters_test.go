package adapters

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestChatKindNormalization(t *testing.T) {
	cases := map[string]string{
		"private": "private", "USER": "private", "dm": "private", "personal": "private", "bot": "private", "bot_chat": "private",
		"group": "group", "supergroup": "group", "basic_group": "group", "multichat": "group", "multi_chat": "group",
		"channel": "channel", "CHANNEL": "channel",
		"saved": "saved", "saved_messages": "saved", "self": "saved",
		"secret": "secret",
		"":       "chat", "unknown": "chat",
	}
	for input, want := range cases {
		if got := ChatKind(input); got != want {
			t.Errorf("ChatKind(%q) = %q, want %q", input, got, want)
		}
	}
	if !IsGroupKind("group") || IsGroupKind("channel") {
		t.Fatal("IsGroupKind mismatch")
	}
}

func TestNormalizeChatKind(t *testing.T) {
	cases := map[string]string{
		"any": "", "all": "", "": "", "groups": "group",
		"private": "private", "group": "group", "channel": "channel", "saved": "saved", "secret": "secret",
		"supergroup": "group", "user": "private", "weird": "chat",
	}
	for input, want := range cases {
		if got := NormalizeChatKind(input); got != want {
			t.Errorf("NormalizeChatKind(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestChatRefreshDerived(t *testing.T) {
	c := Chat{Type: "SuperGroup"}
	c.RefreshDerived()
	if c.Kind != "group" || !c.IsGroup {
		t.Fatalf("unexpected derived fields: %#v", c)
	}
	p := Chat{Type: "private"}
	p.RefreshDerived()
	if p.Kind != "private" || p.IsGroup {
		t.Fatalf("unexpected private fields: %#v", p)
	}
}

func TestBusinessConnectionContext(t *testing.T) {
	ctx := context.Background()
	if got := BusinessConnectionIDFromContext(ctx); got != "" {
		t.Fatalf("unexpected id: %q", got)
	}
	if got := BusinessConnectionIDFromContext(nil); got != "" {
		t.Fatalf("nil context: %q", got)
	}
	if got := WithBusinessConnectionID(ctx, ""); got != ctx {
		t.Fatal("empty id must return original context")
	}
	ctx = WithBusinessConnectionID(ctx, "bc-1")
	if got := BusinessConnectionIDFromContext(ctx); got != "bc-1" {
		t.Fatalf("got %q", got)
	}
}

func TestRateLimitError(t *testing.T) {
	err := &RateLimitError{Operation: "send", RetryAfter: 2 * time.Second}
	if got := err.Error(); got != "rate limited on send; retry after 2s" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestBaseAdapterDefaults(t *testing.T) {
	var a BaseAdapter
	ctx := context.Background()
	if _, err := a.GetAccountInfo(ctx); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetAccountInfo: %v", err)
	}
	if _, err := a.ListChats(ctx, 1, 0); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ListChats: %v", err)
	}
	if _, err := a.GetChat(ctx, "c"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetChat: %v", err)
	}
	if _, err := a.GetHistory(ctx, HistoryRequest{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetHistory: %v", err)
	}
	if _, err := a.SearchMessages(ctx, HistoryRequest{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SearchMessages: %v", err)
	}
	if _, err := a.GetMessage(ctx, "c", "m"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetMessage: %v", err)
	}
	if _, err := a.SendMessage(ctx, SendRequest{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SendMessage: %v", err)
	}
	if _, err := a.EditMessage(ctx, "c", "m", "t"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("EditMessage: %v", err)
	}
	if err := a.DeleteMessage(ctx, "c", "m"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("DeleteMessage: %v", err)
	}
	if _, err := a.ForwardMessage(ctx, "c", "m", "d"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ForwardMessage: %v", err)
	}
	if err := a.AddReaction(ctx, "c", "m", "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("AddReaction: %v", err)
	}
	if err := a.RemoveReaction(ctx, "c", "m"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("RemoveReaction: %v", err)
	}
	if err := a.MarkAsRead(ctx, "c"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("MarkAsRead: %v", err)
	}
	if _, err := a.GetChatMembers(ctx, "c", 1); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetChatMembers: %v", err)
	}
	if _, err := a.GetContacts(ctx, 1); !errors.Is(err, ErrUnsupported) {
		t.Errorf("GetContacts: %v", err)
	}
	if _, _, err := a.DownloadAttachment(ctx, "c", "m", "a", 1); !errors.Is(err, ErrUnsupported) {
		t.Errorf("DownloadAttachment: %v", err)
	}
	if err := a.Logout(ctx); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Logout: %v", err)
	}
	if err := a.HealthCheck(ctx); err != nil {
		t.Errorf("HealthCheck: %v", err)
	}
}

type stubAdapter struct{ BaseAdapter }

func (s *stubAdapter) Messenger() string           { return "mock" }
func (s *stubAdapter) Capabilities() Capabilities  { return Capabilities{} }
func (s *stubAdapter) Start(context.Context) error { return nil }
func (s *stubAdapter) Stop()                       {}
func (s *stubAdapter) AuthState() AuthState        { return AuthUnauthenticated }

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	if r.Has("mock") || len(r.Messengers()) != 0 {
		t.Fatal("registry must start empty")
	}
	if _, err := r.Create("mock", "a", nil); err == nil {
		t.Fatal("unknown messenger must fail")
	}
	var gotAccount string
	r.Register("mock", func(accountID string, cfg map[string]string) (Adapter, error) {
		gotAccount = accountID
		a := &stubAdapter{}
		return a, nil
	})
	if !r.Has("mock") || len(r.Messengers()) != 1 || r.Messengers()[0] != "mock" {
		t.Fatal("registration not reflected")
	}
	if _, err := r.Create("mock", "acct-1", nil); err != nil || gotAccount != "acct-1" {
		t.Fatalf("Create: %v %q", err, gotAccount)
	}
}
