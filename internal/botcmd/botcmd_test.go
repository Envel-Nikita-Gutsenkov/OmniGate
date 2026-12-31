package botcmd

import (
	"strings"
	"testing"
	"time"
)

func TestParseAndSplitArg(t *testing.T) {
	c := Parse("  /STATUS@example_bot  ")
	if !c.IsCommand || c.Name != "/status" || c.Arg != "" {
		t.Fatalf("unexpected parse: %+v", c)
	}
	c = Parse("/chatrule -100123 Never promise deadlines")
	if !c.IsCommand || c.Name != "/chatrule" || c.Arg != "-100123 Never promise deadlines" {
		t.Fatalf("unexpected parse with arg: %+v", c)
	}
	first, rest := SplitArg(c.Arg)
	if first != "-100123" || rest != "Never promise deadlines" {
		t.Fatalf("unexpected split: %q / %q", first, rest)
	}
	c = Parse("комментарий без команды")
	if c.IsCommand || c.Arg != "комментарий без команды" {
		t.Fatalf("free-form should not be a command: %+v", c)
	}
	if first, rest := SplitArg("  "); first != "" || rest != "" {
		t.Fatalf("expected empty split, got %q / %q", first, rest)
	}
}

func TestLimiterSlidingWindow(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(2, time.Minute)
	l.now = func() time.Time { return now }
	if !l.Allow(1) || !l.Allow(1) {
		t.Fatal("first two actions should be allowed")
	}
	if l.Allow(1) {
		t.Fatal("third action in the same window must be rejected")
	}
	if !l.Allow(2) {
		t.Fatal("other users must not be affected")
	}
	now = now.Add(61 * time.Second)
	if !l.Allow(1) {
		t.Fatal("action after window expiry should be allowed")
	}
	if NewLimiter(0, time.Minute).Allow(1) != true {
		t.Fatal("zero limit should disable limiting")
	}
}

func TestFormatHelpAndStats(t *testing.T) {
	help := FormatHelp("Title", []HelpEntry{
		{Usage: "/status", Description: "Show status"},
		{Usage: "/pending", Description: ""},
		{Usage: " ", Description: "ignored"},
	}, "Footer")
	if !strings.Contains(help, "/status — Show status") || !strings.Contains(help, "/pending\n") || !strings.Contains(help, "Footer") {
		t.Fatalf("unexpected help:\n%s", help)
	}
	stats := FormatStats(Stats{
		Active: true, Provider: "commandcode", Model: "model-x",
		Pending: 2, Chats: 3, Memories: 4, Repos: 1,
		Requests: 10, Drafts: 8, Approved: 3, Rejected: 1, Sent: 6, AutoSent: 2, Errors: 1,
		TodayRequests: 2, TodayDrafts: 1, TodaySent: 1, TodayErrors: 0,
	})
	for _, want := range []string{
		"AI assistant: active", "Provider: commandcode · Model: model-x",
		"Pending approval: 2 · Chats: 3 · Memories: 4 · Repos: 1",
		"Today (UTC):", "Provider calls: 10", "Drafts generated: 8",
		"Sent: 6 (auto: 2)", "Approved manually: 3 · Rejected: 1",
		"Draft success rate: 80%", "Manual approval rate: 75%",
	} {
		if !strings.Contains(stats, want) {
			t.Fatalf("stats missing %q:\n%s", want, stats)
		}
	}
	disabled := FormatStats(Stats{})
	if !strings.Contains(disabled, "AI assistant: disabled") || !strings.Contains(disabled, "Provider: — · Model: —") {
		t.Fatalf("unexpected empty stats:\n%s", disabled)
	}
}
