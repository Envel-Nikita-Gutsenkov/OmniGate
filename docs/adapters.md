# Adapters

The gateway talks to messengers through the adapter interface in
`internal/adapters`. Each account is backed by one adapter instance selected by
the `messenger` name when the account is created. The default build registers:

- `mock` — always available, no credentials.
- `telegram` — official Bot API by default; optional TDLib requires a custom
  build.
- `viber` — official REST Bot API only.
- `viber-local` — personal Viber desktop account: non-invasive read from a
  copy of the local SQLite database and realistic sending through the running
  Viber window (X11).
- `vk` — official VK API community bot using Bots Long Poll for ordinary group
  conversations (text send, history/attachment reads).

Telegram, Viber, and VK registrations are controlled by
`integrations.telegram.enabled`, `integrations.viber.enabled`, and
`integrations.vk.enabled` (all default `true`). `viber-local` shares the
`integrations.viber.enabled` switch. When `integrations.vk.enabled` is false,
the `vk` adapter is not registered and creating VK accounts is rejected. See
[MCP](mcp.md), [API](api.md), [Policies](policies.md), and the Russian
step-by-step guide [VK](vk.md).

## Mock adapter

The mock adapter is always registered and requires no credentials. It is an
in-memory, deterministic adapter intended for development, CI, and tests—not a
real messenger.

Seeded chats:

| Chat ID | Type | Title | Unread |
| --- | --- | --- | --- |
| `chat-work` | `group` | Work Team | 2 |
| `chat-project` | `supergroup` | Project Alpha | 0 |
| `chat-family` | `private` | Anna (family) | 1 |
| `chat-news` | `channel` | Local News | 5 |
| `saved` | `saved` | Saved Messages | 0 |

Behavior:

- Messages `1..120` are generated lazily per chat with text
  `Mock message N in <chat_id>`.
- Every 15th message has attachment `att-N` (`file.txt`, `text/plain`,
  12 bytes).
- Supports send, edit, delete, forward, react, mark-read, members, contacts,
  and attachment download. Sending to an unseen chat creates chat metadata.
- Account config `{"rate_limit_ms":"<ms>"}` injects a mock flood wait.
- Test helpers include `SetRateLimit`, `ClearRateLimit`, `SetFailSend`,
  `UpstreamOps`, `ResetOps`, and `SortedChatIDs`.

## Telegram (official Bot API)

Default build (`//go:build !tdlib`) uses the official Telegram Bot API over
HTTP.

Account config requires:

```json
{"bot_token": "<telegram-bot-token>"}
```

Optional `api_base` (default `https://api.telegram.org`). HTTP timeout is 30
seconds. `Start` calls `getMe` and records the bot profile; auth state becomes
`ready` or `error`.

Capabilities reported by the adapter:

- Supported: `auth.bot_token`, `chats.list`, `chats.read_metadata`,
  `messages.send`, `messages.reply`, `messages.edit_own`,
  `messages.delete_own`, `messages.forward`, `messages.react`,
  `attachments.list`, `attachments.download`, `attachments.send`.
- Requires configuration: `auth.personal_tdlib`.
- Requires authorization: `chats.read_members`, `messages.read`,
  `messages.delete_others`, `export`.
- Unsupported: `chats.read_history`, `chats.search`, `chats.mark_read`,
  `messages.schedule`, `contacts.list`.

Limitations:

- The official Bot API does not expose personal conversation history. The
  adapter only sees updates/state observed by the bot.
- In the default build, creating an account with `tdlib=true` or a non-empty
  `api_id` is rejected with an error explaining that TDLib is not built into
  this binary.
- `HandleUpdate`/`DrainObserved` hooks exist in the adapter, but the gateway
  does not wire admin HTTP webhook ingestion routes for Telegram updates in
  this build.

### Telegram Secretary Mode (Business)

