# Security Policy

## Reporting a vulnerability

This project is maintained as a self-hosted repository without a dedicated
security mailbox published yet. **Do not open a public issue for a
vulnerability.**

- If the repository is hosted with private vulnerability reporting or security
  advisories enabled, submit a private report there.
- Otherwise, contact the repository maintainer through the private channel you
  use for the project and include enough detail to reproduce the issue.

Please include: affected version/commit, component (`cmd/gateway`, MCP, API,
adapters, relay, scripts, containers), reproduction steps or proof of concept,
and impact. Avoid attaching real credentials or personal message content.

We aim to acknowledge reports, assess impact, and coordinate a fix and
disclosure. No bug bounty or fixed SLA is promised.

## Supported versions

The current source tree in this repository is the supported version. Older
snapshots are not maintained.

## Implemented security properties

The following properties are implemented in the Go source and should be
preserved by changes:

- **Deny by default.** Unknown operations, disabled policies, unknown
  permissions and disallowed accounts/chats are denied. Cached data is evaluated
  by the same policy engine as live/upstream data.
- **Loopback defaults.** Admin listens on `127.0.0.1:8787`; MCP HTTP binds
  loopback unless `mcp.remote_access` is explicitly enabled (or the bind host is
  changed). `public_admin`/`public_mcp` default to `false`. The compose files
  publish ports on host loopback only.
- **Admin authentication.** Argon2id password hashing (format
  `argon2id$v=19$m=65536,t=1,p=2$...`), session timeout, login rate limiting
  per remote IP (`max_login_attempts` within a 5-minute window), optional TOTP
  (6 digits, 30-second period, +-1 step) with single-use hashed recovery codes.
- **Session & CSRF.** Session cookie is `HttpOnly` and `SameSite=Strict`;
  tokens are stored as SHA-256 hashes; authenticated state-changing requests
  require the `X-CSRF-Token` header. Origin is checked on non-GET requests and
  the Host header is validated against loopback / configured allowed hosts.
  `Secure` cookies are used when TLS is configured on the admin listener.
