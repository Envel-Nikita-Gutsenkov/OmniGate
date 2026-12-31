# Policies

The policy engine (`internal/policies`) is deny-by-default. Every operation
names a known permission; missing or unknown permissions are denied. Policies
are stored as JSON per client (and as optional reusable policy records) and
evaluated by the pure function `policies.Evaluate` / `policies.Simulate`.

Related docs: [Configuration](configuration.md) · [API](api.md) ·
[MCP](mcp.md) · [Security](security.md) · [Operations](operations.md) ·
[Architecture](architecture.md) · [Adapters](adapters.md) ·
[Troubleshooting](troubleshooting.md).

## Decisions

| Decision | Rank | Meaning |
| --- | --- | --- |
| `allow` | 0 | Permit the operation (subject to other checks and limits). |
| `allow_redacted` | 1 | Permit read output with policy redaction applied. |
| `cache_only` | 2 | Read from local cache only; no upstream fetch. |
| `require_approval` | 3 | Human administrator approval is required before execution/submission. |
| `deny` | 4 | Deny the operation. |

`MoreRestrictive(a, b)` returns the higher-ranked decision; profile
application uses it to avoid weakening existing decisions. The numeric order is
`allow < allow_redacted < cache_only < require_approval < deny`.

Behavior in the core layer:

- `SubmitOutgoing` accepts only decisions `allow` or `require_approval` from
  authorization. Other decisions fail with
  `operation decision not allowed: <decision>`.
- Approval-backed outbox execution re-evaluates the policy immediately before
  sending; `deny` and `cache_only` fail with `policy_denied`.
- Non-policy emergency switches can also deny: global read-only denies
  mutations, disable-outgoing denies outgoing operations, disable-external
  denies `processing.external`/`processing.ai`, and `disable_mcp` blocks MCP
  access (HTTP, stdio and public/module endpoints). See
  [Operations](operations.md).

### Global configuration interactions

- `security.default_policy` is parsed but not read by the engine. Deny-by-
  default is inherent: nil policy, disabled policy, unknown operation, and
  missing permissions all return `deny`.
- `security.require_approval_default` has no behavioral effect in current code.
- `security.outgoing_messages: false` (default) makes
  `core.Service.Authorize` convert an outgoing operation whose policy result is
  `allow` into `require_approval` with reason
  `outgoing_messages disabled: approval required`. This is an escalation, not a
  hard deny. Outgoing operations are `messages.send`, `messages.reply`,
  `messages.edit_own`, `messages.delete_own`, `messages.delete_others`,
  `messages.forward`, `messages.react`, `messages.pin`, `messages.schedule`,
  and `attachments.send`. There is no identity exemption in that branch.
  Setting `outgoing_messages: true` leaves the policy decision unchanged.

## Known permissions

Permissions not listed in an enabled policy are denied by default.

| Group | Permissions |
| --- | --- |
| Account | `account.info`, `account.manage`, `account.logout`, `account.sessions.read`, `account.sessions.revoke` |
| Chats | `chats.list`, `chats.read_metadata`, `chats.read_history`, `chats.search`, `chats.read_members`, `chats.read_unread_count`, `chats.mark_read`, `chats.manage` |
| Messages | `messages.read`, `messages.search`, `messages.send`, `messages.reply`, `messages.edit_own`, `messages.delete_own`, `messages.delete_others`, `messages.forward`, `messages.react`, `messages.pin`, `messages.schedule` |
| Attachments | `attachments.list`, `attachments.download`, `attachments.upload`, `attachments.send`, `attachments.export` |
| Contacts | `contacts.list`, `contacts.read`, `contacts.create`, `contacts.modify`, `contacts.delete` |
| Exports | `exports.create`, `exports.download`, `exports.delete`, `exports.include_media`, `exports.bulk` |
| Processing | `processing.local`, `processing.external`, `processing.ai`, `processing.summarize`, `processing.index` |
| Administration | `admin.accounts`, `admin.policies`, `admin.clients`, `admin.audit`, `admin.configuration`, `admin.backups`, `admin.relay` |

## Policy schema

Policy JSON/YAML fields match `policies.Policy`:

