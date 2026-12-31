package policies

import (
	"strings"
	"testing"
	"time"
)

func livePolicy(perms map[string]Decision) *Policy {
	p := &Policy{
		Version:     1,
		Enabled:     true,
		CacheMode:   "live",
		Permissions: perms,
	}
	p.Normalize()
	return p
}

func TestDenyByDefault(t *testing.T) {
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)

	if r := Evaluate(nil, Input{Operation: "messages.read", Now: now}); r.Decision != Deny {
		t.Fatalf("nil policy: want deny, got %s", r.Decision)
	}

	empty := livePolicy(map[string]Decision{})
	if r := Evaluate(empty, Input{Operation: "messages.read", Now: now}); r.Decision != Deny {
		t.Fatalf("missing permission: want deny, got %s", r.Decision)
	}

	if r := Evaluate(empty, Input{Operation: "not.a.permission", Now: now}); r.Decision != Deny {
		t.Fatalf("unknown operation: want deny, got %s", r.Decision)
	}

	disabled := livePolicy(map[string]Decision{"messages.read": Allow})
	disabled.Enabled = false
	if r := Evaluate(disabled, Input{Operation: "messages.read", Now: now}); r.Decision != Deny {
		t.Fatalf("disabled policy: want deny, got %s", r.Decision)
	}
}

func TestEvaluateAllowsGrantedPermission(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	r := Evaluate(p, Input{Operation: "messages.read"})
	if r.Decision != Allow {
		t.Fatalf("want allow, got %s (%v)", r.Decision, r.Reasons)
	}
	if r.PolicyVersion != 1 {
		t.Fatalf("want version 1, got %d", r.PolicyVersion)
	}
}

func TestChatPermissionsOverride(t *testing.T) {
	p := livePolicy(map[string]Decision{
		"messages.read": Allow,
		"messages.send": Allow,
	})
	p.ChatPermissions = map[string]map[string]Decision{
		"read_only": {
			"messages.send": Deny,
		},
	}

	// Base allows both.
	base := Evaluate(p, Input{ChatID: "other_chat", Operation: "messages.send"})
	if base.Decision != Allow {
		t.Fatalf("base chat: want allow, got %s", base.Decision)
	}

	// read_only chat: read still allowed, send denied despite base allow.
	roRead := Evaluate(p, Input{ChatID: "read_only", Operation: "messages.read"})
	if roRead.Decision != Allow {
		t.Fatalf("read_only messages.read: want allow, got %s", roRead.Decision)
	}
	roSend := Evaluate(p, Input{ChatID: "read_only", Operation: "messages.send"})
	if roSend.Decision != Deny {
		t.Fatalf("read_only messages.send: want deny, got %s", roSend.Decision)
	}
	foundRule := false
	for _, rule := range roSend.MatchedRules {
		if strings.Contains(rule, "chat read_only permission messages.send=deny") {
			foundRule = true
		}
	}
	if !foundRule {
		t.Fatalf("expected per-chat matched rule, got %v", roSend.MatchedRules)
	}

	// Per-chat deny applies even when base permission is absent (still deny),
	// and a per-chat allow overrides a missing base permission.
	p.ChatPermissions["special"] = map[string]Decision{"messages.send": Allow}
	if r := Evaluate(p, Input{ChatID: "special", Operation: "messages.send"}); r.Decision != Allow {
		t.Fatalf("per-chat allow override: want allow, got %s", r.Decision)
	}
}

