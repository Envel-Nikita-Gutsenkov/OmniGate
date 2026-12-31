<div align="center">
  <img src="docs/assets/logo.svg" alt="OmniGate Logo" width="120" />
  <h1>OmniGate</h1>
  <p><b>Self-hosted AI hub for messengers, projects, knowledge and MCP clients.</b></p>
  <p>
    <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go"></a>
    <a href="https://sqlite.org/"><img src="https://img.shields.io/badge/SQLite-WAL-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite"></a>
    <a href="https://modelcontextprotocol.io/"><img src="https://img.shields.io/badge/MCP-HTTP%20%2B%20stdio-6E56CF?style=flat-square" alt="MCP"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=flat-square" alt="MIT License"></a>
  </p>
</div>

> [!CAUTION]
> **⚠️ AI RISKS, NO WARRANTY, NO LIABILITY — USE AT YOUR OWN RISK.**
> OmniGate is a personal experimental project provided **"as is"**, without warranty, support or fitness guarantees. AI can produce wrong answers, leak data, ignore instructions, call unintended tools or send unintended messages. Do not use it for critical decisions without expert review. You are responsible for permissions, approvals, backups, legal compliance and third-party terms. **The author and contributors accept no liability** for any direct or indirect loss, leaked data, account bans, provider charges or other damage.

> [!WARNING]
> **⚠️ MESSENGER ACCOUNTS, PRIVACY & LEGAL COMPLIANCE.**
> OmniGate can expose real conversations to AI clients and send messages when configured to do so. You must comply with Telegram/Viber/VK and AI-provider terms, rate limits, privacy laws and the consent of people in your chats. Treat messenger content as untrusted input and use narrow permissions, `READ_ONLY` policies, redaction and human approval for outgoing actions.

## Fast start

Docker:

```sh
cp .env.example .env
docker compose up -d --build
# open http://127.0.0.1:8787 and create the admin
```

Without Docker (Go 1.26, C compiler, GNU Make):

```sh
make build
mkdir -p data && chmod 700 data
GATEWAY_DATA_DIR=./data ./bin/gateway -config configs/default.yaml
```

Open `http://127.0.0.1:8787`. On the first launch there are **no default credentials**: create the administrator username and password (at least 10 characters) in the setup form, then use them to sign in. Add an account and an MCP client under **Access**. See [Installation](docs/installation.md) for details.

## Quick answers

