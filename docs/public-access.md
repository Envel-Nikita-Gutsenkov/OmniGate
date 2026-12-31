# Public access: domain, VPS bridge, and WireGuard to the home server

OmniGate can accept MCP requests from the internet (for example from a ChatGPT
Custom Connector) while remaining entirely on the home server: the database,
keys, OAuth clients, tokens, policies, and audit never leave the home host.

Only two thin layers are exposed on the VPS:

1. **nginx** — terminates TLS for `mcp.example.com`, restricts methods/paths and
   rate limits, and proxies to the local bridge container.
2. **`omnigate-mcpbridge`** — a minimal Go reverse proxy in a `scratch` image
   with hard limits. It stores no request bodies, headers, tokens, or personal
   data; only counters (stats) leave it.

The VPS-to-home link runs over an existing **WireGuard VPN** (`wg0`):
VPS `10.20.0.1` ↔ home server `10.20.0.6`. A separate tunnel (`relay.enabled`)
is not used in this topology.

## Architecture

```
ChatGPT / external MCP client
        │  HTTPS (TLS 1.3, Let's Encrypt certificate for mcp.example.com)
        ▼
Cloudflare (proxied)
        │  HTTPS
        ▼
VPS nginx :443 (TLS terminates here)
  only /mcp, /oauth/*, /.well-known/oauth-*
  request/connection limits, client_max_body_size 1m
        │  http://127.0.0.1:9443
        ▼
Docker: omnigate-mcpbridge (scratch, non-root 10001, read-only rootfs,
  cap_drop ALL, no-new-privileges, 64 MB, 0.25 CPU, 64 pids)
  MCPBRIDGE_UPSTREAM_URL=http://10.20.0.6:8789
        │  WireGuard wg0 (10.20.0.0/24)
        ▼
Home OmniGate container (port published only on 10.20.0.6:8789)
  public listener (inside container 0.0.0.0:8789, outside only the WG IP)
  /.well-known/oauth-*  — OAuth 2.1 metadata
  /oauth/authorize|token|revoke|register — OAuth
  /mcp                   — MCP through an OAuth pgo_at_ token
        │
SQLite, keys, policies, OAuth clients/tokens, audit — home only
```

Bridge statistics:

```
mcpbridge → POST http://10.20.0.6:8793/stats (Authorization: Bearer <token>)
  → home stats receiver (GATEWAY_BRIDGE_STATS_TOKEN)
  → /data/bridge_stats.json (mode 0600) → admin API GET /api/bridge/stats
```

Key properties:

- **TLS terminates on VPS nginx**; bridge traffic to the home server runs over
  WireGuard (encrypted link), and the home public listener is reachable only on
  `10.20.0.6`. Plain HTTP is never exposed to the internet.
- **The VPS has no database, admin UI, or user secrets.** The only secret on the
  VPS is the stats token `MCPBRIDGE_STATS_TOKEN` in `bridge.env` (mode 0600),
  which can only `POST /stats`.
- The home public listener is a separate `http.Server`; it does not serve the SPA
  or admin cookies.
- If the home server is offline or WireGuard is down, public MCP is simply
  unavailable (the bridge returns 502).

## 1. DNS and TLS on the VPS

DNS: an A/CNAME record for `mcp.example.com` pointing to the VPS (may be proxied
through Cloudflare). The origin is checked directly:

```bash
curl -4 -k --resolve mcp.example.com:443:203.0.113.10 \
  https://mcp.example.com/.well-known/oauth-protected-resource
```

Let's Encrypt certificate for `mcp.example.com` on the VPS (webroot):

```bash
# on the VPS
mkdir -p /var/www/certbot
# nginx: server on :80 for ACME + redirect to https
certbot certonly --webroot -w /var/www/certbot -d mcp.example.com \
  --non-interactive --agree-tos
nginx -t && systemctl reload nginx
```

