package mcp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestArgStrAndReqStr(t *testing.T) {
	if v, err := argStr(nil, "x"); err != nil || v != "" {
		t.Fatalf("nil map: %q %v", v, err)
	}
	if v, err := argStr(map[string]any{"x": "  hi  "}, "x"); err != nil || v != "hi" {
		t.Fatalf("trim: %q %v", v, err)
	}
	if _, err := argStr(map[string]any{"x": 12}, "x"); err == nil {
		t.Fatal("non-string should error")
	}
	if _, err := argReqStr(map[string]any{"x": "   "}, "x"); err == nil || !strings.Contains(err.Error(), "is required") {
		t.Fatalf("blank required: %v", err)
	}
	if v, err := argReqStr(map[string]any{"x": "ok"}, "x"); err != nil || v != "ok" {
		t.Fatalf("required ok: %q %v", v, err)
	}
}

func TestArgIntVariants(t *testing.T) {
	if n, err := argInt(nil, "n", 7, 1, 10); err != nil || n != 7 {
		t.Fatalf("default: %d %v", n, err)
	}
	cases := []struct {
		name string
		in   any
		want int
		err  bool
	}{
		{"float-int", float64(5), 5, false},
		{"float-frac", 5.5, 0, true},
		{"int", 4, 4, false},
		{"int64", int64(3), 3, false},
		{"json-number", json.Number("6"), 6, false},
		{"json-number-frac", json.Number("6.5"), 0, true},
		{"string", "5", 0, true},
		{"below-min", float64(0), 0, true},
		{"above-max", float64(11), 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, err := argInt(map[string]any{"n": tc.in}, "n", 0, 1, 10)
			if tc.err {
				if err == nil {
					t.Fatalf("expected error, got %d", n)
				}
				return
			}
			if err != nil || n != tc.want {
				t.Fatalf("got %d err=%v want %d", n, err, tc.want)
			}
		})
	}
	// max=0 means no upper bound.
	if n, err := argInt(map[string]any{"n": float64(100)}, "n", 0, 0, 0); err != nil || n != 100 {
		t.Fatalf("unbounded max: %d %v", n, err)
	}
}

func TestArgBoolAndInt64AndTime(t *testing.T) {
	if v, err := argBool(map[string]any{"b": true}, "b"); err != nil || !v {
		t.Fatalf("bool true: %v %v", v, err)
	}
	if _, err := argBool(map[string]any{"b": "yes"}, "b"); err == nil {
		t.Fatal("non-bool should error")
	}
	if v, err := argBool(nil, "b"); err != nil || v {
		t.Fatalf("missing bool: %v %v", v, err)
	}

	if v, err := argInt64(map[string]any{"n": float64(42.9)}, "n"); err != nil || v != 42 {
		t.Fatalf("float truncation: %d %v", v, err)
	}
	if v, err := argInt64(map[string]any{"n": "123"}, "n"); err != nil || v != 123 {
		t.Fatalf("string int64: %d %v", v, err)
	}
	if v, err := argInt64(map[string]any{"n": ""}, "n"); err != nil || v != 0 {
		t.Fatalf("empty string: %d %v", v, err)
	}
	if _, err := argInt64(map[string]any{"n": "abc"}, "n"); err == nil {
		t.Fatal("bad string should error")
	}
	if _, err := argInt64(map[string]any{"n": 5}, "n"); err == nil {
		t.Fatal("int should be rejected by argInt64")
	}

	ts, err := argTime(map[string]any{"t": float64(1700000000)}, "t")
	if err != nil || ts.Unix() != 1700000000 || ts.Location() != time.UTC {
		t.Fatalf("unix float: %v %v", ts, err)
	}
	ts, err = argTime(map[string]any{"t": "2024-01-02T03:04:05Z"}, "t")
	if err != nil || ts.Year() != 2024 {
		t.Fatalf("rfc3339: %v %v", ts, err)
	}
	ts, err = argTime(map[string]any{"t": "  "}, "t")
	if err != nil || !ts.IsZero() {
		t.Fatalf("blank time: %v %v", ts, err)
	}
	if _, err := argTime(map[string]any{"t": "not-a-time"}, "t"); err == nil {
		t.Fatal("invalid time should error")
	}
	if _, err := argTime(map[string]any{"t": 123}, "t"); err == nil {
		t.Fatal("int time should error")
	}
}

func TestArgStringListAndRawString(t *testing.T) {
	got, err := argStringList(map[string]any{"xs": []any{" a ", "b"}}, "xs")
	if err != nil || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("string list: %v %v", got, err)
	}
	if _, err := argStringList(map[string]any{"xs": []any{"a", 1}}, "xs"); err == nil {
		t.Fatal("non-string item should error")
	}
	if _, err := argStringList(map[string]any{"xs": []string{"a"}}, "xs"); err == nil {
		t.Fatal("[]string should error; only []any accepted")
	}
	if got, ok, err := argRawString(map[string]any{"s": "  spaced  "}, "s"); err != nil || !ok || got != "  spaced  " {
		t.Fatalf("raw string: %q %v %v", got, ok, err)
	}
	if _, ok, err := argRawString(map[string]any{}, "s"); err != nil || ok {
		t.Fatalf("missing raw: %v %v", ok, err)
	}
	if _, _, err := argRawString(map[string]any{"s": 1}, "s"); err == nil {
		t.Fatal("non-string raw should error")
	}
}

