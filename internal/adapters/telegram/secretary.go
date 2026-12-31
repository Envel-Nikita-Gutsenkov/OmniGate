package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

type secConnection struct {
	ID          string
	Kind        string
	OwnerUserID int64
	UserChatID  int64
	Username    string
	FirstName   string
	LastName    string
	ChatID      string
	Title       string
	CanReply    bool
	IsEnabled   bool
	ConnectedAt int64
}

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type tgBusinessConnection struct {
	ID         string  `json:"id"`
	User       *tgUser `json:"user"`
	UserChatID int64   `json:"user_chat_id"`
	Date       int64   `json:"date"`
	CanReply   bool    `json:"can_reply"`
	IsEnabled  bool    `json:"is_enabled"`
}

type tgChatMember struct {
	Status string `json:"status"`
	User   tgUser `json:"user"`
}

type tgChatMemberUpdated struct {
	Chat          tgChat       `json:"chat"`
	From          tgUser       `json:"from"`
	Date          int64        `json:"date"`
	OldChatMember tgChatMember `json:"old_chat_member"`
	NewChatMember tgChatMember `json:"new_chat_member"`
}

type tgDeletedBusinessMessages struct {
	BusinessConnectionID string  `json:"business_connection_id"`
	Chat                 tgChat  `json:"chat"`
	MessageIDs           []int64 `json:"message_ids"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    *tgUser    `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgUpdate struct {
	UpdateID                int64                      `json:"update_id"`
	Message                 *tgMessage                 `json:"message"`
	EditedMessage           *tgMessage                 `json:"edited_message"`
	CallbackQuery           *tgCallbackQuery           `json:"callback_query"`
	BusinessConnection      *tgBusinessConnection      `json:"business_connection"`
	BusinessMessage         *tgMessage                 `json:"business_message"`
	EditedBusinessMessage   *tgMessage                 `json:"edited_business_message"`
	DeletedBusinessMessages *tgDeletedBusinessMessages `json:"deleted_business_messages"`
	MyChatMember            *tgChatMemberUpdated       `json:"my_chat_member"`
	ChannelPost             *tgMessage                 `json:"channel_post"`
	EditedChannelPost       *tgMessage                 `json:"edited_channel_post"`
}

// sanitize removes the bot token from any error before it can reach logs,
// API responses, the admin UI or audit records.
func (a *BotAdapter) sanitize(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if a.token != "" {
		for _, needle := range []string{a.token, url.QueryEscape(a.token), url.PathEscape(a.token)} {
			if needle != "" {
				msg = strings.ReplaceAll(msg, needle, "***")
			}
		}
	}
	if len(msg) > 400 {
		msg = msg[:400]
	}
	return errors.New(msg)
}

func normalizeBotUsername(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
}

func (a *BotAdapter) ownerAllowed(id int64) bool {
	if id <= 0 {
		return false
	}
	a.mu.Lock()
	ok := a.allowedOwners[id]
	a.mu.Unlock()
	return ok
}

// ownerAllowedUser also accepts a whitelisted Telegram username and caches its
// numeric id once Telegram has reported both in the same update.
func (a *BotAdapter) ownerAllowedUser(id int64, username string) bool {
	if id <= 0 {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.allowedOwners[id] {
		if a.primaryOwner == 0 {
			a.primaryOwner = id
		}
		return true
	}
	if len(a.allowedNames) > 0 {
		if name := normalizeBotUsername(username); name != "" && a.allowedNames[name] {
			a.allowedOwners[id] = true
			if a.primaryOwner == 0 {
				a.primaryOwner = id
			}
			return true
		}
	}
	return false
}

func (a *BotAdapter) connectionApproved(id string) bool {
	a.mu.Lock()
	st := a.approvals[id]
	a.mu.Unlock()
	return st == "approved"
}

func (a *BotAdapter) appendEvent(ev adapters.SecretaryEvent) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.secEvents) >= 10000 {
		a.secEvents = a.secEvents[len(a.secEvents)-5000:]
	}
	if ev.Ts == 0 {
		ev.Ts = time.Now().Unix()
	}
	a.secEvents = append(a.secEvents, ev)
}

