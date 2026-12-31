# Relay

The relay is a standalone TCP tunnel broker (`cmd/relay`, `internal/relay`) that lets a gateway that is not directly reachable accept public TCP connections. This file documents what this build actually implements and where its boundaries are.

Related: [Security](security.md), [Operations](operations.md), [Troubleshooting](troubleshooting.md), [Architecture](architecture.md), [Configuration](configuration.md).

## Architecture

Two listeners run in the same `cmd/relay` process:

| Listener | Flag | Default | Behavior |
| --- | --- | --- | --- |
| Public | `-public-listen` | `:443` | Raw TCP passthrough. Accepted connections wait for a tunnel and are bridged byte-for-byte. |
| Tunnel | `-tunnel-listen` | `:4443` | TLS 1.3 listener for gateway tunnel clients. It terminates only this tunnel TLS. |

Flow:

1. A tunnel client (for example the `internal/relay` client library) connects to the tunnel listener.
2. The TLS handshake completes. If `-client-fingerprint` is configured, the client certificate SHA-256 must match the pin.
3. The client sends one line `PAIR <token>\n` (maximum 256 bytes). The relay compares SHA-256 hashes of the token in constant time and replies `OK\n`. Any mismatch or malformed line closes the connection. There is no pairing-attempt lockout. Handshake deadline is hard-coded to 10 seconds.
4. Authenticated tunnel connections are pooled with capacity `-max-pending` (default 32). If the pool is full, new tunnel connections are closed.
5. A public TCP connection waits up to 10 seconds for a pooled tunnel. If none is available the public connection is closed. Otherwise the relay bridges both directions, including half-close. The pairing timeout is hard-coded (not a flag).

The relay is an opaque byte pipe:

- It does not parse application protocols and does not terminate application TLS. Public traffic bytes pass through the tunnel unchanged (the relay only wraps the tunnel leg in its own TLS).
- It stores no messages, credentials, accounts, or database. It persists only its own certificate and key files.
- It necessarily sees connection metadata: client/public IP addresses, ports, connection timing, and traffic volume.
- `IdleKeepalive` exists in the server config (default 60s) but is currently unused.

## Certificate helper (`internal/relay/cert.go`)

`EnsureSelfSigned` generates an ECDSA P-256 self-signed certificate when the configured cert/key pair does not both exist:

- Validity: 365 days.
- Default hosts include `localhost`, `127.0.0.1`, plus the tunnel host.
- Files are written with mode `0600`. The parent directory must already exist.
- If both files exist, they are loaded as-is.

The tunnel listener uses TLS minimum version 1.3.

Fingerprints are SHA-256 of the first DER certificate, printed and matched as 64 lowercase hex characters **without colons**.

## `cmd/relay` flags and environment

| Flag | Default | Notes |
| --- | --- | --- |
| `-public-listen` | `:443` | Raw TCP public listener. |
| `-tunnel-listen` | `:4443` | TLS tunnel listener. |
| `-cert` | `relay-data/relay.crt` | Generated if missing (parent dir must exist). |
| `-key` | `relay-data/relay.key` | Generated if missing (mode `0600`). |
| `-pairing-token` | `$GATEWAY_RELAY_PAIRING_TOKEN` | Required. Minimum 8 characters. Missing gives `-pairing-token or GATEWAY_RELAY_PAIRING_TOKEN is required`. |
| `-client-fingerprint` | `$GATEWAY_RELAY_FINGERPRINT` | Optional. SHA-256 pin of the gateway client certificate (64 hex, no colons). When set, a client certificate is required and pinned. |
| `-max-pending` | `32` | Capacity of the authenticated tunnel pool. |

Startup logs are JSON on stderr. The `relay listening` log line includes `public`, `tunnel`, `cert_fingerprint`, and `client_cert_required`.

Client certificate pinning is exact leaf-certificate pinning: there is **no CA chain validation**. The server sets no `ClientAuth` CA and checks only the configured SHA-256.

## Client library (`internal/relay` client)

`ClientConfig`:

| Field | Required | Default | Notes |
| --- | --- | --- | --- |
| `Endpoint` | yes | | Relay tunnel address. |
| `LocalAddr` | yes | | Local gateway address to bridge to. |
| `Token` | yes | | Pairing token, minimum 8 characters. |
| `Fingerprint` | yes | | SHA-256 pin of the relay certificate (64 hex, no colons). |
| `ClientCert`, `ClientKey` | no | | Both must be set to present a client certificate. |
| `Workers` | no | `8` | Concurrent tunnel workers. |
| `RetryInterval` | no | `2s` | Reconnect delay. |
| `DialTimeout` | no | `15s` | Dial timeout. |
| `ServerName` | no | | Optional TLS server name. |

Client behavior:

- Dial the relay with TLS minimum 1.3, `InsecureSkipVerify: true`, and a `VerifyPeerCertificate` callback that requires an exact SHA-256 match of the relay certificate. There is no CA validation.
- Send `PAIR <token>\n` and require `OK\n`.
- Wait for the first byte of public traffic before dialing `LocalAddr`.
- Forward the first byte and then bridge both directions.
- Reconnect after `RetryInterval` on failure or close. `Run(ctx)` closes tracked connections on cancellation.