```yaml
version: 1
enabled: true
profile: PERSONAL_ASSISTANT
accounts:
  - telegram-personal
allowed_chats:
  - chat-work
denied_chats:
  - chat-news
permissions:
  account.info: allow
  messages.read: allow
  messages.search: allow
  messages.send: require_approval
  attachments.list: allow
  attachments.download: deny
  processing.external: deny
  processing.ai: deny
limits:
  messages_per_request: 20
  history_days: 7
  requests_per_minute: 30
  maximum_attachment_mb: 5
  maximum_export_mb: 100
redaction:
  phone_numbers: true
  email_addresses: true
  authentication_codes: false
  payment_information: true
cache_mode: cache_only
external_processing: false
automatic_downloads: false
automatic_read_receipts: false
time_window:
  start: "08:00"
  end: "20:00"
  days: [1, 2, 3, 4, 5]   # 0 = Sunday
network_origins:
  - 127.0.0.1
approved_recipients:
  - chat-work
chat_permissions:
  chat-work:
    messages.read: allow
    messages.send: require_approval
```

### Normalization and validation

`Policy.Normalize()`:

- Initializes a nil `permissions` map; trims permission keys and trims/lowercases
  decision values.
- Trims/lowercases `cache_mode`; empty becomes `cache_only`.
- Sets `version` to `1` if zero.

`Policy.Validate()` rejects invalid structure (fail closed):

- `cache_mode` must be `""`, `cache_only`, `cache_first`, `manual_refresh`,
  `live`, or `offline`.
- Every entry in `permissions` and `chat_permissions[chat]` must use a known
  permission name and one of the five decision values.
- Chat IDs in `chat_permissions` must be non-empty.
- `time_window.start` and `time_window.end` must parse as `HH:MM` with hours
  `0..23` and minutes `0..59`; each day must be `0..6`.
- `limits.messages_per_request` must be `0..500`.
- `limits.requests_per_minute`, `maximum_attachment_mb`, and `history_days` must
  be non-negative.

`limits.maximum_export_mb` is not range-checked by `Validate()` (a negative
value is effectively ignored by consumers that check `> 0`). Note that
`Normalize()` does not rewrite `chat_permissions` keys/decisions; direct policy
writes must already use exact lowercase permission names and decision strings.
Policies saved through the client/service APIs are normalized and validated;
invalid stored JSON fails closed to a disabled policy.

Unknown operations, unknown permissions/decisions, invalid cache modes, and
invalid time windows are rejected on save or denied at evaluation.

## Evaluation order

`policies.Evaluate(policy, input)` returns `Result{
decision, reasons, matched_rules, policy_version, redaction, limits, cache_mode,
profile }`. It evaluates in this exact order:

1. **Nil policy:** `deny`, reason `no policy configured; default deny`.
2. **Unknown operation:** `deny`, reason `unknown operation denied: <op>`.
3. **Disabled policy:** `!enabled` → `deny`, reason `client policy disabled`.
4. **Time:** if `Now` is zero, `time.Now()` is used.
5. **Account allowlist:** if `accounts` is non-empty and `AccountID` is not in
   it → `deny`, reason `account not in client allowlist`.
6. **Chat guards (when `ChatID` is non-empty):**
   - in `denied_chats` → `deny`, reason `chat is explicitly denied`;
   - non-empty `allowed_chats` and chat not listed → `deny`, reason
     `chat not in allowed_chats`.
7. **Time window:** if configured and `Now` is outside it → `deny`, reason
   `outside configured time window`.
8. **Network origins:** if non-empty and `NetworkOrigin` is not listed → `deny`,
   reason `network origin not allowed`.
9. **Base permission:** look up `permissions[operation]`.
10. **Per-chat override:** if `ChatID` is non-empty and
    `chat_permissions[ChatID][operation]` exists, that decision replaces the
    base lookup (it can grant an operation absent from base permissions or deny
    an operation allowed by base permissions). Global checks from steps 1–8
    have already been enforced.
11. **Still missing:** `deny`, reason `permission missing; default deny`.
12. **Explicit deny:** decision `deny` → `deny`, reason `explicitly denied`.
13. **Limits** (both values must be active and positive):
    - `AttachmentMB > limits.maximum_attachment_mb` → `deny`;
    - `MessageCount > limits.messages_per_request` → `deny`;
    - `DateFrom` earlier than `Now - limits.history_days*24h` → `deny`.
14. **External processing:** `processing.external` or `processing.ai` with
    `external_processing: false` → `deny`, reason
    `external processing disabled by policy`.
