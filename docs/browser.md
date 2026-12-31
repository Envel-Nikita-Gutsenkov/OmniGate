# Browser module (CDP)

An optional, disableable MCP module that lets any external MCP agent control a
local Chromium/Chrome or any external CDP-compatible browser (for example
CloakBrowser or another Chromium started with `--remote-debugging-port`). The
The module is **separate**: it has its own MCP endpoint `/browser/mcp` and its own
bearer token `pgw_mod_browser_…`, which does not grant access to messengers.
It is **universal**: any MCP-compatible client (ChatGPT-style connectors, local
agents, IDE agents, scripts) can use it, and it works with any standard
CDP-compatible browser — there is no dependency on a specific browser vendor or
on OmniGate's own AI module. All browser traffic flows through an internal proxy owned by the module, which
enforces the configured host allow/deny list on every request and can route
egress directly (VPN bypass) instead of following the server default route.

## Enabling

1. In `configs/default.yaml`:
   ```yaml
   modules:
     browser:
       enabled: true
   ```
   (or `GATEWAY_MODULE_BROWSER_ENABLED=true`).
2. In the admin UI, open **Access → Additional modules → Browser**:
   - enable **Module enabled**;
   - fill in the settings (see below);
   - **Reissue token** — the token is shown **once**; save it;
   - **Test settings** — checks that the browser/CDP is available without
     starting a full session.
3. Point your MCP client at `https://<your-domain>/browser/mcp` with the header
   `Authorization: Bearer pgw_mod_browser_…`.

## Parameters (admin UI / `config.browser`)

| Field | Meaning | Safe default |
|---|---|---|
| `cdp_url` | External CDP URL, e.g. `http://127.0.0.1:9222` (or `ws://…`) | empty = launch locally |
| `executable` | Path to Chromium/Chrome | auto-discovered in `PATH` |
| `headless` | Headless mode (`--headless=new`) | `true` |
| `user_data_dir` | Profile directory | temporary, deleted on close |
| `list_mode` | `allowlist` (only listed hosts) or `blacklist` (all public hosts except listed) | `allowlist` |
| `hosts` | Host/suffix list, one per line or comma-separated. Suffix match: `example.com` covers `sub.example.com`. Empty list allows all public hosts in allowlist mode and blocks nothing in blocklist mode. `allowed_hosts` is a legacy alias, mirrored on save. | empty |
| `allow_private_network` | Allow loopback/private/link-local/multicast | `false` |
| `egress_mode` | `default` — server default route (VPN if configured); `direct` — bypass VPN via interface/proxy | `default` |
| `direct_interface` | Linux interface for `SO_BINDTODEVICE` in direct mode; must exist in the gateway network namespace | empty |
| `direct_proxy_url` | Plain `http://host:port` HTTP CONNECT proxy for direct mode, e.g. `http://172.17.0.1:8898` | empty |
| `proxy_host` | IP the external CDP browser uses to reach the module's internal proxy; empty auto-selects a non-loopback IPv4 | empty |
| `max_timeout_sec` | Timeout for one operation | `30` |
| `max_response_kb` | Response size limit (snapshot/screenshot base64) | `512` |
| `idle_close_sec` | Close the browser after idle time | `120` |

> **SSRF.** By default the module blocks navigation to private/local addresses
> (127.0.0.1, 10/8, 172.16/12, 192.168/16, 169.254/16, IPv6 local, etc.) and
> resolves DNS before checking. Enable `allow_private_network` only
> deliberately (for example, to reach a local admin page) — otherwise an agent
> could use the browser to reach internal services.
> Schemes other than `http`/`https` (`file://`, `chrome://`, `javascript:`,
> etc.) are always rejected.

## Routing and VPN bypass

Every browser connection — navigations, redirects, subresources and TLS
WebSockets — goes through an internal HTTP proxy started by the module. The
proxy applies `list_mode` and resolved-IP SSRF checks to each proxied connection,
so an agent cannot escape the host policy by opening a link or loading a
subresource from another origin:

- Local Chromium is launched with `--proxy-server=<internal proxy>` and
  `--proxy-bypass-list=<-loopback>`.
- An external CDP browser gets one shared isolated browser context per CDP
  session, created with `Target.createBrowserContext{"proxyServer": …}`; all
  tabs opened by the module share its cookies/storage. If the browser does not
  support per-context proxy configuration, the module refuses to open a page
  instead of silently using the default route.
- `proxy_host` is only needed for external CDP browsers: the internal proxy
  listens on a reachable non-loopback IPv4 by default (preferring non-WireGuard
  interfaces), or on the explicit IP from `proxy_host`. Local Chromium always
  uses loopback.

`egress_mode` selects how the internal proxy dials destinations:

| Mode | Behavior |
|---|---|
| `default` | Follows the server network configuration; when a WireGuard VPN is up, browser traffic uses it like any other process. |
| `direct` | Bypasses the VPN and exits through the home router or another route selected by `direct_interface` or `direct_proxy_url`. |

Direct mode requires at least one of the following:

- `direct_interface` — a Linux interface name (for example `wlp2s0`) passed to
  `SO_BINDTODEVICE`. It works only when the interface is visible in the gateway
  network namespace (host install). The default Docker bridge container cannot
  see host interfaces, so use the sidecar below there.
- `direct_proxy_url` — a plain HTTP CONNECT proxy on the host network. With the
  bundled Compose files this is the `egress-proxy` sidecar (`cmd/egressproxy`,
  container `omnigate-egress`) listening on the Docker bridge address
  `http://172.17.0.1:8898`. For each CONNECT the gateway sends
  `X-Egress-Interface: <direct_interface>`. The sidecar validates the interface
  name, resolves the target, rejects private/loopback/link-local destinations,
  binds the outbound socket to that interface and tunnels the connection.
  Without the header it falls back to its `-interface` flag or the default
  route. The sidecar listens on the Docker bridge address only and is never
  exposed on LAN or WireGuard interfaces; it runs with `cap_drop: [ALL]` in the
  host network namespace.