## Gateway configuration and environment

The gateway config has a `relay:` block:

```yaml
relay:
  enabled: false
  endpoint: ""
  domain: ""
  tunnel_secret: ""
  pairing_token: ""
  cert_fingerprint: ""
  listen_addr: ""
  public_addr: ""
  data_dir: ""
```

Environment overrides:

- `GATEWAY_RELAY_ENABLED`
- `GATEWAY_RELAY_ENDPOINT`
- `GATEWAY_RELAY_DOMAIN`
- `GATEWAY_RELAY_TUNNEL_SECRET`
- `GATEWAY_RELAY_PAIRING_TOKEN`
- `GATEWAY_RELAY_FINGERPRINT`

Secret relay fields are excluded from JSON (`json:"-"`). `Config.Redacted()` strips `relay.tunnel_secret`, `relay.pairing_token`, and `mcp.stdio_token` from API and CLI output.

`server.mode` accepts `local`, `private_network`, and `relay`. `tunnel_secret` is not used by the relay server in this build.

### Gateway wiring

When `public.enabled: true` and `relay.enabled: true`, `cmd/gateway` starts the outbound `internal/relay` client using `relay.endpoint`, `relay.pairing_token`, and `relay.cert_fingerprint`, and bridges the public listener (`public.listen_addr`) through the relay. Missing public enabled, endpoint, pairing token, or fingerprint is a startup error. `config.Validate()` checks that `oauth.enabled` requires `public.enabled` + `public.url`, and that public TLS cert/key are supplied as a pair. See [Public access](public-access.md) and [OAuth](oauth.md) for the full setup.

## Running with `compose.relay.yaml`

`compose.relay.yaml` defines two services: `relay` (built from `Dockerfile.relay`) and `gateway` (built from the normal gateway Dockerfile using `configs/relay-gateway.yaml`).

Setup:

```sh
cp .env.example .env
# Set GATEWAY_RELAY_PAIRING_TOKEN (minimum 8 characters) and optionally GATEWAY_RELAY_FINGERPRINT
docker compose -f compose.relay.yaml up -d --build
```

Relay service:

- Builds from `Dockerfile.relay`.
- Runs as user `10001:10001`, read-only root filesystem, `tmpfs` `/tmp` 8m, `cap_drop: ALL`, `no-new-privileges`.
- Named volume `relay-data:/relay-data`.
- Ports `${RELAY_PUBLIC_PORT:-443}:443` and `${RELAY_TUNNEL_PORT:-4443}:4443`.
- Command flags set `:443`, `:4443`, cert/key under `/relay-data`, `-max-pending 32`; token comes from `GATEWAY_RELAY_PAIRING_TOKEN` (required via `${...:?}`).
- Healthcheck: `nc -z 127.0.0.1 4443`.
- Limits: memory 64m, pids 128.

Gateway service:

- Depends on relay being healthy.
- Named volume `gateway-relay-data:/data`.
- Mounts `./configs/relay-gateway.yaml` read-only and `./gateway-tls:/data/tls` read-only.
- Publishes admin/MCP ports on host loopback (`127.0.0.1:8787`, `127.0.0.1:8788`).
- Sets relay config through environment (`GATEWAY_RELAY_ENABLED`, `GATEWAY_RELAY_ENDPOINT` default `relay:4443`, token, fingerprint, tunnel secret) and TLS env.
- Runs as user `10001`, healthcheck `gateway-cli health -url http://127.0.0.1:8787`.
- Limits: memory 256m, pids 256.

Note on `GATEWAY_RELAY_FINGERPRINT`: the same variable name is passed to both services, but the two pins are different things. On the relay it is `-client-fingerprint` (the expected SHA-256 of the gateway's **client** certificate, optional). On the gateway it is `relay.cert_fingerprint` (the expected SHA-256 of the **relay** certificate, required for the tunnel). Use distinct values where both are enabled; the gateway pin must be the relay's logged `cert_fingerprint`.

## `Dockerfile.relay`

- Build stage: `golang:1.26-alpine`, `CGO_ENABLED=0`, static stripped `relay` binary.
- Runtime: alpine 3.22 with `ca-certificates` and `netcat-openbsd` (for the healthcheck).
- User/group 10001, `/relay-data` created `0700` owned by 10001, declared `VOLUME /relay-data`.
- `EXPOSE 443 4443`.
- Healthcheck: `nc -z 127.0.0.1 4443`.
- Entrypoint is the relay binary. The default `CMD` includes listener/cert/key flags but **not** the pairing token flag, so a direct `docker run` must supply `GATEWAY_RELAY_PAIRING_TOKEN` or explicit `-pairing-token`; `compose.relay.yaml` supplies the environment variable.

## Running locally

Direct run from source (create the cert directory first; the relay does not create its parent directory):

```sh
mkdir -p relay-data && chmod 700 relay-data
GATEWAY_RELAY_PAIRING_TOKEN=<at-least-8-chars> \
  go run ./cmd/relay -public-listen :8443 -tunnel-listen :8444 \
  -cert relay-data/relay.crt -key relay-data/relay.key -max-pending 32
```

The relay logs the certificate fingerprint at startup; clients must pin that value.
