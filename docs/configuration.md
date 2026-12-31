# Configuration

The gateway is configured by YAML (defaults in `configs/default.yaml`, which
mirrors `config.Default()` in `internal/config/config.go`) plus a fixed set of
environment overrides. Defaults are safe for local, loopback-only use.

Related docs: [Installation](installation.md) · [Policies](policies.md) ·
[MCP](mcp.md) · [API](api.md) · [Security](security.md) ·
[Operations](operations.md) · [Relay](relay.md) · [Adapters](adapters.md) ·
[Troubleshooting](troubleshooting.md) · [Architecture](architecture.md).

## Loading, precedence, and validation

`config.Load(path)` applies these steps in order:

1. Start from `config.Default()`.
2. If `path` is non-empty, read the file and overlay it onto the defaults with
   `yaml.Unmarshal`. **A missing file (including a typo in an explicit path) is
   silently ignored and defaults remain in effect.** Other read errors and
   malformed YAML fail loading.
3. Apply environment overrides from `applyEnv()` (see below). Environment
   values win over YAML.
4. Call `Validate()`. Invalid values reject the config. A few safe zero values
   are silently repaired in place (listed below).
5. Return the validated config.

An empty config path skips YAML and starts from defaults plus environment.
Because of the missing-file rule, always validate the intended path explicitly
(see next section) or watch for the startup log line.

### Validation and inspection commands

```sh
# Validate and print a one-line summary; exits non-zero on load/validation error.
./bin/gateway -check-config -config configs/default.yaml
# configuration OK (mode=local admin=127.0.0.1:8787 mcp_port=8788 sync=manual_refresh)

# Validate and print the full redacted configuration as JSON.
./bin/gateway-cli check-config -config configs/default.yaml

# Health check of a running gateway.
./bin/gateway-cli health -url http://127.0.0.1:8787
```

`gateway -config` defaults to `GATEWAY_CONFIG` if set, otherwise
`configs/default.yaml`. `gateway-cli check-config` defaults to `GATEWAY_CONFIG`
if set; if that is empty, it validates defaults plus environment only. Both
commands go through `config.Load()`, so validation is identical to startup.

`Config.Redacted()` blanks `relay.tunnel_secret`, `relay.pairing_token`, and
`mcp.stdio_token`. Those fields also carry `json:"-"`, so they are omitted from
JSON output even when not explicitly redacted.

### Validation constraints and normalizations

Rejected by `Validate()`:

- `server.mode` must be `local`, `private_network`, or `relay`.
- `server.admin_port` and `server.mcp_port` must be `1..65535`.
- `server.public_admin: true` requires non-empty `server.allowed_origins`.
- `synchronization.mode` must be `cache_only`, `cache_first`,
  `manual_refresh`, `live`, or `offline`.
- `synchronization.initial_chat_limit` and `initial_message_limit` must be
  `1..100`; `max_messages_per_request` must be `1..500`.
- `scheduler.history_concurrency` must be `1..8`.
- `storage.data_dir` must be non-empty.
- `security.external_processing: true` is rejected: external processing is not
  implemented in this build and must remain disabled.
- `public.trusted_proxies` rejects malformed IP/CIDR entries, empty entries,
  catch-all prefixes (`0.0.0.0/0`, `::/0`), and more than 64 entries.
- `public.enabled: true` requires a valid `host:port` `public.listen_addr`; TLS
  cert and key must be set together or both empty. `public.url` (when set) must
  be an `https` origin with no path, query, or fragment.
- `oauth.enabled: true` requires `public.enabled: true` and a non-empty
  `public.url`; OAuth token lifetimes are capped (access ≤ 1440 minutes,
  refresh ≤ 365 days, code ≤ 15 minutes).

Repaired automatically during validation instead of failing:

- `security.session_timeout_minutes < 1` becomes `15`.
- `security.max_body_bytes <= 0` becomes `4194304` (4 MiB).
- `server.read_timeout_seconds <= 0` becomes `15`.
- `server.write_timeout_seconds <= 0` becomes `60`.
- OAuth lifetimes `<= 0` normalize to defaults: access `60` minutes, refresh
  `30` days, code `5` minutes.
- `public.url` is trimmed and trailing `/` is removed.

`Config.AbsPath(p)` resolves relative paths under `storage.data_dir`.

## Environment variables

`applyEnv()` reads exactly these variables and ignores unset or empty values:

