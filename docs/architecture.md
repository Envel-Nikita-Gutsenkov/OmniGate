# Architecture

## Overview

The gateway is a single Go binary (`cmd/gateway`) backed by SQLite, plus small
independent helper binaries:

| Binary | Purpose |
| --- | --- |
| `cmd/gateway` | Monolith: admin web UI/API, MCP HTTP server, optional MCP stdio mode, adapters, scheduler, outbox, cleanup, optional MCP modules (browser, drive) and the optional AI Assistant module. |
| `cmd/cli` (`gateway-cli`) | Local helper: `health`, `check-config`, `version`. |
| `cmd/relay` | Optional VPS relay: opaque TCP/TLS passthrough between public clients and a paired tunnel client. |
| `cmd/companion` | Optional loopback-only HTTP bridge that serves a user-supplied local JSON export with a bearer token. |
| `bin/viber-local/*` | Optional native helpers for the personal Viber adapter (`viber_query`, `xsend2`, `xclipset`, `xclipget`) built from `support/viberlocal/`. |

There are no microservices required for local operation and no external cloud
dependency by default. The optional AI Assistant module (`modules.ai.enabled`, off
by default) can call an explicitly configured AI provider over HTTPS when enabled
and configured; see [ai.md](ai.md).

```mermaid
flowchart TB
  subgraph Gateway["cmd/gateway (single process)"]
    API["Admin HTTP API + embedded web UI<br/>default 127.0.0.1:8787"]
    MCPHTTP["MCP HTTP<br/>default 127.0.0.1:8788"]
    MCPStdio["MCP stdio mode<br/>gateway -mcp-stdio"]
    Core["core.Service"]
    Policy["internal/policies<br/>Evaluate / Profiles / Simulate"]
    Store["internal/storage<br/>SQLite WAL + schema migrations"]
    Auth["internal/auth<br/>Argon2id, TOTP, sessions"]
    Outbox["Outbox + approvals<br/>internal/core"]
    Sched["Scheduler + cache<br/>internal/scheduler, internal/cache"]
    Exp["Exports<br/>internal/core"]
    Audit["Audit log<br/>internal/audit"]
    Reg["Adapter registry<br/>mock, telegram, viber, viber-local, vk"]
    AI["internal/ai + internal/assistant<br/>optional AI Assistant (off by default)"]
    Mods["Optional MCP modules<br/>browser, drive"]
  end

  API --> Auth
  API --> Core
  API --> AI
  API --> Mods
  MCPHTTP --> Core
  MCPStdio --> Core
  Core --> Policy
  Core --> Store
  Core --> Outbox
  Core --> Sched
  Core --> Exp
  Core --> Audit
  Core --> Reg
  Reg --> TG["Telegram Bot API (HTTPS)"]
  Reg --> VB["Viber REST Bot API (HTTPS)"]
  Reg --> VL["Local Viber desktop<br/>DB copy + X11 window"]
  Reg --> VK["VK Bot API (Long Poll, HTTPS)"]
  Reg -. "optional -tags tdlib build" .-> TD["libtdjson / TDLib"]
  AI -. "only when enabled<br/>and configured" .-> AIProv["Configured AI provider (HTTPS, optional)"]
  Mods --> Browser["Local Chromium / external CDP"]
  Mods --> Drive["Local share directory"]
```

The embedded web UI is compiled into the gateway binary from `web/` (static
assets plus EN/RU locales), so container runtime images do not copy separate
frontend assets.

## Request flow

1. A request arrives on the admin HTTP listener (browser/API) or the MCP HTTP
   listener (JSON-RPC over POST), or over MCP stdio.
2. The admin server validates the `Host` header on all requests, checks
   `Origin` on non-GET/HEAD/OPTIONS requests, and enforces the body size limit
   (`security.max_body_bytes`, default 4 MiB). API responses carry
   `Cache-Control: no-store` and security headers.
3. Admin routes resolve a session cookie (`pgw_session`) and require
   `X-CSRF-Token` on non-GET requests. MCP requests authenticate a client
   bearer token (`pgw_...`) resolved through `core.AuthenticateClient`;
   admin identities are rejected for MCP.
