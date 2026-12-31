# Telegram Secretary (Business)

> [!CAUTION]
> **AI RISKS, NO WARRANTY, NO LIABILITY — USE AT YOUR OWN RISK.**
> OmniGate is an experimental project provided "as is", with no warranty or support. AI can make mistakes, leak data, ignore instructions, or send unintended messages. Review outputs, limit permissions, and enable human approval. The author and contributors accept no liability for any direct or indirect loss, data loss, leaked content, account restrictions, provider charges, or other consequences of using this software or its AI integrations.

Telegram Secretary is OmniGate's primary messenger workflow: an integrated AI
assistant for **Telegram Business conversations**. It reads incoming business
chats, drafts answers using project memory and knowledge, and sends them only
according to the configured mode: approval, auto-reply or learning.

## How it works

- OmniGate manages a `telegram` account with `secretary=true` through the
  **Accounts → Telegram Secretary** wizard.
- It uses the **official Telegram Bot API** and Business connections. TDLib,
  personal-account login, a public domain and an HTTPS webhook are **not
  required**.
- The adapter long-polls `getUpdates` in its own context, persists the offset in
  `secretary_state`, and handles `business_connection`, `business_message`,
  `edited_business_message`, `deleted_business_messages`, `my_chat_member`,
  `channel_post`, and `edited_channel_post`.
- Incoming messages from enabled business chats are stored locally and, when
  the AI module is enabled, queued for the assistant. Replies carry the
  `business_connection_id` of the source connection.
- The bot sees only chats the owner connects to it in Telegram, and only
  messages **from the moment of connection**. Earlier history is not backfilled.
- `ListChats` never calls `getUpdates` in secretary mode, avoiding 409 polling
  conflicts with the background poller.

## Requirements

1. **Telegram Business / Chat Automation** must be available to the owner's
   account. Labels vary by Telegram client/version: “Business”, “Chat
   Automation”, “Chat automation”.
2. A bot created in **@BotFather** and its token. Do not use the same token in
   OmniGate and another process at the same time: only one consumer can poll
   `getUpdates`, otherwise Telegram returns 409.
3. The **numeric Telegram user ID of the connection owner**. This is the
   account that connects the business bot, not the customer who sends a
   message and not necessarily the `@username`. The whitelist checks connection
   owners; messages from customers in an allowed owner's chats still pass.
4. For channels: add the bot as a channel **administrator**. The channel appears
   as pending and accepts no content until manually approved.

## Step-by-step setup

1. Create a bot in **@BotFather** and copy its token.
2. Open the OmniGate web UI → **Accounts → Telegram Secretary**.
3. Paste the token. It is stored encrypted and never returned by the API or UI;
   leaving the field blank on updates keeps the stored token.
4. Add the owner's numeric user ID to the whitelist. Multiple IDs are allowed.
   `@username` entries are supported as a fallback, but numeric IDs are safer.
5. Optionally adjust the long-poll timeout, event-log retention and message/
   media cache limits.
6. Save. OmniGate restarts the managed secretary account and starts Long Poll.
7. In the owner's Telegram app, open **Settings → Business / Chat Automation**,
   connect the bot by its `@username`, select the business conversations and
   allow replies. Confirm the connection in Telegram.
8. Back in OmniGate, the secretary panel shows the connection, polling status,
   offset and event log. For a channel, add the bot as administrator and approve
   it in the connections table (individually or in bulk).
9. For AI replies, enable **AI Assistant**, configure a provider and API key,
   create a project and link the chat to it. Choose the per-chat mode:
   `approval` (draft waits for confirmation), `auto` (send by triggers) or
   `learn` (learning only). Validate behavior in the test chat before enabling
   auto-replies.

## Permissions and security

- **Telegram** controls which conversations are connected and whether the bot
  may reply. A connection with `can_reply=false`, disabled or rejected cannot
  send messages.
- **OmniGate** additionally enforces the owner whitelist, channel approvals,
  limits and the event log. Events from owners outside the whitelist are
  dropped without storing text, chat or sender IDs.
- **AI replies** pass through safety checks, reply verification and sending
  rules. In `approval` mode nothing is sent without owner confirmation.
- **MCP clients** receive separate rights under **Access**: client, policy,
  allowed accounts/chats and per-chat access level. By default a client has no
  access; outgoing actions use approvals/outbox.
- Bot tokens, API keys and secrets are encrypted. Never publish tokens or run a
  second gateway with the same token.
- Use the emergency switches (**GlobalReadOnly**, **DisableOutgoing**,
  **DisableMCP**) and limits for day-to-day operation.

## Limitations

- No history backfill before the bot was connected.
- No inbound webhook; only Long Poll `getUpdates` is used.
- TDLib is not needed for Secretary. It remains a separate optional mode for a
  personal Telegram account and requires a `-tags tdlib` build.
- Channels require manual approval in OmniGate even after the bot is added as
  administrator.
- Telegram Business availability depends on the account, client and region;
  verify the connection inside Telegram before enabling auto-replies.
- One token — one `getUpdates` poller. A second instance gets 409.

## Diagnostics

- **Status `pending`/`unconfigured`** — the token is not saved or the account
  has not started; check the saved settings and restart the account.
- **No events after connecting** — verify that the right bot is connected in
  Telegram, chats are selected and replies allowed, and the connection owner
  ID is in the whitelist (owner, not customer).
- **409 from `getUpdates`** — the same token is polled by another process or a
  second gateway. Stop the extra instance or create a different bot.
- **Channel listed but not working** — it is `pending`; approve it in the
  secretary panel and verify the bot is a channel administrator.
- **AI does not reply** — check `modules.ai.enabled`, the provider and key, the
  chat-to-project link, the selected mode and AI event logs.

See also [Adapters](adapters.md), [AI Assistant](ai.md), [Security](security.md)
and [Operations](operations.md).
