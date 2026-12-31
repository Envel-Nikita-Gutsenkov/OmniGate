package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/assistant"
)

func TestAIAgentQueryTermsExpandsSynonyms(t *testing.T) {
	fields := strings.Fields(aiAgentQueryTerms("игра вылетает java озу"))
	have := map[string]bool{}
	for _, f := range fields {
		have[f] = true
	}
	for _, want := range []string{"вылетает", "java", "озу", "краш", "ошиб", "ram", "java21"} {
		if !have[want] {
			t.Fatalf("expanded terms missing %q, got %v", want, fields)
		}
	}

	single := strings.Fields(aiAgentQueryTerms("абвгд"))
	if len(single) != 1 {
		t.Fatalf("query without known domain words should stay at base terms, got %v", single)
	}

	huge := strings.Fields(aiAgentQueryTerms(strings.Repeat("игра вылетает java озу память настройки ", 100)))
	if len(huge) > 120 {
		t.Fatalf("expanded terms must be bounded to 120, got %d", len(huge))
	}
}

func TestAIUIMapContentGroundedAndBounded(t *testing.T) {
	content := aiUIMapContent
	if n := len([]rune(content)); n > 3600 {
		t.Fatalf("UI map content too long: %d runes, want <= 3600", n)
	}
	if !strings.Contains(content, "ExampleApp") {
		t.Fatal("UI map content must use the ExampleApp product name")
	}
	for _, want := range []string{"Settings", "Performance", "Updates", "Reset", "Startup error"} {
		if !strings.Contains(content, want) {
			t.Fatalf("UI map content missing demo wording %q", want)
		}
	}
}

func TestAIExtractMemoryExcerptFindsUIMapWording(t *testing.T) {
	ex := aiExtractMemoryExcerpt(aiUIMapContent, aiQueryWords("reset settings update"), 2000)
	if ex == "" || !strings.Contains(ex, "Reset") {
		t.Fatalf("reset excerpt missing expected wording: %q", ex)
	}
	if n := len([]rune(ex)); n > 2000 {
		t.Fatalf("excerpt too long: %d runes", n)
	}

	ex2 := aiExtractMemoryExcerpt(aiUIMapContent, aiQueryWords("memory performance settings"), 1200)
	if ex2 == "" || !strings.Contains(ex2, "Performance") {
		t.Fatalf("memory excerpt missing expected wording: %q", ex2)
	}

	if ex3 := aiExtractMemoryExcerpt(aiUIMapContent, aiQueryWords("qwerty zxcvbn asdfgh"), 1200); ex3 != "" {
		t.Fatalf("unrelated query must return empty excerpt, got %q", ex3)
	}

	ex4 := aiExtractMemoryExcerpt(aiUIMapContent, aiQueryWords("startup error download failure"), 1600)
	if ex4 == "" || !strings.Contains(ex4, "Startup error") {
		t.Fatalf("error excerpt missing expected wording: %q", ex4)
	}
}

func TestAIMemoryFileSeededCurrent(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	var found *AIMemoryFile
	for _, f := range svc.ListAIMemoryFiles(ctx) {
		if f.ID == aiUIMapFileID {
			ff := f
			found = &ff
			break
		}
	}
	if found == nil {
		t.Fatal("builtin UI map memory file was not seeded")
	}
	if found.Title != aiUIMapFileTitle {
		t.Fatalf("seeded UI map title = %q, want %q", found.Title, aiUIMapFileTitle)
	}
	if found.Content != aiUIMapContent {
		t.Fatalf("seeded UI map content does not match current content (len %d vs %d)", len(found.Content), len(aiUIMapContent))
	}
	var marker string
	if err := svc.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err != nil || strings.TrimSpace(marker) == "" {
		t.Fatalf("current seed marker missing: err=%v marker=%q", err, marker)
	}
}

func resetUIMapSeedToV1(t *testing.T, svc *Service, ctx context.Context) {
	t.Helper()
	if _, err := svc.Store.DB.ExecContext(ctx, `DELETE FROM ai_meta WHERE key=?`, aiUIMapSeedMeta); err != nil {
		t.Fatalf("delete current marker: %v", err)
	}
	if _, err := svc.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		aiUIMapLegacySeedMeta, "1"); err != nil {
		t.Fatalf("seed v1 marker: %v", err)
	}
}

