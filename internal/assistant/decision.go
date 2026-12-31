// Package assistant implements the deterministic parts of the Assistant
// ("Помощник") pipeline: JSON decision parsing/validation, prompt assembly
// with a stable cache-friendly prefix, and trigger evaluation. It has no
// database or network dependencies so every rule is unit-testable.
package assistant

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Decision actions understood by the pipeline.
const (
	ActionReply    = "reply"
	ActionIgnore   = "ignore"
	ActionEscalate = "escalate"
)

const (
	// MaxReplyChars is the hard upper bound for a reply body.
	MaxReplyChars = 4000
	// MaxReasonChars bounds the stored reason text.
	MaxReasonChars = 500
	// DefaultMinAutoConfidence is the minimum confidence required before the
	// auto mode is allowed to send a reply without human approval.
	DefaultMinAutoConfidence = 0.55
)

// Decision is the JSON object returned by the model.
type Decision struct {
	Action     string   `json:"action"`
	Reply      string   `json:"reply,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence,omitempty"`
}

// DecisionError is returned whenever a model output fails parsing or the
// deterministic validation rules. Callers must fail closed (never send a
// reply) when this error is returned.
type DecisionError struct{ Reason string }

func (e *DecisionError) Error() string { return "invalid decision: " + e.Reason }

func decisionErr(format string, args ...any) error {
	return &DecisionError{Reason: fmt.Sprintf(format, args...)}
}

// ValidationContext carries the sources the model was actually given so
// evidence references and grounding can be checked deterministically.
type ValidationContext struct {
	// Sources maps the keys shown in the prompt (e.g. "K1") to their content.
	Sources map[string]string
	// KnownText is additional text the reply may legitimately quote (recent
	// history and the customer's own message).
	KnownText string
	// MaxReplyChars overrides MaxReplyChars when > 0.
	MaxReplyChars int
}

var (
	allowedActions = map[string]bool{
		ActionReply:    true,
		ActionIgnore:   true,
		ActionEscalate: true,
	}
	urlRe   = regexp.MustCompile(`https?://[^\s<>()"']+`)
	dateRe  = regexp.MustCompile(`\b\d{1,4}[./-]\d{1,2}[./-]\d{1,4}\b`)
	priceRe = regexp.MustCompile(`(?i)(?:[$€£₽¥]\s?\d[\d\s.,]*|\b\d[\d\s.,]*\s?(?:₽|rub\.?|usd|eur|€|\$|руб\.?|рублей|долл\.?|евро))`)
	digitRe = regexp.MustCompile(`\d+`)
	spaceRe = regexp.MustCompile(`\s+`)
	fenceRe = regexp.MustCompile("(?s)```(?:json)?\\s*(.*?)```")
)

// ExtractDecisionJSON finds the JSON object inside a model response, tolerating
// surrounding prose and markdown code fences.
func ExtractDecisionJSON(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", decisionErr("empty model response")
	}
	// Only unwrap a markdown fence when the response itself is fenced. A valid
	// JSON object may legitimately contain a fenced code block inside its
	// "reply" field; unwrapping it would discard the JSON wrapper and hide the
	// leaked snippet from the safety checks.
	if !strings.HasPrefix(raw, "{") && !strings.HasPrefix(raw, "[") {
		if m := fenceRe.FindStringSubmatch(raw); len(m) == 2 && strings.TrimSpace(m[1]) != "" {
			raw = strings.TrimSpace(m[1])
		}
	}
	start := strings.IndexByte(raw, '{')
	end := strings.LastIndexByte(raw, '}')
	if start < 0 || end < 0 || end < start {
		return "", decisionErr("no JSON object found")
	}
	return raw[start : end+1], nil
}

// ParseDecision parses the model output into a normalized, validated Decision.
// Any error means the output must be treated as fail-closed.
func ParseDecision(raw string, ctx ValidationContext) (Decision, error) {
	obj, err := ExtractDecisionJSON(raw)
	if err != nil {
		return Decision{}, err
	}
	var d Decision
	dec := json.NewDecoder(strings.NewReader(obj))
	if err := dec.Decode(&d); err != nil {
		return Decision{}, decisionErr("JSON decode failed: %v", err)
	}
	// Reject trailing garbage after the JSON value.
	if dec.More() {
		return Decision{}, decisionErr("unexpected trailing JSON content")
	}
	return ValidateDecision(d, ctx)
}

// ValidateDecision normalizes and checks a decision against the validation
// context. It never mutates ctx and never performs network or DB access.
func ValidateDecision(d Decision, ctx ValidationContext) (Decision, error) {
	action := strings.ToLower(strings.TrimSpace(d.Action))
	if action == "" {
		return Decision{}, decisionErr("action is missing")
	}
	if !allowedActions[action] {
		return Decision{}, decisionErr("action %q is not allowed", action)
	}
	d.Action = action

	d.Confidence = normalizeConfidence(d.Confidence)

	d.Reason = strings.TrimSpace(d.Reason)
	if d.Reason == "" {
		d.Reason = "no reason provided"
	}
	d.Reason = truncateRunes(d.Reason, MaxReasonChars)

	// Evidence must reference keys that were actually provided.
	evidence, err := normalizeEvidence(d.Evidence, ctx.Sources)
	if err != nil {
		return Decision{}, err
	}
	d.Evidence = evidence

	d.Reply = strings.TrimSpace(d.Reply)
	if d.Action != ActionReply {
		// Only a reply carries text sent to the customer.
		d.Reply = ""
		return d, nil
	}
	maxReply := ctx.MaxReplyChars
	if maxReply <= 0 {
		maxReply = MaxReplyChars
	}
	if d.Reply == "" {
		return Decision{}, decisionErr("reply is empty")
	}
	if runeLen(d.Reply) > maxReply {
		return Decision{}, decisionErr("reply is too long (%d > %d chars)", runeLen(d.Reply), maxReply)
	}
	if err := checkGrounding(d.Reply, ctx); err != nil {
		return Decision{}, err
	}
	if err := CheckReplySafety(d.Reply); err != nil {
		return Decision{}, err
	}
	return d, nil
}

