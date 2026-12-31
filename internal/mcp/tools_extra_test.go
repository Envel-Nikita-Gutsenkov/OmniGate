package mcp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
	"private-gateway/internal/policies"
)

func mcpJSONList(t *testing.T, v any) []map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal list: %v", err)
	}
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	return out
}

func mcpJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal map: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	return out
}

func mcpStr(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func mcpIntVal(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

func TestToolsAccountsAndPolicyFiltering(t *testing.T) {
	env := newMCPTestEnv(t)
	client := env.createClient("accounts", mcpAllowAllPolicy())

	res, err := env.call(client, "list_accounts", map[string]any{})
	if err != nil {
		t.Fatalf("list_accounts: %v", err)
	}
	accounts := mcpJSONList(t, res["accounts"])
	if len(accounts) != 1 || mcpStr(accounts[0], "id") != env.acct.ID || mcpStr(accounts[0], "messenger") != "mock" {
		t.Fatalf("accounts: %+v", accounts)
	}

	res, err = env.call(client, "get_account_info", map[string]any{"account_id": env.acct.ID})
	if err != nil {
		t.Fatalf("get_account_info: %v", err)
	}
	if mcpStr(res, "id") != env.acct.ID || mcpStr(res, "messenger") != "mock" {
		t.Fatalf("account info: %v", res)
	}

	res, err = env.call(client, "get_account_status", map[string]any{"account_id": env.acct.ID})
	if err != nil || mcpStr(res, "id") != env.acct.ID {
		t.Fatalf("get_account_status: %v %v", res, err)
	}

	res, err = env.call(client, "get_capabilities", map[string]any{"account_id": env.acct.ID})
	if err != nil || res["capabilities"] == nil {
		t.Fatalf("get_capabilities: %v %v", res, err)
	}

	if _, err := env.call(client, "get_account_status", map[string]any{"account_id": "missing"}); err == nil {
		t.Fatal("missing account should error")
	}

	denied := mcpAllowAllPolicy()
	denied.Permissions["account.info"] = policies.Deny
	deniedClient := env.createClient("denied", denied)
	res, err = env.call(deniedClient, "list_accounts", map[string]any{})
	if err != nil {
		t.Fatalf("list_accounts denied: %v", err)
	}
	if got := mcpJSONList(t, res["accounts"]); len(got) != 0 {
		t.Fatalf("denied account should be filtered, got %v", got)
	}
	if _, err := env.call(deniedClient, "get_account_status", map[string]any{"account_id": env.acct.ID}); err == nil {
		t.Fatal("denied get_account_status should error")
	}
	if _, err := env.call(deniedClient, "get_capabilities", map[string]any{"account_id": env.acct.ID}); err == nil {
		t.Fatal("denied get_capabilities should error")
	}
}

func TestToolsChatsAndFilters(t *testing.T) {
	env := newMCPTestEnv(t)
	env.seedChats()
	client := env.createClient("chats", mcpAllowAllPolicy())

	res, err := env.call(client, "list_chats", map[string]any{"account_id": env.acct.ID, "limit": float64(100)})
	if err != nil {
		t.Fatalf("list_chats: %v", err)
	}
	chats := mcpJSONList(t, res["chats"])
	if len(chats) < 4 {
		t.Fatalf("expected seeded chats, got %d", len(chats))
	}

	res, err = env.call(client, "list_chats", map[string]any{
		"account_id": env.acct.ID, "kind": "group", "query": "Work",
	})
	if err != nil {
		t.Fatalf("list_chats filtered: %v", err)
	}
	filtered := mcpJSONList(t, res["chats"])
	if len(filtered) != 1 || mcpStr(filtered[0], "id") != "chat-work" {
		t.Fatalf("filtered chats: %+v", filtered)
	}
	if _, err := env.call(client, "list_chats", map[string]any{"account_id": env.acct.ID, "limit": float64(0)}); err == nil {
		t.Fatal("limit 0 should error")
	}

	res, err = env.call(client, "get_chat", map[string]any{"account_id": env.acct.ID, "chat_id": "chat-work", "refresh": true})
	if err != nil || mcpStr(res, "id") != "chat-work" {
		t.Fatalf("get_chat: %v %v", res, err)
	}
	if _, err := env.call(client, "get_chat", map[string]any{"account_id": env.acct.ID, "chat_id": "missing"}); err == nil {
		t.Fatal("missing chat should error")
	}

	res, err = env.call(client, "search_chats", map[string]any{"account_id": env.acct.ID, "query": "Work"})
	if err != nil {
		t.Fatalf("search_chats: %v", err)
	}
	found := mcpJSONList(t, res["chats"])
	if len(found) == 0 || mcpStr(found[0], "id") != "chat-work" {
		t.Fatalf("search results: %+v", found)
	}

	res, err = env.call(client, "get_chat_members", map[string]any{"account_id": env.acct.ID, "chat_id": "chat-work"})
	if err != nil {
		t.Fatalf("get_chat_members: %v", err)
	}
	if len(mcpJSONList(t, res["members"])) == 0 {
		t.Fatalf("expected members: %v", res)
	}

	res, err = env.call(client, "get_contacts", map[string]any{"account_id": env.acct.ID})
	if err != nil {
		t.Fatalf("get_contacts: %v", err)
	}
	if len(mcpJSONList(t, res["contacts"])) == 0 || mcpIntVal(res["count"]) == 0 {
		t.Fatalf("contacts: %v", res)
	}

	res, err = env.call(client, "get_unread_counts", map[string]any{"account_id": env.acct.ID})
	if err != nil {
		t.Fatalf("get_unread_counts: %v", err)
	}
	counts := objFieldTest(t, mcpJSONMap(t, res), "counts")
	if _, ok := counts["chat-work"]; !ok {
		t.Fatalf("unread counts missing chat-work: %v", counts)
	}

	res, err = env.call(client, "mark_chat_read", map[string]any{"account_id": env.acct.ID, "chat_id": "chat-work"})
	if err != nil || res["marked_read"] != true {
		t.Fatalf("mark_chat_read: %v %v", res, err)
	}

	res, err = env.call(client, "list_topics", map[string]any{"account_id": env.acct.ID, "chat_id": "chat-work"})
	if err != nil {
		t.Fatalf("list_topics: %v", err)
	}
	if _, ok := res["topics"]; !ok {
		t.Fatalf("topics missing: %v", res)
	}
}

func TestToolsMessagesSingleAndSearch(t *testing.T) {
	env := newMCPTestEnv(t)
	env.seedChats()
	client := env.createClient("messages", mcpAllowAllPolicy())

	res, err := env.call(client, "get_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "refresh": true,
	})
	if err != nil || mcpStr(res, "id") != "15" {
		t.Fatalf("get_message: %v %v", res, err)
	}
	if _, ok := res["freshness"]; !ok {
		t.Fatalf("get_message missing freshness: %v", res)
	}
	if _, err := env.call(client, "get_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "9999", "refresh": true,
	}); err == nil {
		t.Fatal("missing message should error")
	}

	res, err = env.call(client, "search_messages", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "query": "Mock message 15",
	})
	if err != nil {
		t.Fatalf("search_messages: %v", err)
	}
	if len(messagesOf(t, res)) == 0 {
		t.Fatalf("expected search hits: %v", res)
	}

	res, err = env.call(client, "get_message_thread", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15",
	})
	if err != nil {
		t.Fatalf("get_message_thread: %v", err)
	}
	if len(messagesOf(t, res)) == 0 {
		t.Fatalf("thread should include root message: %v", res)
	}
	if _, ok := res["freshness"]; !ok {
		t.Fatalf("thread missing freshness: %v", res)
	}

	res, err = env.call(client, "get_pinned_messages", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
	})
	if err != nil {
		t.Fatalf("get_pinned_messages: %v", err)
	}
	if _, ok := res["messages"]; !ok {
		t.Fatalf("pinned missing messages: %v", res)
	}

	res, err = env.call(client, "get_recent_messages", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "limit": float64(3),
	})
	if err != nil {
		t.Fatalf("get_recent_messages: %v", err)
	}
	if len(messagesOf(t, res)) > 3 {
		t.Fatalf("limit not applied: %v", res)
	}

	res, err = env.call(client, "get_messages_by_date", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
		"date_from": time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339),
		"date_to":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("get_messages_by_date: %v", err)
	}
	if _, ok := res["range_from"]; !ok {
		t.Fatalf("expected range_from: %v", res)
	}

	res, err = env.call(client, "get_messages", map[string]any{
		"account_id": env.acct.ID, "chat_kind": "group",
	})
	if err != nil {
		t.Fatalf("get_messages account-wide: %v", err)
	}
	if res["scope"] != "account" {
		t.Fatalf("expected account scope: %v", res)
	}
}

