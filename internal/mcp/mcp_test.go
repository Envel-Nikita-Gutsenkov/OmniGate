package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
	"private-gateway/internal/storage"
)

type mcpTestEnv struct {
	t     *testing.T
	ctx   context.Context
	svc   *core.Service
	srv   *Server
	cfg   config.Config
	acct  core.Account
	admin core.Identity
	mock  *mock.Adapter
}

func newMCPTestEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Scheduler.RefreshIntervalSeconds = 1
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := adapters.NewRegistry()
	reg.Register("mock", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return mock.New(accountID, c)
	})
	svc, err := core.New(cfg, store, reg)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	ctx := context.Background()
	acct, err := svc.CreateAccount(ctx, "mock", "MCP Test Account", nil)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	a, err := svc.GetAdapter(acct.ID)
	if err != nil {
		t.Fatalf("get adapter: %v", err)
	}
	ma, ok := a.(*mock.Adapter)
	if !ok {
		t.Fatalf("adapter is %T, want *mock.Adapter", a)
	}
	admin := core.Identity{ID: "admin", Name: "admin", IsAdmin: true, Policy: policies.AdminPolicy()}
	return &mcpTestEnv{t: t, ctx: ctx, svc: svc, srv: New(svc, cfg), cfg: cfg, acct: acct, admin: admin, mock: ma}
}

func mcpAllowAllPolicy() *policies.Policy {
	perms := make(map[string]policies.Decision, len(policies.KnownPermissions))
	for _, op := range policies.KnownPermissions {
		perms[op] = policies.Allow
	}
	p := &policies.Policy{
		Version:     1,
		Enabled:     true,
		Permissions: perms,
		Limits: policies.Limits{
			MessagesPerRequest: 50, HistoryDays: 0, RequestsPerMinute: 120, MaximumAttachmentMB: 64,
		},
		CacheMode: "manual_refresh",
	}
	p.Normalize()
	return p
}

func (e *mcpTestEnv) createClient(name string, p *policies.Policy) core.Identity {
	e.t.Helper()
	_, token, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: name, Policy: p})
	if err != nil {
		e.t.Fatalf("create client: %v", err)
	}
	id, err := e.svc.AuthenticateClient(e.ctx, token)
	if err != nil {
		e.t.Fatalf("authenticate client: %v", err)
	}
	return id
}

func (e *mcpTestEnv) seedChats() {
	e.t.Helper()
	if _, err := e.svc.ListChats(e.ctx, e.admin, e.acct.ID, 100, 0, true); err != nil {
		e.t.Fatalf("seed chats: %v", err)
	}
	for _, chatID := range []string{"chat-work", "chat-family", "chat-news"} {
		if _, err := e.svc.GetMessages(e.ctx, e.admin, e.acct.ID, core.MessageQuery{ChatID: chatID, Refresh: true}); err != nil {
			e.t.Fatalf("seed messages %s: %v", chatID, err)
		}
	}
}

func (e *mcpTestEnv) call(id core.Identity, name string, args map[string]any) (map[string]any, error) {
	e.t.Helper()
	return e.srv.callTool(e.ctx, id, name, args)
}

func messagesOf(t *testing.T, res map[string]any) []map[string]any {
	t.Helper()
	raw, ok := res["messages"]
	if !ok {
		t.Fatalf("result missing messages: %+v", res)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal messages: %v", err)
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}
	return out
}

func TestToolCatalogMetadata(t *testing.T) {
	if len(tools) < 30 {
		t.Fatalf("expected full tool set, got %d", len(tools))
	}
	seenProfile := false
	for _, entry := range toolCatalog() {
		name, _ := entry["name"].(string)
		if name == "" {
			t.Fatal("tool without name")
		}
		desc, _ := entry["description"].(string)
		if strings.TrimSpace(desc) == "" {
			t.Errorf("%s: empty description", name)
		}
		title, _ := entry["title"].(string)
		if strings.TrimSpace(title) == "" {
			t.Errorf("%s: empty title", name)
		}
		ann, ok := entry["annotations"].(map[string]any)
		if !ok {
			t.Errorf("%s: missing annotations", name)
			continue
		}
		for _, key := range []string{"readOnlyHint", "destructiveHint", "openWorldHint"} {
			if _, present := ann[key]; !present {
				t.Errorf("%s: annotation %s missing", name, key)
			}
		}
		schema, ok := entry["inputSchema"].(map[string]any)
		if !ok || schema["type"] != "object" {
			t.Errorf("%s: invalid inputSchema", name)
		}
		if name == "get_profile" {
			seenProfile = true
			meta, _ := entry["_meta"].(map[string]any)
			if meta == nil || meta["openai/profile"] != true {
				t.Errorf("get_profile missing openai/profile meta: %+v", entry["_meta"])
			}
			if ann["readOnlyHint"] != true {
				t.Errorf("get_profile readOnlyHint = %v", ann["readOnlyHint"])
			}
		}
		if name == "delete_message" && ann["destructiveHint"] != true {
			t.Errorf("delete_message destructiveHint = %v", ann["destructiveHint"])
		}
	}
	if !seenProfile {
		t.Fatal("profile tool not registered")
	}
	for _, name := range []string{"get_messages", "search_messages", "list_chats"} {
		var found bool
		for _, entry := range toolCatalog() {
			if entry["name"] == name {
				found = true
				if _, ok := entry["outputSchema"]; !ok {
					t.Errorf("%s: missing outputSchema", name)
				}
			}
		}
		if !found {
			t.Errorf("%s: tool missing", name)
		}
	}
}

