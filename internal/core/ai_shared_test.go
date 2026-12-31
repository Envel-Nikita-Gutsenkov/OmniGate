package core

import (
	"context"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/assistant"
	"private-gateway/internal/config"
	"private-gateway/internal/storage"
)

func newSharedTestService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := adapters.NewRegistry()
	reg.Register("mock", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return mock.New(accountID, c)
	})
	svc, err := New(cfg, store, reg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(svc.Close)
	return svc, context.Background()
}

func TestSharedGroupSharesMemoryAcrossMessengers(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	g, err := svc.LinkAISharedChat(ctx, "telegram-1", "tg-chat", "Example Support", "")
	if err != nil {
		t.Fatalf("link tg: %v", err)
	}
	if _, err := svc.LinkAISharedChat(ctx, "vk-1", "2000000001", "Example Support", g.ID); err != nil {
		t.Fatalf("link vk: %v", err)
	}

	if _, err := svc.AddAIMemory(ctx, "chat", "telegram-1", "tg-chat", "fact", "TG learned fix for Runtime 17", "owner"); err != nil {
		t.Fatalf("add memory: %v", err)
	}
	vkMem := svc.aiPromptMemories(ctx, "vk-1", "2000000001")
	if !memoryHasText(vkMem, "TG learned fix for Runtime 17") {
		t.Fatalf("vk chat should see tg chat memory, got %+v", vkMem)
	}
	otherMem := svc.aiPromptMemories(ctx, "vk-1", "unlinked-chat")
	if memoryHasText(otherMem, "TG learned fix for Runtime 17") {
		t.Fatalf("unlinked chat must stay isolated, got %+v", otherMem)
	}

	if _, err := svc.AddAIKnowledgeItem(ctx, AIKnowledgeItem{
		AccountID: "telegram-1", ChatID: "tg-chat", Kind: "faq", Title: "Memory crash",
		Content: "Set max RAM to 4096 MB in settings", Source: "manual",
	}); err != nil {
		t.Fatalf("add knowledge: %v", err)
	}
	facts := svc.aiLoadPromptKnowledgeItems(ctx, "vk-1", "2000000001", "игра вылетает память", aiKnowledgeScope{chat: true, global: true})
	if len(facts) == 0 || !promptFactHasText(facts, "4096 MB") {
		t.Fatalf("vk chat should retrieve tg knowledge, got %+v", facts)
	}
	isolated := svc.aiLoadPromptKnowledgeItems(ctx, "vk-1", "unlinked-chat", "игра вылетает память", aiKnowledgeScope{chat: true, global: true})
	if promptFactHasText(isolated, "4096 MB") {
		t.Fatalf("unlinked chat must not see group knowledge, got %+v", isolated)
	}

	// Unlinking stops sharing.
	if err := svc.UnlinkAISharedChat(ctx, "vk-1", "2000000001"); err != nil {
		t.Fatalf("unlink vk: %v", err)
	}
	after := svc.aiPromptMemories(ctx, "vk-1", "2000000001")
	if memoryHasText(after, "TG learned fix for Runtime 17") {
		t.Fatalf("unlinked memory must be gone, got %+v", after)
	}
}

func TestMemoryFilesCRUDAndPromptInjection(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	g, err := svc.LinkAISharedChat(ctx, "telegram-1", "tg-chat", "TG", "")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if _, err := svc.LinkAISharedChat(ctx, "vk-1", "2000000001", "VK", g.ID); err != nil {
		t.Fatalf("link vk: %v", err)
	}

	global, err := svc.CreateAIMemoryFile(ctx, AIMemoryFile{Title: "Global FAQ", Content: "Always check RAM", Scope: "global"})
	if err != nil {
		t.Fatalf("create global: %v", err)
	}
	group, err := svc.CreateAIMemoryFile(ctx, AIMemoryFile{Title: "Support playbook", Content: "VK and TG share fixes", Scope: "group", GroupID: g.ID})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	tgOnly, err := svc.CreateAIMemoryFile(ctx, AIMemoryFile{Title: "TG note", Content: "TG-only secret", Scope: "chat", AccountID: "telegram-1", ChatID: "tg-chat"})
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}

	files := svc.aiLoadPromptMemoryFiles(ctx, "vk-1", "2000000001")
	if !memoryFileHasTitle(files, "Global FAQ") || !memoryFileHasTitle(files, "Support playbook") {
		t.Fatalf("vk should receive global and group files, got %+v", files)
	}
	if memoryFileHasTitle(files, "TG note") {
		t.Fatalf("chat-scoped file must not leak to other chat: %+v", files)
	}

	// Update content and title.
	updated, err := svc.UpdateAIMemoryFile(ctx, AIMemoryFile{ID: group.ID, Title: "Support playbook v2", Content: "Updated playbook"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Title != "Support playbook v2" || updated.Content != "Updated playbook" {
		t.Fatalf("unexpected update result: %+v", updated)
	}

	// Toggle off removes it from prompt loading.
	if _, err := svc.SetAIMemoryFileActive(ctx, group.ID, false); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	files = svc.aiLoadPromptMemoryFiles(ctx, "vk-1", "2000000001")
	if memoryFileHasTitle(files, "Support playbook v2") {
		t.Fatalf("inactive file must not be injected: %+v", files)
	}

	// Delete.
	if err := svc.DeleteAIMemoryFile(ctx, tgOnly.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := svc.DeleteAIMemoryFile(ctx, tgOnly.ID); err != ErrNotFound {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
	all := svc.ListAIMemoryFiles(ctx)
	if memoryFileHasTitle(all, "TG note") {
		t.Fatalf("deleted file still listed: %+v", all)
	}
	if !memoryFileHasTitle(all, global.Title) {
		t.Fatalf("global file missing from list: %+v", all)
	}
	if _, err := svc.CreateAIMemoryFile(ctx, AIMemoryFile{Title: "bad", Content: "x", Scope: "chat"}); err == nil {
		t.Fatalf("chat scope without chat id should fail")
	}
}

func TestBuiltinUIMapFileSeededOnce(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	files := svc.ListAIMemoryFiles(ctx)
	var seeded *AIMemoryFile
	for i := range files {
		if files[i].ID == aiUIMapFileID {
			seeded = &files[i]
			break
		}
	}
	if seeded == nil {
		t.Fatalf("expected builtin UI map memory file to be seeded, got %+v", files)
	}
	if seeded.Source != "builtin" || !seeded.Active || seeded.Scope != "global" || seeded.Title == "" || seeded.Content == "" {
		t.Fatalf("unexpected seeded file: %+v", seeded)
	}
	if err := svc.DeleteAIMemoryFile(ctx, aiUIMapFileID); err != nil {
		t.Fatalf("delete seeded: %v", err)
	}
	svc.EnsureAIMemoryFiles(ctx)
	for _, f := range svc.ListAIMemoryFiles(ctx) {
		if f.ID == aiUIMapFileID {
			t.Fatalf("deleted builtin file must not be resurrected")
		}
	}
}

func memoryHasText(items []AIMemory, text string) bool {
	for _, m := range items {
		if m.Content == text {
			return true
		}
	}
	return false
}

func memoryFileHasTitle(files []AIMemoryFile, title string) bool {
	for _, f := range files {
		if f.Title == title {
			return true
		}
	}
	return false
}

func promptFactHasText(facts []assistant.PromptFact, text string) bool {
	for _, f := range facts {
		if strings.Contains(f.Content, text) {
			return true
		}
	}
	return false
}
