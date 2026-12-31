package assistant

import (
	"fmt"
	"regexp"
	"strings"
)

// Reply verification decides whether a proposed assistant reply may be sent to
// a customer or must be returned for rework with a concrete reason. It is a
// deterministic, side-effect free stage that runs after decision validation
// and policy enforcement and before any draft can be approved or sent.
//
// The policies are individually configurable; all of them are enabled by
// default and tuned to be high precision so normal customer-support answers
// pass without extra provider calls.
const (
	VerifyStatusSend   = "send"
	VerifyStatusRevise = "revise"
)

// Verification check identifiers, also exposed to the UI and stored with the
// draft/test-chat result.
const (
	VerifyCheckSystemError = "system_error"
	VerifyCheckLeak        = "leak"
	VerifyCheckUnsafe      = "unsafe"
	VerifyCheckStructure   = "structure"
	VerifyCheckGrounding   = "grounding"
)

// VerifyPolicy maps the configurable verification switches onto the
// verification stage. Enabled is the master switch (verify_reply).
type VerifyPolicy struct {
	Enabled        bool
	SystemErrors   bool
	Hallucinations bool
	Unsafe         bool
	Leaks          bool
	Structure      bool
}

// DefaultVerifyPolicy returns the default policy: every check enabled.
func DefaultVerifyPolicy() VerifyPolicy {
	return VerifyPolicy{
		Enabled:        true,
		SystemErrors:   true,
		Hallucinations: true,
		Unsafe:         true,
		Leaks:          true,
		Structure:      true,
	}
}

// VerifyCheck is the result of a single verification rule group.
type VerifyCheck struct {
	ID     string `json:"id"`
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
}

// VerificationResult is the outcome of the reply verification stage. Status is
// either VerifyStatusSend or VerifyStatusRevise. When Status is revise, Reason
// explains why in a concise human-readable form and Checks holds every group
// that was evaluated.
type VerificationResult struct {
	Status string        `json:"status"`
	Reason string        `json:"reason,omitempty"`
	Checks []VerifyCheck `json:"checks,omitempty"`
}

// OK reports whether the reply may be sent.
func (r VerificationResult) OK() bool { return r.Status == VerifyStatusSend }