| Variable | Overrides | Parsing |
| --- | --- | --- |
| `GATEWAY_DATA_DIR` | `storage.data_dir` | string |
| `GATEWAY_ADMIN_HOST` | `server.admin_host` | string |
| `GATEWAY_ADMIN_PORT` | `server.admin_port` | integer via `Atoi`; invalid values are silently ignored |
| `GATEWAY_MCP_PORT` | `server.mcp_port` | integer via `Atoi`; invalid values are silently ignored |
| `GATEWAY_PUBLIC_ADMIN` | `server.public_admin` | boolean (see below) |
| `GATEWAY_PUBLIC_MCP` | `server.public_mcp` | boolean |
| `GATEWAY_VK_ENABLED` | `integrations.vk.enabled` | boolean |
| `GATEWAY_TELEGRAM_ENABLED` | `integrations.telegram.enabled` | boolean |
| `GATEWAY_TELEGRAM_BOT_TOKEN` | `integrations.telegram.secretary.bot_token` | string (never logged or returned) |
| `GATEWAY_TELEGRAM_SECRETARY_ENABLED` | `integrations.telegram.secretary.enabled` | boolean |
| `GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USER_IDS` | `integrations.telegram.secretary.allowed_user_ids` | comma-separated positive integer user IDs |
| `GATEWAY_TELEGRAM_SECRETARY_ALLOWED_USERNAMES` | `integrations.telegram.secretary.allowed_usernames` | comma-separated Telegram usernames without `@` (5–32 chars, case-insensitive) |
| `GATEWAY_TELEGRAM_SECRETARY_POLL_TIMEOUT_SECONDS` | `integrations.telegram.secretary.poll_timeout_seconds` | 1–60 |
| `GATEWAY_TELEGRAM_SECRETARY_LOG_RETENTION_DAYS` | `integrations.telegram.secretary.log_retention_days` | 1–365 |
| `GATEWAY_TELEGRAM_SECRETARY_CACHE_LIMIT_MB` | `integrations.telegram.secretary.cache_limit_mb` | 1–4096 |
| `GATEWAY_RELAY_ENABLED` | `relay.enabled` | boolean |
| `GATEWAY_RELAY_ENDPOINT` | `relay.endpoint` | string |
| `GATEWAY_RELAY_DOMAIN` | `relay.domain` | string |
| `GATEWAY_RELAY_TUNNEL_SECRET` | `relay.tunnel_secret` | string |
| `GATEWAY_RELAY_PAIRING_TOKEN` | `relay.pairing_token` | string |
| `GATEWAY_RELAY_FINGERPRINT` | `relay.cert_fingerprint` | string |
| `GATEWAY_TLS_CERT` | `server.tls_cert_file` | string |
| `GATEWAY_TLS_KEY` | `server.tls_key_file` | string |
| `GATEWAY_MCP_STDIO_TOKEN` | `mcp.stdio_token` | string |
| `GATEWAY_PUBLIC_ENABLED` | `public.enabled` | boolean |
| `GATEWAY_PUBLIC_LISTEN_ADDR` | `public.listen_addr` | string |
| `GATEWAY_PUBLIC_URL` | `public.url` | string |
| `GATEWAY_PUBLIC_HOST` | `public.host` | string |
| `GATEWAY_PUBLIC_TLS_CERT` | `public.tls_cert_file` | string |
| `GATEWAY_PUBLIC_TLS_KEY` | `public.tls_key_file` | string |
| `GATEWAY_PUBLIC_TRUSTED_PROXIES` | `public.trusted_proxies` | comma/semicolon/whitespace-separated IPs/CIDRs |
| `GATEWAY_OAUTH_ENABLED` | `oauth.enabled` | boolean |
| `GATEWAY_OAUTH_ALLOW_DYNAMIC_REGISTRATION` | `oauth.allow_dynamic_registration` | boolean |
| `GATEWAY_OAUTH_REQUIRE_MFA` | `oauth.require_mfa` | boolean |
| `GATEWAY_OAUTH_ACCESS_TOKEN_MINUTES` | `oauth.access_token_minutes` | integer via `Atoi`; invalid values ignored |
| `GATEWAY_OAUTH_REFRESH_TOKEN_DAYS` | `oauth.refresh_token_days` | integer via `Atoi`; invalid values ignored |
| `GATEWAY_OAUTH_CODE_MINUTES` | `oauth.code_minutes` | integer via `Atoi`; invalid values ignored |
| `GATEWAY_MODULE_BROWSER_ENABLED` | `modules.browser.enabled` | boolean |
| `GATEWAY_MODULE_DRIVE_ENABLED` | `modules.drive.enabled` | boolean |
| `GATEWAY_MODULE_AI_ENABLED` | `modules.ai.enabled` | boolean |
| `SENTRY_AUTH_TOKEN` / `GATEWAY_SENTRY_AUTH_TOKEN` | `sentry.auth_token` | secret, blanked/omitted; read-only Sentry API token |
| `SENTRY_DSN` / `GATEWAY_SENTRY_DSN` | `sentry.dsn` | secret, blanked/omitted |
| `SENTRY_ORG` / `GATEWAY_SENTRY_ORG` | `sentry.org` | Sentry organization slug |
| `SENTRY_ORG_ID` / `GATEWAY_SENTRY_ORG_ID` | `sentry.org_id` | Sentry organization id |
| `SENTRY_PROJECT` / `GATEWAY_SENTRY_PROJECT` | `sentry.project` | Sentry project slug |
| `SENTRY_PROJECT_ID` / `GATEWAY_SENTRY_PROJECT_ID` | `sentry.project_id` | Sentry project id |
| `SENTRY_REGION` / `GATEWAY_SENTRY_REGION` | `sentry.region` | Sentry region (`de`, `us`) |
| `SENTRY_API_URL` / `GATEWAY_SENTRY_API_URL` | `sentry.api_url` | https Sentry API base ending in `/api/0/` |
| `FORTENLOG_TOKEN` / `GATEWAY_FORTENLOG_TOKEN` | `fortenlog.token` | secret, blanked/omitted; read-only `flpat_` FortenLog token |
| `FORTENLOG_BASE_URL` / `GATEWAY_FORTENLOG_BASE_URL` | `fortenlog.base_url` | https FortenLog API base (e.g. `https://host/v1`) |
| `FORTENLOG_PROJECT_ID` / `GATEWAY_FORTENLOG_PROJECT_ID` | `fortenlog.project_id` | optional default FortenLog project id |
| `FORTENLOG_TIMEOUT_SECONDS` / `GATEWAY_FORTENLOG_TIMEOUT_SECONDS` | `fortenlog.timeout_seconds` | request timeout, 1-60 (default 12) |
| `FORTENLOG_UI_URL` / `GATEWAY_FORTENLOG_UI_URL` | `fortenlog.ui_url` | https FortenLog UI origin for relative link templates |
| `FORTENLOG_PROJECT_URL_TEMPLATE` / `GATEWAY_FORTENLOG_PROJECT_URL_TEMPLATE` | `fortenlog.project_url_template` | configurable link template (`{project_id}`) |
| `FORTENLOG_ISSUE_URL_TEMPLATE` / `GATEWAY_FORTENLOG_ISSUE_URL_TEMPLATE` | `fortenlog.issue_url_template` | configurable link template (`{project_id}`, `{issue_id}`) |
| `FORTENLOG_EVENT_URL_TEMPLATE` / `GATEWAY_FORTENLOG_EVENT_URL_TEMPLATE` | `fortenlog.event_url_template` | configurable link template (`{project_id}`, `{issue_id}`, `{event_id}`) |
| `GATEWAY_DIAG_ENABLED` | `diagnostics.enabled` | Enable the compact rotating diagnostics log (default true) |
| `GATEWAY_DIAG_LOG_PATH` | `diagnostics.log_path` | Log path; empty means `<storage.data_dir>/diagnostics.log` |
| `GATEWAY_DIAG_MAX_BYTES` | `diagnostics.max_bytes` | Max bytes per diagnostics file (default 262144) |
| `GATEWAY_DIAG_MAX_FILES` | `diagnostics.max_files` | Backups kept beside the active file (default 3) |
| `GATEWAY_DIAG_WINDOW_SECONDS` | `diagnostics.window_seconds` | Aggregation window per repeated message (default 600) |
| `GATEWAY_DIAG_FLUSH_SECONDS` | `diagnostics.flush_seconds` | Idle flush interval; a burst is written once after it stops or the window ends (default 30) |

