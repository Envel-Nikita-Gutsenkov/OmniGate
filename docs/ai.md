# Optional AI Assistant

> [!CAUTION]
> **USE AT YOUR OWN RISK.** AI can produce wrong, unsafe, or manipulated answers and actions, leak data, or take unintended actions. Review drafts and agent results, keep approvals enabled where appropriate, grant minimal permissions, and comply with applicable law and platform terms. **The author and contributors accept no liability** for AI output, leaked data, account restrictions, provider charges, or other consequences of using this feature.

OmniGate is a self-hosted AI hub: this module is the **integrated assistant for
messenger conversations**, primarily Telegram Secretary/Business and VK support
chats. Viber desktop (`viber-local`) is available for reads and manual sending,
but it is not a push transport and does not auto-enqueue AI replies in this
build; the official Viber REST adapter is also limited (see [Viber](viber.md)).
The [MCP server](mcp.md) exposes the same data and tools to
external AI clients such as ChatGPT. Both share projects, permissions, memory,
knowledge, approvals and the local SQLite store.

See also [README](../README.md) for the product overview, [projects and rights](#projects-shared-chat-groups-and-rights),
[architecture](architecture.md) and [ChatGPT connector](chatgpt-connector.md).

The `ai` module is optional and **off by default**. It drafts or sends replies to
incoming messages, learns from explicit owner instructions and connected sources,
verifies replies before delivery and can run a bounded agentic investigation
when the first answer is not sufficient.

```yaml
modules:
  ai:
    enabled: false
```

or `GATEWAY_MODULE_AI_ENABLED=false`. Runtime settings (provider, API key, model,
prompts) are configured in the admin UI wizard under **AI Assistant** and stored
encrypted in SQLite (`module.ai.config`). Projects are created in the admin UI →
**AI Assistant → Projects → New project**, then chats, memory, knowledge and a
test chat are attached to the project. API keys are never returned by the API
(`has_api_key` is exposed instead) and never written to logs, audit details or
errors.

## Providers

| Provider id | Base URL (default) | Notes |
| --- | --- | --- |
| `commandcode` | `https://api.commandcode.ai/provider/v1` | `Authorization: Bearer`, `CommandCode-Session-Id` (stable per chat), optional `x-cmd-zdr: 1`; `/chat/completions` for OpenAI-style models, `/messages` for Claude/GLM/Kimi/DeepSeek |
| `opencode-go` | `https://opencode.ai/inference/go/v1` | explicit `User-Agent`, `x-opencode-session`, `/chat/completions` |
| `opencode-console` | `https://opencode.ai/inference` | `/openai/v1/chat/completions` or `/anthropic/v1/messages` |
| `openai-compatible` | user supplied | any OpenAI-compatible `/chat/completions`; the preset default is Synthetic (`https://api.synthetic.new/openai/v1`) |

API format can be `auto`, `chat` (OpenAI chat completions) or `messages`
(Anthropic messages). The **Test connection** button verifies the model list and
performs a tiny completion. The model fields (primary, fallback, vision) are
free-text inputs backed by a provider model list: **Load models** queries the
provider `/models` endpoint for the primary or fallback settings and fills a
datalist, while still accepting a manually typed or previously saved model even
if it is missing from the list.

Provider headers (`Authorization`, `User-Agent`, `CommandCode-Session-Id`,
`x-opencode-session`, `anthropic-version`, `x-cmd-zdr`) are derived
automatically from the selected provider and API format; there is no separate
header editor. The **Providers** tab in the AI Assistant exposes provider
templates (`commandcode`, `opencode-go`, `opencode-console`,
`openai-compatible`) for primary, fallback and chain entries: picking a
template fills its default Base URL, API format and model while keeping a saved
API key. `timeout_sec` accepts 5..86400 seconds (up to 24 hours) and
`max_tokens` accepts 64..1,000,000, so reasoning models have enough room to
think.

## Fallback provider

An optional secondary provider can be configured next to the primary one:

- `fallback_provider` — one of the provider ids above (empty disables fallback).
- `fallback_base_url` — required for `openai-compatible` fallback (http/https only).
- `fallback_api_key` — blank inherits the primary API key.
- `fallback_model` — required when `fallback_provider` is set.
- `fallback_api_format` — `auto`, `chat` or `messages` (empty = `auto`).

When the primary call fails after its retries, the assistant retries the request
on the resolved fallback configuration (usage rows record both the provider and
the model so per-service and per-model stats stay truthful). The GUI shows all
services on the **Overview** tab and **Test connection / Load models** can
target the fallback settings independently (the request body carries
`"role": "fallback"`). The **Fallback provider** card in the **Providers** tab
is expanded by default and has the same provider template selector.

## Provider chain

After the primary (and the legacy fallback) the assistant can use an ordered
`chain` of up to 8 providers. A chain entry may define `provider`, `base_url`,
`api_key`, `model` and `api_format`; a blank `api_key` inherits the primary key.
A blank `model` inherits `ai.DefaultModel` (`hf:deepseek-ai/DeepSeek-V4.1-Flash-1214`,
the default pre-selected for every provider/chain model field). The chain is
tried in order after the primary fails; every entry is exposed without keys as
`chain[]` in `/api/ai/dashboard` and `/api/ai/stats`, and shown as its own
service card (role `chain`, `chain_index`). **Test connection** and **Load models**
support `"role": "chain"` plus `chain_index` in the `/api/ai/test` and
`/api/ai/models` override bodies. The **Providers** tab edits the chain as
ordered cards with add / remove / move up / move down, per-entry test and model
loading, a template selector filled from the provider presets and a provider
selector that auto-fills Base URL/format for the matching preset. Any
OpenAI-compatible Base URL can be added as an own provider. The legacy single
fallback is visible in an expanded **Legacy single fallback** card and stays
subordinate to the chain. Usage and last errors are attributed per
provider + model, so switching the provider behind a shared model id no longer
mixes services in Overview cards or the by-model table (rows recorded before
provider attribution fall back to model-only lookup).

## Reply verification (pre-send decision stage)

Every proposed customer reply passes a deterministic verification stage before
it can become a pending draft or be sent. It returns `send` or `revise` with a
concrete reason and is **enabled by default**; each rule group can be toggled in
settings:

- `verify_reply` — master switch (default `true`).
- `verify_system_errors` — raw provider/runtime errors (`Error:`, Go panics,
  exception names and stack frames, stack traces, timestamped/level log lines,
  source `file:line` references, HTTP 4xx/5xx, timeouts, quota/auth failures,
  "as an AI" boilerplate, JSON error payloads).
- `verify_hallucinations` — invented URLs, prices/amounts, dates/phones that are
  neither in the knowledge sources nor in the chat text (grounding check).
- `verify_unsafe` — requests for passwords/CVV/SMS codes or bank data, remote
  access instructions, dangerous content, and technical-internal leaks: code
  snippets/fences/commands, function or file names, internal paths/endpoints,
  raw runtime errors, and internal tool/provider/agent names. Negated safety
  warnings and ordinary support steps (UI labels, Runtime 21, public site and
  screenshot links) are allowed.
- `verify_leaks` — system prompt / instruction markers, `[source N]`-style
  internal references, hidden-instruction wording.
- `verify_structure` — empty or overlong replies, raw JSON dumps, code fences,
  more than two clarifying questions (policy guard).
- `verify_rework` — when a reply fails verification, one bounded rework attempt
  is made with the rejection reason injected as a user message; if it still
  fails (or rework is off), the draft is stored with `status = blocked`,
  `verify_status = revise`, `verify_reason` and `verify_checks_json`, is never
  auto-sent and cannot be approved from the GUI. The owner gets a DM notice and
  the GUI renders the blocked draft read-only with the reason and failed check
  chips. A normal reply passes with **zero** extra provider calls and
  `verify_status = send` is persisted on the draft/message.

Normal support answers (short, grounded, polite, at most two questions, with
plain UI steps and public links) are intentionally not blocked. A deterministic
technical-leak guard (`CheckReplySafety`) runs in decision validation
independently of the verification toggles: customer replies may never contain
code snippets or commands, stack traces, logs, raw runtime errors, internal
paths/endpoints/localhost, or internal tool/provider/agent/repository names.
When the model found a technical cause, it must translate it into simple
customer UI steps or escalate silently to the owner. The verification stage
runs in dry-run simulation too (`verify_status` / `verify_reason` on the message
and decision result), is recorded on drafts and shown as a badge in the
decisions table.

## Agentic investigation (parallel tools)

When the first attempt cannot answer (`decision = escalate`), its reply fails
verification (`verify_reply`), or its decision is rejected by grounding
validation (for example an invented link or version) or by the technical-leak
guard, the assistant runs a bounded investigation stage controlled by
`agent_enabled` (default `true`). Malformed JSON and other non-recoverable
validation errors still fail closed. A technical-leak rejection is recoverable
like grounding: the agent investigates, and the decision is re-run; if the
model still emits technical details, the reply is never sent and the task ends
as an escalated draft with an owner DM. Clean replies never enter this stage,
so the normal path adds zero provider calls. Settings:

- `agent_enabled` — master switch (default `true`).
- `agent_timeout_ms` — deadline for one investigation round (default
  `1800000` = 30 min; range `1000..7200000`).
- `agent_tool_timeout_ms` — per-tool deadline (default `900000` = 15 min; range
  `200..3600000`, clamped to `agent_timeout_ms`).
- `agent_max_tokens` — investigation token budget per task (default `3000000`;
  `0` disables the budget; max `100000000`).

The admin UI edits both timeout fields in seconds (1..7200 for the agent total,
1..3600 for a tool) and converts them to milliseconds when saving.

Each round runs tools in parallel (each in its own goroutine with panic
recovery; a failed tool is reported as a step with `status = error` instead of
stopping the round):

- `knowledge` — scoped knowledge base (`chat`/`global`/`github`/`site`/group scope).
- `github` — latest repository docs/code search; a repository stale for more
  than 6 h is refreshed at most once per task, code snippets are size-bounded.
- `site` — website guides from connected site sources (stale sites are
  re-crawled at most once per task); exact page, screenshot and link URLs are
  returned for citations.
- `history` — related messages from linked chats of the same shared group
  (remote-access chatter such as AnyDesk/RustDesk/TeamViewer lines is filtered).
- `sentry` — latest unresolved Sentry issues and releases (gated as usual by
  `sentry_enabled` on the chat and group; strictly GET-only).
- `fortenlog` — latest [FortenLog](https://github.com/Envel-Nikita-Gutsenkov/FortenLog)
  releases and open issues (gated by `fortenlog_enabled` on the chat and group;
  strictly GET-only; issue/event lists are server-side paginated).
- `ui_map` — the launcher UI map memory file excerpt matching the query.

Findings are deduplicated against the base prompt (`system + user + known`) and
earlier rounds; if a round finds nothing new it stops with `no_new_findings` and
no extra provider call is made. Grounding context (`KnownText`) includes the
conversation history, current message, and trusted operator prompts and
memories (chat/group prompts, memory files, Sentry facts), so links and versions
quoted from those are accepted while untrusted chat history remains a
legitimate citation source. Otherwise the findings are injected as an untrusted
investigation note and the decision is re-run (at most 2 rounds). A passing
answer ends with `answered`; the run stops with one of `answered`, `ignored`,
`escalate`, `verify_failed`, `no_new_findings`, `token_budget`, `timeout`,
`provider_timeout`, `provider_error`, `disabled` or `not_needed`. The token
budget is checked at the start of every round against the tokens already spent
on the task.

The final escalation or verify-blocked owner DM appends a bounded
`Investigation:` summary: a short checked line plus at most a couple of new
findings (for example `Settings → Updates → Check for updates`). Tool statistics and generic next
steps stay in the `agent_step`/`agent` event log. Every tool run and provider
round is logged as an `agent_step` event (`round=`, `tool=`, `hits=`, `new=`,
`ms=`, detail) plus a final `agent`
event (`rounds=`, `steps=`, `new=`, `tokens_used=`, `tokens_budget=`, `stop=`,
`answered=`, `ms=`). Dry-run simulation (`/api/ai/simulate` and the test chat)
emits no events and only writes `kind = simulate` usage rows; responses
include `agent_steps[]`.

The built-in memory file *ExampleApp interface map* (`builtin-launcher-ui-map`,
global) is a small demo knowledge file showing how to seed generic product
notes. It is migrated idempotently (`ai_meta seed.launcher_ui_map.v4`): the
upgrade rewrites only an unedited built-in (`updated_at == created_at`),
preserves its scope and active flag, never overwrites owner edits, and never
resurrects a deleted built-in. Replace it with your own product notes in
Admin UI → AI Assistant → Memory files.

The AI settings tab exposes the toggles and numeric fields in the
**Agentic investigation (parallel tools)** / «Агентное расследование
(параллельные инструменты)» card.

## Global monthly token limit

`monthly_token_limit` (default `50000000` = 50M tokens, `0` disables) caps total
tokens (input + output) per UTC calendar month across the whole AI module. The
limit is checked before any provider call (chat pipeline, rework, simulation,
vision); exceeding it fails fast with `monthly AI token limit exceeded` and zero
provider requests. The GUI shows used / remaining / percent with a progress
bar, and the Stats view exposes `/api/ai/dashboard` limit gauge.

## Stats view

A top-level **Stats** nav entry renders `/api/ai/dashboard`:

- `GET /api/ai/dashboard?days=30&account_id=&chat_id=&page=1&page_size=20`
  (`days` 1..365 default 30, `page_size` 1..100 default 20) returns `days`,
  `account_id`, `chat_id`, `from`/`to` (UTC unix seconds, inclusive day range),
  `cards` (calls, errors, tokens in/out/total, cached, cache-hit %, requests,
  drafts, pending, blocked, rejected, sent, auto-sent, approved, pipeline
  errors), `daily[]` (one bucket per UTC day, no gaps: calls, errors, tokens,
  cached, total, cache-hit %, requests, drafts, approved, rejected, sent,
  autosent, pipeline_errors), `monthly[]` (same buckets aggregated by
  `YYYY-MM`), `limit` (limit, used, remaining, percent, exceeded, month, month
  tokens in/out, monthly calls), `services[]`, `chain[]` (no keys), and
  paginated `drafts[]`/`draft_total`, `usage[]`/`usage_total`. Under a `chat_id`
  filter the pipeline cards and daily series are derived from the draft table
  only (daily stats cannot be filtered by chat) instead of mixing account-wide
  totals. Secrets and API keys never appear in the response.

The GUI shows headline cards, responsive SVG bar charts with axes/grid/legend
(tokens, cache-hit %, drafts by status, requests), the monthly limit gauge, the
service/chain status list, day range buttons (7/30/90/365), account/chat
filters, and paged drafts and usage tables. The AI page loads critical overview
data first and hydrates secondary panels in the background.

## Services and usage visibility

The AI Assistant **Overview** tab shows:

- Every configured AI service (primary, plus fallback when set) with provider,
  base URL, model, format, badges for configured / active / API key saved and
  whether the fallback has been used, calls, errors, tokens in/out, cached
  tokens, cache-hit %, total tokens, last-used time and the last error.
- Current-month usage (UTC `YYYY-MM`): calls, errors, tokens in/out, cached,
  total, cache-hit %, average latency, plus an all-time summary line.
- Per-model usage table (calls, errors, tokens, cached, cache-hit %, average
  latency, last used, last error), by-kind usage (calls, tokens, average
  latency) and the most recent usage rows.
- GitHub repository sources and website knowledge sources (crawled guides,
  screenshots with step context and links stored locally) with counts, an
  explicit GitHub card on project overview and quick access from **Overview**
  (the Sources tab is also labelled GitHub); long lists (knowledge, repos, sites,
  profiles, journal, events, chats, approvals, outbox, exports, test sessions,
  file chats) are paginated with a page-size selector. The test chat lists all
  available test sessions when no project filter is active and supports project
  scoping explicitly.

## Behaviour

- Per-chat settings: enabled flag, approval mode, system prompt, response rules,
  context notes, optional model override. New chats default to **approval mode**:
  the bot drafts a reply and the owner must approve it. **VK** chats default to
  **auto** mode when no explicit setting is stored, and every VK AI reply is sent
  with the disclosure `Подсказка дана системой ИИ. Человек скоро подключится.`
  appended once.
- Approval mode: the draft is sent to the owner as a private Telegram DM (never
  with `business_connection_id`) with inline **Approve** / **Reject** buttons,
  and appears in the GUI approval queue where it can be edited, approved or
  rejected. `auto` mode sends immediately.
- Only whitelisted owner IDs/usernames are processed for owner DMs and callback
  queries. This **owner control whitelist** controls who may run bot commands and
  receive alerts — it is not the chat reading whitelist. Chat access is controlled
  separately by approved Telegram connections/groups in the GUI. Owner DMs and
  callback queries from other users are dropped without storing identifiers or
  text; security audit logs only count the dropped event (rate-limited, no IDs).
- Owner DMs can teach the assistant: free-form messages, replies to a draft, and
  commands. Commands are implemented in the independent `internal/botcmd` package
  (parsing, generated help, owner rate limiting, stats formatting):
  `/help`, `/status`, `/stats`, `/chats`, `/chat <chat_id>`, `/pending`,
  `/approve <draft_id>`, `/reject <draft_id>`, `/approveall <chat_id>`,
  `/rejectall <chat_id>`, `/auto <chat_id>`, `/approval <chat_id>`,
  `/mode <chat_id> <approval|auto>`, `/enable <chat_id>`, `/disable <chat_id>`,
  `/chatrule <chat_id> <text>`, `/rule <text>`, `/remember <text>`,
  `/context <text>`, `/memories [global|chat_id]`, `/forget <memory_id>`,
  `/events [count]`. Commands and callbacks are rate-limited per owner.
  Free-form notes and draft replies are stored as memories scoped globally or
  per chat and injected into future prompts.
- Provider calls are wrapped with bounded retries (up to 3 attempts, short
  backoff) for transient network/429/5xx errors; 4xx/auth errors fail fast.
  Retry attempts are counted as provider calls and logged as events.
- Pending drafts get inline Approve/Reject buttons directly in the `/pending`
  response; `/chats` shows quick toggle-mode and enable/disable buttons.
- Website sources can be added as answer sources (`ai_sites`/`ai_site_pages`):
  the site is crawled (same host, depth/page/byte bounds, robots.txt honored,
  public-address only — private networks and credentials are rejected), and
  page text, images with their surrounding step context and same-host links are
  stored locally. The prompt gets a compact site map plus the best-matching page
  excerpts (bounded); replies cite exact `https://...` guide and screenshot URLs
  so the assistant can point the client to the right screenshot or fall back to a
  link when a chat explanation is not enough. Crawling is refreshed by the
  `site` agent tool when the site is stale (> 6 h).
- GitHub repositories can be added as answer sources (optional token stored
  encrypted, never shown). Selected docs are injected into prompts; a bounded
  code-file search is included for diagnostics and mirrored in escalation DMs.
- Knowledge base per chat/global (`ai_knowledge_items`): facts, FAQ entries,
  rules and preferences. Retrieval is deterministic keyword-overlap scoring with
  a per-request token budget; raw imported chat text is never injected, only the
  distilled style profile and compact knowledge items.
- Chat modes `learn` (observe only), `approval` (DM the owner with the draft) and
  `auto`; triggers (delay, cooldown, mention/reply, keywords, quiet hours, hourly
  cap) are configured per chat.
- Safety guard (deterministic, pre-model): customer text is checked for prompt
  injection, attempts to extract data/instructions from other chats or accounts,
  and general-purpose agent tasks (e.g. counting to 1000 by hand, writing code,
  solving math, translating, essays, games). Blocked turns record a `guard` event
  and never reach the model; dry-run simulation answers `ignore` with the reason.
  Model replies are also checked against instruction-marker leaks, technical
  internals (code, commands, stack traces, logs, internal paths/endpoints,
  tool/provider/agent names) and bulk counting sequences (`CheckReplySafety`).
  Chat isolation is enforced by chat-scoped knowledge/memory queries plus
  explicit prompt rules (`Chat isolation:`, `Scope of work:`).
- Noise control: messages that contain only a link (plus punctuation/emoji) are
  ignored before the model call (`decision` event `reason=link_only`) and never
  escalated. The prompt likewise instructs to `ignore` small talk, reactions,
  opinions and bare links, and to `escalate` only when the customer explicitly
  asks for a human or a concrete business request cannot be answered.
- Style learning: analyzing a Telegram export builds a compact style profile
  (`ai_style_profiles`) plus deduplicated knowledge items. Owner messages are
  identified from `owner_name` (HTML exports do not mark outgoing messages).
- Optional image understanding (`vision_enabled`, `vision_model`,
  `vision_use_primary` to reuse the primary chat model): inbound
  image attachments are described once and the description is added to the
  prompt as untrusted data; failures fall back to the text-only pipeline.
  The dry-run test chat accepts up to 2 images (PNG/JPEG/GIF/WebP/BMP, ≤5 MB
  each) as base64 in `images:[{name,mime,data}]`; the vision description is
  stored on the message as `vision_note` and feeds the same decision prompt.
  Vision notes are persisted (`ai_drafts.vision_note`, `ai_test_messages` and
  `ai_test_images`) and injected into later conversation history as
  `[Image description: ...]`, so follow-up messages keep the visual context
  without re-reading the image. When the investigation agent runs on a chat
  with recent images (live or test), its `image` tool may re-check those images
  once with a focused prompt; the re-check is recorded as an `agent_step` and
  only adds a new untrusted knowledge finding.
- Proactive approval-only flow: when a chat is in `approval` mode every
  incoming message (even with empty `triggers`) is processed immediately and
  produces a pending draft. Nothing is sent to the customer until the owner
  presses Approve; the owner DM explicitly says `Not sent yet — press Approve
  to send.` and carries Approve/Edit/Reject (and bulk) buttons.
- Reply guard rails: replies may contain at most two clarifying questions
  (`Policy.MaxReplyQuestions = 2`, otherwise the decision is escalated); replies
  that tell a customer to install/run remote-access software or promise a
  transfer to a human/specialist are rejected by `CheckReplySafety`. The
  assistant answers from knowledge and escalates silently when needed. Stale
  knowledge items mentioning retired remote-access tools or old demo links are
  rewritten or deactivated by the periodic knowledge sanitizer.
- Escalations send the owner a DM with the chat, reason, confidence, what was
  checked and the relevant GitHub/site file/link. Escalation is reserved for
  actionable business questions/human handoff, not casual chatter or bare links.
- Logs/events are retained for 30 days; cache and retention limits are enforced
  by the secretary maintenance loop.
- Analytics: the summary separates **today** and **all time** and keeps metrics
  unambiguous: provider calls (including retries), drafts generated, pending
  approval, manually approved/rejected, sent total, auto-sent, send failures,
  errors and feedback, plus draft-success, manual-approval and auto-send rates.
  A 14-day SVG chart, daily table, event log and audit trail are shown in the GUI;
  `/stats` prints the same summary in the owner DM.

## Projects, shared chat groups and rights

In the admin UI a **project** is built around a shared chat group: it connects
the chats of one product or team (for example Telegram + VK support), linked
sites, repositories, knowledge, memory files, style profiles and test sessions.
A group owns shared prompts, response rules, context notes, a knowledge scope
(`chat`, `global`, `github`, `site`, `repo:<name>` or `none`), memory files and a
Sentry access flag. `github` in the scope also enables website sources for
backward compatibility. Linked chats share learned memory and style profiles;
unlinked chats stay isolated. Group prompts and notes are appended as bounded
fallback context after the chat-specific fields, and a chat's own
`knowledge_scope` still takes precedence over the group scope.

Access is controlled independently from AI memory: administrators manage
per-chat access levels and policy profiles for MCP clients, while the AI
assistant is gated by owner whitelists, chat/group connection approvals, per-chat
modes and human approval. Secrets and provider tokens stay encrypted and are
never returned by the API.

Each chat and group can have user-defined tags (trimmed, lower-cased, `#`
stripped, deduplicated, Cyrillic/Latin/digits/`-`/`_`, up to 20 tags of 40
characters). Saving tags runs auto-link: when at least two chats share a tag,
a group named `#tag` is created (or an existing group that owns the tag with
`auto_link` enabled is reused) and the matching chats are linked with source
`tag:<tag>`. Unlinking a manually linked chat is never undone by auto-link
unless the tag is still present and the group allows auto-link.

Sentry prompt facts and escalation notifications are gated per chat and per
group: Sentry is used only when the chat has `sentry_enabled` and, for a linked
chat, the group also has `sentry_enabled`. New chats default to Sentry enabled;
legacy groups created before this flag was added are migrated conservatively
and can be enabled in one click in the GUI. Sentry remains strictly GET-only.

The same gating applies to FortenLog (`fortenlog_enabled` on the chat and, for
a linked chat, the group). FortenLog remains strictly GET-only; its event
payloads are shown as a bounded preview, lists use `limit`/`offset`, and UI
links come from configurable templates (`ui_url`, `project_url_template`,
`issue_url_template`, `event_url_template`) so no FortenLog web route is
hardcoded.

## Manual history import

The GUI imports Telegram Desktop exports (`result.json` or `messages.html`):
preview the parsed chats, choose the target cached chat (or a new id/title),
attach a purpose note, then apply. Import is idempotent: message IDs are derived
from the export chat/message IDs. Old history is only available through this
explicit admin import (Bot API cannot backfill history). Uploads are bounded in
size and message count.

HTML exports do not contain Telegram's numeric chat ID. Choosing the default
"new chat" target therefore creates a separate `html-<hash>` chat next to the
live chat. To attach imported history to a live chat, pick that existing chat in
the target selector before applying; to remove an unwanted local copy, use
**Delete chat** on the chat page (local cache and media only; the messenger is
not changed).

## API

All routes require the admin session (mutations also require the CSRF header):

- `GET /api/ai/dashboard` — Stats view payload (`days`, `account_id`, `chat_id`,
  `page`, `page_size`; see **Stats view** above).
- `GET /api/ai/stats` — includes `services[]` (per-service provider/model/config
  and usage counters), `chain[]` (ordered chain without keys),
  `monthly_token_limit` and the verification toggles,
  `agent_enabled`/`agent_timeout_ms`/`agent_tool_timeout_ms`/`agent_max_tokens`,
  `usage` (`calls`, `tokens_in`, `tokens_out`,
  `cached_tokens`, `total_tokens`, `cache_hit_pct`, `errors`, `avg_latency_ms`,
  `month` with the same fields, `by_model[]` (each row has `provider`, `model`,
  counters and the latest error for that provider+model), `by_kind[]`, `recent[]`),
  `fallback_provider`/`fallback_base_url`/`fallback_model` and
  `has_fallback_api_key`.
- `POST /api/ai/test` — optional JSON body overrides the saved primary settings
  (`provider`, `base_url`, `api_key`, `api_format`, `model`); with
  `"role": "fallback"` it tests the fallback config and override keys are the
  `fallback_*` ones; with `"role": "chain"` and `chain_index` it tests that
  chain entry. The response always includes `role` (and `chain_index` for
  chain).
- `POST /api/ai/models` — same override body/`role` handling as `/api/ai/test`
  (`fallback` and `chain` + `chain_index`);
  returns `{ok, models[], count?, detail, role, provider, base_url, format}`
  without spending completion tokens.
- `GET /api/ai/chats`
- `PUT /api/ai/chats/{accountID}/{chatID}`
- `POST /api/ai/drafts/{id}/approve`, `/reject`, `/edit`
- `GET /api/ai/memories`, `POST /api/ai/memories`, `DELETE /api/ai/memories/{id}`, `POST /api/ai/memories/{id}/active`
- `GET /api/ai/memory-files`, `POST /api/ai/memory-files`, `PUT /api/ai/memory-files/{id}`, `DELETE /api/ai/memory-files/{id}`, `POST /api/ai/memory-files/{id}/active`
- `GET /api/ai/shared-groups`, `POST /api/ai/shared-groups`, `PUT /api/ai/shared-groups/{id}` (group settings and tags), `POST /api/ai/shared-groups/link`, `POST /api/ai/shared-groups/unlink`, `POST /api/ai/shared-groups/auto-link`
- `GET /api/ai/sentry/status`, `GET /api/ai/sentry/releases`, `GET /api/ai/sentry/issues`, `GET /api/ai/sentry/issues/{id}`, `POST /api/ai/sentry/notify` (Sentry API access is read-only)
- `GET /api/ai/fortenlog/status`, `GET /api/ai/fortenlog/projects`, `GET /api/ai/fortenlog/releases`, `GET /api/ai/fortenlog/issues`, `GET /api/ai/fortenlog/issues/{id}`, `GET /api/ai/fortenlog/issues/{id}/events`, `GET /api/ai/fortenlog/issues/{id}/events/{eventID}`, `GET /api/ai/fortenlog/events`, `POST /api/ai/fortenlog/notify` (read-only FortenLog API; paginated with `limit`/`offset`)
- `GET /api/ai/repos`, `POST /api/ai/repos`, `DELETE /api/ai/repos/{id}`, `POST /api/ai/repos/{id}/sync`
- `GET /api/ai/sites`, `POST /api/ai/sites` (`url`, `enabled`), `DELETE /api/ai/sites/{id}`, `POST /api/ai/sites/{id}/sync`
- `POST /api/ai/import` (multipart: `file`, `account_id`, `mode=preview|apply|analyze`, `export_chat_index`, `target_chat_id`, `target_title`, `connection_id`, `purpose`, `owner_name`; preview returns `owner_candidates`)
- `GET /api/ai/knowledge`, `POST /api/ai/knowledge`, `DELETE /api/ai/knowledge/{id}`, `POST /api/ai/knowledge/{id}/active`
- `POST /api/ai/profile/rebuild`, `GET /api/ai/profiles`
- `GET /api/ai/decisions` (filters: `account_id`, `chat_id`, `action`, `status`, `limit`)
- `POST /api/ai/simulate`, `GET/POST/DELETE /api/ai/test-sessions`, `POST /api/ai/test-sessions/{id}/messages`
  (both accept optional `images:[{name,mime,data}]`, max 2 images, 5 MB each;
  responses include `images[]` on messages and `vision_note`; requests are
  bounded to 32 MB; responses also carry `agent_steps[]` when the investigation
  stage ran)