// drop records only the event kind; message text, chat and owner details are
// intentionally never stored for a rejected update.
func (a *BotAdapter) drop(kind string) {
	a.mu.Lock()
	a.dropped++
	a.mu.Unlock()
	a.appendEvent(adapters.SecretaryEvent{Kind: kind, Dropped: true, Ts: time.Now().Unix()})
}

func (a *BotAdapter) pollLoop(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		offset := a.offset
		a.mu.Unlock()
		params := map[string]any{
			"timeout": int(a.pollTimeout.Seconds()),
			"limit":   100,
			"allowed_updates": []string{
				"business_connection", "business_message", "edited_business_message",
				"deleted_business_messages", "my_chat_member", "channel_post", "edited_channel_post",
				"message", "edited_message", "callback_query",
			},
		}
		if offset > 0 {
			params["offset"] = offset
		}
		body, _ := json.Marshal(params)
		raw, err := a.doWithClient(ctx, a.pollClient, "getUpdates", bytes.NewReader(body), "application/json")
		now := time.Now().Unix()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.mu.Lock()
			a.lastPollAt = now
			a.pollErrors++
			a.lastError = a.sanitize(err).Error()
			if errors.Is(err, adapters.ErrNotAuthenticated) {
				a.authState = adapters.AuthError
			}
			a.mu.Unlock()
			var rl *adapters.RateLimitError
			if errors.As(err, &rl) && rl.RetryAfter > 0 {
				backoff = rl.RetryAfter
			} else if errors.Is(err, adapters.ErrNotAuthenticated) {
				backoff = 30 * time.Second
			}
			if backoff < time.Second {
				backoff = time.Second
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff *= 2
			if backoff > 60*time.Second {
				backoff = 60 * time.Second
			}
			continue
		}
		backoff = time.Second
		a.mu.Lock()
		a.lastPollAt = now
		a.lastError = ""
		if a.authState == adapters.AuthError {
			a.authState = adapters.AuthReady
		}
		a.mu.Unlock()
		a.handleSecretaryUpdates(ctx, raw)
	}
}

func (a *BotAdapter) handleSecretaryUpdates(ctx context.Context, raw json.RawMessage) {
	var updates []tgUpdate
	if err := json.Unmarshal(raw, &updates); err != nil {
		a.mu.Lock()
		a.pollErrors++
		a.lastError = "invalid getUpdates response"
		a.mu.Unlock()
		return
	}
	for _, u := range updates {
		a.mu.Lock()
		if u.UpdateID+1 > a.offset {
			a.offset = u.UpdateID + 1
		}
		a.mu.Unlock()
		a.dispatchUpdateSafely(ctx, u)
	}
}

// dispatchUpdateSafely isolates a single malformed or unexpected update so one
// bad payload cannot stop polling for the rest of the batch or process.
func (a *BotAdapter) dispatchUpdateSafely(ctx context.Context, u tgUpdate) {
	defer func() {
		if r := recover(); r != nil {
			a.mu.Lock()
			a.pollErrors++
			a.lastError = "update handling error"
			a.mu.Unlock()
			slog.Error("telegram update handling panic", "account", a.accountID, "update_id", u.UpdateID)
		}
	}()
	switch {
	case u.CallbackQuery != nil:
		a.handleCallbackQuery(u.CallbackQuery)
	case u.Message != nil:
		a.handleIncomingMessage(u.Message, false)
	case u.EditedMessage != nil:
		a.handleIncomingMessage(u.EditedMessage, true)
	case u.BusinessConnection != nil:
		a.handleBusinessConnection(u.BusinessConnection)
	case u.BusinessMessage != nil:
		a.handleBusinessMessage(ctx, u.BusinessMessage, false)
	case u.EditedBusinessMessage != nil:
		a.handleBusinessMessage(ctx, u.EditedBusinessMessage, true)
	case u.DeletedBusinessMessages != nil:
		a.handleDeletedBusinessMessages(ctx, u.DeletedBusinessMessages)
	case u.MyChatMember != nil:
		a.handleMyChatMember(u.MyChatMember)
	case u.ChannelPost != nil:
		a.handleChannelPost(u.ChannelPost, false)
	case u.EditedChannelPost != nil:
		a.handleChannelPost(u.EditedChannelPost, true)
	}
}

