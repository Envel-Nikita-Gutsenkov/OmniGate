# Drive module (personal cloud drive with quotas)

An optional, disableable MCP module that shares selected local folders as a
personal drive for an agent. The module has its own MCP endpoint `/drive/mcp`
and its own bearer token `pgw_mod_drive_…`; messenger access is not possible
through it.

The module is **universal**: any MCP-compatible client (ChatGPT-style
connectors, local agents, IDE agents, scripts) can call it, and it can share
any local folder you choose — it is not tied to a specific client, cloud
provider or the OmniGate AI module.

By default every share is **read-only**. Writing must be enabled explicitly and
is limited by allowed extensions, file size, and a total quota.

## Enabling

1. In `configs/default.yaml`:
   ```yaml
   modules:
     drive:
       enabled: true
   ```
   (or `GATEWAY_MODULE_DRIVE_ENABLED=true`).
2. In the admin UI, open **Access → Additional modules → Drive**:
   - enable the module;
   - add shares (name → absolute path, limits, extensions);
   - **Read-only** is enabled by default — turn it off deliberately;
   - **Reissue token** (shown once);
   - **Test settings** — checks that folders exist and are readable.

## Shares and parameters

| Field | Meaning | Default |
|---|---|---|
| `name` | Share identifier (letters/digits/`_`/`-`) | required |
| `path` | Absolute folder path on the home server | required |
| `read_only` | Disallow any writes | **`true`** |
| `max_file_mb` | Per-file limit on read/write | sensible module default, 1..2048 |
| `max_total_mb` | Total size quota for the share | 1..10240 |
| `allowed_extensions` | Extension allowlist (with dot: `.txt`, `.md`, `.json`…) | empty = restricted default set |

Example:

```yaml
modules:
  drive:
    enabled: true
```

Share configuration is stored in the database (module settings, encrypted with
the master key), not in git. Manage it through the admin UI.

## MCP tools

- `drive_list_shares` — list shares and their flags (read-only, limits).
- `drive_list` — folder contents (dotfiles and symlinks are hidden).
- `drive_stat` — file/folder metadata.
- `drive_read` — read a file (UTF-8 text or base64; size-limited).
- `drive_search` — search by name/content with limits.
- `drive_mkdir` — create a folder (only if the share is not read-only).
- `drive_write` — write a file (only if the share is not read-only).

All operations are written to the audit log (`module:drive`, `drive.*`).

## Path and data security

- All paths are **relative to the share root**; absolute paths, `..`, `~`,
  backslashes, and NUL are rejected.
- Every path component is checked: symlinks are forbidden, escaping the root
  (including through symlinks) is impossible; the root is resolved once with
  `EvalSymlinks`.
- Hidden files/directories (`.ssh`, `.env`, `.git`, etc.) are hidden from
  listings and unavailable for read/write/search.
- Reads/writes are limited to allowed extensions; writes check the file size
  and the share's total quota.
- Writes are atomic: temp file in the same directory, `chmod 0640`, `fsync`,
  then `rename`; writing over a symlink is forbidden.
- A read-only share rejects `mkdir`/`write` at the module logic level.
- The module disables completely: disabling it in config or the UI makes the
  endpoint unavailable and invalidates the token.
- Do not share `/`, `/home`, `/etc`, key directories, or `.env`; create a
  dedicated directory (for example `/data/drive-share`) and give the gateway
  minimal permissions. Mount it into the container as a separate volume.

## Compatibility and universality

- **Clients:** any MCP client that supports streamable HTTP and bearer-token
  headers works with `/drive/mcp`; the tools use standard MCP schemas and
  require no OmniGate-specific client integration.
- **Storage:** shares are ordinary local directories, not a proprietary format;
  files remain readable by other tools and can be mounted from any volume.
- **Paths:** the virtual drive uses POSIX-style relative paths (`notes/todo.md`).
  Absolute paths and backslashes are rejected, so paths are portable across
  Linux, macOS and Windows shares, and symlinks and dotfiles are never exposed.
- **Operating systems:** the module is cross-platform Go code with no native
  dependencies; the documented deployment target is Linux and the Docker image.

## Security checklist

- [ ] Shares are dedicated directories, not your home directory.
- [ ] `read_only: true` for everything that only needs reading.
- [ ] `allowed_extensions` is narrowed to the task (for example `.md`, `.txt`,
      `.json`).
- [ ] `max_file_mb` and `max_total_mb` are set sensibly, not "infinite".
- [ ] No secrets/backups/`.ssh` inside shares.
- [ ] The module token is stored in a password manager; rotate on leak.
- [ ] Public access to `/drive/mcp` is restricted by OAuth/token; see
      [public-access.md](public-access.md).

## Limitations

- No versioning, trash, or history — this is direct file storage, not a
  synchronized cloud drive with revisions.
- No streaming of large files: responses are capped by `max_response_kb`/
  `max_file_mb`; use a separate tool/script for large files.
- No multi-user access: one administrator, one set of shares.
- `drive_search` is deliberately limited in files scanned and results returned
  (DoS protection); on large trees search may be incomplete.
- Symlinks are unsupported and deliberately not followed.
