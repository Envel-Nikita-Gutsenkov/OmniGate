# Operations

This file covers building, running, backing up, updating, and operating the gateway, relay, and companion bridge in this build.

Related: [Security](security.md), [Relay](relay.md), [Troubleshooting](troubleshooting.md), [Architecture](architecture.md), [Installation](installation.md).

## Requirements

- Go matching `go.mod` (`go 1.26.11`).
- A C compiler (gcc / libc6-dev) for the gateway: `go-sqlite3` requires CGO.
- GNU Make.
- Docker Engine and Docker Compose for container workflows.
- `sqlite3` is optional but enables online backup in `scripts/backup.sh`.

## Make targets

| Target | What it does |
| --- | --- |
| `make build` / `make build-all` | Creates `bin/`. Builds `bin/gateway` with `CGO_ENABLED=1`, `-trimpath`, `-ldflags "-s -w"`. Builds `bin/relay`, `bin/companion`, `bin/gateway-cli` with `CGO_ENABLED=0`. Prints sizes. |
| `make test` | Runs tests. |
| `make test-race` / `make race` | Runs tests with the race detector. |
| `make cover` | Coverage to `coverage.out` plus `go tool cover -func`. |
| `make vet` | `go vet ./...`. |
| `make fmt` / `make fmt-check` | Format / check formatting (`gofmt -l .`). |
| `make lint-ish` | `fmt-check` plus `vet`. |
| `make check` | `fmt-check`, `vet`, and `test`. |
| `make tidy` | `go mod tidy`. |
| `make check-config` | `go run ./cmd/gateway -check-config -config configs/default.yaml`. |
| `make run-dev` | Creates `.dev-data` (mode 700) and runs the gateway with `GATEWAY_DATA_DIR=./.dev-data` and `configs/default.yaml` (mock adapter). |
| `make run` | Runs the gateway with default data dir `/data` (may require permissions). |
| `make run-relay` | Runs `go run ./cmd/relay` with public `:443`, tunnel `:4443`, `relay-data/relay.crt|key`. Requires exported `GATEWAY_RELAY_PAIRING_TOKEN`. Does not create `relay-data`. |
| `make run-companion` | `go run ./cmd/companion -listen 127.0.0.1:8790`. |
| `make cli ARGS=health` | `go run ./cmd/cli $(ARGS)`. |
| `make docker` / `make docker-build` | Compose build. |
| `make docker-relay` / `make docker-build-relay` | Compose build with `compose.relay.yaml`. |
| `make up` | Build and `docker compose up -d`. |
| `make down` | `docker compose down`. |
| `make relay-up` | `docker compose -f compose.relay.yaml up -d --build`. |
| `make clean` | Removes `bin/` and `coverage.out`. |
| `make size` | Builds then lists `bin/` sizes. |
| `make benchmark` | Builds, lists sizes, then runs `go test -run='^$' -bench=. -benchmem ./...`. No benchmark results are committed; this target only runs whatever benchmarks exist in the tests. |
| `make docs-check` | Checks `DOC_FILES` for existence/non-empty, runs `sh -n scripts/*.sh`, and parses YAML configs/compose files if `python3`+`yaml` are available. |

## Running from source

```sh
make build
mkdir -p data && chmod 700 data
GATEWAY_DATA_DIR=./data ./bin/gateway -config configs/default.yaml
```

- Admin HTTP: `http://127.0.0.1:8787`
- MCP HTTP: `http://127.0.0.1:8788` (when `mcp.enabled`, default true)

Gateway flags: `-config` (default `$GATEWAY_CONFIG` or `configs/default.yaml`), `-mcp-stdio`, `-mcp-token`, `-version`, `-check-config`.

`-check-config` prints one line such as `configuration OK (mode=... admin=... mcp_port=... sync=...)` and exits. `gateway-cli check-config [-config path]` prints the redacted config JSON; without `-config` or `GATEWAY_CONFIG` it uses defaults, **not** `configs/default.yaml`.