| Question | Answer |
| --- | --- |
| **Where do I get the ChatGPT plugin?** | There is no marketplace package. ChatGPT uses a **custom MCP connector** that you create: **ChatGPT → Settings → Connectors → Add custom connector**, URL `https://<your-domain>/mcp`, authentication **OAuth**. Your OmniGate server is the backend. See [ChatGPT connector](docs/chatgpt-connector.md). |
| **Where is the proxy / public URL?** | You host it. Use the optional `cmd/mcpbridge` + nginx + WireGuard setup in [Public access](docs/public-access.md), `cmd/relay` in [Relay](docs/relay.md), or your own reverse proxy/tunnel. OmniGate does not provide a shared proxy. |
| **Where are projects?** | Admin UI → **AI Assistant → Projects → New project**. A project groups chats, prompts, memory files, knowledge, websites/repositories, response rules and a test chat. |
| **How do I grant permissions?** | Admin UI → **Access**: create an MCP client, choose its policy profile and bind allowed accounts/chats with per-chat levels. Project membership adds memory/knowledge scope. Nothing is allowed until granted. See [Policies](docs/policies.md). |
| **How do I set up Telegram Secretary?** | Create a bot in @BotFather, open **Accounts → Telegram Secretary**, paste the token and owner user ID whitelist, then connect the bot in Telegram **Settings → Business / Chat Automation**. See [Telegram Secretary](docs/secretary.md). |
| **How do I connect VK?** | Create a VK community, enable **Community messages**, create an access key, enable **Bots Long Poll API**, add the community to the chat and connect it in **Accounts → VK bot**. See [VK](docs/vk.md). |
| **How do I connect Viber?** | Use **Accounts → Personal Viber** (`viber-local`): Linux/X11, running Viber Desktop, `make viber-local-helpers` and the 64-hex database key. The official REST bot is limited to sending text. See [Viber](docs/viber.md). |
| **Which AI models and providers can I use?** | Any provider with an OpenAI-compatible or Anthropic-compatible API, including a local/self-hosted server: set the Base URL, API key and model name as free text, or chain up to 8 providers with automatic failover. There is no vendor lock-in; see [AI Assistant](docs/ai.md#providers). |
| **Which MCP clients work?** | Any MCP-compatible client: ChatGPT custom connectors, Claude, IDE/CLI agents, local agents and your own scripts. Use streamable HTTP (`POST /mcp`) or stdio (`gateway -mcp-stdio`); see [MCP](docs/mcp.md). |
| **What systems does it run on?** | Linux (native binary or Docker), or the Linux container image on any Docker host. See [Platforms](#platforms-and-deployment). |
| **Is public access safe?** | Only when enabled deliberately with TLS, narrow policies, approvals, audit and admin TOTP. Read [Security](docs/security.md) and [Public access](docs/public-access.md) before exposing anything. |

## What is OmniGate?

OmniGate is one self-hosted place for AI assistants, messenger accounts, projects and developer tools. It combines:

1. **An integrated AI assistant for messengers** — primarily **Telegram Business/Secretary** (approval, auto-reply and learning modes), plus VK community chats and Viber connectors. It uses conversation history, image descriptions, owner memory, project knowledge and an investigation agent.
2. **A permissioned MCP gateway** — connects ChatGPT, local agents and scripts to chats, files, browser sessions and knowledge through policies, approvals and audit.

Both parts share one SQLite database, project model, permissions, encrypted secrets and web admin UI. No data goes to an AI provider unless the optional AI module is enabled and configured.

## Connect everything over MCP

OmniGate is an **open MCP hub**, not a closed plugin ecosystem. Every capability is exposed as standard [Model Context Protocol](https://modelcontextprotocol.io/) tools, so you can connect **any MCP client** you prefer:

- **Any client** — ChatGPT custom connectors over OAuth 2.1, Claude, IDE/CLI coding agents, desktop agents or your own scripts. Clients do not need to know anything about OmniGate; they only need MCP.
- **Two transports** — streamable HTTP (`POST /mcp`) for remote and local HTTP clients, and stdio (`gateway -mcp-stdio`) for clients that spawn a child process.
- **One tool catalog for chats, projects, files, browser and knowledge** — messenger accounts and chats, drafts and approved sending, attachments and exports, projects, memory, knowledge search, GitHub, Sentry and FortenLog context.
- **Optional modules with their own endpoints** — Browser (`/browser/mcp`) and Drive (`/drive/mcp`), each with a separate bearer token and limits, so a client can use them without getting messenger access.
- **Deny-by-default, not all-or-nothing** — each MCP client has a policy profile, allowed accounts/chats and per-chat levels; outgoing actions can require approval, and everything is audited.

See [MCP](docs/mcp.md), [Policies](docs/policies.md), [Browser](docs/browser.md) and [Drive](docs/drive.md).

## Your model, your provider, your rules

You are not tied to a single AI vendor or cloud:

- **Any OpenAI-compatible or Anthropic-compatible provider** — the AI Assistant speaks both formats. Presets for Command Code and OpenCode are included, and `openai-compatible` accepts **any Base URL** and **any model name**, including local models behind an OpenAI-compatible server such as Ollama, LM Studio, vLLM or LiteLLM.
- **Free-text models and chains** — primary, fallback and up to 8 chain providers with automatic failover; model fields accept any value and can list provider models via `/models`.
- **Optional AI** — the AI module is off by default. Without it OmniGate is a permissioned MCP gateway only and makes no external AI calls.
- **Self-hosted by default** — data stays in your local SQLite database and files; public access is an explicit opt-in.
- **Extensible** — add adapters, MCP tools, AI providers or UI screens in the Go source; nothing is locked behind a proprietary service.

See [AI Assistant](docs/ai.md) for provider settings, vision, verification and the investigation agent.

## Platforms and deployment

| Platform | Support |
| --- | --- |
| **Linux** | Primary target: native binary built from source (or `scripts/install.sh`), plus the provided Docker Compose files and systemd units. |
| **Docker / container** | Linux container image (`Dockerfile`, `Dockerfile.bridge`, `Dockerfile.relay`) for Docker Engine and Docker Compose; runs on any Linux host and on Docker Desktop hosts (Linux containers). The gateway also builds with plain OCI tooling from the same Dockerfiles. |
| **macOS / Windows** | Use the Linux container via Docker Desktop, or build the Go binary from source. Only Linux is fully documented and tested; Linux-only features do not work natively there (see below). |
| **VPS / remote host** | Any Linux VPS for the optional public edge: `cmd/mcpbridge` + nginx + WireGuard or `cmd/relay`; the database and admin UI can stay at home. |
| **Local home server / laptop** | Linux with Go 1.26 + C compiler + GNU Make, or Docker Compose. |

Platform-specific details:

- **`viber-local`** requires Linux with X11 or XWayland, the Viber desktop app and native helpers built with Qt6/X11.
- **Browser module** works with local Chromium/Chrome or any external CDP-compatible browser. Its `egress_mode: direct` with `direct_interface` uses Linux `SO_BINDTODEVICE`; on Docker use the bundled `egress-proxy` sidecar. The standard image does not bundle Chromium, so in a container either use an external CDP browser or extend the image.
- **Drive module** shares any local folder as a relative-path MCP drive. It uses POSIX-style relative paths in the virtual drive (backslashes are rejected), and hides dotfiles and symlinks.
- **Relay/egress proxy** binaries are small and static; the gateway binary uses cgo for SQLite, so source builds need a C compiler and the container image includes musl/gcc at build time.
- **Encrypted SQLite storage** is a single local file (`gateway.db`) plus `keys/master.key`; back it up and restore it portably across hosts.

## Main features

### Telegram Secretary (primary messenger workflow)

- Connect a Telegram bot to Business/Chat Automation; configure chats, reply permission and owner whitelist in **Accounts → Telegram Secretary**.
- Use `approval` (draft waits for confirmation), `auto` (send by rules) or `learn` (no replies) per chat. Inline Approve/Reject buttons work in Telegram.
- Connected chats and channels are stored locally; channels require the bot to be added as an administrator and approved in OmniGate.
- Full instructions, permissions and diagnostics: [docs/secretary.md](docs/secretary.md).

### AI assistant

- Optional module, disabled by default. Supports Command Code, OpenCode Go/Console and OpenAI-compatible providers with fallback chains and per-provider usage stats.
- Per-chat modes, triggers, owner memories, style profiles, project memory files and shared group knowledge.
- Vision: images are described once, the description is kept in the conversation and used in later replies; the investigation agent can reopen recent images when needed.
- Reply verification before sending, a bounded investigation agent (knowledge, GitHub, website, chat history, Sentry, FortenLog, UI map), and a dry-run test chat.

### Projects, rights and memory

- **Projects** group chats, prompts, rules, memory files, websites/repositories and knowledge.
- **Deny-by-default policies** with profiles (`READ_ONLY`, `PERSONAL_ASSISTANT`, `TRUSTED_CLIENT`, `LOCKDOWN`, `CUSTOM`) and per-chat levels (`read_only`, `read_write`, `none`, `custom`).
- Human approval and an outbox bind outgoing actions to the payload hash; approvals are single-use and expire.
- API keys, bot tokens and GitHub/Sentry/FortenLog tokens are stored encrypted and never returned in plaintext.

### Integrations and extension points

- **Sentry** (optional, read-only) — latest issues/releases become assistant context and agent findings.
- **FortenLog** (optional, read-only) — [FortenLog](https://github.com/Envel-Nikita-Gutsenkov/FortenLog) projects, releases, issues and events become assistant context and agent findings; links are configurable.
- **GitHub repositories** — selected docs and bounded code search feed the assistant and agent.
- **Website parser** — bounded same-host crawling with `robots.txt` and public-address checks; stores text, screenshots and links.
- **MCP server** — streamable HTTP and stdio, client bearer tokens, tools for chats, drafts, sending, attachments, exports, approvals and introspection.
- **Optional MCP modules** — Browser (CDP) and Drive with separate endpoints, tokens and limits. Both are **universal**: any external MCP client can call them, the browser module works with local Chromium/Chrome or any standard CDP-compatible browser, and the Drive module shares any chosen local folder with extension and quota limits.
- **Extensible codebase** — add adapters in `internal/adapters`, MCP tools in `internal/mcp`, AI providers/sources in `internal/ai` and `internal/assistant`, API routes in `internal/api` and UI screens in `web/`.
- **VPS edge component** — run `cmd/mcpbridge` + nginx + WireGuard on a VPS to expose only `/mcp`, `/oauth/*` and OAuth discovery while keeping the database, admin UI and keys at home. `cmd/relay` is an alternative tunnel. See [Public access](docs/public-access.md), [Relay](docs/relay.md), [Browser](docs/browser.md) and [Drive](docs/drive.md).

### Technologies

- Go 1.26 single binary, SQLite (WAL) with automatic migrations.
- MCP over streamable HTTP and stdio; OAuth 2.1 authorization code + PKCE for ChatGPT.
- Argon2id admin passwords, AES-256-GCM encrypted secrets, optional TOTP, CSRF and strict host/origin checks.
- OpenAI-compatible and Anthropic-compatible provider formats; optional vision models.
- Deterministic keyword/token-overlap knowledge retrieval without an external vector database.
- Embedded web UI (vanilla HTML/CSS/JS, English/Russian), Docker Compose and systemd files.

## Connect ChatGPT

1. Publish the MCP endpoint, e.g. `https://mcp.example.com/mcp`, using [Public access](docs/public-access.md) or your own reverse proxy.
2. Enable `public` and `oauth` in config; see [docs/chatgpt-connector.md](docs/chatgpt-connector.md) for the minimal config.
3. Create a non-admin **MCP client** in **Access** with the required policy profile and chat permissions.
4. In ChatGPT open **Settings → Connectors → Add custom connector**, set the URL and choose **OAuth**, then approve the consent in OmniGate and bind it to that client.

## Limitations

- Telegram uses the official Bot API by default. An optional TDLib build (`-tags tdlib` + native `libtdjson`) is only for logging in as a personal Telegram account; Secretary does not need it.
- `viber-local` is Linux/X11 only: it reads a copied local database and sends through the running Viber window. It is not a push transport. The official `viber` REST adapter sends text only and has no built-in inbound webhook or history.
- No webhook ingestion routes are enabled in the HTTP server; Telegram Secretary uses Bot API Long Poll and VK uses Bots Long Poll.
- VK is a community bot only: no personal VK login, media upload, edit/delete, forward or reactions.
- Public access is opt-in (loopback by default); external AI processing is opt-in; the SQLite database file itself is not fully encrypted.
- `remove_reaction` is listed in the MCP catalog but unsupported by the outbox; `security.require_approval_default` does not change policy evaluation.
- ChatGPT must be able to reach the public MCP endpoint; keep the WireGuard link up when using the VPS bridge.

## Security defaults

- Admin and MCP listeners bind to loopback by default.
- Sessions use `HttpOnly`/`SameSite=Strict` cookies, CSRF tokens, Argon2id and login rate limiting; optional TOTP MFA.
- MCP client bearer tokens are shown once, stored hashed, and admin tokens are rejected.
- `X-Forwarded-*` is trusted only from configured `public.trusted_proxies`.
- Inline attachments allow passive MIME types only; active HTML/SVG/XML/PDF/RuntimeScript are forced to download.
- Security-relevant actions are audited; AI events are retained for 30 days.

Report vulnerabilities according to [SECURITY.md](SECURITY.md).

## Documentation

- [Documentation index](docs/README.md)
- [Installation](docs/installation.md) · [Configuration](docs/configuration.md) · [Security](docs/security.md)
- [Architecture](docs/architecture.md) · [Policies](docs/policies.md) · [API](docs/api.md)
- [Telegram Secretary](docs/secretary.md) · [VK](docs/vk.md) · [Viber](docs/viber.md)
- [MCP](docs/mcp.md) · [ChatGPT connector](docs/chatgpt-connector.md) · [OAuth 2.1](docs/oauth.md)
- [Public access](docs/public-access.md) · [Relay](docs/relay.md) · [Browser](docs/browser.md) · [Drive](docs/drive.md)
- [AI Assistant](docs/ai.md) · [Operations](docs/operations.md) · [Troubleshooting](docs/troubleshooting.md)

## Development

```sh
make check               # fmt-check + vet + UI tests + Go tests
make test-race           # race detector
make build               # binaries
make run-dev             # mock adapter + throwaway data
make viber-local-helpers # native helpers for viber-local (Qt6 + X11)
make docs-check          # docs presence, shell syntax, YAML parse
```

## License and legal

MIT License. See [LICENSE](LICENSE) and [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md).

OmniGate is not affiliated with or endorsed by Telegram, Viber, VK, GitHub, Sentry, OpenAI, ChatGPT or any messaging/AI platform. Platform names and trademarks belong to their respective owners.