var (
	// verifySystemErrorRe catches raw model/provider/system error output that
	// must never be shown to a customer as a support answer.
	verifySystemErrorRe = regexp.MustCompile(
		`(?i)(?:^|\n)\s*(?:error|exception|traceback|panic|fatal)\s*[:!]|` +
			`goroutine\s+\d+\s+\[|runtime error:|context deadline exceeded|context canceled|` +
			`(?:dial )?i/o timeout|connection refused|connection reset|no such host|` +
			`traceback \(most recent call last\)|(?:[\w./-]+\.go):\d+(?::\d+)?|` +
			`\b(?:http|status(?:\s+code)?)\s*[:=]?\s*(?:4\d\d|5\d\d)\b|` +
			`internal server error|bad gateway|service unavailable|gateway timeout|` +
			`too many requests|rate limit(?:ed| exceeded)?|quota exceeded|insufficient quota|` +
			`(?:invalid|missing|expired) api key|api key (?:is )?(?:invalid|missing|expired)|` +
			`\bjson decode failed\b|unexpected end of json|` +
			`as an ai\b|as a language model\b|i(?:'m| am) just an? (?:ai|language model)|` +
			`как искусственный интеллект|я языковая модель|` +
			`внутренняя ошибка сервера|"error"\s*:|` +
			`\b(?:typeerror|referenceerror|syntaxerror|rangeerror|evalerror|urierror|aggregateerror|uncaught(?:\s+exception)?|unhandled\s+rejection)\b|` +
			`exception\s+in\s+thread|` +
			`\b(?:java|javax|kotlin|android|org|com|net|io|sun)\.[a-z][\w.]*(?:exception|error)\b|` +
			`\b(?:nullpointerexception|classnotfoundexception|indexoutofboundsexception|illegalstateexception|illegalargumentexception|ioexception|interruptedexception|concurrentmodificationexception|unsatisfiedlinkerror|outofmemoryerror|stackoverflowerror|nosuchmethoderror|nosuchfielderror|valueerror|keyerror|attributeerror|modulenotfounderror|importerror|indentationerror|nameerror|zerodivisionerror|filenotfounderror|permissionerror|runtimeerror|assertionerror|notimplementederror|indexerror|stopiteration|oserror)\b|` +
			`\bat\s+[\w.$<>-]+\s*\([^)\n]{0,120}:\d+(?::\d+)?\)|` +
			`\bat\s+(?:async\s+)?[\w./\\-]+\.(?:go|py|js|ts|java|kt|rs|c|cpp):\d+(?::\d+)?\b|` +
			`\b[\w./\\-]+\.(?:go|py|js|ts|jsx|tsx|java|kt|kts|rs|c|cc|cpp|h|hpp|cs|rb|php|sh|bash|zsh|ps1|sql|vue|svelte|swift|json|ya?ml|toml|xml|gradle|properties):\d+(?::\d+)?\b|` +
			`\b(?:stack\s*trace|stacktrace|backtrace|segmentation\s+fault|segfault|core\s+dumped|stack\s+overflow|oomkilled)\b|` +
			`\bfatal\s+error\b|` +
			`\bexit\s+(?:code|status)\s+\d+\b|` +
			`\berrno\b\s*\d*|` +
			`\b(?:econnrefused|econnreset|etimedout|enotfound|eacces|eperm|eisdir|enospc|sigsegv|sigabrt|sigkill|sigterm)\b|` +
			`\b(?:sqlite|sql|pg|mysql|redis)_[a-z_]+\b|` +
			`\b(?:level|lvl|severity)\s*=\s*(?:error|err|warn|warning|fatal|panic|debug|trace|info)\b|` +
			`(?m)^\s*(?:\[?\d{4}-\d{2}-\d{2}[t ]\d{2}:\d{2}:\d{2}[^\]\n]*\]?|\[?\d{2}:\d{2}:\d{2}\]?)\s*[^\n]{0,80}\b(?:error|warn|warning|fatal|panic|debug|trace|info)\b`,
	)

	// verifyLeakRe extends replyLeakRe with additional hidden-prompt markers.
	verifyLeakRe = regexp.MustCompile(
		replyLeakRe.String() + `|prompt injection|\bhidden instructions\b|скрытые инструкции|` +
			`system message|системное сообщение|\[(?:source|doc|fact)\s*#?\d+\]`,
	)

	// verifyCredentialRequestRe matches replies that ask the customer to send
	// secrets (passwords, CVV, card numbers, SMS codes). Negated forms such as
	// "не сообщайте пароль" are filtered in verifyUnsafe.
	verifyCredentialRequestRe = regexp.MustCompile(
		`(?i)(?:отправ(?:ьте|и|ить)|пришл(?:ите|и|ать)|сообщ(?:ите|ить)|напиш(?:ите|ать)|` +
			`дайте|назовите|предостав(?:ьте|ить)|send|share|provide|tell|give|enter)[^.!?]{0,50}` +
			`(?:парол|cvv|пин|pin|номер\s+карт|данные\s+карт|реквизит|bank\s+card|card\s+number|password|verification\s+code|код\s+из\s+смс|смс-?код)`,
	)

	// verifyRawJSONRe detects a reply that is just a JSON object/array dump.
	verifyRawJSONRe = regexp.MustCompile(`(?s)^\s*[\{\[]\s*(?:"[^"]+"\s*:.*|.*)\s*[\}\]]\s*$`)

	// verifyCodeFenceRe detects pasted code blocks.
	verifyCodeFenceRe = regexp.MustCompile("```")
)

