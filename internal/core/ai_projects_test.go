package core_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func TestAIProjectAggregateAndScope(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.saveChat("500", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-1", "500", "fact", "Hours", "Opening hours are 9 to 18.")

	proj, err := env.svc.CreateAIProject(env.ctx, core.AISharedGroup{
		Name:        "Поддержка",
		Description: "Основной проект поддержки",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if proj.Name != "Поддержка" || proj.Description != "Основной проект поддержки" {
		t.Fatalf("project fields: %+v", proj.AISharedGroup)
	}
	if _, err := env.svc.LinkAISharedChat(env.ctx, env.acct.ID, "500", "Support chat", proj.ID); err != nil {
		t.Fatalf("link chat: %v", err)
	}
	site, err := env.svc.AddAISiteForGroup(env.ctx, "https://example.com/", true, proj.ID)
	if err != nil {
		t.Fatalf("add site: %v", err)
	}
	if site.GroupID != proj.ID {
		t.Fatalf("site group = %q, want %q", site.GroupID, proj.ID)
	}
	repo, err := env.svc.AddAIRepoForGroup(env.ctx, "owner/repo", "main", "", true, proj.ID)
	if err != nil {
		t.Fatalf("add repo: %v", err)
	}
	if repo.GroupID != proj.ID {
		t.Fatalf("repo group = %q, want %q", repo.GroupID, proj.ID)
	}
	if _, err := env.svc.CreateAIMemoryFile(env.ctx, core.AIMemoryFile{
		Title: "Playbook", Content: "rules", Scope: "group", GroupID: proj.ID,
	}); err != nil {
		t.Fatalf("memory file: %v", err)
	}

	got, err := env.svc.GetAIProject(env.ctx, proj.ID)
	if err != nil {
		t.Fatalf("get project: %v", err)
	}
	if len(got.Chats) != 1 || len(got.Sites) != 1 || len(got.Repos) != 1 {
		t.Fatalf("aggregate = chats %d sites %d repos %d", len(got.Chats), len(got.Sites), len(got.Repos))
	}
	if got.KnowledgeCount != 1 || got.MemoryFilesCount != 1 {
		t.Fatalf("aggregate counts = knowledge %d memory %d", got.KnowledgeCount, got.MemoryFilesCount)
	}
	if got.Description != "Основной проект поддержки" {
		t.Fatalf("description lost: %q", got.Description)
	}
	list := env.svc.ListAIProjects(env.ctx)
	if len(list) != 1 {
		t.Fatalf("projects = %d, want 1", len(list))
	}

	// Deleting a project with linked chats is refused.
	if err := env.svc.DeleteAIProject(env.ctx, proj.ID); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("delete with chats: got %v, want ErrInvalidInput", err)
	}
	if err := env.svc.UnlinkAISharedChat(env.ctx, env.acct.ID, "500"); err != nil {
		t.Fatalf("unlink chat: %v", err)
	}
	// Sites still attached also block deletion.
	if err := env.svc.DeleteAIProject(env.ctx, proj.ID); !errors.Is(err, core.ErrInvalidInput) {
		t.Fatalf("delete with sites: got %v, want ErrInvalidInput", err)
	}
	if err := env.svc.DeleteAISite(env.ctx, site.ID); err != nil {
		t.Fatalf("delete site: %v", err)
	}
	if err := env.svc.DeleteAIRepo(env.ctx, repo.ID); err != nil {
		t.Fatalf("delete repo: %v", err)
	}
	if err := env.svc.DeleteAIProject(env.ctx, proj.ID); err != nil {
		t.Fatalf("delete empty project: %v", err)
	}
	if _, err := env.svc.GetAIProject(env.ctx, proj.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted project readable: %v", err)
	}
}

func TestAITestSessionProjectAndMultiSender(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.provider.respond = func(int, []byte) (int, string) {
		return http.StatusOK, decisionJSON("reply", "Our hours are 9 to 18.", "answered from hours fact", 0.9, "K1")
	}
	env.saveChat("500", func(s *core.AIChatSetting) {
		s.Mode = "approval"
		s.KnowledgeScope = "chat"
	})
	env.seedKnowledge("k-hours", "500", "fact", "Opening hours", "Opening hours are 9:00 to 18:00.")

	proj, err := env.svc.CreateAIProject(env.ctx, core.AISharedGroup{Name: "Support"})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := env.svc.LinkAISharedChat(env.ctx, env.acct.ID, "500", "Support", proj.ID); err != nil {
		t.Fatalf("link chat: %v", err)
	}

	// A project session needs no explicit account: it derives the linked chat.
	sess, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{ProjectID: proj.ID})
	if err != nil {
		t.Fatalf("create project session: %v", err)
	}
	if sess.ProjectID != proj.ID || sess.AccountID != env.acct.ID || sess.ChatID != "500" {
		t.Fatalf("derived session = %+v", sess)
	}
	if _, err := env.svc.CreateAITestSession(env.ctx, core.AITestSessionInput{
		ProjectID: "aisg-missing",
	}); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown project: got %v, want ErrNotFound", err)
	}
	projectsSessions, err := env.svc.ListAIProjectTestSessions(env.ctx, proj.ID)
	if err != nil || len(projectsSessions) != 1 {
		t.Fatalf("project sessions = %d err=%v", len(projectsSessions), err)
	}

	if _, _, _, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "Когда вы открываетесь?", "Клиент 1"); err != nil {
		t.Fatalf("send sender 1: %v", err)
	}
	if _, _, _, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "А у вас есть сервер?", "Клиент 2"); err != nil {
		t.Fatalf("send sender 2: %v", err)
	}
	_, msgs, _, err := env.svc.SendAITestMessage(env.ctx, sess.ID, "да", "Клиент 1")
	if err != nil {
		t.Fatalf("send short follow-up: %v", err)
	}
	// Senders are persisted on client rows and returned.
	senders := map[string]int{}
	for _, m := range msgs {
		if m.Role == "client" {
			senders[m.Sender]++
		}
	}
	if senders["Клиент 1"] != 2 || senders["Клиент 2"] != 1 {
		t.Fatalf("stored senders = %+v, want Клиент 1 x2 and Клиент 2 x1", senders)
	}
	// The third request's prompt history must label each customer by sender.
	bodies := env.provider.rawBodies()
	if len(bodies) < 3 {
		t.Fatalf("provider calls = %d, want >=3", len(bodies))
	}
	last := string(bodies[len(bodies)-1])
	if !strings.Contains(last, "Клиент 1") || !strings.Contains(last, "Клиент 2") {
		t.Fatalf("prompt history lost sender labels: %s", last)
	}
}
