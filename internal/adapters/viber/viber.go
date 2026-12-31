// Package viber implements the official Viber REST bot API adapter.
package viber

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/adapters"
)

type BotAdapter struct {
	adapters.BaseAdapter
	accountID string
	token     string
	baseURL   string
	client    *http.Client

	mu            sync.Mutex
	started       bool
	authState     adapters.AuthState
	info          adapters.AccountInfo
	senderName    string
	chats         map[string]adapters.Chat
	messages      map[string][]adapters.Message
	observedChats []adapters.Chat
	observedMsgs  []adapters.Message
	nextID        int64
}

func NewBot(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	token := strings.TrimSpace(cfg["auth_token"])
	if token == "" {
		return nil, errors.New("viber auth_token is required")
	}
	base := strings.TrimSpace(cfg["api_base"])
	if base == "" {
		base = "https://chatapi.viber.com/pa"
	}
	return &BotAdapter{
		accountID: accountID, token: token, baseURL: strings.TrimRight(base, "/"),
		client: &http.Client{Timeout: 30 * time.Second}, authState: adapters.AuthUnauthenticated,
		chats: map[string]adapters.Chat{}, messages: map[string][]adapters.Message{},
	}, nil
}

func (a *BotAdapter) Messenger() string { return "viber" }

func (a *BotAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.bot_token":       adapters.CapSupported,
		"auth.personal_import": adapters.CapRequiresAuthorization,
		"chats.list":           adapters.CapSupported,
		"chats.read_metadata":  adapters.CapSupported,
		"chats.read_history":   adapters.CapUnsupported,
		"chats.search":         adapters.CapUnsupported,
		"chats.read_members":   adapters.CapUnsupported,
		"chats.mark_read":      adapters.CapUnsupported,
		"messages.read":        adapters.CapRequiresAuthorization,
		"messages.send":        adapters.CapSupported,
		"messages.reply":       adapters.CapRequiresConfiguration,
		"messages.edit_own":    adapters.CapUnsupported,
		"messages.delete_own":  adapters.CapUnsupported,
		"messages.forward":     adapters.CapUnsupported,
		"messages.react":       adapters.CapUnsupported,
		"messages.schedule":    adapters.CapUnsupported,
		"attachments.list":     adapters.CapUnsupported,
		"attachments.download": adapters.CapUnsupported,
		"attachments.send":     adapters.CapRequiresConfiguration,
		"contacts.list":        adapters.CapUnsupported,
		"export":               adapters.CapSupported,
	}
}

func (a *BotAdapter) Start(ctx context.Context) error {
	var out struct {
		Status        int    `json:"status"`
		StatusMessage string `json:"status_message"`
		ID            string `json:"id"`
		Name          string `json:"name"`
		URI           string `json:"uri"`
	}
	if err := a.call(ctx, "get_account_info", map[string]any{}, &out); err != nil {
		a.mu.Lock()
		a.authState = adapters.AuthError
		a.mu.Unlock()
		return err
	}
	if out.Status != 0 {
		return fmt.Errorf("viber get_account_info status %d: %s", out.Status, out.StatusMessage)
	}
	a.mu.Lock()
	a.senderName = out.Name
	a.info = adapters.AccountInfo{ID: a.accountID, Messenger: "viber", DisplayName: out.Name, Username: out.URI, IsBot: true}
	a.started = true
	a.authState = adapters.AuthReady
	a.mu.Unlock()
	return nil
}

func (a *BotAdapter) Stop() {
	a.mu.Lock()
	a.started = false
	a.mu.Unlock()
}

func (a *BotAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

func (a *BotAdapter) call(ctx context.Context, method string, payload map[string]any, out any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/"+method, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Viber-Auth-Token", a.token)
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return &adapters.RateLimitError{RetryAfter: 60 * time.Second, Operation: method, Reason: "viber rate limit"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return adapters.ErrNotAuthenticated
	}
	var base struct {
		Status        int    `json:"status"`
		StatusMessage string `json:"status_message"`
	}
	if err := json.Unmarshal(body, &base); err != nil {
		return fmt.Errorf("viber invalid response %d", resp.StatusCode)
	}
	if base.Status != 0 {
		// Status 12 = too many requests in Viber API.
		if base.Status == 12 {
			return &adapters.RateLimitError{RetryAfter: 60 * time.Second, Operation: method, Reason: base.StatusMessage}
		}
		return fmt.Errorf("viber %s status %d: %s", method, base.Status, base.StatusMessage)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return err
		}
	}
	return nil
}

