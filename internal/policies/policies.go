// Package policies implements the configurable deny-by-default security policy engine.
package policies

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Decision string

const (
	Allow           Decision = "allow"
	Deny            Decision = "deny"
	RequireApproval Decision = "require_approval"
	AllowRedacted   Decision = "allow_redacted"
	CacheOnly       Decision = "cache_only"
)

var decisionRank = map[Decision]int{
	Allow: 0, AllowRedacted: 1, CacheOnly: 2, RequireApproval: 3, Deny: 4,
}

func MoreRestrictive(a, b Decision) Decision {
	if decisionRank[a] >= decisionRank[b] {
		return a
	}
	return b
}

// KnownPermissions is the complete set of independently controllable permissions.
var KnownPermissions = []string{
	// Account
	"account.info", "account.manage", "account.logout", "account.sessions.read", "account.sessions.revoke",
	// Conversations
	"chats.list", "chats.read_metadata", "chats.read_history", "chats.search", "chats.read_members",
	"chats.read_unread_count", "chats.mark_read", "chats.manage",
	// Messages
	"messages.read", "messages.search", "messages.send", "messages.reply", "messages.edit_own",
	"messages.delete_own", "messages.delete_others", "messages.forward", "messages.react",
	"messages.pin", "messages.schedule",
	// Attachments
	"attachments.list", "attachments.download", "attachments.upload", "attachments.send", "attachments.export",
	// Contacts
	"contacts.list", "contacts.read", "contacts.create", "contacts.modify", "contacts.delete",
	// Exports
	"exports.create", "exports.download", "exports.delete", "exports.include_media", "exports.bulk",
	// Processing
	"processing.local", "processing.external", "processing.ai", "processing.summarize", "processing.index",
	// Administration
	"admin.accounts", "admin.policies", "admin.clients", "admin.audit", "admin.configuration",
	"admin.backups", "admin.relay",
}

var knownSet = func() map[string]bool {
	m := make(map[string]bool, len(KnownPermissions))
	for _, p := range KnownPermissions {
		m[p] = true
	}
	return m
}()

// Permissions grouped for UI display.
var PermissionGroups = map[string][]string{
	"account": {"account.info", "account.manage", "account.logout", "account.sessions.read", "account.sessions.revoke"},
	"chats":   {"chats.list", "chats.read_metadata", "chats.read_history", "chats.search", "chats.read_members", "chats.read_unread_count", "chats.mark_read", "chats.manage"},
	"messages": {"messages.read", "messages.search", "messages.send", "messages.reply", "messages.edit_own",
		"messages.delete_own", "messages.delete_others", "messages.forward", "messages.react", "messages.pin", "messages.schedule"},
	"attachments":    {"attachments.list", "attachments.download", "attachments.upload", "attachments.send", "attachments.export"},
	"contacts":       {"contacts.list", "contacts.read", "contacts.create", "contacts.modify", "contacts.delete"},
	"exports":        {"exports.create", "exports.download", "exports.delete", "exports.include_media", "exports.bulk"},
	"processing":     {"processing.local", "processing.external", "processing.ai", "processing.summarize", "processing.index"},
	"administration": {"admin.accounts", "admin.policies", "admin.clients", "admin.audit", "admin.configuration", "admin.backups", "admin.relay"},
}

type Limits struct {
	MessagesPerRequest  int `json:"messages_per_request" yaml:"messages_per_request"`
	HistoryDays         int `json:"history_days" yaml:"history_days"`
	RequestsPerMinute   int `json:"requests_per_minute" yaml:"requests_per_minute"`
	MaximumAttachmentMB int `json:"maximum_attachment_mb" yaml:"maximum_attachment_mb"`
	MaxExportMB         int `json:"maximum_export_mb" yaml:"maximum_export_mb"`
}