- **Security headers.** `X-Content-Type-Options: nosniff`, `X-Frame-Options:
  DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, restrictive CSP,
  and HSTS when admin TLS is enabled. API responses use
  `Cache-Control: no-store`. Request bodies are limited (`max_body_bytes`,
  default 4 MiB; MCP HTTP 1 MiB).
- **MCP isolation.** MCP bearer tokens resolve to non-admin clients only;
  administrator credentials/tokens are rejected for MCP. There are no admin
  tools in the MCP catalog.
- **Approvals and outbox.** Outgoing messages are disabled by default
  (`security.outgoing_messages: false`) and allowed outgoing operations become
  `require_approval`. Approvals expire after 15 minutes, are bound to the exact
  payload hash, are single-use, and execution re-evaluates policy immediately
  (a newly applied restriction blocks queued work). Idempotency keys prevent
  duplicate submissions.
- **Secrets handling.** Client bearer tokens (`pgw_...`) are returned once and
  stored as SHA-256 hashes. Sensitive fields are encrypted with AES-256-GCM;
  the master key lives in `data/keys/master.key` with mode `0600` (or via env
  where supported). Relay secrets and stdio token are redacted from config
  output and not serialized in JSON.
- **Emergency controls.** `DisableOutgoing`, `DisableExternal`, and
  `GlobalReadOnly` are enforced by the core policy evaluation.
- **Container hardening.** Non-root UID/GID `10001`, read-only root filesystem
  with small tmpfs, `cap_drop: ALL`, `no-new-privileges`, memory and PID
  limits, `/data` mode `0700`. Runtime images install only CA certificates.
- **Optional AI Assistant is opt-in.** `security.external_processing` must
  stay `false` and is rejected when enabled. The optional `ai` module
  (`modules.ai.enabled`, off by default) is the only component that calls an
  external AI provider, and only when explicitly enabled, switched on at
  runtime and configured with a write-only API key stored encrypted (never
  returned, logged or audited). Redaction and reply guards are local.
  Emergency `DisableExternal` denies the `processing.external` and
  `processing.ai` policy operations.
- **External MCP bridge (optional).** The VPS bridge (`cmd/mcpbridge`) is a
  fixed-upstream reverse proxy in a `scratch` container with a non-root UID,
  read-only rootfs, `cap_drop: ALL`, `no-new-privileges`, memory/CPU/PID
  limits, body and concurrency caps. It stores no request content, headers,
  tokens or client data and exposes only non-sensitive counters. Traffic from
  the bridge to the home gateway goes over WireGuard; TLS terminates at nginx
  on the VPS. The only VPS secret is the stats token (`bridge.env`, mode
  `0600`), which can only `POST /stats`.
- **Public OAuth surface.** Only `mcp` scope is accepted; dynamic client
  registration is capped at 100 clients; expired codes/tokens are cleaned up;
  `/mcp`, `/oauth/*` are rate-limited per client IP with trusted-proxy-aware
  IP extraction; tokens are rejected if they lack the `mcp` scope or have the
  wrong audience.

## Known limitations and accepted risks

These are documented honestly and are not bugs hidden by this policy:

- **Non-atomic file encryption.** The SQLite database file itself is not
  encrypted; sensitive fields are encrypted individually. Anyone with read
  access to `gateway.db` and `keys/master.key` can read plaintext. Use disk
  encryption and restrictive permissions (`0700`/`0600`).
- **Relay and bridge trust.** The gateway can start an outbound relay client
  when `public.enabled` and `relay.enabled` are configured (see
  `docs/relay.md`). The alternative external bridge (`cmd/mcpbridge`,
  `docs/public-access.md`) terminates TLS at the VPS nginx and forwards plain
  HTTP to the home gateway over WireGuard, so the home public listener must be
  reachable only on the WireGuard interface. If the tunnel or VPN is
  compromised, that hop is plain HTTP.
- **Plain HTTP listeners by default.** MCP HTTP is always plain HTTP and binds
  loopback unless explicitly exposed. Admin HTTP is plain unless
  `tls_cert_file`/`tls_key_file` are configured. Do not expose either directly
  to untrusted networks; use a loopback tunnel, VPN, or SSH forwarding.
- **`DisableMCP` is enforced by the HTTP MCP server, stdio MCP server and the
  public MCP/module endpoints.** It is not a network kill switch: stop/mute
  listeners or block ports if you need hard isolation.
- **`require_approval_default` no-op.** The field exists but does not alter
  evaluation; outgoing gating comes from policy decisions and
  `security.outgoing_messages`.
- **Prompt injection.** Messenger content is untrusted. MCP initialize
  instructions warn about this, but the gateway cannot prevent an AI client
  from following malicious instructions embedded in a message. Use read-only
  clients, scoped chats, redaction, and human approval.
- **Messenger platform limits.** Default Telegram uses the Bot API; Viber uses
  the REST Bot API. TDLib is optional and requires a custom build (`-tags
  tdlib`, `libtdjson`). No personal Viber sync exists. Webhook ingestion routes
  are not wired in this build.
- **Untested third-party dependencies / no independent audit.** Review
  dependencies and run your own threat model before exposing real accounts.

## Hardening checklist for operators

1. Keep admin and MCP bound to `127.0.0.1`; reach them via SSH forwarding or a
   VPN. Never set `public_admin: true` without `allowed_origins` and TLS.
2. Use a strong admin password, enable TOTP, then optionally set
   `require_mfa: true`.
3. Keep `security.outgoing_messages: false` until you deliberately trust a
   workflow; review approvals in the UI.
4. Use `READ_ONLY` or narrow policies for AI clients; grant per-chat access
   instead of broad scopes.
5. Enable full-disk encryption for the data volume; back up `data/` with
   `scripts/backup.sh` and protect backups (they contain the master key and
   database).
6. Run containers with the provided non-root, read-only, capability-dropped
   settings; never mount a writable host root. For the external bridge, keep
   the upstream and stats ports bound to the WireGuard/VPN address only.
7. Rotate client tokens (`POST /api/clients/{id}/rotate-token`) and revoke
   clients you no longer use.
8. For public OAuth, protect the domain with a strict reverse proxy (only
   `/mcp`, `/oauth/*`, `/.well-known/oauth-*`), keep body limits at 1 MiB,
   and enable `oauth.require_mfa: true` once TOTP is set up for the admin.
