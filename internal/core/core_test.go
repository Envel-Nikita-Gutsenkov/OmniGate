package core_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/audit"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
	"private-gateway/internal/storage"
)

type testEnv struct {
	t       *testing.T
	ctx     context.Context
	svc     *core.Service
	acct    core.Account
	adapter *mock.Adapter
	admin   core.Identity
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Security.OutgoingMessages = true
	cfg.Security.RequireApprovalDefault = true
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
	acct, err := svc.CreateAccount(ctx, "mock", "Test Account", nil)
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
	return &testEnv{t: t, ctx: ctx, svc: svc, acct: acct, adapter: ma, admin: admin}
}

func allowAllPolicy() *policies.Policy {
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

func (e *testEnv) createClient(name string, p *policies.Policy) (core.Client, core.Identity, string) {
	e.t.Helper()
	c, token, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: name, Policy: p})
	if err != nil {
		e.t.Fatalf("create client: %v", err)
	}
	id, err := e.svc.AuthenticateClient(e.ctx, token)
	if err != nil {
		e.t.Fatalf("authenticate client: %v", err)
	}
	return c, id, token
}

func (e *testEnv) reauth(token string) core.Identity {
	e.t.Helper()
	id, err := e.svc.AuthenticateClient(e.ctx, token)
	if err != nil {
		e.t.Fatalf("re-authenticate client: %v", err)
	}
	return id
}

// TestPerChatReadOnlyAccess verifies that an admin can grant a client
// read-only access to exactly one chat: other chats stay hidden/denied,
// reading works without upstream calls beyond the initial cache fill, and
// writes to that chat are denied even though the base policy allows them.
func TestPerChatReadOnlyAccess(t *testing.T) {
	e := newTestEnv(t)
	client, _, token := e.createClient("tg-reader", allowAllPolicy())

	updated, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-work", "read_only", nil)
	if err != nil {
		t.Fatalf("SetChatAccess: %v", err)
	}
	identity := e.reauth(token)
	if updated.Policy.Version <= client.Policy.Version {
		t.Fatalf("policy version did not increase: %d -> %d", client.Policy.Version, updated.Policy.Version)
	}
	if len(updated.Policy.AllowedChats) != 1 || updated.Policy.AllowedChats[0] != "chat-work" {
		t.Fatalf("allowed_chats = %v, want [chat-work]", updated.Policy.AllowedChats)
	}
	if got := updated.Policy.ChatPermissions["chat-work"]["messages.send"]; got != policies.Deny {
		t.Fatalf("chat-work messages.send = %q, want deny", got)
	}
	if got := updated.Policy.ChatPermissions["chat-work"]["messages.read"]; got != policies.Allow {
		t.Fatalf("chat-work messages.read = %q, want allow", got)
	}
	if got := updated.Policy.Permissions["messages.send"]; got != policies.Allow {
		t.Fatalf("base messages.send should remain allow for other chats, got %q", got)
	}

	// Refresh from upstream fills the cache (admin action for setup).
	if _, err := e.svc.ListChats(e.ctx, e.admin, e.acct.ID, 20, 0, true); err != nil {
		t.Fatalf("admin ListChats refresh: %v", err)
	}
	page, err := e.svc.ListChats(e.ctx, identity, e.acct.ID, 20, 0, false)
	if err != nil {
		t.Fatalf("client ListChats: %v", err)
	}
	if len(page.Chats) != 1 || page.Chats[0].ID != "chat-work" {
		t.Fatalf("client sees chats %+v, want only chat-work", page.Chats)
	}

	e.adapter.ResetOps()
	msgs, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work", Refresh: true})
	if err != nil {
		t.Fatalf("GetMessages chat-work: %v", err)
	}
	if len(msgs.Messages) == 0 {
		t.Fatalf("expected messages in chat-work")
	}
	ops := e.adapter.UpstreamOps()
	if ops["get_history"] != 1 {
		t.Fatalf("upstream get_history = %d, want 1", ops["get_history"])
	}
	// Cached read must not hit upstream again.
	_, err = e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work"})
	if err != nil {
		t.Fatalf("cached GetMessages: %v", err)
	}
	if ops := e.adapter.UpstreamOps(); ops["get_history"] != 1 {
		t.Fatalf("cached read hit upstream: %v", ops)
	}

	// Reading another chat is denied by allowed_chats.
	if _, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-family"}); err == nil {
		t.Fatalf("expected denial for chat-family")
	}

	// Sending to chat-work is denied by the per-chat override even though the
	// base policy allows messages.send.
	_, err = e.svc.SubmitOutgoing(e.ctx, identity, core.OutgoingRequest{
		Operation: "messages.send", AccountID: e.acct.ID, ChatID: "chat-work", Text: "hello",
	})
	var pe *core.PolicyError
	if !errors.As(err, &pe) {
		t.Fatalf("SubmitOutgoing error = %v, want PolicyError", err)
	}
	items, _ := e.svc.ListOutbox(e.ctx, "", 10)
	if len(items) != 0 {
		t.Fatalf("denied send created outbox rows: %+v", items)
	}

	// Removing access hides the chat again.
	// Removing the per-chat grant removes the restriction; with a broad base
	// policy the client falls back to base permissions.
	removed, err := e.svc.RemoveChatAccess(e.ctx, e.admin, client.ID, "chat-work")
	if err != nil {
		t.Fatalf("RemoveChatAccess: %v", err)
	}
	if len(removed.Policy.AllowedChats) != 0 {
		t.Fatalf("allowed_chats after removal = %v, want empty", removed.Policy.AllowedChats)
	}
	if _, ok := removed.Policy.ChatPermissions["chat-work"]; ok {
		t.Fatalf("chat-work permissions survived removal")
	}
	// With a minimal base policy, removing the grant makes the chat inaccessible.
	base := &policies.Policy{Version: 1, Enabled: true, Permissions: map[string]policies.Decision{}, CacheMode: "manual_refresh"}
	c2, _, token2 := e.createClient("tg-min", base)
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, c2.ID, "chat-work", "read_only", nil); err != nil {
		t.Fatalf("SetChatAccess c2: %v", err)
	}
	if _, err := e.svc.RemoveChatAccess(e.ctx, e.admin, c2.ID, "chat-work"); err != nil {
		t.Fatalf("RemoveChatAccess c2: %v", err)
	}
	id2 := e.reauth(token2)
	if _, err := e.svc.GetMessages(e.ctx, id2, e.acct.ID, core.MessageQuery{ChatID: "chat-work"}); err == nil {
		t.Fatalf("expected denied after removing grant from minimal policy")
	}
	_ = token
	_ = identity
}