func normalizeConfidence(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return math.Round(v*1000) / 1000
}

func normalizeEvidence(in []string, sources map[string]string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		if !strings.HasPrefix(key, "K") && !strings.HasPrefix(key, "k") {
			return nil, decisionErr("evidence %q must be a provided K# key", key)
		}
		key = "K" + strings.TrimSpace(key[1:])
		if _, ok := sources[key]; !ok {
			return nil, decisionErr("evidence %q is not among the provided sources", key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	sort.Strings(out)
	return out, nil
}

func checkGrounding(reply string, ctx ValidationContext) error {
	if ctx.KnownText == "" && len(ctx.Sources) == 0 {
		// Nothing is grounded: reject invented concrete facts.
		if vals := extractGroundingTokens(reply); len(vals) > 0 {
			return decisionErr("ungrounded value %q (no knowledge sources provided)", vals[0])
		}
		return nil
	}
	var haystack strings.Builder
	haystack.WriteString(strings.ToLower(ctx.KnownText))
	keys := make([]string, 0, len(ctx.Sources))
	for k := range ctx.Sources {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		haystack.WriteString("\n")
		haystack.WriteString(strings.ToLower(ctx.Sources[k]))
	}
	allowed := haystack.String()
	allowedDigits := digitSet(allowed)
	for _, v := range extractGroundingTokens(reply) {
		lv := strings.ToLower(strings.TrimRight(v, ".,;:)"))
		if lv == "" {
			continue
		}
		switch {
		case urlRe.MatchString(lv), dateRe.MatchString(lv):
			if !strings.Contains(allowed, lv) {
				return decisionErr("ungrounded value %q", v)
			}
		default:
			// Prices and amounts: require the significant digits to exist in the
			// known sources so numbers cannot be invented.
			digits := digitRe.FindAllString(lv, -1)
			if len(digits) == 0 {
				continue
			}
			for _, dg := range digits {
				if !allowedDigits[dg] {
					return decisionErr("ungrounded amount %q", v)
				}
			}
		}
	}
	return nil
}

// extractGroundingTokens returns links, dates and prices found in reply.
func extractGroundingTokens(reply string) []string {
	var out []string
	out = append(out, urlRe.FindAllString(reply, -1)...)
	out = append(out, dateRe.FindAllString(reply, -1)...)
	out = append(out, priceRe.FindAllString(reply, -1)...)
	return out
}

func digitSet(lower string) map[string]bool {
	out := map[string]bool{}
	for _, d := range digitRe.FindAllString(lower, -1) {
		out[d] = true
	}
	return out
}

func collapseSpace(s string) string {
	return spaceRe.ReplaceAllString(strings.TrimSpace(s), " ")
}

func runeLen(s string) int { return len([]rune(s)) }

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return string(r[:1])
	}
	return string(r[:max-1]) + "…"
}

// Policy applies product guardrails after validation. It is deterministic and
// side-effect free.
type Policy struct {
	// Mode is the chat mode (learn/approval/auto).
	Mode string
	// MinAutoConfidence is used when Mode is auto and > 0.
	MinAutoConfidence float64
	// RequireFacts forces a reply to escalate when no knowledge sources exist.
	RequireFacts bool
	// HasFacts reports whether any knowledge source was provided.
	HasFacts bool
	// MaxReplyQuestions caps how many question marks a reply may contain. When
	// > 0 and exceeded, the reply is escalated instead of sent.
	MaxReplyQuestions int
}

// ApplyPolicy returns the decision that should actually be executed. It only
// ever downgrades a reply to escalate; it never turns ignore/escalate into a
// reply.
func ApplyPolicy(d Decision, p Policy) Decision {
	if d.Action != ActionReply {
		return d
	}
	if p.RequireFacts && !p.HasFacts {
		d.Action = ActionEscalate
		d.Reply = ""
		d.Reason = "no grounding facts available; escalating instead of inventing an answer"
		return d
	}
	if p.MaxReplyQuestions > 0 {
		if n := CountQuestions(d.Reply); n > p.MaxReplyQuestions {
			d.Action = ActionEscalate
			d.Reply = ""
			d.Reason = fmt.Sprintf("reply asks too many questions (%d > %d); escalating for human review", n, p.MaxReplyQuestions)
			return d
		}
	}
	if p.Mode == "auto" {
		minC := p.MinAutoConfidence
		if minC <= 0 {
			minC = DefaultMinAutoConfidence
		}
		if d.Confidence < minC {
			d.Action = ActionEscalate
			d.Reply = ""
			d.Reason = fmt.Sprintf("auto mode requires confidence >= %.2f, got %.2f; escalating", minC, d.Confidence)
			return d
		}
	}
	return d
}
