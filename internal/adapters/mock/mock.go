// Package mock provides a deterministic in-memory adapter for development and tests.
package mock

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"private-gateway/internal/adapters"
)

type Adapter struct {
	adapters.BaseAdapter
	accountID string
	mu        sync.Mutex
	chats     []adapters.Chat
	messages  map[string][]adapters.Message
	nextID    map[string]int64
	read      map[string]bool

	rateUntil atomic.Int64
	rateOp    atomic.Value // string
	failSend  atomic.Bool

	ops       sync.Map // map[string]*atomic.Int64
	started   bool
	authState adapters.AuthState
}

func New(accountID string, cfg map[string]string) (adapters.Adapter, error) {
	a := &Adapter{
		accountID: accountID,
		messages:  map[string][]adapters.Message{},
		nextID:    map[string]int64{},
		read:      map[string]bool{},
		authState: adapters.AuthUnauthenticated,
	}
	base := time.Now().Unix()
	a.chats = []adapters.Chat{
		{ID: "chat-work", Type: "group", Title: "Work Team", UnreadCount: 2, LastMessageDate: base - 300},
		{ID: "chat-project", Type: "supergroup", Title: "Project Alpha", UnreadCount: 0, LastMessageDate: base - 600},
		{ID: "chat-family", Type: "private", Title: "Anna (family)", UnreadCount: 1, LastMessageDate: base - 1200},
		{ID: "chat-news", Type: "channel", Title: "Local News", UnreadCount: 5, LastMessageDate: base - 2400},
		{ID: "saved", Type: "saved", Title: "Saved Messages", UnreadCount: 0, LastMessageDate: base - 3600},
	}
	if v := cfg["rate_limit_ms"]; v != "" {
		if ms, err := strconv.ParseInt(v, 10, 64); err == nil && ms > 0 {
			a.rateUntil.Store(time.Now().UnixMilli() + ms)
			a.rateOp.Store("injected")
		}
	}
	return a, nil
}

func (a *Adapter) Messenger() string { return "mock" }

func (a *Adapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"auth.bot_token":       adapters.CapSupported,
		"chats.list":           adapters.CapSupported,
		"chats.read_metadata":  adapters.CapSupported,
		"chats.read_history":   adapters.CapSupported,
		"chats.search":         adapters.CapSupported,
		"chats.read_members":   adapters.CapSupported,
		"chats.mark_read":      adapters.CapSupported,
		"messages.read":        adapters.CapSupported,
		"messages.send":        adapters.CapSupported,
		"messages.reply":       adapters.CapSupported,
		"messages.edit_own":    adapters.CapSupported,
		"messages.delete_own":  adapters.CapSupported,
		"messages.forward":     adapters.CapSupported,
		"messages.react":       adapters.CapSupported,
		"messages.schedule":    adapters.CapSupported,
		"attachments.list":     adapters.CapSupported,
		"attachments.download": adapters.CapSupported,
		"attachments.send":     adapters.CapSupported,
		"contacts.list":        adapters.CapSupported,
		"contacts.read":        adapters.CapSupported,
		"export":               adapters.CapSupported,
	}
}

func (a *Adapter) Start(ctx context.Context) error {
	a.mu.Lock()
	a.started = true
	a.authState = adapters.AuthReady
	a.mu.Unlock()
	return nil
}

func (a *Adapter) Stop() {}

func (a *Adapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.authState
}

func (a *Adapter) inc(op string) {
	v, _ := a.ops.LoadOrStore(op, &atomic.Int64{})
	v.(*atomic.Int64).Add(1)
}

// UpstreamOps returns per-operation application-initiated messenger operation counts.
func (a *Adapter) UpstreamOps() map[string]int64 {
	out := map[string]int64{}
	a.ops.Range(func(k, v any) bool {
		out[k.(string)] = v.(*atomic.Int64).Load()
		return true
	})
	return out
}

func (a *Adapter) ResetOps() { a.ops = sync.Map{} }

func (a *Adapter) SetRateLimit(d time.Duration, op string) {
	a.rateUntil.Store(time.Now().Add(d).UnixMilli())
	a.rateOp.Store(op)
}

func (a *Adapter) ClearRateLimit() {
	a.rateUntil.Store(0)
	a.rateOp.Store("")
}

func (a *Adapter) SetFailSend(v bool) { a.failSend.Store(v) }

func (a *Adapter) checkRate(op string) error {
	until := a.rateUntil.Load()
	if until > 0 && time.Now().UnixMilli() < until {
		rem := time.Until(time.UnixMilli(until))
		a.inc("ratelimit")
		return &adapters.RateLimitError{RetryAfter: rem, Operation: op, Reason: "mock flood wait"}
	}
	return nil
}

func (a *Adapter) GetAccountInfo(ctx context.Context) (adapters.AccountInfo, error) {
	a.inc("get_account_info")
	return adapters.AccountInfo{
		ID: a.accountID, Messenger: "mock", DisplayName: "Mock Account " + a.accountID,
		Username: "mock_user", IsBot: false,
	}, nil
}