func businessConnectionEvent(c *tgBusinessConnection, owner int64, now int64) adapters.SecretaryEvent {
	return adapters.SecretaryEvent{
		Kind:           "business_connection",
		ConnectionID:   c.ID,
		ConnectionKind: "business",
		OwnerUserID:    owner,
		UserChatID:     c.UserChatID,
		Username:       "",
		CanReply:       c.CanReply,
		IsEnabled:      c.IsEnabled,
		ConnectedAt:    c.Date,
		ChatID:         strconv.FormatInt(c.UserChatID, 10),
		Ts:             now,
	}
}

func (a *BotAdapter) storeBusinessConnection(c *tgBusinessConnection) (adapters.SecretaryEvent, bool) {
	if c == nil || c.ID == "" {
		return adapters.SecretaryEvent{}, false
	}
	var owner int64
	var username, first, last string
	if c.User != nil {
		owner = c.User.ID
		username, first, last = c.User.Username, c.User.FirstName, c.User.LastName
	}
	if !a.ownerAllowedUser(owner, username) {
		return adapters.SecretaryEvent{}, false
	}
	conn := &secConnection{
		ID: c.ID, Kind: "business", OwnerUserID: owner, UserChatID: c.UserChatID,
		Username: username, FirstName: first, LastName: last,
		CanReply: c.CanReply, IsEnabled: c.IsEnabled, ConnectedAt: c.Date,
	}
	a.mu.Lock()
	a.connections[c.ID] = conn
	if c.UserChatID != 0 {
		a.chatConn[strconv.FormatInt(c.UserChatID, 10)] = c.ID
	}
	if _, ok := a.approvals[c.ID]; !ok {
		a.approvals[c.ID] = "approved"
	}
	a.mu.Unlock()
	ev := businessConnectionEvent(c, owner, time.Now().Unix())
	ev.Username, ev.FirstName, ev.LastName = username, first, last
	return ev, true
}

func (a *BotAdapter) handleBusinessConnection(c *tgBusinessConnection) {
	ev, ok := a.storeBusinessConnection(c)
	if !ok {
		a.drop("business_connection")
		return
	}
	a.appendEvent(ev)
}

