package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
	"private-gateway/internal/storage"
)

type stubSecAdapter struct {
	adapters.BaseAdapter
	mu         sync.Mutex
	state      adapters.AuthState
	events     []adapters.SecretaryEvent
	st         adapters.SecretaryState
	offsets    []int64
	approvals  map[string]string
	seeds      []adapters.SecretaryEvent
	sentConns  []string
	lastChatID string
	sendCount  int
}

func newStubSecAdapter() *stubSecAdapter {
	return &stubSecAdapter{state: adapters.AuthUnauthenticated, approvals: map[string]string{}}
}

func (a *stubSecAdapter) Messenger() string { return "telegram" }
func (a *stubSecAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"messages.send": adapters.CapSupported, "messages.reply": adapters.CapSupported,
		"messages.edit_own": adapters.CapSupported, "messages.delete_own": adapters.CapSupported,
		"messages.forward": adapters.CapSupported, "messages.react": adapters.CapSupported,
		"attachments.send": adapters.CapSupported,
	}
}
func (a *stubSecAdapter) Start(context.Context) error {
	a.mu.Lock()
	a.state = adapters.AuthReady
	a.mu.Unlock()
	return nil
}
func (a *stubSecAdapter) Stop() {}
func (a *stubSecAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}
func (a *stubSecAdapter) GetAccountInfo(context.Context) (adapters.AccountInfo, error) {
	return adapters.AccountInfo{ID: "bot", Messenger: "telegram", DisplayName: "Secretary Bot", IsBot: true}, nil
}
func (a *stubSecAdapter) DrainSecretaryEvents() []adapters.SecretaryEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.events
	a.events = nil
	return out
}
func (a *stubSecAdapter) SecretaryState() adapters.SecretaryState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st
}
func (a *stubSecAdapter) SetSecretaryOffset(offset int64) {
	a.mu.Lock()
	a.st.Offset = offset
	a.offsets = append(a.offsets, offset)
	a.mu.Unlock()
}
func (a *stubSecAdapter) SetSecretaryApproval(connectionID, status string) {
	a.mu.Lock()
	a.approvals[connectionID] = status
	a.mu.Unlock()
}
func (a *stubSecAdapter) SeedSecretaryConnection(ev adapters.SecretaryEvent) {
	a.mu.Lock()
	a.seeds = append(a.seeds, ev)
	a.approvals[ev.ConnectionID] = ev.ConnectionStatus
	a.mu.Unlock()
}
func (a *stubSecAdapter) recordSend(ctx context.Context, chatID string) {
	a.mu.Lock()
	a.sentConns = append(a.sentConns, adapters.BusinessConnectionIDFromContext(ctx))
	a.lastChatID = chatID
	a.sendCount++
	a.mu.Unlock()
}
func (a *stubSecAdapter) SendMessage(ctx context.Context, req adapters.SendRequest) (adapters.Message, error) {
	a.recordSend(ctx, req.ChatID)
	return adapters.Message{ID: "1", ChatID: req.ChatID, Messenger: "telegram", Text: req.Text, Date: time.Now().Unix()}, nil
}
func (a *stubSecAdapter) EditMessage(ctx context.Context, chatID, messageID, text string) (adapters.Message, error) {
	a.recordSend(ctx, chatID)
	return adapters.Message{ID: messageID, ChatID: chatID, Messenger: "telegram", Text: text}, nil
}
func (a *stubSecAdapter) DeleteMessage(ctx context.Context, chatID, messageID string) error {
	a.recordSend(ctx, chatID)
	return nil
}
func (a *stubSecAdapter) ForwardMessage(ctx context.Context, fromChatID, messageID, toChatID string) (adapters.Message, error) {
	a.recordSend(ctx, toChatID)
	return adapters.Message{ID: "2", ChatID: toChatID, Messenger: "telegram"}, nil
}
func (a *stubSecAdapter) AddReaction(ctx context.Context, chatID, messageID, emoji string) error {
	a.recordSend(ctx, chatID)
	return nil
}
func (a *stubSecAdapter) RemoveReaction(ctx context.Context, chatID, messageID string) error {
	a.recordSend(ctx, chatID)
	return nil
}

