# Troubleshooting

Practical fixes for common issues, based on actual behavior in this build.

Related: [Operations](operations.md), [Security](security.md), [Relay](relay.md), [Configuration](configuration.md), [Installation](installation.md).

## Ports and host binding

- `listen tcp ...: bind: address already in use` on startup: the admin or MCP port is taken. Change `admin_port`/`mcp_port` (or relevant env), or stop the conflicting process. Check `-check-config` output for the effective ports.
- Relay startup fails binding `:443` or `:4443`: either change `-public-listen`/`-tunnel-listen` or grant the needed privilege; non-root processes usually cannot bind `:443`.
- The admin interface defaults to loopback. Binding a different host does not by itself make a non-loopback request allowed; Host/Origin checks still apply (see below).

## Data directory and permissions

- `create data dir`, `open storage`, `unable to open database file`, or permission errors: the configured data directory is missing or not writable by the running user.
- In containers the process runs as UID/GID `10001`. Named volumes are initialized with the correct owner. A host bind mount (for example `./data:/data`) is usually root-owned; fix it before starting:
  ```sh
  mkdir -p data
  sudo chown 10001:10001 data
  chmod 700 data
  ```
- The source default data dir is `/data`, which may require permissions; use `GATEWAY_DATA_DIR=./data` or `make run-dev`.
- Relay cert directory: `relay certificate: write cert: ... no such file or directory` means the parent directory does not exist. Create it first (`mkdir -p relay-data && chmod 700 relay-data`), or fix ownership to `10001:10001` for a host bind mount of `/relay-data`.
- `invalid master key: expected 32-byte hex or base64 key`: `keys/master.key` is corrupted or malformed. Restore it from backup. Do not delete it: a missing key is regenerated, and previously encrypted fields become undecryptable.
- Keep `keys/` at `0700` and `master.key` at `0600`.

## Configuration problems

- There is no error when the config path does not exist: `config.Load` silently keeps defaults. Verify the file is actually read by checking effective values:
  ```sh
  ./bin/gateway -check-config -config configs/default.yaml
  ./bin/gateway-cli check-config -config configs/default.yaml
  ```
- Unknown YAML keys are typically ignored. A typo can therefore leave defaults in place; compare `check-config` output with the intended values. Invalid YAML fails with a `parse config` error.
- `gateway-cli check-config` without `-config` or `GATEWAY_CONFIG` validates defaults, not `configs/default.yaml`. Pass `-config` explicitly.
- Config validation rejects: invalid `server.mode`, invalid ports, `public_admin: true` without `allowed_origins`, invalid sync modes/limits, `history_concurrency` outside 1..8, empty data dir, and `external_processing: true`.

## Admin login and MFA

- There is no default username or password. On first launch open `http://127.0.0.1:8787` and create the administrator in the setup form (username 3–64 characters, password at least 10 characters). Use those same credentials on the sign-in form. If the administrator was already created and the password is lost, restore a backup or reset the database; there is no password-recovery endpoint or CLI reset.
- TOTP setup is available in **Settings & security → Set up TOTP**. It returns a QR code, the base32 secret and an `otpauth://` link, then asks for a code from the authenticator app. Save the recovery codes shown after enabling.
- `POST /api/setup` returns 409 `administrator already configured` when an admin exists. Username must be 3–64 characters; password minimum 10 characters.
- Invalid credentials return 401.
- HTTP 429 `too many attempts, retry in ...`: the per-IP login limiter (default 5 failures in 5 minutes) triggered. It is in-memory and resets on restart. Behind a reverse proxy, all clients share the proxy's `RemoteAddr` (no `X-Forwarded-For` handling), so the limiter applies to the proxy's IP.
- `require_mfa: true` with no TOTP configured causes every login to fail with 401 `valid totp code required`. Recovery: set `require_mfa` to `false`, restart, log in, enable TOTP, save the recovery codes, then set `require_mfa: true` and restart.
- TOTP rejects codes outside ±1 30-second step; check host clock skew. Recovery codes are single-use and stored hashed.
- Disabling TOTP returns 409 `mfa is required by configuration` while `require_mfa: true`. If you lose both TOTP and recovery codes, restore a backup or use a recovery code; there is no documented CLI reset.

## CSRF, Host, and Origin errors

- 403 `invalid csrf token`: authenticated non-GET/HEAD/OPTIONS requests need `X-CSRF-Token` from the setup/login response or `GET /api/me`, and the session cookie. Fetch the token after login.
- 403 `host not allowed`: the Host header is not `localhost`/`127.0.0.1`/`::1`, does not match `public_tls_host`, and does not match an allowed origin host (and `public_admin` is false). Access via loopback/tunnel/VPN, or configure `allowed_origins`/`public_tls_host`/`public_admin` (validator requires `allowed_origins` when `public_admin` is true; TLS is recommended).
- 403 `origin not allowed`: a non-GET request sent an Origin that is not the same `http(s)://Host` and not an exact `allowed_origins` entry. CLI/curl requests without Origin are allowed. Match origins exactly, including scheme and port.

