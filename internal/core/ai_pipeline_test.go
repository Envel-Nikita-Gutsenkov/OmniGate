package core_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/assistant"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/storage"
)

type fakeProvider struct {
	mu       sync.Mutex
	calls    int
	bodies   [][]byte
	respond  func(call int, raw []byte) (int, string)
	srv      *httptest.Server
	statuses []int
}

func (p *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.calls++
	call := p.calls
	p.bodies = append(p.bodies, append([]byte(nil), raw...))
	fn := p.respond
	p.mu.Unlock()

	status, content := 200, decisionJSON("ignore", "", "not relevant", 0.9)
	if fn != nil {
		status, content = fn(call, raw)
	}
	if status != 0 && status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
		return
	}
	resp := map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": content},
		}},
		"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 7, "total_tokens": 18},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *fakeProvider) rawBodies() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([][]byte, len(p.bodies))
	copy(out, p.bodies)
	return out
}

type ownerDM struct {
	ownerID int64
	text    string
	buttons [][]adapters.OwnerButton
}

type fakeTelegramAdapter struct {
	adapters.BaseAdapter
	mu        sync.Mutex
	sends     []adapters.SendRequest
	ownerDMs  []ownerDM
	edits     int
	answers   int
	authReady bool
	download  []byte
}

func (a *fakeTelegramAdapter) setDownload(data []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.download = data
}

func (a *fakeTelegramAdapter) DownloadAttachment(_ context.Context, chatID, messageID, attachmentID string, _ int64) ([]byte, adapters.Attachment, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.download) == 0 {
		return nil, adapters.Attachment{}, errors.New("no attachment data")
	}
	return append([]byte(nil), a.download...), adapters.Attachment{ID: attachmentID, Type: "photo", MimeType: "image/png"}, nil
}

func newFakeTelegramAdapter() *fakeTelegramAdapter {
	return &fakeTelegramAdapter{authReady: true}
}

func (a *fakeTelegramAdapter) Messenger() string { return "telegram" }
func (a *fakeTelegramAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"messages.send":     adapters.CapSupported,
		"messages.reply":    adapters.CapSupported,
		"messages.edit_own": adapters.CapSupported,
		"attachments.send":  adapters.CapSupported,
	}
}
func (a *fakeTelegramAdapter) Start(context.Context) error {
	a.mu.Lock()
	a.authReady = true
	a.mu.Unlock()
	return nil
}
func (a *fakeTelegramAdapter) Stop() {}
func (a *fakeTelegramAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.authReady {
		return adapters.AuthReady
	}
	return adapters.AuthUnauthenticated
}
func (a *fakeTelegramAdapter) GetAccountInfo(context.Context) (adapters.AccountInfo, error) {
	return adapters.AccountInfo{ID: "bot", Messenger: "telegram", DisplayName: "Secretary Bot", IsBot: true}, nil
}
func (a *fakeTelegramAdapter) SendMessage(_ context.Context, req adapters.SendRequest) (adapters.Message, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sends = append(a.sends, req)
	return adapters.Message{ID: fmt.Sprintf("sent-%d", len(a.sends)), ChatID: req.ChatID, Messenger: "telegram", Text: req.Text, Date: time.Now().Unix()}, nil
}
func (a *fakeTelegramAdapter) SendOwnerDM(_ context.Context, ownerUserID int64, text string, buttons [][]adapters.OwnerButton) (adapters.Message, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ownerDMs = append(a.ownerDMs, ownerDM{ownerID: ownerUserID, text: text, buttons: buttons})
	return adapters.Message{ID: fmt.Sprintf("dm-%d", len(a.ownerDMs)), ChatID: fmt.Sprint(ownerUserID), Messenger: "telegram"}, nil
}
func (a *fakeTelegramAdapter) EditOwnerDM(context.Context, int64, string, string, [][]adapters.OwnerButton) error {
	a.mu.Lock()
	a.edits++
	a.mu.Unlock()
	return nil
}
func (a *fakeTelegramAdapter) AnswerCallback(context.Context, string, string) error {
	a.mu.Lock()
	a.answers++
	a.mu.Unlock()
	return nil
}

func (a *fakeTelegramAdapter) customerSends() []adapters.SendRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]adapters.SendRequest, len(a.sends))
	copy(out, a.sends)
	return out
}

func (a *fakeTelegramAdapter) ownerMessages() []ownerDM {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]ownerDM, len(a.ownerDMs))
	copy(out, a.ownerDMs)
	return out
}

type aiEnv struct {
	t        *testing.T
	ctx      context.Context
	svc      *core.Service
	acct     core.Account
	provider *fakeProvider
	tg       *fakeTelegramAdapter
	vk       *fakeVKAdapter
}

