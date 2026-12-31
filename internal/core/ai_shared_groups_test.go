package core

import (
	"strings"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/ai"
)

func TestNormalizeAITags(t *testing.T) {
	got := normalizeAITags([]string{" #Support ", "support", "ВК", "Support_Team", "!!!", strings.Repeat("a", 60)})
	want := []string{"support", "вк", "support_team", strings.Repeat("a", 40)}
	if len(got) != len(want) {
		t.Fatalf("normalizeAITags = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalizeAITags[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if e := normalizeAITags(nil); e == nil || len(e) != 0 {
		t.Fatalf("empty normalization must be non-nil empty slice, got %#v", e)
	}
}

func TestSharedGroupSettingsPersist(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	g, err := svc.CreateAISharedGroup(ctx, AISharedGroup{
		Name: "Support", SystemPrompt: "Be kind.", ResponseRules: "No promises.",
		ContextNotes: "Both channels share fixes.", KnowledgeScope: "chat,global",
		SentryEnabled: true, Tags: []string{"#Support", "vk"}, AutoLink: true,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if g.ID == "" || g.Name != "Support" {
		t.Fatalf("unexpected created group: %+v", g)
	}
	if !g.SentryEnabled || !g.AutoLink || len(g.Tags) != 2 || g.Tags[0] != "support" {
		t.Fatalf("group settings not normalized: %+v", g)
	}
	upd, err := svc.UpdateAISharedGroup(ctx, g.ID, AISharedGroup{
		Name: "Support 2", SystemPrompt: "Updated.", KnowledgeScope: "none",
		SentryEnabled: false, Tags: []string{"support"}, AutoLink: false,
	})
	if err != nil {
		t.Fatalf("update group: %v", err)
	}
	if upd.Name != "Support 2" || upd.SystemPrompt != "Updated." || upd.KnowledgeScope != "none" || upd.SentryEnabled {
		t.Fatalf("group update not persisted: %+v", upd)
	}
	if _, err := svc.UpdateAISharedGroup(ctx, "missing", AISharedGroup{Name: "x"}); err == nil {
		t.Fatal("expected error updating missing group")
	}
}

func TestTagsAutoLinkChatsAndUnlink(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	tgAccount, err := svc.CreateAccount(ctx, "mock", "TG", nil)
	if err != nil {
		t.Fatalf("create tg account: %v", err)
	}
	vkAccount, err := svc.CreateAccount(ctx, "mock", "VK", nil)
	if err != nil {
		t.Fatalf("create vk account: %v", err)
	}
	save := func(acct, chat string, tags []string) {
		t.Helper()
		if _, err := svc.SaveAIChatSetting(ctx, AIChatSetting{
			AccountID: acct, ChatID: chat, Enabled: true, ApprovalMode: "approval",
			Tags: tags, SentryEnabled: true,
		}); err != nil {
			t.Fatalf("save chat %s/%s: %v", acct, chat, err)
		}
	}
	save(tgAccount.ID, "tg-chat", []string{"support", "exampleapp"})
	save(vkAccount.ID, "2000000001", []string{"Support"})
	save(vkAccount.ID, "other", []string{})

	groups := svc.ListAISharedGroups(ctx)
	var auto *AISharedGroup
	for i := range groups {
		if groups[i].Name == "#support" {
			auto = &groups[i]
		}
	}
	if auto == nil {
		t.Fatalf("expected auto-created #support group, got %+v", groups)
	}
	if !auto.AutoCreated || !auto.AutoLink || len(auto.Chats) != 2 {
		t.Fatalf("auto group should link both tagged chats: %+v", auto)
	}
	for _, c := range auto.Chats {
		if len(c.Source) < 4 || c.Source[:4] != "tag:" {
			t.Fatalf("expected tag source, got %+v", c)
		}
	}
	if _, linked := svc.aiGroupForChat(ctx, vkAccount.ID, "other"); linked {
		t.Fatal("unrelated chat must not be linked")
	}

	save(vkAccount.ID, "2000000001", []string{})
	if _, linked := svc.aiGroupForChat(ctx, vkAccount.ID, "2000000001"); linked {
		t.Fatal("chat must be unlinked after its tag was removed")
	}
	save(tgAccount.ID, "tg-chat", []string{})
	for _, g := range svc.ListAISharedGroups(ctx) {
		if g.ID == auto.ID {
			t.Fatalf("empty auto-created group should be cleaned up: %+v", g)
		}
	}
}

func TestAutoLinkKeepsManualLinks(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	tgAccount, err := svc.CreateAccount(ctx, "mock", "TG", nil)
	if err != nil {
		t.Fatalf("create tg: %v", err)
	}
	vkAccount, err := svc.CreateAccount(ctx, "mock", "VK", nil)
	if err != nil {
		t.Fatalf("create vk: %v", err)
	}
	manual, err := svc.LinkAISharedChat(ctx, tgAccount.ID, "tg-chat", "TG", "")
	if err != nil {
		t.Fatalf("manual link: %v", err)
	}
	if manual.AutoCreated {
		t.Fatalf("manual group must not be auto-created: %+v", manual)
	}
	if _, err := svc.SaveAIChatSetting(ctx, AIChatSetting{
		AccountID: tgAccount.ID, ChatID: "tg-chat", Enabled: true, ApprovalMode: "approval",
		Tags: []string{"support"},
	}); err != nil {
		t.Fatalf("save tg: %v", err)
	}
	if _, err := svc.SaveAIChatSetting(ctx, AIChatSetting{
		AccountID: vkAccount.ID, ChatID: "2000000001", Enabled: true, ApprovalMode: "approval",
		Tags: []string{"support"},
	}); err != nil {
		t.Fatalf("save vk: %v", err)
	}
	g, linked := svc.aiGroupForChat(ctx, tgAccount.ID, "tg-chat")
	if !linked || g.ID != manual.ID {
		t.Fatalf("manual link must be preserved, got %+v linked=%v", g, linked)
	}
}

func TestGroupPromptSettingsKnowledgeAndSentryGate(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	tgAccount, err := svc.CreateAccount(ctx, "mock", "TG", nil)
	if err != nil {
		t.Fatalf("create tg: %v", err)
	}
	vkAccount, err := svc.CreateAccount(ctx, "mock", "VK", nil)
	if err != nil {
		t.Fatalf("create vk: %v", err)
	}
	save := func(acct, chat, prompt, rules, notes, scope string, sentry bool) AIChatSetting {
		t.Helper()
		st, err := svc.SaveAIChatSetting(ctx, AIChatSetting{
			AccountID: acct, ChatID: chat, Enabled: true, ApprovalMode: "approval",
			SystemPrompt: prompt, ResponseRules: rules, ContextNotes: notes,
			KnowledgeScope: scope, SentryEnabled: sentry,
		})
		if err != nil {
			t.Fatalf("save %s/%s: %v", acct, chat, err)
		}
		return st
	}
	save(tgAccount.ID, "tg", "tg prompt", "", "", "", true)
	vk := save(vkAccount.ID, "vk", "vk prompt", "vk rules", "vk notes", "", true)
	g, err := svc.LinkAISharedChat(ctx, tgAccount.ID, "tg", "TG", "")
	if err != nil {
		t.Fatalf("link tg: %v", err)
	}
	if _, err := svc.LinkAISharedChat(ctx, vkAccount.ID, "vk", "VK", g.ID); err != nil {
		t.Fatalf("link vk: %v", err)
	}
	if _, err := svc.UpdateAISharedGroup(ctx, g.ID, AISharedGroup{
		Name: g.Name, SystemPrompt: "group prompt", ResponseRules: "group rules",
		ContextNotes: "group notes", KnowledgeScope: "none", SentryEnabled: false,
	}); err != nil {
		t.Fatalf("update group: %v", err)
	}
	job := AIJob{AccountID: vkAccount.ID, ChatID: "vk", Message: adapters.Message{Text: "help", SenderName: "Bob"}}
	built, _, _ := svc.aiBuildAssistantPromptWith(ctx, ai.Config{}, vk, job, nil, "", "", aiPromptExtra{})
	prompt := built.System + "\n" + built.User
	if !strings.Contains(prompt, "group prompt") || !strings.Contains(prompt, "vk prompt") {
		t.Fatalf("both group and chat prompts must be included: %s", prompt)
	}
	if !strings.Contains(prompt, "group rules") || !strings.Contains(prompt, "group notes") {
		t.Fatalf("group rules/notes must be included: %s", prompt)
	}
	group, hasGroup := svc.aiGroupForChat(ctx, vkAccount.ID, "vk")
	if !hasGroup || aiSentryActiveFor(vk.SentryEnabled, group, hasGroup) {
		t.Fatalf("group Sentry gate must disable Sentry facts")
	}
	if aiSentryActiveFor(true, AISharedGroup{SentryEnabled: false}, true) {
		t.Fatal("linked chat must require group Sentry enabled")
	}
	if !aiSentryActiveFor(true, AISharedGroup{}, false) {
		t.Fatal("unlinked chat with Sentry enabled should keep Sentry")
	}
}

func TestAICombinePromptsBounded(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := aiCombinePrompts("", long, 50)
	if len([]rune(got)) > 51 {
		t.Fatalf("aiCombinePrompts should cap at max, got %d runes", len([]rune(got)))
	}
	got = aiCombinePrompts("group", "chat", 100)
	if !strings.Contains(got, "group") || !strings.Contains(got, "chat") {
		t.Fatalf("aiCombinePrompts should join both parts, got %q", got)
	}
}