func newSecretaryService(t *testing.T, configure func(*config.Config)) *Service {
	t.Helper()
	cfg := config.Default()
	cfg.Integrations.Telegram.Enabled = true
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	if configure != nil {
		configure(&cfg)
	}
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := adapters.NewRegistry()
	reg.Register("telegram", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return newStubSecAdapter(), nil
	})
	svc, err := New(cfg, store, reg)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	t.Cleanup(svc.Close)
	return svc
}

func currentStub(t *testing.T, svc *Service, accountID string) *stubSecAdapter {
	t.Helper()
	a, err := svc.GetAdapter(accountID)
	if err != nil {
		t.Fatalf("GetAdapter: %v", err)
	}
	stub, ok := a.(*stubSecAdapter)
	if !ok {
		t.Fatalf("unexpected adapter type %T", a)
	}
	return stub
}

func TestSecretaryConfigValidationCreateAndStats(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()

	invalid := []TelegramSecretaryConfigInput{
		{BotToken: "bad token", Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "abc", Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "0", Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "100000001", PollTimeoutSec: 61, Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "100000001", PollTimeoutSec: -1, Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "100000001", LogRetentionDays: 366, Enabled: true},
		{BotToken: "1:TOKEN", AllowedUserIDs: "100000001", CacheLimitMB: 4097, Enabled: true},
		{Enabled: true}, // no token for a new account
	}
	for i, in := range invalid {
		if _, err := svc.SaveTelegramSecretaryConfig(ctx, in); err == nil {
			t.Fatalf("invalid config #%d accepted: %+v", i, in)
		}
	}

	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		Name: "My Secretary", BotToken: "123456:SECRET-TOKEN", AllowedUserIDs: "100000001, 555",
		PollTimeoutSec: 15, LogRetentionDays: 7, CacheLimitMB: 64, Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveTelegramSecretaryConfig create: %v", err)
	}
	if acc.Messenger != "telegram" || !telegramSecretaryAccountOf(acc) {
		t.Fatalf("account = %+v", acc)
	}
	if acc.Config["bot_token"] != "123456:SECRET-TOKEN" || acc.Config["secretary"] != "true" ||
		acc.Config["allowed_user_ids"] != "100000001,555" || acc.Config["poll_timeout_seconds"] != "15" ||
		acc.Config["log_retention_days"] != "7" || acc.Config["cache_limit_mb"] != "64" {
		t.Fatalf("stored config mismatch: %+v", acc.Config)
	}
	rawAcc, _ := json.Marshal(acc)
	if strings.Contains(string(rawAcc), "SECRET-TOKEN") {
		t.Fatalf("account JSON leaks token: %s", rawAcc)
	}

	stats := svc.TelegramSecretaryStats(ctx)
	if !stats.Configured || !stats.TokenSet || stats.AccountID != acc.ID || stats.Name != "My Secretary" {
		t.Fatalf("stats identity: %+v", stats)
	}
	if len(stats.AllowedUserIDs) != 2 || stats.AllowedUserIDs[0] != 100000001 || stats.AllowedUserIDs[1] != 555 {
		t.Fatalf("stats allowed ids = %v", stats.AllowedUserIDs)
	}
	if stats.PollTimeoutSeconds != 15 || stats.LogRetentionDays != 7 || stats.CacheLimitMB != 64 {
		t.Fatalf("stats params: %+v", stats)
	}
	if stats.Status != "connected" || stats.AuthState != string(adapters.AuthReady) {
		t.Fatalf("stats state: %+v", stats)
	}
	if len(stats.Daily) != 14 {
		t.Fatalf("daily len = %d, want 14", len(stats.Daily))
	}
	rawStats, _ := json.Marshal(stats)
	if strings.Contains(string(rawStats), "SECRET-TOKEN") {
		t.Fatalf("stats JSON leaks token: %s", rawStats)
	}

	// Update with blank token preserves the stored token; default empty ids -> default whitelist.
	updated, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		AccountID: acc.ID, Enabled: true, AllowedUserIDs: "",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "My Secretary" || updated.Config["bot_token"] != "123456:SECRET-TOKEN" {
		t.Fatalf("updated account: %+v", updated.Config)
	}
	if updated.Config["allowed_user_ids"] != "100000001" {
		t.Fatalf("default whitelist not applied: %q", updated.Config["allowed_user_ids"])
	}
	if updated.Config["poll_timeout_seconds"] != "30" || updated.Config["cache_limit_mb"] != "100" {
		t.Fatalf("defaults not applied: %+v", updated.Config)
	}

	// New token replaces old one.
	replaced, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		AccountID: acc.ID, BotToken: "654321:NEW-TOKEN", AllowedUserIDs: "100000001", Enabled: true,
	})
	if err != nil || replaced.Config["bot_token"] != "654321:NEW-TOKEN" {
		t.Fatalf("token replace: acc=%+v err=%v", replaced.Config, err)
	}
}