func newAIEnv(t *testing.T, messenger string) *aiEnv {
	t.Helper()
	provider := &fakeProvider{}
	provider.srv = httptest.NewServer(provider)
	t.Cleanup(provider.srv.Close)

	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Security.OutgoingMessages = true
	cfg.Scheduler.RefreshIntervalSeconds = 1
	cfg.Modules.AI.Enabled = true
	cfg.Integrations.Telegram.Enabled = true
	cfg.Integrations.VK.Enabled = true

	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	reg := adapters.NewRegistry()
	reg.Register("mock", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return mock.New(accountID, c)
	})
	reg.Register("telegram", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return newFakeTelegramAdapter(), nil
	})
	reg.Register("vk", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return newFakeVKAdapter(), nil
	})

	svc, err := core.New(cfg, store, reg)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	t.Cleanup(svc.Close)
	ctx := context.Background()

	var acct core.Account
	switch messenger {
	case "telegram":
		acct, err = svc.CreateAccount(ctx, "telegram", "AI Telegram", map[string]string{
			"secretary":        "true",
			"allowed_user_ids": "777",
		})
	case "vk":
		acct, err = svc.CreateAccount(ctx, "vk", "AI VK", map[string]string{
			"group_id":     "2000000001",
			"access_token": "test-vk-token",
		})
	default:
		acct, err = svc.CreateAccount(ctx, "mock", "AI Mock", nil)
	}
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	var tg *fakeTelegramAdapter
	if messenger == "telegram" {
		a, err := svc.GetAdapter(acct.ID)
		if err != nil {
			t.Fatalf("get adapter: %v", err)
		}
		tg, _ = a.(*fakeTelegramAdapter)
		if tg == nil {
			t.Fatalf("adapter is %T, want *fakeTelegramAdapter", a)
		}
	}
	var vk *fakeVKAdapter
	if messenger == "vk" {
		a, err := svc.GetAdapter(acct.ID)
		if err != nil {
			t.Fatalf("get adapter: %v", err)
		}
		vk, _ = a.(*fakeVKAdapter)
		if vk == nil {
			t.Fatalf("adapter is %T, want *fakeVKAdapter", a)
		}
	}

	cfgMap := map[string]any{
		"provider":    "openai-compatible",
		"api_key":     "test-key",
		"base_url":    provider.srv.URL,
		"model":       "test-model",
		"api_format":  "chat",
		"timeout_sec": 5,
		"max_tokens":  256,
	}
	raw, _ := json.Marshal(cfgMap)
	enc, err := svc.Store.Encrypt(string(raw))
	if err != nil {
		t.Fatalf("encrypt config: %v", err)
	}
	if err := svc.SetSetting("module.ai.config", enc); err != nil {
		t.Fatalf("set ai config: %v", err)
	}
	if err := svc.SetSetting("module.ai.enabled", "1"); err != nil {
		t.Fatalf("set ai enabled: %v", err)
	}
	return &aiEnv{t: t, ctx: ctx, svc: svc, acct: acct, provider: provider, tg: tg, vk: vk}
}

func (e *aiEnv) saveChat(chatID string, patch func(*core.AIChatSetting)) core.AIChatSetting {
	e.t.Helper()
	in := core.AIChatSetting{AccountID: e.acct.ID, ChatID: chatID, Enabled: true, Mode: "approval"}
	if patch != nil {
		patch(&in)
	}
	saved, err := e.svc.SaveAIChatSetting(e.ctx, in)
	if err != nil {
		e.t.Fatalf("SaveAIChatSetting: %v", err)
	}
	return saved
}

func (e *aiEnv) seedKnowledge(id, chatID, kind, title, content string) {
	e.t.Helper()
	now := time.Now().Unix()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_knowledge_items(id, account_id, chat_id, kind, title, content, source, tokens, active, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,1,1,?,?)`,
		id, e.acct.ID, chatID, kind, title, content, "manual", now, now)
	if err != nil {
		e.t.Fatalf("seed knowledge: %v", err)
	}
}

func (e *aiEnv) seedConnection(connID, chatID, kind, username string, owner int64, status string) {
	e.t.Helper()
	now := time.Now().Unix()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO secretary_connections(account_id, connection_id, kind, owner_user_id, user_chat_id, username, chat_id, title, can_reply, is_enabled, approval_status, connected_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,'Support',1,1,?,?,?)`,
		e.acct.ID, connID, kind, owner, owner, username, chatID, status, now, now)
	if err != nil {
		e.t.Fatalf("seed connection: %v", err)
	}
}