15. **Set decision and redaction:** decision becomes the resolved decision. If
    it is `allow`, any redaction flag is enabled, and the operation is a read
    operation → decision becomes `allow_redacted` (reason
    `redaction rules apply` appended).
16. **Cache-only mode:** if `cache_mode == "cache_only"` and the operation is a
    read operation → decision becomes `cache_only` (overrides the previous
    non-deny decision; reason `cache_only mode: no upstream history fetch`).
17. **Approved recipients:** only for `messages.send`, `messages.reply`,
    `messages.schedule`, and `attachments.send`. If `approved_recipients` is
    non-empty, `ChatID` is non-empty, and the chat is not listed → decision
    becomes `require_approval` with reason
    `recipient not in approved_recipients; approval required`.

### Read operations

`isReadOperation` is true when the operation contains `.read` (`account.` does
not have one involved, but `chats.read_*`, `messages.read`, `contacts.read`
do) or is one of: `chats.list`, `chats.search`, `messages.search`,
`attachments.list`, `contacts.list`, `exports.create`, `exports.download`.

Notably, `attachments.download` is **not** matched by `isReadOperation`, even
though it is read-like. Core separately blocks attachment downloads whenever
the policy `CacheMode` is `cache_only`.

### Limits

- `messages_per_request`, `history_days`, and `maximum_attachment_mb` are
  checked by `Evaluate` as above and may also be combined with core/storage
  caps (for example `synchronization.max_messages_per_request`,
  `storage.attachment_limit_mb`).
- `maximum_export_mb` is not checked by `Evaluate`; export generation enforces
  the stricter of `storage.max_export_mb` and the policy limit. The policy also
  applies when deciding `attachments.download` during media-inclusive exports.
- `requests_per_minute` is carried in policy limits and `Result` but is **not
  enforced by `Evaluate` or current core code**. Runtime rate limiting uses
  `scheduler.requests_per_minute` and `scheduler.account_ops_per_minute`.

### Time window

`time_window` uses the clock time and weekday of the evaluated `Now` value. In
normal requests `Now` is `time.Now()`, so this is server local time; no timezone
conversion is performed. `start <= end` is a same-day inclusive window;
`start > end` is treated as an overnight window. Days are integers with
`0 = Sunday`; an empty `days` list allows every day.

## Redaction

Redaction flags and replacement tokens in `policies.Redact` (applied in this
order; an empty string is returned unchanged):

| Flag | Pattern | Replacement |
| --- | --- | --- |
| `phone_numbers` | `(?i)(?:\+?\d[\d\-\s().]{7,}\d)` | `[REDACTED_PHONE]` |
| `email_addresses` | `(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}` | `[REDACTED_EMAIL]` |
| `authentication_codes` | `(?i)(?:code\|\x{043a}\x{043e}\x{0434}\|otp\|pin\|\x{043f}\x{0430}\x{0440}\x{043e}\x{043b}\x{044c}\|password)\s*[:#-]?\s*\d{4,8}\b\|\b\d{6}\b` | `[REDACTED_CODE]` |
| `payment_information` | `\b(?:\d[ -]*?){13,19}\b` | `[REDACTED_PAYMENT]` |

The Cyrillic alternatives in the source `authentication_codes` regexp are shown
above as Go regexp `\x{...}` Unicode escapes.

Runtime application:

- Message text is redacted in read paths (listing/fetching/searching messages
  and message threads) when the result decision is `allow_redacted` **or** any
  redaction flag is set in the returned policy redaction.
- Export generation redacts message text using the export result's redaction
  flags.
- Attachment bytes/media content are not scanned or redacted.
- Outgoing payloads are not redacted by the policy engine.
- Regex patterns are broad by design; phone/card/authentication-code patterns
  can overlap.

## Profiles

`policies.Profiles()` returns these ready-to-use templates:

| Profile | `enabled` | `cache_mode` | Limits (`messages_per_request`, `history_days`, `requests_per_minute`, `maximum_attachment_mb`) | Redaction |
| --- | --- | --- | --- | --- |
| `READ_ONLY` | true | `cache_only` | all 0 (unset) | none |
| `PERSONAL_ASSISTANT` | true | `cache_only` | 20, 7, 30, 5 | phone, email, payment |
| `TRUSTED_CLIENT` | true | `cache_only` | 50, 30, 60, 20 | phone, email, payment |
| `LOCKDOWN` | **false** | `offline` | all 0 (unset) | none |
| `CUSTOM` | true | `cache_only` | all 0 (unset) | none |

