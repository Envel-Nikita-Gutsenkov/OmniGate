package assistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Trigger limits (also enforced on save).
const (
	MaxTriggersJSONBytes = 4000
	MaxTriggerKeywords   = 50
	MaxTriggerKeywordLen = 100
	MinDelaySec          = 0
	MaxDelaySec          = 3600
	MaxCooldownSec       = 86400
	MaxPerHourLimit      = 1000
)

// QuietHours defines a local-time window where the assistant stays silent.
// Windows crossing midnight (From > To) are supported.
type QuietHours struct {
	From string `json:"from,omitempty"` // HH:MM local
	To   string `json:"to,omitempty"`   // HH:MM local
}

// Triggers is the per-chat triggers_json payload.
type Triggers struct {
	DelaySec          int        `json:"delay_sec,omitempty"`
	CooldownSec       int        `json:"cooldown_sec,omitempty"`
	OnlyWhenMentioned bool       `json:"only_when_mentioned,omitempty"`
	OnlyReplies       bool       `json:"only_replies,omitempty"`
	KeywordsInclude   []string   `json:"keywords_include,omitempty"`
	KeywordsSkip      []string   `json:"keywords_skip,omitempty"`
	QuietHours        QuietHours `json:"quiet_hours,omitempty"`
	MaxPerHour        int        `json:"max_per_hour,omitempty"`
}

// ParseTriggers decodes and validates triggers_json. Empty input yields the
// zero (unrestricted) triggers.
func ParseTriggers(raw string) (Triggers, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" || raw == "{}" {
		return Triggers{}, nil
	}
	if len(raw) > MaxTriggersJSONBytes {
		return Triggers{}, fmt.Errorf("triggers_json is too large")
	}
	var t Triggers
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return Triggers{}, fmt.Errorf("invalid triggers_json: %v", err)
	}
	if err := t.NormalizeAndValidate(); err != nil {
		return Triggers{}, err
	}
	return t, nil
}

// NormalizeAndValidate cleans up fields in place and enforces bounds.
func (t *Triggers) NormalizeAndValidate() error {
	if t.DelaySec < MinDelaySec || t.DelaySec > MaxDelaySec {
		return fmt.Errorf("triggers.delay_sec must be between %d and %d", MinDelaySec, MaxDelaySec)
	}
	if t.CooldownSec < 0 || t.CooldownSec > MaxCooldownSec {
		return fmt.Errorf("triggers.cooldown_sec must be between 0 and %d", MaxCooldownSec)
	}
	if t.MaxPerHour < 0 || t.MaxPerHour > MaxPerHourLimit {
		return fmt.Errorf("triggers.max_per_hour must be between 0 and %d", MaxPerHourLimit)
	}
	var err error
	if t.KeywordsInclude, err = normalizeKeywords(t.KeywordsInclude); err != nil {
		return fmt.Errorf("triggers.keywords_include: %v", err)
	}
	if t.KeywordsSkip, err = normalizeKeywords(t.KeywordsSkip); err != nil {
		return fmt.Errorf("triggers.keywords_skip: %v", err)
	}
	if err := validateQuietHours(t.QuietHours); err != nil {
		return err
	}
	return nil
}

func normalizeKeywords(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		kw := strings.TrimSpace(raw)
		if kw == "" {
			continue
		}
		if len([]rune(kw)) > MaxTriggerKeywordLen {
			return nil, fmt.Errorf("keyword is too long")
		}
		lower := strings.ToLower(kw)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, kw)
		if len(out) > MaxTriggerKeywords {
			return nil, fmt.Errorf("too many keywords (max %d)", MaxTriggerKeywords)
		}
	}
	return out, nil
}

func validateQuietHours(q QuietHours) error {
	from, to := strings.TrimSpace(q.From), strings.TrimSpace(q.To)
	if from == "" && to == "" {
		return nil
	}
	if from == "" || to == "" {
		return fmt.Errorf("triggers.quiet_hours requires both from and to (HH:MM)")
	}
	if _, err := time.Parse("15:04", from); err != nil {
		return fmt.Errorf("triggers.quiet_hours.from must be HH:MM")
	}
	if _, err := time.Parse("15:04", to); err != nil {
		return fmt.Errorf("triggers.quiet_hours.to must be HH:MM")
	}
	return nil
}