type Redaction struct {
	PhoneNumbers        bool `json:"phone_numbers" yaml:"phone_numbers"`
	EmailAddresses      bool `json:"email_addresses" yaml:"email_addresses"`
	AuthenticationCodes bool `json:"authentication_codes" yaml:"authentication_codes"`
	PaymentInformation  bool `json:"payment_information" yaml:"payment_information"`
}

type TimeWindow struct {
	Start string `json:"start" yaml:"start"` // HH:MM UTC
	End   string `json:"end" yaml:"end"`
	Days  []int  `json:"days" yaml:"days"` // 0=Sunday
}

type Policy struct {
	Version               int                 `json:"version" yaml:"version"`
	Enabled               bool                `json:"enabled" yaml:"enabled"`
	Accounts              []string            `json:"accounts" yaml:"accounts"`
	AllowedChats          []string            `json:"allowed_chats" yaml:"allowed_chats"`
	DeniedChats           []string            `json:"denied_chats" yaml:"denied_chats"`
	Permissions           map[string]Decision `json:"permissions" yaml:"permissions"`
	Limits                Limits              `json:"limits" yaml:"limits"`
	Redaction             Redaction           `json:"redaction" yaml:"redaction"`
	CacheMode             string              `json:"cache_mode" yaml:"cache_mode"`
	ExternalProcessing    bool                `json:"external_processing" yaml:"external_processing"`
	AutomaticDownloads    bool                `json:"automatic_downloads" yaml:"automatic_downloads"`
	AutomaticReadReceipts bool                `json:"automatic_read_receipts" yaml:"automatic_read_receipts"`
	TimeWindow            *TimeWindow         `json:"time_window,omitempty" yaml:"time_window,omitempty"`
	NetworkOrigins        []string            `json:"network_origins,omitempty" yaml:"network_origins,omitempty"`
	ApprovedRecipients    []string            `json:"approved_recipients,omitempty" yaml:"approved_recipients,omitempty"`
	// ChatPermissions overrides permissions for specific chats. An explicit
	// per-chat decision for an operation replaces the base permission for that
	// chat only; global guards (allowed_chats, denied_chats, accounts, time
	// window, network origins, limits) still apply.
	ChatPermissions map[string]map[string]Decision `json:"chat_permissions,omitempty" yaml:"chat_permissions,omitempty"`
	Profile         string                         `json:"profile,omitempty" yaml:"profile,omitempty"`
}

func (p *Policy) Normalize() {
	if p.Permissions == nil {
		p.Permissions = map[string]Decision{}
	}
	normalized := make(map[string]Decision, len(p.Permissions))
	for k, v := range p.Permissions {
		normalized[strings.TrimSpace(k)] = Decision(strings.ToLower(strings.TrimSpace(string(v))))
	}
	p.Permissions = normalized
	p.CacheMode = strings.ToLower(strings.TrimSpace(p.CacheMode))
	if p.CacheMode == "" {
		p.CacheMode = "cache_only"
	}
	if p.Version == 0 {
		p.Version = 1
	}
}

