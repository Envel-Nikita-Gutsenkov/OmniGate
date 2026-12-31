# Installation

## Quickest install

Docker is the fastest path:

```sh
cp .env.example .env
docker compose up -d --build
# open http://127.0.0.1:8787
```

Or run from source:

```sh
make build
mkdir -p data && chmod 700 data
GATEWAY_DATA_DIR=./data ./bin/gateway -config configs/default.yaml
```

Then open `http://127.0.0.1:8787`, create the administrator and add an account.
Everything else on this page is optional detail, VPS deployment and messenger-
specific prerequisites.

## Supported platforms

| Platform | How it runs |
| --- | --- |
| **Linux** | Primary supported platform: native `gateway` binary built from source or installed by `scripts/install.sh`, plus Docker Compose and systemd units. |
| **Docker / container** | Linux container images from the provided Dockerfiles, run with Docker Engine/Compose (or any OCI-compatible runtime). Works on Linux hosts and with Docker Desktop on macOS/Windows. |
| **macOS / Windows** | Via Docker Desktop (Linux container), or by building the Go binary from source. These platforms are not the documented/tested primary target. |
| **Linux VPS** | Optional public edge for `/mcp`, `/oauth/*` and OAuth discovery using `cmd/mcpbridge`, nginx and WireGuard, or `cmd/relay`. |

Platform-specific restrictions:

- `viber-local` (personal Viber desktop) works only on Linux with an X11/XWayland
  session and Qt6/X11 helper builds.
- Browser module `egress_mode: direct` with `direct_interface` uses Linux
  `SO_BINDTODEVICE`; in containers use `direct_proxy_url` with the bundled
  `egressproxy` sidecar.
- The default gateway image does not include Chromium; the Browser module needs
  a local Chromium/Chrome in the image or an external CDP-compatible browser.

## Requirements

- **From source:** Go toolchain compatible with `go.mod`, a C compiler
  (`gcc` plus SQLite build prerequisites for `github.com/mattn/go-sqlite3`),
  and GNU Make for the convenience targets.
- **Containers:** Docker Engine with the Compose plugin. The gateway image
  builds on `golang:1.26-bookworm` (CGO/gcc for SQLite) and runs on
  `debian:bookworm-slim` with `ca-certificates`. The relay image builds on
  `golang:1.26-alpine` and runs on `alpine:3.22` with `ca-certificates` and
  `netcat-openbsd` (healthcheck).
- **Outbound network** to `api.telegram.org` and/or Viber's REST endpoint only
  if you configure those adapters. The mock adapter needs no network.

## Build from source

```sh
make build
# produces bin/gateway, bin/relay, bin/companion, bin/gateway-cli
./bin/gateway -version
./bin/gateway -config configs/default.yaml
```

Build flags are `-trimpath -ldflags "-s -w"` to keep binaries small.
`CGO_ENABLED=1` is required for the gateway binary because of `go-sqlite3`;
the relay, companion and CLI build with `CGO_ENABLED=0`.

Data directory defaults to `/data` in the sample config. For local runs
override it:

```sh
mkdir -p ./data && chmod 700 ./data
GATEWAY_DATA_DIR=./data ./bin/gateway -config configs/default.yaml
```

For development with a throwaway data directory: `make run-dev` (uses the mock
adapter, which is always registered).

### Optional TDLib build

Personal-account Telegram via TDLib is optional and requires the `tdlib` build
tag plus native `libtdjson` available to cgo (see `third_party/tdlib/lib`).
The default build and container image do **not** include TDLib and only support
the Telegram Bot API. See [Adapters](adapters.md).

### Personal Viber helpers (`viber-local`)

Reading the personal Viber desktop database and injecting messages through the
Viber window needs four small native helpers. Build them into
`bin/viber-local/`:

```sh
make viber-local-helpers
# bin/viber-local/{viber_query,xsend2,xclipset,xclipget}
```

Requirements: `gcc`, `g++`, `pkg-config`, Qt6 Sql/Core development packages
(`qt6-base-dev` / `qt6-base-devel`), and libX11 development headers
(`libx11-dev`), plus `xdotool` for window discovery when available. The gateway
looks for helpers in `bin/viber-local/`, next to the binary/`bin/`, and `/tmp`,
or at explicit paths in the account config. This works only on Linux with an X11
(or XWayland) session where Viber is already running; the adapter never starts
or restarts Viber. See the [Viber guide](viber.md), [Adapters](adapters.md) and
[Troubleshooting](troubleshooting.md).

## First run

