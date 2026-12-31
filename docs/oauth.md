# OAuth 2.1 for external MCP clients

OmniGate implements an Authorization Server for MCP clients (ChatGPT and
others) compatible with OAuth 2.1 / MCP Authorization:

- Authorization Code + **PKCE S256** (required);
- Dynamic Client Registration (RFC 7591), disableable;
- refresh tokens with **rotation** and **reuse detection** (reusing an old
  refresh token revokes the whole token family);
- bearer access token `pgo_at_…`, audience = `<issuer>/mcp`;
- metadata at `/.well-known/oauth-protected-resource` and
  `/.well-known/oauth-authorization-server`;
- a consent page requiring admin login + TOTP/recovery and binding to a
  non-admin OmniGate MCP client;
- the only supported scope is `mcp`; any other scope is rejected.

> In the reference deployment, `mcp.example.com` is reachable through a VPS
> bridge over WireGuard (see [public-access.md](public-access.md)).

All tokens, codes, and client secrets are stored in SQLite **only as SHA-256
hashes**; plaintext is shown once.

## Endpoints

The issuer is `public.url` (for example `https://gateway.example.com`).

| Method | Path | Purpose |
|---|---|---|
| GET | `/.well-known/oauth-protected-resource` and `.../mcp` | RFC 9728 metadata |
| GET | `/.well-known/oauth-authorization-server` | RFC 8414 metadata |
| POST | `/oauth/register` | Dynamic Client Registration (if enabled) |
| GET/POST | `/oauth/authorize` | consent page and code issuance |
| POST | `/oauth/token` | `authorization_code` and `refresh_token` |
| POST | `/oauth/revoke` | RFC 7009 token revocation |
| POST | `/mcp` | MCP endpoint (OAuth `pgo_at_` or `pgw_` token) |

## Connecting ChatGPT

1. In `configs/default.yaml`:
   ```yaml
   public:
     enabled: true
     listen_addr: "127.0.0.1:8789"
     url: "https://mcp.example.com"
     host: "mcp.example.com"
     tls_cert_file: ""          # TLS terminates on VPS nginx or the bridge
     tls_key_file: ""
   oauth:
     enabled: true
     allow_dynamic_registration: true
     require_mfa: false         # enable after configuring TOTP
     access_token_minutes: 60
     refresh_token_days: 30
     code_minutes: 5
   ```
2. Start the gateway (see [public-access.md](public-access.md)).
3. In ChatGPT: Settings → Connectors → Add custom connector → URL
   `https://mcp.example.com/mcp`. ChatGPT reads the metadata and registers via
   DCR.
4. The OmniGate "Authorize access" page opens. Enter the admin login and
   TOTP/recovery code, select the **bound MCP client**, and click Approve. If a
   suitable ordinary (non-admin) MCP client already exists (for example
   `local-agent`), just select it — nothing needs to be created. If the list is
   empty: OmniGate admin UI → Access → Create client, choose a name and policy
   profile, save, and refresh the consent page. You do not need to create an
   OAuth client manually: with DCR enabled ChatGPT registers itself.
5. Done: ChatGPT receives an access token; the admin UI's Public access tab
   (OAuth clients / OAuth grants / Consents) shows the client, issued tokens,
   and consents, and lets you revoke them.

> **Why a bound MCP client?** An OAuth token grants no rights by itself: the
> consent binds it to a specific OmniGate MCP client, so policies, allowed
> chats, and audit remain under your control. If the client is disabled or
> deleted, the token stops working.

## Manual client registration

Use this **only when DCR is disabled** (`allow_dynamic_registration: false`).
With DCR enabled, you do not need to create an OAuth client — ChatGPT registers
itself. Admin UI section: Public access → OAuth clients.

- create a client: name and list of **exact** redirect URIs (no wildcards);
- obtain `client_id` and `client_secret` (the secret is shown once);
- use them in your OAuth client.

Clients may be public (`token_endpoint_auth_method=none`, no secret; PKCE is
still required) or confidential (Basic or form auth).

## Implementation security

- `state` is kept by the OAuth client; OmniGate returns it in the redirect.
- Redirect URIs are compared exactly against registered values (only
  `https://` or `http://localhost`/loopback, no wildcards).
- PKCE: `code_challenge_method` must be `S256`; challenge/verifier are checked
  per RFC 7636 with constant-time comparison.
- **Scope:** only `mcp` is supported. An authorize request with any other scope
  (`admin`, `openid`, `mcp admin`, ...) is rejected with "Only the 'mcp' scope is
  supported". `CreateAuthorizationCode` normalizes an empty scope to `mcp`, and
  `AuthenticateToken` additionally verifies that the token carries scope `mcp`.
- Codes are single-use and short-lived (`code_minutes`, default 5).
- Access/refresh TTLs are capped (24 hours / 365 days).
- Refresh rotation: a successful refresh revokes the old refresh token and
  issues a new pair; reusing an already-used refresh token revokes the whole
  token family.
