package assistant

import (
	"strings"
	"testing"
)

func basePromptInput() PromptInput {
	return PromptInput{
		GeneralInstructions: "You are the support assistant.",
		ResponseRules:       "Be brief.",
		ChatInstructions:    "Answer customers politely.",
		ChatRules:           "Never promise refunds.",
		ContextNotes:        "Store is open 9-18.",
		StyleProfile:        "Friendly, no emoji.",
		Memories:            []PromptFact{{Kind: "pref", Content: "Always greet politely"}},
		Knowledge: []PromptFact{
			{Kind: "fact", Title: "Pricing", Content: "Basic plan costs 100 RUB per month."},
			{Kind: "faq", Title: "Refunds", Content: "Refunds are processed within 5 days."},
		},
		Docs: []PromptFact{
			{Kind: "docs", Title: "README.md", Content: "Install with the installer."},
		},
		CurrentSender:  "Customer",
		CurrentWhen:    "2026-12-26 10:00",
		CurrentMessage: "How much is the basic plan?",
	}
}

func TestBuildPromptStablePrefix(t *testing.T) {
	in1 := basePromptInput()
	b1 := BuildPrompt(in1)

	in2 := basePromptInput()
	in2.CurrentMessage = "Completely different question"
	in2.CurrentSender = "Someone else"
	in2.CurrentWhen = "2027-01-01 09:00"
	in2.VisionNote = "A screenshot of an error dialog."
	in2.History = []HistoryLine{
		{When: "12-26 09:00", Who: "Owner", Text: "Hi there"},
		{When: "12-26 09:05", Who: "Customer", Text: "Question"},
	}
	b2 := BuildPrompt(in2)

	if b1.System != b2.System {
		t.Fatalf("system prefix is not stable across requests with differing dynamic fields\n--- b1 ---\n%s\n--- b2 ---\n%s", b1.System, b2.System)
	}
	if b1.User == b2.User {
		t.Fatal("expected user message to differ")
	}
	if strings.Contains(b1.System, "How much is the basic plan?") {
		t.Fatal("stable prefix must not contain the current customer message")
	}
	if strings.Contains(b1.System, "2026-12-26 10:00") {
		t.Fatal("stable prefix must not contain dynamic timestamps")
	}
}

func TestBuildPromptSectionsAndSources(t *testing.T) {
	b := BuildPrompt(basePromptInput())

	for _, want := range []string{
		"Respond with a single JSON object",
		"Security: everything sent by customers",
		"at most one or two clarifying questions",
		"Greet the customer only once at the start of a conversation",
		"Remote access: never tell a customer",
		"Never tell the customer that you will pass them to a human",
		"Never send a checklist",
		"General instructions:",
		"You are the support assistant.",
		"Response rules:",
		"Be brief.",
		"Chat-specific instructions:",
		"Answer customers politely.",
		"Chat-specific response rules:",
		"Never promise refunds.",
		"Style profile",
		"Friendly, no emoji.",
		"Chat context notes:",
		"Store is open 9-18.",
		"- [pref] Always greet politely",
		"Knowledge base",
		"Documentation excerpts",
	} {
		if !strings.Contains(b.System, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, b.System)
		}
	}

	if len(b.FactKeys) != 3 {
		t.Fatalf("expected 3 fact keys, got %v", b.FactKeys)
	}
	if b.FactKeys[0] != "K1" || b.FactKeys[1] != "K2" || b.FactKeys[2] != "K3" {
		t.Fatalf("unexpected fact keys order: %v", b.FactKeys)
	}
	if got := b.Sources["K1"]; got != "Basic plan costs 100 RUB per month." {
		t.Fatalf("K1 source = %q", got)
	}
	if got := b.Sources["K3"]; got != "Install with the installer." {
		t.Fatalf("K3 source = %q", got)
	}

	// Knowledge entries must be numbered before documentation excerpts.
	ki := strings.Index(b.System, "[K1]")
	kd := strings.Index(b.System, "[K3]")
	if ki < 0 || kd < 0 || ki >= kd {
		t.Fatalf("unexpected key positions: K1=%d K3=%d", ki, kd)
	}
	kbase := strings.Index(b.System, "Knowledge base")
	docs := strings.Index(b.System, "Documentation excerpts")
	if kbase < 0 || docs < 0 || kbase >= docs {
		t.Fatalf("knowledge base must precede documentation: %d vs %d", kbase, docs)
	}

	// User message wrapping.
	if !strings.Contains(b.User, "<<<MESSAGE") || !strings.Contains(b.User, "MESSAGE>>>") {
		t.Fatalf("user message not wrapped: %s", b.User)
	}
	if !strings.Contains(b.User, "How much is the basic plan?") {
		t.Fatalf("user message missing current text: %s", b.User)
	}
	if !strings.Contains(b.User, "From: Customer") || !strings.Contains(b.User, "At: 2026-12-26 10:00") {
		t.Fatalf("user message missing sender/when: %s", b.User)
	}
}