// HandleUpdate ingests a Viber webhook callback after signature validation by the API layer.
func (a *BotAdapter) HandleUpdate(payload map[string]any) {
	event, _ := payload["event"].(string)
	if event != "message" && event != "seen" {
		return
	}
	sender, _ := payload["sender"].(map[string]any)
	if sender == nil {
		return
	}
	userID, _ := sender["id"].(string)
	name, _ := sender["name"].(string)
	if userID == "" {
		return
	}
	msgObj, _ := payload["message"].(map[string]any)
	text, _ := msgObj["text"].(string)
	ts, _ := payload["timestamp"].(float64)
	a.mu.Lock()
	defer a.mu.Unlock()
	ch := adapters.Chat{ID: userID, AccountID: a.accountID, Messenger: "viber", Type: "private", Title: name}
	if ch.Title == "" {
		ch.Title = userID
	}
	a.chats[userID] = ch
	a.observedChats = append(a.observedChats, ch)
	if event == "message" {
		a.nextID++
		m := adapters.Message{
			ID: strconv.FormatInt(a.nextID, 10), ChatID: userID, AccountID: a.accountID, Messenger: "viber",
			SenderID: userID, SenderName: name, Date: int64(ts / 1000), Text: text,
		}
		a.messages[userID] = append([]adapters.Message{m}, a.messages[userID]...)
		a.observedMsgs = append(a.observedMsgs, m)
	}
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
	defer a.mu.Unlock()
	if a.info.ID != "" {
		return a.info, nil
	}
	return adapters.AccountInfo{ID: a.accountID, Messenger: "viber"}, nil
}

func (a *BotAdapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	a.mu.Lock()
	all := make([]adapters.Chat, 0, len(a.chats))
	for _, c := range a.chats {
		all = append(all, c)
	}
	a.mu.Unlock()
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
	defer a.mu.Unlock()
	if c, ok := a.chats[chatID]; ok {
		return c, nil
	}
	return adapters.Chat{}, errors.New("chat not found in bot state")
}

func (a *BotAdapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	// Viber bot API offers no history endpoint; only webhook-observed messages are available.
	a.mu.Lock()
	defer a.mu.Unlock()
	all := a.messages[req.ChatID]
	limit := req.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if len(all) > limit {
		all = all[:limit]
	}
	return append([]adapters.Message(nil), all...), nil
}

func (a *BotAdapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	return nil, adapters.ErrUnsupported
}

func (a *BotAdapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	if req.AttachmentName != "" || len(req.AttachmentData) > 0 {
		return adapters.Message{}, fmt.Errorf("%w: Viber requires publicly hosted media URLs", adapters.ErrUnsupported)
	}
	a.mu.Lock()
	senderName := a.senderName
	a.mu.Unlock()
	payload := map[string]any{
		"receiver": req.ChatID, "min_api_version": 1, "type": "text", "text": req.Text,
		"sender": map[string]any{"name": senderName},
	}
	if req.ReplyToID != "" {
		payload["tracking_data"] = "reply:" + req.ReplyToID
	}
	var out struct {
		MessageToken int64 `json:"message_token"`
	}
	if err := a.call(ctx, "send_message", payload, &out); err != nil {
		return adapters.Message{}, err
	}
	a.mu.Lock()
	a.nextID++
	id := strconv.FormatInt(a.nextID, 10)
	msg := adapters.Message{
		ID: id, ChatID: req.ChatID, AccountID: a.accountID, Messenger: "viber",
		SenderID: "bot", SenderName: senderName, Date: time.Now().Unix(), Text: req.Text,
		IsOutgoing: true, ReplyToID: req.ReplyToID,
	}
	a.messages[req.ChatID] = append([]adapters.Message{msg}, a.messages[req.ChatID]...)
	a.mu.Unlock()
	return msg, nil
}

func (a *BotAdapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	return adapters.Message{}, adapters.ErrUnsupported
}

func (a *BotAdapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	return adapters.ErrUnsupported
}

func (a *BotAdapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	return adapters.Message{}, adapters.ErrUnsupported
}

func (a *BotAdapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	return adapters.ErrUnsupported
}

func (a *BotAdapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	return adapters.ErrUnsupported
}

func (a *BotAdapter) MarkAsRead(ctx context.Context, chatID string) error {
	return adapters.ErrUnsupported
}

func (a *BotAdapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	return nil, adapters.ErrUnsupported
}

func (a *BotAdapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	return nil, adapters.ErrUnsupported
}

func (a *BotAdapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	return nil, adapters.Attachment{}, adapters.ErrUnsupported
}

func (a *BotAdapter) Logout(ctx context.Context) error {
	a.mu.Lock()
	a.started = false
	a.authState = adapters.AuthUnauthenticated
	a.mu.Unlock()
	return nil
}

func (a *BotAdapter) HealthCheck(ctx context.Context) error {
	var out struct {
		Status int `json:"status"`
	}
	return a.call(ctx, "get_account_info", map[string]any{}, &out)
}
