package assistant

import (
	"math"
	"strings"
	"testing"
)

func TestExtractDecisionJSON(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"plain object", `{"action":"ignore"}`, `{"action":"ignore"}`, false},
		{"prose around", "Here you go:\n{\"action\":\"ignore\"}\nthanks", `{"action":"ignore"}`, false},
		{"json fence", "```json\n{\"action\":\"reply\",\"reply\":\"hi\"}\n```", `{"action":"reply","reply":"hi"}`, false},
		{"bare fence", "```\n{\"action\":\"ignore\"}\n```", `{"action":"ignore"}`, false},
		{"empty", "   ", "", true},
		{"no braces", "just text", "", true},
		{"closing before opening", "} nope {", "", true},
		{"fence inside reply", "{\"action\":\"reply\",\"reply\":\"```js\\nx\\n```\"}", "{\"action\":\"reply\",\"reply\":\"```js\\nx\\n```\"}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExtractDecisionJSON(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestParseDecisionRejectsTrailingObject(t *testing.T) {
	if _, err := ParseDecision(`{"action":"ignore"}{"action":"reply"}`, ValidationContext{}); err == nil {
		t.Fatal("expected trailing JSON content to be rejected")
	}
}

func TestValidateDecisionActions(t *testing.T) {
	ctx := ValidationContext{KnownText: "hello", Sources: map[string]string{"K1": "fact"}}

	t.Run("reply ok", func(t *testing.T) {
		d, err := ValidateDecision(Decision{Action: " Reply ", Reply: "  hello there  ", Confidence: 0.8}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Action != ActionReply || d.Reply != "hello there" {
			t.Fatalf("unexpected decision: %+v", d)
		}
	})
	t.Run("missing action", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{}, ctx); err == nil {
			t.Fatal("expected error for missing action")
		}
	})
	t.Run("unknown action", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: "send"}, ctx); err == nil {
			t.Fatal("expected error for unknown action")
		}
	})
	t.Run("non-reply clears reply", func(t *testing.T) {
		d, err := ValidateDecision(Decision{Action: ActionIgnore, Reply: "should vanish"}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Reply != "" {
			t.Fatalf("expected reply cleared, got %q", d.Reply)
		}
	})
	t.Run("empty reply rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionReply}, ctx); err == nil {
			t.Fatal("expected empty reply error")
		}
	})
	t.Run("overlong reply rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: strings.Repeat("a", 11)}, ValidationContext{KnownText: "a", MaxReplyChars: 10}); err == nil {
			t.Fatal("expected overlong reply error")
		}
	})
	t.Run("reason default and truncation", func(t *testing.T) {
		d, err := ValidateDecision(Decision{Action: ActionIgnore}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if d.Reason != "no reason provided" {
			t.Fatalf("unexpected default reason %q", d.Reason)
		}
		d, err = ValidateDecision(Decision{Action: ActionIgnore, Reason: strings.Repeat("r", MaxReasonChars+50)}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if runeLen(d.Reason) > MaxReasonChars {
			t.Fatalf("reason not truncated: %d", runeLen(d.Reason))
		}
	})
}

func TestValidateDecisionConfidence(t *testing.T) {
	ctx := ValidationContext{KnownText: "ok"}
	cases := []struct {
		name string
		in   float64
		want float64
	}{
		{"negative", -1, 0},
		{"clamped high", 5, 1},
		{"nan", math.NaN(), 0},
		{"inf", math.Inf(1), 0},
		{"rounded", 0.12345, 0.123},
		{"in range", 0.75, 0.75},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := ValidateDecision(Decision{Action: ActionIgnore, Confidence: tc.in}, ctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if d.Confidence != tc.want {
				t.Fatalf("got %v want %v", d.Confidence, tc.want)
			}
		})
	}
}

func TestValidateDecisionEvidence(t *testing.T) {
	sources := map[string]string{"K1": "one", "K2": "two"}
	ctx := ValidationContext{KnownText: "ok", Sources: sources}

	t.Run("normalized deduped sorted", func(t *testing.T) {
		d, err := ValidateDecision(Decision{Action: ActionIgnore, Evidence: []string{"K2", "k1", "K2", " ", "K1"}}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"K1", "K2"}
		if len(d.Evidence) != len(want) || d.Evidence[0] != "K1" || d.Evidence[1] != "K2" {
			t.Fatalf("got %v want %v", d.Evidence, want)
		}
	})
	t.Run("unknown key rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionIgnore, Evidence: []string{"K9"}}, ctx); err == nil {
			t.Fatal("expected unknown evidence key error")
		}
	})
	t.Run("non K key rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionIgnore, Evidence: []string{"X1"}}, ctx); err == nil {
			t.Fatal("expected non-K evidence key error")
		}
	})
	t.Run("evidence without sources rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionIgnore, Evidence: []string{"K1"}}, ValidationContext{KnownText: "ok"}); err == nil {
			t.Fatal("expected evidence rejection when no sources supplied")
		}
	})
}