Config loading behavior: if the config file is missing, `config.Load` silently keeps defaults. Invalid YAML returns a parse error. Environment overrides are applied after file load. `server.mode` has no environment override. Validation rejects invalid mode/ports, `public_admin` without `allowed_origins`, invalid sync settings, `history_concurrency` outside 1..8, empty data dir, and `external_processing: true`. There is no relay-specific validation.

## Running with Docker Compose

```sh
cp .env.example .env
docker compose up -d --build
```

Actual `compose.yaml` behavior:

- Named volume `gateway-data:/data`; mounts `./configs:/app/configs:ro`.
- Publishes `127.0.0.1:8787:8787` and `127.0.0.1:8788:8788`.
- Sets `GATEWAY_DATA_DIR=/data`, internal admin bind `0.0.0.0`, public admin/TLS flags off.
- Runs as user `10001`, read-only root filesystem, `tmpfs /tmp` 16m, `cap_drop: ALL`, `no-new-privileges`, memory 256m, pids 256.
- Healthcheck: `gateway-cli health -url http://127.0.0.1:8787`.
- `.env` is optional.

If you replace the named volume with a host bind mount (`./data:/data`), prepare ownership first:

```sh
mkdir -p data
sudo chown 10001:10001 data
chmod 700 data
```

Logs and health:

```sh
docker compose logs -f gateway
docker compose exec gateway gateway-cli health -url http://127.0.0.1:8787
```

`docker compose down` keeps the named volume; `docker compose down -v` deletes it and all data.

## Data layout

Default data directory is `/data` (source default) or `GATEWAY_DATA_DIR`:

| Path | Notes |
| --- | --- |
| `gateway.db` | SQLite database opened with WAL, `busy_timeout=5000`, foreign keys on, `synchronous=NORMAL`; max 4 open, 2 idle connections. Expect `gateway.db-wal` and `gateway.db-shm` while running. |
| `keys/master.key` | Master key (mode `0600`, keys dir `0700`), generated when encryption is enabled and the file is absent. Losing it makes encrypted fields undecryptable. |
| `exports/` | Export files (dir `0700`, files `0600`) named `<export-id>.<ext>`. Markdown uses `.md`; `include_media` forces zip. |
| `tls/` | Optional mount point for admin TLS cert/key in `compose.relay.yaml` (read-only). |

Schema is created/migrated automatically on open inside a transaction (`internal/storage`). `migrations/001_init.sql` mirrors the schema and is a reference file only; it is not executed at runtime, and there is no migration CLI.

Export limits: `storage.max_export_mb` default 256 MB; `storage.export_retention_hours` default 24 hours; only completed, unexpired exports are downloadable.

Relay persistence: `/relay-data/relay.crt` and `/relay-data/relay.key` (mode `0600`, owned by 10001 in the container). For direct host runs create `relay-data` first.

Backup archives: mode `0600` plus `.sha256` mode `0600` in a backup directory mode `0700`.

## Background cleanup and retention

`StartBackground` runs once:

- Outbox worker: ticker every 1 second, 20-second timeout, runs `ProcessOutboxOnce` (processes export approvals and queued outbox items, expires approvals, reconciles approved-to-queued).
- Cleanup: first pass after 5 seconds, then every 10 minutes with a 30-second timeout:
  - Expired exports (rows and files).
  - Telegram Secretary events older than `log_retention_days` (default 30),
    daily stats older than 365 days, and message cache above `cache_limit_mb`
    (oldest messages evicted first).
  - Messages older than `retention_days` (default 30).
  - Pending approvals past expiry and their canceled outbox items.
  - Expired or revoked sessions.
  - Audit rows older than `retention_days + 60`.
  - `refresh_state` older than `retention_days + 1`.
  - Scheduler cleanup.

Cleanup failures are logged but not fatal.

### Telegram Secretary onboarding

See the full [Telegram Secretary guide](secretary.md) for permissions, AI setup
and diagnostics. Quick onboarding:

1. Open the GUI **Telegram Secretary** panel (Accounts or Settings), paste the
   BotFather token (it is never displayed back), set the owner whitelist
   (default `100000001`) and limits, then save.