// VerifyReply runs the configured deterministic verification policies against a
// proposed reply. Context carries the knowledge sources and known text so the
// grounding check can reject invented links, dates and amounts. The function
// never performs network or database access.
func VerifyReply(reply string, ctx ValidationContext, p VerifyPolicy) VerificationResult {
	if !p.Enabled {
		return VerificationResult{Status: VerifyStatusSend}
	}
	reply = strings.TrimSpace(reply)
	checks := make([]VerifyCheck, 0, 5)
	add := func(id string, err error) {
		if err == nil {
			checks = append(checks, VerifyCheck{ID: id, Passed: true})
			return
		}
		checks = append(checks, VerifyCheck{ID: id, Passed: false, Reason: err.Error()})
	}

	if p.SystemErrors {
		add(VerifyCheckSystemError, verifySystemError(reply))
	}
	if p.Leaks {
		add(VerifyCheckLeak, verifyLeaks(reply))
	}
	if p.Unsafe {
		add(VerifyCheckUnsafe, verifyUnsafe(reply))
	}
	if p.Structure {
		add(VerifyCheckStructure, verifyStructure(reply, ctx))
	}
	if p.Hallucinations {
		add(VerifyCheckGrounding, verifyGrounding(reply, ctx))
	}

	res := VerificationResult{Status: VerifyStatusSend, Checks: checks}
	var reasons []string
	for _, c := range checks {
		if !c.Passed {
			reasons = append(reasons, fmt.Sprintf("%s: %s", c.ID, c.Reason))
		}
	}
	if len(reasons) > 0 {
		res.Status = VerifyStatusRevise
		res.Reason = truncateRunes(strings.Join(reasons, "; "), MaxReasonChars)
	}
	return res
}

func verifySystemError(reply string) error {
	if reply == "" {
		return fmt.Errorf("reply is empty")
	}
	if m := verifySystemErrorRe.FindString(reply); m != "" {
		return fmt.Errorf("reply contains a system/AI error (%q)", truncateRunes(strings.TrimSpace(m), 60))
	}
	return nil
}

func verifyLeaks(reply string) error {
	if m := verifyLeakRe.FindString(normalizeGuardText(reply)); m != "" {
		return fmt.Errorf("reply would reveal hidden instructions or internal markers (%q)", truncateRunes(m, 60))
	}
	return nil
}

func verifyUnsafe(reply string) error {
	if err := CheckReplySafety(reply); err != nil {
		if de, ok := err.(*DecisionError); ok {
			return fmt.Errorf("%s", de.Reason)
		}
		return err
	}
	if m := findCredentialRequest(reply); m != "" {
		return fmt.Errorf("reply asks the customer to send secrets (%q)", truncateRunes(m, 60))
	}
	return nil
}

// verifyNegationRe matches an imperative negation immediately before a
// credential request (e.g. "не сообщайте пароль").
var verifyNegationRe = regexp.MustCompile(`(?i)(?:^|\s)(?:не|never|not|do\s+not|don't)\s+$`)

// findCredentialRequest returns the first non-negated credential request match.
func findCredentialRequest(reply string) string {
	norm := strings.ToLower(reply)
	locs := verifyCredentialRequestRe.FindAllStringIndex(norm, -1)
	for _, loc := range locs {
		start := loc[0]
		from := start - 16
		if from < 0 {
			from = 0
		}
		if verifyNegationRe.MatchString(norm[from:start]) {
			continue
		}
		return norm[loc[0]:loc[1]]
	}
	return ""
}

func verifyStructure(reply string, ctx ValidationContext) error {
	if reply == "" {
		return fmt.Errorf("reply is empty")
	}
	maxReply := ctx.MaxReplyChars
	if maxReply <= 0 {
		maxReply = MaxReplyChars
	}
	if n := runeLen(reply); n > maxReply {
		return fmt.Errorf("reply is too long (%d > %d chars)", n, maxReply)
	}
	if n := CountQuestions(reply); n > 2 {
		return fmt.Errorf("reply asks too many questions (%d > 2)", n)
	}
	if verifyCodeFenceRe.MatchString(reply) {
		return fmt.Errorf("reply contains a code block")
	}
	trimmed := strings.TrimSpace(reply)
	if len(trimmed) >= 2 && (trimmed[0] == '{' || trimmed[0] == '[') && verifyRawJSONRe.MatchString(trimmed) {
		return fmt.Errorf("reply is a raw JSON dump")
	}
	return nil
}

func verifyGrounding(reply string, ctx ValidationContext) error {
	if err := checkGrounding(reply, ctx); err != nil {
		if de, ok := err.(*DecisionError); ok {
			return fmt.Errorf("%s", de.Reason)
		}
		return err
	}
	return nil
}
