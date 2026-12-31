package core_test

import (
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func TestAISanitizeKnowledgeRemovesRemoteAccessToolsAndDeadLinks(t *testing.T) {
	env := newAIEnv(t, "telegram")
	env.seedKnowledge("k-diag", "", "faq", "Диагностика проблем Example App",
		"Попросите клиента скачать AnyDesk и установить удаленный доступ. Задать 5 вопросов сразу.")
	env.seedKnowledge("k-remote", "", "faq", "Удалённая помощь",
		"Установите AnyDesk по ссылке https://anydesk.com/ru и подключитесь.")
	env.seedKnowledge("k-download", "", "faq", "Загрузка приложения",
		"Скачайте приложение с https://legacy.example.com/ru и установите Runtime.")
	env.seedKnowledge("k-java", "", "fact", "Установка Runtime для Example App",
		"Скачайте Runtime с https://old.example.com/runtime.html.")

	updated, err := env.svc.SanitizeAIKnowledgeForTest(env.ctx)
	if err != nil {
		t.Fatalf("sanitize: %v", err)
	}
	if updated != 4 {
		t.Fatalf("updated = %d, want 4", updated)
	}

	var diagTitle, diagContent string
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT title, content FROM ai_knowledge_items WHERE id='k-diag'`).Scan(&diagTitle, &diagContent); err != nil {
		t.Fatalf("read diag: %v", err)
	}
	if !strings.Contains(diagContent, "Performance") || strings.Contains(strings.ToLower(diagContent), "anydesk") {
		t.Fatalf("diag not sanitized: %q", diagContent)
	}
	var remoteKind, remoteContent string
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT kind, content FROM ai_knowledge_items WHERE id='k-remote'`).Scan(&remoteKind, &remoteContent); err != nil {
		t.Fatalf("read remote: %v", err)
	}
	if remoteKind != "rule" || strings.Contains(strings.ToLower(remoteContent), "anydesk") {
		t.Fatalf("remote rule not sanitized: kind=%q content=%q", remoteKind, remoteContent)
	}
	if !strings.Contains(remoteContent, "human specialist") || !strings.Contains(remoteContent, "escalate") {
		t.Fatalf("remote rule must forbid remote tools and escalate silently: %q", remoteContent)
	}
	var dlContent, dlHash string
	var dlTokens int
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT content, content_hash, tokens FROM ai_knowledge_items WHERE id='k-download'`).Scan(&dlContent, &dlHash, &dlTokens); err != nil {
		t.Fatalf("read download: %v", err)
	}
	if strings.Contains(dlContent, "legacy.example.com") || !strings.Contains(dlContent, "https://example.com/") {
		t.Fatalf("download link not replaced: %q", dlContent)
	}
	if dlHash == "" || dlTokens <= 0 {
		t.Fatalf("hash/tokens not recomputed: hash=%q tokens=%d", dlHash, dlTokens)
	}
	var javaContent string
	if err := env.svc.Store.DB.QueryRowContext(env.ctx,
		`SELECT content FROM ai_knowledge_items WHERE id='k-java'`).Scan(&javaContent); err != nil {
		t.Fatalf("read java: %v", err)
	}
	if strings.Contains(javaContent, "old.example.com") || !strings.Contains(javaContent, "https://example.com/runtime.html") {
		t.Fatalf("old domain not rewritten with path: %q", javaContent)
	}
	// The admin panel host is a separate service and must be preserved.
	updatedPanel, ok := core.AIRewriteLauncherDomainsForTest("Панель: https://panel.old.example.com/login, сайт: http://www.old.example.com/download")
	if !ok || !strings.Contains(updatedPanel, "https://panel.old.example.com/login") || !strings.Contains(updatedPanel, "https://example.com/download") {
		t.Fatalf("unexpected domain rewrite: %q", updatedPanel)
	}
	// Idempotent: nothing left to rewrite.
	again, err := env.svc.SanitizeAIKnowledgeForTest(env.ctx)
	if err != nil {
		t.Fatalf("second sanitize: %v", err)
	}
	if again != 0 {
		t.Fatalf("second sanitize updated %d rows, want 0", again)
	}
}