Boolean parsing is strict: only `1`, `true`, `yes`, and `on` (trimmed,
case-insensitive) are true; any other value, including `0`, `false`, `no`, and
`off`, is false. There are no environment overrides for other sections or
fields.

Binary-specific variables:

| Variable | Used by | Behavior |
| --- | --- | --- |
| `GATEWAY_CONFIG` | `gateway`, `gateway-cli` | Default value for `-config` on `gateway` (fallback `configs/default.yaml`) and `check-config` on `gateway-cli` (fallback empty = defaults). |
| `GATEWAY_COMPANION_TOKEN` | `companion` | Default for `-token`. If still empty, the companion generates a random 24-byte hex token and prints it to stderr. Tokens shorter than 16 characters are rejected. The companion only listens on loopback addresses. |
| `GATEWAY_MCP_STDIO_TOKEN` | `gateway -mcp-stdio` | Also used as a stdio token fallback (and applied to config by `applyEnv`). |
| `GATEWAY_BRIDGE_STATS_TOKEN` | `gateway` | When non-empty, starts the bridge-stats receiver; use at least 32 random characters. Not read by `applyEnv`; read by `cmd/gateway`. |
| `GATEWAY_BRIDGE_STATS_LISTEN_ADDR` | `gateway` | Bind address for the bridge-stats receiver; default `127.0.0.1:8793`. Not read by `applyEnv`. |

`.env.example` documents this variable set with placeholder values and
comments. `cmd/gateway` loads a local `.env` file (working directory) before
flag parsing without overwriting already-set environment variables; other
binaries do not load it automatically.

