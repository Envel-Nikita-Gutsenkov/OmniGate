package assistant

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseTriggers(t *testing.T) {
	t.Run("empty and defaults", func(t *testing.T) {
		for _, raw := range []string{"", "   ", "{}", "null"} {
			got, err := ParseTriggers(raw)
			if err != nil {
				t.Fatalf("raw %q: %v", raw, err)
			}
			if !reflect.DeepEqual(got, Triggers{}) {
				t.Fatalf("raw %q: expected zero triggers, got %+v", raw, got)
			}
		}
	})
	t.Run("valid full", func(t *testing.T) {
		raw := `{"delay_sec":5,"cooldown_sec":60,"only_when_mentioned":true,"only_replies":true,"keywords_include":["цена","Цена"," "],"keywords_skip":["спам"],"quiet_hours":{"from":"22:00","to":"08:00"},"max_per_hour":10}`
		got, err := ParseTriggers(raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.DelaySec != 5 || got.CooldownSec != 60 || !got.OnlyWhenMentioned || !got.OnlyReplies || got.MaxPerHour != 10 {
			t.Fatalf("fields not parsed: %+v", got)
		}
		if len(got.KeywordsInclude) != 1 || got.KeywordsInclude[0] != "цена" {
			t.Fatalf("keywords not deduped/trimmed: %v", got.KeywordsInclude)
		}
		if got.QuietHours.From != "22:00" || got.QuietHours.To != "08:00" {
			t.Fatalf("quiet hours: %+v", got.QuietHours)
		}
	})
	invalid := []struct {
		name string
		raw  string
	}{
		{"invalid json", `{"delay_sec":`},
		{"negative delay", `{"delay_sec":-1}`},
		{"delay too large", `{"delay_sec":3601}`},
		{"cooldown too large", `{"cooldown_sec":86401}`},
		{"max_per_hour too large", `{"max_per_hour":1001}`},
		{"quiet hours partial", `{"quiet_hours":{"from":"22:00"}}`},
		{"quiet hours bad from", `{"quiet_hours":{"from":"25:00","to":"08:00"}}`},
		{"quiet hours bad to", `{"quiet_hours":{"from":"22:00","to":"8am"}}`},
		{"keyword too long", `{"keywords_include":["` + strings.Repeat("ж", 101) + `"]}`},
		{"too many keywords", `{"keywords_include":["` + strings.Join(makeUniqueKeywords(51), `","`) + `"]}`},
		{"too large", `{"keywords_include":["` + strings.Repeat("a ", 2100) + `"]}`},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseTriggers(tc.raw); err == nil {
				t.Fatalf("expected error for %s", tc.raw)
			}
		})
	}
}