// Validate checks policy structure; invalid policies fail closed.
func (p *Policy) Validate() error {
	if p == nil {
		return fmt.Errorf("policy is nil")
	}
	switch p.CacheMode {
	case "", "cache_only", "cache_first", "manual_refresh", "live", "offline":
	default:
		return fmt.Errorf("invalid cache_mode %q", p.CacheMode)
	}
	for op, d := range p.Permissions {
		if !knownSet[op] {
			return fmt.Errorf("unknown permission %q", op)
		}
		switch d {
		case Allow, Deny, RequireApproval, AllowRedacted, CacheOnly:
		default:
			return fmt.Errorf("invalid decision %q for %s", d, op)
		}
	}
	for chat, perms := range p.ChatPermissions {
		if strings.TrimSpace(chat) == "" {
			return fmt.Errorf("chat_permissions has empty chat id")
		}
		for op, d := range perms {
			if !knownSet[op] {
				return fmt.Errorf("unknown permission %q for chat %q", op, chat)
			}
			switch d {
			case Allow, Deny, RequireApproval, AllowRedacted, CacheOnly:
			default:
				return fmt.Errorf("invalid decision %q for %s in chat %s", d, op, chat)
			}
		}
	}
	if p.TimeWindow != nil {
		if _, err := parseClock(p.TimeWindow.Start); err != nil {
			return fmt.Errorf("invalid time_window.start: %w", err)
		}
		if _, err := parseClock(p.TimeWindow.End); err != nil {
			return fmt.Errorf("invalid time_window.end: %w", err)
		}
		for _, d := range p.TimeWindow.Days {
			if d < 0 || d > 6 {
				return fmt.Errorf("invalid time_window day %d", d)
			}
		}
	}
	if p.Limits.MessagesPerRequest < 0 || p.Limits.MessagesPerRequest > 500 {
		return fmt.Errorf("messages_per_request out of range")
	}
	if p.Limits.RequestsPerMinute < 0 || p.Limits.MaximumAttachmentMB < 0 || p.Limits.HistoryDays < 0 {
		return fmt.Errorf("limits must be non-negative")
	}
	return nil
}

func parseClock(s string) (int, error) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		return 0, err
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, fmt.Errorf("out of range")
	}
	return h*60 + m, nil
}

func (p Policy) Clone() Policy {
	out := p
	out.Accounts = append([]string(nil), p.Accounts...)
	out.AllowedChats = append([]string(nil), p.AllowedChats...)
	out.DeniedChats = append([]string(nil), p.DeniedChats...)
	out.NetworkOrigins = append([]string(nil), p.NetworkOrigins...)
	out.ApprovedRecipients = append([]string(nil), p.ApprovedRecipients...)
	out.Permissions = make(map[string]Decision, len(p.Permissions))
	for k, v := range p.Permissions {
		out.Permissions[k] = v
	}
	if p.TimeWindow != nil {
		tw := *p.TimeWindow
		tw.Days = append([]int(nil), p.TimeWindow.Days...)
		out.TimeWindow = &tw
	}
	if p.ChatPermissions != nil {
		out.ChatPermissions = make(map[string]map[string]Decision, len(p.ChatPermissions))
		for chat, perms := range p.ChatPermissions {
			m := make(map[string]Decision, len(perms))
			for k, v := range perms {
				m[k] = v
			}
			out.ChatPermissions[chat] = m
		}
	}
	return out
}

type Input struct {
	Operation     string
	AccountID     string
	ChatID        string
	ChatType      string
	MessageType   string
	SenderID      string
	AttachmentMB  int
	MessageCount  int
	DateFrom      time.Time
	Now           time.Time
	NetworkOrigin string
	PayloadJSON   string
}

type Result struct {
	Decision      Decision  `json:"decision"`
	Reasons       []string  `json:"reasons"`
	MatchedRules  []string  `json:"matched_rules"`
	PolicyVersion int       `json:"policy_version"`
	Redaction     Redaction `json:"redaction"`
	Limits        Limits    `json:"limits"`
	CacheMode     string    `json:"cache_mode"`
	Profile       string    `json:"profile,omitempty"`
}

