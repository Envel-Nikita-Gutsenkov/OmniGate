# Security

This file describes the threat model, the security controls actually implemented in this build, and the known limitations. Report vulnerabilities as described in [SECURITY](../SECURITY.md).

Related: [Relay](relay.md), [Operations](operations.md), [Troubleshooting](troubleshooting.md), [Architecture](architecture.md).

## Threat model and trust boundaries

The gateway is designed to run as a single-user or small-team private messaging gateway. Primary trust boundaries:

- **Admin HTTP interface** (default loopback, optional TLS): exposes setup, login, configuration, approvals, exports, and emergency switches. Only the administrator authenticates here.
- **MCP HTTP interface** (default loopback): exposes messaging tools to MCP clients authenticated with per-client bearer tokens. Admin tokens are rejected here and no admin tools are exposed over MCP.
- **Messenger adapters**: the gateway talks to configured messenger HTTP APIs (for example Telegram Bot API, Viber REST, VK API with Bots Long Poll). Message content from those APIs is untrusted input.
- **Relay** (optional, separate process): an opaque TCP tunnel broker outside the gateway's message/data model.
- **Local filesystem**: the data directory holds the SQLite database, the field-encryption master key, and exports. The OS and filesystem permissions are part of the security boundary.

Assumptions: the host and data directory are controlled by the operator; the administrator's credentials and master key are kept secret; the operator protects the host (full-disk encryption recommended, see below).

## Implemented controls

### Policy engine (deny-by-default)

- `internal/policies` evaluates every operation against stored policy. Unknown or missing permissions are denied. Malformed stored policy fails closed (`Enabled: false`).
- Cached and live data use the same policy evaluation.

### Outgoing messages and approvals

- Outgoing operations are `messages.send`, `messages.reply`, `messages.edit_own`, `messages.delete_own`, `messages.forward`, `messages.react`, `messages.pin`, `messages.schedule`, and `attachments.send`.
- `security.outgoing_messages` defaults to `false`. In that state a policy `Allow` on an outgoing operation is converted to `RequireApproval`; policy `Deny` stays denied; emergency switches can also deny.
- Approvals are admin-decided only (MCP clients cannot approve or revoke). `ApprovalTTL` is fixed at 15 minutes.
- Approvals are single-use and bound to the exact payload SHA-256 (`used_at` updated atomically). Statuses are `pending`, `approved`, `rejected`, `expired`, `revoked`.
- When the outbox executes a queued item it re-resolves client enabled/expiry state, re-evaluates policy and emergency switches, requires an approval that is `approved`, unused, unexpired, and payload-hash matching, and consumes the approval atomically before calling the adapter.
- Outbox worker processes queued items (up to 20 per pass, each second). Idempotency is enforced by `UNIQUE(client_id, idempotency_key)`. Uncertain network outcomes are recorded as `unknown` and not auto-retried.
- `security.require_approval_default` exists in config but is currently a no-op in code.

### Authentication and sessions

- Admin setup via `POST /api/setup` works only while no admin row exists. Username 3–64 characters; password minimum 10 characters.
- Passwords use Argon2id: `argon2id$v=19$m=65536,t=1,p=2$...` (64 MiB, t=1, p=2, 16-byte salt, 32-byte key).
- Login limiter is per remote IP (`RemoteAddr`, not `X-Forwarded-For`), default 5 attempts within 5 minutes. It is in-memory and resets on restart. Exceeding it returns HTTP 429.
- Optional TOTP: RFC 6238 SHA-1, 6 digits, 30-second period, ±1 step. The TOTP secret is encrypted at rest. Setup returns the manual secret and an optional PNG QR code (`qr_png`); scanning the QR is optional. Enabling returns 8 single-use recovery codes stored as SHA-256 hashes. Disabling TOTP is refused while `require_mfa: true`. If `require_mfa` is true and no TOTP secret is configured, login always fails with 401.
- Session tokens are random; the database stores only a SHA-256 hash. Cookie `pgw_session` is `HttpOnly`, `SameSite=Strict`, `Path=/`, with MaxAge from the session timeout. `Secure` is set only when an admin TLS cert is configured and `public_tls_host` is non-empty. Logout revokes the session; expired/revoked sessions are rejected.
- CSRF: a random per-session token is stored in the session row and returned in setup/login/me responses. Authenticated non-GET/HEAD/OPTIONS requests must send `X-CSRF-Token`, compared in constant time.