Telegram Secretary is the primary OmniGate messenger workflow and uses the
official Bot API only. Full setup instructions, owner whitelist, permissions and
diagnostics are in the [Telegram Secretary guide](secretary.md).

A `telegram` account configured with `secretary=true` runs the Telegram
Business (Secretary) module using only the official Bot API. It long-polls
`getUpdates` with an independent context and persists the offset in
`secretary_state` (loaded before polling starts, so restarts neither lose nor
replay updates). Supported updates: `business_connection`, `business_message`,
`edited_business_message`, `deleted_business_messages`, `my_chat_member`,
`channel_post`, and `edited_channel_post`. Unknown business connections are
resolved through `getBusinessConnection` before any content is accepted.

Security and approval model:

- Every connection owner `user.id` must be in `allowed_user_ids` (optionally matched by normalized `allowed_usernames`; default only
  `100000001`). The whitelist applies to the connection owner, not to arbitrary
  message senders.
- Business connections default to `approved`; channels detected via
  `my_chat_member` (when a whitelisted owner adds the bot as administrator) are
  created with `approval_status=pending` and accept no content until an admin
  approves them (single or bulk) in the GUI/API.
- Rejected/disabled/non-`can_reply` connections cannot send. Non-whitelisted
  events are counted as dropped and store no text, chat, or owner identifiers.
- Outgoing methods (`sendMessage`, attachments, edit, delete, forward, react)
  automatically attach `business_connection_id` for business connections;
  channel sends omit it.
- `ListChats` never calls `getUpdates` in secretary mode, avoiding 409 polling
  conflicts.
- Errors are sanitized so the bot token and URL-escaped token variants never
  appear in error strings, logs, or API responses.

Historical chats before connecting cannot be exported: the database fills from
the moment the bot is connected. Event logs are pruned by
`log_retention_days`; cached messages and automatically downloaded incoming images are bounded by `cache_limit_mb` (oldest media evicted first); media files for deleted messages are removed immediately and cached images are served before re-downloading.

## Telegram TDLib (optional build)

Personal-account TDLib support is only compiled with `-tags tdlib`. It requires
CGo, `libtdjson`, and the bundled library path:
`-L third_party/tdlib/lib -ltdjson` with an rpath to that directory. TDLib is
**not** part of the default build or default image.

In the TDLib build, the adapter factory selects TDLib when the account config
has `tdlib=true` or a non-empty `api_id`; otherwise it uses the official Bot
API.

Setup:

```sh
sh scripts/build-tdlib.sh   # builds TDLib v1.8.71 into third_party/tdlib/lib (git-ignored)
CGO_ENABLED=1 go build -tags tdlib -o bin/gateway ./cmd/gateway
```

TDLib config fields (account `config`):