// MarshalJSON serializes the triggers as compact JSON, omitting empty
// sections so the zero value encodes to "{}".
func (t Triggers) MarshalJSON() ([]byte, error) {
	type wire struct {
		DelaySec          int         `json:"delay_sec,omitempty"`
		CooldownSec       int         `json:"cooldown_sec,omitempty"`
		OnlyWhenMentioned bool        `json:"only_when_mentioned,omitempty"`
		OnlyReplies       bool        `json:"only_replies,omitempty"`
		KeywordsInclude   []string    `json:"keywords_include,omitempty"`
		KeywordsSkip      []string    `json:"keywords_skip,omitempty"`
		QuietHours        *QuietHours `json:"quiet_hours,omitempty"`
		MaxPerHour        int         `json:"max_per_hour,omitempty"`
	}
	w := wire{
		DelaySec:          t.DelaySec,
		CooldownSec:       t.CooldownSec,
		OnlyWhenMentioned: t.OnlyWhenMentioned,
		OnlyReplies:       t.OnlyReplies,
		KeywordsInclude:   t.KeywordsInclude,
		KeywordsSkip:      t.KeywordsSkip,
		MaxPerHour:        t.MaxPerHour,
	}
	if strings.TrimSpace(t.QuietHours.From) != "" || strings.TrimSpace(t.QuietHours.To) != "" {
		q := t.QuietHours
		w.QuietHours = &q
	}
	return json.Marshal(w)
}

// Encode serializes the triggers as compact JSON (always an object).
func (t Triggers) Encode() string {
	b, err := json.Marshal(t)
	if err != nil || len(b) == 0 {
		return "{}"
	}
	return string(b)
}

// TriggerInput is the runtime state needed to evaluate triggers for one
// incoming message.
type TriggerInput struct {
	Text            string
	Mentioned       bool
	IsReply         bool
	Now             time.Time // local time
	LastReplyAt     time.Time // zero when the assistant never replied
	RepliesLastHour int
}

// TriggerResult is the outcome of evaluating triggers.
type TriggerResult struct {
	Allow      bool
	SkipReason string
	Delay      time.Duration
}

// Evaluate decides whether the assistant should handle this message now.
// Checks run in a fixed, deterministic order so the skip reason is stable.
func (t Triggers) Evaluate(in TriggerInput) TriggerResult {
	text := strings.ToLower(in.Text)
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	if inQuietHours(t.QuietHours, in.Now) {
		return TriggerResult{SkipReason: "quiet_hours"}
	}
	if len(t.KeywordsSkip) > 0 && containsAnyKeyword(text, t.KeywordsSkip) {
		return TriggerResult{SkipReason: "keywords_skip"}
	}
	if len(t.KeywordsInclude) > 0 && !containsAnyKeyword(text, t.KeywordsInclude) {
		return TriggerResult{SkipReason: "keywords_include"}
	}
	if t.OnlyWhenMentioned && !in.Mentioned {
		return TriggerResult{SkipReason: "only_when_mentioned"}
	}
	if t.OnlyReplies && !in.IsReply {
		return TriggerResult{SkipReason: "only_replies"}
	}
	if t.CooldownSec > 0 && !in.LastReplyAt.IsZero() {
		if in.Now.Sub(in.LastReplyAt) < time.Duration(t.CooldownSec)*time.Second {
			return TriggerResult{SkipReason: "cooldown"}
		}
	}
	if t.MaxPerHour > 0 && in.RepliesLastHour >= t.MaxPerHour {
		return TriggerResult{SkipReason: "max_per_hour"}
	}
	return TriggerResult{
		Allow: true,
		Delay: time.Duration(t.DelaySec) * time.Second,
	}
}

func containsAnyKeyword(lowerText string, keywords []string) bool {
	for _, kw := range keywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k != "" && strings.Contains(lowerText, k) {
			return true
		}
	}
	return false
}

func inQuietHours(q QuietHours, now time.Time) bool {
	from, to := strings.TrimSpace(q.From), strings.TrimSpace(q.To)
	if from == "" || to == "" {
		return false
	}
	parse := func(s string) (int, bool) {
		tm, err := time.Parse("15:04", s)
		if err != nil {
			return 0, false
		}
		return tm.Hour()*60 + tm.Minute(), true
	}
	f, ok1 := parse(from)
	e, ok2 := parse(to)
	if !ok1 || !ok2 {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if f == e {
		return false
	}
	if f < e {
		return cur >= f && cur < e
	}
	// Crosses midnight, e.g. 22:00 -> 08:00.
	return cur >= f || cur < e
}

// Mentioned reports whether text mentions one of the names (case-insensitive).
// Names may be supplied with or without a leading "@".
func Mentioned(text string, names []string) bool {
	lower := strings.ToLower(text)
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		name = strings.TrimPrefix(name, "@")
		if name == "" {
			continue
		}
		if strings.Contains(lower, "@"+name) {
			return true
		}
	}
	return false
}
