package core_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
)

type fakeVKAdapter struct {
	adapters.BaseAdapter
	mu    sync.Mutex
	sends []adapters.SendRequest
	state adapters.AuthState
}

func newFakeVKAdapter() *fakeVKAdapter {
	return &fakeVKAdapter{state: adapters.AuthReady}
}

func (a *fakeVKAdapter) Messenger() string { return "vk" }
func (a *fakeVKAdapter) Capabilities() adapters.Capabilities {
	return adapters.Capabilities{
		"messages.send": adapters.CapSupported,
	}
}
func (a *fakeVKAdapter) Start(context.Context) error {
	a.mu.Lock()
	a.state = adapters.AuthReady
	a.mu.Unlock()
	return nil
}
func (a *fakeVKAdapter) Stop() {}
func (a *fakeVKAdapter) AuthState() adapters.AuthState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}
func (a *fakeVKAdapter) GetAccountInfo(context.Context) (adapters.AccountInfo, error) {
	return adapters.AccountInfo{ID: "2000000001", Messenger: "vk", DisplayName: "VK Community"}, nil
}
func (a *fakeVKAdapter) SendMessage(_ context.Context, req adapters.SendRequest) (adapters.Message, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sends = append(a.sends, req)
	return adapters.Message{
		ID: fmt.Sprintf("vk-sent-%d", len(a.sends)), ChatID: req.ChatID,
		Messenger: "vk", Text: req.Text, Date: time.Now().Unix(), IsOutgoing: true,
	}, nil
}
func (a *fakeVKAdapter) customerSends() []adapters.SendRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]adapters.SendRequest, len(a.sends))
	copy(out, a.sends)
	return out
}

func TestAIChatSettingVKDefaultsToAuto(t *testing.T) {
	vk := newAIEnv(t, "vk")
	st, err := vk.svc.GetAIChatSetting(vk.ctx, vk.acct.ID, "2000000001")
	if err != nil {
		t.Fatalf("GetAIChatSetting(vk): %v", err)
	}
	if st.Mode != "auto" || st.ApprovalMode != "auto" {
		t.Fatalf("vk default setting = %+v, want auto/auto", st)
	}
	if !st.Enabled || st.HasSetting {
		t.Fatalf("vk default should be enabled without a stored row: %+v", st)
	}

	tg := newAIEnv(t, "telegram")
	tst, err := tg.svc.GetAIChatSetting(tg.ctx, tg.acct.ID, "12345")
	if err != nil {
		t.Fatalf("GetAIChatSetting(telegram): %v", err)
	}
	if tst.Mode == "auto" || tst.ApprovalMode == "auto" {
		t.Fatalf("telegram default must stay conservative: %+v", tst)
	}
}

func TestAIPipelineVKAutoReplySendsImmediatelyWithDisclaimer(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.92, "K1")
	}
	env.seedKnowledge("k-hours", "2000000001", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	// No ai_chat_settings row is stored: VK defaults to immediate auto mode.
	job := env.job("2000000001", "vk-m-1", "What are your opening hours?")
	job.ConnectionKind = "vk"
	env.run(job)

	sent := env.draftsByStatus("sent")
	if len(sent) != 1 {
		t.Fatalf("expected 1 sent draft, got %d: %+v", len(sent), env.drafts())
	}
	d := sent[0]
	if !d.Auto || d.SentAt == 0 || d.Decision != "reply" {
		t.Fatalf("unexpected sent draft: %+v", d)
	}
	want := "Our hours are 9 to 18.\n\n" + "Подсказка дана системой ИИ. Человек скоро подключится."
	if d.DraftText != want {
		t.Fatalf("draft text = %q, want %q", d.DraftText, want)
	}
	sends := env.vk.customerSends()
	if len(sends) != 1 || sends[0].ChatID != "2000000001" || sends[0].Text != want {
		t.Fatalf("unexpected VK sends: %+v", sends)
	}
}