func TestSecretaryEnsureFromConfigBootstrap(t *testing.T) {
	svc := newSecretaryService(t, func(cfg *config.Config) {
		cfg.Integrations.Telegram.Secretary.Enabled = true
		cfg.Integrations.Telegram.Secretary.BotToken = "999:BOOT-TOKEN"
		cfg.Integrations.Telegram.Secretary.AllowedUserIDs = []int64{100000001}
		cfg.Integrations.Telegram.Secretary.PollTimeoutSec = 30
		cfg.Integrations.Telegram.Secretary.LogRetentionDays = 30
		cfg.Integrations.Telegram.Secretary.CacheLimitMB = 100
	})
	ctx := context.Background()
	svc.ensureTelegramSecretaryAccount(ctx)
	svc.ensureTelegramSecretaryAccount(ctx)
	accounts, err := svc.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	count := 0
	for _, acc := range accounts {
		if telegramSecretaryAccountOf(acc) {
			count++
			if acc.Config["bot_token"] != "999:BOOT-TOKEN" || acc.Config["secretary"] != "true" {
				t.Fatalf("bootstrapped config: %+v", acc.Config)
			}
			if acc.Config["allowed_user_ids"] != "100000001" {
				t.Fatalf("bootstrapped whitelist: %q", acc.Config["allowed_user_ids"])
			}
		}
	}
	if count != 1 {
		t.Fatalf("secretary accounts = %d, want 1", count)
	}
}