func TestToolsAttachments(t *testing.T) {
	env := newMCPTestEnv(t)
	env.seedChats()
	client := env.createClient("attachments", mcpAllowAllPolicy())

	res, err := env.call(client, "list_attachments", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "refresh": true,
	})
	if err != nil {
		t.Fatalf("list_attachments: %v", err)
	}
	atts := mcpJSONList(t, res["attachments"])
	if len(atts) != 1 || mcpStr(atts[0], "id") != "att-15" {
		t.Fatalf("attachments: %+v", atts)
	}

	res, err = env.call(client, "get_attachment_info", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "attachment_id": "att-15",
	})
	if err != nil || res["attachment"] == nil {
		t.Fatalf("get_attachment_info: %v %v", res, err)
	}
	if _, err := env.call(client, "get_attachment_info", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "attachment_id": "missing",
	}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing attachment err = %v", err)
	}

	res, err = env.call(client, "download_attachment", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "attachment_id": "att-15",
	})
	if err != nil {
		t.Fatalf("download_attachment: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(mcpStr(res, "content_base64"))
	if err != nil || string(decoded) != "mock attachment data" {
		t.Fatalf("downloaded data %q err=%v", decoded, err)
	}
	if mcpIntVal(res["size_bytes"]) != len(decoded) {
		t.Fatalf("size mismatch: %v", res)
	}
}

func TestToolsOutgoingLifecycle(t *testing.T) {
	env := newMCPTestEnv(t)
	env.svc.Cfg.Security.OutgoingMessages = true
	client := env.createClient("outgoing", mcpAllowAllPolicy())

	draft, err := env.call(client, "create_draft", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "hello", "scheduled_at": float64(1893456000),
	})
	if err != nil || mcpStr(draft, "status") != "draft" {
		t.Fatalf("create_draft: %v %v", draft, err)
	}
	outboxID := mcpStr(draft, "id")
	if outboxID == "" {
		t.Fatalf("draft id missing: %v", draft)
	}

	updated, err := env.call(client, "update_draft", map[string]any{
		"outbox_id": outboxID, "text": "updated text", "scheduled_at": "1893456001",
	})
	if err != nil || mcpStr(updated, "id") != outboxID {
		t.Fatalf("update_draft: %v %v", updated, err)
	}

	other := env.createClient("other", mcpAllowAllPolicy())
	if _, err := env.call(other, "update_draft", map[string]any{"outbox_id": outboxID, "text": "steal"}); err == nil || !strings.Contains(err.Error(), "draft not found") {
		t.Fatalf("foreign draft error: %v", err)
	}
	if _, err := env.call(client, "update_draft", map[string]any{"outbox_id": "out-missing", "text": "x"}); err == nil {
		t.Fatal("missing draft should error")
	}

	sent, err := env.call(client, "send_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "hi", "idempotency_key": "k-send-1",
	})
	if err != nil {
		t.Fatalf("send_message: %v", err)
	}
	ob := objFieldTest(t, sent, "outbox")
	if mcpStr(ob, "operation") != "messages.send" || mcpStr(ob, "status") != "queued" {
		t.Fatalf("sent outbox: %v", ob)
	}

	reply, err := env.call(client, "reply_to_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "text": "reply",
	})
	if err != nil {
		t.Fatalf("reply_to_message: %v", err)
	}
	if mcpStr(objFieldTest(t, reply, "outbox"), "operation") != "messages.reply" {
		t.Fatalf("reply op: %v", reply)
	}

	edit, err := env.call(client, "edit_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "text": "edited",
	})
	if err != nil || mcpStr(objFieldTest(t, edit, "outbox"), "operation") != "messages.edit_own" {
		t.Fatalf("edit_message: %v %v", edit, err)
	}

	del, err := env.call(client, "delete_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15",
	})
	if err != nil || mcpStr(objFieldTest(t, del, "outbox"), "operation") != "messages.delete_own" {
		t.Fatalf("delete_message: %v %v", del, err)
	}

	fwd, err := env.call(client, "forward_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "from_chat_id": "chat-news", "message_id": "15",
	})
	if err != nil || mcpStr(objFieldTest(t, fwd, "outbox"), "operation") != "messages.forward" {
		t.Fatalf("forward_message: %v %v", fwd, err)
	}

	react, err := env.call(client, "add_reaction", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15", "emoji": "👍",
	})
	if err != nil || mcpStr(objFieldTest(t, react, "outbox"), "operation") != "messages.react" {
		t.Fatalf("add_reaction: %v %v", react, err)
	}

	if _, err := env.call(client, "remove_reaction", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "message_id": "15",
	}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("remove_reaction: %v", err)
	}

	sched, err := env.call(client, "schedule_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "later", "scheduled_at": float64(1893456000),
	})
	if err != nil || mcpStr(objFieldTest(t, sched, "outbox"), "operation") != "messages.schedule" {
		t.Fatalf("schedule_message: %v %v", sched, err)
	}
	if _, err := env.call(client, "schedule_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "later", "scheduled_at": float64(0),
	}); err == nil {
		t.Fatal("zero scheduled_at should error")
	}

	// Validation paths inside SubmitOutgoing.
	if _, err := env.call(client, "send_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "   ",
	}); err == nil {
		t.Fatal("blank send text should error")
	}
	if _, err := env.call(client, "send_message", map[string]any{
		"account_id": "missing-account", "chat_id": "chat-work", "text": "hi",
	}); err == nil {
		t.Fatal("missing account should error")
	}
}

