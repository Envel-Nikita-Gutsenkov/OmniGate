# VK (community bot, official API)

OmniGate supports VK through the **official community bot API** (`vk`) with
events delivered by **Bots Long Poll**. It is a separate, disableable module: it
does not log into a personal VK account and cannot read a user's personal
conversations. A community bot only sees conversations (ordinary group chats
and messages sent to the community) that it has been added to.

## Supported operations

- Community token authentication (`auth.bot_token`).
- Conversation list, metadata, message history, and cache search
  (`chats.list`, `chats.read_metadata`, `chats.read_history`, `chats.search`).
- Reading messages and marking them read (`messages.read`, `chats.mark_read`).
- Sending text and thread replies (`messages.send`, `messages.reply`).
- Listing and downloading incoming attachments (photos/documents) for viewing
  (`attachments.list`, `attachments.download`).
- Exports (`export`).

Unsupported: personal VK account login, member and contact lists, editing or
deleting own messages, forwarding, reactions, scheduled sending, uploading
attachments (`attachments.send`), and sending files. Messages are sent as
**text only**; incoming attachments can be read and downloaded but not uploaded.

## Step 1. Create a community

1. Open <https://vk.com/groups> and create a community (it may be closed).
2. Open the community's management page.
3. Under **Messages**, enable **Community messages**. Without this, the bot
   cannot receive or send messages.

## Step 2. Get a community access key

1. Go to **Management → API usage → Access keys → Create key**.
2. Select message permissions (at minimum, access to community messages) and
   confirm creation.
3. Copy the key. Treat it as a **secret**: do not publish it or paste it into
   logs. OmniGate stores the key encrypted and never returns it through the API
   or UI (it only reports whether a key is saved).

## Step 3. Enable Bots Long Poll

1. Go to **Management → API usage → Long Poll API → Enable**.
2. Use API version `5.199` (or leave the version field empty; OmniGate defaults
   to `5.199`).
3. Select Long Poll events:
   - `message_new` — new messages;
   - `message_reply` — thread replies;
   - `message_edit` — optional, if edits should be visible.

If the community token has management rights, OmniGate automatically calls
`groups.setLongPollSettings` on connect when Long Poll is still disabled. If
the token lacks that permission, the adapter reports an error and you must
enable Long Poll API manually in the community settings and reconnect.

OmniGate connects to Long Poll over HTTPS on its own and does not require a
public host, domain, or webhook. Incoming messages are cached in the local
database and, for VK accounts, fed to the AI assistant queue.

OmniGate does **not** use the VK Callback API. If VK asks to confirm a server
address (a `confirmation` request expecting a secret string), you do not need
to configure Callback API for OmniGate — leave it disabled and keep Long Poll
enabled. A public callback endpoint is not part of the current integration.

## Step 4. Add the bot to an ordinary group conversation

To use the bot in a regular group chat between people:

1. Open the VK group chat.
2. Click **Add participants** and find your community (or send a community link
   to the chat and add it as a participant).
3. Confirm adding the community to the chat.

Important VK limitations:

- The bot sees chat messages **only from the moment it was added**. Earlier
  history and users' private conversations are unavailable.
- If the community is removed from the chat, new messages stop arriving.
- For the bot to reply in the chat, **Community messages** must be enabled for
  the community and an access key with message access must exist.
- For direct messages to the community, the user must message the community
  first (or allow community messages).

## Access and permissions

Access to the VK integration has two layers.

**On the VK side:**

- **Community messages** must be enabled; otherwise the bot cannot receive or
  send messages.
- The community access key must include message permissions.
- **Bots Long Poll API** must be enabled with `message_new` and `message_reply`
  (and optionally `message_edit`). If you want OmniGate to enable it
  automatically, create the key with community management rights.
- The community must be added to every ordinary group chat where it should
  work. It cannot see chats it was not added to, and it cannot read personal
  conversations between users.
- Removing the community from a chat revokes access to that chat's new
  messages. To fully revoke the token, delete it under **Management → API
  usage → Access keys** in VK.

**On the OmniGate side:**

- The VK account itself can be disabled, restarted or deleted in the UI. A
  disabled account stops receiving and sending.
- The **AI Assistant** is optional. For automatic replies, enable
  `modules.ai.enabled`, configure a provider and API key, and link the VK chat
  to a project if it needs shared knowledge. VK chats default to `auto` mode
  when no explicit per-chat setting is saved; choose `approval` if replies must
  wait for a human. Every AI reply sent to VK includes the disclosure
  `Подсказка дана системой ИИ. Человек скоро подключится.`.
