# Third-Party Licenses & Legal Notices

OmniGate is open-source software licensed under the **MIT License**. See
[LICENSE](LICENSE) for the full text.

This document summarizes third-party components, platform terms, and legal
considerations relevant to building, running, and redistributing OmniGate. It
is provided for practical transparency and is **not legal advice**.

---

## 1. Go dependencies

OmniGate links the following Go modules (see `go.mod` / `go.sum`):

| Module | Version | License | Purpose |
|---|---|---|---|
| `github.com/mattn/go-sqlite3` | v1.14.24 | MIT | CGO SQLite driver and bundled SQLite amalgamation |
| `golang.org/x/crypto` | v0.31.0 | BSD-3-Clause | Argon2id password hashing, cryptographic helpers |
| `golang.org/x/sys` | v0.28.0 | BSD-3-Clause | Indirect low-level OS bindings |
| `gopkg.in/yaml.v3` | v3.0.1 | MIT / Apache-2.0 | YAML configuration parsing |
| Go standard library | Go 1.26 | BSD-3-Clause | Runtime and standard packages |

Additional test-only or transitive modules listed in `go.sum` retain their
respective licenses. If you redistribute binaries, include this notice and the
applicable copyright/license texts for the modules you ship.

### SQLite

SQLite is in the **public domain**. The amalgamation compiled into OmniGate via
`go-sqlite3` carries no license restrictions; see
<https://www.sqlite.org/copyright.html>.

---

## 2. Container base images

The provided Dockerfiles use official Docker Hub images:

- `golang:1.26-bookworm` — build stage only.
- `debian:bookworm-slim` — runtime stage with `ca-certificates` installed.

Debian images and packages are distributed under their respective free
software licenses (primarily GPL, LGPL, MIT, BSD, and permissive licenses).
If you redistribute a built container image, you are responsible for complying
with Debian's license and source-availability requirements for the packages
included in that image.

---

## 3. Optional Telegram TDLib build

The default build uses the official Telegram **Bot API** over HTTPS and does
not bundle TDLib. An optional build with `-tags tdlib` requires a separately
installed native `libtdjson` library.

- **TDLib** is licensed under the **Boost Software License 1.0** (a permissive
  license).
- TDLib may bundle or link third-party libraries with their own licenses
  depending on how it was built. Review your TDLib build before redistribution.
- OmniGate does not ship TDLib binaries or source code.

---

## 3a. Personal Viber helpers (`support/viberlocal`)

OmniGate includes optional helper sources that are compiled locally by
`make viber-local-helpers` and are **not** shipped as prebuilt binaries:

- `xsend2.c`, `xclipset.c`, `xclipget.c` — X11 helpers written for OmniGate (MIT);
  link against **libX11** (MIT/X11 license) on your system.
- `viber_query.cpp` — Qt6 wrapper written for OmniGate (MIT) that opens a
  **copy** of the local Viber database; links against **Qt6 Core / Qt6 Sql**
  (LGPL-3.0 / GPL-3.0 / commercial, depending on how your Qt6 is built) and
  uses your system's SQLite plugin.
- The Viber hex_key is **user-supplied** at runtime. It is never bundled,
  shipped, logged, or returned by the admin API.

Any binary you build and redistribute that links Qt6 must comply with the
applicable Qt license.

---

## 4. Messenger platforms and API terms

OmniGate is an independent project and is **not affiliated with, endorsed by,
or sponsored by Telegram, Viber (Rakuten), or any other messaging platform**.

- **Telegram Bot API** and **TDLib** are subject to Telegram's terms,
  policies, and rate limits. You must comply with the Telegram Terms of Service
  and Bot Developer Terms when using a bot or user account.
- **Viber REST Bot API** is subject to Viber/Rakuten's terms and rules for
  bots and channels. Reading/sending through your own Viber desktop app
  (`viber-local`) is unofficial and remains subject to Viber's terms; it only
  operates on a local account already logged in on your machine.
- Platform names, logos, and trademarks belong to their respective owners and
  are used only for identification.
- Automating personal accounts may violate a platform's terms or trigger
  anti-spam, flood, or security restrictions. You are solely responsible for
  how you connect accounts, what you read, and what you send.

---

## 5. Model Context Protocol (MCP) and AI clients

OmniGate implements an MCP server (streamable HTTP and stdio). The Model
Context Protocol is an open specification; OmniGate is not affiliated with or
endorsed by its maintainers.

- You choose which MCP clients and AI models connect to the gateway.
- The gateway performs **no external AI processing** and sends no messages to
  AI providers. If you connect an external AI client, that client and its
  provider process conversation content under their own terms and privacy
  policies.
- Treat messenger content as untrusted input: prompt injection from messages
  is a real risk. Use read-only profiles, narrow per-chat access, redaction,
  and human approval for outgoing actions.

---

## 6. Privacy, consent, and data protection

OmniGate caches messages, contacts, metadata, exports, and audit records in a
local SQLite database and data directory. Depending on who is in your chats
and where you live, that data may be subject to privacy and data-protection
laws (for example GDPR, CCPA, or local communications laws).

- You are the controller of the data you store and process.
- Do not use OmniGate to read, export, or share other people's conversations
  without their consent or another lawful basis.
- Exports and backups can contain personal data and secrets. Store them on
  encrypted media with restrictive permissions and delete them when no longer
  needed.
- The database file itself is not fully encrypted; only sensitive fields are
  encrypted individually. Use full-disk encryption for the data directory.

---

## 7. Cryptography and export controls

OmniGate includes standard cryptographic primitives (AES-256-GCM, Argon2id,
SHA-256, TLS). Depending on your jurisdiction, exporting or importing software
with cryptographic functionality may be subject to export-control or
import-control regulations. You are responsible for compliance in your
location.

---

## 8. No warranty and limitation of liability

OmniGate is a **personal, experimental project** shared for learning and
practical use. It is provided **"as is", without warranty of any kind**,
express or implied, including but not limited to warranties of
merchantability, fitness for a particular purpose, and non-infringement.

To the maximum extent permitted by law, the author is **not liable for any
claim, damages, account restrictions, bans, data loss, leaked messages, or
other liability** arising from the use of this software. This mirrors the
terms in [LICENSE](LICENSE).