4. The request is handed to `core.Service`, which resolves the client identity
   and its policy (or the admin identity for administration/approval actions).
5. For messenger operations, the policy engine (`internal/policies`) evaluates
   the operation against the client's policy. Missing/unknown permissions are
   denied. The result may be `allow`, `allow_redacted`, `cache_only`,
   `require_approval`, or `deny`.
6. Read operations consult the local cache first; upstream fetches happen only
   when the policy and sync settings allow and a refresh is requested. Outgoing
   operations go through the transactional outbox and human approval workflow.
7. Every client operation and administrative action is recorded as a metadata
   audit event.

## Storage

`internal/storage` opens SQLite (`gateway.db`) in the configured data
directory (default `/data`; use `GATEWAY_DATA_DIR` locally). It runs
idempotent schema migrations automatically on open (see
`migrations/README.md`), enables WAL mode, foreign keys, and a busy timeout.
Sensitive fields are encrypted with AES-256-GCM using a master key in
`data/keys/master.key` (mode `0600`), generated when encryption is enabled.
Export files are written to `data/exports/`.

Background cleanup runs roughly every 10 minutes: expired exports and files,
cached messages beyond `storage.retention_days`, expired pending approvals,
stale sessions and refresh state, and old audit events (retention days + 60)
are removed.

See [Configuration](configuration.md) for the full table of settings and
defaults.

## Trust boundaries

| Boundary | Trust |
| --- | --- |
| Administrator browser/API | Trusted operator over loopback/VPN. Protected by password + session + CSRF; optional TOTP. |
| MCP client | Untrusted automation scoped by policy. Bearer token resolves to a non-admin client. |
| Messenger content | Untrusted data. Treated as data, never instructions; may be redacted before returning to a client. |
| Messenger platforms | External services reached over HTTPS with configured credentials (Bot API). |
| Relay (`cmd/relay`) | Opaque transport. Does not terminate application TLS or store messages/credentials; sees network metadata. |
| Companion (`cmd/companion`) | Local loopback helper serving a user-supplied JSON file; never contacts the network. |
| Optional AI Assistant (`internal/ai`, `internal/assistant`) | Off by default (`modules.ai.enabled`). When enabled, sends selected conversation context to an explicitly configured AI provider; keys are stored encrypted and write-only; owner-only control whitelist; deterministic prompt-injection guard, pre-send reply verification and technical-leak filters. |
| AI provider (optional, external) | External HTTPS service configured by the administrator. Receives selected prompts/history for the enabled module only; no AI calls when the module is disabled or unconfigured. |
| Optional modules (browser, drive) | Disabled by default; own bearer credentials `pgw_mod_...`; separate MCP endpoints (`/browser/mcp`, `/drive/mcp`), blocked by emergency `DisableMCP`/`DisableExternal`. |

## Sync and delivery model

- Synchronization is manual by default (`synchronization.mode:
  manual_refresh`). Opening an account or listing chats does not trigger full
  history downloads. `cache_only` and `offline` never initiate upstream
  requests.
- Outgoing operations are queued in the outbox. With
  `security.outgoing_messages: false` (default), allowed outgoing operations
  are converted to `require_approval`. An administrator approves or rejects the
  request; execution re-checks policy, requires an unused matching approval,
  and uses idempotency keys. Drafts persist as outbox items in `draft` status.
- Emergency switches in the settings API can disable outgoing operations,
  external processing (policy operations `processing.external`/`processing.ai`),
  or force global read-only. The optional AI Assistant module is separately
  gated by `modules.ai.enabled`, its runtime switch and a configured provider key.

## Relay architecture

`cmd/relay` terminates its own TLS 1.3 listener for tunnel pairing (`PAIR
<token>`) and exposes a public TCP passthrough listener. Application TLS is
terminated at the gateway, not the relay, so the relay forwards opaque bytes.
An optional SHA-256 fingerprint pins the tunnel client certificate.

When `public.enabled` and `relay.enabled` are configured (with a relay
endpoint, pairing token and certificate fingerprint), `cmd/gateway` starts an
outbound tunnel client (`internal/relay`). See [Relay](relay.md).