func TestToolsSendAttachment(t *testing.T) {
	env := newMCPTestEnv(t)
	env.svc.Cfg.Security.OutgoingMessages = true
	client := env.createClient("send-att", mcpAllowAllPolicy())

	encoded := base64.StdEncoding.EncodeToString([]byte("hello file"))
	res, err := env.call(client, "send_attachment", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
		"attachment_name": "hello.txt", "attachment_mime": "text/plain",
		"content_base64": encoded, "text": "caption",
	})
	if err != nil {
		t.Fatalf("send_attachment: %v", err)
	}
	ob := objFieldTest(t, res, "outbox")
	if mcpStr(ob, "operation") != "attachments.send" || mcpStr(ob, "status") != "queued" {
		t.Fatalf("outbox: %v", ob)
	}

	if _, err := env.call(client, "send_attachment", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
		"attachment_name": "bad.txt", "content_base64": "%%%not-base64",
	}); err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatalf("invalid base64: %v", err)
	}
	if _, err := env.call(client, "send_attachment", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
		"attachment_name": "empty.txt", "content_base64": base64.StdEncoding.EncodeToString(nil),
	}); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("empty content: %v", err)
	}
}

func TestToolsExports(t *testing.T) {
	env := newMCPTestEnv(t)
	env.seedChats()
	client := env.createClient("exports", mcpAllowAllPolicy())

	if _, err := env.call(client, "create_export", map[string]any{
		"account_id": env.acct.ID, "format": "json", "chat_ids": []any{},
	}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("empty chat_ids: %v", err)
	}
	if _, err := env.call(client, "create_export", map[string]any{
		"account_id": env.acct.ID, "format": "json", "chat_ids": "chat-work",
	}); err == nil {
		t.Fatalf("non-array chat_ids should error: %v", err)
	}

	created, err := env.call(client, "create_export", map[string]any{
		"account_id": env.acct.ID, "format": "json", "chat_ids": []any{"chat-work"},
	})
	if err != nil {
		t.Fatalf("create_export: %v", err)
	}
	exportID := mcpStr(created, "id")
	if exportID == "" || mcpStr(created, "status") != "completed" {
		t.Fatalf("created export: %v", created)
	}

	status, err := env.call(client, "get_export_status", map[string]any{"export_id": exportID})
	if err != nil || mcpStr(status, "id") != exportID {
		t.Fatalf("get_export_status: %v %v", status, err)
	}

	other := env.createClient("other-exports", mcpAllowAllPolicy())
	if _, err := env.call(other, "get_export_status", map[string]any{"export_id": exportID}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("foreign export err = %v", err)
	}

	list, err := env.call(client, "list_exports", map[string]any{"limit": float64(10)})
	if err != nil {
		t.Fatalf("list_exports: %v", err)
	}
	exports := mcpJSONList(t, list["exports"])
	if len(exports) != 1 || mcpStr(exports[0], "id") != exportID {
		t.Fatalf("exports: %+v", exports)
	}

	dl, err := env.call(client, "download_export", map[string]any{"export_id": exportID})
	if err != nil {
		t.Fatalf("download_export: %v", err)
	}
	data, err := base64.StdEncoding.DecodeString(mcpStr(dl, "content_base64"))
	if err != nil || len(data) == 0 {
		t.Fatalf("download data len=%d err=%v", len(data), err)
	}
	if mcpIntVal(dl["size_bytes"]) != len(data) || mcpStr(dl, "export_id") != exportID {
		t.Fatalf("download result: %v", dl)
	}

	if _, err := env.call(client, "cancel_export", map[string]any{"export_id": exportID}); err == nil || !strings.Contains(err.Error(), "cannot be canceled") {
		t.Fatalf("cancel completed export: %v", err)
	}
	if _, err := env.call(client, "download_export", map[string]any{"export_id": "exp-missing"}); err == nil {
		t.Fatal("missing export download should error")
	}
}