func (a *BotAdapter) fetchBusinessConnection(ctx context.Context, connectionID string) *secConnection {
	a.mu.Lock()
	existing := a.connections[connectionID]
	a.mu.Unlock()
	if existing != nil {
		cp := *existing
		return &cp
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var c tgBusinessConnection
	if err := a.call(fctx, "getBusinessConnection", map[string]any{"business_connection_id": connectionID}, &c); err != nil {
		return nil
	}
	if c.ID == "" {
		c.ID = connectionID
	}
	ev, ok := a.storeBusinessConnection(&c)
	if !ok {
		return nil
	}
	a.appendEvent(ev)
	a.mu.Lock()
	conn := a.connections[connectionID]
	var cp *secConnection
	if conn != nil {
		v := *conn
		cp = &v
	}
	a.mu.Unlock()
	return cp
}

func (a *BotAdapter) isOutgoingOwner(conn *secConnection, m *tgMessage) bool {
	if m.From == nil {
		return false
	}
	if conn != nil && m.From.ID == conn.OwnerUserID {
		return true
	}
	return a.botID != 0 && m.From.ID == a.botID
}

func (a *BotAdapter) handleBusinessMessage(ctx context.Context, m *tgMessage, edited bool) {
	if m == nil {
		return
	}
	kind := "business_message"
	if edited {
		kind = "edited_business_message"
	}
	connID := strings.TrimSpace(m.BusinessConnectionID)
	conn := a.fetchBusinessConnection(ctx, connID)
	if conn == nil || conn.Kind != "business" || !a.ownerAllowed(conn.OwnerUserID) {
		a.drop(kind)
		return
	}
	if !conn.IsEnabled || !a.connectionApproved(connID) {
		a.drop(kind)
		return
	}
	chatID := strconv.FormatInt(m.Chat.ID, 10)
	chat := m.Chat.toChat(a.accountID)
	chat.BusinessConnectionID = connID
	msg := m.toMessage(a.accountID, chatID)
	msg.IsOutgoing = a.isOutgoingOwner(conn, m)
	if msg.EditDate == 0 && edited {
		msg.EditDate = m.Date
	}
	a.mu.Lock()
	a.chatConn[chatID] = connID
	a.mu.Unlock()
	a.cacheSecretaryMessage(chat, msg)
	a.appendEvent(adapters.SecretaryEvent{
		Kind: kind, ConnectionID: connID, ConnectionKind: "business", OwnerUserID: conn.OwnerUserID,
		Username: conn.Username, FirstName: conn.FirstName, LastName: conn.LastName,
		ChatID: chatID, ChatTitle: chat.Title, Chat: &chat, Message: &msg, Ts: time.Now().Unix(),
	})
}

// handleIncomingMessage routes private owner DMs and group messages. For
// groups the bot must be present in the chat and the connection approved.
func (a *BotAdapter) handleIncomingMessage(m *tgMessage, edited bool) {
	if m == nil || m.From == nil {
		return
	}
	switch m.Chat.Type {
	case "group", "supergroup":
		a.handleGroupMessage(m, edited)
		return
	case "private":
		if edited {
			return
		}
		a.handleOwnerMessage(m)
		return
	default:
		a.drop("message")
	}
}

// handleGroupMessage detects bot membership in groups (including legacy
// connections created before an update was observed), then emits group
// messages for approved whitelisted group connections.
func (a *BotAdapter) handleGroupMessage(m *tgMessage, edited bool) {
	chatID := strconv.FormatInt(m.Chat.ID, 10)
	a.mu.Lock()
	connID := a.chatConn[chatID]
	var conn *secConnection
	if c := a.connections[connID]; c != nil && c.Kind == "group" {
		v := *c
		conn = &v
	}
	if conn == nil && a.primaryOwner != 0 {
		connID = "group:" + chatID
		created := &secConnection{
			ID: connID, Kind: "group", OwnerUserID: a.primaryOwner,
			ChatID: chatID, Title: m.Chat.Title, IsEnabled: true, ConnectedAt: m.Date,
		}
		a.connections[connID] = created
		a.chatConn[chatID] = connID
		if _, ok := a.approvals[connID]; !ok {
			a.approvals[connID] = "pending"
		}
		v := *created
		conn = &v
	}
	status := a.approvals[connID]
	a.mu.Unlock()
	if conn == nil {
		a.drop("group_message")
		return
	}
	if conn.ConnectedAt == m.Date && status == "pending" && !edited {
		a.appendEvent(adapters.SecretaryEvent{
			Kind: "group_connection", ConnectionID: conn.ID, ConnectionKind: "group",
			OwnerUserID: conn.OwnerUserID, ChatID: chatID, ChatTitle: m.Chat.Title,
			IsEnabled: true, ConnectedAt: conn.ConnectedAt, Ts: time.Now().Unix(),
		})
	}
	kind := "group_message"
	if edited {
		kind = "edited_group_message"
	}
	if !a.ownerAllowed(conn.OwnerUserID) || status != "approved" {
		a.drop(kind)
		return
	}
	chat := m.Chat.toChat(a.accountID)
	chat.BusinessConnectionID = conn.ID
	msg := m.toMessage(a.accountID, chatID)
	msg.IsOutgoing = (a.botID != 0 && m.From.ID == a.botID) || (conn.OwnerUserID != 0 && m.From.ID == conn.OwnerUserID)
	if msg.EditDate == 0 && edited {
		msg.EditDate = m.Date
	}
	a.cacheSecretaryMessage(chat, msg)
	a.appendEvent(adapters.SecretaryEvent{
		Kind: kind, ConnectionID: conn.ID, ConnectionKind: "group", OwnerUserID: conn.OwnerUserID,
		ChatID: chatID, ChatTitle: chat.Title, Chat: &chat, Message: &msg, Ts: time.Now().Unix(),
	})
}

// handleOwnerMessage accepts direct messages sent by the whitelisted owner to
// the bot. Non-whitelisted senders are dropped without storing identifiers.
func (a *BotAdapter) handleOwnerMessage(m *tgMessage) {
	if m == nil || m.From == nil || m.From.IsBot {
		return
	}
	if m.Chat.Type != "private" || m.Chat.ID != m.From.ID || !a.ownerAllowedUser(m.From.ID, m.From.Username) {
		a.drop("owner_message")
		return
	}
	chatID := strconv.FormatInt(m.Chat.ID, 10)
	chat := m.Chat.toChat(a.accountID)
	msg := m.toMessage(a.accountID, chatID)
	msg.ChatID = chatID
	a.appendEvent(adapters.SecretaryEvent{
		Kind: "owner_message", OwnerUserID: m.From.ID, Username: m.From.Username,
		FirstName: m.From.FirstName, LastName: m.From.LastName,
		ChatID: chatID, ChatTitle: chat.Title,
		Chat: &chat, Message: &msg, Ts: time.Now().Unix(),
	})
}

// handleCallbackQuery accepts inline keyboard presses from the whitelisted
// owner only. The service acknowledges the callback and dispatches the action.
func (a *BotAdapter) handleCallbackQuery(q *tgCallbackQuery) {
	if q == nil || q.From == nil || !a.ownerAllowedUser(q.From.ID, q.From.Username) {
		a.drop("owner_callback")
		return
	}
	chatID := ""
	var msg *adapters.Message
	if q.Message != nil {
		chatID = strconv.FormatInt(q.Message.Chat.ID, 10)
		v := q.Message.toMessage(a.accountID, chatID)
		msg = &v
	}
	data := q.Data
	if len(data) > 256 {
		data = data[:256]
	}
	a.appendEvent(adapters.SecretaryEvent{
		Kind: "owner_callback", OwnerUserID: q.From.ID, Username: q.From.Username,
		FirstName: q.From.FirstName, LastName: q.From.LastName,
		ChatID: chatID, CallbackID: q.ID, CallbackData: data, Message: msg, Ts: time.Now().Unix(),
	})
}

func (a *BotAdapter) handleDeletedBusinessMessages(ctx context.Context, d *tgDeletedBusinessMessages) {
	if d == nil {
		return
	}
	connID := strings.TrimSpace(d.BusinessConnectionID)
	conn := a.fetchBusinessConnection(ctx, connID)
	if conn == nil || conn.Kind != "business" || !a.ownerAllowed(conn.OwnerUserID) || !a.connectionApproved(connID) {
		a.drop("deleted_business_messages")
		return
	}
	chatID := strconv.FormatInt(d.Chat.ID, 10)
	ids := make([]string, 0, len(d.MessageIDs))
	remove := map[string]bool{}
	for _, id := range d.MessageIDs {
		s := strconv.FormatInt(id, 10)
		ids = append(ids, s)
		remove[s] = true
	}
	chat := d.Chat.toChat(a.accountID)
	chat.BusinessConnectionID = connID
	a.mu.Lock()
	if list, ok := a.messages[chatID]; ok {
		kept := list[:0]
		for _, m := range list {
			if remove[m.ID] {
				a.cacheBytes -= messageSize(&m)
				continue
			}
			kept = append(kept, m)
		}
		a.messages[chatID] = kept
		if a.cacheBytes < 0 {
			a.cacheBytes = 0
		}
	}
	a.mu.Unlock()
	a.appendEvent(adapters.SecretaryEvent{
		Kind: "deleted_business_messages", ConnectionID: connID, ConnectionKind: "business",
		OwnerUserID: conn.OwnerUserID, Username: conn.Username, ChatID: chatID, ChatTitle: chat.Title, Chat: &chat,
		MessageIDs: ids, Ts: time.Now().Unix(),
	})
}

func (a *BotAdapter) handleMyChatMember(u *tgChatMemberUpdated) {
	if u == nil {
		return
	}
	kind := ""
	switch u.Chat.Type {
	case "channel":
		kind = "channel"
	case "group", "supergroup":
		kind = "group"
	default:
		return
	}
	if u.NewChatMember.User.ID != 0 && a.botID != 0 && u.NewChatMember.User.ID != a.botID {
		return
	}
	actor := u.From.ID
	if !a.ownerAllowedUser(actor, u.From.Username) {
		a.drop("my_chat_member")
		return
	}
	activeStatus := func(s string) bool {
		return s == "administrator" || s == "creator" || s == "member"
	}
	active := activeStatus(u.NewChatMember.Status)
	oldActive := activeStatus(u.OldChatMember.Status)
	if active == oldActive && active {
		return
	}
	chatID := strconv.FormatInt(u.Chat.ID, 10)
	connID := kind + ":" + chatID
	conn := &secConnection{
		ID: connID, Kind: kind, OwnerUserID: actor, Username: u.From.Username,
		FirstName: u.From.FirstName, LastName: u.From.LastName,
		ChatID: chatID, Title: u.Chat.Title, IsEnabled: active, ConnectedAt: u.Date,
	}
	a.mu.Lock()
	prev := a.connections[connID]
	a.connections[connID] = conn
	a.chatConn[chatID] = connID
	if _, ok := a.approvals[connID]; !ok {
		a.approvals[connID] = "pending"
	}
	a.mu.Unlock()
	if prev == nil && !active {
		return
	}
	eventKind := "channel_connection"
	if kind == "group" {
		eventKind = "group_connection"
	}
	a.appendEvent(adapters.SecretaryEvent{
		Kind: eventKind, ConnectionID: connID, ConnectionKind: kind,
		OwnerUserID: actor, Username: u.From.Username, FirstName: u.From.FirstName, LastName: u.From.LastName,
		ChatID: chatID, ChatTitle: u.Chat.Title,
		IsEnabled: active, ConnectedAt: u.Date, Ts: time.Now().Unix(),
	})
}

func (a *BotAdapter) handleChannelPost(m *tgMessage, edited bool) {
	if m == nil {
		return
	}
	kind := "channel_post"
	if edited {
		kind = "edited_channel_post"
	}
	chatID := strconv.FormatInt(m.Chat.ID, 10)
	a.mu.Lock()
	connID := a.chatConn[chatID]
	var conn *secConnection
	if c := a.connections[connID]; c != nil {
		v := *c
		conn = &v
	}
	a.mu.Unlock()
	if conn == nil || conn.Kind != "channel" || !a.ownerAllowed(conn.OwnerUserID) || !a.connectionApproved(connID) {
		a.drop(kind)
		return
	}
	chat := m.Chat.toChat(a.accountID)
	chat.BusinessConnectionID = connID
	msg := m.toMessage(a.accountID, chatID)
	msg.IsOutgoing = a.botID != 0 && m.From != nil && m.From.ID == a.botID
	if msg.EditDate == 0 && edited {
		msg.EditDate = m.Date
	}
	a.cacheSecretaryMessage(chat, msg)
	a.appendEvent(adapters.SecretaryEvent{
		Kind: kind, ConnectionID: connID, ConnectionKind: "channel", OwnerUserID: conn.OwnerUserID,
		Username: conn.Username, FirstName: conn.FirstName, LastName: conn.LastName,
		ChatID: chatID, ChatTitle: chat.Title, Chat: &chat, Message: &msg, Ts: time.Now().Unix(),
	})
}

func messageSize(m *adapters.Message) int64 {
	if m == nil {
		return 0
	}
	n := int64(120 + len(m.Text) + len(m.SenderName) + len(m.SenderID) + len(m.ChatID))
	for _, a := range m.Attachments {
		n += int64(len(a.ID) + len(a.FileName) + len(a.RemoteID) + 32)
	}
	return n
}

func (a *BotAdapter) cacheSecretaryMessage(chat adapters.Chat, msg adapters.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.chats[chat.ID] = chat
	list := a.messages[chat.ID]
	replaced := false
	for i := range list {
		if list[i].ID == msg.ID {
			a.cacheBytes -= messageSize(&list[i])
			list[i] = msg
			a.cacheBytes += messageSize(&msg)
			replaced = true
			break
		}
	}
	if !replaced {
		a.messages[chat.ID] = append([]adapters.Message{msg}, list...)
		a.cacheBytes += messageSize(&msg)
	}
	if a.cacheLimitBytes > 0 {
		for a.cacheBytes > a.cacheLimitBytes {
			var oldestChat string
			oldestIdx := -1
			var oldestDate int64 = 1<<62 - 1
			for cid, msgs := range a.messages {
				if len(msgs) == 0 {
					continue
				}
				last := len(msgs) - 1
				if msgs[last].Date < oldestDate {
					oldestDate = msgs[last].Date
					oldestChat = cid
					oldestIdx = last
				}
			}
			if oldestIdx < 0 {
				break
			}
			victim := a.messages[oldestChat][oldestIdx]
			a.cacheBytes -= messageSize(&victim)
			a.messages[oldestChat] = a.messages[oldestChat][:oldestIdx]
			if a.cacheBytes < 0 {
				a.cacheBytes = 0
			}
		}
	}
}

// ---------- Secretary adapter interface ----------

func (a *BotAdapter) DrainSecretaryEvents() []adapters.SecretaryEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.secEvents) == 0 {
		return nil
	}
	out := a.secEvents
	a.secEvents = nil
	return out
}

