package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
	"sort"
	"strconv"
	"strings"
	"time"
)

const mcpInlineLimit = 16 << 20 // 16 MiB cap for inline tool responses

type toolHandler func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error)

type toolDef struct {
	Name         string
	Title        string
	Description  string
	Required     []string
	Props        map[string]any
	Annotations  map[string]any
	OutputSchema map[string]any
	Meta         map[string]any
	Handler      toolHandler
}

var tools = map[string]toolDef{}

func objSchema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

func propEnum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func catalog() []toolDef {
	out := make([]toolDef, 0, len(tools))
	for _, t := range tools {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func toolCatalog() []map[string]any {
	defs := catalog()
	out := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		entry := map[string]any{
			"name": d.Name, "description": d.Description,
			"inputSchema": objSchema(d.Required, d.Props),
		}
		if d.Title != "" {
			entry["title"] = d.Title
		}
		if len(d.Annotations) > 0 {
			entry["annotations"] = d.Annotations
		}
		if len(d.OutputSchema) > 0 {
			entry["outputSchema"] = d.OutputSchema
		}
		if len(d.Meta) > 0 {
			entry["_meta"] = d.Meta
		}
		out = append(out, entry)
	}
	return out
}

func (s *Server) callTool(ctx context.Context, id core.Identity, name string, args map[string]any) (map[string]any, error) {
	def, ok := tools[name]
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	for k := range args {
		if _, ok := def.Props[k]; !ok {
			return nil, fmt.Errorf("unexpected argument %q", k)
		}
	}
	for _, req := range def.Required {
		if _, ok := args[req]; !ok {
			return nil, fmt.Errorf("missing required argument %q", req)
		}
	}
	return def.Handler(ctx, s, id, args)
}

// ---- argument helpers ----

func argStr(args map[string]any, key string) (string, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %q must be a string", key)
	}
	return strings.TrimSpace(s), nil
}

func argReqStr(args map[string]any, key string) (string, error) {
	s, err := argStr(args, key)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", fmt.Errorf("argument %q is required", key)
	}
	return s, nil
}

func argInt(args map[string]any, key string, def, min, max int) (int, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, nil
	}
	var n int
	switch t := v.(type) {
	case float64:
		if t != float64(int(t)) {
			return 0, fmt.Errorf("argument %q must be an integer", key)
		}
		n = int(t)
	case int:
		n = t
	case int64:
		n = int(t)
	case json.Number:
		parsed, err := t.Int64()
		if err != nil {
			return 0, fmt.Errorf("argument %q must be an integer", key)
		}
		n = int(parsed)
	default:
		return 0, fmt.Errorf("argument %q must be an integer", key)
	}
	if n < min || (max > 0 && n > max) {
		return 0, fmt.Errorf("argument %q out of range", key)
	}
	return n, nil
}

func argBool(args map[string]any, key string) (bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("argument %q must be a boolean", key)
	}
	return b, nil
}

func argInt64(args map[string]any, key string) (int64, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, nil
	}
	if f, ok := v.(float64); ok {
		return int64(f), nil
	}
	if s, ok := v.(string); ok {
		if s == "" {
			return 0, nil
		}
		return strconv.ParseInt(s, 10, 64)
	}
	return 0, fmt.Errorf("argument %q must be a number", key)
}

func argTime(args map[string]any, key string) (time.Time, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return time.Time{}, nil
	}
	switch t := v.(type) {
	case float64:
		return time.Unix(int64(t), 0).UTC(), nil
	case string:
		t = strings.TrimSpace(t)
		if t == "" {
			return time.Time{}, nil
		}
		if ts, err := strconv.ParseInt(t, 10, 64); err == nil {
			return time.Unix(ts, 0).UTC(), nil
		}
		parsed, err := time.Parse(time.RFC3339, t)
		if err != nil {
			return time.Time{}, fmt.Errorf("argument %q must be RFC3339 or unix seconds", key)
		}
		return parsed.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("argument %q must be a timestamp", key)
}