For `gateway -mcp-stdio`, token resolution is: `-mcp-token` flag, then
`GATEWAY_MCP_STDIO_TOKEN`, then `mcp.stdio_token` from YAML. The token must be
a valid, enabled, non-expired **client** bearer token; administrator tokens are
rejected for MCP. `-mcp-stdio` serves JSON-RPC on stdin/stdout and does not
start the admin or MCP HTTP listeners.

## Example configuration

Omitted keys keep their defaults from `configs/default.yaml`. Environment
variables are applied after this file.

```yaml
server:
  mode: local
  admin_host: 127.0.0.1
  admin_port: 8787
  mcp_port: 8788
  public_admin: false
  public_mcp: false
  allowed_origins: []
  tls_cert_file: ""
  tls_key_file: ""

security:
  require_mfa: false
  session_timeout_minutes: 15
  external_processing: false
  outgoing_messages: false
  max_login_attempts: 5
  max_body_bytes: 4194304

synchronization:
  mode: manual_refresh
  initial_chat_limit: 20
  initial_message_limit: 20
  max_messages_per_request: 50

storage:
  data_dir: ./data
  encrypted: true
  attachment_limit_mb: 512
  export_retention_hours: 24
  retention_days: 30
  max_export_mb: 256

mcp:
  enabled: true
  remote_access: false

public:
  enabled: false
  listen_addr: 127.0.0.1:8789
  url: ""
  host: ""
  tls_cert_file: ""
  tls_key_file: ""
  trusted_proxies:
    - 127.0.0.0/8
    - ::1/128

oauth:
  enabled: false
  access_token_minutes: 60
  refresh_token_days: 30
  code_minutes: 5
  allow_dynamic_registration: true
  require_mfa: false

modules:
  browser:
    enabled: false
  drive:
    enabled: false
  ai:
    enabled: false

integrations:
  telegram:
    enabled: true
  viber:
    enabled: true
  vk:
    enabled: true
```

## `server`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `mode` | `local` | Validated as `local`, `private_network`, or `relay`. Logged and shown in `-check-config`; it does not change listener behavior. |
| `admin_host` | `127.0.0.1` | Bind address for the admin HTTP(S) listener. Also used as the MCP HTTP bind address when `mcp.remote_access: true`. |
| `admin_port` | `8787` | Admin HTTP(S) listen port; validated `1..65535`. |
| `public_tls_host` | `127.0.0.1` | Host allowed by the admin API host check. Also required (non-empty) together with a TLS cert for the session cookie `Secure` flag. It does not create a listener. |
| `public_tls_port` | `8443` | Parsed and displayed only; **not bound or listened on** in this build. |
| `mcp_port` | `8788` | MCP HTTP listen port when `mcp.enabled: true`; validated `1..65535`. |
| `public_admin` | `false` | When true, skips the loopback/public host allow-list check in the admin API. Validation then requires non-empty `allowed_origins`. Origin checking on state-changing requests still applies. |
| `public_mcp` | `false` | Parsed only; no runtime effect found. MCP exposure is controlled by `mcp.remote_access`. |
| `tls_cert_file` | `""` | With `tls_key_file`, enables TLS (`ListenAndServeTLS`) on the **admin listener only** and adds HSTS when the cert path is non-empty. A cert alone does not enable TLS but still causes the HSTS header to be sent. |
| `tls_key_file` | `""` | Key for the admin listener TLS; TLS is enabled only when both cert and key are non-empty. |
| `allowed_origins` | `[]` | Allowed HTTP origins and matching hosts for admin API host/origin checks; must be non-empty when `public_admin: true`. |
| `read_timeout_seconds` | `15` | Admin server read-header and read timeout; values `<= 0` normalize to `15`. MCP HTTP uses fixed read timeouts. |
| `write_timeout_seconds` | `60` | Admin and MCP HTTP write timeout; values `<= 0` normalize to `60`. |

### TLS and listeners

- The admin listener serves HTTP, or HTTPS when both `server.tls_cert_file`
  and `server.tls_key_file` are set.
- The MCP HTTP listener is always plain HTTP. It binds `127.0.0.1` by default.
  With `mcp.remote_access: true`, it binds `server.admin_host` and accepts
  non-loopback peer addresses (bearer auth is still required). Do not expose
  plain HTTP MCP directly to untrusted networks.
- `server.public_tls_port` is not bound, and there is no separate public TLS
  listener. Terminate TLS in front of the gateway if you need it for MCP or
  other traffic.
- `server.mode` is informational in this build; listeners are controlled by
  the settings above.

## `security`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `default_policy` | `deny` | Parsed only. Deny-by-default comes from the policy engine (missing/unknown permission is denied), not from this field. |
| `require_mfa` | `false` | When true, login requires TOTP; a login attempt with MFA required and no TOTP configured fails. |
| `session_timeout_minutes` | `15` | Admin web session lifetime and cookie `MaxAge`; `< 1` normalizes to `15`. |
| `external_processing` | `false` | Must remain `false`; `Validate()` rejects `true`. |
| `outgoing_messages` | `false` | When false, `core.Service.Authorize` escalates an otherwise-allowed outgoing operation to `require_approval` (not `deny`). See [Policies](policies.md). |
| `require_approval_default` | `true` | Parsed; does not change policy evaluation in current code. Approval requirements come from policy decisions and `outgoing_messages: false`. |
| `max_login_attempts` | `5` | Failed-login limiter threshold (5-minute limiter window). |
| `max_body_bytes` | `4194304` | Admin API request body byte limit; values `<= 0` normalize to 4 MiB. |