## MCP access

- Missing bearer token: `bearer token required`. 401 invalid/expired token: the client token is wrong, revoked, expired, or disabled; tokens are shown only once, so reissue if lost.
- Admin tokens are rejected for MCP. Create a non-admin client token with the MCP scope.
- 403 `remote MCP access disabled`: the request arrived on a non-loopback `RemoteAddr` while `mcp.remote_access: false`. Setting `mcp.remote_access: true` binds to `server.admin_host`; if `admin_host` is still loopback, remote access still will not work until you intentionally change it. MCP HTTP is plain HTTP.
- HTTP MCP accepts only POST (405 otherwise); bodies over 1 MiB return 413.
- `mcp.enabled: false` skips the HTTP MCP server. `mcp.transport: stdio` is parsed but does not switch the transport away from HTTP.
- `-mcp-stdio` runs stdio only (no admin/MCP HTTP servers) and requires `-mcp-token`, `GATEWAY_MCP_STDIO_TOKEN`, or `mcp.stdio_token`; otherwise it exits with an error.

## Outgoing messages and approvals

- Outgoing denied: policy must allow the operation/account/chat, and emergency `DisableOutgoing`/`GlobalReadOnly` must be off; the account must be enabled and the adapter ready.
- With `security.outgoing_messages: false` (default), an allowed outgoing message becomes `require_approval`. An admin must approve it; MCP clients cannot. `security.require_approval_default` is a no-op.
- Approval expired: approvals have a fixed 15-minute TTL; expired approvals fail with `approval expired` and the outbox item is canceled. Submit a new request.
- Payload hash mismatch: approvals bind to the exact payload SHA-256; editing the payload requires a new approval.
- Approvals are single-use and consumed atomically before the adapter call. A failed send after consumption may need a new request/approval. Uncertain network outcomes are marked `unknown` and not auto-retried.
- The outbox worker runs once per second (up to 20 queued items per pass).
- `remove_reaction` appears in the MCP tool catalog but is unsupported by the outbox.

## Telegram and Viber adapters

- Telegram defaults to the Bot API adapter (`bot_token`). Configuring TDLib/existing account (`tdlib: true` or `api_id`) on the default build fails with `personal Telegram (TDLib) adapter is not built into this binary; use the official bot token adapter or build with -tags tdlib`. TDLib requires `-tags tdlib` and the native `libtdjson` under `third_party/tdlib/lib`; it is not in the default build or image. `integrations.telegram.tdlib_enabled`/`tdlib_dir` are parsed but adapter selection is by build tag and account config.
- Viber is REST Bot API only (`auth_token`). `integrations.viber.import_only` is parsed but has no runtime import-only mode; there is no personal Viber sync/history import. Viber webhook ingress routes are not wired, so Viber history consists only of webhook-observed state.

### Personal Viber (`viber-local`)

- Run `make viber-local-helpers` and confirm the dashboard or
  `GET /api/viber-local/discover` shows `viber_query`, `xclipset`, `xsend2`
  and `xdotool` available. Helpers are searched in `bin/viber-local/`,
  next to the binary, `bin/`, `/tmp`, or explicit config paths.
- `invalid hexkey format`: hexkey must be exactly 64 hexadecimal characters.
  Find it in the Viber database/config of your Viber install; never paste it
  into tickets or logs.
- `message was injected into open chat ... instead of requested chat ...`: the
  Viber window had another conversation open. Open the target chat first or
  adjust `input_x`/`input_y` for your window layout.
- `sent message not found in viber database`: the paste/Return did not produce
  an outgoing event within `send_delay_ms`. Increase `send_delay_ms`, make sure
  the Viber window is not minimized and `display` points at the real X11
  display (for example `:2` under XWayland).
- `Viber is not running` / no window: start Viber yourself. The gateway never
  starts, restarts, or closes Viber and never opens the live database directly
  (it copies `viber.db`, `-wal`, `-shm` to a temp directory per query).
- Attachments only accept PNG/JPEG/GIF/WebP images and are capped by the send
  endpoint body limit and `storage.attachment_limit_mb`.

## VK community bot

- Full setup guide: [VK](vk.md).
- `vk group_id must be a positive integer`: use the numeric community ID
  (without `club` prefix or minus sign).