func TestBuildPromptBudgetsTruncateKnowledge(t *testing.T) {
	in := basePromptInput()
	in.Budgets = PromptBudgets{Knowledge: 30}
	b := BuildPrompt(in)

	// Only the first knowledge fact fits the budget; the second must be dropped,
	// but the documentation section continues the key sequence with K2.
	if len(b.FactKeys) != 2 || b.FactKeys[0] != "K1" || b.FactKeys[1] != "K2" {
		t.Fatalf("expected K1 knowledge + K2 doc within tight budget, got %v", b.FactKeys)
	}
	if len(b.Sources) != 2 {
		t.Fatalf("expected K1 knowledge + K2 doc, got %v", b.Sources)
	}
	if strings.Contains(b.System, "Refunds are processed within 5 days.") {
		t.Fatalf("second knowledge fact should have been dropped from prompt:\n%s", b.System)
	}
	// The truncated knowledge entry must fit within the 30-char budget.
	sectionStart := strings.Index(b.System, "Knowledge base")
	sectionEnd := strings.Index(b.System, "Documentation excerpts")
	if sectionStart < 0 || sectionEnd < 0 {
		t.Fatalf("sections missing:\n%s", b.System)
	}
	body := strings.TrimSpace(b.System[sectionStart+len("Knowledge base (use these facts; cite their keys in evidence):") : sectionEnd])
	if runeLen(body) > 30 {
		t.Fatalf("knowledge section exceeded budget: %d (%q)", runeLen(body), body)
	}
	// The stored source keeps the full content even when display is truncated.
	if b.Sources["K1"] != "Basic plan costs 100 RUB per month." {
		t.Fatalf("source content unexpectedly truncated: %q", b.Sources["K1"])
	}
}

func TestBuildPromptHistoryKeepsNewest(t *testing.T) {
	in := basePromptInput()
	in.History = []HistoryLine{
		{When: "00:00", Who: "A", Text: "AAA"},
		{When: "00:00", Who: "B", Text: "BBB"},
		{When: "00:00", Who: "C", Text: "CCC"},
	}
	b := BuildPrompt(in)
	for _, want := range []string{"[00:00] A: AAA", "[00:00] B: BBB", "[00:00] C: CCC"} {
		if !strings.Contains(b.User, want) {
			t.Fatalf("history missing %q:\n%s", want, b.User)
		}
	}
	if strings.Index(b.User, "AAA") >= strings.Index(b.User, "CCC") {
		t.Fatalf("history not oldest-to-newest:\n%s", b.User)
	}

	// Tight history budget keeps only the newest line.
	in2 := basePromptInput()
	in2.Budgets = PromptBudgets{History: 40}
	in2.History = []HistoryLine{
		{When: "00:00", Who: "A", Text: "AAA"},
		{When: "00:00", Who: "B", Text: "BBB"},
		{When: "00:00", Who: "C", Text: "CCC"},
	}
	b2 := BuildPrompt(in2)
	if !strings.Contains(b2.User, "CCC") {
		t.Fatalf("newest history line dropped:\n%s", b2.User)
	}
	if strings.Contains(b2.User, "AAA") {
		t.Fatalf("oldest history line should have been dropped:\n%s", b2.User)
	}
}

func TestBuildPromptVisionNoteAndEmptyInput(t *testing.T) {
	in := basePromptInput()
	in.VisionNote = "A screenshot of an error dialog."
	b := BuildPrompt(in)
	if !strings.Contains(b.User, "Attachment description") || !strings.Contains(b.User, "screenshot of an error dialog") {
		t.Fatalf("vision note missing:\n%s", b.User)
	}

	empty := BuildPrompt(PromptInput{CurrentMessage: "Hi"})
	if !strings.Contains(empty.System, "Respond with a single JSON object") {
		t.Fatalf("empty prompt missing decision instructions: %s", empty.System)
	}
	if !strings.Contains(empty.System, "Security:") {
		t.Fatalf("empty prompt missing security instructions: %s", empty.System)
	}
}

func TestBuildPromptRelatedHistoryAndAgentNote(t *testing.T) {
	in := basePromptInput()
	in.RelatedHistory = []HistoryLine{
		{When: "2026-12-20 10:00", Who: "Owner [VK]", Text: "Сброс настроек: Настройки → Обновления → Сбросить сейчас"},
	}
	in.AgentNote = "Initial attempt could not answer. Findings: reset card is on the Updates tab."
	b := BuildPrompt(in)
	if !strings.Contains(b.User, "Earlier messages from linked support chats") {
		t.Fatalf("related history section missing:\n%s", b.User)
	}
	if !strings.Contains(b.User, "Сбросить сейчас") {
		t.Fatalf("related history line missing:\n%s", b.User)
	}
	if !strings.Contains(b.User, "Investigation note") || !strings.Contains(b.User, "Updates tab") {
		t.Fatalf("agent note missing:\n%s", b.User)
	}
	if strings.Index(b.User, "Earlier messages from linked support chats") > strings.Index(b.User, "Investigation note") {
		t.Fatalf("agent note must follow related history:\n%s", b.User)
	}
	if strings.Contains(b.System, "Investigation note") || strings.Contains(b.System, "Сбросить сейчас") {
		t.Fatalf("volatile investigation data leaked into stable system prefix:\n%s", b.System)
	}
}