func (a *BotAdapter) SecretaryState() adapters.SecretaryState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return adapters.SecretaryState{
		Offset: a.offset, LastPollAt: a.lastPollAt, LastError: a.lastError,
		PollErrors: a.pollErrors, Dropped: a.dropped,
	}
}

func (a *BotAdapter) SetSecretaryOffset(offset int64) {
	a.mu.Lock()
	if offset > a.offset {
		a.offset = offset
	}
	a.mu.Unlock()
}

func (a *BotAdapter) SeedSecretaryConnection(ev adapters.SecretaryEvent) {
	if ev.ConnectionID == "" {
		return
	}
	kind := ev.ConnectionKind
	if kind == "" {
		if ev.Kind == "channel_connection" || strings.HasPrefix(ev.ConnectionID, "channel:") {
			kind = "channel"
		} else {
			kind = "business"
		}
	}
	conn := &secConnection{
		ID: ev.ConnectionID, Kind: kind, OwnerUserID: ev.OwnerUserID, UserChatID: ev.UserChatID,
		Username: ev.Username, FirstName: ev.FirstName, LastName: ev.LastName,
		ChatID: ev.ChatID, Title: ev.ChatTitle, CanReply: ev.CanReply,
		IsEnabled: ev.IsEnabled, ConnectedAt: ev.ConnectedAt,
	}
	a.mu.Lock()
	a.connections[ev.ConnectionID] = conn
	if (kind == "channel" || kind == "group") && ev.ChatID != "" {
		a.chatConn[ev.ChatID] = ev.ConnectionID
	}
	if ev.UserChatID != 0 {
		a.chatConn[strconv.FormatInt(ev.UserChatID, 10)] = ev.ConnectionID
	}
	if ev.ConnectionStatus != "" {
		a.approvals[ev.ConnectionID] = ev.ConnectionStatus
	}
	a.mu.Unlock()
}