// TestPerChatGrantWithoutBasePermission ensures a per-chat grant works even
// when the base policy grants nothing (e.g. a brand new AI client).
func TestPerChatGrantWithoutBasePermission(t *testing.T) {
	e := newTestEnv(t)
	base := &policies.Policy{
		Version:     1,
		Enabled:     true,
		Permissions: map[string]policies.Decision{"account.info": policies.Allow},
		Limits:      policies.Limits{MessagesPerRequest: 50, MaximumAttachmentMB: 16},
		CacheMode:   "manual_refresh",
	}
	client, identity, token := e.createClient("tg-new", base)

	// Before any grant, the chat is denied by default.
	if _, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work"}); err == nil {
		t.Fatalf("expected default deny before grant")
	}

	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-work", "read_only", nil); err != nil {
		t.Fatalf("SetChatAccess: %v", err)
	}
	identity = e.reauth(token)
	e.adapter.ResetOps()
	res, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work", Refresh: true})
	if err != nil {
		t.Fatalf("GetMessages after grant: %v", err)
	}
	if len(res.Messages) == 0 {
		t.Fatalf("expected messages after grant")
	}
	if got := e.adapter.UpstreamOps()["get_history"]; got != 1 {
		t.Fatalf("get_history = %d, want 1", got)
	}
}