- **MCP clients** have deny-by-default access. Create a client under **Access**,
  choose a policy, bind the VK account and chats, and set per-chat levels
  (`read_only`, `read_write`, `none`, `custom`). Sending through MCP also
  requires outgoing permissions/approval and is subject to the outbox.
- Emergency switches (**GlobalReadOnly**, **DisableOutgoing**, **DisableMCP**)
  and policy limits still apply even when the VK adapter is connected.
- The community token is stored encrypted and never returned by the API/UI.
  Logs and error messages do not include the token.

## Step 5. Connect the community in OmniGate

1. Open the OmniGate web UI (`http://127.0.0.1:8787`).
2. Go to the **Accounts** or **Settings** tab — the **VK — community bot**
   section.
3. Fill in:
   - **Community ID** (`group_id`) — a positive integer. It appears in the
     community URL `vk.com/club<ID>` or in community settings; enter it without
     `club` and without a minus sign.
   - **Access key** — the community token from step 2. The field is cleared
     after saving; leaving it empty while updating other settings keeps the
     saved key.
   - **Account name** — any label shown in the UI.
   - **API version** — optional, defaults to `5.199`.
4. Click **Save and connect**. The adapter validates the token
   (`groups.getById`), fetches the community name, and starts Long Poll.
5. The dashboard stats panel and the VK section show connection status, the
   community name, cached chat/message counts, and the latest message.

The same via API (session plus `X-CSRF-Token`):

```bash
curl -sS -b cookies.txt -H 'Content-Type: application/json' \
  -H "X-CSRF-Token: $CSRF" \
  -d '{"group_id":"123456789","access_token":"<community-token>","name":"VK Community"}' \
  http://127.0.0.1:8787/api/vk/config
```

The token is sent in the request body, not the URL, is never logged, and is not
returned in the response.

## Step 6. Verify sending

1. Add the bot to a test conversation and send a message there — it should
   appear in the chat list and cache.
2. On the chats tab, select the VK account and send a test text message through
   the input box (admin send).
3. To let the AI assistant answer VK messages immediately, enable the AI module
   and its API key. VK chats default to **auto** mode (no approval step) when no
   explicit per-chat setting is saved, and every AI reply sent to VK ends with
   the disclosure `Подсказка дана системой ИИ. Человек скоро подключится.`.
   Saving an explicit `approval` mode for a VK chat still pauses drafts for the
   owner. A VK chat can be linked with a Telegram chat into one shared group:
   the agentic investigation stage then searches related messages across the
   linked chats (for example a solution already given in Telegram) when the
   first reply is missing or fails verification.
4. For MCP clients: grant access to the required chat (per-chat
   `read_only`/`read_write` or through policy), enable outgoing messages and
   approval (`security.outgoing_messages`, policy/approval) for `messages.send`
   and `messages.reply`.

## Disabling the module

The module can be disabled without deleting code or data:

```yaml
integrations:
  vk:
    enabled: false
```

or with the environment variable `GATEWAY_VK_ENABLED=false` (env takes
precedence over YAML). After restart the `vk` adapter is not registered and
creating new VK accounts through the API is rejected. Existing data and settings
remain in the database; to fully revoke access, delete the key under community
**Management → API usage → Access keys** and delete the account in the UI.

## Diagnostics

- **`vk group_id must be a positive integer`** — enter the numeric community ID
  without `club` and without a minus sign.
- **`vk access_token is required` / `access_token is invalid or too long`** —
  the key is empty, contains whitespace, or is too long. Create a new key in
  community settings.
- **`groups.getById` / `getLongPollServer` errors or status `error`** — the key
  was not revoked or was created without message permissions; check that
  **Community messages** and Long Poll API are enabled and that `group_id`
  matches the community. If OmniGate cannot enable Long Poll automatically, the
  token lacks community management rights; enable Long Poll API in the community
  settings or recreate the key with management permissions.
- **Messages do not arrive** — check that the bot was added to that exact
  conversation, that `message_new`/`message_reply` events are selected in Long
  Poll, and that the community was not removed from the chat. Messages from
  before the bot was added are not available.
- **`adapter is not running`** — the account is disabled/locked or the module is
  disabled by `integrations.vk.enabled: false`. Restart the account or enable the
  module.
- **Attachment sending is rejected** — a module limitation: sending files and
  attachments to VK is unsupported, text only.

Useful links:

- VK API for bots overview: <https://dev.vk.com/en/api/bots/getting-started>
- Bots Long Poll API: <https://dev.vk.com/en/api/bots-long-poll/getting-started>
- `messages.send` method: <https://dev.vk.com/en/method/messages.send>