All profiles are version 1. Built-in profiles set no `accounts`,
`allowed_chats`, `denied_chats`, or `chat_permissions`; callers apply those
separately.

### Exact profile permissions

- **READ_ONLY** — allow: `account.info`, `chats.list`,
  `chats.read_metadata`, `chats.read_history`, `chats.search`,
  `chats.read_unread_count`, `messages.read`, `messages.search`,
  `contacts.list`, `contacts.read`, `attachments.list`. Every other known
  permission is omitted, hence denied.
- **PERSONAL_ASSISTANT** — allow: the 9 READ_ONLY read permissions below
  account/contacts breakdown (`chats.list`, `chats.read_metadata`,
  `chats.read_history`, `chats.search`, `chats.read_unread_count`,
  `messages.read`, `messages.search`, `attachments.list`, `contacts.list`,
  `contacts.read`) plus `account.info` and `processing.local`.
  Require approval: `messages.send`, `messages.reply`, `messages.edit_own`,
  `messages.react`, `messages.schedule`, `attachments.send`, `exports.create`,
  `exports.download`. Explicit deny: `messages.delete_own`,
  `messages.delete_others`, `messages.forward`, `attachments.download`,
  `exports.include_media`, `exports.bulk`, `processing.external`,
  `processing.ai`, `processing.summarize`, `processing.index`. Other known
  permissions are omitted (denied).
- **TRUSTED_CLIENT** — clones `PERSONAL_ASSISTANT` and sets the seven
  `require_approval` send/export operations again. Because those operations are
  already `require_approval` in `PERSONAL_ASSISTANT`, **the effective permission
  set and redaction flags are identical to `PERSONAL_ASSISTANT`**; only the
  profile name and limits (50/30/60/20 vs 20/7/30/5) differ.
- **LOCKDOWN** — `enabled: false` with an empty permission map. Evaluation
  rejects every operation with `client policy disabled`.
- **CUSTOM** — enabled, `cache_mode: cache_only`, empty permission map (all
  denied until permissions are granted). It is the default policy for a new
  client when neither an inline policy nor a profile is supplied.

`policies.AdminPolicy()` is an internal policy for administrator identities
(all known permissions `allow`, `cache_mode: live`, limits 500 messages,
`history_days: 0`, 600 requests/minute, 512 MB attachments, profile `ADMIN`).
It is not one of the selectable profile names.

### Applying a profile

`policies.ApplyProfile(existing, name)` trims/uppercases the name and errors on
unknown names. With a nil `existing` policy it returns a normalized copy of the
profile. With an existing policy it returns a clone updated as follows:

- `accounts`: intersection of existing and profile accounts (built-in profiles
  have none, so existing accounts are preserved).
- `denied_chats`: union of both lists.
- `allowed_chats`: intersection when both are non-empty; otherwise whichever is
  non-empty.
- `permissions`: for every known permission: if both define it, use
  `MoreRestrictive`; if only existing defines it, keep the existing decision;
  if only the profile defines it, use the profile decision; if neither defines
  it, set `deny`. Applying a profile therefore never weakens an existing
  decision for the same permission, but it can add profile-granted permissions
  for operations the existing policy omitted.
- `limits`: tighter positive value per field; a zero/negative value means
  unset and does not override the other side.
- `redaction`: logical OR of both sets of flags.
- `chat_permissions`: existing per-chat maps are preserved; each existing
  operation is intersected with the profile using `MoreRestrictive` if the
  profile defines that operation, otherwise set to `deny`.
- `cache_mode`: the more restrictive mode using order `offline` (5) >
  `cache_only` (4) > `manual_refresh` (3) > `cache_first` (2) > `live` (1).
- `version` becomes `existing.Version + 1`, `profile` becomes the requested
  name; the result is normalized and validated.

`CreateClient` uses the supplied profile directly (or inline policy if given),
sets `version: 1`, normalizes and validates. `UpdateClient` applies the profile
with `ApplyProfile` only when an inline policy is not also supplied; an inline
policy replaces the policy with `existing.Version + 1`.

## Per-chat access

`core.ChatAccessLevels()` returns copies of the `read_only` and `read_write`
permission maps. `SetChatAccess` supports levels `read_only`, `read_write`,
`none`, and `custom`.