func (a *Adapter) ensureMessages(chatID string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.messages[chatID]; ok {
		return
	}
	base := time.Now().Unix() - 60
	msgs := make([]adapters.Message, 0, 120)
	for i := 1; i <= 120; i++ {
		id := int64(i)
		text := fmt.Sprintf("Mock message %d in %s", i, chatID)
		var atts []adapters.Attachment
		if i%15 == 0 {
			atts = []adapters.Attachment{{ID: "att-" + strconv.FormatInt(id, 10), Type: "document",
				FileName: "file.txt", MimeType: "text/plain", SizeBytes: 12, RemoteID: "mock:" + chatID + ":" + strconv.FormatInt(id, 10)}}
		}
		msgs = append(msgs, adapters.Message{
			ID: strconv.FormatInt(id, 10), ChatID: chatID, AccountID: a.accountID, Messenger: "mock",
			SenderID: "user-1", SenderName: "Mock Sender", Date: base - int64(120-i)*60,
			Text: text, Attachments: atts, IsOutgoing: i%30 == 0,
		})
	}
	a.messages[chatID] = msgs
	a.nextID[chatID] = 120
}

func (a *Adapter) ListChats(ctx context.Context, limit int, offset int) ([]adapters.Chat, error) {
	a.inc("list_chats")
	if err := a.checkRate("list_chats"); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if offset >= len(a.chats) {
		return []adapters.Chat{}, nil
	}
	end := offset + limit
	if end > len(a.chats) {
		end = len(a.chats)
	}
	out := make([]adapters.Chat, 0, end-offset)
	for _, c := range a.chats[offset:end] {
		c.AccountID = a.accountID
		c.Messenger = "mock"
		if a.read[c.ID] {
			c.UnreadCount = 0
		}
		out = append(out, c)
	}
	return out, nil
}

