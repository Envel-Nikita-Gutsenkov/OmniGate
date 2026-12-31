// Package telegram implements official Telegram integrations.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/adapters"
)

// BotAdapter implements the official Telegram Bot API (HTTP). It does not access
// personal conversation history; capabilities reflect only Bot API features.
type BotAdapter struct {
	adapters.BaseAdapter
	accountID string
	token     string
	baseURL   string
	client    *http.Client

	secretary       bool
	pollTimeout     time.Duration
	pollClient      *http.Client
	allowedOwners   map[int64]bool
	allowedNames    map[string]bool
	primaryOwner    int64
	cacheLimitBytes int64
	botID           int64

	mu            sync.Mutex
	started       bool
	authState     adapters.AuthState
	info          adapters.AccountInfo
	chats         map[string]adapters.Chat
	messages      map[string][]adapters.Message
	observedChats []adapters.Chat
	observedMsgs  []adapters.Message

	pollCancel  context.CancelFunc
	pollWG      sync.WaitGroup
	secEvents   []adapters.SecretaryEvent
	offset      int64
	lastPollAt  int64
	lastError   string
	pollErrors  int64
	dropped     int64
	connections map[string]*secConnection
	chatConn    map[string]string
	approvals   map[string]string
	cacheBytes  int64
}

// BotConfig creates an official Telegram Bot API adapter.
func NewBot(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	token := strings.TrimSpace(cfg["bot_token"])
	if token == "" {
		return nil, errors.New("telegram bot_token is required")
	}
	base := strings.TrimSpace(cfg["api_base"])
	if base == "" {
		base = "https://api.telegram.org"
	}
	secretary := isTrue(cfg["secretary"])
	allowed := map[int64]bool{}
	for _, raw := range strings.FieldsFunc(cfg["allowed_user_ids"], func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && n > 0 {
			allowed[n] = true
		}
	}
	allowedNames := map[string]bool{}
	for _, raw := range strings.FieldsFunc(cfg["allowed_usernames"], func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	}) {
		name := normalizeBotUsername(raw)
		if len(name) >= 5 {
			allowedNames[name] = true
		}
	}
	if secretary && len(allowed) == 0 && len(allowedNames) == 0 {
		allowed[100000001] = true
	}
	var primaryOwner int64
	for id := range allowed {
		if primaryOwner == 0 || id < primaryOwner {
			primaryOwner = id
		}
	}
	pollTimeout := 30
	if n, err := strconv.Atoi(strings.TrimSpace(cfg["poll_timeout_seconds"])); err == nil {
		pollTimeout = n
	}
	if pollTimeout < 1 {
		pollTimeout = 30
	}
	if pollTimeout > 60 {
		pollTimeout = 60
	}
	limitMB := 0
	if secretary {
		limitMB = 100
		if n, err := strconv.Atoi(strings.TrimSpace(cfg["cache_limit_mb"])); err == nil && n > 0 {
			limitMB = n
		}
		if limitMB > 4096 {
			limitMB = 4096
		}
	}
	t := time.Duration(pollTimeout) * time.Second
	return &BotAdapter{
		accountID: accountID, token: token, baseURL: strings.TrimRight(base, "/"),
		client:          &http.Client{Timeout: 30 * time.Second},
		secretary:       secretary,
		pollTimeout:     t,
		pollClient:      &http.Client{Timeout: t + 20*time.Second},
		allowedOwners:   allowed,
		allowedNames:    allowedNames,
		primaryOwner:    primaryOwner,
		cacheLimitBytes: int64(limitMB) << 20,
		authState:       adapters.AuthUnauthenticated,
		chats:           map[string]adapters.Chat{},
		messages:        map[string][]adapters.Message{},
		connections:     map[string]*secConnection{},
		chatConn:        map[string]string{},
		approvals:       map[string]string{},
	}, nil
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (a *BotAdapter) Messenger() string { return "telegram" }