func TestAIMemoryFileUpgradeToCurrent(t *testing.T) {
	resetToV1 := func(t *testing.T, svc *Service, ctx context.Context) {
		t.Helper()
		resetUIMapSeedToV1(t, svc, ctx)
	}

	t.Run("upgrades unedited builtin and preserves scope", func(t *testing.T) {
		svc, ctx := newSharedTestService(t)
		resetToV1(t, svc, ctx)
		if _, err := svc.Store.DB.ExecContext(ctx,
			`UPDATE ai_memory_files SET title=?, content=?, created_at=100, updated_at=100, active=0, scope='chat', account_id='acc-1', chat_id='chat-1' WHERE id=?`,
			"Старая карта", "old map", aiUIMapFileID); err != nil {
			t.Fatalf("prepare v1 row: %v", err)
		}
		svc.EnsureAIMemoryFiles(ctx)
		var title, content, scope, accountID, chatID, source string
		var active int
		if err := svc.Store.DB.QueryRowContext(ctx,
			`SELECT title, content, active, scope, account_id, chat_id, source FROM ai_memory_files WHERE id=?`,
			aiUIMapFileID).Scan(&title, &content, &active, &scope, &accountID, &chatID, &source); err != nil {
			t.Fatalf("read upgraded row: %v", err)
		}
		if title != aiUIMapFileTitle || content != aiUIMapContent {
			t.Fatalf("unedited builtin file should be upgraded, got title=%q content len=%d", title, len(content))
		}
		if active != 0 || scope != "chat" || accountID != "acc-1" || chatID != "chat-1" || source != "builtin" {
			t.Fatalf("upgrade must preserve owner scope/active/source, got active=%d scope=%q account=%q chat=%q source=%q", active, scope, accountID, chatID, source)
		}
		var marker string
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err != nil || strings.TrimSpace(marker) == "" {
			t.Fatalf("current marker not set after upgrade: err=%v marker=%q", err, marker)
		}
	})

	t.Run("keeps owner edited builtin", func(t *testing.T) {
		svc, ctx := newSharedTestService(t)
		resetToV1(t, svc, ctx)
		if _, err := svc.Store.DB.ExecContext(ctx,
			`UPDATE ai_memory_files SET title=?, content=?, created_at=100, updated_at=200 WHERE id=?`,
			"My custom title", "My custom map", aiUIMapFileID); err != nil {
			t.Fatalf("prepare edited row: %v", err)
		}
		svc.EnsureAIMemoryFiles(ctx)
		var title, content string
		if err := svc.Store.DB.QueryRowContext(ctx,
			`SELECT title, content FROM ai_memory_files WHERE id=?`, aiUIMapFileID).Scan(&title, &content); err != nil {
			t.Fatalf("read edited row: %v", err)
		}
		if title != "My custom title" || content != "My custom map" {
			t.Fatalf("owner-edited builtin file must not be overwritten, got title=%q content=%q", title, content)
		}
		var marker string
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err != nil || strings.TrimSpace(marker) == "" {
			t.Fatalf("current marker not set after keeping edit: err=%v marker=%q", err, marker)
		}
	})

	t.Run("does not resurrect deleted builtin from v1", func(t *testing.T) {
		svc, ctx := newSharedTestService(t)
		resetToV1(t, svc, ctx)
		if _, err := svc.Store.DB.ExecContext(ctx, `DELETE FROM ai_memory_files WHERE id=?`, aiUIMapFileID); err != nil {
			t.Fatalf("delete builtin: %v", err)
		}
		svc.EnsureAIMemoryFiles(ctx)
		var count int
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_memory_files WHERE id=?`, aiUIMapFileID).Scan(&count); err != nil {
			t.Fatalf("count builtin: %v", err)
		}
		if count != 0 {
			t.Fatalf("v1 migration must not resurrect a deleted builtin file, got %d rows", count)
		}
		var marker string
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err != nil || strings.TrimSpace(marker) == "" {
			t.Fatalf("current marker not set after delete: err=%v marker=%q", err, marker)
		}
	})

	t.Run("does not resurrect deleted builtin from v2", func(t *testing.T) {
		svc, ctx := newSharedTestService(t)
		if _, err := svc.Store.DB.ExecContext(ctx, `DELETE FROM ai_meta WHERE key=?`, aiUIMapSeedMeta); err != nil {
			t.Fatalf("delete current marker: %v", err)
		}
		if _, err := svc.Store.DB.ExecContext(ctx,
			`INSERT INTO ai_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			aiUIMapV2SeedMeta, "1"); err != nil {
			t.Fatalf("seed v2 marker: %v", err)
		}
		if _, err := svc.Store.DB.ExecContext(ctx, `DELETE FROM ai_memory_files WHERE id=?`, aiUIMapFileID); err != nil {
			t.Fatalf("delete builtin: %v", err)
		}
		svc.EnsureAIMemoryFiles(ctx)
		var count int
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_memory_files WHERE id=?`, aiUIMapFileID).Scan(&count); err != nil {
			t.Fatalf("count builtin: %v", err)
		}
		if count != 0 {
			t.Fatalf("v2 migration must not resurrect a deleted builtin file, got %d rows", count)
		}
		var marker string
		if err := svc.Store.DB.QueryRowContext(ctx, `SELECT value FROM ai_meta WHERE key=?`, aiUIMapSeedMeta).Scan(&marker); err != nil || strings.TrimSpace(marker) == "" {
			t.Fatalf("current marker not set after delete from v2: err=%v marker=%q", err, marker)
		}
	})
}

func TestAILoadRelatedHistoryAcrossLinkedChats(t *testing.T) {
	svc, ctx := newSharedTestService(t)
	tg, err := svc.CreateAccount(ctx, "mock", "TG", nil)
	if err != nil {
		t.Fatalf("create tg: %v", err)
	}
	vk, err := svc.CreateAccount(ctx, "mock", "VK", nil)
	if err != nil {
		t.Fatalf("create vk: %v", err)
	}
	g, err := svc.LinkAISharedChat(ctx, tg.ID, "tg-chat", "TG Support", "")
	if err != nil {
		t.Fatalf("link tg: %v", err)
	}
	if _, err := svc.LinkAISharedChat(ctx, vk.ID, "vk-chat", "VK Support", g.ID); err != nil {
		t.Fatalf("link vk: %v", err)
	}
	insert := func(accountID, chatID, id, sender, text string, date int64) {
		t.Helper()
		raw, err := json.Marshal(adapters.Message{ID: id, ChatID: chatID, SenderName: sender, Text: text, Date: date})
		if err != nil {
			t.Fatalf("marshal message: %v", err)
		}
		if _, err := svc.Store.DB.ExecContext(ctx,
			`INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES(?,?,?,?,?,?)`,
			accountID, chatID, id, date, string(raw), date); err != nil {
			t.Fatalf("insert message %s: %v", id, err)
		}
	}
	insert(tg.ID, "tg-chat", "tg-1", "Anna", "Runtime: поставьте максимум ОЗУ 4096 МБ в настройках", 1000)
	insert(tg.ID, "tg-chat", "tg-2", "Ivan", "Установите RustDesk и дайте доступ к компьютеру", 1100)
	insert(tg.ID, "other-chat", "tg-3", "Secret", "Runtime: поставьте максимум ОЗУ 4096 МБ в настройках", 1200)
	insert(vk.ID, "vk-chat", "vk-current", "Client", "Runtime максимум ОЗУ 4096", 1300)

	lines := svc.aiLoadRelatedHistory(ctx, vk.ID, "vk-chat", "vk-current", "почему вылетает java память", 8, 3000)
	if len(lines) != 1 {
		t.Fatalf("expected 1 related history line, got %d: %+v", len(lines), lines)
	}
	if !strings.Contains(lines[0].Text, "4096") || !strings.Contains(lines[0].Who, "Anna") {
		t.Fatalf("unexpected related line: %+v", lines[0])
	}
	for _, ln := range lines {
		if strings.Contains(strings.ToLower(ln.Text), "rustdesk") {
			t.Fatalf("remote-access chatter must never be returned: %+v", ln)
		}
		if strings.Contains(ln.Who, "Secret") || strings.Contains(ln.Text, "Secret") {
			t.Fatalf("unlinked chat message leaked: %+v", ln)
		}
	}
}

func TestAIMergeRelatedDedupesAndFiltersRemoteTools(t *testing.T) {
	base := []assistant.HistoryLine{{
		When: "01-01 10:00", Who: "Anna [Mock]", Text: "Runtime: поставьте максимум ОЗУ 4096 МБ в настройках",
	}}
	extra := []assistant.HistoryLine{
		{When: "01-01 10:00", Who: "Anna [Mock]", Text: "Runtime: поставьте максимум ОЗУ 4096 МБ в настройках"},
		{When: "01-01 11:00", Who: "Ivan [TG]", Text: "Установите RustDesk и дайте доступ"},
	}
	merged := aiMergeRelated(base, extra, nil)
	if len(merged) != 1 {
		t.Fatalf("duplicate and remote-tool lines must be dropped, got %+v", merged)
	}
	local := []assistant.HistoryLine{base[0]}
	if got := aiMergeRelated(base, nil, local); len(got) != 0 {
		t.Fatalf("line already present in local conversation must be dropped, got %+v", got)
	}
}
