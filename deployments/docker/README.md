# Docker deployments

- `compose.yaml` (repository root) runs the gateway on host loopback:
  `127.0.0.1:8787` (admin UI/API) and `127.0.0.1:8788` (MCP HTTP).
- `compose.relay.yaml` adds the optional opaque relay service.

Both use named volumes (`gateway-data`, `gateway-relay-data`, `relay-data`)
and run as UID/GID `10001` with a read-only root filesystem.

See [docs/installation.md](../../docs/installation.md) and
[docs/operations.md](../../docs/operations.md).
