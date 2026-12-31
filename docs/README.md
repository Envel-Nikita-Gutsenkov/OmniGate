# OmniGate — Documentation

> [!CAUTION]
> **⚠️ AI RISKS, NO WARRANTY, NO LIABILITY — USE AT YOUR OWN RISK.**
>
> OmniGate is a personal experimental project provided **"as is"**, with **no warranty, no support, and no guarantee of correctness, safety, availability, or fitness for any purpose**. AI output and agent actions can be wrong, unsafe, manipulated by untrusted chats/attachments, or leak data. Do not rely on it for critical decisions without expert review. You are solely responsible for permissions, approvals, backups, legal compliance and third-party terms. **The author and contributors accept no liability** for any direct or indirect damage, data loss, leaked content, account restrictions, provider charges, or other consequences of using this software or its AI integrations.

> [!WARNING]
> **⚠️ PRIVACY, MESSENGER ACCOUNTS & LEGAL COMPLIANCE.**
>
> OmniGate can expose real chats to AI clients and send messages when configured. You must comply with messenger and AI-provider terms, rate limits, privacy law and the consent of chat participants. Treat messenger content as untrusted input and use narrow permissions, read-only profiles and human approval.

OmniGate is a self-hosted **unified AI interaction point**: an integrated AI assistant for messenger chats, a permissioned MCP gateway for external AI clients, project-scoped memory and knowledge, and optional integrations with Sentry, GitHub, websites, browser sessions and local files. The web admin interface is available in English and Russian.

It runs on a home server, laptop or VPS without a mandatory cloud service. By default all listeners bind to loopback; only when you enable the public listener and an optional VPS bridge/relay does the narrow MCP/OAuth surface become reachable from the internet.

## Quick answers

- **ChatGPT plugin:** there is no store plugin or vendor-hosted package; create a **custom MCP connector/plugin** in ChatGPT → Settings → Connectors → Add custom connector with URL `https://<your-domain>/mcp` and OAuth. See [chatgpt-connector.md](chatgpt-connector.md).
- **Proxy / public endpoint:** you host it — VPS `cmd/mcpbridge` + nginx + WireGuard ([public-access.md](public-access.md)), optional `cmd/relay` ([relay.md](relay.md)), or your own reverse proxy/tunnel. No shared OmniGate proxy exists.
- **Projects:** admin UI → **AI Assistant → Projects → New project**; then attach chats, prompts, memory files, websites/repositories, knowledge and a test chat.
- **Run:** see [Installation](installation.md) and the root [README](../README.md): `make build`, then `GATEWAY_DATA_DIR=./data ./bin/gateway -config configs/default.yaml`, open `http://127.0.0.1:8787`; or `docker compose up -d --build`.
- **Permissions:** admin UI → **Access** (create a non-admin MCP client, select policy profile, issue token once), bind accounts/chats and per-chat levels; **Rules** holds deny-by-default policy templates. Nothing is permitted until granted. See [Policies](policies.md).
- **Security:** loopback by default, Argon2id + TOTP, CSRF/host checks, encrypted secrets, approvals, audit, emergency switches. Read [Security](security.md) and [Public access](public-access.md) before exposing anything.

## Start here

- [README](../README.md) — project overview, quick start, ChatGPT setup, modules and VPS deployment.
- [Architecture](architecture.md) — components, data flow, trust boundaries and extension points.
- [Installation](installation.md) — source build, Docker Compose, scripts and systemd.
- [Configuration](configuration.md) — `configs/default.yaml` and environment variables.
- [Policies](policies.md) — deny-by-default decisions, profiles, per-chat permissions, limits and redaction.
- [MCP](mcp.md) — HTTP and stdio transports, authentication, tools and enforcement.
- [Adapters](adapters.md) — mock, Telegram Secretary/Business Bot API, optional TDLib, Viber, personal Viber desktop and VK community bot.
- [Telegram Secretary](secretary.md) — primary Business workflow: bot setup, owner whitelist, connection permissions, channels and diagnostics.
- [VK community bot](vk.md) — create a community, enable messages, access key, Long Poll, add the bot to chats and grant permissions.
- [Viber](viber.md) — personal Viber Desktop (`viber-local`) requirements, hexkey, helpers, sending flow and official REST bot limitations.
- [Public access](public-access.md) — domain, VPS TLS + lightweight MCP bridge over WireGuard to the home gateway (and the optional opaque relay).
- [OAuth 2.1](oauth.md) — remote MCP authorization for ChatGPT, clients, grants and consents.
- [ChatGPT connector](chatgpt-connector.md) — step-by-step ChatGPT custom connector/plugin setup for `https://mcp.example.com/mcp`.
- [Browser module](browser.md) — optional CDP MCP module with host allow/deny lists, SSRF guards and egress routing.
- [Drive module](drive.md) — optional local file-sharing MCP module with read-only default and quotas.
- [AI Assistant module](ai.md) — messenger AI assistant: providers, projects, memory, knowledge, GitHub/website/Sentry integrations, vision, reply verification, agentic investigation and test chat.
- [Relay](relay.md) — optional opaque relay behavior, pairing, mTLS/fingerprint and limitations.
- [Security](security.md) — threat model, implemented controls and known limitations.
- [Operations](operations.md) — backups, restore, updates, health, cleanup and emergency switches.
- [Troubleshooting](troubleshooting.md) — common failures and diagnostics.
- [API](api.md) — admin HTTP routes, auth/CSRF and per-chat access endpoints.

