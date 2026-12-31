# Connect ChatGPT to OmniGate (5-minute guide)

> [!CAUTION]
> **USE AT YOUR OWN RISK.** ChatGPT and connected agents can make mistakes, obey
> untrusted content, or take unintended actions. Grant only the permissions you
> need, prefer read-only policies and approvals, and review output. **The author
> accepts no liability** for AI-generated answers, actions, leaked data, account
> restrictions, provider charges or other consequences.

**No marketplace plugin is needed.** ChatGPT connects through a **custom MCP
connector** that points to your own OmniGate URL. The proxy/public endpoint is
also yours: use the lightweight VPS bridge in [public-access.md](public-access.md),
your own reverse proxy, or a tunnel. There is no shared OmniGate proxy.

## You need

1. A public HTTPS URL with valid TLS, for example `https://mcp.example.com`.
2. OmniGate reachable from that URL with public MCP + OAuth enabled. If you do
   not have a public URL yet, follow [public-access.md](public-access.md) first.
3. An ordinary (non-admin) **MCP client** in OmniGate with the permissions and
   chats you want to expose. Nothing is granted by default.

## Step 1. Start OmniGate

If you have not installed it yet, the fastest path is Docker on the machine that
will hold OmniGate:

```sh
cp .env.example .env
docker compose up -d --build
```

Open `http://127.0.0.1:8787`, create the administrator and add your messenger
accounts. For a public ChatGPT connection, enable the `public` and `oauth`
settings described in [public-access.md](public-access.md). Security
details and alternative installs are in [installation.md](installation.md) and
[security.md](security.md).

## Step 2. Create an MCP client

In the OmniGate admin UI open **Access → Create client**:

- give it a recognizable name, for example `chatgpt`;
- choose a policy profile (start with `READ_ONLY`);
- save the generated bearer token (it is shown once; ChatGPT uses OAuth, but the
  client identity and policy are what it will be bound to).

You do **not** need to create an OAuth client manually — with dynamic client
registration enabled ChatGPT registers itself.

## Step 3. Connect ChatGPT

In ChatGPT open **Settings → Connectors** (wording may vary by version/plan) and
choose **Add custom connector**:

| Field | Value |
| --- | --- |
| Name | `OmniGate` |
| URL | `https://mcp.example.com/mcp` |
| Authentication | `OAuth` |

Click **Connect**. OmniGate asks you to sign in as admin (plus TOTP if enabled),
then choose the **MCP client** to bind to this grant. Select the client from
Step 2, click **Approve**, and return to ChatGPT.

If ChatGPT asks for OAuth endpoints manually:

- Authorization URL: `https://mcp.example.com/oauth/authorize`
- Token URL: `https://mcp.example.com/oauth/token`
- Scope: `mcp`
- Client authentication: `none` (PKCE S256)

The detailed OAuth flow, manual clients and dynamic registration policy are in
[oauth.md](oauth.md).

## Step 4. Verify

Ask ChatGPT to list OmniGate tools — you should see the MCP tool catalog. In
OmniGate, the **Public access → OAuth grants / OAuth clients** area shows the
grant and lets you revoke it. Revoking the grant or disabling/deleting the bound
MCP client immediately stops access.

If ChatGPT shows no tools:

1. Disconnect and reconnect the connector (ChatGPT caches the tool list and
   OAuth metadata).
2. Check that the bound MCP client is enabled and has the expected permissions
   and chats.
3. Check the OmniGate logs and the OAuth grant status.

## Common fixes

| Symptom | Check |
| --- | --- |
| 404 or someone else's site at the URL | DNS/nginx points to the wrong virtual host, or `/.well-known/oauth-*`, `/oauth/*`, `/mcp` are not proxied. |
| `401` on `/mcp` | Missing or expired bearer token; normal challenge is `WWW-Authenticate: Bearer ...`. |
| `421 Misdirected Request` | The proxy must preserve `Host: mcp.example.com`. |
| `502` from the bridge | Home gateway is unreachable over WireGuard or the public listener is not running. |
| `redirect_uri` rejected | The redirect URI must match exactly; delete and recreate the connector, or fix the manual OAuth client. |
| Login/consent rejected | Wrong admin password/TOTP or rate limit; refresh the consent page and try again. |
| Empty client list on consent | Create a non-admin MCP client under **Access → Create client**, then refresh. |

Do not paste secrets (`bridge.env`, `.env`, OAuth secrets, TOTP, bearer tokens)
into chat or logs. For deeper diagnostics see [public-access.md](public-access.md)
and [oauth.md](oauth.md).