func TestInitializeInstructions(t *testing.T) {
	e := newMCPTestEnv(t)
	client := e.createClient("init-client", mcpAllowAllPolicy())
	raw := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	out := e.srv.HandleRPC(e.ctx, client, raw)
	text := string(out)
	for _, want := range []string{"get_profile", "period", "untrusted"} {
		if !strings.Contains(text, want) {
			t.Errorf("initialize response missing %q: %s", want, text)
		}
	}
}

func TestResolveRelativeRange(t *testing.T) {
	now := time.Date(2026, 12, 26, 15, 30, 0, 0, time.UTC)
	cases := []struct {
		period string
		hours  int
		days   int
		from   time.Time
		to     time.Time
	}{
		{"today", 0, 0, time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC), now},
		{"yesterday", 0, 0, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)},
		{"last_24h", 0, 0, now.Add(-24 * time.Hour), now},
		{"last_day", 0, 0, now.Add(-24 * time.Hour), now},
		{"last_7_days", 0, 0, now.Add(-7 * 24 * time.Hour), now},
		{"last_week", 0, 0, now.Add(-7 * 24 * time.Hour), now},
		{"last_30_days", 0, 0, now.Add(-30 * 24 * time.Hour), now},
		{"last_90_days", 0, 0, now.Add(-90 * 24 * time.Hour), now},
		{"36h", 0, 0, now.Add(-36 * time.Hour), now},
		{"2d", 0, 0, now.Add(-48 * time.Hour), now},
		{"2w", 0, 0, now.Add(-14 * 24 * time.Hour), now},
		{"", 6, 0, now.Add(-6 * time.Hour), now},
		{"", 0, 3, now.Add(-72 * time.Hour), now},
	}
	for _, tc := range cases {
		from, to, used, err := resolveRelativeRange(now, tc.period, tc.hours, tc.days)
		if err != nil {
			t.Fatalf("%q: unexpected error: %v", tc.period, err)
		}
		if !used {
			t.Fatalf("%q: expected used=true", tc.period)
		}
		if !from.Equal(tc.from) || !to.Equal(tc.to) {
			t.Errorf("%q: got [%s, %s], want [%s, %s]", tc.period, from, to, tc.from, tc.to)
		}
	}
	if _, _, used, err := resolveRelativeRange(now, "", 0, 0); err != nil || used {
		t.Errorf("empty period: used=%v err=%v", used, err)
	}
	for _, bad := range []struct {
		period      string
		hours, days int
	}{
		{"last_7_days", 4, 0},
		{"nonsense", 0, 0},
		{"-2d", 0, 0},
		{"0d", 0, 0},
		{"5x", 0, 0},
	} {
		if _, _, _, err := resolveRelativeRange(now, bad.period, bad.hours, bad.days); err == nil {
			t.Errorf("expected error for period=%q hours=%d days=%d", bad.period, bad.hours, bad.days)
		}
	}
}