func (a *BotAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.bot_token":         adapters.CapSupported,
		"auth.personal_tdlib":    adapters.CapRequiresConfiguration,
		"chats.list":             adapters.CapSupported,
		"chats.read_metadata":    adapters.CapSupported,
		"chats.read_history":     adapters.CapUnsupported,
		"chats.search":           adapters.CapUnsupported,
		"chats.read_members":     adapters.CapRequiresAuthorization,
		"chats.mark_read":        adapters.CapUnsupported,
		"messages.read":          adapters.CapRequiresAuthorization,
		"messages.send":          adapters.CapSupported,
		"messages.reply":         adapters.CapSupported,
		"messages.edit_own":      adapters.CapSupported,
		"messages.delete_own":    adapters.CapSupported,
		"messages.delete_others": adapters.CapRequiresAuthorization,
		"messages.forward":       adapters.CapSupported,
		"messages.react":         adapters.CapSupported,
		"messages.schedule":      adapters.CapUnsupported,
		"attachments.list":       adapters.CapSupported,
		"attachments.download":   adapters.CapSupported,
		"attachments.send":       adapters.CapSupported,
		"contacts.list":          adapters.CapUnsupported,
		"export":                 adapters.CapRequiresAuthorization,
	}
}

func (a *BotAdapter) Start(ctx context.Context) error {
	var me struct {
		ID        int64  `json:"id"`
		IsBot     bool   `json:"is_bot"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	if err := a.call(ctx, "getMe", nil, &me); err != nil {
		a.mu.Lock()
		a.authState = adapters.AuthError
		a.mu.Unlock()
		return err
	}
	a.mu.Lock()
	a.info = adapters.AccountInfo{
		ID: a.accountID, Messenger: "telegram", DisplayName: strings.TrimSpace(me.FirstName + " " + me.LastName),
		Username: me.Username, IsBot: me.IsBot,
	}
	a.started = true
	a.botID = me.ID
	a.authState = adapters.AuthReady
	startPoll := a.secretary && a.pollCancel == nil
	if startPoll {
		pctx, cancel := context.WithCancel(context.Background())
		a.pollCancel = cancel
		a.pollWG.Add(1)
		go func() {
			defer a.pollWG.Done()
			a.pollLoop(pctx)
		}()
	}
	a.mu.Unlock()
	return nil
}

func (a *BotAdapter) Stop() {
	a.mu.Lock()
	a.started = false
	cancel := a.pollCancel
	a.pollCancel = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		a.pollWG.Wait()
	}
}

func (a *BotAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Description string          `json:"description"`
	ErrorCode   int             `json:"error_code"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (a *BotAdapter) do(ctx context.Context, method string, body io.Reader, contentType string) (json.RawMessage, error) {
	return a.doWithClient(ctx, a.client, method, body, contentType)
}

func (a *BotAdapter) doWithClient(ctx context.Context, client *http.Client, method string, body io.Reader, contentType string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/bot"+a.token+"/"+method, body)
	if err != nil {
		return nil, a.sanitize(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, a.sanitize(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, a.sanitize(err)
	}
	var out apiResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("telegram invalid response (status %d)", resp.StatusCode)
	}
	if !out.OK {
		if out.ErrorCode == 429 || out.Parameters.RetryAfter > 0 {
			wait := time.Duration(out.Parameters.RetryAfter) * time.Second
			if wait <= 0 {
				wait = 30 * time.Second
			}
			return nil, &adapters.RateLimitError{RetryAfter: wait, Operation: method, Reason: out.Description}
		}
		if out.ErrorCode == 401 || out.ErrorCode == 404 {
			return nil, adapters.ErrNotAuthenticated
		}
		return nil, a.sanitize(fmt.Errorf("telegram %s error %d: %s", method, out.ErrorCode, out.Description))
	}
	return out.Result, nil
}

func (a *BotAdapter) call(ctx context.Context, method string, params map[string]any, out any) error {
	var body io.Reader
	ct := ""
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		ct = "application/json"
	}
	raw, err := a.do(ctx, method, body, ct)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type tgChat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

func (c tgChat) toChat(accountID string) adapters.Chat {
	title := c.Title
	if title == "" {
		title = strings.TrimSpace(c.FirstName + " " + c.LastName)
	}
	if title == "" {
		title = c.Username
	}
	if title == "" {
		title = strconv.FormatInt(c.ID, 10)
	}
	return adapters.Chat{
		ID: strconv.FormatInt(c.ID, 10), AccountID: accountID, Messenger: "telegram",
		Type: c.Type, Title: title, Username: c.Username,
	}
}

type tgMessage struct {
	MessageID            int64   `json:"message_id"`
	Date                 int64   `json:"date"`
	EditDate             int64   `json:"edit_date"`
	BusinessConnectionID string  `json:"business_connection_id"`
	Chat                 tgChat  `json:"chat"`
	SenderChat           *tgChat `json:"sender_chat"`
	From                 *struct {
		ID        int64  `json:"id"`
		IsBot     bool   `json:"is_bot"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	} `json:"from"`
	Text     string     `json:"text"`
	Caption  string     `json:"caption"`
	ReplyTo  *tgMessage `json:"reply_to_message"`
	Document *tgFile    `json:"document"`
	Photo    []tgPhoto  `json:"photo"`
	Audio    *tgFile    `json:"audio"`
	Video    *tgFile    `json:"video"`
	Voice    *tgFile    `json:"voice"`
	Sticker  *tgFile    `json:"sticker"`
}

type tgFile struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
}

type tgPhoto struct {
	FileID   string `json:"file_id"`
	FileSize int64  `json:"file_size"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

func (m tgMessage) toMessage(accountID, chatID string) adapters.Message {
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	out := adapters.Message{
		ID: strconv.FormatInt(m.MessageID, 10), ChatID: chatID, AccountID: accountID, Messenger: "telegram",
		Date: m.Date, EditDate: m.EditDate, Text: text, IsOutgoing: false,
	}
	if m.From != nil {
		out.SenderID = strconv.FormatInt(m.From.ID, 10)
		out.SenderName = strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)
		if out.SenderName == "" {
			out.SenderName = m.From.Username
		}
	}
	if out.SenderID == "" && m.SenderChat != nil {
		out.SenderID = strconv.FormatInt(m.SenderChat.ID, 10)
		out.SenderName = m.SenderChat.Title
		if out.SenderName == "" {
			out.SenderName = m.SenderChat.Username
		}
	}
	if out.SenderID == "" {
		out.SenderID = chatID
		out.SenderName = m.Chat.Title
	}
	if m.ReplyTo != nil {
		out.ReplyToID = strconv.FormatInt(m.ReplyTo.MessageID, 10)
	}
	addFile := func(f *tgFile, typ string) {
		if f == nil {
			return
		}
		out.Attachments = append(out.Attachments, adapters.Attachment{
			ID: f.FileID, RemoteID: f.FileID, Type: typ, FileName: f.FileName, MimeType: f.MimeType, SizeBytes: f.FileSize,
		})
	}
	addFile(m.Document, "document")
	addFile(m.Audio, "audio")
	addFile(m.Video, "video")
	addFile(m.Voice, "voice")
	addFile(m.Sticker, "sticker")
	if len(m.Photo) > 0 {
		p := m.Photo[len(m.Photo)-1]
		out.Attachments = append(out.Attachments, adapters.Attachment{
			ID: p.FileID, RemoteID: p.FileID, Type: "photo", SizeBytes: p.FileSize, Width: p.Width, Height: p.Height,
		})
	}
	return out
}

func (a *BotAdapter) injectChatAndMessage(c tgChat, m *tgMessage) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ch := c.toChat(a.accountID)
	if old, ok := a.chats[ch.ID]; ok {
		if ch.Title == "" {
			ch.Title = old.Title
		}
	}
	a.chats[ch.ID] = ch
	if m != nil {
		msg := m.toMessage(a.accountID, ch.ID)
		dup := false
		for _, existing := range a.messages[ch.ID] {
			if existing.ID == msg.ID {
				dup = true
				break
			}
		}
		if !dup {
			a.messages[ch.ID] = append([]adapters.Message{msg}, a.messages[ch.ID]...)
		}
	}
}

// HandleUpdate ingests a Telegram Update received through an authorized webhook.
func (a *BotAdapter) HandleUpdate(update map[string]any) {
	data, _ := json.Marshal(update)
	var u struct {
		Message       *tgMessage `json:"message"`
		EditedMessage *tgMessage `json:"edited_message"`
	}
	if err := json.Unmarshal(data, &u); err != nil {
		return
	}
	if u.Message != nil {
		a.injectChatAndMessage(u.Message.Chat, u.Message)
		a.recordObserved(u.Message.Chat, u.Message)
	}
	if u.EditedMessage != nil {
		a.injectChatAndMessage(u.EditedMessage.Chat, u.EditedMessage)
		a.recordObserved(u.EditedMessage.Chat, u.EditedMessage)
	}
}

func (a *BotAdapter) recordObserved(c tgChat, m *tgMessage) {
	ch := c.toChat(a.accountID)
	a.mu.Lock()
	a.observedChats = append(a.observedChats, ch)
	if m != nil {
		a.observedMsgs = append(a.observedMsgs, m.toMessage(a.accountID, ch.ID))
	}
	a.mu.Unlock()
}

// DrainObserved returns chats and messages observed since the last drain.
func (a *BotAdapter) DrainObserved() ([]adapters.Chat, []adapters.Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	chats, msgs := a.observedChats, a.observedMsgs
	a.observedChats, a.observedMsgs = nil, nil
	return chats, msgs
}

func (a *BotAdapter) GetAccountInfo(ctx context.Context) (adapters.AccountInfo, error) {
	a.mu.Lock()
	info := a.info
	a.mu.Unlock()
	if info.ID != "" {
		return info, nil
	}
	return adapters.AccountInfo{ID: a.accountID, Messenger: "telegram"}, nil
}

// ListChats returns cached chats. In secretary mode long polling owns
// getUpdates, so a second getUpdates call (which would conflict with the
// active poller) is never issued.
func (a *BotAdapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if !a.secretary {
		var updates []struct {
			Message       *tgMessage `json:"message"`
			EditedMessage *tgMessage `json:"edited_message"`
		}
		if err := a.call(ctx, "getUpdates", map[string]any{"limit": 100, "timeout": 0, "allowed_updates": []string{"message", "edited_message"}}, &updates); err != nil {
			return nil, err
		}
		for _, u := range updates {
			if u.Message != nil {
				a.injectChatAndMessage(u.Message.Chat, u.Message)
			}
			if u.EditedMessage != nil {
				a.injectChatAndMessage(u.EditedMessage.Chat, u.EditedMessage)
			}
		}
	}
	a.mu.Lock()
	all := make([]adapters.Chat, 0, len(a.chats))
	for _, c := range a.chats {
		all = append(all, c)
	}
	a.mu.Unlock()
	// Stable order by ID.
	for i := 0; i < len(all); i++ {
		for j := i + 1; j < len(all); j++ {
			if all[j].ID < all[i].ID {
				all[i], all[j] = all[j], all[i]
			}
		}
	}
	if offset >= len(all) {
		return []adapters.Chat{}, nil
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	return all[offset:end], nil
}

func (a *BotAdapter) GetChat(ctx context.Context, chatID string) (adapters.Chat, error) {
	a.mu.Lock()
	if c, ok := a.chats[chatID]; ok {
		a.mu.Unlock()
		return c, nil
	}
	a.mu.Unlock()
	var c tgChat
	if err := a.call(ctx, "getChat", map[string]any{"chat_id": chatID}, &c); err != nil {
		return adapters.Chat{}, err
	}
	ch := c.toChat(a.accountID)
	a.mu.Lock()
	a.chats[ch.ID] = ch
	a.mu.Unlock()
	return ch, nil
}

func (a *BotAdapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	// Bot API provides no method to fetch historical messages. Only messages
	// observed via updates/webhook are returned; this is not personal history.
	a.mu.Lock()
	defer a.mu.Unlock()
	all := a.messages[req.ChatID]
	out := make([]adapters.Message, 0, len(all))
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	for _, m := range all {
		if len(out) >= limit {
			break
		}
		if req.Query != "" && !strings.Contains(strings.ToLower(m.Text), strings.ToLower(req.Query)) {
			continue
		}
		if !req.DateFrom.IsZero() && m.Date < req.DateFrom.Unix() {
			continue
		}
		if !req.DateTo.IsZero() && m.Date > req.DateTo.Unix() {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (a *BotAdapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	return a.GetHistory(ctx, req)
}

func (a *BotAdapter) GetMessage(ctx context.Context, chatID, messageID string) (adapters.Message, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range a.messages[chatID] {
		if m.ID == messageID {
			return m, nil
		}
	}
	return adapters.Message{}, errors.New("message not available in bot cache")
}

func (a *BotAdapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	if req.AttachmentName != "" || len(req.AttachmentData) > 0 {
		return a.SendAttachment(ctx, req)
	}
	params := map[string]any{"chat_id": req.ChatID, "text": req.Text}
	if req.Format == "html" {
		params["parse_mode"] = "HTML"
	}
	if req.ReplyToID != "" {
		if id, err := strconv.ParseInt(req.ReplyToID, 10, 64); err == nil {
			params["reply_parameters"] = map[string]any{"message_id": id}
		}
	}
	if err := a.applyBusiness(ctx, req.ChatID, params); err != nil {
		return adapters.Message{}, err
	}
	var m tgMessage
	if err := a.call(ctx, "sendMessage", params, &m); err != nil {
		return adapters.Message{}, err
	}
	if m.Chat.ID == 0 {
		m.Chat.ID, _ = strconv.ParseInt(req.ChatID, 10, 64)
	}
	msg := m.toMessage(a.accountID, req.ChatID)
	msg.IsOutgoing = true
	a.mu.Lock()
	a.messages[req.ChatID] = append([]adapters.Message{msg}, a.messages[req.ChatID]...)
	a.mu.Unlock()
	return msg, nil
}

func (a *BotAdapter) SendAttachment(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("chat_id", req.ChatID)
	connID, kind, err := a.connectionFor(ctx, req.ChatID)
	if err != nil {
		return adapters.Message{}, err
	}
	if kind == "business" && connID != "" {
		_ = w.WriteField("business_connection_id", connID)
	}
	if req.ReplyToID != "" {
		_ = w.WriteField("reply_to_message_id", req.ReplyToID)
	}
	if req.AttachmentName == "" {
		req.AttachmentName = "file.bin"
	}
	fw, err := w.CreateFormFile("document", req.AttachmentName)
	if err != nil {
		return adapters.Message{}, err
	}
	if _, err := fw.Write(req.AttachmentData); err != nil {
		return adapters.Message{}, err
	}
	w.Close()
	raw, err := a.do(ctx, "sendDocument", &buf, w.FormDataContentType())
	if err != nil {
		return adapters.Message{}, err
	}
	var m tgMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return adapters.Message{}, err
	}
	msg := m.toMessage(a.accountID, req.ChatID)
	msg.IsOutgoing = true
	a.mu.Lock()
	a.messages[req.ChatID] = append([]adapters.Message{msg}, a.messages[req.ChatID]...)
	a.mu.Unlock()
	return msg, nil
}

func (a *BotAdapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}
	if err := a.applyBusiness(ctx, chatID, params); err != nil {
		return adapters.Message{}, err
	}
	if err := a.call(ctx, "editMessageText", params, nil); err != nil {
		return adapters.Message{}, err
	}
	return adapters.Message{ID: messageID, ChatID: chatID, AccountID: a.accountID, Messenger: "telegram", Text: text, EditDate: time.Now().Unix()}, nil
}

func (a *BotAdapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID}
	if err := a.applyBusiness(ctx, chatID, params); err != nil {
		return err
	}
	return a.call(ctx, "deleteMessage", params, nil)
}

func (a *BotAdapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	params := map[string]any{"chat_id": toChatID, "from_chat_id": fromChatID, "message_id": messageID}
	if err := a.applyBusiness(ctx, toChatID, params); err != nil {
		return adapters.Message{}, err
	}
	var m tgMessage
	err := a.call(ctx, "copyMessage", params, &m)
	if err != nil {
		return adapters.Message{}, err
	}
	return m.toMessage(a.accountID, toChatID), nil
}

func (a *BotAdapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	params := map[string]any{
		"chat_id": chatID, "message_id": messageID,
		"reaction": []map[string]any{{"type": "emoji", "emoji": emoji}},
	}
	if err := a.applyBusiness(ctx, chatID, params); err != nil {
		return err
	}
	return a.call(ctx, "setMessageReaction", params, nil)
}

func (a *BotAdapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	params := map[string]any{"chat_id": chatID, "message_id": messageID, "reaction": []any{}}
	if err := a.applyBusiness(ctx, chatID, params); err != nil {
		return err
	}
	return a.call(ctx, "setMessageReaction", params, nil)
}

func (a *BotAdapter) MarkAsRead(ctx context.Context, chatID string) error {
	return adapters.ErrUnsupported
}

func (a *BotAdapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	var n int
	if err := a.call(ctx, "getChatMemberCount", map[string]any{"chat_id": chatID}, &n); err != nil {
		return nil, err
	}
	return []adapters.Member{{ID: chatID, Name: fmt.Sprintf("%d members (list requires admin rights)", n), Role: "unknown"}}, nil
}

func (a *BotAdapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	return nil, adapters.ErrUnsupported
}

func (a *BotAdapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	var f struct {
		FileID   string `json:"file_id"`
		FileSize int64  `json:"file_size"`
		FilePath string `json:"file_path"`
	}
	if err := a.call(ctx, "getFile", map[string]any{"file_id": attachmentID}, &f); err != nil {
		return nil, adapters.Attachment{}, err
	}
	if maxBytes > 0 && f.FileSize > maxBytes {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment exceeds size limit")
	}
	dlURL := a.baseURL + "/file/bot" + a.token + "/" + url.PathEscape(f.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, adapters.Attachment{}, a.sanitize(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, adapters.Attachment{}, fmt.Errorf("telegram file download status %d", resp.StatusCode)
	}
	limit := maxBytes
	if limit <= 0 {
		limit = 512 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if int64(len(data)) > limit {
		return nil, adapters.Attachment{}, fmt.Errorf("attachment exceeds size limit")
	}
	att := adapters.Attachment{ID: attachmentID, RemoteID: attachmentID, FileName: fileNameFromPath(f.FilePath), SizeBytes: int64(len(data))}
	return data, att, nil
}

func fileNameFromPath(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (a *BotAdapter) Logout(ctx context.Context) error {
	a.mu.Lock()
	cancel := a.pollCancel
	a.pollCancel = nil
	a.started = false
	a.authState = adapters.AuthUnauthenticated
	a.mu.Unlock()
	if cancel != nil {
		cancel()
		a.pollWG.Wait()
	}
	return nil
}

func (a *BotAdapter) HealthCheck(ctx context.Context) error {
	if err := a.call(ctx, "getMe", nil, nil); err != nil {
		return err
	}
	return nil
}

// OptionalTDLibConfig documents optional TDLib configuration fields.
func OptionalTDLibConfig() string { return os.Getenv("GATEWAY_TDLIB_ENABLED") }