## `synchronization`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `mode` | `manual_refresh` | Global cache mode (`cache_only`, `cache_first`, `manual_refresh`, `live`, `offline`). Combined with the client policy `cache_mode` by choosing the more restrictive mode; `cache_only` and `offline` prevent upstream fetches. |
| `initial_chat_limit` | `20` | Default chat page size (`1..100`); also used as the default MCP chat list limit. |
| `initial_message_limit` | `20` | Default message page size when a request does not specify a limit (`1..100`). |
| `max_messages_per_request` | `50` | Maximum message page/request size (`1..500`); combined with policy `limits.messages_per_request` (the stricter applies). |
| `historical_backfill` | `false` | Parsed only; no background backfill is started. |
| `automatic_media_download` | `false` | Parsed only; no runtime effect found. |
| `automatic_read_receipts` | `false` | Parsed only; no runtime effect found. |
| `automatic_contact_sync` | `false` | Parsed only; no runtime effect found. |

Upstream fetches happen only on explicit refresh where permitted by the
effective cache mode and policy. Lazy cache-first fetching for missing message
pages is bounded by the limits above.

## `scheduler`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `history_concurrency` | `1` | Per-account concurrency semaphore size (`1..8`). |
| `refresh_interval_seconds` | `60` | Minimum interval between manual refreshes for the same account/scope. |
| `persist_cooldowns` | `true` | Persists messenger cooldowns in SQLite; when false, cooldown recording/lookup is disabled. |
| `download_concurrency` | `1` | Parsed only; no runtime effect found. |
| `requests_per_minute` | `120` | Default local rate-limit window when a caller passes no explicit per-minute limit (`<= 0` disables the fallback). |
| `account_ops_per_minute` | `60` | Per-account upstream operation rate limit; values `<= 0` disable this check. |
| `max_queue_size` | `256` | Parsed only; no runtime effect found. |
| `request_timeout_seconds` | `30` | Parsed only; no runtime effect found. |

## `storage`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `data_dir` | `/data` | Required non-empty. Holds `gateway.db` (SQLite), `keys/master.key`, exports, and other runtime files; created with mode `0700`. Relative paths resolve under this directory. |
| `encrypted` | `true` | When true, opens/creates `keys/master.key` (32-byte key stored as hex, mode `0600`) and uses AES-256-GCM for sensitive fields. The SQLite file itself is not fully encrypted; use full-disk encryption. When false, the master key/AES-GCM layer is disabled. |
| `cache_limit_mb` | `1024` | Parsed only; no runtime effect found. |
| `attachment_limit_mb` | `512` | Attachment byte cap used for outgoing attachments, downloads (combined with policy `maximum_attachment_mb`), export media, and MCP attachment handling. |
| `export_retention_hours` | `24` | Export expiry (`created_at + hours`); the maintenance loop deletes expired export rows and files. |
| `retention_days` | `30` | Retention for cached messages; audit rows are kept for `retention_days + 60` days; refresh state older than `retention_days + 1` days is cleaned. When `0`, message and audit retention deletion is skipped, while the refresh-state cleanup still runs. |
| `max_export_mb` | `256` | Maximum export file size; combined with policy `limits.maximum_export_mb` (the stricter positive limit applies). |

The outbox worker runs every second and the maintenance/cleanup loop runs
shortly after startup and then every 10 minutes. See [Operations](operations.md)
for backup and cleanup guidance.

## `relay`

Relay settings are parsed, redacted, and used by `cmd/gateway`: when
`public.enabled` and `relay.enabled` are true, the gateway opens the outbound
tunnel client to the VPS relay. See [Relay](relay.md) and
[Public access](public-access.md).

| Key | Default | Notes |
| --- | --- | --- |
| `enabled` | `false` | Starts the outbound tunnel client when `public.enabled` is also true. Env: `GATEWAY_RELAY_ENABLED`. |
| `endpoint` | `""` | Env: `GATEWAY_RELAY_ENDPOINT`. |
| `domain` | `""` | Env: `GATEWAY_RELAY_DOMAIN`. |
| `tunnel_secret` | `""` | Secret; blanked by `Redacted()` and omitted from JSON. Env: `GATEWAY_RELAY_TUNNEL_SECRET`. |
| `pairing_token` | `""` | Secret; blanked/omitted. Env: `GATEWAY_RELAY_PAIRING_TOKEN`. |
| `cert_fingerprint` | `""` | Required pin (SHA-256 hex) of the relay certificate when relay is enabled. Env: `GATEWAY_RELAY_FINGERPRINT`. |
| `listen_addr` | `""` | Parsed only in gateway config. |
| `public_addr` | `""` | Parsed only in gateway config. |
| `data_dir` | `""` | Parsed only in gateway config. |