func TestChatRestrictions(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	p.DeniedChats = []string{"bad_chat"}
	p.AllowedChats = []string{"good_chat"}

	if r := Evaluate(p, Input{ChatID: "bad_chat", Operation: "messages.read"}); r.Decision != Deny {
		t.Fatalf("denied chat: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{ChatID: "other", Operation: "messages.read"}); r.Decision != Deny {
		t.Fatalf("not in allowed_chats: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{ChatID: "good_chat", Operation: "messages.read"}); r.Decision != Allow {
		t.Fatalf("allowed chat: want allow, got %s", r.Decision)
	}
}

func TestRedactionRules(t *testing.T) {
	cases := []struct {
		name string
		flag Redaction
		in   string
		want string
	}{
		{"phone", Redaction{PhoneNumbers: true}, "call me at +1 555 123 4567", "[REDACTED_PHONE]"},
		{"email", Redaction{EmailAddresses: true}, "mail me at alice@example.com", "[REDACTED_EMAIL]"},
		{"otp", Redaction{AuthenticationCodes: true}, "your code: 123456", "[REDACTED_CODE]"},
		{"payment", Redaction{PaymentInformation: true}, "card 4111 1111 1111 1111", "[REDACTED_PAYMENT]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.in, tc.flag)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("Redact(%q) = %q, want substring %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, tc.in) {
				t.Fatalf("Redact did not change input: %q", got)
			}
		})
	}

	// With no flags, text is unchanged.
	if got := Redact("reach me at alice@example.com", Redaction{}); got != "reach me at alice@example.com" {
		t.Fatalf("no flags should not redact, got %q", got)
	}

	// Evaluation turns read operations into allow_redacted when redaction is on.
	p := livePolicy(map[string]Decision{"messages.read": Allow, "messages.send": Allow})
	p.Redaction = Redaction{PhoneNumbers: true}
	if r := Evaluate(p, Input{Operation: "messages.read"}); r.Decision != AllowRedacted {
		t.Fatalf("read op with redaction: want allow_redacted, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.send"}); r.Decision != Allow {
		t.Fatalf("send op with redaction: want allow, got %s", r.Decision)
	}
}

func TestTimeWindow(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	p.TimeWindow = &TimeWindow{Start: "09:00", End: "17:00"}

	monday := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
	if r := Evaluate(p, Input{Operation: "messages.read", Now: monday}); r.Decision != Allow {
		t.Fatalf("inside window: want allow, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", Now: time.Date(2026, 1, 5, 20, 0, 0, 0, time.UTC)}); r.Decision != Deny {
		t.Fatalf("outside window: want deny, got %s", r.Decision)
	}

	// Day restriction.
	p.TimeWindow = &TimeWindow{Start: "00:00", End: "23:59", Days: []int{int(monday.Weekday())}}
	if r := Evaluate(p, Input{Operation: "messages.read", Now: monday}); r.Decision != Allow {
		t.Fatalf("allowed day: want allow, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", Now: monday.AddDate(0, 0, 1)}); r.Decision != Deny {
		t.Fatalf("disallowed day: want deny, got %s", r.Decision)
	}

	// Overnight window.
	p.TimeWindow = &TimeWindow{Start: "22:00", End: "06:00"}
	if r := Evaluate(p, Input{Operation: "messages.read", Now: time.Date(2026, 1, 5, 23, 30, 0, 0, time.UTC)}); r.Decision != Allow {
		t.Fatalf("overnight inside: want allow, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", Now: time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)}); r.Decision != Deny {
		t.Fatalf("overnight outside: want deny, got %s", r.Decision)
	}
}

