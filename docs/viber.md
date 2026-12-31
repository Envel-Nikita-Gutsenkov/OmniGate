# Viber: local account and REST bot

> [!CAUTION]
> **AI RISKS, NO WARRANTY, NO LIABILITY — USE AT YOUR OWN RISK.**
> OmniGate is an experimental project provided "as is", with no warranty or support. Viber automation and message sending may lead to account restrictions, leaked conversations or violations of Viber terms. You are responsible for account ownership, participant consent, backups and platform compliance. The author and contributors accept no liability for any consequences.

OmniGate has two different Viber adapters. They are not interchangeable:

| Adapter | Purpose | What this repository actually supports |
| --- | --- | --- |
| `viber-local` (UI: **Personal Viber**) | Your personal Viber Desktop on Linux | Reads a copy of the local database, lists chats/contacts/history, downloads attachments, and sends text/images through the open Viber window |
| `viber` | Official Viber REST Bot API | Validates `auth_token` and sends text; the gateway has no inbound Viber webhook route, and the Bot API has no history or attachment support |

Use `viber-local` for real personal Viber conversations. `viber` remains a
limited REST adapter.

## Viber local (`viber-local`)

### How it works

- The gateway **does not open or modify the live Viber database**. It copies
  `viber.db` (with `viber.db-wal` and `viber.db-shm`) from
  `~/.ViberPC/<phone>/` before reading.
- The copy is opened by the `viber_query` helper with your 64-character SQLCipher
  hexkey. Contacts, chats, history and attachment metadata are read from it.
- Attachments are served only from the Viber directory (`~/.ViberPC` or the
  configured `viber_dir`) with size checks.
- Sending uses the **already running Viber window** on X11/XWayland: text or a
  PNG/JPEG is placed on the clipboard, the Viber window is activated, the input
  area is clicked, content is pasted with `Ctrl+V` and `Return` is pressed. The
  adapter then polls the local database and verifies that a new outgoing event
  appeared in the requested chat. If nothing appears (or it appeared in another
  chat), the send fails.
- The gateway **never starts or restarts Viber**. The Viber Desktop app must be
  running and signed in.
- The local adapter is not a push transport: it reads the database on demand and
  does not receive real-time incoming events. Automatic AI replies are currently
  wired to Telegram Secretary and VK; for Viber use manual admin sending,
  policy-granted MCP access or exports.

### Requirements

1. **A Linux X11 or XWayland session** with Viber Desktop running and signed
   in. A headless server, Docker without X11, or a VPS without display
   forwarding will not work.
2. **Access to the Viber user session**: the gateway should run as the same
   user (or have access to `~/.ViberPC` and the X display). Do not share one
   Viber profile between users.
3. **Native helpers** from `support/viberlocal/`: `viber_query`, `xsend2`,
   `xclipset`, `xclipget`.
4. **Build packages**: `gcc`, `g++`, `pkg-config`, Qt6 Sql/Core development
   headers (`qt6-base-dev` / `qt6-base-devel`), `libx11-dev`, and optionally
   `xdotool` for Viber window discovery.
5. **The 64-character hexkey of the Viber database** (`hexkey`). It is stored
   encrypted by OmniGate and never returned by the API/UI. Discovery shows
   metadata only, not the key.
6. A running **Viber window** and an accessible X display (default `:2`).

### Step-by-step setup

1. Install dependencies and build the helpers:

   ```sh
   make viber-local-helpers
   # creates bin/viber-local/{viber_query,xsend2,xclipset,xclipget}
   ```

2. Start Viber Desktop, sign in and **leave the window open**. Ensure the
   gateway runs in the same graphical session or can access the required
   `DISPLAY` (for example `DISPLAY=:2`).
3. Open the web UI → **Accounts → Personal Viber**.
4. Click **Find Viber** and check the diagnostics:
   - Viber is running and its PID is shown;
   - the `~/.ViberPC/<phone>/viber.db` directory is found;
   - the display and Viber window are detected;
   - all four helpers are marked ✓.
5. Fill in the form:
   - **Name** — any account label;
   - **Database key (hexkey)** — 64 hex characters;
   - **Phone** — optional; helps select the profile directory;
   - **X11 display** — for example `:2`;
   - **Viber directory** — optional; an empty field uses the discovered profile.
6. Click **Connect Viber**. The adapter validates the key against the copied
   database and becomes `ready`.
7. Open **Chats**, select the Viber account and verify history/attachments.
   Send a test message to a safe chat. Adjust `input_x`/`input_y` coordinates
   and `send_delay_ms` if needed.
8. Optionally grant an MCP client access under **Access**: choose a policy,
   account and allowed chats. Nothing is permitted by default.

### Permissions and limitations

- Sending from the web UI is admin-only and requires a session and CSRF token.
  Emergency switches, account state and attachment limits apply.
- Outgoing attachments: only `png`, `jpeg`, `gif`, `webp` up to 20 MiB.
- Supported: chat/contact lists, history, search, reading messages, downloading
  attachments, export, sending text and images.
- Unsupported: mark-read, reply/edit/delete, forward, reactions, scheduling,
  OAuth login and operation without the open Viber app.
- Click coordinates and window behavior depend on the Viber version and theme;
  re-test sending after a Viber update.
- This automates a local desktop application, not the official API. Follow
  Viber terms, account-restriction risks and keep backups.

## Official Viber REST bot (`viber`)

This is a separate adapter for the official Viber Bot API. It does not read
personal conversations and does not replace `viber-local`.

### Requirements

- A Viber bot/provider account and its **`auth_token`**.
- Default API base: `https://chatapi.viber.com/pa` (override with `api_base`).
- A running gateway with access to the Viber REST API.

### Configuration

Create a `messenger: "viber"` account through the admin API with config:

```json
{"auth_token": "<viber-auth-token>"}
```

On start the adapter calls `get_account_info`; a non-zero Viber status is an
error. The token is never returned by the API/UI.

### Capabilities and limitations

- Text-only sending; attachments are rejected because Viber Bot API requires
  publicly hosted media URLs.
- `GetHistory` returns only messages received through the webhook, not Viber
  history: the Bot API has no history endpoint.
- The default gateway has **no HTTP route for inbound Viber webhooks**.
  `HandleUpdate`/`DrainObserved` exist as adapter hooks, but live incoming
  messages are not wired through the gateway in this build.
- `integrations.viber.import_only` is parsed but has no runtime effect.
- No attachment listing/download, edit/delete/forward/reactions, search, member
  or contact operations.

Use `viber-local` for a personal Viber desktop account. For the official bot,
prepare the token and an external webhook consumer separately; inbound webhook
handling is not a ready built-in route in this repository.

## Diagnostics

- **`hexkey` invalid / required** — enter exactly 64 hex characters from your
  local Viber database key; the key is not shown after saving.
- **`viber_query helper not found`** — helpers are missing or the gateway
  cannot see `bin/viber-local`; run `make viber-local-helpers` and check paths.
- **Viber not found / window not detected** — Viber is not running in the
  accessible X11 session or `display` is wrong; check `DISPLAY` and `xdotool`.
- **Sent message does not appear in the chat** — the Viber window is inactive,
  input coordinates changed, or Viber has not flushed the event; increase
  `send_delay_ms` and check `input_x`/`input_y`.
- **Viber REST: `get_account_info` error** — check `auth_token` and `api_base`;
  adapter errors never include the token.

See also [Adapters](adapters.md), [Installation](installation.md),
[API](api.md), [Security](security.md) and [Troubleshooting](troubleshooting.md).