## `mcp`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `enabled` | `true` | Starts the HTTP MCP server on `server.mcp_port` when running `cmd/gateway` normally. `-mcp-stdio` serves stdio instead and starts no HTTP listeners. |
| `transport` | `stdio` | Parsed only; the runtime transport is selected by `-mcp-stdio` versus the default HTTP server, not by this field. |
| `remote_access` | `false` | When false, HTTP MCP binds `127.0.0.1` and rejects non-loopback `RemoteAddr`. When true, binds `server.admin_host` and allows non-loopback peers (still bearer-token authenticated, plain HTTP). |
| `stdio_token` | `""` | Fallback client bearer token for `gateway -mcp-stdio` when `-mcp-token` and `GATEWAY_MCP_STDIO_TOKEN` are empty. Secret; blanked/omitted. |

MCP HTTP accepts JSON-RPC POSTs with `Authorization: Bearer pgw_...`. Admin
tokens are rejected for MCP. See [MCP](mcp.md).

## `public`

The public listener exposes only OAuth metadata, OAuth endpoints, and optional
module MCP endpoints (`/mcp`, `/browser/mcp`, `/drive/mcp`, `/oauth/*`,
`/.well-known/oauth-*`). The admin UI and admin API are never mounted on it.
See [Public access](public-access.md).

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `enabled` | `false` | Starts the separate public HTTP listener on `listen_addr`. Also required for `oauth.enabled` and for the relay tunnel. Env: `GATEWAY_PUBLIC_ENABLED`. |
| `listen_addr` | `127.0.0.1:8789` | Public listener bind address (`host:port`). Env: `GATEWAY_PUBLIC_LISTEN_ADDR`. |
| `url` | `""` | Public HTTPS origin used in OAuth metadata and host checks, e.g. `https://mcp.example.com` (no path/query/fragment). Env: `GATEWAY_PUBLIC_URL`. |
| `host` | `""` | Optional allowed `Host` header; defaults to the host from `url`. Env: `GATEWAY_PUBLIC_HOST`. |
| `tls_cert_file` | `""` | Optional TLS certificate for the public listener; must be paired with `tls_key_file`. Env: `GATEWAY_PUBLIC_TLS_CERT`. |
| `tls_key_file` | `""` | Optional TLS key for the public listener; must be paired with `tls_cert_file`. Env: `GATEWAY_PUBLIC_TLS_KEY`. |
| `trusted_proxies` | `[127.0.0.0/8, ::1/128]` | IPs/CIDRs of reverse proxies allowed to supply `X-Real-IP` / `X-Forwarded-For` for rate limiting and audit attribution. Forwarding headers from any other peer are ignored. Catch-all prefixes are rejected. Env: `GATEWAY_PUBLIC_TRUSTED_PROXIES`. |

## `oauth`

OAuth 2.1 authorization server for remote MCP clients (including adapters that
require dynamic client registration). See [OAuth 2.1](oauth.md).

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `enabled` | `false` | Enables OAuth discovery/authorization/token endpoints on the public listener. Requires `public.enabled` and `public.url`. Env: `GATEWAY_OAUTH_ENABLED`. |
| `allow_dynamic_registration` | `true` | Allows `POST /oauth/register` dynamic client registration. Env: `GATEWAY_OAUTH_ALLOW_DYNAMIC_REGISTRATION`. |
| `require_mfa` | `false` | When true, OAuth consent requires an administrator session with MFA/TOTP enabled. Env: `GATEWAY_OAUTH_REQUIRE_MFA`. |
| `access_token_minutes` | `60` | Access token lifetime (`<= 0` → `60`, max `1440`). Env: `GATEWAY_OAUTH_ACCESS_TOKEN_MINUTES`. |
| `refresh_token_days` | `30` | Refresh token lifetime (`<= 0` → `30`, max `365`). Env: `GATEWAY_OAUTH_REFRESH_TOKEN_DAYS`. |
| `code_minutes` | `5` | Authorization code lifetime (`<= 0` → `5`, max `15`). Env: `GATEWAY_OAUTH_CODE_MINUTES`. |

## `modules`

Master availability switches for optional MCP modules. Module runtime settings
and per-module bearer tokens are managed in the admin UI. All are disabled by
default.

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `browser.enabled` | `false` | Enables the optional CDP browser MCP module (`/browser/mcp`). Env: `GATEWAY_MODULE_BROWSER_ENABLED`. See [Browser module](browser.md). |
| `drive.enabled` | `false` | Enables the optional local Drive MCP module (`/drive/mcp`). Env: `GATEWAY_MODULE_DRIVE_ENABLED`. See [Drive module](drive.md). |
| `ai.enabled` | `false` | Enables the optional AI Assistant module for messengers (Telegram Secretary/Business, VK, Viber). Env: `GATEWAY_MODULE_AI_ENABLED`. See [AI Assistant module](ai.md). |