func TestToolsAccessAndApprovals(t *testing.T) {
	env := newMCPTestEnv(t)
	client := env.createClient("access", mcpAllowAllPolicy())

	noPolicy := client
	noPolicy.Policy = nil
	res, err := env.call(noPolicy, "get_effective_permissions", map[string]any{})
	if err != nil || res["enabled"] != false {
		t.Fatalf("nil policy perms: %v %v", res, err)
	}

	res, err = env.call(client, "get_effective_permissions", map[string]any{})
	if err != nil || res["enabled"] != true {
		t.Fatalf("effective perms: %v %v", res, err)
	}

	reason := strings.Repeat("r", 250)
	res, err = env.call(client, "request_access", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work",
		"permissions": []any{"messages.read", "bogus.perm"}, "reason": reason,
	})
	if err != nil {
		t.Fatalf("request_access: %v", err)
	}
	outcomes := objFieldTest(t, res, "outcomes")
	known := objFieldTest(t, outcomes, "messages.read")
	if !strings.EqualFold(fmt.Sprint(known["decision"]), "allow") {
		t.Fatalf("known permission outcome: %v", known)
	}
	unknown := objFieldTest(t, outcomes, "bogus.perm")
	if mcpStr(unknown, "error") != "unknown permission" {
		t.Fatalf("unknown permission outcome: %v", unknown)
	}
	if _, ok := res["note"]; !ok {
		t.Fatalf("missing advisory note: %v", res)
	}
	if _, err := env.call(client, "request_access", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "permissions": []any{},
	}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("empty permissions: %v", err)
	}

	if _, err := env.call(client, "get_approval_status", map[string]any{"approval_id": "apr-missing"}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing approval err = %v", err)
	}

	requirePolicy := mcpAllowAllPolicy()
	requirePolicy.Permissions["messages.send"] = policies.RequireApproval
	asker := env.createClient("asker", requirePolicy)
	submit, err := env.call(asker, "send_message", map[string]any{
		"account_id": env.acct.ID, "chat_id": "chat-work", "text": "needs approval",
	})
	if err != nil {
		t.Fatalf("approval submit: %v", err)
	}
	approval := objFieldTest(t, submit, "approval")
	approvalID := mcpStr(approval, "id")
	if approvalID == "" {
		t.Fatalf("approval missing: %v", submit)
	}
	if mcpStr(objFieldTest(t, submit, "outbox"), "status") != "pending_approval" {
		t.Fatalf("outbox status: %v", submit)
	}

	status, err := env.call(asker, "get_approval_status", map[string]any{"approval_id": approvalID})
	if err != nil || mcpStr(status, "status") != "pending" || mcpStr(status, "operation") != "messages.send" {
		t.Fatalf("approval status: %v %v", status, err)
	}
	if _, err := env.call(client, "get_approval_status", map[string]any{"approval_id": approvalID}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("foreign approval err = %v", err)
	}
}