func (a *Adapter) GetChat(ctx context.Context, chatID string) (adapters.Chat, error) {
	a.inc("get_chat")
	if err := a.checkRate("get_chat"); err != nil {
		return adapters.Chat{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.chats {
		if c.ID == chatID {
			c.AccountID = a.accountID
			c.Messenger = "mock"
			return c, nil
		}
	}
	return adapters.Chat{}, fmt.Errorf("chat not found")
}

func (a *Adapter) GetHistory(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	a.inc("get_history")
	if err := a.checkRate("get_history"); err != nil {
		return nil, err
	}
	return a.history(req, "get_history")
}

func (a *Adapter) SearchMessages(ctx context.Context, req adapters.HistoryRequest) ([]adapters.Message, error) {
	a.inc("search_messages")
	if err := a.checkRate("search_messages"); err != nil {
		return nil, err
	}
	return a.history(req, "search_messages")
}

func (a *Adapter) history(req adapters.HistoryRequest, _ string) ([]adapters.Message, error) {
	a.ensureMessages(req.ChatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	all := a.messages[req.ChatID]
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	out := make([]adapters.Message, 0, limit)
	// Newest first.
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		m := all[i]
		if req.BeforeID != "" {
			if before, err := strconv.ParseInt(req.BeforeID, 10, 64); err == nil {
				if id, err := strconv.ParseInt(m.ID, 10, 64); err == nil && id >= before {
					continue
				}
			}
		}
		if !req.DateFrom.IsZero() && m.Date < req.DateFrom.Unix() {
			continue
		}
		if !req.DateTo.IsZero() && m.Date > req.DateTo.Unix() {
			continue
		}
		if req.Query != "" && !strings.Contains(strings.ToLower(m.Text), strings.ToLower(req.Query)) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (a *Adapter) GetMessage(ctx context.Context, chatID, messageID string) (adapters.Message, error) {
	a.inc("get_message")
	if err := a.checkRate("get_message"); err != nil {
		return adapters.Message{}, err
	}
	a.ensureMessages(chatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, m := range a.messages[chatID] {
		if m.ID == messageID {
			return m, nil
		}
	}
	return adapters.Message{}, fmt.Errorf("message not found")
}

func (a *Adapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	a.inc("send_message")
	if err := a.checkRate("send_message"); err != nil {
		return adapters.Message{}, err
	}
	if a.failSend.Load() {
		return adapters.Message{}, &adapters.RateLimitError{RetryAfter: 2 * time.Second, Operation: "send_message", Reason: "mock transient failure"}
	}
	a.ensureMessages(req.ChatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.messages[req.ChatID]; !ok {
		// Sending to a new chat is allowed in mock and creates metadata.
		a.chats = append(a.chats, adapters.Chat{ID: req.ChatID, Type: "private", Title: req.ChatID, AccountID: a.accountID, Messenger: "mock"})
	}
	a.nextID[req.ChatID]++
	id := a.nextID[req.ChatID]
	msg := adapters.Message{
		ID: strconv.FormatInt(id, 10), ChatID: req.ChatID, AccountID: a.accountID, Messenger: "mock",
		SenderID: "me", SenderName: "Me", Date: time.Now().Unix(), Text: req.Text,
		Format: req.Format, ReplyToID: req.ReplyToID, IsOutgoing: true, Scheduled: req.ScheduledAt > 0,
		TopicID: req.TopicID,
	}
	if req.AttachmentName != "" || len(req.AttachmentData) > 0 {
		msg.Attachments = []adapters.Attachment{{
			ID: "att-" + msg.ID, Type: "document", FileName: req.AttachmentName,
			MimeType: req.AttachmentMime, SizeBytes: int64(len(req.AttachmentData)), RemoteID: "mock:" + req.ChatID + ":" + msg.ID,
		}}
	}
	a.messages[req.ChatID] = append(a.messages[req.ChatID], msg)
	return msg, nil
}

func (a *Adapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	a.inc("edit_message")
	if err := a.checkRate("edit_message"); err != nil {
		return adapters.Message{}, err
	}
	a.ensureMessages(chatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.messages[chatID] {
		if a.messages[chatID][i].ID == messageID {
			a.messages[chatID][i].Text = text
			a.messages[chatID][i].EditDate = time.Now().Unix()
			return a.messages[chatID][i], nil
		}
	}
	return adapters.Message{}, fmt.Errorf("message not found")
}

func (a *Adapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	a.inc("delete_message")
	if err := a.checkRate("delete_message"); err != nil {
		return err
	}
	a.ensureMessages(chatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.messages[chatID] {
		if a.messages[chatID][i].ID == messageID {
			a.messages[chatID] = append(a.messages[chatID][:i], a.messages[chatID][i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("message not found")
}

func (a *Adapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	a.inc("forward_message")
	if err := a.checkRate("forward_message"); err != nil {
		return adapters.Message{}, err
	}
	m, err := a.GetMessage(ctx, fromChatID, messageID)
	if err != nil {
		return adapters.Message{}, err
	}
	return a.SendMessage(ctx, adapters.SendRequest{ChatID: toChatID, Text: m.Text})
}

func (a *Adapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	a.inc("add_reaction")
	if err := a.checkRate("add_reaction"); err != nil {
		return err
	}
	a.ensureMessages(chatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.messages[chatID] {
		if a.messages[chatID][i].ID == messageID {
			a.messages[chatID][i].Reactions = append(a.messages[chatID][i].Reactions, adapters.Reaction{Emoji: emoji, Sender: "me", Count: 1})
			return nil
		}
	}
	return fmt.Errorf("message not found")
}

func (a *Adapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	a.inc("remove_reaction")
	a.ensureMessages(chatID)
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.messages[chatID] {
		if a.messages[chatID][i].ID == messageID {
			a.messages[chatID][i].Reactions = nil
			return nil
		}
	}
	return nil
}

func (a *Adapter) MarkAsRead(ctx context.Context, chatID string) error {
	a.inc("mark_read")
	a.mu.Lock()
	a.read[chatID] = true
	a.mu.Unlock()
	return nil
}

func (a *Adapter) GetChatMembers(ctx context.Context, chatID string, limit int) ([]adapters.Member, error) {
	a.inc("get_chat_members")
	if err := a.checkRate("get_chat_members"); err != nil {
		return nil, err
	}
	return []adapters.Member{
		{ID: "user-1", Name: "Mock Sender", Role: "member", Status: "online"},
		{ID: "me", Name: "Me", Role: "owner", Status: "online"},
	}, nil
}

func (a *Adapter) GetContacts(ctx context.Context, limit int) ([]adapters.Contact, error) {
	a.inc("get_contacts")
	return []adapters.Contact{{ID: "user-1", Name: "Mock Sender", Username: "mock_sender"}}, nil
}

func (a *Adapter) DownloadAttachment(ctx context.Context, chatID, messageID, attachmentID string, maxBytes int64) ([]byte, adapters.Attachment, error) {
	a.inc("download_attachment")
	if err := a.checkRate("download_attachment"); err != nil {
		return nil, adapters.Attachment{}, err
	}
	data := []byte("mock attachment data")
	return data, adapters.Attachment{ID: attachmentID, Type: "document", FileName: "file.txt", MimeType: "text/plain", SizeBytes: int64(len(data))}, nil
}

func (a *Adapter) Logout(ctx context.Context) error {
	a.mu.Lock()
	a.authState = adapters.AuthUnauthenticated
	a.started = false
	a.mu.Unlock()
	return nil
}

func (a *Adapter) HealthCheck(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.started {
		return adapters.ErrNotAuthenticated
	}
	return nil
}

// SortedChatIDs is a helper for deterministic tests.
func (a *Adapter) SortedChatIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.chats))
	for _, c := range a.chats {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	return ids
}
