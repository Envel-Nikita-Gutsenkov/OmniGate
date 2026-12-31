// Package botcmd provides the transport-independent Telegram bot command
// layer: command parsing, help rendering, owner rate limiting and short
// human-readable statistics. It has no dependency on the gateway service so it
// can be tested and reused independently.
package botcmd

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Command is a parsed bot command. IsCommand is false for free-form text, in
// which case Arg contains the full original message.
type Command struct {
	Name      string
	Arg       string
	IsCommand bool
}

// Parse extracts a /command and its argument from a message. A leading bot
// username suffix (/status@my_bot) is stripped and the command name is
// lower-cased; the argument keeps its original case and spacing.
func Parse(text string) Command {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return Command{Arg: text}
	}
	parts := strings.SplitN(text, " ", 2)
	name := strings.ToLower(strings.TrimSpace(parts[0]))
	if i := strings.Index(name, "@"); i > 0 {
		name = name[:i]
	}
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}
	return Command{Name: name, Arg: arg, IsCommand: true}
}

// SplitArg separates the first whitespace-delimited token (for example a chat
// id) from the rest of the argument text.
func SplitArg(arg string) (first, rest string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "", ""
	}
	parts := strings.SplitN(arg, " ", 2)
	first = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		rest = strings.TrimSpace(parts[1])
	}
	return first, rest
}

// HelpEntry describes one command in a generated help message.
type HelpEntry struct {
	Usage       string
	Description string
}

// FormatHelp renders a compact help message grouped in the given order.
func FormatHelp(title string, entries []HelpEntry, footer string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(title))
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	for _, e := range entries {
		if strings.TrimSpace(e.Usage) == "" {
			continue
		}
		if strings.TrimSpace(e.Description) == "" {
			fmt.Fprintf(&b, "%s\n", e.Usage)
			continue
		}
		fmt.Fprintf(&b, "%s — %s\n", e.Usage, e.Description)
	}
	if footer = strings.TrimSpace(footer); footer != "" {
		b.WriteString("\n")
		b.WriteString(footer)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// Limiter is a small in-memory sliding-window rate limiter keyed by user id.
// It protects the owner command handler from accidental command storms or
// duplicate callback deliveries.
type Limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[int64][]time.Time
	now    func() time.Time
}

// NewLimiter allows at most limit actions per window for each key. A
// non-positive limit disables limiting.
func NewLimiter(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, hits: map[int64][]time.Time{}, now: time.Now}
}

// Allow reports whether an action for key is allowed right now and records it.
func (l *Limiter) Allow(key int64) bool {
	if l == nil || l.limit <= 0 || l.window <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	items := l.hits[key]
	kept := items[:0]
	for _, ts := range items {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	// Drop stale keys occasionally so the map cannot grow without bound.
	if len(l.hits) > 1024 {
		for k, v := range l.hits {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.hits, k)
			}
		}
	}
	return true
}

// Stats is a transport-independent snapshot used to render /stats.
type Stats struct {
	Active         bool
	Provider       string
	Model          string
	Pending        int
	Chats          int
	Memories       int
	Repos          int
	Requests       int64
	Drafts         int64
	Approved       int64
	Rejected       int64
	Sent           int64
	AutoSent       int64
	Errors         int64
	Feedbacks      int64
	TodayRequests  int64
	TodayDrafts    int64
	TodaySent      int64
	TodayAutoSent  int64
	TodayErrors    int64
	TodayApproved  int64
	TodayRejected  int64
	TodayFeedbacks int64
}

func dash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "—"
	}
	return v
}

// FormatStats renders a clear, grouped status summary for the owner chat.
func FormatStats(s Stats) string {
	var b strings.Builder
	state := "disabled"
	if s.Active {
		state = "active"
	}
	fmt.Fprintf(&b, "AI assistant: %s\n", state)
	fmt.Fprintf(&b, "Provider: %s · Model: %s\n", dash(s.Provider), dash(s.Model))
	fmt.Fprintf(&b, "Pending approval: %d · Chats: %d · Memories: %d · Repos: %d\n", s.Pending, s.Chats, s.Memories, s.Repos)
	b.WriteString("\nToday (UTC):\n")
	fmt.Fprintf(&b, "• Provider calls: %d\n", s.TodayRequests)
	fmt.Fprintf(&b, "• Drafts generated: %d\n", s.TodayDrafts)
	fmt.Fprintf(&b, "• Sent: %d (auto: %d)\n", s.TodaySent, s.TodayAutoSent)
	fmt.Fprintf(&b, "• Approved manually: %d · Rejected: %d\n", s.TodayApproved, s.TodayRejected)
	fmt.Fprintf(&b, "• Errors: %d · Feedback saved: %d\n", s.TodayErrors, s.TodayFeedbacks)
	b.WriteString("\nAll time:\n")
	fmt.Fprintf(&b, "• Provider calls: %d\n", s.Requests)
	fmt.Fprintf(&b, "• Drafts generated: %d\n", s.Drafts)
	fmt.Fprintf(&b, "• Approved manually: %d · Rejected: %d\n", s.Approved, s.Rejected)
	fmt.Fprintf(&b, "• Sent: %d (auto: %d)\n", s.Sent, s.AutoSent)
	fmt.Fprintf(&b, "• Errors: %d · Feedback saved: %d\n", s.Errors, s.Feedbacks)
	if s.Requests > 0 {
		fmt.Fprintf(&b, "\nDraft success rate: %d%%\n", percent(s.Drafts, s.Requests))
	}
	if s.Approved+s.Rejected > 0 {
		fmt.Fprintf(&b, "Manual approval rate: %d%%\n", percent(s.Approved, s.Approved+s.Rejected))
	}
	return strings.TrimRight(b.String(), "\n")
}

func percent(part, total int64) int64 {
	if total <= 0 {
		return 0
	}
	v := part * 100 / total
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
