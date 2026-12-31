# Admin HTTP API

The admin API is served by `internal/api` on the admin listener (default
`127.0.0.1:8787`) and also serves the embedded web UI at `/`. It is separate
from the MCP endpoint:

- **Admin API**: session cookie (`pgw_session`) plus `X-CSRF-Token` on mutating
  requests. Admin sessions/tokens cannot be used for MCP.
- **MCP**: client bearer token `pgw_...`; admin tokens are rejected. See
  [MCP](mcp.md).

All admin routes apply security headers: `X-Content-Type-Options: nosniff`,
`X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, restrictive
`Permissions-Policy` and CSP. HSTS is added only when
`server.tls_cert_file` is configured.

## Common protections

- **Host check** on every admin route (including `/api/health`): allowed when
  `server.public_admin: true`; otherwise only `localhost`, `127.0.0.1`,
  `::1`, `server.public_tls_host`, and matching `server.allowed_origins`.
  Failure: `403 {"error":"host not allowed","status":403}`.
- **Origin check** on non-GET/HEAD/OPTIONS requests when an `Origin` header is
  present: must match `http(s)://<Host>` or a configured allowed origin.
  Failure: `403 {"error":"origin not allowed"}`.
- **Body cap**: `security.max_body_bytes` (default 4 MiB).
- **No-store**: responses under `/api/` set `Cache-Control: no-store`.
- **Session cookie**: `pgw_session`, `HttpOnly`, `SameSite=Strict`, `Path=/`;
  `Secure` when TLS certificate and public host are configured. Default session
  timeout is 15 minutes (`security.session_timeout_minutes`).
- **CSRF**: required on all mutating authenticated routes via `X-CSRF-Token`
  matching the session CSRF value.
- **Login rate limit**: `security.max_login_attempts` (default 5) per 5 minutes
  per remote IP; returns `429` when locked.
- **Error shape**: `{"error":"message","status":code}`. Common mappings:
  invalid input `400`, unauthenticated `401`, policy/CSRF/host/origin `403`,
  not found `404`, conflict/already configured `409`, unsupported `501`.

## Routes

The complete route list from `internal/api/server.go`. Routes marked **auth**
require a valid session cookie; mutating methods on them also require
`X-CSRF-Token`.

### Session and metadata (unauthenticated / optional session)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/status` | `{initialized, authenticated, require_mfa, version}`; adds `{username, csrf}` when authenticated. |
| `GET` | `/api/health` | `{status:"ok"\|"degraded", version:"1.0.0", time:<unix>}`. |
| `POST` | `/api/setup` | Body `{username,password}`. Only allowed when no admin exists; otherwise `409`. Returns `{username,csrf}` and sets session cookie. |
| `POST` | `/api/login` | Body `{username,password,totp?}`. Returns `{username,csrf}` and sets cookie. |
| `POST` | `/api/logout` | Revokes current session, clears cookie, returns `{ok:true}`. |
| `GET` | `/api/me` | Requires session; `{username,csrf,is_admin:true}`. |
| `GET` | `/api/meta` | Version, messengers, permissions, access levels, profiles, cache mode, outgoing enabled, session timeout, require MFA, retention days. |
| `GET` | `/` | Embedded SPA / static assets with SPA fallback. |