func TestGetMessagesAcrossChatsFiltersAndRange(t *testing.T) {
	e := newMCPTestEnv(t)
	e.seedChats()
	client := e.createClient("reader", mcpAllowAllPolicy())

	res, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"period":     "last_24h",
		"chat_kind":  "group",
		"limit":      50,
	})
	if err != nil {
		t.Fatalf("get_messages across chats: %v", err)
	}
	if res["scope"] != "account" {
		t.Errorf("scope = %v, want account", res["scope"])
	}
	if res["range_from"] == nil || res["range_to"] == nil {
		t.Errorf("missing range_from/range_to: %+v", res)
	}
	if n, _ := res["count"].(int); n == 0 {
		t.Fatalf("expected messages, got %+v", res)
	}
	if n, _ := res["chats_scanned"].(int); n == 0 {
		t.Errorf("chats_scanned = %v, want > 0", res["chats_scanned"])
	}
	for _, m := range messagesOf(t, res) {
		if m["chat_id"] != "chat-work" && m["chat_id"] != "chat-project" {
			t.Errorf("got message from non-group chat %v", m["chat_id"])
		}
	}

	// Kind filter plus chat_query narrows to a single conversation.
	res, err = e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"chat_kind":  "private",
		"chat_query": "anna",
		"limit":      5,
	})
	if err != nil {
		t.Fatalf("get_messages private anna: %v", err)
	}
	msgs := messagesOf(t, res)
	if len(msgs) == 0 {
		t.Fatal("expected private messages")
	}
	for _, m := range msgs {
		if m["chat_id"] != "chat-family" {
			t.Errorf("unexpected chat %v", m["chat_id"])
		}
	}

	// search_messages works account-wide too.
	res, err = e.call(client, "search_messages", map[string]any{
		"account_id": e.acct.ID,
		"query":      "Mock message 110",
		"limit":      50,
	})
	if err != nil {
		t.Fatalf("search_messages across chats: %v", err)
	}
	searchMsgs := messagesOf(t, res)
	seenChats := map[string]bool{}
	for _, m := range searchMsgs {
		seenChats[m["chat_id"].(string)] = true
	}
	if len(seenChats) < 2 {
		t.Errorf("expected search across multiple chats, got %v", seenChats)
	}
}

func TestGetMessagesAcrossChatsRespectsPolicy(t *testing.T) {
	e := newMCPTestEnv(t)
	e.seedChats()

	p := mcpAllowAllPolicy()
	p.AllowedChats = []string{"chat-work"}
	p.DeniedChats = []string{"chat-family"}
	client := e.createClient("scoped-reader", p)

	res, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"limit":      50,
	})
	if err != nil {
		t.Fatalf("get_messages scoped: %v", err)
	}
	msgs := messagesOf(t, res)
	if len(msgs) == 0 {
		t.Fatal("expected messages from allowed chat")
	}
	for _, m := range msgs {
		if m["chat_id"] != "chat-work" {
			t.Errorf("leaked message from %v", m["chat_id"])
		}
	}

	// Account-wide refresh is rejected rather than silently ignored.
	if _, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"refresh":    true,
	}); err == nil || !strings.Contains(err.Error(), "chat_id") {
		t.Fatalf("expected refresh rejection, got %v", err)
	}

	// Explicit single-chat request to a denied chat must fail.
	if _, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"chat_id":    "chat-family",
	}); err == nil {
		t.Fatal("expected denied chat request to fail")
	}
}

func TestGetMessagesHistoryDaysEnforcedForRelativePeriod(t *testing.T) {
	e := newMCPTestEnv(t)
	e.seedChats()
	p := mcpAllowAllPolicy()
	p.Limits.HistoryDays = 1
	client := e.createClient("short-history", p)

	_, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"period":     "last_7_days",
	})
	if err == nil || !strings.Contains(err.Error(), "history_days") {
		t.Fatalf("expected history_days denial, got %v", err)
	}

	// A range inside the allowed window still works.
	if _, err := e.call(client, "get_messages", map[string]any{
		"account_id": e.acct.ID,
		"period":     "last_24h",
	}); err != nil {
		t.Fatalf("last_24h should be allowed: %v", err)
	}
}

func TestMessageToolArgsNotMutated(t *testing.T) {
	e := newMCPTestEnv(t)
	e.seedChats()
	client := e.createClient("args-check", mcpAllowAllPolicy())

	args := map[string]any{"account_id": e.acct.ID, "limit": 5}
	if _, err := e.call(client, "get_pinned_messages", args); err != nil {
		t.Fatalf("get_pinned_messages: %v", err)
	}
	if _, mutated := args["pinned"]; mutated {
		t.Fatal("get_pinned_messages mutated caller args map")
	}
	if len(args) != 2 {
		t.Fatalf("args map changed: %+v", args)
	}
	if _, err := e.call(client, "get_recent_messages", args); err != nil {
		t.Fatalf("get_recent_messages: %v", err)
	}
	if len(args) != 2 {
		t.Fatalf("get_recent_messages changed args: %+v", args)
	}
}

func TestGetProfileTool(t *testing.T) {
	e := newMCPTestEnv(t)
	client := e.createClient("profile-client", mcpAllowAllPolicy())
	res, err := e.call(client, "get_profile", map[string]any{})
	if err != nil {
		t.Fatalf("get_profile: %v", err)
	}
	if res["client_id"] != client.ID {
		t.Errorf("client_id = %v, want %v", res["client_id"], client.ID)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), "token") || strings.Contains(string(raw), "secret") {
		t.Errorf("profile leaks credentials: %s", raw)
	}
	accounts, _ := res["accounts"].([]map[string]any)
	if len(accounts) != 1 {
		t.Fatalf("accounts = %+v, want one", res["accounts"])
	}
}