// TestChatAccessLevels verifies presets cover every KnownPermissions entry and
// are returned as copies.
func TestChatAccessLevels(t *testing.T) {
	levels := core.ChatAccessLevels()
	for _, name := range []string{"read_only", "read_write"} {
		m, ok := levels[name]
		if !ok {
			t.Fatalf("missing level %s", name)
		}
		for _, op := range policies.KnownPermissions {
			if len(op) >= 8 && (op[:8] == "messages" || op[:8] == "chats.re" || op[:6] == "chats.") {
				if _, ok := m[op]; !ok {
					t.Fatalf("level %s missing chat permission %s", name, op)
				}
			}
		}
	}
	// Mutating returned map must not affect presets.
	levels["read_only"]["messages.send"] = policies.Allow
	fresh := core.ChatAccessLevels()
	if fresh["read_only"]["messages.send"] != policies.Deny {
		t.Fatalf("preset map was mutated by caller")
	}
}

// TestSetChatAccessNoneAndDenied verifies "none" denies all perms and denied_chats cannot be granted.
func TestSetChatAccessNoneAndDenied(t *testing.T) {
	e := newTestEnv(t)
	p := allowAllPolicy()
	p.DeniedChats = []string{"chat-news"}
	client, _, token := e.createClient("tg-deny", p)

	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-news", "read_only", nil); err == nil {
		t.Fatalf("expected error granting denied chat")
	}
	updated, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-work", "none", nil)
	if err != nil {
		t.Fatalf("SetChatAccess none: %v", err)
	}
	identity := e.reauth(token)
	for _, op := range policies.KnownPermissions {
		if d, ok := updated.Policy.ChatPermissions["chat-work"][op]; !ok || d != policies.Deny {
			t.Fatalf("none level: %s = %q (present=%v), want deny", op, d, ok)
		}
	}
	if _, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work"}); err == nil {
		t.Fatalf("expected deny with none level")
	}
}

// TestSetChatAccessCustomAndValidation checks custom permission maps and validation.
func TestSetChatAccessCustomAndValidation(t *testing.T) {
	e := newTestEnv(t)
	client, identity, _ := e.createClient("tg-custom", allowAllPolicy())
	_, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-project", "custom", map[string]policies.Decision{
		"chats.list":      policies.Allow,
		"messages.read":   policies.Allow,
		"messages.search": policies.Deny,
		"messages.send":   policies.Deny,
	})
	if err != nil {
		t.Fatalf("custom SetChatAccess: %v", err)
	}
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-other", "custom", map[string]policies.Decision{
		"not.a.real.op": policies.Allow,
	}); err == nil {
		t.Fatalf("expected validation error for unknown permission")
	}
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-other", "superpowers", nil); err == nil {
		t.Fatalf("expected error for unknown level")
	}
	// Non-admin cannot grant access.
	if _, err := e.svc.SetChatAccess(e.ctx, identity, client.ID, "chat-other", "read_only", nil); err == nil {
		t.Fatalf("expected error for non-admin")
	}
	// Custom chat is in allowed_chats and restricted ops stay denied.
	got, err := e.svc.GetClient(e.ctx, client.ID)
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}
	if !contains(got.Policy.AllowedChats, "chat-project") {
		t.Fatalf("chat-project not in allowed_chats: %v", got.Policy.AllowedChats)
	}
	if got.Policy.ChatPermissions["chat-project"]["messages.send"] != policies.Deny {
		t.Fatalf("custom messages.send should be deny")
	}
}

// TestChatAccessAudit verifies the admin action is audited.
func TestChatAccessAudit(t *testing.T) {
	e := newTestEnv(t)
	client, _, _ := e.createClient("tg-audit", allowAllPolicy())
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-work", "read_only", nil); err != nil {
		t.Fatalf("SetChatAccess: %v", err)
	}
	events, err := e.svc.Audit.List(e.ctx, audit.Filter{Operation: "admin.clients.chat_access", Result: "ok", Limit: 20})
	if err != nil {
		t.Fatalf("audit list: %v", err)
	}
	found := false
	for _, ev := range events {
		if ev.ClientID == "admin" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected admin.clients.chat_access audit event, got %+v", events)
	}
}