The sidecar is started by `compose.home.yaml` / `compose.home.local.yaml` but
remains unused until the browser module is configured with `egress_mode: direct`
and `direct_proxy_url`. Unprivileged `SO_BINDTODEVICE` requires a kernel that
permits it for the sidecar user; if the kernel denies it, add `cap_add:
[NET_RAW]` to `egress-proxy` only, or run `/usr/local/bin/egressproxy` directly
on the host.

Example — allow two public sites and exit through the home router IP:

1. `list_mode: allowlist`, `hosts: example.com, example.org`.
2. `egress_mode: direct`, `direct_interface: wlp2s0`,
   `direct_proxy_url: http://172.17.0.1:8898`.

Switch `list_mode` to `blacklist` with the same list to reach every public site
except those two.

## MCP tools

- `browser_open` — create a tab/session (optionally navigate to a URL at once).
- `browser_navigate` — navigate to a URL (URL and redirect policy checks).
- `browser_snapshot` — page text (`document.body.innerText`).
- `browser_screenshot` — PNG in base64 (subject to `max_response_kb`).
- `browser_click` — click a CSS selector.
- `browser_type` — type text into a field by CSS selector.
- `browser_close` — close the tab/page.

All operations are serialized inside the module, bounded by timeouts, and
written to the audit log (`module:browser`, operations `browser.*`). After
`idle_close_sec` without activity the browser is closed automatically (local
launch) and the profile is deleted.

## Compatibility and universality

- **Clients:** any MCP client that supports streamable HTTP and bearer-token
  headers works with `/browser/mcp`. The tools use standard MCP schemas and
  require no OmniGate-specific client integration.
- **Browsers:** local Chromium/Chrome discovered in `PATH` or an explicit
  `executable`, or an external browser exposing standard Chrome DevTools
  Protocol (`cdp_url`).
- **Operating systems:** the module runs on Linux, macOS and Windows builds of
  the gateway; the `direct_interface` VPN-bypass option uses Linux
  `SO_BINDTODEVICE` and is Linux-only. In Docker, use `direct_proxy_url` with
  the `egressproxy` sidecar instead.

## External CDP and CloakBrowser

OmniGate **does not use** the proprietary/undocumented cloakbrowser.dev API —
the module works with the **standard Chrome DevTools Protocol**. Any browser
exposing CDP (`--remote-debugging-port=9222`, or your own CloakBrowser launch
with a CDP port) connects as follows:

1. Start the browser separately (not as root, with a separate profile,
   preferably in a container/sandbox and a separate network).
2. Set `cdp_url: http://127.0.0.1:9222`. If the browser runs on another host or
   container, use an address reachable from the gateway and set `proxy_host` to
   the gateway IP the browser can reach for the module's internal proxy.
3. Keep `allow_private_network: false` — `cdp_url` itself is exempt from the
   SSRF check (it is the connection address, not a navigation target).
4. For isolation, use a network namespace/container where the browser has no
   access to your LAN and secrets.
5. External browsers must support per-context proxy configuration
   (`Target.createBrowserContext` with `proxyServer`); Chromium/Chrome and
   CloakBrowser do. Otherwise opening a page fails with an explicit error.
   The internal proxy route also applies to the external browser, so `egress_mode`
   and the host list work the same way as with local Chromium.

## Security checklist

- [ ] The module is enabled only when `modules.browser.enabled: true` **and**
      the runtime toggle is on **and** a token has been issued.
- [ ] The module token is stored in a password manager; if leaked, click
      **Reissue** or **Revoke**.
- [ ] `list_mode` and `hosts` are intentional: allowlist limits the agent to
      the listed sites; blocklist denies only the listed sites.
- [ ] `egress_mode: direct` / VPN bypass is enabled only when traffic should
      leave through the home router IP; the host list still applies to every
      proxied request.
- [ ] The `egress-proxy` sidecar is bound to the Docker bridge only, blocks
      private destinations, and is never published on LAN/WAN/WireGuard ports.
- [ ] `allow_private_network: false` unless explicitly required.
- [ ] Run the browser as an unprivileged user, without saved personal sessions
      and without access to `~/.ssh`, cookies, etc.
- [ ] Keep Chromium/Chrome updated; the module API provides no way for the
      agent to download and execute files.
- [ ] Public access goes through the OAuth-protected gateway; the module itself
      is reachable at `/browser/mcp` only with its own bearer token.

## Limitations

- Snapshot is `innerText`, without a DOM/ARIA tree or Playwright-style
  interactive selectors.
- No file upload/download, cookies, or arbitrary JS execution: only the listed
  tools.
- External CDP browsers must support per-context proxy configuration; otherwise
  the module refuses to open pages.
- Plain `ws://` upgrade requests through the internal HTTP proxy are not
  tunnelled (`wss://` works via CONNECT).
- `direct_interface` works only when the interface exists in the gateway
  network namespace; in Docker use `direct_proxy_url` with the bundled
  host-network sidecar.
- Screenshots are bounded by `max_response_kb` (base64 is larger than the raw
  PNG).
- The module shuts down cleanly: with `modules.browser.enabled: false` (or
  runtime `enabled=false`) `/browser/mcp` returns 404/503 and the token is
  rejected.
- `emergency.DisableMCP`/`DisableExternal` also block module endpoints.