- `vk access_token is required` / `vk access_token is invalid`: create a
  community access key under **Management → API usage → Access keys** with
  access to community messages; the key must not contain whitespace.
- Status `error` / `getLongPollServer` failures: make sure **Community
  messages** is enabled, **Long Poll API** is turned on with events
  `message_new` / `message_reply`, and the key matches the community.
- Messages do not arrive: add the community bot to the ordinary group chat;
  only messages after it was added are visible, old history is not available.
- `adapter is not running`: the account is disabled/locked or the module is
  disabled by `integrations.vk.enabled: false` / `GATEWAY_VK_ENABLED=false`.
- Attachment sending is rejected by design — VK send is text only; incoming
  photo/document attachments can still be listed and downloaded.

## Relay

- `-pairing-token or GATEWAY_RELAY_PAIRING_TOKEN is required`: supply an 8+ character token via flag or environment.
- The gateway starts the outbound relay client only when `public.enabled: true` and `relay.enabled: true`, with endpoint, pairing token, and fingerprint all set; otherwise startup fails with an explicit error. A healthy relay alone does not imply the tunnel is paired.
- Fingerprints must be 64 lowercase hex characters with no colons. `openssl` prints colon-separated fingerprints; convert and pin the relay's logged `cert_fingerprint`. A wrong pin breaks the tunnel. Deleting and regenerating the relay cert/key invalidates existing pins.
- Wrong pairing token or auth failure closes the tunnel; there is no retry lockout. The server handshake deadline is 10 seconds.
- Public connections close after the hard-coded 10-second pair timeout if no pooled tunnel is available; the pool capacity is `-max-pending` (default 32).
- Relay healthcheck `nc -z 127.0.0.1 4443` only tests that the tunnel port accepts TCP; it does not verify pairing or the public listener.
- `Dockerfile.relay`'s default `CMD` omits the pairing token flag; a direct `docker run` needs the environment variable or an explicit flag. `compose.relay.yaml` passes the token via environment.
- `compose.relay.yaml` uses the same `GATEWAY_RELAY_FINGERPRINT` variable for the relay client-cert pin and the gateway relay-cert pin; these are different values in a wired setup.

## TLS and healthchecks

- Admin TLS requires both `tls_cert_file` and `tls_key_file` (or `GATEWAY_TLS_CERT`/`GATEWAY_TLS_KEY`). TLS applies only to the admin listener; MCP HTTP stays plain. `server.public_tls_port` is never listened on.
- With admin TLS enabled, the Compose healthcheck `gateway-cli health -url http://127.0.0.1:8787` fails (plain HTTP). `gateway-cli health` has no `-insecure` flag. Adjust the healthcheck or disable admin TLS inside that container.
- `PublicTLSHost` affects Host validation and the cookie `Secure` flag; mismatch causes `host not allowed` or cookie/Origin issues behind a proxy.
- `/api/health` returns HTTP 200 even when the database is `degraded`; a passing Compose healthcheck does not prove database health. Check the JSON body (`"status"`).

## Exports

- 400 errors: unsupported format, more than 50 chats, missing account/chat IDs, or policy denial (`requested range exceeds history_days`).
- `export exceeds maximum size`: exceeds `storage.max_export_mb` (default 256 MB), policy `max_export_mb`/limits, or the message-count limit (over 200,000 messages gives `export too large`).
- `write error`/failed status: insufficient permissions or disk space in the data directory.
- Files expire after `storage.export_retention_hours` (default 24 hours); cleanup runs about every 10 minutes. Only completed, unexpired exports matching `exports.download` policy are downloadable.
- Media download requires `include_media`/zip and adapter support.
- Export creation may require admin approval when outgoing/approvals apply; the outbox worker processes approved exports.

## SQLite, WAL, and CGO builds

- `gateway.db-wal` and `gateway.db-shm` are normal while the gateway runs. Do not copy only `gateway.db` while it is live. `scripts/backup.sh` uses `sqlite3 .backup` when available; otherwise it copies DB+WAL+SHM and warns you to stop the gateway. Do not run two gateway processes against the same data directory.
- `go-sqlite3` requires CGO. Building the gateway with `CGO_ENABLED=0` fails or produces a stub that errors at runtime; use `make build` (which sets `CGO_ENABLED=1` for `gateway`) and install gcc/libc6-dev. `relay`, `companion`, and `gateway-cli` build with `CGO_ENABLED=0`.
- The database is not whole-file encrypted; only selected fields are AES-256-GCM encrypted. Use full-disk encryption and restrictive permissions.

## Docs check

`make docs-check` verifies that every documentation file listed in `Makefile` exists, checks shell scripts with `sh -n`, and parses YAML configs/compose files when Python 3 with PyYAML is installed.
