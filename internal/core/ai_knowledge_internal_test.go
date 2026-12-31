package core

import "testing"

func TestParseAnalyzeResultSalvagesTruncatedJSON(t *testing.T) {
	truncated := `{"style_rules":["Be brief","Answer in Russian"],"knowledge":[` +
		`{"kind":"faq","title":"Hours","content":"We reply 9:00-18:00."},` +
		`{"kind":"rule","title":"Escalate","content":"Forward refunds to the owner."},` +
		`{"kind":"fact","title":"Broken","content":"This object is cut off`
	p, ok := parseAnalyzeResult(truncated)
	if !ok {
		t.Fatal("expected salvaged payload")
	}
	if len(p.StyleRules) != 2 || p.StyleRules[0] != "Be brief" {
		t.Fatalf("unexpected style rules: %+v", p.StyleRules)
	}
	if len(p.Knowledge) != 2 {
		t.Fatalf("expected 2 complete knowledge items, got %+v", p.Knowledge)
	}
	if p.Knowledge[1].Kind != "rule" || p.Knowledge[1].Title != "Escalate" {
		t.Fatalf("unexpected second item: %+v", p.Knowledge[1])
	}
}

func TestParseAnalyzeResultRejectsGarbage(t *testing.T) {
	if _, ok := parseAnalyzeResult("not json at all"); ok {
		t.Fatal("garbage must not parse")
	}
}

func TestAIGreetingStyleRulesAreFiltered(t *testing.T) {
	greetings := []string{
		"Greet the customer politely when starting a reply.",
		"Начинай с приветствия «Добрый день» или «Здравствуйте».",
		"Начинай с «Здравствуйте», при необходимости используй «пожалуйста».",
		"Пиши коротко, дружелюбно и по делу, с приветствием.",
		"Начинает с приветствия («Добрый день», «Привет») и сразу задаёт уточняющий вопрос.",
	}
	for _, rule := range greetings {
		if !aiIsGreetingStyleRule(rule) {
			t.Errorf("expected greeting rule to be detected: %q", rule)
		}
	}
	keep := []string{
		"Пиши приветливо и по делу.",
		"Keep replies concise (the owner averages about 60 characters).",
		"Match the owner's medium-length, conversational replies.",
	}
	for _, rule := range keep {
		if aiIsGreetingStyleRule(rule) {
			t.Errorf("non-greeting rule wrongly detected: %q", rule)
		}
	}

	merged := aiMergeRules([]string{
		"Greet the customer politely when starting a reply.",
		"Keep replies concise (the owner averages about 60 characters).",
	}, []string{
		"Начинай с «Здравствуйте», при необходимости используй «пожалуйста».",
		"Use a calm, neutral tone without excessive punctuation.",
	}, 10)
	if len(merged) != 2 || merged[0] != "Keep replies concise (the owner averages about 60 characters)." || merged[1] != "Use a calm, neutral tone without excessive punctuation." {
		t.Fatalf("greeting rules must be dropped during merge, got %q", merged)
	}
}