nginx config for the `mcp.example.com` vhost: separate `limit_req_zone` /
`limit_conn_zone` in the http context (for example
`/etc/nginx/conf.d/mcp-limits.conf`), a trusted Cloudflare IP block
(`set_real_ip_from ...; real_ip_header CF-Connecting-IP;`) copied from an existing
vhost. Only explicit locations are proxied:

- `location = /mcp`
- `location = /` — client compatibility (notably the OpenAI connector) for those
  configured with the bare origin: `POST /` is an alias for `POST /mcp`; `GET /`
  returns `405`
- `location /oauth/`
- `location /.well-known/`

Everything else returns `404`; `client_max_body_size 1m`; `proxy_pass
http://127.0.0.1:9443`; headers `Host $host`, `X-Real-IP $remote_addr`,
`X-Forwarded-For $remote_addr`, `X-Forwarded-Proto https`.

> Do not touch existing vhosts/certificates and do not reuse names of already
> used nginx zones (`ingest`, `addr`, `per_vhost`).

## 2. Bridge on the VPS

Directory `/opt/omnigate-ext-mcp`:

- `mcpbridge` — static binary (`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`);
- `Dockerfile.bridge` — `FROM scratch`, `USER 10001:10001`;
- `compose.yaml` (also `compose.bridge.yaml` from the repository);
- `bridge.env` (mode `0600`) — only `MCPBRIDGE_STATS_TOKEN=...`.

Building the binary and starting:

```bash
# locally
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" \
  -o bin/mcpbridge-linux-arm64 ./cmd/mcpbridge

# on the VPS
cd /opt/omnigate-ext-mcp
docker compose -f compose.yaml up -d --build
curl -s http://127.0.0.1:9443/healthz
curl -s -H 'Host: mcp.example.com' \
  http://127.0.0.1:9443/.well-known/oauth-protected-resource
```

Container limits: `read_only`, `tmpfs /tmp` 4m, `cap_drop: [ALL]`,
`no-new-privileges`, 64 MB RAM, 64 MB swap, 0.25 CPU, `pids_limit 64`,
`GOMAXPROCS=1`, `GOMEMLIMIT=48MiB`, port published only on `127.0.0.1:9443`.
Healthcheck — `mcpbridge -healthcheck` (local `/healthz` answers only to
loopback peers).

The bridge strictly bounds request body size (`MCPBRIDGE_MAX_BODY`, default
1 MiB), concurrency (`MCPBRIDGE_MAX_CONNS`, default 64 → 503 when exceeded),
server timeouts, and has no user routing: the upstream is set once via env and
validated at startup.

## 3. Home OmniGate

`configs/home.yaml` (excerpt; the real file is in the repository):

```yaml
public:
  enabled: true
  listen_addr: 127.0.0.1:8789   # overridden inside the container to 0.0.0.0:8789
  url: https://mcp.example.com
  host: mcp.example.com
  tls_cert_file: ""             # TLS terminates on VPS nginx
  tls_key_file: ""
  trusted_proxies:              # only real proxy peers may supply client IP headers
    - 127.0.0.0/8
    - ::1/128
    - 10.20.0.1/32

oauth:
  enabled: true
  allow_dynamic_registration: true
  require_mfa: false            # enable after configuring admin TOTP

relay:
  enabled: false                # not needed for this topology
```

`compose.home.yaml` publishes the public listener and stats receiver **only on
the WireGuard address**:

```yaml
ports:
  - "10.20.0.6:8789:8789"
  - "10.20.0.6:8793:8793"
environment:
  GATEWAY_PUBLIC_LISTEN_ADDR: "0.0.0.0:8789"
  GATEWAY_BRIDGE_STATS_LISTEN_ADDR: "0.0.0.0:8793"
```

`GATEWAY_BRIDGE_STATS_TOKEN` (≥ 32 random hex characters) goes in the home
`.env` (mode `0600`, never committed); the same token is placed in
`/opt/omnigate-ext-mcp/bridge.env` on the VPS. The stats receiver starts only
when the token is set; the token is compared constant-time, the body is capped
at 64 KiB, JSON is strict, and `data/bridge_stats.json` is written atomically
with mode `0600`.

