package core

import (
	"strings"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

func aiUsageTotal(u ai.Usage) int {
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.PromptTokens + u.CompletionTokens
}

func aiAddUsage(dst *ai.Usage, src ai.Usage) {
	dst.PromptTokens += src.PromptTokens
	dst.CompletionTokens += src.CompletionTokens
	dst.CachedTokens += src.CachedTokens
	dst.TotalTokens += src.TotalTokens
}

// aiNormBlock normalizes text for containment checks: lowercase, folded ё,
// collapsed whitespace.
func aiNormBlock(s string) string {
	return strings.Join(strings.Fields(aiNormalizeForMatch(s)), " ")
}

// aiFirstRunes returns at most max runes of s without trimming or ellipsis.
func aiFirstRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// aiProbe is a bounded normalized prefix used to detect whether a finding is
// already present in the base prompt.
func aiProbe(s string) string {
	return aiFirstRunes(aiNormBlock(s), 80)
}

// aiCheckedTextFrom renders the human readable "what was checked" line for
// owner notifications.
func aiCheckedTextFrom(built assistant.BuiltPrompt, checked []string) string {
	if len(built.Sources) == 0 {
		return "no matching knowledge"
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(checked))
	for _, c := range checked {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return strings.Join(built.FactKeys, ", ")
	}
	return strings.Join(out, ", ")
}

// aiAgentSynonymGroups expands a customer query with related domain words so
// the investigation tools can find relevant knowledge, docs and history even
// when the phrasing differs from the stored text.