func TestSecretaryIngestionApprovalChannelsAndDefense(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 30, CacheLimitMB: 100,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	stub := currentStub(t, svc, acc.ID)
	now := time.Now().Unix()

	// Foreign owner connection is dropped and stores no connection identifiers.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc_foreign", ConnectionKind: "business",
		OwnerUserID: 777, UserChatID: 777, ChatID: "777", CanReply: true, IsEnabled: true, Ts: now,
	}})
	var droppedCount int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND dropped=1`, acc.ID).Scan(&droppedCount)
	if droppedCount != 1 {
		t.Fatalf("dropped events = %d, want 1", droppedCount)
	}
	var connCount int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_connections WHERE account_id=?`, acc.ID).Scan(&connCount)
	if connCount != 0 {
		t.Fatalf("foreign connection rows = %d", connCount)
	}
	var leakCount int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_events WHERE account_id=? AND (connection_id LIKE '%bc_foreign%' OR text_preview!='')`, acc.ID).Scan(&leakCount)
	if leakCount != 0 {
		t.Fatalf("dropped event leaked identifiers: %d", leakCount)
	}

	// Allowed business connection is auto-approved; its messages are stored.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc1", ConnectionKind: "business",
		OwnerUserID: 100000001, UserChatID: 100000001, ChatID: "100000001",
		Username: "owner", CanReply: true, IsEnabled: true, Ts: now,
	}})
	if st, ok := svc.secretaryConnectionState(ctx, acc.ID, "bc1"); !ok || st != "approved" {
		t.Fatalf("bc1 state = %q ok=%v", st, ok)
	}
	msg := func(id, chatID, text string, date int64) *adapters.Message {
		return &adapters.Message{ID: id, ChatID: chatID, AccountID: acc.ID, Messenger: "telegram",
			SenderID: "100000001", SenderName: "Owner", Text: text, Date: date}
	}
	chat := &adapters.Chat{ID: "100000001", AccountID: acc.ID, Messenger: "telegram", Type: "private", Title: "Owner", BusinessConnectionID: "bc1"}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_message", ConnectionID: "bc1", OwnerUserID: 100000001,
		ChatID: "100000001", ChatTitle: "Owner", Chat: chat, Message: msg("10", "100000001", "hello world", now), Ts: now,
	}})
	var stored int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND chat_id='100000001' AND message_id='10'`, acc.ID).Scan(&stored)
	if stored != 1 {
		t.Fatalf("stored business message = %d", stored)
	}

	// Event claiming allowed owner but with non-whitelisted owner id must be dropped.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_message", ConnectionID: "bc1", OwnerUserID: 777,
		ChatID: "100000001", Chat: chat, Message: msg("11", "100000001", "should not store", now), Ts: now,
	}})
	var forbidden int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND message_id='11'`, acc.ID).Scan(&forbidden)
	if forbidden != 0 {
		t.Fatal("non-whitelisted event stored message")
	}

	// Edit updates message; delete removes it.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "edited_business_message", ConnectionID: "bc1", OwnerUserID: 100000001,
		ChatID: "100000001", Chat: chat, Message: func() *adapters.Message {
			m := msg("10", "100000001", "edited text", now)
			m.EditDate = now + 5
			return m
		}(), Ts: now + 5,
	}})
	var text string
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT json_extract(data_json,'$.text') FROM messages WHERE account_id=? AND message_id='10'`, acc.ID).Scan(&text)
	if text != "edited text" {
		t.Fatalf("edited text = %q", text)
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "deleted_business_messages", ConnectionID: "bc1", OwnerUserID: 100000001,
		ChatID: "100000001", MessageIDs: []string{"10"}, Ts: now + 10,
	}})
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND message_id='10'`, acc.ID).Scan(&stored)
	if stored != 0 {
		t.Fatalf("deleted message rows = %d", stored)
	}

	// Channel connection is pending by default; its posts are dropped until approved.
	channelEv := adapters.SecretaryEvent{
		Kind: "channel_connection", ConnectionID: "channel:-100555", ConnectionKind: "channel",
		OwnerUserID: 100000001, ChatID: "-100555", ChatTitle: "My Channel", IsEnabled: true, Ts: now,
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{channelEv})
	if st, ok := svc.secretaryConnectionState(ctx, acc.ID, "channel:-100555"); !ok || st != "pending" {
		t.Fatalf("channel state = %q ok=%v", st, ok)
	}
	chChat := &adapters.Chat{ID: "-100555", AccountID: acc.ID, Messenger: "telegram", Type: "channel", Title: "My Channel", BusinessConnectionID: "channel:-100555"}
	postEv := adapters.SecretaryEvent{
		Kind: "channel_post", ConnectionID: "channel:-100555", OwnerUserID: 100000001,
		ChatID: "-100555", ChatTitle: "My Channel", Chat: chChat, Message: msg("20", "-100555", "channel post", now), Ts: now,
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{postEv})
	var postStored int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND chat_id='-100555'`, acc.ID).Scan(&postStored)
	if postStored != 0 {
		t.Fatal("pending channel post was stored")
	}
	if n, err := svc.SetTelegramSecretaryConnectionStatus(ctx, "channel:-100555", "approved"); err != nil || n != 1 {
		t.Fatalf("approve channel: n=%d err=%v", n, err)
	}
	stub.mu.Lock()
	if stub.approvals["channel:-100555"] != "approved" {
		stub.mu.Unlock()
		t.Fatal("approval not pushed to adapter")
	}
	stub.mu.Unlock()
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{postEv})
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND chat_id='-100555'`, acc.ID).Scan(&postStored)
	if postStored != 1 {
		t.Fatalf("approved channel post rows = %d", postStored)
	}

	// Status validation and bulk approval of a second pending channel.
	if _, err := svc.SetTelegramSecretaryConnectionStatus(ctx, "channel:-100555", "bogus"); err == nil {
		t.Fatal("bogus status accepted")
	}
	if _, err := svc.SetTelegramSecretaryConnectionStatus(ctx, "missing", "approved"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing connection err = %v", err)
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "channel_connection", ConnectionID: "channel:-100556", ConnectionKind: "channel",
		OwnerUserID: 100000001, ChatID: "-100556", ChatTitle: "Second", IsEnabled: true, Ts: now,
	}})
	if n, err := svc.SetAllPendingTelegramSecretaryConnections(ctx, "approved"); err != nil || n != 1 {
		t.Fatalf("bulk approve: n=%d err=%v", n, err)
	}
	if st, _ := svc.secretaryConnectionState(ctx, acc.ID, "channel:-100556"); st != "approved" {
		t.Fatalf("bulk-approved channel state = %q", st)
	}
	if _, err := svc.SetAllPendingTelegramSecretaryConnections(ctx, "bogus"); err == nil {
		t.Fatal("bulk bogus status accepted")
	}

	stats := svc.TelegramSecretaryStats(ctx)
	if len(stats.Daily) != 14 {
		t.Fatalf("daily len = %d", len(stats.Daily))
	}
	var hasDay bool
	for _, d := range stats.Daily {
		if d.Messages > 0 || d.Dropped > 0 {
			hasDay = true
		}
	}
	if !hasDay {
		t.Fatalf("daily stats not populated: %+v", stats.Daily)
	}
	if len(stats.Connections) < 3 || len(stats.Events) == 0 {
		t.Fatalf("stats connections/events missing: %+v", stats)
	}
	if _, err := svc.Store.DB.ExecContext(ctx,
		`INSERT INTO audit(ts, client_id, operation, policy_decision, result, detail) VALUES(?,?,?,?,?,?)`,
		time.Now().Unix(), "admin", "admin.telegram_secretary_connection", "admin", "approved", "connection=channel:-100555"); err != nil {
		t.Fatalf("insert audit: %v", err)
	}
	auditStats := svc.TelegramSecretaryStats(ctx)
	if len(auditStats.Audit) == 0 || auditStats.Audit[0].Operation != "admin.telegram_secretary_connection" {
		t.Fatalf("secretary audit not exposed in stats: %+v", auditStats.Audit)
	}
}

func TestSecretaryOutgoingContextAndAdminSend(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 30, CacheLimitMB: 100,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	stub := currentStub(t, svc, acc.ID)
	now := time.Now().Unix()
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc1", ConnectionKind: "business",
		OwnerUserID: 100000001, UserChatID: 100000001, ChatID: "100000001",
		CanReply: true, IsEnabled: true, Ts: now,
	}})

	octx, err := svc.secretaryOutboxContext(ctx, acc.ID, OutgoingRequest{Operation: "messages.send", ChatID: "100000001"})
	if err != nil {
		t.Fatalf("secretaryOutboxContext: %v", err)
	}
	if got := adapters.BusinessConnectionIDFromContext(octx); got != "bc1" {
		t.Fatalf("outbox business connection = %q", got)
	}

	id := Identity{IsAdmin: true}
	msg, err := svc.SendAdminMessage(ctx, id, acc.ID, OutgoingRequest{Operation: "messages.send", ChatID: "100000001", Text: "hello"})
	if err != nil || msg.Text != "hello" {
		t.Fatalf("SendAdminMessage: msg=%+v err=%v", msg, err)
	}
	stub.mu.Lock()
	if len(stub.sentConns) == 0 || stub.sentConns[len(stub.sentConns)-1] != "bc1" {
		stub.mu.Unlock()
		t.Fatalf("sent conns = %+v", stub.sentConns)
	}
	stub.mu.Unlock()

	// Rejected connection refuses sending.
	if _, err := svc.SetTelegramSecretaryConnectionStatus(ctx, "bc1", "rejected"); err != nil {
		t.Fatalf("reject bc1: %v", err)
	}
	if _, err := svc.SendAdminMessage(ctx, id, acc.ID, OutgoingRequest{Operation: "messages.send", ChatID: "100000001", Text: "nope"}); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("rejected send err = %v", err)
	}
	// Unknown chat fails closed.
	if _, err := svc.secretaryOutboxContext(ctx, acc.ID, OutgoingRequest{Operation: "messages.send", ChatID: "42"}); err == nil {
		t.Fatal("unknown chat must fail")
	}
}

func TestSecretaryStateLoadAndOffsetPersistence(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 30, CacheLimitMB: 100,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	svc.saveSecretaryState(ctx, acc.ID, adapters.SecretaryState{Offset: 777, LastPollAt: 123, LastError: "boom", PollErrors: 2, Dropped: 3})
	now := time.Now().Unix()
	_, err = svc.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_connections(account_id, connection_id, kind, owner_user_id, user_chat_id, chat_id, title, can_reply, is_enabled, approval_status, connected_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		acc.ID, "channel:-100777", "channel", 100000001, 0, "-100777", "Chan", 0, 1, "rejected", now, now)
	if err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	// Restart account and verify offset is loaded and connections seeded before polling.
	if _, err := svc.RestartAccount(ctx, acc.ID); err != nil {
		t.Fatalf("RestartAccount: %v", err)
	}
	stub := currentStub(t, svc, acc.ID)
	stub.mu.Lock()
	foundOffset := false
	for _, off := range stub.offsets {
		if off == 777 {
			foundOffset = true
		}
	}
	if !foundOffset {
		stub.mu.Unlock()
		t.Fatalf("offsets = %v", stub.offsets)
	}
	if len(stub.seeds) == 0 || stub.seeds[0].ConnectionID != "channel:-100777" || stub.seeds[0].ConnectionStatus != "rejected" {
		stub.mu.Unlock()
		t.Fatalf("seeds = %+v", stub.seeds)
	}
	stub.mu.Unlock()
	// Stats exposes persisted poll state without error leak.
	stats := svc.TelegramSecretaryStats(ctx)
	if stats.UpdateOffset < 777 || stats.PollErrors != 2 {
		t.Fatalf("stats offset/errors: offset=%d errors=%d", stats.UpdateOffset, stats.PollErrors)
	}
	if strings.Contains(stats.LastError, "TOKEN") {
		t.Fatalf("stats leaked token in error: %q", stats.LastError)
	}
}

func TestSecretaryCleanupAndCacheLimit(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 7, CacheLimitMB: 1,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	now := time.Now()
	old := now.AddDate(0, 0, -10).Unix()
	_, _ = svc.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_events(account_id, ts, day, kind, text_preview, details_json, dropped)
		 VALUES(?,?,?,?,?,?,0)`, acc.ID, old, time.Unix(old, 0).UTC().Format("2006-01-02"), "business_message", "old", "{}")
	_, _ = svc.Store.DB.ExecContext(ctx,
		`INSERT INTO secretary_events(account_id, ts, day, kind, text_preview, details_json, dropped)
		 VALUES(?,?,?,?,?,?,0)`, acc.ID, now.Unix(), now.UTC().Format("2006-01-02"), "business_message", "fresh", "{}")
	// Use enforcer directly to test eviction.
	svc.cleanupSecretary(ctx, now, now.Unix())
	var events int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM secretary_events WHERE account_id=?`, acc.ID).Scan(&events)
	if events != 1 {
		t.Fatalf("events after cleanup = %d, want 1", events)
	}

	// Cache size enforcement evicts oldest messages first.
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc1", ConnectionKind: "business",
		OwnerUserID: 100000001, UserChatID: 100000001, ChatID: "100000001", CanReply: true, IsEnabled: true, Ts: now.Unix(),
	}})
	chat := &adapters.Chat{ID: "100000001", AccountID: acc.ID, Messenger: "telegram", Type: "private", Title: "Owner", BusinessConnectionID: "bc1"}
	mk := func(id, text string, date int64) adapters.SecretaryEvent {
		return adapters.SecretaryEvent{
			Kind: "business_message", ConnectionID: "bc1", OwnerUserID: 100000001, ChatID: "100000001", Chat: chat,
			Message: &adapters.Message{ID: id, ChatID: "100000001", AccountID: acc.ID, Messenger: "telegram", Text: text, Date: date},
			Ts:      now.Unix(),
		}
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{
		mk("old", strings.Repeat("a", 400), now.Add(-time.Hour).Unix()),
		mk("new", strings.Repeat("b", 400), now.Unix()),
	})
	var total int64
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM messages WHERE account_id=?`, acc.ID).Scan(&total)
	if total == 0 {
		t.Fatal("expected stored messages")
	}
	svc.enforceSecretaryCache(ctx, acc.ID, total/2)
	var after int64
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data_json)),0) FROM messages WHERE account_id=?`, acc.ID).Scan(&after)
	if after > total/2 || after >= total {
		t.Fatalf("cache not enforced: before=%d after=%d limit=%d", total, after, total/2)
	}
	var oldRow int
	_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE account_id=? AND message_id='old'`, acc.ID).Scan(&oldRow)
	if oldRow != 0 {
		t.Fatal("oldest message should be evicted first")
	}
}