// Evaluate applies deny-by-default policy rules.
func Evaluate(p *Policy, in Input) Result {
	res := Result{Decision: Deny, PolicyVersion: 1}
	if p == nil {
		res.Reasons = []string{"no policy configured; default deny"}
		return res
	}
	res.PolicyVersion = p.Version
	res.Redaction = p.Redaction
	res.Limits = p.Limits
	res.CacheMode = p.CacheMode
	res.Profile = p.Profile
	if !knownSet[in.Operation] {
		res.Reasons = []string{"unknown operation denied: " + in.Operation}
		return res
	}
	if !p.Enabled {
		res.Reasons = []string{"client policy disabled"}
		return res
	}
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	if len(p.Accounts) > 0 && !contains(p.Accounts, in.AccountID) {
		res.Reasons = []string{"account not in client allowlist"}
		res.MatchedRules = append(res.MatchedRules, "accounts allowlist")
		return res
	}
	if in.ChatID != "" {
		if contains(p.DeniedChats, in.ChatID) {
			res.Reasons = []string{"chat is explicitly denied"}
			res.MatchedRules = append(res.MatchedRules, "denied_chats")
			return res
		}
		if len(p.AllowedChats) > 0 && !contains(p.AllowedChats, in.ChatID) {
			res.Reasons = []string{"chat not in allowed_chats"}
			res.MatchedRules = append(res.MatchedRules, "allowed_chats")
			return res
		}
	}
	if p.TimeWindow != nil && !inTimeWindow(p.TimeWindow, in.Now) {
		res.Reasons = []string{"outside configured time window"}
		res.MatchedRules = append(res.MatchedRules, "time_window")
		return res
	}
	if len(p.NetworkOrigins) > 0 && !contains(p.NetworkOrigins, in.NetworkOrigin) {
		res.Reasons = []string{"network origin not allowed"}
		res.MatchedRules = append(res.MatchedRules, "network_origins")
		return res
	}
	dec, ok := p.Permissions[in.Operation]
	matched := ok
	if in.ChatID != "" && p.ChatPermissions != nil {
		if override, hasChat := p.ChatPermissions[in.ChatID]; hasChat {
			if chatDec, hasOp := override[in.Operation]; hasOp {
				// An explicit per-chat decision applies to that chat and overrides
				// the base permission. Global allowlists, denied_chats, accounts,
				// time windows, limits and network checks still apply.
				dec = chatDec
				matched = true
				res.MatchedRules = append(res.MatchedRules, fmt.Sprintf("chat %s permission %s=%s", in.ChatID, in.Operation, chatDec))
			}
		}
	}
	if !matched {
		res.Reasons = []string{"permission missing; default deny"}
		res.MatchedRules = append(res.MatchedRules, "default")
		return res
	}
	res.MatchedRules = append(res.MatchedRules, fmt.Sprintf("permission %s=%s", in.Operation, dec))
	if dec == Deny {
		res.Decision = Deny
		res.Reasons = []string{"explicitly denied"}
		return res
	}
	if in.AttachmentMB > 0 && p.Limits.MaximumAttachmentMB > 0 && in.AttachmentMB > p.Limits.MaximumAttachmentMB {
		res.Reasons = []string{"attachment exceeds maximum_attachment_mb"}
		res.MatchedRules = append(res.MatchedRules, "limits.maximum_attachment_mb")
		return res
	}
	if in.MessageCount > 0 && p.Limits.MessagesPerRequest > 0 && in.MessageCount > p.Limits.MessagesPerRequest {
		res.Reasons = []string{"request exceeds messages_per_request"}
		res.MatchedRules = append(res.MatchedRules, "limits.messages_per_request")
		return res
	}
	if !in.DateFrom.IsZero() && p.Limits.HistoryDays > 0 {
		cutoff := in.Now.Add(-time.Duration(p.Limits.HistoryDays) * 24 * time.Hour)
		// Allow a one-second boundary tolerance so relative ranges such as
		// last_24h do not fail history_days=1 due to time elapsed between
		// resolving the range and evaluating the policy.
		if in.DateFrom.Before(cutoff.Add(-time.Second)) {
			res.Reasons = []string{"requested range exceeds history_days"}
			res.MatchedRules = append(res.MatchedRules, "limits.history_days")
			return res
		}
	}
	if (in.Operation == "processing.external" || in.Operation == "processing.ai") && !p.ExternalProcessing {
		res.Decision = Deny
		res.Reasons = []string{"external processing disabled by policy"}
		res.MatchedRules = append(res.MatchedRules, "external_processing")
		return res
	}
	res.Decision = dec
	res.Reasons = []string{"policy allows with decision " + string(dec)}
	if dec == Allow && hasAnyRedaction(p.Redaction) && isReadOperation(in.Operation) {
		res.Decision = AllowRedacted
		res.Reasons = append(res.Reasons, "redaction rules apply")
	}
	if p.CacheMode == "cache_only" && isReadOperation(in.Operation) {
		res.Decision = CacheOnly
		res.Reasons = append(res.Reasons, "cache_only mode: no upstream history fetch")
	}
	if in.Operation == "messages.send" || in.Operation == "messages.reply" ||
		in.Operation == "messages.schedule" || in.Operation == "attachments.send" {
		if len(p.ApprovedRecipients) > 0 && in.ChatID != "" && !contains(p.ApprovedRecipients, in.ChatID) {
			res.Decision = RequireApproval
			res.Reasons = append(res.Reasons, "recipient not in approved_recipients; approval required")
			res.MatchedRules = append(res.MatchedRules, "approved_recipients")
		}
	}
	return res
}