### Accounts (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/accounts` | List accounts with capabilities; config is never returned. |
| `POST` | `/api/accounts` | Body `{messenger,name,config}` (config is string map). Returns `201`. |
| `GET` | `/api/accounts/{id}` | One account with capabilities. |
| `PUT` | `/api/accounts/{id}` | Update `{name?, enabled?, locked?, config?}`. |
| `DELETE` | `/api/accounts/{id}` | Delete account; returns `{deleted:id}`. |
| `POST` | `/api/accounts/{id}/restart` | Restart adapter for account. |
| `POST` | `/api/accounts/{id}/logout` | Logout adapter session; returns `{ok:true}`. |
| `GET` | `/api/accounts/{id}/capabilities` | `{capabilities}`. |
| `POST` | `/api/accounts/{id}/auth-code` | Body `{code}` for TDLib auth. |
| `POST` | `/api/accounts/{id}/auth-password` | Body `{password}` for TDLib 2FA. |
| `POST` | `/api/accounts/{id}/auth-qr` | Requests a one-time TDLib login link and returns `{qr}` (the login URL to open in Telegram on the phone; no submit-QR route). |
| `GET` | `/api/accounts/{id}/chats` | Query `limit` (1–100, default 50), `offset`, `refresh`. |
| `DELETE` | `/api/accounts/{id}/chats/{chatID}` | Remove the locally cached chat, its messages and cached media; nothing is deleted in the messenger. Returns `{deleted}` (removed message count). |
| `POST` | `/api/accounts/{id}/chats/{chatID}/refresh` | Fetch one chat with bounded refresh. |
| `GET` | `/api/accounts/{id}/chats/{chatID}/messages` | Query `limit` (0–500), `before_id`, `date_from`, `date_to` (RFC3339 or Unix), `query`, `refresh`. |
| `POST` | `/api/accounts/{id}/chats/{chatID}/mark-read` | Mark chat read; `{ok:true}`. |
| `GET` | `/api/accounts/{id}/chats/{chatID}/members` | Query `limit` (1–200, default 50); `{members}`. |
| `GET` | `/api/accounts/{id}/contacts` | Query `limit` (1–500, default 100); `{contacts}`. |
| `GET` | `/api/accounts/{id}/info` | Account profile info. |
| `POST` | `/api/accounts/{id}/chats/{chatID}/send` | **Admin send for `viber-local`, personal Telegram (TDLib), and VK (text only)**: body `{text?, attachment_name?, attachment_mime?, attachment_data_base64?}` (raw base64 or `data:` URL, image/* as photo, other files as document for Telegram; attachments are rejected for VK; up to 16 MiB body / configured attachment limit). Returns `201` with the delivered message. Enforces session+CSRF, emergency switches, enabled/unlocked account, and `AuthReady`. |
| `GET` | `/api/accounts/{id}/chats/{chatID}/messages/{messageID}/attachments/{attachmentID}` | Download attachment bytes; `?inline=1` sets `Content-Disposition: inline`. Sets `X-Content-Type-Options: nosniff` and `Cache-Control: no-store`. |
| `GET` | `/api/viber-local/discover` | Probe local Viber install: database directories, running process/PID, X11 windows, display, mount, helper availability. Never returns the hexkey (`key_required: true`). |
| `GET` | `/api/viber-local/stats` | Dashboard statistics for the configured `viber-local` account (chats, contacts, incoming/outgoing, photos, last 24h, latest message, DB size, helpers, key fingerprint); empty stats when not configured. |
| `GET` | `/api/telegram-tdlib/stats` | Dashboard statistics for the configured personal Telegram (TDLib) account (status/auth state, profile, cached chats/messages, DB size, latest cached message, secret-presence booleans); `configured:false` when none. |
| `POST` | `/api/telegram-tdlib/config` | Create or update the personal Telegram (TDLib) account: body `{account_id?, name?, api_id?, api_hash?, phone_number?, database_dir?, use_qr?}`. On an existing account empty `api_id`/`api_hash`/`phone_number` keep stored values; `api_hash` is stored encrypted and never returned. Restarts the adapter and returns `{account, stats}`. |
| `GET` | `/api/vk/stats` | Dashboard statistics for the configured VK community bot (status/auth state, community name, `group_id`, `api_version`, `token_set` boolean, cached chats/messages, latest message, error); `configured:false` when none. The token is never returned. |
| `POST` | `/api/vk/config` | Create or update the VK community bot account: body `{account_id?, name?, group_id?, access_token?, api_version?}`. Requires a positive integer `group_id`; `access_token` is required for a new account and a blank value on an existing account keeps the stored token. The token is stored encrypted, never returned, and the adapter is restarted. Returns `{account, stats}`; changing config is audited as `admin.vk_config`. |
| `GET` | `/api/telegram-secretary/stats` | Read-only Telegram Secretary dashboard payload: configuration flags, `token_set`, whitelist, limits, cache usage, offset/poll state, counts, connections with pending count, 14-day daily series, and the last 100 events. The bot token is never returned. |
| `POST` | `/api/telegram-secretary/config` | Create/update the managed secretary account: body `{account_id?, name?, enabled?, bot_token?, allowed_user_ids?, allowed_usernames?, poll_timeout_seconds?, log_retention_days?, cache_limit_mb?}`. `allowed_user_ids` accepts numeric IDs and/or `@usernames`; `allowed_usernames` accepts usernames separately. Blank `bot_token` keeps the stored encrypted token; a token is required on creation. Restarts the adapter and returns `{account, stats}`; audited as `admin.telegram_secretary_config` without the token. |
| `POST` | `/api/telegram-secretary/connections/status` | Set one connection/channel approval status: body `{connection_id, status: "approved" | "rejected" | "pending"}`. Useful for manual channel approval. Audited as `admin.telegram_secretary_connection`. |
| `POST` | `/api/telegram-secretary/connections/bulk` | Bulk-approve/reject all pending connections and channels: body `{status: "approved" | "rejected"}`. Returns `{updated, stats}`; audited as `admin.telegram_secretary_bulk`. |

### Clients and chat access (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/clients` | `{clients}`. Token hash is never returned. |
| `POST` | `/api/clients` | Body `ClientInput`: `name`, optional `enabled`, `is_admin`, `expires_at`, `policy`, `profile`. Returns `201 {client, token}` where `token` is `pgw_...` and shown only once. |
| `GET` | `/api/clients/{id}` | One client. |
| `PUT` | `/api/clients/{id}` | Update client via `ClientInput`. |
| `DELETE` | `/api/clients/{id}` | Delete client; `{deleted:id}`. |
| `PUT` | `/api/clients/{id}/policy` | Replace client policy. |
| `POST` | `/api/clients/{id}/rotate-token` | Returns `{token}` (new token, shown once). |
| `POST` | `/api/clients/{id}/chat-access` | Body `{chat_id, level, permissions?}`. Levels: `none`, `read_only`, `read_write`, `custom`. Returns updated client. |
| `DELETE` | `/api/clients/{id}/chat-access/{chatID}` | Remove per-chat access; returns updated client. |
| `GET` | `/api/chat-access-levels` | `{levels}`. |
| `POST` | `/api/chat-access-preview` | Body `{client_id, input}`; evaluates hypothetical policy input without action. |

### Storage vaults (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/storage/vaults` | `{vaults}`: vaults with quota, usage, assigned clients and last access. |
| `POST` | `/api/storage/vaults` | Body `StorageVaultInput` (`name`, optional `quota_mb` default 10240, `log_retention_days` default 14, `enabled`, `client_ids`). Returns `201 {vault}`. |
| `GET` | `/api/storage/vaults/{id}` | One vault (`{vault}`). |
| `PUT` | `/api/storage/vaults/{id}` | Partial update of `StorageVaultInput`; `client_ids` replaces assignments when present. |
| `DELETE` | `/api/storage/vaults/{id}` | Delete vault, its folder and logs; `{deleted:id}`. |
| `GET` | `/api/storage/vaults/{id}/logs` | Query `days` (effective days are clamped to the vault retention; omitted/0 = retention), `limit` (1–1000, default 200); `{logs, days, retention_days}`. |

Vault folders live under `<data_dir>/storage/<vault-id>`; files placed there
directly on the host are visible to assigned MCP clients and count toward the
quota. MCP clients use the `storage_*` tools and cannot leave the folder.

### Policies (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/policies` | `{policies}`. |
| `POST` | `/api/policies` | Save policy record. |
| `GET` | `/api/policies/{id}` | Get policy record. |
| `PUT` | `/api/policies/{id}` | Update policy record. |
| `DELETE` | `/api/policies/{id}` | Delete policy record; `{ok:true}`. |
| `POST` | `/api/simulator` | Body `{policy?, policy_id?, client_id?, input}`. |
| `POST` | `/api/policies/simulate` | Same handler as simulator. |

### Approvals and outbox (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/approvals` | Query `status`, `limit` (1–500, default 100); `{approvals, ai_drafts}` (MCP policy approvals and AI reply drafts for the Approvals page). |
| `POST` | `/api/approvals/{id}/decide` | Body `{approve:bool}`. Single-use decision. |
| `POST` | `/api/approvals/{id}/revoke` | Revoke approval; `{ok:true}`. |
| `GET` | `/api/outbox` | Query `status`, `limit` (1–500, default 100); `{outbox}`. |
| `POST` | `/api/outbox/{id}/cancel` | Cancel outbox item. |
| `POST` | `/api/outbox/{id}/retry` | Retry outbox item. |
| `POST` | `/api/outbox` | Submit outgoing request; returns `202`. |

### Exports (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/exports` | Query `limit` (1–500, default 100); `{exports}`. |
| `POST` | `/api/exports` | Create export; returns `202`. |
| `GET` | `/api/exports/{id}` | Export status. |
| `DELETE` | `/api/exports/{id}` | Delete export; `{deleted:id}`. |
| `POST` | `/api/exports/{id}/cancel` | Cancel export. |
| `GET` | `/api/exports/{id}/download` | Download completed export as attachment; sets `Content-Disposition` and `nosniff`. |

### Audit, operations, emergency, settings, TOTP (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/audit` | Query `limit` (1–500, default 100), `client_id`, `account_id`, `operation`, `result`, `before_id`; `{events}`. |
| `GET` | `/api/audit/stats` | `{total, failed, last_24h}`. |
| `GET` | `/api/stats` | Service statistics. |
| `GET` | `/api/diagnostics` | `{accounts}` diagnostics. |
| `GET` | `/api/emergency` | `{disable_mcp, disable_outgoing, disable_external, global_read_only}`. |
| `PUT` | `/api/emergency` | Update `EmergencyState`. |
| `GET` | `/api/settings` | Redacted config, `settings` (e.g. `ui.language`), and emergency state. |
| `PUT` | `/api/settings` | Body `{language?: "en"\|"ru"}`; unsupported language returns `400`. |
| `GET` | `/api/totp/status` | `{enabled, require_mfa}`. |
| `POST` | `/api/totp/setup` | Starts setup; returns `{secret, otpauth_url, qr_png}`. `qr_png` is an optional `data:image/png;base64,...` QR code; manual secret entry works without it. `409` if already enabled. |
| `POST` | `/api/totp/enable` | Body `{code}`; returns `{enabled:true, recovery_codes:[...]}`. |
| `POST` | `/api/totp/disable` | Body `{code}` (TOTP or recovery code); `409` when `security.require_mfa` is enabled. |

### Public access, OAuth and modules (all **auth**)

| Method | Path | Notes |
| --- | --- | --- |
| `GET` | `/api/public/status` | `{public:{enabled,url,listen_addr,tls}, oauth:{enabled,allow_dynamic_registration,...}, modules:{...}}` summary. |
| `GET` | `/api/oauth/clients` | `{clients}`: OAuth clients (public/confidential, disabled flag, redirect URIs, last use). Secrets are never returned. |
| `POST` | `/api/oauth/clients` | Body `ClientInput` (`name`, `redirect_uris`, `public`); returns `201 {client, client_secret}` — the secret is shown only once. |
| `POST` | `/api/oauth/clients/{id}/disabled` | Body `{disabled:bool}`; disabling also revokes all tokens of that client. |
| `POST` | `/api/oauth/clients/{id}/revoke-all` | Revoke every access/refresh token issued to the client. |
| `DELETE` | `/api/oauth/clients/{id}` | Delete OAuth client. |
| `GET` | `/api/oauth/grants` | Query `client_id` (optional); `{grants}` (token metadata only, never token values). |
| `POST` | `/api/oauth/grants/{id}/revoke` | Revoke one token family/record by id. |
| `GET` | `/api/oauth/consents` | `{consents}` recorded consent decisions. |
| `POST` | `/api/oauth/consents/delete` | Body `{client_id, subject, resource}`; removes a consent record. |
| `GET` | `/api/modules` | `{modules}` state for each module (`browser`, `drive`, `ai`): enabled, master switch, token status (browser/drive), sanitized config and key-presence flags. |
| `GET` | `/api/modules/{id}` | One module state. |
| `PUT` | `/api/modules/{id}` | Body `{enabled?, config?}`; validates config, stores it encrypted, audits the change. |
| `POST` | `/api/modules/{id}/rotate-credential` | Issue a new module bearer token (`pgw_mod_...`); returned once. |
| `POST` | `/api/modules/{id}/revoke-credential` | Revoke the module bearer token. |
| `POST` | `/api/modules/{id}/test` | Connectivity self-test (CDP endpoint, browser executable and egress-route checks for `browser`; share directory access for `drive`; provider connection test for `ai`). |

### AI Assistant (`/api/ai/*`, all **auth**)

The optional AI Assistant module (`modules.ai.enabled`, off by default) exposes
its admin routes under `/api/ai/` on the admin listener; session cookie plus
CSRF apply, mutations are audited and no keys are ever returned. Route
families:

- Settings, stats and services: `/api/ai/dashboard`, `/api/ai/stats`,
  `/api/ai/test`, `/api/ai/models`, `/api/ai/chats/{accountID}/{chatID}`.
- Drafts: `/api/ai/drafts/{id}/approve`, `/reject`, `/edit` (plus bulk
  actions).
- Memory: `/api/ai/knowledge`, `/api/ai/memories`, `/api/ai/memory-files`,
  `/api/ai/shared-groups` (including `link`, `unlink`, `auto-link`),
  `/api/ai/profiles`, `/api/ai/profile/rebuild`.
- Knowledge sources: `/api/ai/repos` (GitHub, `<id>/sync`), `/api/ai/sites`
  (website crawler, `<id>/sync`), `/api/ai/sentry/status`, `issues`,
  `issues/{id}`, `releases`, `notify` (read-only Sentry API),
  `/api/ai/fortenlog/status`, `projects`, `releases`, `issues`,
  `issues/{id}`, `issues/{id}/events`, `issues/{id}/events/{eventID}`,
  `events`, `notify` (read-only FortenLog API, paginated with `limit`/`offset`).
- Learning and dry-run: `/api/ai/import` (Telegram export upload), `/api/ai/decisions`
  (audit), `/api/ai/simulate` and `/api/ai/test-sessions` (messages accept
  optional images; responses include `images[]`, `vision_note` and
  `agent_steps[]`).

Full route reference, payloads and limits: [AI Assistant API](ai.md#api).

## Example workflow with curl

Discover and connect a personal Viber account (admin only). The hexkey is
accepted in the encrypted account config and is never returned by any route:

```bash
curl -sS -b cookies.txt http://127.0.0.1:8787/api/viber-local/discover

curl -sS -b cookies.txt -H 'Content-Type: application/json' -H "X-CSRF-Token: $CSRF" \
  -d '{"messenger":"viber-local","name":"Personal Viber","config":{"hexkey":"<64-hex>","phone":"375...","display":":2"}}' \
  http://127.0.0.1:8787/api/accounts

# Send an image to an existing chat
curl -sS -b cookies.txt -H 'Content-Type: application/json' -H "X-CSRF-Token: $CSRF" \
  -d "{\"text\":\"hello\",\"attachment_name\":\"pic.png\",\"attachment_mime\":\"image/png\",\"attachment_data_base64\":\"$(base64 -w0 pic.png)\"}" \
  http://127.0.0.1:8787/api/accounts/$ACCOUNT_ID/chats/$CHAT_ID/send

curl -sS -b cookies.txt http://127.0.0.1:8787/api/viber-local/stats
```

Setup the initial administrator (only when none exists):

```bash
curl -sS -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"strong-password"}' \
  http://127.0.0.1:8787/api/setup
```

The response includes `csrf`. Capture it and the session cookie. Login later:

```bash
# Add "totp":"123456" when MFA is required/enabled.
curl -sS -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"strong-password"}' \
  http://127.0.0.1:8787/api/login
```

Create a client (the `pgw_...` token is returned once):

```bash
curl -sS -b cookies.txt \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $CSRF" \
  -d '{"name":"local-mcp","profile":"PERSONAL_ASSISTANT"}' \
  http://127.0.0.1:8787/api/clients
```

Grant per-chat read-only access:

```bash
curl -sS -b cookies.txt \
  -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $CSRF" \
  -d '{"chat_id":"chat-work","level":"read_only"}' \
  http://127.0.0.1:8787/api/clients/$CLIENT_ID/chat-access
```

Remove chat access:

```bash
curl -sS -b cookies.txt -H "X-CSRF-Token: $CSRF" \
  -X DELETE http://127.0.0.1:8787/api/clients/$CLIENT_ID/chat-access/chat-work
```

Delete the client:

```bash
curl -sS -b cookies.txt -H "X-CSRF-Token: $CSRF" \
  -X DELETE http://127.0.0.1:8787/api/clients/$CLIENT_ID
```

Health check (host check still applies):

```bash
curl -sS http://127.0.0.1:8787/api/health
```

## Admin API vs MCP

- Admin routes manage accounts, clients, tokens, policies, approvals, outbox,
  exports, emergency state, settings, and TOTP. Admin tokens cannot be used for
  MCP.
- MCP exposes only the client tool catalog (read, draft, send, attachments,
  exports, approvals status, introspection/access request). MCP has no admin
  tools.
- Keep both listeners on loopback unless you deliberately configure remote
  access. MCP HTTP remote access is controlled by `mcp.remote_access`; admin
  exposure is controlled by `server.public_admin`, `server.admin_host`, TLS,
  and allowed origins.

See [MCP](mcp.md), [Adapters](adapters.md), and [Policies](policies.md).