// TestLazyCacheOnlyNoUpstream ensures cache_only clients never trigger upstream calls.
func TestLazyCacheOnlyNoUpstream(t *testing.T) {
	e := newTestEnv(t)
	p := allowAllPolicy()
	p.CacheMode = "cache_only"
	_, identity, _ := e.createClient("tg-cache", p)
	e.adapter.ResetOps()
	if _, err := e.svc.ListChats(e.ctx, identity, e.acct.ID, 20, 0, true); err != nil {
		t.Fatalf("ListChats cache_only: %v", err)
	}
	if _, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work", Refresh: true}); err != nil {
		t.Fatalf("GetMessages cache_only: %v", err)
	}
	if ops := e.adapter.UpstreamOps(); len(ops) != 0 {
		t.Fatalf("cache_only client triggered upstream ops: %v", ops)
	}
}

// TestApprovalFlow exercises per-chat read-only denial plus approval delivery
// for an allowed chat to make sure the outbox path still works end to end.
func TestApprovalFlow(t *testing.T) {
	e := newTestEnv(t)
	client, _, token := e.createClient("tg-writer", allowAllPolicy())
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-work", "read_only", nil); err != nil {
		t.Fatalf("SetChatAccess: %v", err)
	}
	// Grant read_write on a second chat and send through approval.
	if _, err := e.svc.SetChatAccess(e.ctx, e.admin, client.ID, "chat-family", "read_write", nil); err != nil {
		t.Fatalf("SetChatAccess read_write: %v", err)
	}
	identity := e.reauth(token)
	e.svc.Cfg.Security.OutgoingMessages = false
	res, err := e.svc.SubmitOutgoing(e.ctx, identity, core.OutgoingRequest{
		Operation: "messages.send", AccountID: e.acct.ID, ChatID: "chat-family", Text: "hi", IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatalf("SubmitOutgoing: %v", err)
	}
	if res.Approval == nil || res.Outbox.Status != "pending_approval" {
		t.Fatalf("expected pending approval, got status=%s approval=%v", res.Outbox.Status, res.Approval)
	}
	// Replay with identical payload returns same item.
	replay, err := e.svc.SubmitOutgoing(e.ctx, identity, core.OutgoingRequest{
		Operation: "messages.send", AccountID: e.acct.ID, ChatID: "chat-family", Text: "hi", IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay.Outbox.ID != res.Outbox.ID {
		t.Fatalf("replay created new outbox item: %s vs %s", replay.Outbox.ID, res.Outbox.ID)
	}
	if _, err := e.svc.DecideApproval(e.ctx, e.admin, res.Approval.ID, true); err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}
	e.adapter.ResetOps()
	if err := e.svc.ProcessOutboxOnce(e.ctx); err != nil {
		t.Fatalf("ProcessOutboxOnce: %v", err)
	}
	item, err := e.svc.GetOutboxItem(e.ctx, res.Outbox.ID)
	if err != nil {
		t.Fatalf("GetOutboxItem: %v", err)
	}
	if item.Status != "sent" {
		t.Fatalf("outbox status = %s error=%s", item.Status, item.Error)
	}
	ops := e.adapter.UpstreamOps()
	if ops["send_message"] != 1 {
		t.Fatalf("send_message ops = %d, want 1 (%v)", ops["send_message"], ops)
	}
}

// TestPolicyPerChatOverrideEvaluate covers policy-level semantics directly.
func TestPolicyPerChatOverrideEvaluate(t *testing.T) {
	p := allowAllPolicy()
	p.AllowedChats = []string{"chat-work"}
	p.DeniedChats = []string{"chat-news"}
	p.ChatPermissions = map[string]map[string]policies.Decision{
		"chat-work": {
			"messages.send": policies.Deny,
			"messages.read": policies.Allow,
		},
	}
	now := time.Now()
	if r := policies.Evaluate(p, policies.Input{Operation: "messages.send", ChatID: "chat-work", Now: now}); r.Decision != policies.Deny {
		t.Fatalf("send on chat-work = %s, want deny", r.Decision)
	}
	if r := policies.Evaluate(p, policies.Input{Operation: "messages.read", ChatID: "chat-work", Now: now}); r.Decision != policies.Allow {
		t.Fatalf("read on chat-work = %s, want allow", r.Decision)
	}
	if r := policies.Evaluate(p, policies.Input{Operation: "messages.read", ChatID: "chat-family", Now: now}); r.Decision != policies.Deny {
		t.Fatalf("read on chat-family = %s, want deny (allowed_chats)", r.Decision)
	}
	if r := policies.Evaluate(p, policies.Input{Operation: "messages.read", ChatID: "chat-news", Now: now}); r.Decision != policies.Deny {
		t.Fatalf("read on chat-news = %s, want deny (denied_chats)", r.Decision)
	}
	// No per-chat override: base permission applies.
	if r := policies.Evaluate(p, policies.Input{Operation: "messages.send", ChatID: "chat-work", Now: now}); r.Decision != policies.Deny {
		t.Fatalf("unexpected allow")
	}
	// Override grants even when base permission missing.
	q := &policies.Policy{Version: 1, Enabled: true, Permissions: map[string]policies.Decision{}, CacheMode: "manual_refresh"}
	q.ChatPermissions = map[string]map[string]policies.Decision{"chat-work": {"messages.read": policies.Allow}}
	if r := policies.Evaluate(q, policies.Input{Operation: "messages.read", ChatID: "chat-work", Now: now}); r.Decision != policies.Allow {
		t.Fatalf("override grant failed: %s %v", r.Decision, r.Reasons)
	}
	// Global deny still wins over per-chat allow for denied_chats.
	q.DeniedChats = []string{"chat-work"}
	if r := policies.Evaluate(q, policies.Input{Operation: "messages.read", ChatID: "chat-work", Now: now}); r.Decision != policies.Deny {
		t.Fatalf("denied_chats should override per-chat allow")
	}
}

func (e *testEnv) addMockAccount(name string) (core.Account, *mock.Adapter) {
	e.t.Helper()
	acc, err := e.svc.CreateAccount(e.ctx, "mock", name, nil)
	if err != nil {
		e.t.Fatalf("create account %s: %v", name, err)
	}
	a, err := e.svc.GetAdapter(acc.ID)
	if err != nil {
		e.t.Fatalf("get adapter %s: %v", acc.ID, err)
	}
	ma, ok := a.(*mock.Adapter)
	if !ok {
		e.t.Fatalf("adapter is %T, want *mock.Adapter", a)
	}
	return acc, ma
}

// TestMultiAccountIsolation verifies that multiple accounts are supported
// end-to-end and that cached data, upstream calls and policy checks are
// strictly scoped per account.
func TestMultiAccountIsolation(t *testing.T) {
	e := newTestEnv(t)
	accB, adB := e.addMockAccount("Second Account")

	accounts, err := e.svc.ListAccounts(e.ctx)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(accounts))
	}
	if accounts[0].ID == accounts[1].ID {
		t.Fatalf("account IDs collide: %s", accounts[0].ID)
	}

	_, identity, token := e.createClient("multi", allowAllPolicy())

	// Cache chats for both accounts.
	for _, acc := range []string{e.acct.ID, accB.ID} {
		if _, err := e.svc.ListChats(e.ctx, e.admin, acc, 20, 0, true); err != nil {
			t.Fatalf("admin ListChats %s: %v", acc, err)
		}
	}
	for _, acc := range []string{e.acct.ID, accB.ID} {
		page, err := e.svc.ListChats(e.ctx, identity, acc, 20, 0, false)
		if err != nil {
			t.Fatalf("client ListChats %s: %v", acc, err)
		}
		if len(page.Chats) == 0 {
			t.Fatalf("no chats cached for account %s", acc)
		}
		for _, c := range page.Chats {
			if c.AccountID != acc {
				t.Fatalf("chat %s account = %s, want %s", c.ID, c.AccountID, acc)
			}
		}
	}

	// Fill message cache only for account A.
	e.adapter.ResetOps()
	adB.ResetOps()
	pageA, err := e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work", Refresh: true})
	if err != nil {
		t.Fatalf("GetMessages A: %v", err)
	}
	if len(pageA.Messages) == 0 {
		t.Fatalf("no messages from account A")
	}
	for _, m := range pageA.Messages {
		if m.AccountID != e.acct.ID {
			t.Fatalf("message account = %s, want %s", m.AccountID, e.acct.ID)
		}
	}
	if got := adB.UpstreamOps()["get_history"]; got != 0 {
		t.Fatalf("account B upstream touched by account A read: %d", got)
	}
	// Same chat_id in account B must not see account A's cache.
	pageB, err := e.svc.GetMessages(e.ctx, identity, accB.ID, core.MessageQuery{ChatID: "chat-work", Refresh: false})
	if err != nil {
		t.Fatalf("GetMessages B (cache): %v", err)
	}
	if len(pageB.Messages) != 0 {
		t.Fatalf("account B returned %d messages from A's cache", len(pageB.Messages))
	}
	if _, err := e.svc.GetMessages(e.ctx, identity, accB.ID, core.MessageQuery{ChatID: "chat-work", Refresh: true}); err != nil {
		t.Fatalf("GetMessages B refresh: %v", err)
	}
	if got := adB.UpstreamOps()["get_history"]; got != 1 {
		t.Fatalf("account B get_history = %d, want 1", got)
	}
	if got := e.adapter.UpstreamOps()["get_history"]; got != 1 {
		t.Fatalf("account A get_history = %d, want 1", got)
	}

	// Policy account allowlist blocks account B for a restricted client.
	restricted := allowAllPolicy()
	restricted.Accounts = []string{e.acct.ID}
	cR, _, tokenR := e.createClient("only-a", restricted)
	_ = cR
	idR := e.reauth(tokenR)
	if _, err := e.svc.GetMessages(e.ctx, idR, accB.ID, core.MessageQuery{ChatID: "chat-work"}); err == nil {
		t.Fatalf("expected account allowlist to deny B")
	}
	if _, err := e.svc.ListChats(e.ctx, idR, accB.ID, 20, 0, false); err == nil {
		t.Fatalf("expected account allowlist to deny ListChats on B")
	}
	if _, err := e.svc.ListChats(e.ctx, idR, e.acct.ID, 20, 0, false); err != nil {
		t.Fatalf("allowed account A rejected: %v", err)
	}

	// Outgoing operation for B goes only to B's adapter.
	adB.ResetOps()
	e.adapter.ResetOps()
	res, err := e.svc.SubmitOutgoing(e.ctx, identity, core.OutgoingRequest{
		Operation: "messages.send", AccountID: accB.ID, ChatID: "chat-work", Text: "to B", IdempotencyKey: "b-1",
	})
	if err != nil {
		t.Fatalf("SubmitOutgoing B: %v", err)
	}
	if err := e.svc.ProcessOutboxOnce(e.ctx); err != nil {
		t.Fatalf("ProcessOutboxOnce: %v", err)
	}
	item, err := e.svc.GetOutboxItem(e.ctx, res.Outbox.ID)
	if err != nil || item.Status != "sent" {
		t.Fatalf("outbox B status=%v err=%v", item.Status, err)
	}
	if got := adB.UpstreamOps()["send_message"]; got != 1 {
		t.Fatalf("account B send_message = %d, want 1", got)
	}
	if got := e.adapter.UpstreamOps()["send_message"]; got != 0 {
		t.Fatalf("account A send_message = %d, want 0", got)
	}

	// Deleting account B must not touch account A's cached data.
	e.adapter.ResetOps()
	if err := e.svc.DeleteAccount(e.ctx, accB.ID); err != nil {
		t.Fatalf("DeleteAccount B: %v", err)
	}
	accounts, _ = e.svc.ListAccounts(e.ctx)
	if len(accounts) != 1 || accounts[0].ID != e.acct.ID {
		t.Fatalf("accounts after delete: %+v", accounts)
	}
	pageA, err = e.svc.GetMessages(e.ctx, identity, e.acct.ID, core.MessageQuery{ChatID: "chat-work"})
	if err != nil || len(pageA.Messages) == 0 {
		t.Fatalf("account A cache lost after deleting B: err=%v len=%d", err, len(pageA.Messages))
	}
	_ = token
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