func (a *BotAdapter) SetSecretaryApproval(connectionID, status string) {
	switch status {
	case "approved", "pending", "rejected":
	default:
		return
	}
	if connectionID == "" {
		return
	}
	a.mu.Lock()
	a.approvals[connectionID] = status
	a.mu.Unlock()
}

// connectionFor resolves and validates the connection for an outgoing call. It
// returns ("", "channel", nil) for channels because channel posts are sent via
// chat_id without business_connection_id.
func (a *BotAdapter) connectionFor(ctx context.Context, chatID string) (string, string, error) {
	if !a.secretary {
		return "", "", nil
	}
	connID := adapters.BusinessConnectionIDFromContext(ctx)
	a.mu.Lock()
	if connID == "" {
		connID = a.chatConn[chatID]
	}
	if connID == "" {
		for id, c := range a.connections {
			if c.UserChatID != 0 && strconv.FormatInt(c.UserChatID, 10) == chatID {
				connID = id
				break
			}
			if c.ChatID == chatID {
				connID = id
				break
			}
		}
	}
	var conn *secConnection
	if c := a.connections[connID]; c != nil {
		v := *c
		conn = &v
	}
	status := a.approvals[connID]
	a.mu.Unlock()
	if connID == "" || conn == nil {
		return "", "", errors.New("telegram secretary: chat is not linked to a business connection or approved channel")
	}
	if !a.ownerAllowed(conn.OwnerUserID) {
		return "", "", errors.New("telegram secretary: chat owner is not whitelisted")
	}
	if status != "approved" {
		return "", "", errors.New("telegram secretary: connection is not approved")
	}
	if conn.Kind == "business" {
		if !conn.IsEnabled || !conn.CanReply {
			return "", "", errors.New("telegram secretary: business connection cannot reply")
		}
		return connID, conn.Kind, nil
	}
	if (conn.Kind == "channel" || conn.Kind == "group") && !conn.IsEnabled {
		return "", "", errors.New("telegram secretary: channel or group connection is disabled")
	}
	return "", conn.Kind, nil
}