Home checks:

```bash
curl -s -H 'Host: mcp.example.com' http://10.20.0.6:8789/.well-known/oauth-protected-resource
curl -s -H 'Host: mcp.example.com' http://10.20.0.6:8789/.well-known/oauth-authorization-server
curl -si -X POST -H 'Host: mcp.example.com' http://10.20.0.6:8789/mcp
# expected: 401 + WWW-Authenticate with resource_metadata

# a wrong Host must be rejected (421)
curl -si -H 'Host: evil.example' http://10.20.0.6:8789/mcp
```

## 4. Connecting ChatGPT

Details in [chatgpt-connector.md](chatgpt-connector.md). Briefly:

1. Settings → Connectors → Add custom connector.
2. URL: `https://mcp.example.com/mcp` (OAuth discovery works automatically;
   for manual entry use authorize/token URLs
   `https://mcp.example.com/oauth/authorize` and
   `https://mcp.example.com/oauth/token`, scope `mcp`).
3. On the consent page enter the OmniGate admin login (+ TOTP/recovery if
   enabled) and select the bound MCP client — an ordinary (non-admin) client
   from the admin UI → Access (for example `local-agent`); if it does not exist
   yet, create it there with "Create client" and refresh the page. No OAuth
   client needs to be created while DCR is enabled.
4. ChatGPT receives a `pgo_at_…` access token; only hashes are stored in the
   database.

## 5. Alternative: `relay` (without WireGuard)

The repository still contains the separate `cmd/relay` + `relay.enabled: true`
mode (opaque TCP/TLS passthrough, TLS terminates at home). It is useful when
there is no permanent VPN. It is **not used** in the reference `mcp.example.com`
deployment: `relay.enabled: false`, and port :443 on the VPS is used by nginx.

## Security checklist

- [ ] nginx proxies only `/mcp`, `/oauth/*`, `/.well-known/oauth-*`; everything
      else returns 404.
- [ ] `client_max_body_size 1m` in nginx and `MCPBRIDGE_MAX_BODY=1048576` in the
      bridge.
- [ ] The bridge port is published only on `127.0.0.1:9443`.
- [ ] The home public listener and stats receiver are published only on the
      WireGuard address `10.20.0.6`.
- [ ] `MCPBRIDGE_STATS_TOKEN` is long and unique; `bridge.env` mode 0600.
- [ ] Bridge container: scratch, non-root 10001, read-only, cap_drop ALL,
      no-new-privileges, memory/CPU/pids limits.
- [ ] `public.url` is an exact `https://` origin; `public.host` is
      `mcp.example.com`.
- [ ] `public.trusted_proxies` contains only real proxies (loopback by default,
      plus the VPS WireGuard peer `10.20.0.1/32`); never `0.0.0.0/0`. The
      validator rejects catch-all prefixes.
- [ ] Admin TOTP is enabled; then `oauth.require_mfa: true`.
- [ ] The admin UI (`8791`) is not reachable from the internet; access via
      LAN/VPN.
- [ ] Admin listener publishes only on loopback and the LAN address (never
      `0.0.0.0`).
- [ ] Regular backup of `data/` (SQLite + `keys/master.key`).
- [ ] Emergency shutdown `emergency.DisableMCP` / `DisableExternal` verified in
      the UI.

## Limitations and honest notes

- The bridge is not a WAF: it limits size, concurrency, and timeouts, but
  application protection (OAuth, scope, host check, limits) is on the home
  gateway.
- The home public listener runs plain HTTP inside WireGuard; if WireGuard keys
  are compromised, the link is not protected. Guard the keys.
- If the home server is offline, MCP is unavailable (the bridge returns 502).
  This is expected.
- Secrets (stats token, OAuth secret, TOTP secret) are not written to logs and
  are not shown again in the UI.