func (e *aiEnv) seedSentDraft(id, chatID string, sentAt int64) {
	e.t.Helper()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_drafts(id, account_id, chat_id, incoming_text, draft_text, status, auto, created_at, updated_at, sent_at)
		 VALUES(?,?,?,'x','y','sent',0,?,?,?)`,
		id, e.acct.ID, chatID, sentAt, sentAt, sentAt)
	if err != nil {
		e.t.Fatalf("seed sent draft: %v", err)
	}
}

func (e *aiEnv) job(chatID, msgID, text string) core.AIJob {
	return core.AIJob{
		AccountID: e.acct.ID,
		ChatID:    chatID,
		Message: adapters.Message{
			ID:         msgID,
			ChatID:     chatID,
			Text:       text,
			SenderName: "Client",
			Date:       1714557600,
		},
	}
}

func (e *aiEnv) run(job core.AIJob) {
	e.svc.RunAIGenerateForTest(e.ctx, job)
}

func (e *aiEnv) drafts() []core.AIDraft {
	return e.svc.ListAIDrafts(e.ctx, "", 100)
}

func (e *aiEnv) draftsByStatus(status string) []core.AIDraft {
	return e.svc.ListAIDrafts(e.ctx, status, 100)
}

func (e *aiEnv) daily() (requests, drafts, sent, autosent, errs int) {
	day := time.Now().UTC().Format("2006-01-02")
	row := e.svc.Store.DB.QueryRowContext(e.ctx,
		`SELECT requests, drafts, sent, autosent, errors FROM ai_daily_stats WHERE account_id=? AND day=?`, e.acct.ID, day)
	if err := row.Scan(&requests, &drafts, &sent, &autosent, &errs); err != nil && err != sql.ErrNoRows {
		e.t.Fatalf("daily stats: %v", err)
	}
	return
}

func (e *aiEnv) events(kind string) []string {
	e.t.Helper()
	rows, err := e.svc.Store.DB.QueryContext(e.ctx,
		`SELECT status || ':' || detail FROM ai_events WHERE kind=? ORDER BY id ASC`, kind)
	if err != nil {
		e.t.Fatalf("query events: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			out = append(out, s)
		}
	}
	return out
}

func (e *aiEnv) hasEvent(kind, substr string) bool {
	for _, ev := range e.events(kind) {
		if strings.Contains(ev, substr) {
			return true
		}
	}
	return false
}

func decisionJSON(action, reply, reason string, confidence float64, evidence ...string) string {
	obj := map[string]any{"action": action, "reason": reason, "confidence": confidence}
	if reply != "" {
		obj["reply"] = reply
	}
	if len(evidence) > 0 {
		obj["evidence"] = evidence
	}
	b, _ := json.Marshal(obj)
	return string(b)
}

func TestAIPipelineApprovalReplyStoresDecisionMetadata(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	job := env.job("12345", "m-1", "What are your opening hours?")
	env.run(job)

	pending := env.draftsByStatus("pending")
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending draft, got %d: %+v", len(pending), pending)
	}
	d := pending[0]
	if d.Decision != "reply" || d.Reason != "answered from hours fact" || d.Confidence != 0.9 {
		t.Fatalf("unexpected decision metadata: %+v", d)
	}
	if len(d.Evidence) != 1 || d.Evidence[0] != "K1" {
		t.Fatalf("evidence = %v, want [K1]", d.Evidence)
	}
	if d.TokensIn != 11 || d.TokensOut != 7 || d.DryRun {
		t.Fatalf("unexpected usage/dry-run fields: %+v", d)
	}
	if d.DraftText != "Our hours are 9 to 18." || d.Model != "test-model" {
		t.Fatalf("unexpected draft text/model: %+v", d)
	}
	if d.SentAt != 0 {
		t.Fatalf("pending draft must not be sent: %+v", d)
	}
	if len(env.draftsByStatus("sent")) != 0 || len(env.draftsByStatus("failed")) != 0 {
		t.Fatalf("no other drafts expected: %+v", env.drafts())
	}

	var usageRows int
	var detail string
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*), COALESCE(MAX(detail),'') FROM ai_usage WHERE account_id=? AND kind='decision'`, env.acct.ID).
		Scan(&usageRows, &detail); err != nil {
		t.Fatalf("usage query: %v", err)
	}
	if usageRows != 1 || !strings.Contains(detail, "attempt=1 status=ok") {
		t.Fatalf("unexpected usage rows=%d detail=%q", usageRows, detail)
	}
	raws := env.provider.rawBodies()
	if len(raws) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(raws))
	}
	var body map[string]any
	if err := json.Unmarshal(raws[0], &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	rf, ok := body["response_format"].(map[string]any)
	if !ok || rf["type"] != "json_object" {
		t.Fatalf("response_format = %v, want json_object", body["response_format"])
	}
	reqs, draftsN, sent, autoSent, errs := env.daily()
	if reqs != 1 || draftsN != 1 || sent != 0 || autoSent != 0 || errs != 0 {
		t.Fatalf("unexpected daily stats: req=%d drafts=%d sent=%d auto=%d errors=%d", reqs, draftsN, sent, autoSent, errs)
	}
}