func TestOutgoingFromArgs(t *testing.T) {
	req, err := outgoingFromArgs(map[string]any{
		"account_id": "acct", "chat_id": "chat", "text": " hi ",
		"message_id": "m1", "reply_to_id": "r1", "emoji": "ok",
		"from_chat_id": "src", "topic_id": "t1", "format": "md",
		"attachment_name": "f.txt", "attachment_mime": "text/plain",
		"idempotency_key": "k1", "scheduled_at": float64(99),
	})
	if err != nil {
		t.Fatalf("outgoingFromArgs: %v", err)
	}
	if req.Operation != "messages.send" || req.AccountID != "acct" || req.ChatID != "chat" || req.Text != "hi" {
		t.Fatalf("basic fields: %+v", req)
	}
	if req.ScheduledAt != 99 || req.ReplyToID != "r1" || req.FromChatID != "src" || req.TopicID != "t1" {
		t.Fatalf("optional fields: %+v", req)
	}
	if req.AttachmentName != "f.txt" || req.AttachmentMime != "text/plain" || req.IdempotencyKey != "k1" || req.Format != "md" {
		t.Fatalf("attachment/meta fields: %+v", req)
	}

	if _, err := outgoingFromArgs(map[string]any{"account_id": "a"}); err == nil || !strings.Contains(err.Error(), "chat_id") {
		t.Fatalf("missing chat_id: %v", err)
	}
	if _, err := outgoingFromArgs(map[string]any{"chat_id": "c"}); err == nil || !strings.Contains(err.Error(), "account_id") {
		t.Fatalf("missing account_id: %v", err)
	}
	if _, err := outgoingFromArgs(map[string]any{"account_id": "a", "chat_id": "c", "scheduled_at": "bad"}); err == nil {
		t.Fatal("bad scheduled_at should error")
	}
}

func TestParseChatKindAndFilters(t *testing.T) {
	cases := map[string]string{
		"":        "",
		"any":     "",
		"all":     "",
		"groups":  "group",
		"GROUP":   "group",
		"private": "private",
		"channel": "channel",
		"saved":   "saved",
		"secret":  "secret",
	}
	for raw, want := range cases {
		got, err := parseChatKind(raw)
		if err != nil || got != want {
			t.Fatalf("parseChatKind(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}

	f, err := chatFilterFromArgs(map[string]any{
		"kind": "groups", "query": " team ", "unread_only": true,
		"pinned_only": true, "exclude_archived": true,
	})
	if err != nil {
		t.Fatalf("chatFilterFromArgs: %v", err)
	}
	if f.Kind != "group" || f.Query != "team" || !f.UnreadOnly || !f.PinnedOnly || !f.ExcludeArchived {
		t.Fatalf("filter: %+v", f)
	}
	if _, err := chatFilterFromArgs(map[string]any{"unread_only": "yes"}); err == nil {
		t.Fatal("bad bool should error")
	}
}

func TestMessageQueryFromArgs(t *testing.T) {
	now := time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)
	q, cf, from, to, used, err := messageQueryFromArgs(map[string]any{
		"chat_id": "chat", "limit": float64(10), "before_id": "m9",
		"query": "hello", "pinned": true, "refresh": true,
		"date_from": "2024-04-01T00:00:00Z", "date_to": "2024-04-02T00:00:00Z",
		"chat_kind": "group", "chat_query": "work",
		"exclude_archived": true, "unread_only": true, "pinned_only": false,
	}, now)
	if err != nil {
		t.Fatalf("messageQueryFromArgs: %v", err)
	}
	if q.ChatID != "chat" || q.Limit != 10 || q.BeforeID != "m9" || !q.Pinned || !q.Refresh {
		t.Fatalf("query fields: %+v", q)
	}
	if used || !from.IsZero() || !to.IsZero() || q.DateFrom.IsZero() || q.DateTo.IsZero() {
		t.Fatalf("explicit range: used=%v from=%v to=%v q=%+v", used, from, to, q)
	}
	if cf.Kind != "group" || cf.Query != "work" || !cf.ExcludeArchived || !cf.UnreadOnly || cf.PinnedOnly {
		t.Fatalf("chat filter: %+v", cf)
	}

	q, _, from, to, used, err = messageQueryFromArgs(map[string]any{"period": "last_24h"}, now)
	if err != nil || !used || !q.DateFrom.Equal(from) || !q.DateTo.Equal(to) {
		t.Fatalf("relative range: used=%v q=%+v from=%v to=%v err=%v", used, q, from, to, err)
	}
	if !to.Equal(now) || to.Sub(from) != 24*time.Hour {
		t.Fatalf("relative range bounds: from=%v to=%v", from, to)
	}

	if _, _, _, _, _, err := messageQueryFromArgs(map[string]any{
		"period": "last_24h", "date_from": "2024-04-01T00:00:00Z",
	}, now); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("conflicting ranges: %v", err)
	}
	if _, _, _, _, _, err := messageQueryFromArgs(map[string]any{"limit": float64(0)}, now); err == nil {
		t.Fatal("zero limit out of range should error")
	}
	if _, _, _, _, _, err := messageQueryFromArgs(map[string]any{"hours": float64(0)}, now); err == nil {
		t.Fatal("zero hours out of range should error")
	}
}

func TestCallToolValidation(t *testing.T) {
	env := newMCPTestEnv(t)
	client := env.createClient("validation", mcpAllowAllPolicy())

	if _, err := env.call(client, "no_such_tool", nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("unknown tool: %v", err)
	}
	if _, err := env.call(client, "list_accounts", map[string]any{"bogus": 1}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("unexpected arg: %v", err)
	}
	if _, err := env.call(client, "get_account_info", map[string]any{}); err == nil || !strings.Contains(err.Error(), "missing required argument") {
		t.Fatalf("missing required: %v", err)
	}
	// Required check only tests key presence; nil falls through to the handler.
	if _, err := env.call(client, "get_account_info", map[string]any{"account_id": nil}); err == nil {
		t.Fatal("nil account_id should be rejected by handler")
	}
}
