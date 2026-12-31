# Relay deployment

The relay is an optional standalone VPS service (`cmd/relay`) that forwards
raw TCP traffic over a TLS 1.3 tunnel. It does not store messages, credentials,
keys, or databases and does not terminate application TLS.

Run it directly:

```sh
mkdir -p relay-data && chmod 700 relay-data
GATEWAY_RELAY_PAIRING_TOKEN='<at least 8 characters>' \
  ./bin/relay -public-listen :443 -tunnel-listen :4443 \
  -cert relay-data/relay.crt -key relay-data/relay.key -max-pending 32
```

Or with Compose: `docker compose -f compose.relay.yaml up -d --build`.

With `public.enabled` and `relay.enabled`, `cmd/gateway` starts the outbound
tunnel client to this relay. Full setup and security checklist: [docs/public-access.md](../../docs/public-access.md); flags in [docs/relay.md](../../docs/relay.md).