1. Open `http://127.0.0.1:8787`.
2. Create the administrator (`POST /api/setup`): username 3–64 chars, password
   at least 10 chars (Argon2id). Or use the web UI setup form. **There is no
   default username or password** — the values you enter here are the only
   credentials for later sign-ins. They are stored only as a password hash.
   If you lose them, restore a backup or reset the database; see
   [Troubleshooting](troubleshooting.md#admin-login-and-mfa).
3. In the web UI add an account (e.g. Messenger `mock` for a local test, or
   `telegram` with `bot_token`, `viber` with `auth_token`, or `viber-local`
   via the **Personal Viber** quick-connect panel which runs discovery and
   asks for the database hexkey).
4. Create an MCP client with a profile (for example `READ_ONLY`) and copy its
   `pgw_...` bearer token — it is shown once.
5. Grant per-chat access from the client's page or via the API.

For TOTP: enable it first in the UI (**Settings & security → Set up TOTP**).
The setup dialog shows a QR code, the secret and the otpauth link. Scan the QR
code with an authenticator app, enter the code and save the recovery codes.
If you want MFA enforced, set `security.require_mfa: true` and restart. A login
with `require_mfa: true` and no configured TOTP fails.

## Docker Compose (local gateway)

```sh
cp .env.example .env
mkdir -p data
sudo chown 10001:10001 data
chmod 700 data
docker compose up -d --build
```

- Admin UI/API: `http://127.0.0.1:8787` (host loopback binding only).
- MCP HTTP: `http://127.0.0.1:8788` (host loopback binding only).
- Container runs as UID/GID `10001`, read-only root filesystem, tmpfs `/tmp`,
  `cap_drop: ALL`, `no-new-privileges`, memory limit `256m`.
- `/data` is the named Docker volume `gateway-data` (initialized with owner
  UID/GID `10001`, mode `0700`). If you switch to a host bind mount
  (`./data:/data`), ensure it is writable by UID `10001`.
- The container sets `GATEWAY_ADMIN_HOST=0.0.0.0` internally so Docker's
  loopback port mapping can reach the listener. On the host the port remains
  bound to `127.0.0.1`.

Check logs and health:

```sh
docker compose logs -f gateway
docker compose exec gateway gateway-cli health -url http://127.0.0.1:8787
```

Or from the host: `./bin/gateway-cli health -url http://127.0.0.1:8787`.

## Optional relay compose stack

```sh
cp .env.example .env
# Edit .env and set GATEWAY_RELAY_PAIRING_TOKEN (min 8 chars).
# Optionally set GATEWAY_RELAY_FINGERPRINT to pin the tunnel client cert SHA-256.
docker compose -f compose.relay.yaml up -d --build
```

`compose.relay.yaml` runs:

- `relay` (`Dockerfile.relay`): read-only rootfs, non-root, cap-drop, memory
  `64m`, publishes public passthrough and tunnel ports (host ports configurable
  via `RELAY_PUBLIC_PORT` default 443 and `RELAY_TUNNEL_PORT` default 4443),
  persists only its self-signed TLS cert/key in the named volume `relay-data`
  mounted at `/relay-data`.
- `gateway`: relay-mode environment variables and loopback admin/MCP ports.

With `public.enabled` and `relay.enabled`, the gateway binary starts the
outbound tunnel client and serves OAuth + MCP publicly through the relay. For
a real deployment run only the `relay` service on the VPS and the gateway at
home. See [Public access](public-access.md) and [Relay](relay.md).

## Scripts

All scripts are POSIX `sh` and executable.

### `scripts/install.sh`

Installs binaries and a config copy into a user prefix.

```sh
./scripts/install.sh --help
./scripts/install.sh --systemd-user
```

Options:

- `--prefix DIR` — install prefix (default `~/.local`; binaries to `DIR/bin`).
- `--config PATH` — config destination (default
  `~/.config/omnigate/config.yaml`); an existing config is not
  overwritten.
- `--data-dir DIR` — data directory, created mode `0700` (default
  `~/.local/share/omnigate/data`).
- `--source-dir DIR` — repository source (default parent of the script
  directory); builds with `make build`.
- `--release-url URL` **requires** `--sha256 HEX`; the downloaded archive is
  checksum-verified before extraction. The archive must contain `gateway` and
  `gateway-cli` at its root or under `bin/`.
- `--systemd-user` — writes a `systemd --user` unit to
  `~/.config/systemd/user/omnigate.service` (not started automatically).
- No secrets are written to disk by the installer.

### `scripts/backup.sh`

```sh
DATA_DIR=./data BACKUP_DIR=./backups ./scripts/backup.sh
```

Creates `BACKUP_DIR/gateway-backup-YYYYMMDD-HHMMSS.tar.gz` (+ `.sha256`) with
mode `0600` and `umask 077`. Uses `sqlite3 gateway.db ".backup ..."` for an
online backup when `sqlite3` is present; otherwise falls back to copying
`gateway.db` (and WAL/SHM) with a warning — stop the gateway first for a
consistent snapshot in that fallback. Copies `keys/master.key` when present and
`exports/`, and includes a `manifest.txt` inside `payload/` sibling layout.

**The archive contains the master key.** Protect it accordingly.

### `scripts/restore.sh`

```sh
./scripts/restore.sh [--data-dir DIR] [--force] backups/gateway-backup-....tar.gz
```

Stop the gateway first. Verifies `ARCHIVE.sha256` if present, rejects unsafe
tar paths, and restores mode `0700` directories / `0600` key and database. It
refuses to overwrite a non-empty data directory unless `--force` is passed, in
which case the previous directory is renamed to `DIR.bak.<timestamp>` rather
than deleted.

### `scripts/update.sh`

```sh
./scripts/update.sh                 # source: make build, install to ~/.local/bin, restart user unit if present
./scripts/update.sh --docker        # compose build + up -d
./scripts/update.sh --pull          # compose pull + up -d
```

Backs up `gateway.db` first (using `backup.sh`), restarts/recreates the
service, and polls the health endpoint (default `http://127.0.0.1:8787`) for up
to 20 seconds. On health failure it exits non-zero and prints rollback
instructions; it does **not** automatically restore a backup or revert
binaries. Options include `--source-dir`, `--data-dir`, `--backup-dir`,
`--prefix`, `--health-url`, `--compose-file`.

## Manual systemd user service

A template is provided at `deployments/local/omnigate.service`. Adjust
paths, then:

```sh
mkdir -p ~/.config/systemd/user
cp deployments/local/omnigate.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now omnigate.service
systemctl --user status omnigate.service
```

## Upgrade and rollback

1. Run `scripts/update.sh` in the mode you deployed.
2. If health checks fail, follow the printed instructions:
   - Inspect logs (`journalctl --user -u omnigate` or `docker compose
     logs gateway`).
   - Fix configuration or revert the source/compose change and rebuild.
   - For Docker, keep the previous image tag available to roll back.
   - If data was damaged, stop the service and restore with
     `scripts/restore.sh --force <archive>`.