func TestSecretaryDeleteAccountRemovesTables(t *testing.T) {
	svc := newSecretaryService(t, nil)
	ctx := context.Background()
	acc, err := svc.SaveTelegramSecretaryConfig(ctx, TelegramSecretaryConfigInput{
		BotToken: "1:TOKEN", AllowedUserIDs: "100000001", Enabled: true,
		PollTimeoutSec: 30, LogRetentionDays: 30, CacheLimitMB: 100,
	})
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_connection", ConnectionID: "bc1", ConnectionKind: "business",
		OwnerUserID: 100000001, UserChatID: 100000001, ChatID: "100000001", CanReply: true, IsEnabled: true, Ts: time.Now().Unix(),
	}})
	svc.saveSecretaryState(ctx, acc.ID, adapters.SecretaryState{Offset: 5})
	chat := &adapters.Chat{ID: "100000001", AccountID: acc.ID, Messenger: "telegram", Type: "private", Title: "Owner", BusinessConnectionID: "bc1"}
	svc.ingestSecretaryEvents(ctx, acc.ID, []adapters.SecretaryEvent{{
		Kind: "business_message", ConnectionID: "bc1", OwnerUserID: 100000001, ChatID: "100000001", Chat: chat,
		Message: &adapters.Message{ID: "1", ChatID: "100000001", AccountID: acc.ID, Messenger: "telegram", Text: "x", Date: time.Now().Unix()},
		Ts:      time.Now().Unix(),
	}})
	if err := svc.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	for _, table := range []string{"secretary_connections", "secretary_state", "secretary_events", "secretary_daily_stats"} {
		var n int
		_ = svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE account_id=?`, acc.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("%s rows after delete = %d", table, n)
		}
	}
}