func TestValidateDecisionGrounding(t *testing.T) {
	t.Run("url grounded", func(t *testing.T) {
		ctx := ValidationContext{KnownText: "see https://example.com/docs"}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "Read https://example.com/docs now"}, ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("url invented", func(t *testing.T) {
		ctx := ValidationContext{Sources: map[string]string{"K1": "https://example.com/docs"}}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "Read https://evil.example/x"}, ctx); err == nil {
			t.Fatal("expected ungrounded url error")
		}
	})
	t.Run("date grounded", func(t *testing.T) {
		ctx := ValidationContext{KnownText: "release on 2026-12-26"}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "It ships on 2026-12-26."}, ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("date invented", func(t *testing.T) {
		ctx := ValidationContext{KnownText: "no dates here"}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "It ships on 2026-12-26."}, ctx); err == nil {
			t.Fatal("expected ungrounded date error")
		}
	})
	t.Run("price digits grounded", func(t *testing.T) {
		ctx := ValidationContext{Sources: map[string]string{"K1": "price is 1500 rubles"}}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "It costs 1500 RUB."}, ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("price invented", func(t *testing.T) {
		ctx := ValidationContext{Sources: map[string]string{"K1": "price is 1500 rubles"}}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "It costs 9999 RUB."}, ctx); err == nil {
			t.Fatal("expected ungrounded amount error")
		}
	})
	t.Run("no sources plain reply ok", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "Hello, sure!"}, ValidationContext{}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("no sources concrete facts rejected", func(t *testing.T) {
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "It costs 100 RUB"}, ValidationContext{}); err == nil {
			t.Fatal("expected grounding rejection without sources")
		}
		if _, err := ValidateDecision(Decision{Action: ActionReply, Reply: "Open https://example.com"}, ValidationContext{}); err == nil {
			t.Fatal("expected url rejection without sources")
		}
	})
}

func TestApplyPolicy(t *testing.T) {
	t.Run("reply kept in approval", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: 0.1}, Policy{Mode: "approval"})
		if d.Action != ActionReply || d.Reply != "hi" {
			t.Fatalf("unexpected %+v", d)
		}
	})
	t.Run("missing facts downgrades", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: 0.9}, Policy{Mode: "approval", RequireFacts: true, HasFacts: false})
		if d.Action != ActionEscalate || d.Reply != "" {
			t.Fatalf("expected escalate with cleared reply, got %+v", d)
		}
	})
	t.Run("facts present keeps reply", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: 0.9}, Policy{Mode: "approval", RequireFacts: true, HasFacts: true})
		if d.Action != ActionReply {
			t.Fatalf("expected reply, got %+v", d)
		}
	})
	t.Run("auto low confidence escalates", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: 0.3}, Policy{Mode: "auto"})
		if d.Action != ActionEscalate || d.Reply != "" {
			t.Fatalf("expected escalate, got %+v", d)
		}
	})
	t.Run("auto high confidence keeps reply", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: DefaultMinAutoConfidence}, Policy{Mode: "auto"})
		if d.Action != ActionReply || d.Reply != "hi" {
			t.Fatalf("expected reply, got %+v", d)
		}
	})
	t.Run("custom threshold respected", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "hi", Confidence: 0.6}, Policy{Mode: "auto", MinAutoConfidence: 0.7})
		if d.Action != ActionEscalate {
			t.Fatalf("expected escalate, got %+v", d)
		}
	})
	t.Run("too many questions escalates", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "Какая ОС? Какая Runtime? Что на экране?", Confidence: 0.9},
			Policy{Mode: "approval", MaxReplyQuestions: 2})
		if d.Action != ActionEscalate || d.Reply != "" {
			t.Fatalf("expected escalate, got %+v", d)
		}
		if !strings.Contains(d.Reason, "questions") {
			t.Fatalf("unexpected reason %q", d.Reason)
		}
	})
	t.Run("two questions allowed", func(t *testing.T) {
		d := ApplyPolicy(Decision{Action: ActionReply, Reply: "Какая ОС? Какая версия Runtime?", Confidence: 0.9},
			Policy{Mode: "approval", MaxReplyQuestions: 2})
		if d.Action != ActionReply || d.Reply == "" {
			t.Fatalf("expected reply, got %+v", d)
		}
	})
	t.Run("never upgrades ignore or escalate", func(t *testing.T) {
		for _, act := range []string{ActionIgnore, ActionEscalate} {
			d := ApplyPolicy(Decision{Action: act, Reply: "x", Confidence: 1}, Policy{Mode: "auto", MinAutoConfidence: 0.1})
			if d.Action != act {
				t.Fatalf("action %s changed to %s", act, d.Action)
			}
		}
	})
}