AI runtime settings are stored encrypted in SQLite (`module.ai.config`) and
edited in the admin UI, not in `config.yaml`. Besides the provider, chain and
verification keys, the AI module accepts the bounded agentic investigation keys
`agent_enabled` (default `true`), `agent_timeout_ms` (default `1800000`, range
`1000..7200000`), `agent_tool_timeout_ms` (default `900000`, range
`200..3600000`, clamped to `agent_timeout_ms`) and `agent_max_tokens` (default
`3000000`, `0` = unlimited, max `100000000`); the admin UI edits both timeouts
in seconds and converts them to milliseconds on save; see
[Agentic investigation](ai.md#agentic-investigation-parallel-tools).

Browser module runtime settings (host allow/deny list, VPN-bypass egress,
timeouts) are stored in SQLite (`module.browser.config`) and edited in the admin
UI. The optional host-network egress sidecar `egress-proxy` is included in
`compose.home.yaml` and `compose.home.local.yaml`; it is only used when the
module is configured with `egress_mode: direct` and `direct_proxy_url`. See
[Browser module](browser.md#routing-and-vpn-bypass).

## `sentry`

Read-only Sentry API lookup used by the AI assistant when a customer reports a
crash or error. Disabled by default; it auto-enables when `SENTRY_AUTH_TOKEN`,
`SENTRY_ORG` and `SENTRY_PROJECT` are present. All env variables are listed in
the table above (`SENTRY_*` with `GATEWAY_SENTRY_*` overrides). The client only
performs GET requests; `auth_token` and `dsn` are never returned by the API,
written to docs, logged, or included in prompts.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Enables the read-only lookup. |
| `org` | `""` | Organization slug. |
| `org_id` | `""` | Organization numeric id (optional metadata). |
| `project` | `""` | Project slug. |
| `project_id` | `""` | Project numeric id used to filter issues. |
| `region` | `de` | Sentry region (`de` EU / `us`). |
| `api_url` | `https://sentry.io/api/0/` | HTTPS API base; `https://de.sentry.io/api/0/` for the EU region. |
| `auth_token` | `""` | Secret bearer token. Never serialized or logged. |
| `dsn` | `""` | Secret/client DSN. Never serialized or logged. |

## `fortenlog`

Read-only [FortenLog](https://github.com/Envel-Nikita-Gutsenkov/FortenLog)
lookup used by the AI assistant for projects, releases, issues and events.
Disabled by default; it auto-enables when `FORTENLOG_BASE_URL` and
`FORTENLOG_TOKEN` are set. All env variables are listed in the table above
(`FORTENLOG_*` with `GATEWAY_FORTENLOG_*` overrides). The client performs GET
requests only; the bearer token is never returned by the API, logged, written
to docs or included in prompts. Event payloads are previewed (bounded) and never
cached.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Enables the read-only lookup. |
| `base_url` | `""` | HTTPS FortenLog API base (for example `https://host/v1`). |
| `token` | `""` | Secret read-only `flpat_` bearer token. Never serialized or logged. |
| `project_id` | `""` | Optional default project id (otherwise the first project is used). |
| `timeout_seconds` | `12` | Request timeout (1-60). |
| `ui_url` | `""` | HTTPS UI origin used to resolve relative link templates. |
| `project_url_template` | `""` | Optional https URL or path relative to `ui_url`; supports `{project_id}`. |
| `issue_url_template` | `""` | Optional; supports `{project_id}`, `{issue_id}`. |
| `event_url_template` | `""` | Optional; supports `{project_id}`, `{issue_id}`, `{event_id}`. |

No FortenLog web route is hardcoded: links are produced only from these
templates (an absolute `https://` URL or a path resolved against `ui_url`).

## `diagnostics`

The gateway writes warning and error `slog` records to a compact JSON-lines
file (`<data_dir>/diagnostics.log` by default). Repeated records with the same
level and message are aggregated in memory and written once with `count`,
`since`, first/last attributes when the burst goes idle (`flush_seconds`) or the
10-minute window ends — no per-event disk churn. Every file is capped at
`max_bytes`; rotation keeps at most `max_files` backups (oldest removed), so the
total disk footprint is bounded. Attributes containing token/secret/password/
DSN-like keys or values are redacted before writing. Disable with
`diagnostics.enabled: false`.

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `true` | Enable the rotating diagnostics log. |
| `log_path` | `""` | Path; empty falls back to `<data_dir>/diagnostics.log`. |
| `max_bytes` | `262144` | Max size per file, 4 KiB–64 MiB. |
| `max_files` | `3` | Backup files kept next to the active file, 1–20. |
| `window_seconds` | `600` | Aggregation window; repeated messages become one line with a count, 10–86400. |
| `flush_seconds` | `30` | Idle/burst flush interval, 5–`window_seconds`. |

## Bridge statistics receiver

When `GATEWAY_BRIDGE_STATS_TOKEN` is non-empty, `cmd/gateway` starts an HTTP
receiver that accepts periodic stats posts from the VPS `cmd/mcpbridge` and
stores the latest snapshot in `<data_dir>/bridge_stats.json`. `GET /api/bridge/stats`
returns `configured: false`/404 when the token is unset.

| Variable | Default | Meaning |
| --- | --- | --- |
| `GATEWAY_BRIDGE_STATS_TOKEN` | `""` (disabled) | Shared bearer token for the stats receiver; use at least 32 random characters. |
| `GATEWAY_BRIDGE_STATS_LISTEN_ADDR` | `127.0.0.1:8793` | Listen address for the stats receiver. In the WireGuard deployment bind it to the WireGuard/tunnel address only, not a public interface. |

## `integrations`

| Key | Default | Meaning / runtime effect |
| --- | --- | --- |
| `telegram.enabled` | `true` | Registers the official Telegram Bot API adapter. When false, creating `telegram` accounts is rejected. |
| `telegram.tdlib_enabled` | `false` | Parsed only. TDLib is chosen per account (`tdlib=true` or `api_id` in account config) and only exists in binaries built with `-tags tdlib`; this flag does not gate it. |
| `telegram.tdlib_dir` | `""` | Parsed only. |
| `telegram.secretary.enabled` | `true` | Enables the Telegram Business secretary module (long polling `getUpdates`; bootstraps a managed `telegram` account from env on first start). |
| `telegram.secretary.allowed_user_ids` | `[100000001]` | Whitelist of connection owner `user.id` values (max 100, positive, deduplicated; empty falls back to the default). Message senders are not whitelisted by this list. |
| `telegram.secretary.allowed_usernames` | `[]` | Optional Telegram `@username` whitelist for owners whose `user.id` is not yet known; usernames are normalized (lowercase, no `@`). Numeric IDs are still recommended as the primary check. |
| `telegram.secretary.poll_timeout_seconds` | `30` | `getUpdates` long-poll timeout, 1–60. |
| `telegram.secretary.log_retention_days` | `30` | Secretary event-log retention, 1–365. |
| `telegram.secretary.cache_limit_mb` | `100` | Hard cap for secretary message cache, 1–4096; oldest cached messages are evicted on ingestion. |
| `viber.enabled` | `true` | Registers the Viber REST Bot API adapter and the personal desktop `viber-local` adapter. When false, creating `viber` or `viber-local` accounts is rejected. |
| `viber.import_only` | `false` | Parsed only; no import-only runtime mode is implemented. |
| `vk.enabled` | `true` | Registers the VK community bot adapter (`vk`), which uses Bots Long Poll. When false, the adapter is not registered and creating `vk` accounts is rejected. Env: `GATEWAY_VK_ENABLED`. |

The `mock` adapter is always registered regardless of these flags and needs no
network. Webhook ingestion routes for Telegram/Viber are not wired into the
HTTP server; VK uses outbound Bots Long Poll instead. `viber-local` account
config is stored encrypted and supports `hexkey` (required, 64 hex chars),
`phone`, `viber_dir`, `display` (default `:2`), `viber_mount`, `window_id`,
`input_x`/`input_y`, `send_delay_ms`, and optional explicit helper paths. VK
account config is stored encrypted and supports `access_token` (community
token), `group_id` (positive integer), optional `api_version` (default `5.199`),
and `api_base` (tests/proxies). These are per-account fields (`POST /api/accounts`
`config` map or `POST /api/vk/config`), not top-level YAML keys. See
[Adapters](adapters.md) and [VK](vk.md).

## Parsed-only settings at a glance

These keys are accepted by YAML/env and shown in config output, but have no
runtime effect in current `cmd/gateway`/`internal/core` code:

`server.mode`, `server.public_tls_host` (except host allow-list/cookie flag),
`server.public_tls_port`, `server.public_mcp`, `security.default_policy`,
`security.require_approval_default`, `synchronization.historical_backfill`,
`automatic_media_download`, `automatic_read_receipts`,
`automatic_contact_sync`, `scheduler.download_concurrency`,
`max_queue_size`, `request_timeout_seconds`, `storage.cache_limit_mb`,
all `relay.*` outbound behavior in `cmd/gateway`,
`mcp.transport`, `integrations.telegram.tdlib_enabled`,
`integrations.telegram.tdlib_dir`, and `integrations.viber.import_only`.

`cmd/gateway` additionally reads `GATEWAY_BRIDGE_STATS_TOKEN` and
`GATEWAY_BRIDGE_STATS_LISTEN_ADDR` directly (see above); they are not part of
`applyEnv`.
