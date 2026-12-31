package core

import (
	"context"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
	"private-gateway/internal/storage"
)

func TestCleanupPreservesImportedHistory(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Storage.RetentionDays = 30
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	svc, err := New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	old := time.Now().AddDate(0, 0, -90).Unix()
	_, err = store.DB.ExecContext(ctx, `INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES
		('acc','chat','live-old',?, '{}', ?),
		('acc','chat','import:chat:1',?, '{}', ?),
		('acc','chat','import:chat:2',?, '{}', ?)`, old, old, old, old, old, old)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	svc.cleanupOnce(ctx)
	var live, imported int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE message_id='live-old'`).Scan(&live)
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE message_id LIKE 'import:%'`).Scan(&imported)
	if live != 0 {
		t.Fatalf("expected old live message to be deleted, got %d", live)
	}
	if imported != 2 {
		t.Fatalf("expected imported history to be preserved, got %d", imported)
	}
}

func TestCleanupRespectsAlwaysStore(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Storage.RetentionDays = 30
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	svc, err := New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()
	old := time.Now().AddDate(0, 0, -90).Unix()
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES
		('acc','support','live-support',?, '{}', ?),
		('acc','other','live-other',?, '{}', ?)`, old, old, old, old); err != nil {
		t.Fatalf("insert messages: %v", err)
	}
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_chat_settings(account_id, chat_id, enabled, always_store, updated_at) VALUES('acc','support',1,1,?)`, old); err != nil {
		t.Fatalf("insert setting: %v", err)
	}
	svc.cleanupOnce(ctx)
	var kept, deleted int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE message_id='live-support'`).Scan(&kept)
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE message_id='live-other'`).Scan(&deleted)
	if kept != 1 {
		t.Fatalf("expected always_store chat history to be kept, got %d", kept)
	}
	if deleted != 0 {
		t.Fatalf("expected regular chat history to be deleted, got %d", deleted)
	}
}