func TestAIPipelinePromptPrefixStableAndNoDocs(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "none"
	})
	env.run(env.job("12345", "m-a", "hello there"))
	env.run(env.job("12345", "m-b", "another question"))

	raws := env.provider.rawBodies()
	if len(raws) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(raws))
	}
	var system string
	for i, raw := range raws {
		var body struct {
			Messages       []map[string]any `json:"messages"`
			ResponseFormat map[string]any   `json:"response_format"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("call %d decode: %v", i, err)
		}
		if len(body.Messages) < 2 {
			t.Fatalf("call %d messages = %v", i, body.Messages)
		}
		if body.Messages[0]["role"] != "system" {
			t.Fatalf("call %d first role = %v", i, body.Messages[0]["role"])
		}
		content, _ := body.Messages[0]["content"].(string)
		if strings.TrimSpace(content) == "" {
			t.Fatalf("call %d empty system prompt", i)
		}
		if i == 0 {
			system = content
		} else if content != system {
			t.Fatalf("system prefix changed between calls")
		}
		rf, ok := body.ResponseFormat["type"].(string)
		if !ok || rf != "json_object" {
			t.Fatalf("call %d response_format = %v", i, body.ResponseFormat)
		}
		if strings.Contains(strings.ToLower(content), "docs") && strings.Contains(strings.ToLower(content), "http") {
			t.Fatalf("unexpected docs in system prompt")
		}
	}
	if len(env.drafts()) != 0 {
		t.Fatalf("ignore decisions must not create drafts: %+v", env.drafts())
	}
}

func TestAIPipelineLearnModeLogsOnly(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "learn"
	})
	env.run(env.job("12345", "m-learn", "  hello learn mode  "))

	if env.provider.callCount() != 0 {
		t.Fatalf("learn mode must not call provider, calls=%d", env.provider.callCount())
	}
	if len(env.drafts()) != 0 {
		t.Fatalf("learn mode must not create drafts: %+v", env.drafts())
	}
	learn := env.events("learn")
	if len(learn) == 0 || !strings.HasPrefix(learn[0], "ok:") || !strings.Contains(learn[0], "message=m-learn") || !strings.Contains(learn[0], "chars=16") {
		t.Fatalf("unexpected learn event: %v", learn)
	}
}

func TestAIPipelineAutoModeConfidentReplySendsOnTelegramSecretary(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.92, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "auto"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.seedConnection("conn-1", "12345", "business", "owner", 777, "approved")

	job := env.job("12345", "m-auto", "What are your opening hours?")
	job.ConnectionID = "conn-1"
	job.ConnectionKind = "business"
	env.run(job)

	sent := env.draftsByStatus("sent")
	if len(sent) != 1 {
		t.Fatalf("expected 1 sent draft, got %d: %+v", len(sent), env.drafts())
	}
	d := sent[0]
	if !d.Auto || d.SentAt == 0 || d.Decision != "reply" || d.DraftText != "Our hours are 9 to 18." {
		t.Fatalf("unexpected sent draft: %+v", d)
	}
	sends := env.tg.customerSends()
	if len(sends) != 1 || sends[0].ChatID != "12345" || sends[0].Text != "Our hours are 9 to 18." {
		t.Fatalf("unexpected customer sends: %+v", sends)
	}
	_, draftsN, sentN, autoN, errs := env.daily()
	if draftsN != 1 || sentN != 1 || autoN != 1 || errs != 0 {
		t.Fatalf("unexpected daily stats: drafts=%d sent=%d auto=%d errors=%d", draftsN, sentN, autoN, errs)
	}
}

func TestAIPipelineAutoModeLowConfidenceEscalatesToOwner(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "maybe", 0.2, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "auto"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.seedConnection("conn-1", "12345", "business", "owner", 777, "approved")

	job := env.job("12345", "m-low", "What are your opening hours?")
	job.ConnectionID = "conn-1"
	job.ConnectionKind = "business"
	env.run(job)

	escalated := env.draftsByStatus("escalated")
	if len(escalated) != 1 {
		t.Fatalf("expected 1 escalated draft, got %d: %+v", len(escalated), env.drafts())
	}
	d := escalated[0]
	if d.Auto || d.DraftText != "" || d.Decision != "escalate" || !strings.Contains(d.Reason, "confidence") {
		t.Fatalf("unexpected escalated draft: %+v", d)
	}
	if len(env.draftsByStatus("pending")) != 0 || len(env.draftsByStatus("sent")) != 0 {
		t.Fatalf("escalation must not create pending/sent drafts: %+v", env.drafts())
	}
	if len(env.tg.customerSends()) != 0 {
		t.Fatalf("escalation must not send to customer: %+v", env.tg.customerSends())
	}
	dms := env.tg.ownerMessages()
	if len(dms) != 1 {
		t.Fatalf("expected 1 owner DM, got %d", len(dms))
	}
	dm := dms[0]
	if dm.ownerID != 777 || !strings.Contains(dm.text, "AI escalation") || !strings.Contains(dm.text, "What was checked:") {
		t.Fatalf("unexpected owner DM: %+v", dm)
	}
	for _, bad := range []string{"Suggested next steps", "rounds=", "hits=", "steps=", "status=", "ms="} {
		if strings.Contains(dm.text, bad) {
			t.Fatalf("owner DM must stay concise, found %q: %s", bad, dm.text)
		}
	}
	if len(dm.buttons) == 0 || len(dm.buttons[0]) < 2 {
		t.Fatalf("expected escalation buttons, got %+v", dm.buttons)
	}
	if d.OwnerMessageID != "dm-1" {
		t.Fatalf("owner_message_id = %q, want dm-1", d.OwnerMessageID)
	}
	_, draftsN, sentN, autoN, _ := env.daily()
	if draftsN != 0 || sentN != 0 || autoN != 0 {
		t.Fatalf("escalation must not bump drafts/sent/auto: %d/%d/%d", draftsN, sentN, autoN)
	}
}

func TestAIPipelineNoFactsPolicyEscalatesAndOwnerFallbackWarns(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "I acknowledge receipt of message 12345.", "ack", 0.95)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
	})
	env.run(env.job("12345", "m-nofacts", "Please acknowledge receipt of message 12345."))

	escalated := env.draftsByStatus("escalated")
	if len(escalated) != 1 {
		t.Fatalf("expected escalated draft, got %+v", env.drafts())
	}
	d := escalated[0]
	if d.DraftText != "" || !strings.Contains(d.Reason, "no grounding facts") {
		t.Fatalf("unexpected escalation: %+v", d)
	}
	if len(env.draftsByStatus("pending")) != 0 || len(env.draftsByStatus("sent")) != 0 {
		t.Fatalf("unexpected extra drafts: %+v", env.drafts())
	}
	if !env.hasEvent("escalation", "ok:draft=") {
		t.Fatalf("missing escalation event: %v", env.events("escalation"))
	}
	if !env.hasEvent("escalation", "warn:owner is unknown") {
		t.Fatalf("expected escalation owner fallback warning: %v", env.events("escalation"))
	}
}

func TestAIPipelineValidationFailClosedOnInventedFacts(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "It costs $42, see https://example.com/pricing.", "pricing", 0.9)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
	})
	env.run(env.job("12345", "m-invented", "How much does it cost?"))

	if len(env.drafts()) != 1 || len(env.draftsByStatus("escalated")) != 1 {
		t.Fatalf("invented facts must escalate to the owner, not create a customer reply: %+v", env.drafts())
	}
	if d := env.drafts()[0]; d.DraftText != "" || d.Decision != "escalate" {
		t.Fatalf("escalation draft must carry no reply text: %+v", d)
	}
	if len(env.draftsByStatus("pending")) != 0 || len(env.draftsByStatus("sent")) != 0 {
		t.Fatalf("invented facts must never create pending/sent drafts: %+v", env.drafts())
	}
	if !env.hasEvent("decision", "error") {
		t.Fatalf("expected decision error event: %v", env.events("decision"))
	}
	if !env.hasEvent("agent", "no_new_findings") {
		t.Fatalf("expected agent investigation attempt before escalating: %v", env.events("agent"))
	}
	_, _, _, _, errs := env.daily()
	if errs != 1 {
		t.Fatalf("daily errors = %d, want 1", errs)
	}
}

func TestAIPipelineInvalidModelOutputFailsClosed(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(call int, _ []byte) (int, string) {
		if call == 1 {
			return 200, "this is not a json decision"
		}
		return 200, `{"action":"do-something","confidence":0.5}`
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
	})
	env.run(env.job("12345", "m-bad1", "first bad output"))
	env.run(env.job("12345", "m-bad2", "second bad output"))

	if len(env.drafts()) != 0 {
		t.Fatalf("invalid model output must not create drafts: %+v", env.drafts())
	}
	if len(env.events("decision")) != 2 {
		t.Fatalf("expected 2 decision error events, got %v", env.events("decision"))
	}
	if env.provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", env.provider.callCount())
	}
	_, _, _, _, errs := env.daily()
	if errs != 2 {
		t.Fatalf("daily errors = %d, want 2", errs)
	}
}

func TestAIPipelineProviderFailureFailsClosed(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusBadRequest, ""
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
	})
	env.run(env.job("12345", "m-fail", "trigger a provider failure"))

	if len(env.drafts()) != 0 {
		t.Fatalf("provider failure must not create drafts: %+v", env.drafts())
	}
	if !env.hasEvent("generation", "error:attempts=1") {
		t.Fatalf("expected generation error event: %v", env.events("generation"))
	}
	_, _, _, _, errs := env.daily()
	if errs != 1 {
		t.Fatalf("daily errors = %d, want 1", errs)
	}
	var usageErr int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE account_id=? AND kind='decision' AND detail LIKE '%status=error%'`, env.acct.ID).Scan(&usageErr); err != nil {
		t.Fatalf("usage error query: %v", err)
	}
	if usageErr != 1 {
		t.Fatalf("usage error rows = %d, want 1", usageErr)
	}
}