func TestAIPipelineVKApprovalReplyAppendsDisclaimerOnce(t *testing.T) {
	env := newAIEnv(t, "vk")
	disclaimer := "Подсказка дана системой ИИ. Человек скоро подключится."
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.\n\n"+disclaimer, "answered from hours fact", 0.92, "K1")
	}
	env.saveChat("2000000002", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "2000000002", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	job := env.job("2000000002", "vk-m-2", "What are your opening hours?")
	env.run(job)

	pending := env.draftsByStatus("pending")
	if len(pending) != 1 {
		t.Fatalf("expected 1 pending draft, got %d: %+v", len(pending), env.drafts())
	}
	if len(env.vk.customerSends()) != 0 {
		t.Fatalf("approval-mode VK draft must not auto-send")
	}
	approved, err := env.svc.ApproveAIDraft(env.ctx, pending[0].ID, "owner")
	if err != nil {
		t.Fatalf("ApproveAIDraft: %v", err)
	}
	if approved.Status != "sent" {
		t.Fatalf("approved draft status = %q", approved.Status)
	}
	sends := env.vk.customerSends()
	if len(sends) != 1 {
		t.Fatalf("expected 1 VK send, got %+v", sends)
	}
	if n := strings.Count(sends[0].Text, disclaimer); n != 1 {
		t.Fatalf("disclaimer count = %d in %q, want 1", n, sends[0].Text)
	}
}

func TestTelegramAutoReplyKeepsNoDisclaimer(t *testing.T) {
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

	sends := env.tg.customerSends()
	if len(sends) != 1 || sends[0].Text != "Our hours are 9 to 18." {
		t.Fatalf("unexpected telegram sends: %+v", sends)
	}
	if strings.Contains(sends[0].Text, "Подсказка дана системой ИИ") {
		t.Fatalf("telegram reply must not include VK disclaimer: %q", sends[0].Text)
	}
}

func TestAISimulateVKReplyIncludesDisclaimer(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.provider.respond = func(int, []byte) (int, string) {
		return 200, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.92, "K1")
	}
	env.seedKnowledge("k-hours", "2000000001", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	res, err := env.svc.SimulateAI(env.ctx, core.AISimulateInput{
		AccountID: env.acct.ID,
		ChatID:    "2000000001",
		Text:      "What are your opening hours?",
	})
	if err != nil {
		t.Fatalf("SimulateAI: %v", err)
	}
	if res.Action != "reply" || res.Mode != "auto" {
		t.Fatalf("unexpected simulate result: %+v", res)
	}
	want := "Our hours are 9 to 18.\n\nПодсказка дана системой ИИ. Человек скоро подключится."
	if res.Reply != want {
		t.Fatalf("simulate reply = %q, want %q", res.Reply, want)
	}
}

func TestObservedVKMessageEnqueuesAIJob(t *testing.T) {
	env := newAIEnv(t, "vk")
	env.svc.EnqueueAIForObservedForTest(env.ctx, env.acct.ID, []adapters.Message{
		{ID: "vk-1", ChatID: "2000000001", Text: "hello", Messenger: "vk"},
		{ID: "vk-2", ChatID: "2000000001", Text: "our reply", Messenger: "vk", IsOutgoing: true},
		{ID: "vk-3", ChatID: "2000000002", Text: "telegram", Messenger: "telegram"},
	})
	job, ok := env.svc.NextAIJobForTest()
	if !ok {
		t.Fatal("expected a queued AI job for the incoming VK message")
	}
	if job.AccountID != env.acct.ID || job.ChatID != "2000000001" || job.Message.ID != "vk-1" {
		t.Fatalf("unexpected job: %+v", job)
	}
	if job.ConnectionKind != "vk" || job.ConnectionID != "vk:2000000001" {
		t.Fatalf("unexpected connection metadata: %+v", job)
	}
	if _, ok := env.svc.NextAIJobForTest(); ok {
		t.Fatal("outgoing/non-VK messages must not enqueue jobs")
	}
}

func TestObservedNonVKMessageIgnored(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.svc.EnqueueAIForObservedForTest(env.ctx, env.acct.ID, []adapters.Message{
		{ID: "m-1", ChatID: "12345", Text: "hello", Messenger: "mock"},
	})
	if _, ok := env.svc.NextAIJobForTest(); ok {
		t.Fatal("non-VK observed messages must not enqueue AI jobs")
	}
}