func makeUniqueKeywords(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "kw" + itoa(i)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestTriggersEncode(t *testing.T) {
	if got := (Triggers{}).Encode(); got != "{}" {
		t.Fatalf("zero triggers encode = %q", got)
	}
	got := Triggers{DelaySec: 5, OnlyWhenMentioned: true}.Encode()
	if got != `{"delay_sec":5,"only_when_mentioned":true}` {
		t.Fatalf("unexpected encode: %s", got)
	}
}

func TestTriggersEvaluate(t *testing.T) {
	noon := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 1, 15, h, m, 0, 0, time.UTC) }

	t.Run("allow returns delay", func(t *testing.T) {
		res := Triggers{DelaySec: 7}.Evaluate(TriggerInput{Text: "hello", Now: noon})
		if !res.Allow || res.Delay != 7*time.Second || res.SkipReason != "" {
			t.Fatalf("unexpected %+v", res)
		}
	})
	t.Run("quiet hours same day", func(t *testing.T) {
		tr := Triggers{QuietHours: QuietHours{From: "09:00", To: "17:00"}}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: at(9, 0)}); r.Allow || r.SkipReason != "quiet_hours" {
			t.Fatalf("at 09:00 expected quiet, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: at(16, 59)}); r.SkipReason != "quiet_hours" {
			t.Fatalf("at 16:59 expected quiet, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: at(17, 0)}); !r.Allow {
			t.Fatalf("at 17:00 expected allow, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: at(8, 59)}); !r.Allow {
			t.Fatalf("at 08:59 expected allow, got %+v", r)
		}
	})
	t.Run("quiet hours cross midnight", func(t *testing.T) {
		tr := Triggers{QuietHours: QuietHours{From: "22:00", To: "08:00"}}
		for _, h := range []struct {
			h, m      int
			wantQuiet bool
		}{
			{22, 0, true}, {23, 59, true}, {0, 0, true}, {7, 59, true},
			{8, 0, false}, {12, 0, false}, {21, 59, false},
		} {
			r := tr.Evaluate(TriggerInput{Text: "hi", Now: at(h.h, h.m)})
			if h.wantQuiet != (r.SkipReason == "quiet_hours") {
				t.Fatalf("at %02d:%02d expected quiet=%v got %+v", h.h, h.m, h.wantQuiet, r)
			}
		}
	})
	t.Run("keywords skip before include", func(t *testing.T) {
		tr := Triggers{KeywordsSkip: []string{"спам"}, KeywordsInclude: []string{"цена"}}
		r := tr.Evaluate(TriggerInput{Text: "СПАМ и цена", Now: noon})
		if r.Allow || r.SkipReason != "keywords_skip" {
			t.Fatalf("expected keywords_skip, got %+v", r)
		}
	})
	t.Run("keywords include", func(t *testing.T) {
		tr := Triggers{KeywordsInclude: []string{"цена"}}
		if r := tr.Evaluate(TriggerInput{Text: "hello", Now: noon}); r.SkipReason != "keywords_include" {
			t.Fatalf("expected keywords_include, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "Какая ЦЕНА?", Now: noon}); !r.Allow {
			t.Fatalf("expected allow, got %+v", r)
		}
	})
	t.Run("only when mentioned", func(t *testing.T) {
		tr := Triggers{OnlyWhenMentioned: true}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Mentioned: false, Now: noon}); r.SkipReason != "only_when_mentioned" {
			t.Fatalf("expected only_when_mentioned, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Mentioned: true, Now: noon}); !r.Allow {
			t.Fatalf("expected allow, got %+v", r)
		}
	})
	t.Run("only replies", func(t *testing.T) {
		tr := Triggers{OnlyReplies: true}
		if r := tr.Evaluate(TriggerInput{Text: "hi", IsReply: false, Now: noon}); r.SkipReason != "only_replies" {
			t.Fatalf("expected only_replies, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", IsReply: true, Now: noon}); !r.Allow {
			t.Fatalf("expected allow, got %+v", r)
		}
	})
	t.Run("cooldown", func(t *testing.T) {
		tr := Triggers{CooldownSec: 60}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: noon, LastReplyAt: noon.Add(-30 * time.Second)}); r.SkipReason != "cooldown" {
			t.Fatalf("expected cooldown, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: noon, LastReplyAt: noon.Add(-60 * time.Second)}); !r.Allow {
			t.Fatalf("expected allow at exact cooldown boundary, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: noon}); !r.Allow {
			t.Fatalf("expected allow without prior reply, got %+v", r)
		}
	})
	t.Run("max per hour", func(t *testing.T) {
		tr := Triggers{MaxPerHour: 2}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: noon, RepliesLastHour: 2}); r.SkipReason != "max_per_hour" {
			t.Fatalf("expected max_per_hour, got %+v", r)
		}
		if r := tr.Evaluate(TriggerInput{Text: "hi", Now: noon, RepliesLastHour: 1}); !r.Allow {
			t.Fatalf("expected allow, got %+v", r)
		}
	})
	t.Run("check order quiet beats skip keywords", func(t *testing.T) {
		tr := Triggers{
			QuietHours:        QuietHours{From: "11:00", To: "13:00"},
			KeywordsSkip:      []string{"spam"},
			KeywordsInclude:   []string{"missing"},
			OnlyWhenMentioned: true,
			OnlyReplies:       true,
			CooldownSec:       3600,
			MaxPerHour:        1,
		}
		r := tr.Evaluate(TriggerInput{Text: "spam", Now: noon, RepliesLastHour: 5})
		if r.SkipReason != "quiet_hours" {
			t.Fatalf("expected quiet_hours first, got %+v", r)
		}
		// Disable quiet hours and confirm skip keywords is next.
		tr.QuietHours = QuietHours{}
		if r := tr.Evaluate(TriggerInput{Text: "spam", Now: noon, RepliesLastHour: 5}); r.SkipReason != "keywords_skip" {
			t.Fatalf("expected keywords_skip next, got %+v", r)
		}
	})
}

func TestMentioned(t *testing.T) {
	cases := []struct {
		text  string
		names []string
		want  bool
	}{
		{"Hey @Support please", []string{"support"}, true},
		{"support please", []string{"support"}, false},
		{"Hey @Support", []string{"@Support"}, true},
		{"hey @support", []string{"SUPPORT"}, true},
		{"nothing", nil, false},
		{"hey @other", []string{" "}, false},
	}
	for _, tc := range cases {
		if got := Mentioned(tc.text, tc.names); got != tc.want {
			t.Fatalf("Mentioned(%q, %v) = %v, want %v", tc.text, tc.names, got, tc.want)
		}
	}
}