func TestAIPipelineTriggers(t *testing.T) {
	t.Run("keywords_skip", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{KeywordsSkip: []string{"spam"}}
		})
		env.run(env.job("12345", "m-1", "buy spam now"))
		if env.provider.callCount() != 0 || len(env.drafts()) != 0 {
			t.Fatalf("skip trigger must not call provider or create drafts")
		}
		if !env.hasEvent("trigger", "skip=keywords_skip") {
			t.Fatalf("expected skip event: %v", env.events("trigger"))
		}
	})

	t.Run("keywords_include", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{KeywordsInclude: []string{"price"}}
		})
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || !env.hasEvent("trigger", "skip=keywords_include") {
			t.Fatalf("keywords_include skip not enforced: calls=%d events=%v", env.provider.callCount(), env.events("trigger"))
		}
		env.run(env.job("12345", "m-2", "what is the price?"))
		if env.provider.callCount() != 1 {
			t.Fatalf("matching keyword must pass trigger, calls=%d", env.provider.callCount())
		}
	})

	t.Run("only_when_mentioned", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.seedConnection("conn-1", "12345", "business", "alice", 777, "approved")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{OnlyWhenMentioned: true}
		})
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || !env.hasEvent("trigger", "skip=only_when_mentioned") {
			t.Fatalf("mention trigger not enforced: calls=%d events=%v", env.provider.callCount(), env.events("trigger"))
		}
		env.run(env.job("12345", "m-2", "@alice hello there"))
		if env.provider.callCount() != 1 {
			t.Fatalf("mentioned message must pass trigger, calls=%d", env.provider.callCount())
		}
	})

	t.Run("only_replies", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{OnlyReplies: true}
		})
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || !env.hasEvent("trigger", "skip=only_replies") {
			t.Fatalf("reply trigger not enforced: calls=%d events=%v", env.provider.callCount(), env.events("trigger"))
		}
		replyJob := env.job("12345", "m-2", "hello there")
		replyJob.Message.ReplyToID = "orig-1"
		env.run(replyJob)
		if env.provider.callCount() != 1 {
			t.Fatalf("reply message must pass trigger, calls=%d", env.provider.callCount())
		}
	})

	t.Run("cooldown", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{CooldownSec: 3600}
		})
		env.seedSentDraft("d-recent", "12345", time.Now().Add(-10*time.Second).Unix())
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || !env.hasEvent("trigger", "skip=cooldown") {
			t.Fatalf("cooldown not enforced: calls=%d events=%v", env.provider.callCount(), env.events("trigger"))
		}
	})

	t.Run("max_per_hour", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{MaxPerHour: 1}
		})
		env.seedSentDraft("d-hour", "12345", time.Now().Add(-60*time.Second).Unix())
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || !env.hasEvent("trigger", "skip=max_per_hour") {
			t.Fatalf("max_per_hour not enforced: calls=%d events=%v", env.provider.callCount(), env.events("trigger"))
		}
	})

	t.Run("invalid_stored_triggers_fail_closed", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", nil)
		if _, err := env.svc.Store.DB.ExecContext(env.ctx,
			`UPDATE ai_chat_settings SET triggers_json='{broken' WHERE account_id=? AND chat_id=?`, env.acct.ID, "12345"); err != nil {
			t.Fatalf("corrupt triggers: %v", err)
		}
		env.run(env.job("12345", "m-1", "hello there"))
		if env.provider.callCount() != 0 || len(env.drafts()) != 0 {
			t.Fatalf("invalid triggers must fail closed: calls=%d drafts=%d", env.provider.callCount(), len(env.drafts()))
		}
		if !env.hasEvent("trigger", "skip=invalid_triggers") {
			t.Fatalf("expected invalid_triggers skip event: %v", env.events("trigger"))
		}
	})

	t.Run("delay_sec", func(t *testing.T) {
		env := newAIEnv(t, "mock")
		env.saveChat("12345", func(s *core.AIChatSetting) {
			s.Mode = "approval"
			s.Triggers = assistant.Triggers{DelaySec: 1}
		})
		start := time.Now()
		env.run(env.job("12345", "m-delay", "hello after delay"))
		if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
			t.Fatalf("delay_sec not honored, elapsed=%v", elapsed)
		}
		if env.provider.callCount() != 1 {
			t.Fatalf("provider calls after delay = %d, want 1", env.provider.callCount())
		}
	})
}