func argStringList(args map[string]any, key string) ([]string, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("argument %q must be an array of strings", key)
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		s, ok := it.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be an array of strings", key)
		}
		out = append(out, strings.TrimSpace(s))
	}
	return out, nil
}

// argRawString returns an untrimmed string argument and whether it was
// provided. File contents and search/replace text must not lose whitespace.
func argRawString(args map[string]any, key string) (string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("argument %q must be a string", key)
	}
	return s, true, nil
}

func outgoingFromArgs(args map[string]any) (core.OutgoingRequest, error) {
	req := core.OutgoingRequest{}
	var err error
	op, err := argStr(args, "operation")
	if err != nil {
		return req, err
	}
	if op == "" {
		op = "messages.send"
	}
	req.Operation = op
	if req.AccountID, err = argReqStr(args, "account_id"); err != nil {
		return req, err
	}
	if req.ChatID, err = argReqStr(args, "chat_id"); err != nil {
		return req, err
	}
	if req.MessageID, err = argStr(args, "message_id"); err != nil {
		return req, err
	}
	if req.Text, err = argStr(args, "text"); err != nil {
		return req, err
	}
	if req.Format, err = argStr(args, "format"); err != nil {
		return req, err
	}
	if req.ReplyToID, err = argStr(args, "reply_to_id"); err != nil {
		return req, err
	}
	if req.Emoji, err = argStr(args, "emoji"); err != nil {
		return req, err
	}
	if req.FromChatID, err = argStr(args, "from_chat_id"); err != nil {
		return req, err
	}
	if req.AttachmentName, err = argStr(args, "attachment_name"); err != nil {
		return req, err
	}
	if req.AttachmentMime, err = argStr(args, "attachment_mime"); err != nil {
		return req, err
	}
	if req.TopicID, err = argStr(args, "topic_id"); err != nil {
		return req, err
	}
	if req.IdempotencyKey, err = argStr(args, "idempotency_key"); err != nil {
		return req, err
	}
	if req.ScheduledAt, err = argInt64(args, "scheduled_at"); err != nil {
		return req, err
	}
	return req, nil
}

func requireAllowedAccount(ctx context.Context, svc *core.Service, id core.Identity, accountID string) error {
	_, err := svc.Authorize(ctx, id, policies.Input{Operation: "account.info", AccountID: accountID, Now: time.Now()})
	return err
}

// resolveRelativeRange keeps the MCP-local helper name used by tests while
// sharing the canonical implementation with the admin API.
func resolveRelativeRange(now time.Time, period string, hours, days int) (time.Time, time.Time, bool, error) {
	return core.ResolveRelativeRange(now, period, hours, days)
}

func parseChatKind(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	norm := adapters.NormalizeChatKind(raw)
	if norm == "" {
		return "", nil
	}
	if norm == "chat" && !strings.EqualFold(raw, "chat") {
		return "", fmt.Errorf("unknown chat kind %q; use private, group, channel, saved or secret", raw)
	}
	return norm, nil
}

func chatFilterFromArgs(args map[string]any) (core.ChatFilter, error) {
	var f core.ChatFilter
	var err error
	rawKind, err := argStr(args, "kind")
	if err != nil {
		return f, err
	}
	if f.Kind, err = parseChatKind(rawKind); err != nil {
		return f, err
	}
	if f.Query, err = argStr(args, "query"); err != nil {
		return f, err
	}
	if f.UnreadOnly, err = argBool(args, "unread_only"); err != nil {
		return f, err
	}
	if f.PinnedOnly, err = argBool(args, "pinned_only"); err != nil {
		return f, err
	}
	if f.ExcludeArchived, err = argBool(args, "exclude_archived"); err != nil {
		return f, err
	}
	return f, nil
}