Permission maps for `read_only` and `read_write` contain only the chat/message/
attachment operations below. Because `Evaluate` replaces the base permission
only when the operation is present in `chat_permissions[chat]`, **all other
known permissions fall back to the client's base policy** for that chat. In
particular `attachments.export`, account/contact/export/processing/admin
permissions are not listed in either preset.

| Operation | `read_only` | `read_write` |
| --- | --- | --- |
| `chats.list`, `chats.read_metadata`, `chats.read_history`, `chats.search`, `chats.read_members`, `chats.read_unread_count` | allow | allow |
| `messages.read`, `messages.search` | allow | allow |
| `attachments.list`, `attachments.download` | allow | allow |
| `messages.send`, `messages.reply`, `messages.edit_own`, `messages.delete_own`, `messages.forward`, `messages.react`, `messages.pin`, `messages.schedule` | deny | allow |
| `attachments.upload`, `attachments.send` | deny | allow |
| `chats.mark_read` | deny | allow |
| `messages.delete_others`, `chats.manage` | deny | deny |

Levels:

- `read_only`: installs the read-only map above for the chat.
- `read_write`: installs the read/write map above for the chat.
- `none`: installs an explicit `deny` for **every** known permission in that
  chat.
- `custom`: requires a non-empty map; permission names and decision values
  must pass `Policy.Validate()` (unknown permission or invalid decision is
  rejected). Decision strings are trimmed/lowercased when stored through
  `SetChatAccess`.

Set/remove behavior:

- `SetChatAccess` and `RemoveChatAccess` require administrator privileges and a
  non-empty `chat_id`.
- A chat listed in `denied_chats` cannot be granted any access level; the API
  returns an error telling you to remove it from `denied_chats` first.
  `Evaluate` also checks `denied_chats` before per-chat overrides, so a denied
  chat can never be re-enabled by a chat override.
- `SetChatAccess` appends the chat to `allowed_chats` if absent, leaves base
  permissions untouched, increments the policy version, validates and saves.
  Adding the first entry to an empty `allowed_chats` list narrows chat
  visibility to only the listed chats.
- `RemoveChatAccess` removes the chat from `allowed_chats` and deletes
  `chat_permissions[chat]`, increments the version, validates and saves.
  Because an empty `allowed_chats` means "no allow-list restriction", removing
  the last allowed chat removes that restriction and base policy applies
  again.
- Both actions record an `admin.clients.chat_access` audit event.
- In chat list/search filtering (`policyAllowsChat`), a chat is also hidden if
  its per-chat override sets `chats.list: deny` or
  `chats.read_metadata: deny`.

Global guards (`accounts`, `denied_chats`, `allowed_chats`, `time_window`,
`network_origins`), limits, external processing checks, redaction, and
`approved_recipients` still apply to per-chat decisions.

### API examples

```json
POST /api/clients/{id}/chat-access
{
  "chat_id": "chat-work",
  "level": "read_only"
}
```

```json
POST /api/clients/{id}/chat-access
{
  "chat_id": "chat-work",
  "level": "custom",
  "permissions": {
    "messages.read": "allow",
    "messages.search": "deny",
    "messages.send": "require_approval"
  }
}
```

```http
DELETE /api/clients/{id}/chat-access/{chatID}
GET /api/chat-access-levels
```

`GET /api/chat-access-levels` returns `{"levels":{"read_only":{...},"read_write":{...}}}`.
See [API](api.md) for authentication and other routes.

## Approvals and outgoing outbox

Outgoing actions go through the transactional outbox and approval workflow:

- Approval TTL is `ApprovalTTL = 15 minutes`. Approval statuses include
  `pending`, `approved`, `rejected`, `expired`, and `revoked`; `used_at`
  records single-use consumption.
- `SubmitOutgoing` validates the operation/fields, generates an idempotency key
  (`auto-...`) if empty (max 128 characters), enforces
  `storage.attachment_limit_mb`, and checks the account exists. It calls
  `Core.Authorize`; only `allow` and `require_approval` results are accepted.
  The request is serialized to JSON and bound to its SHA-256 hex payload hash.
- Same client plus same idempotency key returns the existing outbox item and
  approval only when the payload hash matches; reusing the key with a different
  payload fails with `idempotency key already used with different payload`.