func TestAIChatSettingsModesTriggersKnowledgeScopeValidationAndScan(t *testing.T) {
	env := newAIEnv(t, "mock")
	save := func(in core.AIChatSetting) (core.AIChatSetting, error) {
		in.AccountID = env.acct.ID
		in.ChatID = "12345"
		in.Enabled = true
		return env.svc.SaveAIChatSetting(env.ctx, in)
	}

	if _, err := save(core.AIChatSetting{Mode: "yolo"}); err == nil || !strings.Contains(err.Error(), "mode must be learn, approval or auto") {
		t.Fatalf("invalid mode error = %v", err)
	}
	if _, err := save(core.AIChatSetting{ApprovalMode: "yolo"}); err == nil || !strings.Contains(err.Error(), "approval_mode must be approval or auto") {
		t.Fatalf("invalid approval_mode error = %v", err)
	}
	if _, err := save(core.AIChatSetting{Triggers: assistant.Triggers{DelaySec: -1}}); err == nil {
		t.Fatalf("expected negative delay error")
	}
	bigKeywords := make([]string, 0, 50)
	for i := 0; i < 50; i++ {
		bigKeywords = append(bigKeywords, fmt.Sprintf("%02d-%s", i, strings.Repeat("x", 96)))
	}
	if _, err := save(core.AIChatSetting{Triggers: assistant.Triggers{KeywordsSkip: bigKeywords}}); err == nil || !strings.Contains(err.Error(), "triggers are too large") {
		t.Fatalf("oversized triggers error = %v", err)
	}
	if _, err := save(core.AIChatSetting{KnowledgeScope: strings.Repeat("a", 1001)}); err == nil || !strings.Contains(err.Error(), "knowledge_scope is too long") {
		t.Fatalf("long knowledge_scope error = %v", err)
	}

	// Legacy approval_mode-only save stays in sync with mode.
	legacy, err := save(core.AIChatSetting{ApprovalMode: "auto"})
	if err != nil {
		t.Fatalf("legacy save: %v", err)
	}
	if legacy.Mode != "auto" || legacy.ApprovalMode != "auto" {
		t.Fatalf("legacy save mode sync failed: %+v", legacy)
	}
	got, err := env.svc.GetAIChatSetting(env.ctx, env.acct.ID, "12345")
	if err != nil {
		t.Fatalf("GetAIChatSetting: %v", err)
	}
	if got.Mode != "auto" || got.ApprovalMode != "auto" {
		t.Fatalf("GetAIChatSetting mode sync failed: %+v", got)
	}
	chats := env.svc.ListAIChats(env.ctx, env.acct.ID)
	var info *core.AIChatInfo
	for i := range chats {
		if chats[i].ChatID == "12345" {
			info = &chats[i]
			break
		}
	}
	if info == nil || info.Mode != "auto" || info.ApprovalMode != "auto" || !info.HasSetting {
		t.Fatalf("ListAIChats legacy info = %+v", chats)
	}

	full, err := save(core.AIChatSetting{
		Mode:           "approval",
		Triggers:       assistant.Triggers{DelaySec: 2, KeywordsSkip: []string{"spam"}},
		KnowledgeScope: " Chat, Global, GitHub ",
	})
	if err != nil {
		t.Fatalf("full save: %v", err)
	}
	if full.KnowledgeScope != "chat, global, github" || full.Triggers.DelaySec != 2 {
		t.Fatalf("full save normalization failed: %+v", full)
	}
	got, err = env.svc.GetAIChatSetting(env.ctx, env.acct.ID, "12345")
	if err != nil {
		t.Fatalf("GetAIChatSetting full: %v", err)
	}
	if got.Mode != "approval" || got.Triggers.DelaySec != 2 || len(got.Triggers.KeywordsSkip) != 1 || got.Triggers.KeywordsSkip[0] != "spam" || got.KnowledgeScope != "chat, global, github" {
		t.Fatalf("GetAIChatSetting full scan failed: %+v", got)
	}
	chats = env.svc.ListAIChats(env.ctx, env.acct.ID)
	info = nil
	for i := range chats {
		if chats[i].ChatID == "12345" {
			info = &chats[i]
			break
		}
	}
	if info == nil || info.Mode != "approval" || info.Triggers.DelaySec != 2 || info.KnowledgeScope != "chat, global, github" {
		t.Fatalf("ListAIChats full scan failed: %+v", chats)
	}
}