func (a *BotAdapter) applyBusiness(ctx context.Context, chatID string, params map[string]any) error {
	connID, kind, err := a.connectionFor(ctx, chatID)
	if err != nil {
		return err
	}
	if kind == "business" && connID != "" {
		params["business_connection_id"] = connID
	}
	return nil
}

func ownerKeyboard(buttons [][]adapters.OwnerButton) map[string]any {
	if len(buttons) == 0 {
		return nil
	}
	rows := make([][]map[string]any, 0, len(buttons))
	for _, row := range buttons {
		out := make([]map[string]any, 0, len(row))
		for _, b := range row {
			out = append(out, map[string]any{"text": b.Text, "callback_data": b.Data})
		}
		rows = append(rows, out)
	}
	return map[string]any{"inline_keyboard": rows}
}

// SendOwnerDM sends a private message to the whitelisted owner. It deliberately
// never includes business_connection_id: owner communication goes through the
// bot's own private chat.
func (a *BotAdapter) SendOwnerDM(ctx context.Context, ownerUserID int64, text string, buttons [][]adapters.OwnerButton) (adapters.Message, error) {
	if !a.ownerAllowed(ownerUserID) {
		return adapters.Message{}, errors.New("telegram secretary: owner is not whitelisted")
	}
	chatID := strconv.FormatInt(ownerUserID, 10)
	params := map[string]any{"chat_id": chatID, "text": text}
	if kb := ownerKeyboard(buttons); kb != nil {
		params["reply_markup"] = kb
	}
	var m tgMessage
	if err := a.call(ctx, "sendMessage", params, &m); err != nil {
		return adapters.Message{}, err
	}
	if m.MessageID == 0 {
		return adapters.Message{ID: "", ChatID: chatID, AccountID: a.accountID, Messenger: "telegram", Text: text}, nil
	}
	msg := m.toMessage(a.accountID, chatID)
	msg.IsOutgoing = true
	return msg, nil
}