- `tdlib`: `"true"` to explicitly select TDLib
- `api_id` (positive integer), `api_hash` (required; create an app at
  <https://my.telegram.org/apps>)
- `phone_number` (optional; used for code login when `use_qr` is not set)
- `use_qr`: `"true"` to request a QR login link instead of a phone code
- `database_dir` (per-account TDLib database; defaults to
  `<tdlib_dir>/<accountID>`, with `tdlib_dir` default `data/tdlib`)
- `database_encryption_key` (optional TDLib database key)
- `system_language` (default `en`), `device_model` (default `OmniGate`)

Authentication is interactive and synchronized to the accounts table every
second while pending: `awaiting_code` (submit `POST /api/accounts/{id}/auth-code`),
`awaiting_password` (submit `POST /api/accounts/{id}/auth-password`), or
`awaiting_qr` (request a login link with `POST /api/accounts/{id}/auth-qr` and
open it in Telegram on the phone to confirm). `ready` enables chat/history reads,
attachment download, send (text, photos as photos, other files as documents),
edit/delete own, forward, reactions, members and contacts. Secrets (`api_hash`,
database keys) are stored encrypted and never returned by the API/UI; stats only
report whether they are set.

The web admin UI keeps the Personal Telegram and Personal Viber managers on the
Accounts screen (one place for keys, connections and sign-in flows); the
Settings screen shows a service overview with status and shortcuts instead of
duplicating the forms. The Personal Telegram form saves or
updates credentials through `POST /api/telegram-tdlib/config` (blank fields on
an existing account keep stored secrets) and starts the sign-in flow; code,
2FA and QR-link fields appear inline while the account is pending. A dashboard
statistics panel is backed by `GET /api/telegram-tdlib/stats` (account/auth
state, profile, cached chats and messages, TDLib DB size, latest cached
message).

Caveats:

- Global config `integrations.telegram.tdlib_enabled` and `tdlib_dir` are
  parsed, but runtime selection is per-account via `tdlib`/`api_id`.
- QR login uses TDLib's one-time login link (`requestQrCodeAuthentication`);
  it is not an image QR rendered by OmniGate. Open the link on a phone with
  Telegram and confirm the login on the device.
- Personal accounts are subject to Telegram's terms; automated use may risk
  account restrictions.

## Viber (official REST Bot API only)

See the [Viber guide](viber.md) for both the personal Viber Desktop adapter and
the limitations of this official REST Bot API adapter.

Requires account config:

```json
{"auth_token": "<viber-auth-token>"}
```

Optional `api_base` (default `https://chatapi.viber.com/pa`). HTTP timeout is
30 seconds. `Start` calls `get_account_info`; non-zero Viber status is an
error. Auth state becomes `ready` or `error`.

Capabilities reported by the adapter:

- Supported: `auth.bot_token`, `chats.list`, `chats.read_metadata`,
  `messages.send`, `export`.
- Requires configuration: `messages.reply`, `attachments.send`.
- Requires authorization: `auth.personal_import`, `messages.read`.
- Unsupported: `chats.read_history`, `chats.search`, `chats.read_members`,
  `chats.mark_read`, `messages.edit_own`, `messages.delete_own`,
  `messages.forward`, `messages.react`, `messages.schedule`,
  `attachments.list`, `attachments.download`, `contacts.list`.

Limitations:

- Official Viber Bot REST API only. There is no personal Viber sync, history
  import, or `import_only` runtime mode in this build.
- `integrations.viber.import_only` is parsed but has no runtime effect.
- `GetHistory` returns only messages observed via webhook updates; the Viber
  Bot API has no history endpoint. `SearchMessages` is unsupported.
- `SendMessage` sends text only and rejects attachments ("Viber requires
  publicly hosted media URLs").
- `HandleUpdate`/`DrainObserved` hooks exist, but no gateway HTTP webhook
  routes are wired for Viber updates.

## Viber local (personal desktop, non-invasive)

Step-by-step requirements, helper build and sending flow are in the
[Viber guide](viber.md).

`viber-local` drives the user's own running Viber desktop application. It never
modifies the live Viber database or kills/restarts Viber: reads use a copied
snapshot of `~/.ViberPC/<phone>/viber.db` (plus `-wal`/`-shm`), and sends inject
text/images into the already open Viber window on X11.

Account config:

```json
{"hexkey":"<64-hex database key>","phone":"+15555550100","display":":2"}
```

Required `hexkey` (64 hex chars; stored encrypted, never returned by the API or
web UI). Optional keys: `phone`, `viber_dir` (default newest
`~/.ViberPC/*/viber.db`), `display` (default `:2`), `viber_mount` (default newest
`/tmp/.mount_viber.*` with the Qt SQLite plugin), `window_id`, `input_x`/
`input_y` (default `550`/`752`), `send_delay_ms` (default `2500`), and explicit
helper paths `viber_query`, `xclipset`, `xsend2`, `xdotool`.

Native helpers live in `support/viberlocal/` and are built with
`make viber-local-helpers` into `bin/viber-local/`:

- `viber_query` — Qt6 wrapper that opens the copied database with the Viber
  SQLCipher hexkey.
- `xsend2` — X11 `XSendEvent` key/click injector (works under XWayland where
  `xdotool` clicks do not).
- `xclipset` / `xclipget` — CLIPBOARD owner and reader.

Capabilities:

- Supported: `chats.list`, `chats.read_metadata`, `chats.read_history`,
  `messages.read`, `messages.send`, `attachments.list`,
  `attachments.download`, `attachments.send`, `contacts.list`,
  `chats.read_members`, `export`, `chats.search`.
- Requires authorization: `auth.personal_import`.
- Unsupported: `chats.mark_read`, `messages.reply`, `messages.edit_own`,
  `messages.delete_own`, `messages.forward`, `messages.react`,
  `messages.schedule`, `auth.bot_token`.

Send flow and constraints:

- Sending is admin-only via `POST /api/accounts/{id}/chats/{chatID}/send`
  (session + CSRF); it bypasses the MCP/outbox path and enforces emergency
  switches (global read-only, disable outgoing), account enabled/unlocked and
  `storage.attachment_limit_mb`. Attachments are restricted to `image/png`,
  `image/jpeg`, `image/gif`, `image/webp` and 20 MiB.
- Text or PNG/JPEG clipboard is set, the Viber window is activated, the input
  area clicked, the content pasted with Ctrl+V, Return is pressed, and the
  adapter polls the database for a new outgoing event in the requested chat.
  If nothing appears (or it appeared in another chat), the send fails.
- `DownloadAttachment` only serves files under the configured Viber directory
  or `~/.ViberPC` (resolved symlinks) and enforces the size limit.
- The local Viber process (`Viber` main binary) must already be running; the
  gateway never starts a second instance.

See [Installation](installation.md) for helper dependencies, [API](api.md) for
admin send/attachment/discover/stats routes, and [Troubleshooting](troubleshooting.md).

## VK (community bot, Bots Long Poll)

See the [VK guide](vk.md) for creating the community, enabling messages and
Long Poll, adding the bot to chats and configuring permissions.

`vk` is a separate, runtime-disableable module (`integrations.vk.enabled`,
env `GATEWAY_VK_ENABLED`). It uses the official VK API with a **community**
access token and Bots Long Poll, not a personal VK account.

Account config (saved encrypted; token is never returned by API/UI):

```json
{"access_token":"<community-token>","group_id":"123456789","api_version":"5.199"}
```

`access_token` and positive integer `group_id` are required; `api_version`
defaults to `5.199`. `Start` validates the token with `groups.getById`, resolves
the community name, requests a Long Poll server and runs the poll loop.

Capabilities:

- Supported: `auth.bot_token`, `chats.list`, `chats.read_metadata`,
  `chats.read_history`, `chats.search`, `chats.mark_read`, `messages.read`,
  `messages.send`, `messages.reply`, `attachments.list`,
  `attachments.download`, `export`.
- Unsupported: `auth.personal_import`, `chats.read_members`,
  `messages.edit_own`, `messages.delete_own`, `messages.forward`,
  `messages.react`, `messages.schedule`, `attachments.send`, `contacts.list`.

Limitations:

- Community bot only. It cannot sign into a personal VK account or read
  personal conversations. In an ordinary group conversation the community must
  be added to that chat, and only messages from that point on are visible.
- Long Poll events `message_new`, `message_reply`, and `message_edit` are
  processed; observed updates are cached by the gateway (`observedLoop`). No
  public webhook or domain is required.
- Sending is text-only (`messages.send` with `random_id`); sending attachments
  returns unsupported. Incoming photo/document attachments can be listed and
  downloaded.
- There are no members/contacts, edit/delete/forward/reaction/schedule
  operations.

Admin API: `GET /api/vk/stats`, `POST /api/vk/config` (blank `access_token` on
an existing account keeps the stored token). The web UI shows the VK manager on the
Accounts screen (Settings links to it) and a dashboard statistics panel. See
[VK](vk.md) for full Russian setup instructions.

## Multi-account model

- One adapter instance per account, keyed by account ID. Account IDs are
  generated as `messenger-<random>`.
- Per-account config is stored encrypted (`config_enc`) and never returned in
  JSON (`Account.Config` is `json:"-"`).
- Caches, messages, attachments, and storage are keyed by `account_id`.
- Schedulers, cooldowns, per-request limits, and rate limits are per account.
- Account allowlists are enforced in policies for clients. A client can only
  access accounts allowed by its policy.
- `core.TestMultiAccountIsolation` verifies distinct account IDs, isolated
  caches and upstream operation counters, allowlist enforcement, outgoing
  isolation, and that deleting one account preserves another's cache.

## Creating and managing accounts

Accounts are created and managed through the admin HTTP API or the embedded web
UI. Account creation rejects disabled integrations and unsupported messenger
names. The relevant admin routes are documented in [API](api.md):

- `GET /api/accounts`, `POST /api/accounts`
- `GET /api/accounts/{id}`, `PUT /api/accounts/{id}`,
  `DELETE /api/accounts/{id}`
- `POST /api/accounts/{id}/restart`, `POST /api/accounts/{id}/logout`
- `GET /api/accounts/{id}/capabilities`
- `POST /api/accounts/{id}/auth-code`, `auth-password`, `auth-qr`
- `GET /api/accounts/{id}/chats`, `.../chats/{chatID}/messages`,
  `.../chats/{chatID}/members`, `.../contacts`, `.../info`
- `POST /api/accounts/{id}/chats/{chatID}/refresh`,
  `.../mark-read`

Example create account request (admin API, session + CSRF):

```bash
curl -sS -b cookies.txt \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $CSRF" \
  -d '{"messenger":"mock","name":"Local test"}' \
  http://127.0.0.1:8787/api/accounts
```

For `telegram`, include `"config":{"bot_token":"..."}`; for `viber`,
`"config":{"auth_token":"..."}`.

### Webhook ingestion limitation

There are no HTTP webhook ingestion routes for Telegram or Viber updates in
`internal/api`, and VK uses outbound Bots Long Poll instead of webhooks. The
adapter `HandleUpdate`/`DrainObserved` hooks exist and the gateway's background
loop periodically drains observed updates into the local cache, but no bot is
ingested through an HTTP webhook in this build.

## Optional companion helper

`cmd/companion` is a separate loopback-only bridge for local development. It
defaults to `127.0.0.1:8790`, uses a bearer token (flag `-token` or
`GATEWAY_COMPANION_TOKEN`, generated when empty), and exposes `GET /health`
and `GET /v1/export`. It serves a user-supplied local JSON export file up to
16 MiB and never contacts external networks. It is not a Viber sync or import
integration.

## Honest limitations summary

- No personal Telegram account or personal history in the default Bot API build. Secretary mode uses the official Business Bot API and does not require TDLib.
- TDLib is optional, only needed for personal-account login, and is not in the default build/image.
- Viber personal access is `viber-local` only (Linux/X11, running Viber Desktop, native helpers and a 64-hex database key). The official `viber` REST bot can send text but has no built-in inbound webhook route or history endpoint in this build.
- Official Viber Bot API only for `viber`; personal Viber desktop access is a
  separate `viber-local` adapter (X11 desktop required, Linux only) with no
  headless or remote mode.
- VK is a community bot over Bots Long Poll only: no personal VK account, no
  text-only sending (no attachment upload), and only conversations the
  community was added to.
- No messenger webhook ingestion routes are wired into the gateway HTTP server.
- Relay settings are parsed/redacted by config; when `public.enabled` and
  `relay.enabled` are true, `cmd/gateway` starts an outbound tunnel to the VPS
  relay. See [Public access](public-access.md), [API](api.md), and [MCP](mcp.md)
  for the implemented HTTP surfaces.