func TestAIPipelineUnknownStoredModeFailsSafeToLearn(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Hello!", "greeting", 0.95)
	}
	env.saveChat("12345", nil)
	if _, err := env.svc.Store.DB.ExecContext(env.ctx,
		`UPDATE ai_chat_settings SET mode='weird', approval_mode='auto' WHERE account_id=? AND chat_id=?`, env.acct.ID, "12345"); err != nil {
		t.Fatalf("corrupt mode: %v", err)
	}
	env.run(env.job("12345", "m-weird", "hello"))

	if env.provider.callCount() != 0 || len(env.drafts()) != 0 {
		t.Fatalf("unknown mode must fail safe to learn: calls=%d drafts=%d", env.provider.callCount(), len(env.drafts()))
	}
	if !env.hasEvent("learn", "message=m-weird") {
		t.Fatalf("expected learn event for unknown stored mode: %v", env.events("learn"))
	}
}

func (e *aiEnv) setModuleConfig(extra map[string]any) {
	e.t.Helper()
	cfgMap := map[string]any{
		"provider":    "openai-compatible",
		"api_key":     "test-key",
		"base_url":    e.provider.srv.URL,
		"model":       "test-model",
		"api_format":  "chat",
		"timeout_sec": 5,
		"max_tokens":  256,
	}
	for k, v := range extra {
		cfgMap[k] = v
	}
	raw, _ := json.Marshal(cfgMap)
	enc, err := e.svc.Store.Encrypt(string(raw))
	if err != nil {
		e.t.Fatalf("encrypt config: %v", err)
	}
	if err := e.svc.SetSetting("module.ai.config", enc); err != nil {
		e.t.Fatalf("set ai config: %v", err)
	}
}

func TestAIPipelineVisionDescribesImageAndAllowsImageOnly(t *testing.T) {
	env := newAIEnv(t, "telegram")
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	env.tg.setDownload(png)
	env.setModuleConfig(map[string]any{"vision_enabled": true, "vision_model": "vision-model"})
	env.provider.respond = func(_ int, raw []byte) (int, string) {
		if strings.Contains(string(raw), "vision-model") {
			return 200, "Screenshot shows a red error dialog."
		}
		return 200, decisionJSON("reply", "Could you share the exact error text?", "need detail", 0.8)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	job := env.job("12345", "m-img", "look at this screenshot")
	job.Message.Attachments = []adapters.Attachment{{ID: "a1", Type: "photo", MimeType: "image/png"}}
	env.run(job)

	if env.provider.callCount() != 2 {
		t.Fatalf("expected vision + decision provider calls, got %d", env.provider.callCount())
	}
	bodies := env.provider.rawBodies()
	if !strings.Contains(string(bodies[0]), "vision-model") || !strings.Contains(string(bodies[0]), "image_url") {
		t.Fatalf("first call must be the vision call with image part: %s", string(bodies[0]))
	}
	if !strings.Contains(string(bodies[1]), "Attachment description") || !strings.Contains(string(bodies[1]), "red error dialog") {
		t.Fatalf("decision prompt must include the vision note: %s", string(bodies[1]))
	}
	if pending := env.draftsByStatus("pending"); len(pending) != 1 {
		t.Fatalf("expected 1 pending draft, got %d", len(pending))
	}
	var visionRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE kind='vision' AND model='vision-model'`).Scan(&visionRows); err != nil {
		t.Fatalf("usage query: %v", err)
	}
	if visionRows != 1 {
		t.Fatalf("expected 1 recorded vision usage row, got %d", visionRows)
	}
	if !env.hasEvent("vision", "ok") {
		t.Fatalf("expected vision ok event: %v", env.events("vision"))
	}

	// Image-only messages are accepted when vision is enabled.
	job2 := env.job("12345", "m-img2", "")
	job2.Message.Attachments = []adapters.Attachment{{ID: "a2", Type: "photo", MimeType: "image/png"}}
	env.run(job2)
	if env.provider.callCount() != 4 {
		t.Fatalf("image-only message must still trigger vision + decision, calls=%d", env.provider.callCount())
	}
}

func TestAIPipelineVisionUsesPrimaryModelWhenRequested(t *testing.T) {
	env := newAIEnv(t, "telegram")
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	env.tg.setDownload(png)
	env.setModuleConfig(map[string]any{
		"vision_enabled":     true,
		"vision_use_primary": true,
		"vision_model":       "separate-vision-model",
	})
	env.provider.respond = func(_ int, raw []byte) (int, string) {
		if strings.Contains(string(raw), "image_url") {
			return http.StatusOK, "Screenshot shows a red error dialog."
		}
		return http.StatusOK, decisionJSON("reply", "Could you share the exact error text?", "need detail", 0.8)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.KnowledgeScope = "chat" })

	job := env.job("12345", "m-img-primary", "look at this screenshot")
	job.Message.Attachments = []adapters.Attachment{{ID: "a1", Type: "photo", MimeType: "image/png"}}
	env.run(job)

	if env.provider.callCount() != 3 {
		t.Fatalf("expected vision + decision + image re-check provider calls, got %d", env.provider.callCount())
	}
	bodies := env.provider.rawBodies()
	first := string(bodies[0])
	if !strings.Contains(first, "image_url") || !strings.Contains(first, "test-model") {
		t.Fatalf("vision call must use the primary model: %s", first)
	}
	if strings.Contains(first, "separate-vision-model") {
		t.Fatalf("vision call must ignore the separate vision model: %s", first)
	}
	recheck := string(bodies[2])
	if !strings.Contains(recheck, "image_url") || !strings.Contains(recheck, "test-model") {
		t.Fatalf("agent image re-check must also use the primary model: %s", recheck)
	}
	if strings.Contains(recheck, "separate-vision-model") {
		t.Fatalf("agent image re-check must ignore the separate vision model: %s", recheck)
	}
	var visionRows int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE kind='vision' AND model='test-model'`).Scan(&visionRows); err != nil {
		t.Fatalf("usage query: %v", err)
	}
	if visionRows != 2 {
		t.Fatalf("expected 2 vision usage rows attributed to the primary model, got %d", visionRows)
	}
}