func isReadOperation(op string) bool {
	return strings.Contains(op, ".read") || op == "chats.list" || op == "chats.search" ||
		op == "messages.search" || op == "attachments.list" || op == "contacts.list" ||
		op == "contacts.read" || op == "exports.create" || op == "exports.download"
}

func hasAnyRedaction(r Redaction) bool {
	return r.PhoneNumbers || r.EmailAddresses || r.AuthenticationCodes || r.PaymentInformation
}

func inTimeWindow(tw *TimeWindow, now time.Time) bool {
	if len(tw.Days) > 0 && !containsInt(tw.Days, int(now.Weekday())) {
		return false
	}
	start, _ := parseClock(tw.Start)
	end, _ := parseClock(tw.End)
	cur := now.Hour()*60 + now.Minute()
	if start <= end {
		return cur >= start && cur <= end
	}
	// Overnight window.
	return cur >= start || cur <= end
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Profiles returns ready-to-use security profile templates. Selected chats and
// accounts are applied by the caller and never added implicitly.
func Profiles() map[string]Policy {
	ro := Policy{
		Version: 1, Enabled: true, CacheMode: "cache_only", Profile: "READ_ONLY",
		Permissions: map[string]Decision{
			"account.info": Allow, "chats.list": Allow, "chats.read_metadata": Allow,
			"chats.read_history": Allow, "chats.search": Allow, "chats.read_unread_count": Allow,
			"messages.read": Allow, "messages.search": Allow,
			"contacts.list": Allow, "contacts.read": Allow,
			"attachments.list": Allow,
		},
		Redaction: Redaction{},
	}
	pa := Policy{
		Version: 1, Enabled: true, CacheMode: "cache_only", Profile: "PERSONAL_ASSISTANT",
		Permissions: map[string]Decision{
			"account.info": Allow, "chats.list": Allow, "chats.read_metadata": Allow,
			"chats.read_history": Allow, "chats.search": Allow, "chats.read_unread_count": Allow,
			"messages.read": Allow, "messages.search": Allow,
			"messages.send": RequireApproval, "messages.reply": RequireApproval,
			"messages.edit_own": RequireApproval, "messages.delete_own": Deny,
			"messages.delete_others": Deny, "messages.forward": Deny,
			"messages.react": RequireApproval, "messages.schedule": RequireApproval,
			"attachments.list": Allow, "attachments.download": Deny, "attachments.send": RequireApproval,
			"contacts.list": Allow, "contacts.read": Allow,
			"exports.create": RequireApproval, "exports.download": RequireApproval,
			"exports.include_media": Deny, "exports.bulk": Deny,
			"processing.local": Allow, "processing.external": Deny, "processing.ai": Deny,
			"processing.summarize": Deny, "processing.index": Deny,
		},
		Limits:    Limits{MessagesPerRequest: 20, HistoryDays: 7, RequestsPerMinute: 30, MaximumAttachmentMB: 5},
		Redaction: Redaction{PhoneNumbers: true, EmailAddresses: true, PaymentInformation: true},
	}
	lockdown := Policy{
		Version: 1, Enabled: false, CacheMode: "offline", Profile: "LOCKDOWN",
		Permissions: map[string]Decision{},
	}
	trusted := pa.Clone()
	trusted.Profile = "TRUSTED_CLIENT"
	trusted.Limits = Limits{MessagesPerRequest: 50, HistoryDays: 30, RequestsPerMinute: 60, MaximumAttachmentMB: 20}
	for _, op := range []string{"messages.send", "messages.reply", "messages.edit_own", "messages.react", "messages.schedule", "attachments.send", "exports.create"} {
		trusted.Permissions[op] = RequireApproval
	}
	custom := Policy{Version: 1, Enabled: true, CacheMode: "cache_only", Profile: "CUSTOM", Permissions: map[string]Decision{}}
	return map[string]Policy{
		"LOCKDOWN": lockdown, "READ_ONLY": ro, "PERSONAL_ASSISTANT": pa,
		"TRUSTED_CLIENT": trusted, "CUSTOM": custom,
	}
}

// ApplyProfile intersects an existing policy with the selected profile so that
// applying a profile never silently expands previously granted permissions.
func ApplyProfile(existing *Policy, profileName string) (Policy, error) {
	profileName = strings.ToUpper(strings.TrimSpace(profileName))
	profiles := Profiles()
	prof, ok := profiles[profileName]
	if !ok {
		return Policy{}, fmt.Errorf("unknown profile %q", profileName)
	}
	if existing == nil {
		prof.Normalize()
		return prof, nil
	}
	out := prof.Clone()
	out.Accounts = intersectStrings(existing.Accounts, prof.Accounts)
	if len(existing.Accounts) > len(out.Accounts) {
		out.Accounts = append([]string(nil), existing.Accounts...)
	}
	out.DeniedChats = unionStrings(existing.DeniedChats, prof.DeniedChats)
	if len(existing.AllowedChats) > 0 && len(prof.AllowedChats) > 0 {
		out.AllowedChats = intersectStrings(existing.AllowedChats, prof.AllowedChats)
	} else if len(existing.AllowedChats) > 0 {
		out.AllowedChats = append([]string(nil), existing.AllowedChats...)
	}
	out.Permissions = map[string]Decision{}
	for _, op := range KnownPermissions {
		old, had := existing.Permissions[op]
		nw, has := prof.Permissions[op]
		switch {
		case had && has:
			out.Permissions[op] = MoreRestrictive(old, nw)
		case had:
			out.Permissions[op] = old
		case has:
			out.Permissions[op] = nw
		default:
			out.Permissions[op] = Deny
		}
	}
	out.Limits = intersectLimits(existing.Limits, prof.Limits)
	out.Redaction.PhoneNumbers = existing.Redaction.PhoneNumbers || prof.Redaction.PhoneNumbers
	out.Redaction.EmailAddresses = existing.Redaction.EmailAddresses || prof.Redaction.EmailAddresses
	out.Redaction.AuthenticationCodes = existing.Redaction.AuthenticationCodes || prof.Redaction.AuthenticationCodes
	out.Redaction.PaymentInformation = existing.Redaction.PaymentInformation || prof.Redaction.PaymentInformation
	// Preserve per-chat overrides; evaluation intersects them with base grants.
	out.ChatPermissions = map[string]map[string]Decision{}
	for chat, perms := range existing.ChatPermissions {
		m := map[string]Decision{}
		for op, d := range perms {
			if profDec, ok := prof.Permissions[op]; ok {
				m[op] = MoreRestrictive(d, profDec)
			} else {
				m[op] = Deny
			}
		}
		out.ChatPermissions[chat] = m
	}
	out.CacheMode = moreRestrictiveCache(existing.CacheMode, prof.CacheMode)
	out.Accounts = dedupe(out.Accounts)
	out.AllowedChats = dedupe(out.AllowedChats)
	out.DeniedChats = dedupe(out.DeniedChats)
	out.Version = existing.Version + 1
	out.Profile = profileName
	out.Normalize()
	if err := out.Validate(); err != nil {
		return Policy{}, err
	}
	return out, nil
}

func intersectStrings(a, b []string) []string {
	if len(a) == 0 {
		return append([]string(nil), b...)
	}
	if len(b) == 0 {
		return append([]string(nil), a...)
	}
	var out []string
	for _, x := range a {
		if contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func unionStrings(a, b []string) []string {
	return dedupe(append(append([]string(nil), a...), b...))
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, x := range in {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func intersectLimits(a, b Limits) Limits {
	pick := func(x, y int) int {
		if x <= 0 {
			return y
		}
		if y <= 0 {
			return x
		}
		if x < y {
			return x
		}
		return y
	}
	return Limits{
		MessagesPerRequest:  pick(a.MessagesPerRequest, b.MessagesPerRequest),
		HistoryDays:         pick(a.HistoryDays, b.HistoryDays),
		RequestsPerMinute:   pick(a.RequestsPerMinute, b.RequestsPerMinute),
		MaximumAttachmentMB: pick(a.MaximumAttachmentMB, b.MaximumAttachmentMB),
		MaxExportMB:         pick(a.MaxExportMB, b.MaxExportMB),
	}
}

func cacheOrder(m string) int {
	switch m {
	case "offline":
		return 5
	case "cache_only":
		return 4
	case "manual_refresh":
		return 3
	case "cache_first":
		return 2
	case "live":
		return 1
	}
	return 4
}

func moreRestrictiveCache(a, b string) string {
	if cacheOrder(a) >= cacheOrder(b) {
		return a
	}
	return b
}

// Redact removes sensitive patterns from text according to policy flags.
func Redact(text string, r Redaction) string {
	if text == "" {
		return text
	}
	if r.PhoneNumbers {
		text = rePhone.ReplaceAllString(text, "[REDACTED_PHONE]")
	}
	if r.EmailAddresses {
		text = reEmail.ReplaceAllString(text, "[REDACTED_EMAIL]")
	}
	if r.AuthenticationCodes {
		text = reAuthCode.ReplaceAllString(text, "[REDACTED_CODE]")
	}
	if r.PaymentInformation {
		text = reCard.ReplaceAllString(text, "[REDACTED_PAYMENT]")
	}
	return text
}

var (
	rePhone    = regexp.MustCompile(`(?i)(?:\+?\d[\d\-\s().]{7,}\d)`)
	reEmail    = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	reAuthCode = regexp.MustCompile(`(?i)(?:code|код|otp|pin|пароль|password)\s*[:#-]?\s*\d{4,8}\b|\b\d{6}\b`)
	reCard     = regexp.MustCompile(`\b(?:\d[ -]*?){13,19}\b`)
)

// Simulate evaluates a policy and returns a human-readable explanation.
func Simulate(p *Policy, in Input) Result {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	return Evaluate(p, in)
}

// SortPermissions returns permissions in stable order.
func SortPermissions() []string {
	out := append([]string(nil), KnownPermissions...)
	sort.Strings(out)
	return out
}

// UnmarshalPolicy parses JSON policy config.
func UnmarshalPolicy(data []byte) (Policy, error) {
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	p.Normalize()
	return p, nil
}

// AdminPolicy returns the local-administrator policy (trusted local control).
func AdminPolicy() *Policy {
	perms := make(map[string]Decision, len(KnownPermissions))
	for _, op := range KnownPermissions {
		perms[op] = Allow
	}
	return &Policy{
		Version: 1, Enabled: true, Permissions: perms, CacheMode: "live",
		Limits:  Limits{MessagesPerRequest: 500, HistoryDays: 0, RequestsPerMinute: 600, MaximumAttachmentMB: 512},
		Profile: "ADMIN",
	}
}