### Request validation and headers

- Host check: allowed when `public_admin` is true, when the host is `localhost`/`127.0.0.1`/`::1`, when it matches `public_tls_host`, or when it matches an allowed origin's host. Otherwise 403 `host not allowed`.
- Origin check on non-GET/HEAD/OPTIONS: empty Origin is allowed; otherwise must be same `http(s)://Host` or an exact configured origin. Otherwise 403 `origin not allowed`. `public_admin: true` requires non-empty `allowed_origins` at validation.
- Security headers include `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, and a restrictive CSP. HSTS is sent when admin TLS is configured. API responses use `Cache-Control: no-store`.
- Body limits: admin JSON bodies use `MaxBytesReader` with `security.max_body_bytes` (default 4 MiB); MCP HTTP bodies 1 MiB; MCP HTTP max header 64 KiB. Admin and MCP servers use configured/default timeouts.

### MCP interface

- The MCP HTTP server binds `127.0.0.1` unless `mcp.remote_access: true`; when true it binds `server.admin_host`. The handler also rejects non-loopback `RemoteAddr` with 403 unless `remote_access` is true.
- Authentication is bearer token only. Client tokens are stored as SHA-256 hashes and shown once (prefix `pgw_`). Admin tokens are rejected for MCP. No admin tools are exposed over MCP.
- HTTP MCP accepts only POST. HTTP MCP is always plain HTTP. `mcp.transport: stdio` is parsed but does not switch the HTTP transport; `-mcp-stdio` runs stdio only and does not start admin/MCP HTTP servers and requires a token via flag, env, or config.

### Storage and secrets

- Client bearer tokens and session tokens are stored hashed (SHA-256).
- `storage.encrypted` defaults to `true`. A random 32-byte master key is written as hex plus newline to `<dataDir>/keys/master.key` (mode `0600`, keys directory `0700`). A 32-byte hex or base64 key is accepted when loading. There is no environment or path override for the master key in this build; `storage.Open` receives an empty key path and uses the fixed location.
- Selected sensitive fields (account configuration, TOTP secret) are encrypted with AES-256-GCM, random nonce, stored as `enc:v1:` plus base64. The SQLite database file itself is **not** whole-file encrypted; message cache, outbox, and other data may be plaintext in the database. Use full-disk encryption and restrictive directory permissions.
- Secret config fields are redacted from API/CLI output (`relay.tunnel_secret`, `relay.pairing_token`, `mcp.stdio_token`).
- Installer scripts write no secrets. `.env.example` contains placeholders. Environment secrets are visible to same-user processes. Backups include the master key, database, and exports and must be protected.

### Telegram Secretary (Business) security

- Access is gated by a whitelist of connection owner `user.id` values
  (`allowed_user_ids`, optionally `allowed_usernames`, default user ID `100000001`), not by chat members or message
  senders. Non-whitelisted updates are counted as dropped with no text/chat/
  owner persisted. Unauthorized owner DMs and inline callbacks are silently
  ignored and recorded only as a throttled, content-free security audit event
  (`admin.telegram_secretary_security_denied`, result `dropped`).
- Unknown business connections are verified via `getBusinessConnection`
  before content is accepted. Channels added by the bot require explicit
  manual or bulk admin approval (`pending` by default) before storage/sending.
- Outgoing calls only work for enabled, approved, `can_reply` connections and
  attach `business_connection_id`; channel posts omit it.
- Bot tokens are stored encrypted in account config or supplied through the
  local `.env` (mode `0600`, untracked), are redacted from config/API/stats,
  and are scrubbed (including URL-escaped forms) from adapter errors.
- The secretary event log is retained for `log_retention_days`; the message
  cache is hard-capped by `cache_limit_mb` with oldest-first eviction; cached incoming images live under `data/media/secretary`, count toward the same limit, are removed when the source message is deleted, and are deleted with the account.

### External and AI processing (opt-in)

- `security.external_processing: true` is rejected at validation/startup (`external processing is not implemented in this build and must remain disabled`); `DisableExternal` denies the `processing.external` and `processing.ai` policy operations.
- The optional AI Assistant module (`modules.ai.enabled`, off by default) is the only component that sends selected conversation context to an external AI provider, and only when explicitly enabled, switched on at runtime and configured with a provider API key. Provider keys and provider-chain entries are stored encrypted and write-only (never returned, logged or audited); dry-run test chat and simulation never send messages and only record `simulate` usage rows.
- Assistant guards are local and deterministic: a pre-model prompt-injection/data-exfiltration/agent-task guard, a pre-send reply verification stage that blocks technical leaks (code, commands, stack traces, logs, internal paths/endpoints, tool/provider/agent names), a link-only noise filter and a two-question cap. The website crawler enforces same-host, depth/page/byte bounds, honors `robots.txt` and dials public addresses only (private networks and credentials are rejected). GitHub/Sentry lookups are read-only and gated per chat/shared group.
- Redaction uses local regex rules only. The relay and companion do not contact external networks. Messenger adapters contact only the configured messenger HTTPS endpoints.

### Container hardening

- Gateway and relay images run as UID/GID 10001.
- Compose services use read-only root filesystem, tmpfs `/tmp`, `cap_drop: ALL`, `no-new-privileges`, and memory/PID limits.
- Gateway image is `debian:bookworm-slim` with CA certificates; relay image is alpine with CA certificates and `netcat-openbsd` (healthcheck).

### Emergency switches

Stored in settings via `GET/PUT /api/emergency`, opaque to clients:

- `GlobalReadOnly`: denies mutation operations (message mutations, chat mutations, account manage/logout/session revoke, contacts, exports create/delete, `admin.*`) in `Authorize`.
- `DisableOutgoing`: denies outgoing operations.
- `DisableExternal`: denies `processing.external` and `processing.ai`.
- `DisableMCP`: blocks MCP JSON-RPC handling and the optional module endpoints (`/browser/mcp`, `/drive/mcp`).
- `DisableExternal` also blocks the optional browser/drive module endpoints.
- The optional AI Assistant module has its own `modules.ai.enabled` master switch, runtime toggle and configured provider key (its routes are admin `/api/ai/*`); `DisableExternal` is enforced at policy evaluation, and module endpoints are blocked by `DisableMCP`/`DisableExternal`.

### Public listener, OAuth 2.1 and optional modules

- The public listener is separate from the admin server and never mounts `/api/*`, admin cookies or the SPA. It requires a matching `Host` header and sends strict security headers (CSP `default-src 'none'`, `frame-ancestors 'none'`, HSTS when TLS is configured or `public.url` is https).
- OAuth: dynamic client registration can be disabled (`oauth.allow_dynamic_registration`). Authorization codes are single-use, short lived, bound to client, redirect URI, resource and PKCE S256. Tokens, codes and client secrets are stored as SHA-256 hashes only. Refresh tokens rotate and reuse of an already-rotated token revokes the whole token family. Every OAuth endpoint is rate limited and bounded in body/parameter size.
- Consent page: no inline scripts or styles; the CSRF token is an HMAC-SHA256 signed, stateless token (15 minutes, key in `data/consent_csrf.key`) bound to the exact OAuth parameters. It is accepted when the HttpOnly `SameSite=Strict` nonce cookie matches or when the submission is demonstrably same-origin (`Origin`/`Referer` or `Sec-Fetch-Site: same-origin`); explicit cross-origin submissions are rejected. Consent requires the administrator password plus TOTP/recovery code when 2FA is enabled, with a dedicated rate limiter.
- Optional modules (`modules.browser.enabled`, `modules.drive.enabled`, both off by default) have a master config switch, a runtime enabled flag and their own bearer credential `pgw_mod_<id>_…` (hash stored, shown once). Module endpoints reject admin `pgw_` tokens.
- Browser module: navigation is limited to http/https; `hosts` with `list_mode` (`allowlist` default, `blacklist` optional) controls reachable hosts; loopback, private, link-local, multicast and unspecified addresses are rejected unless `allow_private_network` is explicitly enabled. All browser traffic (navigations, redirects, subresources) passes through the module's internal proxy, which applies the host policy and resolved-IP checks to every proxied connection and dials the checked addresses. `egress_mode: direct` can bypass the server VPN through a named interface or a host-network HTTP CONNECT sidecar; the bundled `egressproxy` binds only the Docker bridge address, accepts an interface per request, and always blocks private destinations. The launched browser receives a minimal environment (no gateway secrets). Residual risk: keep the host list tight; DNS resolution is performed by the proxy and the same resolved addresses are checked before dialing. See [Browser module](browser.md).
- Drive module: shares are read-only unless `read_only: false`; paths cannot escape the share root, symlinks anywhere in a request path are rejected (`Lstat` per component), dotfiles are hidden and refused, extensions and file/total size quotas are enforced, and writes are atomic in the share root. See [Drive module](drive.md).
- Full details: [Public access](public-access.md), [OAuth](oauth.md), [Browser](browser.md), [Drive](drive.md).

### Relay security properties and limitations

- The relay is an opaque TCP passthrough. It stores no messages or credentials and sees only connection metadata.
- Tunnel TLS 1.3 plus a `PAIR` token (minimum 8 characters — use a long random value; no pair-attempt lockout, hard-coded 10-second handshake deadline). Optional gateway client-certificate SHA-256 pinning. Concurrent pending public connections are capped (512), and queued tunnels are capped by `-max-pending`.
- The client library requires a relay certificate SHA-256 pin. Pinning is exact leaf-certificate matching with no CA chain validation; self-signed certs are the normal case.
- When `public.enabled` and `relay.enabled` are true, the gateway starts the outbound relay client (see [Relay](relay.md) and [Public access](public-access.md)). `compose.relay.yaml` reuses one fingerprint variable name for two distinct pins; on a real deployment run only the relay on the VPS.

## Known limitations

- `security.require_approval_default` is a no-op.
- Admin HTTP is plain unless an admin TLS cert+key is configured; the internal MCP HTTP listener is plain (keep it on loopback). The public listener can terminate TLS itself or sit behind the pinned relay, which forwards TLS end-to-end so the gateway still terminates it.
- SQLite is not whole-file encrypted; only selected fields are encrypted. Losing `keys/master.key` makes encrypted fields unrecoverable.
- Login limiter state is in-memory and not shared or persisted.
- Untrusted message content may contain prompt-injection attempts; MCP `initialize` warns only. Treat tool-visible message content as untrusted.
- Telegram uses Bot API by default; TDLib is optional and requires a build tag and native library. Telegram Secretary mode uses the Business Bot API and needs no TDLib. Viber personal access uses `viber-local` (Linux/X11 desktop automation); the official Viber REST adapter is limited, and `import_only` and webhook routes are not implemented at runtime.
- VK is a community bot using the official API over outbound HTTPS (Bots Long Poll, no webhook ingress, no public endpoint). Its community access token is stored encrypted in the account config and never returned by the API/UI; blank updates keep the stored token, and the token field is cleared after save. It cannot access personal VK accounts and sends text only.
- The MCP tool catalog includes `remove_reaction`, which the outbox does not support.
- No independent audit log subsystem beyond the existing audit storage.

## Reporting security issues

Follow [SECURITY](../SECURITY.md): do not open a public issue. Use private vulnerability reporting/advisories if enabled on the hosting platform, or a private maintainer channel. Include the version/commit, affected component, reproduction or proof of concept, and impact. Do not include real credentials or real message content. There is no bounty or fixed response SLA. Current version is `1.0.0`.