func TestAIPipelineVisionFailureDoesNotBreakText(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.tg.setDownload([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'})
	env.setModuleConfig(map[string]any{"vision_enabled": true, "vision_model": "vision-model"})
	env.provider.respond = func(_ int, raw []byte) (int, string) {
		if strings.Contains(string(raw), "vision-model") {
			return 500, ""
		}
		return 200, decisionJSON("reply", "Thanks, checking.", "ack", 0.8)
	}
	env.saveChat("12345", func(s *core.AIChatSetting) { s.KnowledgeScope = "chat" })
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	job := env.job("12345", "m-badimg", "here is a photo")
	job.Message.Attachments = []adapters.Attachment{{ID: "a1", Type: "photo", MimeType: "image/png"}}
	env.run(job)
	if len(env.draftsByStatus("pending")) != 1 {
		t.Fatalf("text pipeline must survive a vision failure")
	}
	if !env.hasEvent("vision", "error") {
		t.Fatalf("expected vision error event: %v", env.events("vision"))
	}
}

func TestAIPipelineApprovalOnlyNeverSendsUntilApproved(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.92, "K1")
	}
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "12345", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")
	env.seedConnection("conn-1", "12345", "business", "owner", 777, "approved")

	job := env.job("12345", "m-approval", "What are your opening hours?")
	job.ConnectionID = "conn-1"
	job.ConnectionKind = "business"
	env.run(job)

	pending := env.draftsByStatus("pending")
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending draft, got %d: %+v", len(pending), env.drafts())
	}
	d := pending[0]
	if d.Auto || d.SentAt != 0 || d.Decision != "reply" || d.DraftText != "Our hours are 9 to 18." {
		t.Fatalf("approval draft must stay unsent: %+v", d)
	}
	if sends := env.tg.customerSends(); len(sends) != 0 {
		t.Fatalf("approval mode must not send to customer before approve: %+v", sends)
	}
	dms := env.tg.ownerMessages()
	if len(dms) != 1 {
		t.Fatalf("expected 1 owner DM, got %d", len(dms))
	}
	dm := dms[0]
	if dm.ownerID != 777 {
		t.Fatalf("owner dm sent to %d, want 777", dm.ownerID)
	}
	for _, want := range []string{"AI draft reply", "Not sent yet", "Proposed reply:", "Our hours are 9 to 18."} {
		if !strings.Contains(dm.text, want) {
			t.Fatalf("owner DM missing %q: %s", want, dm.text)
		}
	}
	var datas []string
	for _, row := range dm.buttons {
		for _, b := range row {
			datas = append(datas, b.Data)
		}
	}
	joined := strings.Join(datas, " ")
	for _, want := range []string{"approve:" + d.ID, "reject:" + d.ID, "approveall:", "rejectall:"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("owner DM buttons missing %q: %v", want, datas)
		}
	}
	_, draftsN, sentN, autoN, _ := env.daily()
	if draftsN != 1 || sentN != 0 || autoN != 0 {
		t.Fatalf("unexpected daily stats before approve: drafts=%d sent=%d auto=%d", draftsN, sentN, autoN)
	}

	// Approve sends the reply exactly once.
	if _, err := env.svc.ApproveAIDraft(env.ctx, d.ID, "owner"); err != nil {
		t.Fatalf("ApproveAIDraft: %v", err)
	}
	sends := env.tg.customerSends()
	if len(sends) != 1 || sends[0].ChatID != "12345" || sends[0].Text != "Our hours are 9 to 18." {
		t.Fatalf("unexpected sends after approve: %+v", sends)
	}
	if len(env.draftsByStatus("pending")) != 0 || len(env.draftsByStatus("sent")) != 1 {
		t.Fatalf("unexpected drafts after approve: %+v", env.drafts())
	}
	_, draftsN, sentN, autoN, _ = env.daily()
	if sentN != 1 || autoN != 0 {
		t.Fatalf("approve must count as manual sent, not auto: sent=%d auto=%d", sentN, autoN)
	}
}

func TestAIPipelineProactiveEmptyTriggersStillDrafts(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Проверьте папку «Спам», код может быть там.", "answered from knowledge", 0.9, "K1")
	}
	// Default chat setting has no triggers configured and approval mode.
	env.saveChat("12345", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-code", "12345", "fact", "Код подтверждения", "Код приходит на email; проверьте папку Спам.")
	env.seedConnection("conn-1", "12345", "business", "owner", 777, "approved")

	// A plain statement with no question mark and no trigger keyword must still
	// be investigated and drafted for approval.
	job := env.job("12345", "m-proactive", "Мне не приходит письмо с кодом подтверждения уже второй день")
	job.ConnectionID = "conn-1"
	job.ConnectionKind = "business"
	env.run(job)

	if len(env.draftsByStatus("pending")) != 1 {
		t.Fatalf("proactive assistant must draft for a plain statement: %+v", env.drafts())
	}
	if env.hasEvent("skip", "trigger") || env.hasEvent("trigger", "skip") {
		t.Fatalf("empty triggers must not skip: %v %v", env.events("skip"), env.events("trigger"))
	}
	if len(env.tg.customerSends()) != 0 {
		t.Fatalf("proactive draft must not be sent without approval: %+v", env.tg.customerSends())
	}
	if len(env.tg.ownerMessages()) != 1 {
		t.Fatalf("expected owner DM for proactive draft, got %d", len(env.tg.ownerMessages()))
	}
}