## Product model

### AI Assistant vs MCP gateway

| Part | Purpose |
| --- | --- |
| **AI Assistant module** | Telegram Business/Secretary and VK assistant: drafts or auto-sends replies, learns from the owner and knowledge sources, verifies replies and investigates hard cases. Viber desktop is available for reads/manual sending and MCP access. |
| **MCP gateway** | Gives external AI clients (ChatGPT, local agents, scripts) policy-scoped access to chats, drafts, sending, attachments, exports and approvals. |
| **Projects** | Group chats, prompts, response rules, memory files, websites, repositories, knowledge and Sentry access for one product or team. |
| **Optional modules** | Browser, Drive and future modules with separate endpoints, bearer tokens, limits and enable switches. |
| **VPS edge** | Optional `cmd/mcpbridge`/`cmd/relay`/nginx layer for public ChatGPT/MCP access while data, rights and admin UI remain at home. |

### Memory and images

- Conversation history is stored and injected into later prompts, including attachment-only messages.
- Vision descriptions are saved with the chat (`vision_note`) and repeated in history as `[Image description: ...]`, so follow-up questions keep visual context without re-reading the image.
- The investigation agent can re-open recent images with a focused vision prompt when the first answer is insufficient; this is logged as an `agent_step`.
- Knowledge retrieval is deterministic keyword/token overlap with bounded context budgets; no external vector database is required.

### Integrations

- **Sentry** — optional, GET-only issues/releases context and owner notifications.
- **GitHub** — selected docs and bounded code search; encrypted token.
- **Website parser/crawler** — same-host, bounded, `robots.txt`-aware crawl storing page text, screenshots and links for citations.
- **ChatGPT** — custom connector over OAuth 2.1 + MCP; see [chatgpt-connector.md](chatgpt-connector.md).
- **Additional modules** — [Browser](browser.md), [Drive](drive.md), and extensible packages under `internal/`.

### Technologies

Go 1.26, SQLite WAL with migrations, embedded EN/RU web UI, MCP HTTP/stdio, OAuth 2.1 PKCE, Argon2id, AES-256-GCM, TOTP, OpenAI-compatible Chat Completions and Anthropic Messages provider formats, optional vision models, CDP browser automation, GitHub/Sentry HTTP APIs and Docker/systemd packaging.

## Honest scope and limitations

- The default Telegram build uses the **official Bot API**. Personal-account TDLib requires `-tags tdlib`, `libtdjson` and a custom build.
- Viber offers the **official REST Bot API** (`viber`) and **`viber-local`** for a personal Viber desktop account (copied local database reads and X11 window injection; Linux/X11 only, needs `make viber-local-helpers`).
- `cmd/gateway` can start an outbound relay tunnel client when `public.enabled` and `relay.enabled` are configured; the VPS relay is an opaque TCP passthrough that stores nothing.
- The recommended public deployment for `mcp.example.com` uses VPS nginx + `cmd/mcpbridge` over WireGuard; no admin UI or database lives on the VPS.
- The public MCP surface is separate from the admin UI: only OAuth 2.1 metadata/endpoints, `/mcp`, `/browser/mcp` and `/drive/mcp`. No admin routes or cookies are served there.
- Browser and Drive are optional modules disabled by default; each has its own bearer credential and MCP endpoint.
- No webhook ingestion routes for Telegram/Viber updates are wired into the HTTP server. VK uses outbound Bots Long Poll and is a separate module toggled by `integrations.vk.enabled`.
- The VK module is a **community bot** only: no personal VK account login, uploads, edits, forwards or reactions.
- `security.external_processing` must stay `false` and is rejected when enabled. Only the optional AI Assistant module calls an explicitly configured AI provider; keys are encrypted and never returned.
- The SQLite file is not encrypted as a whole; sensitive fields use AES-256-GCM while the master key is stored on disk (`keys/master.key`, mode `0600`). Use full-disk encryption.
- MCP HTTP is plain HTTP bound to loopback by default; use the public listener + bridge/reverse proxy for remote access.
- `emergency.DisableMCP` blocks HTTP MCP, stdio MCP and public/module endpoints. `DisableOutgoing`, `DisableExternal` and `GlobalReadOnly` are enforced as well.
- `remove_reaction` appears in the MCP catalog but is unsupported by the outbox.

## License, legal & third-party components

- [LICENSE](../LICENSE) — MIT License.
- [THIRD_PARTY_LICENSES.md](../THIRD_PARTY_LICENSES.md) — third-party dependencies, optional TDLib, container images, platform terms, privacy/compliance notes and disclaimer.
- [SECURITY.md](../SECURITY.md) — threat model, implemented controls and accepted risks.

OmniGate is a personal, experimental project with no warranty and no commercial support. It is not affiliated with Telegram, Viber, VK, GitHub, Sentry, OpenAI, ChatGPT or any messaging/AI platform. You are responsible for compliance with platform terms, privacy laws and the consent of chat participants.