2. In Telegram, open Settings → Chat Automation / Business, connect the bot
   (for the local setup `@example_bot`) and grant only the chats that
   should be accessible. New events appear under `business_connection`,
   `business_message`, `edited_business_message`, `deleted_business_messages`.
3. To use channels, add the bot as an administrator. Detection arrives via
   `my_chat_member` and the channel is listed as **pending** in the panel;
   approve it individually or use bulk approve. Retrieved channels without
   approval store no content.
4. Watch status, poll errors, offset, daily chart, and the event log in the
   panel. A 409 from `getUpdates` means another poller uses the same token.
   `getUpdates` is only ever called by the secretary poller in this gateway.

## Emergency switches

Admin API `GET/PUT /api/emergency`:

- `GlobalReadOnly`: blocks mutations.
- `DisableOutgoing`: blocks outgoing operations.
- `DisableExternal`: denies the `processing.external` and `processing.ai` policy operations. The optional AI Assistant module has its own `modules.ai.enabled` master switch and runtime toggle.
- `DisableMCP`: blocks MCP access (HTTP, stdio, public `/mcp` and module MCP endpoints).

## Relay operation

```sh
mkdir -p relay-data && chmod 700 relay-data
GATEWAY_RELAY_PAIRING_TOKEN=<8+ chars> \
  ./bin/relay -public-listen :443 -tunnel-listen :4443 \
  -cert relay-data/relay.crt -key relay-data/relay.key -max-pending 32
```

Or with Compose: set `GATEWAY_RELAY_PAIRING_TOKEN` in `.env` and run `docker compose -f compose.relay.yaml up -d --build`.

With `public.enabled` and `relay.enabled`, the gateway starts the outbound relay client automatically; see [Relay](relay.md) and [Public access](public-access.md) for the full architecture and the fingerprint wiring caveat.

## Companion bridge

`cmd/companion` flags:

- `-listen` default `127.0.0.1:8790`. Must be a literal loopback IP (`localhost` is rejected).
- `-token` default `$GATEWAY_COMPANION_TOKEN`. If empty, a 24-byte random hex token is generated and printed to stderr. Minimum 16 characters.
- `-file` optional local JSON export path.

Endpoints: unauthenticated `GET /health`; `GET /v1/export` requires `Authorization: Bearer <token>` (constant-time), reads the file per request, requires a non-directory file up to 16 MiB, and sets `Cache-Control: no-store`. No external network access.

## Install, backup, restore, update scripts

### `scripts/install.sh`

POSIX sh. Options:

- `--prefix DIR` default `~/.local`
- `--config PATH` default `${XDG_CONFIG_HOME:-~/.config}/omnigate/config.yaml`
- `--data-dir DIR` default `${XDG_DATA_HOME:-~/.local/share}/omnigate/data`
- `--source-dir DIR` default parent of the script
- `--systemd-user`
- `--release-url URL` requires `--sha256 HEX`
- `-h` / `--help`

Without `--release-url` it requires Go and Make, builds with `make build`, and installs `gateway`, `gateway-cli`, and optional `companion`/`relay` to `prefix/bin` (mode `0755`). Release archives must contain `gateway` and `gateway-cli` at root or in `bin/`, and a checksum is mandatory. It copies `configs/default.yaml` to the config path (mode `0600`) if absent, keeps an existing config, and creates the data dir `0700`. It writes no secrets.

`--systemd-user` writes `${XDG_CONFIG_HOME:-~/.config}/systemd/user/omnigate.service` (ExecStart `prefix/bin/gateway -config <config>`, `Environment GATEWAY_DATA_DIR=<data>`, `Restart=on-failure`, `RestartSec=5`, `NoNewPrivileges=yes`, `PrivateTmp=yes`, `ProtectSystem=strict`, `ProtectHome=read-only`, `ReadWritePaths=<data>`, `WantedBy=default.target`). It is not started automatically; it runs `daemon-reload` if `systemctl` exists and prints instructions to run `systemctl --user enable --now omnigate.service` and `loginctl enable-linger "$USER"`.