func messageQueryFromArgs(args map[string]any, now time.Time) (core.MessageQuery, core.ChatFilter, time.Time, time.Time, bool, error) {
	var q core.MessageQuery
	var cf core.ChatFilter
	var err error
	if q.ChatID, err = argStr(args, "chat_id"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.Limit, err = argInt(args, "limit", 0, 1, 500); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.BeforeID, err = argStr(args, "before_id"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.Query, err = argStr(args, "query"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.Pinned, err = argBool(args, "pinned"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.Refresh, err = argBool(args, "refresh"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.DateFrom, err = argTime(args, "date_from"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if q.DateTo, err = argTime(args, "date_to"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	period, err := argStr(args, "period")
	if err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	hours, err := argInt(args, "hours", 0, 1, 8760)
	if err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	days, err := argInt(args, "days", 0, 1, 3650)
	if err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	relFrom, relTo, used, err := resolveRelativeRange(now, period, hours, days)
	if err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if used {
		if !q.DateFrom.IsZero() || !q.DateTo.IsZero() {
			return q, cf, time.Time{}, time.Time{}, false, fmt.Errorf("use either period/hours/days or date_from/date_to, not both")
		}
		q.DateFrom, q.DateTo = relFrom, relTo
	}
	rawKind, err := argStr(args, "chat_kind")
	if err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if cf.Kind, err = parseChatKind(rawKind); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if cf.Query, err = argStr(args, "chat_query"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if cf.ExcludeArchived, err = argBool(args, "exclude_archived"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if cf.UnreadOnly, err = argBool(args, "unread_only"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	if cf.PinnedOnly, err = argBool(args, "pinned_only"); err != nil {
		return q, cf, time.Time{}, time.Time{}, false, err
	}
	return q, cf, relFrom, relTo, used, nil
}

func messageMap(m adapters.Message) map[string]any {
	raw, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func messagesResult(p core.MessagePage) map[string]any {
	msgs := make([]map[string]any, 0, len(p.Messages))
	for _, m := range p.Messages {
		msgs = append(msgs, messageMap(m))
	}
	return map[string]any{
		"messages": msgs, "count": len(msgs), "freshness": p.Freshness, "source": p.Source,
		"cached_at": p.CachedAt, "limit": p.Limit, "has_more": p.HasMore,
		"chats_scanned": p.ChatsScanned, "truncated": p.Truncated,
	}
}

func chatMap(c adapters.Chat) map[string]any {
	raw, _ := json.Marshal(c)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func coreMap(v any) map[string]any {
	raw, _ := json.Marshal(v)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func chatsResult(p core.ChatPage) map[string]any {
	chats := make([]map[string]any, 0, len(p.Chats))
	for _, c := range p.Chats {
		chats = append(chats, chatMap(c))
	}
	return map[string]any{
		"chats": chats, "freshness": p.Freshness, "source": p.Source,
		"cached_at": p.CachedAt, "limit": p.Limit, "offset": p.Offset, "total": p.Total, "has_more": p.HasMore,
	}
}

func init() {
	registerAccountTools()
	registerChatTools()
	registerMessageTools()
	registerOutgoingTools()
	registerExportTools()
	registerAccessTools()
	registerStorageTools()
	decorateTools()
}

// decorateTools attaches human titles, MCP annotations and output schemas so
// clients such as the ChatGPT custom MCP connector can present tools clearly
// and reason about side effects.
func decorateTools() {
	titles := map[string]string{
		"list_accounts": "List messenger accounts", "get_account_info": "Get account info",
		"get_account_status": "Get account connection status", "get_capabilities": "Get account capabilities",
		"get_profile": "Get OmniGate profile",
		"list_chats":  "List chats", "get_chat": "Get chat", "search_chats": "Search chats",
		"get_chat_members": "List chat members", "get_contacts": "List contacts",
		"get_unread_counts": "Get unread counts", "list_topics": "List forum topics",
		"mark_chat_read": "Mark chat as read",
		"get_messages":   "Get messages", "get_recent_messages": "Get recent messages",
		"get_messages_by_date": "Get messages by date", "get_pinned_messages": "Get pinned messages",
		"get_message": "Get message", "search_messages": "Search messages", "get_message_thread": "Get message thread",
		"create_draft": "Create draft", "update_draft": "Update draft", "send_message": "Send message",
		"reply_to_message": "Reply to message", "edit_message": "Edit message", "delete_message": "Delete message",
		"forward_message": "Forward message", "add_reaction": "Add reaction", "remove_reaction": "Remove reaction",
		"schedule_message": "Schedule message", "list_attachments": "List attachments",
		"get_attachment_info": "Get attachment info", "download_attachment": "Download attachment",
		"send_attachment": "Send attachment", "create_export": "Create export", "get_export_status": "Get export status",
		"list_exports": "List exports", "cancel_export": "Cancel export", "download_export": "Download export",
		"get_effective_permissions": "Get effective permissions", "request_access": "Request access",
		"get_approval_status": "Get approval status",
		"storage_list_vaults": "List storage vaults", "storage_info": "Get storage vault info",
		"storage_list": "List vault files", "storage_stat": "Stat vault path",
		"storage_read": "Read vault file", "storage_write": "Write vault file",
		"storage_edit": "Edit vault file", "storage_move": "Move or rename vault path",
		"storage_delete": "Delete vault path", "storage_mkdir": "Create vault directory",
		"storage_search": "Search vault files",
	}
	readOnly := map[string]bool{
		"list_accounts": true, "get_account_info": true, "get_account_status": true, "get_capabilities": true,
		"get_profile": true, "list_chats": true, "get_chat": true, "search_chats": true,
		"get_chat_members": true, "get_contacts": true, "get_unread_counts": true, "list_topics": true,
		"get_messages": true, "get_recent_messages": true, "get_messages_by_date": true,
		"get_pinned_messages": true, "get_message": true, "search_messages": true, "get_message_thread": true,
		"list_attachments": true, "get_attachment_info": true, "download_attachment": true,
		"get_export_status": true, "list_exports": true, "download_export": true,
		"get_effective_permissions": true, "get_approval_status": true, "request_access": true,
		"storage_list_vaults": true, "storage_info": true, "storage_list": true,
		"storage_stat": true, "storage_read": true, "storage_search": true,
	}
	destructive := map[string]bool{"delete_message": true, "remove_reaction": true, "storage_delete": true}
	localOnly := map[string]bool{
		"list_accounts": true, "get_profile": true, "create_draft": true, "update_draft": true,
		"create_export": true, "get_export_status": true, "list_exports": true, "cancel_export": true,
		"download_export": true, "get_effective_permissions": true, "request_access": true,
		"get_approval_status": true,
		"storage_list_vaults": true, "storage_info": true, "storage_list": true, "storage_stat": true,
		"storage_read": true, "storage_write": true, "storage_edit": true, "storage_move": true,
		"storage_delete": true, "storage_mkdir": true, "storage_search": true,
	}
	messagesSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"messages":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"count":         map[string]any{"type": "integer"},
			"freshness":     map[string]any{"type": "string"},
			"source":        map[string]any{"type": "string"},
			"has_more":      map[string]any{"type": "boolean"},
			"truncated":     map[string]any{"type": "boolean"},
			"chats_scanned": map[string]any{"type": "integer"},
			"scope":         map[string]any{"type": "string"},
			"range_from":    map[string]any{"type": "string"},
			"range_to":      map[string]any{"type": "string"},
		},
	}
	chatsSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"chats":     map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"total":     map[string]any{"type": "integer"},
			"freshness": map[string]any{"type": "string"},
			"source":    map[string]any{"type": "string"},
			"has_more":  map[string]any{"type": "boolean"},
			"limit":     map[string]any{"type": "integer"},
			"offset":    map[string]any{"type": "integer"},
		},
	}
	for name, def := range tools {
		if def.Title == "" {
			def.Title = titles[name]
		}
		if len(def.Annotations) == 0 {
			ro := readOnly[name]
			def.Annotations = map[string]any{
				"readOnlyHint": ro, "destructiveHint": destructive[name], "openWorldHint": !localOnly[name],
			}
		}
		if len(def.OutputSchema) == 0 {
			switch name {
			case "get_messages", "get_recent_messages", "get_messages_by_date", "get_pinned_messages", "search_messages", "get_message_thread":
				def.OutputSchema = messagesSchema
			case "list_chats", "search_chats":
				def.OutputSchema = chatsSchema
			}
		}
		tools[name] = def
	}
}