- `allow` creates a `queued` outbox item. `require_approval` creates a
  `pending_approval` outbox item plus a `pending` approval (`apr-...`) expiring
  in 15 minutes, bound to the same payload and hash.
- `DecideApproval` is administrator-only and only acts on `pending` approvals.
  An expired approval is marked `expired` and linked `pending_approval`/`queued`
  outbox items are canceled. Reject marks the approval `rejected` and cancels
  linked outbox items; approve marks it `approved` and moves linked outbox
  items from `pending_approval` to `queued` only when the outbox payload hash
  matches.
- `RevokeApproval` is administrator-only, fails if the approval was already
  used, sets `revoked`, and cancels linked `pending_approval`/`queued` outbox
  items.
- The background outbox worker runs every second. It processes export
  approvals, expires stale pending approvals and cancels linked outbox items,
  reconciles approved-but-unconsumed matching `pending_approval` items to
  `queued`, and executes up to 20 queued items oldest first.
- Immediately before execution, the worker re-resolves the client (disabled or
  expired clients fail), decodes the payload, and re-evaluates the current
  policy. A `deny` or `cache_only` result fails with `policy_denied`. If an
  approval is attached, it must be `approved`, unused (`used_at == 0`),
  unexpired, and match the exact payload hash; the approval is consumed
  atomically with
  `UPDATE approvals SET used_at=? WHERE id=? AND status='approved' AND used_at=0 AND payload_hash=?`.
  If no approval is attached but the current decision requires approval,
  execution fails. If a client had `require_approval` at submission but the
  policy later allows execution (and an approval was attached), the approval
  must still be valid and is consumed.
- Exports use the same approvals table/TTL/single-use payload hash: creating an
  export may produce a pending approval, and the worker consumes the approval
  once before generating the export.

## Dry-run simulation

`policies.Simulate(policy, input)` evaluates with a zero `Now` replaced by the
current time. It is pure: it performs no action, no state change, and no audit
side effect beyond normal API logging. The admin API exposes the same simulator
at `POST /api/simulator` and `POST /api/policies/simulate` (session
authenticated).

Policy source precedence in the request:

1. `client_id` — loads that client's effective policy;
2. `policy_id` — loads a saved policy record's config;
3. inline `policy` — normalized and evaluated directly (not validated before
   simulation);
4. otherwise — `policies.AdminPolicy()` (all known permissions allowed, live
   cache mode).

`policies.Input` has **no JSON tags**. JSON keys must therefore match the Go
field names case-insensitively (`Operation`, `AccountID`, `ChatID`,
`ChatType`, `MessageType`, `SenderID`, `AttachmentMB`, `MessageCount`,
`DateFrom`, `Now`, `NetworkOrigin`, `PayloadJSON`). Snake-case keys such as
`chat_id` or `account_id` do not match these fields and are ignored by the
decoder. For example:

```json
POST /api/simulator
{
  "client_id": "cli-...",
  "input": {
    "Operation": "messages.send",
    "AccountID": "telegram-personal",
    "ChatID": "chat-work",
    "Now": "2026-01-15T12:00:00Z"
  }
}
```

Response shape (`policies.Result`):

```json
{
  "decision": "require_approval",
  "reasons": ["policy allows with decision require_approval"],
  "matched_rules": ["permission messages.send=require_approval"],
  "policy_version": 2,
  "redaction": {
    "phone_numbers": true,
    "email_addresses": true,
    "authentication_codes": false,
    "payment_information": true
  },
  "limits": {
    "messages_per_request": 20,
    "history_days": 7,
    "requests_per_minute": 30,
    "maximum_attachment_mb": 5,
    "maximum_export_mb": 0
  },
  "cache_mode": "cache_only",
  "profile": "PERSONAL_ASSISTANT"
}
```

`POST /api/chat-access-preview` takes `{"client_id":"...","input":{...}}`, loads
that client's policy, and returns the same `Result` (same `Input` key rule).
See [API](api.md) and [MCP](mcp.md).

MCP provides advisory access tools:

- `get_effective_permissions` returns the client's policy JSON.
- `request_access` takes `account_id`, `chat_id`, and `permissions`, evaluates
  each requested permission with the client policy and chat context, and
  returns each decision/reason/policy version. It records an `access.request`
  audit event, never modifies policy, and reports unknown permissions as
  errors. This is advisory only; a human administrator must grant access.
