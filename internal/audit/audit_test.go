package audit

import (
	"context"
	"strings"
	"testing"

	"private-gateway/internal/storage"
)

func newLogger(t *testing.T) *Logger {
	t.Helper()
	store, err := storage.Open(t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store)
}

func TestRecordListCountsStats(t *testing.T) {
	l := newLogger(t)
	ctx := context.Background()

	l.Record(ctx, Event{
		Timestamp: 1000, ClientID: "c1", AccountID: "a1",
		Operation: "messages.read", PolicyDecision: "allow", Result: "ok",
		Records: 3, DurationMS: 12, CorrelationID: "corr-1", Detail: "normal detail",
	})
	l.Record(ctx, Event{
		Timestamp: 1001, ClientID: "c1", AccountID: "a1",
		Operation: "messages.send", PolicyDecision: "deny", Result: "error",
		Records: 0, DurationMS: 5, ErrorCategory: "policy",
	})
	l.Record(ctx, Event{
		Timestamp: 1002, ClientID: "c2", AccountID: "a2",
		Operation: "messages.read", PolicyDecision: "allow", Result: "ok",
		Records: 1, DurationMS: 3,
	})

	all, err := l.List(ctx, Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("want 3 events, got %d", len(all))
	}
	// Ordered by id DESC (newest first).
	if all[0].Operation != "messages.read" || all[0].ClientID != "c2" {
		t.Fatalf("unexpected order: %+v", all[0])
	}
	if all[0].Timestamp == 0 {
		t.Fatalf("expected auto-filled timestamp for zero Timestamp")
	}

	// Filters.
	byClient, err := l.List(ctx, Filter{ClientID: "c1"})
	if err != nil || len(byClient) != 2 {
		t.Fatalf("filter client: len=%d err=%v", len(byClient), err)
	}
	byAccount, err := l.List(ctx, Filter{AccountID: "a2"})
	if err != nil || len(byAccount) != 1 {
		t.Fatalf("filter account: len=%d err=%v", len(byAccount), err)
	}
	byOp, err := l.List(ctx, Filter{Operation: "messages.send"})
	if err != nil || len(byOp) != 1 {
		t.Fatalf("filter operation: len=%d err=%v", len(byOp), err)
	}
	byResult, err := l.List(ctx, Filter{Result: "error"})
	if err != nil || len(byResult) != 1 {
		t.Fatalf("filter result: len=%d err=%v", len(byResult), err)
	}
	// BeforeID pagination.
	before, err := l.List(ctx, Filter{BeforeID: all[0].ID})
	if err != nil || len(before) != 2 {
		t.Fatalf("before id: len=%d err=%v", len(before), err)
	}
	// Limit.
	limited, err := l.List(ctx, Filter{Limit: 1})
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit: len=%d err=%v", len(limited), err)
	}

	total, failed, err := l.Counts(ctx)
	if err != nil {
		t.Fatalf("Counts: %v", err)
	}
	if total != 3 || failed != 1 {
		t.Fatalf("Counts = (%d, %d), want (3, 1)", total, failed)
	}

	stats, err := l.Stats(ctx, 0)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats["messages.read"] != 2 || stats["messages.send"] != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	// Stats honors since.
	statsRecent, err := l.Stats(ctx, all[0].Timestamp)
	if err != nil {
		t.Fatalf("Stats recent: %v", err)
	}
	if statsRecent["messages.read"] != 1 || len(statsRecent) != 1 {
		t.Fatalf("unexpected recent stats: %+v", statsRecent)
	}
}

func TestSanitizeDetail(t *testing.T) {
	l := newLogger(t)
	ctx := context.Background()

	sensitive := []string{
		"password=hunter2",
		"my TOKEN is abc123",
		"Authorization: Bearer xyz",
		"api_hash: deadbeef",
		"client secret value",
	}
	for i, detail := range sensitive {
		ok := false
		_ = i
		_ = ok
		l.Record(ctx, Event{
			ClientID: "c", Operation: "op", Result: "ok",
			Detail: detail,
		})
	}

	events, err := l.List(ctx, Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(events) != len(sensitive) {
		t.Fatalf("want %d events, got %d", len(sensitive), len(events))
	}
	for _, ev := range events {
		if ev.Detail != "[redacted]" {
			t.Fatalf("detail was not redacted: %q", ev.Detail)
		}
	}

	// Safe detail is preserved.
	l.Record(ctx, Event{ClientID: "c", Operation: "op", Result: "ok", Detail: "chat list fetched"})
	// Over-long detail is truncated to 512 bytes.
	long := strings.Repeat("a", 700)
	l.Record(ctx, Event{ClientID: "c", Operation: "op", Result: "ok", Detail: long})

	events, err = l.List(ctx, Filter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if events[1].Detail != "chat list fetched" {
		t.Fatalf("safe detail altered: %q", events[1].Detail)
	}
	if len(events[0].Detail) != 512 {
		t.Fatalf("long detail length = %d, want 512", len(events[0].Detail))
	}
}