func TestLimits(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow, "attachments.download": Allow})
	p.Limits = Limits{MessagesPerRequest: 10, MaximumAttachmentMB: 5, HistoryDays: 7}
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

	if r := Evaluate(p, Input{Operation: "messages.read", MessageCount: 10, Now: now}); r.Decision != Allow {
		t.Fatalf("at limit: want allow, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", MessageCount: 11, Now: now}); r.Decision != Deny {
		t.Fatalf("over messages_per_request: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "attachments.download", AttachmentMB: 5, Now: now}); r.Decision != Allow {
		t.Fatalf("at attachment limit: want allow, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "attachments.download", AttachmentMB: 6, Now: now}); r.Decision != Deny {
		t.Fatalf("over attachment limit: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", DateFrom: now.Add(-8 * 24 * time.Hour), Now: now}); r.Decision != Deny {
		t.Fatalf("over history_days: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", DateFrom: now.Add(-6 * 24 * time.Hour), Now: now}); r.Decision != Allow {
		t.Fatalf("within history_days: want allow, got %s", r.Decision)
	}
}

func TestApprovedRecipientsAndExternalProcessing(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.send": Allow})
	p.ApprovedRecipients = []string{"trusted_chat"}
	if r := Evaluate(p, Input{ChatID: "other", Operation: "messages.send"}); r.Decision != RequireApproval {
		t.Fatalf("unapproved recipient: want require_approval, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{ChatID: "trusted_chat", Operation: "messages.send"}); r.Decision != Allow {
		t.Fatalf("approved recipient: want allow, got %s", r.Decision)
	}

	ext := livePolicy(map[string]Decision{"processing.external": Allow})
	if r := Evaluate(ext, Input{Operation: "processing.external"}); r.Decision != Deny {
		t.Fatalf("external processing disabled: want deny, got %s", r.Decision)
	}
	ext.ExternalProcessing = true
	if r := Evaluate(ext, Input{Operation: "processing.external"}); r.Decision != Allow {
		t.Fatalf("external processing enabled: want allow, got %s", r.Decision)
	}
}

func TestSimulate(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	p.Redaction = Redaction{EmailAddresses: true}
	res := Simulate(p, Input{Operation: "messages.read", ChatID: "c1"})
	if res.Decision != AllowRedacted {
		t.Fatalf("want allow_redacted, got %s", res.Decision)
	}
	if len(res.Reasons) == 0 {
		t.Fatalf("expected human-readable reasons")
	}
}

func TestProfilesAndApplyProfileDoNotExpandPermissions(t *testing.T) {
	profiles := Profiles()
	for _, name := range []string{"LOCKDOWN", "READ_ONLY", "PERSONAL_ASSISTANT", "TRUSTED_CLIENT", "CUSTOM"} {
		if _, ok := profiles[name]; !ok {
			t.Fatalf("missing profile %s", name)
		}
	}

	existing := &Policy{
		Version:     3,
		Enabled:     true,
		CacheMode:   "live",
		Permissions: map[string]Decision{"messages.send": Allow, "messages.delete_own": Allow},
	}
	applied, err := ApplyProfile(existing, "PERSONAL_ASSISTANT")
	if err != nil {
		t.Fatalf("ApplyProfile: %v", err)
	}
	if applied.Profile != "PERSONAL_ASSISTANT" {
		t.Fatalf("profile not recorded: %q", applied.Profile)
	}
	// Profile has messages.send=RequireApproval and messages.delete_own=Deny,
	// so intersecting must tighten, never keep Allow.
	if got := applied.Permissions["messages.send"]; got != RequireApproval {
		t.Fatalf("messages.send after profile: want require_approval, got %s", got)
	}
	if got := applied.Permissions["messages.delete_own"]; got != Deny {
		t.Fatalf("messages.delete_own after profile: want deny, got %s", got)
	}
	// Permissions absent from both existing and profile become Deny.
	for _, op := range KnownPermissions {
		if d, ok := applied.Permissions[op]; !ok {
			t.Fatalf("missing permission %s after ApplyProfile", op)
		} else if d == Allow {
			profDec, inProf := profiles["PERSONAL_ASSISTANT"].Permissions[op]
			if !inProf || profDec != Allow {
				t.Fatalf("ApplyProfile granted %s=allow beyond profile/existing config", op)
			}
		}
	}
	if err := applied.Validate(); err != nil {
		t.Fatalf("applied policy invalid: %v", err)
	}

	// Unknown profile rejected.
	if _, err := ApplyProfile(existing, "NO_SUCH_PROFILE"); err == nil {
		t.Fatalf("expected error for unknown profile")
	}

	// Nil existing returns a valid copy of the profile.
	p, err := ApplyProfile(nil, "READ_ONLY")
	if err != nil {
		t.Fatalf("ApplyProfile(nil): %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("profile policy invalid: %v", err)
	}
	// READ_ONLY does not allow sending.
	roSend := Evaluate(&p, Input{Operation: "messages.send"})
	if roSend.Decision != Deny {
		t.Fatalf("READ_ONLY should deny messages.send, got %s", roSend.Decision)
	}

	// Profile restricts cache mode and limits; tighter existing limits win.
	tight := &Policy{
		Version:     1,
		Enabled:     true,
		CacheMode:   "offline",
		Limits:      Limits{MessagesPerRequest: 5},
		Permissions: map[string]Decision{},
	}
	got, err := ApplyProfile(tight, "TRUSTED_CLIENT")
	if err != nil {
		t.Fatalf("ApplyProfile(tight): %v", err)
	}
	if got.CacheMode != "offline" {
		t.Fatalf("cache mode should remain most restrictive: got %s", got.CacheMode)
	}
	if got.Limits.MessagesPerRequest != 5 {
		t.Fatalf("expected tighter limit 5, got %d", got.Limits.MessagesPerRequest)
	}
}

func TestUnmarshalPolicyNormalizeAndValidate(t *testing.T) {
	data := []byte(`{"enabled":true,"cache_mode":" LIVE ","permissions":{"messages.read":"ALLOW"}}`)
	p, err := UnmarshalPolicy(data)
	if err != nil {
		t.Fatalf("UnmarshalPolicy: %v", err)
	}
	if p.CacheMode != "live" {
		t.Fatalf("cache_mode not normalized: %q", p.CacheMode)
	}
	if p.Version != 1 {
		t.Fatalf("version default: want 1, got %d", p.Version)
	}
	if p.Permissions["messages.read"] != Allow {
		t.Fatalf("decision not normalized: %q", p.Permissions["messages.read"])
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("normalized policy should validate: %v", err)
	}

	// Unknown permission rejected by Validate.
	bad := &Policy{Enabled: true, Permissions: map[string]Decision{"not.a.real.permission": Allow}}
	if err := bad.Validate(); err == nil {
		t.Fatalf("expected unknown permission error")
	}

	// Invalid decision rejected by Validate.
	badDec := &Policy{Enabled: true, Permissions: map[string]Decision{"messages.read": Decision("maybe")}}
	if err := badDec.Validate(); err == nil {
		t.Fatalf("expected invalid decision error")
	}

	// Invalid JSON rejected by UnmarshalPolicy.
	if _, err := UnmarshalPolicy([]byte(`{not json`)); err == nil {
		t.Fatalf("expected JSON error")
	}

	// Invalid cache mode / time window / limits rejected.
	if err := (&Policy{CacheMode: "bogus"}).Validate(); err == nil {
		t.Fatalf("expected invalid cache_mode error")
	}
	if err := (&Policy{TimeWindow: &TimeWindow{Start: "25:00", End: "10:00"}}).Validate(); err == nil {
		t.Fatalf("expected invalid time_window error")
	}
	if err := (&Policy{Limits: Limits{MessagesPerRequest: 501}}).Validate(); err == nil {
		t.Fatalf("expected messages_per_request out of range error")
	}
}

func TestAccountsRestriction(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	p.Accounts = []string{"acc_allowed"}

	if r := Evaluate(p, Input{Operation: "messages.read", AccountID: "acc_allowed"}); r.Decision != Allow {
		t.Fatalf("allowlisted account: want allow, got %s (%v)", r.Decision, r.Reasons)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", AccountID: "acc_other"}); r.Decision != Deny {
		t.Fatalf("non-allowlisted account: want deny, got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.read", AccountID: ""}); r.Decision != Deny {
		t.Fatalf("empty account with allowlist: want deny, got %s", r.Decision)
	}
}

func TestChatOverridesStillGatedByChatListsAndAccounts(t *testing.T) {
	p := livePolicy(map[string]Decision{"messages.read": Allow})
	p.Accounts = []string{"acc1"}
	p.DeniedChats = []string{"denied"}
	p.AllowedChats = []string{"allowed", "denied"}
	// Per-chat overrides cannot bypass global guards.
	p.ChatPermissions = map[string]map[string]Decision{
		"denied":  {"messages.send": Allow},
		"allowed": {"messages.send": Allow},
		"other":   {"messages.send": Allow},
	}

	if r := Evaluate(p, Input{Operation: "messages.send", AccountID: "acc1", ChatID: "denied"}); r.Decision != Deny {
		t.Fatalf("denied_chats must still gate per-chat allow: got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.send", AccountID: "acc1", ChatID: "other"}); r.Decision != Deny {
		t.Fatalf("allowed_chats must still gate per-chat allow: got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.send", AccountID: "acc2", ChatID: "allowed"}); r.Decision != Deny {
		t.Fatalf("accounts allowlist must still gate per-chat allow: got %s", r.Decision)
	}
	if r := Evaluate(p, Input{Operation: "messages.send", AccountID: "acc1", ChatID: "allowed"}); r.Decision != Allow {
		t.Fatalf("per-chat allow for permitted chat/account: want allow, got %s (%v)", r.Decision, r.Reasons)
	}
}

func TestMoreRestrictive(t *testing.T) {
	cases := []struct {
		a, b, want Decision
	}{
		{Allow, Deny, Deny},
		{Deny, Allow, Deny},
		{Allow, RequireApproval, RequireApproval},
		{RequireApproval, Allow, RequireApproval},
		{Allow, AllowRedacted, AllowRedacted},
		{AllowRedacted, Allow, AllowRedacted},
		{AllowRedacted, CacheOnly, CacheOnly},
		{CacheOnly, RequireApproval, RequireApproval},
		{RequireApproval, Deny, Deny},
		{Allow, Allow, Allow},
	}
	for _, tc := range cases {
		if got := MoreRestrictive(tc.a, tc.b); got != tc.want {
			t.Errorf("MoreRestrictive(%s, %s) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
}