A template unit is checked in at `deployments/local/omnigate.service`; `--systemd-user` generates an equivalent unit with concrete paths.

### `scripts/backup.sh`

Environment: `DATA_DIR` default `$GATEWAY_DATA_DIR` or `./data`; `BACKUP_DIR` default `./backups`. Uses `umask 077`, requires `sha256sum` and `<data>/gateway.db`. If `sqlite3` is present it uses the online `.backup` command; otherwise it copies `gateway.db` with WAL/SHM and warns to stop the gateway. It includes `keys/master.key` if present and `exports/`. Output is `backup/gateway-backup-YYYYMMDD-HHMMSS.tar.gz` (mode `0600`) plus `.sha256` (mode `0600`), containing `payload/` and a manifest (format, UTC creation time, source data dir, method, file hashes). The archive contains the master key.

### `scripts/restore.sh`

Usage: `restore.sh [--data-dir DIR] [--force] ARCHIVE`. `DATA_DIR` default `$DATA_DIR` or `$GATEWAY_DATA_DIR` or `./data`. Verifies `ARCHIVE.sha256` when present (`sha256sum -c`), warns if absent. Rejects unsafe tar paths (absolute or `..`). Requires `payload/gateway.db`. Refuses a non-empty target without `--force`. Extracts to a temp location then moves; a previous data dir is moved to `<data-dir>.bak.<timestamp>`, not deleted. Tightens permissions on data/keys (`0700`), `master.key`/DB/WAL/SHM (`0600`), and exports. Stop the gateway first.

### `scripts/update.sh`

Modes: source (default), `--docker`, `--pull`.

Options: `--compose-file` default `compose.yaml`; `--source-dir` default script parent; `--data-dir` default `$DATA_DIR`/`./data`; `--backup-dir` default `$BACKUP_DIR`/`./backups`; `--prefix` default `$PREFIX`/`~/.local`; `--health-url` default `$HEALTH_URL`/`http://127.0.0.1:8787`; service `omnigate.service`.

It backs up first if `<data>/gateway.db` exists and `backup.sh` is executable (otherwise warns). Source mode runs `make build`, installs the four binaries atomically (`.new` then `mv`), and restarts the systemd user unit if present (otherwise manual restart is needed). Docker mode runs `compose build` then `up -d`; pull mode runs `compose pull` then `up -d`. It health-checks up to 20 attempts via `gateway-cli` in PATH, then `prefix/bin/gateway-cli`, then `curl`/`wget` on `/api/health`. On failure it exits 1 and prints rollback instructions; it does not automatically restore the backup or revert binaries.

Rollback:

- Restore a backup with `DATA_DIR=<dir> scripts/restore.sh --force --data-dir <dir> <archive>`.
- Source mode: revert the repository and rebuild (previous binaries are not kept).
- Docker: use the previous compose file/image tag.

## Health endpoints and logs

- `GET /api/health` is unauthenticated. It pings the database and returns HTTP 200 with JSON `{"status":"ok|degraded","version":"1.0.0","time":"..."}`. A degraded database still returns HTTP 200; inspect the body, not just the status code.
- `gateway-cli health [-url http://127.0.0.1:8787] [-timeout 5s]` GETs `/api/health`, prints the body, and fails on non-200. It has no `-insecure` flag, so it cannot skip TLS verification.
- Gateway logs go to stdout/stderr (JSON startup messages and operational logs); in Compose use `docker compose logs`.
- Relay logs JSON to stderr; its startup line includes the certificate fingerprint.
- `cmd/relay` healthcheck in Compose is `nc -z 127.0.0.1 4443`, which only proves the tunnel port accepts TCP; it does not verify token pairing or the public listener.

## Resource expectations

Configured Compose limits (not measured benchmarks):

| Service | Memory | PIDs | tmpfs |
| --- | --- | --- | --- |
| Gateway | 256m | 256 | `/tmp` 16m |
| Relay | 64m | 128 | `/tmp` 8m |

No performance or benchmark figures are committed in this repository. Run `make benchmark` (only runs benchmarks present in tests) or measure on your own environment before sizing production deployments.