- Consent: every entry to `/oauth/authorize` requires re-confirming consent with
  admin login (and TOTP/recovery if TOTP is enabled or `oauth.require_mfa: true`);
  a stored consent records the OAuth-client-to-MCP-client binding and is updated
  on confirmation. Deleting a consent in the admin UI removes the record but
  does not prevent a new login — a new consent is created after re-confirmation.
- **Consent form CSRF:** the hidden token is HMAC-SHA256 with a timestamp and a
  random nonce in the `pgw_consent_csrf` cookie (valid 15 minutes). The HMAC key
  is stored in `data/consent_csrf.key` (mode 0600) and survives gateway
  restarts. If the browser sent the cookie, the nonce in the token must match
  it; if the cookie is lost/blocked (for example in a ChatGPT webview), the
  token is still accepted on same-origin submission (`Origin`/`Referer` are
  checked, or `Sec-Fetch-Site: same-origin` when they are absent). The cookie is
  reused across GETs, so a second tab or prefetch does not invalidate an already
  open form. On an error (wrong password, 429, empty client list) the form gets
  a fresh token, so a retry does not hit "Security check failed". The CSP
  `form-action` allows `'self'` and the exact origin of the validated
  `redirect_uri` (for example `https://chatgpt.com`): this is checked by the
  browser both for the redirect after a successful form submission, so the
  return to ChatGPT is not blocked.
- Dynamic Client Registration is bounded: at most 100 dynamic clients; beyond
  that `/oauth/register` returns an error. Expired codes and tokens are removed
  periodically (`CleanupExpired`).
- Per-IP limits (`X-Real-IP`/`X-Forwarded-For` are honored only from addresses
  listed in `public.trusted_proxies`, loopback by default): `/mcp` — 240/min,
  `GET /oauth/authorize` — 60/min, `POST /oauth/authorize` — 30/5 min,
  `/oauth/register` — 20/5 min and 30/hour globally, `/oauth/token` and
  `/oauth/revoke` — 120/min. Exceeding a limit returns `429` + `Retry-After` at
  the application level. On the VPS nginx adds its own per-IP limits (`/mcp`
  10 r/s burst 30, consent 30 r/m burst 15, token/revoke 60 r/m, register 6
  r/m).
- **Consent admin password brute-force protection:** after 5 failures from one
  IP an exponential backoff applies (15 s → 30 s → … → 15 min); after 100
  failures globally a separate backoff applies. `429` + `Retry-After` is
  returned before the password is checked. A successful login resets the
  counters. The key tables are bounded (4096 IPs), so memory does not grow
  without limit. There is no IP allowlist for ChatGPT: every egress IP gets its
  own independent bucket, so the service can connect from any address.
- Boundary formulas/tests: `internal/publicapi/security_math_test.go`
  (rate limiter invariants, backoff sequence, upper bound on attempts per
  hour/day/week, table size cap). Details in
  [security.md](security.md) and [public-access.md](public-access.md).
- `verifyAdmin` requires TOTP if TOTP is enabled for the admin, if
  `oauth.require_mfa: true` (or env `GATEWAY_OAUTH_REQUIRE_MFA=1`), or if
  `security.require_mfa` is enabled. Enabling TOTP and `require_mfa: true` is
  recommended.
- OAuth responses include `Cache-Control: no-store` and `Pragma: no-cache`.
- The consent page is served with CSP `default-src 'none'; style-src
  'unsafe-inline'; form-action 'self'` — no inline JS.
- All events (client creation, grant issuance/revocation, consent changes) are
  written to the audit log without secrets.

## Admin UI management

There are two different tabs, easily confused:

- **Access** — ordinary (non-admin) OmniGate MCP clients: name, policy
  profile, per-chat access, and binding an OAuth grant on the consent page.
- **Public access** — the external surface and OAuth:
  - **Public access status**: whether public/oauth are enabled, issuer,
    metadata URLs, copy buttons.
  - **OAuth clients**: DCR clients (for example ChatGPT) and manual OAuth
    clients: create/disable/delete, revoke all.
  - **OAuth grants**: list of access/refresh tokens (without values) and
    revocation one by one.
  - **Consents**: view and delete.

`/api/*` is never exposed publicly: the admin UI runs only on `127.0.0.1:8787`
or behind VPN/SSH.

## Emergency actions

- Compromised refresh token → OAuth grants → Revoke, or OAuth clients → Revoke
  all.
- Compromised client secret → delete the client and create a new one.
- Need to cut off all external access immediately → enable `DisableMCP` or
  `DisableExternal` in emergency mode, or stop the gateway.
- Disabled bound MCP client → all of its OAuth tokens stop working immediately.

## Limitations

- OmniGate is a personal authorization server for a single administrator; there
  are no full user accounts or roles.
- Access token revocation takes effect immediately (checked in the database on
  every request); refresh token revocation is also immediate.
- Dynamic registration is open to anyone with network access to
  `/oauth/register` (rate-limited). If you do not need ChatGPT/DCR, disable
  `allow_dynamic_registration` and create clients manually. Even with DCR open,
  access is only granted after an admin logs in and selects a bound client on
  the consent page.