// EditOwnerDM edits a message previously sent to the owner private chat and can
// remove or replace its inline keyboard.
func (a *BotAdapter) EditOwnerDM(ctx context.Context, ownerUserID int64, messageID, text string, buttons [][]adapters.OwnerButton) error {
	if !a.ownerAllowed(ownerUserID) {
		return errors.New("telegram secretary: owner is not whitelisted")
	}
	params := map[string]any{"chat_id": strconv.FormatInt(ownerUserID, 10), "message_id": messageID, "text": text}
	if kb := ownerKeyboard(buttons); kb != nil {
		params["reply_markup"] = kb
	} else {
		// Explicitly clear the inline keyboard when finalizing a draft.
		params["reply_markup"] = map[string]any{"inline_keyboard": []any{}}
	}
	return a.call(ctx, "editMessageText", params, nil)
}

// AnswerCallback acknowledges an inline button press so the client stops
// showing a loading spinner.
func (a *BotAdapter) AnswerCallback(ctx context.Context, callbackID, text string) error {
	if callbackID == "" {
		return nil
	}
	params := map[string]any{"callback_query_id": callbackID}
	if strings.TrimSpace(text) != "" {
		params["text"] = text
	}
	return a.call(ctx, "answerCallbackQuery", params, nil)
}

// SanitizeError is exported for service-level defense in depth when an adapter
// error is surfaced to audit or API responses.
func (a *BotAdapter) SanitizeError(err error) error { return a.sanitize(err) }
