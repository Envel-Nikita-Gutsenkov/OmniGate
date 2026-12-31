package storage

import (
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenEncryptedAndKeyPermissions(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, true, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	if len(store.Key) != 32 {
		t.Fatalf("expected 32-byte key, got %d", len(store.Key))
	}
	keyPath := filepath.Join(dir, "keys", "master.key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("key file permissions = %o, want 600", perm)
	}
}

func TestOpenTightensFilePermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	// Simulate a permissive pre-existing data directory.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	store, err := Open(dir, false, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("data dir permissions = %o, want 700", perm)
	}
	dbInfo, err := os.Stat(filepath.Join(dir, "gateway.db"))
	if err != nil {
		t.Fatalf("stat db: %v", err)
	}
	if perm := dbInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("db permissions = %o, want 600", perm)
	}
}

func TestOpenInvalidKeyFails(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "bad.key")
	if err := os.WriteFile(keyPath, []byte("not-a-valid-key"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	if _, err := Open(dir, true, keyPath); err == nil {
		t.Fatalf("expected error for invalid master key")
	}
}

func TestEncryptDecryptRoundtrip(t *testing.T) {
	store, err := Open(t.TempDir(), true, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	plain := "sensitive secret payload"
	enc, err := store.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("ciphertext missing format prefix: %q", enc)
	}
	if strings.Contains(enc, plain) {
		t.Fatalf("ciphertext contains plaintext")
	}
	dec, err := store.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if dec != plain {
		t.Fatalf("roundtrip mismatch: got %q want %q", dec, plain)
	}

	// Nonces make ciphertext non-deterministic.
	enc2, err := store.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt second: %v", err)
	}
	if enc == enc2 {
		t.Fatalf("expected different ciphertext for same plaintext (random nonce)")
	}

	// Empty values pass through.
	if v, err := store.Encrypt(""); err != nil || v != "" {
		t.Fatalf("Encrypt empty = (%q, %v)", v, err)
	}
	if v, err := store.Decrypt(""); err != nil || v != "" {
		t.Fatalf("Decrypt empty = (%q, %v)", v, err)
	}
	// Values without prefix pass through unchanged.
	if v, err := store.Decrypt("plain-text"); err != nil || v != "plain-text" {
		t.Fatalf("Decrypt plain = (%q, %v)", v, err)
	}
}

func TestDecryptFailures(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, true, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	enc, err := store.Encrypt("hello world")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Corrupt base64.
	if _, err := store.Decrypt("enc:v1:!!!not-base64!!!"); err == nil {
		t.Fatalf("expected error for invalid base64")
	}
	// Too short ciphertext.
	if _, err := store.Decrypt("enc:v1:" + base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatalf("expected error for too-short ciphertext")
	}
	// Tampered ciphertext fails authentication.
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, "enc:v1:"))
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	raw[len(raw)-1] ^= 0xff
	tampered := "enc:v1:" + base64.StdEncoding.EncodeToString(raw)
	if _, err := store.Decrypt(tampered); err == nil {
		t.Fatalf("expected error for tampered ciphertext")
	}

	// Wrong key fails.
	other, err := Open(t.TempDir(), true, "")
	if err != nil {
		t.Fatalf("Open other: %v", err)
	}
	defer other.Close()
	if _, err := other.Decrypt(enc); err == nil {
		t.Fatalf("expected error decrypting with wrong key")
	}

	// Unencrypted store has no key: refuses encrypted values, passes plaintext.
	plainStore, err := Open(t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Open unencrypted: %v", err)
	}
	defer plainStore.Close()
	if plainStore.Key != nil {
		t.Fatalf("unencrypted store should have nil key")
	}
	if _, err := plainStore.Decrypt(enc); err == nil {
		t.Fatalf("expected error decrypting encrypted value without key")
	}
	if got, err := plainStore.Encrypt("abc"); err != nil || got != "abc" {
		t.Fatalf("unencrypted Encrypt = (%q, %v), want passthrough", got, err)
	}
}

func TestPersistenceAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, true, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	enc, err := store.Encrypt("persisted secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if _, err := store.DB.Exec(`INSERT INTO settings(key, value) VALUES('k', ?)`, enc); err != nil {
		t.Fatalf("insert settings: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dir, true, "")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()

	var value string
	if err := reopened.DB.QueryRow(`SELECT value FROM settings WHERE key='k'`).Scan(&value); err != nil {
		t.Fatalf("select settings: %v", err)
	}
	dec, err := reopened.Decrypt(value)
	if err != nil {
		t.Fatalf("Decrypt after reopen: %v", err)
	}
	if dec != "persisted secret" {
		t.Fatalf("value after reopen = %q", dec)
	}
}

func TestMigrationsCreateTables(t *testing.T) {
	store, err := Open(t.TempDir(), false, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	want := []string{
		"schema_version", "admin", "sessions", "accounts", "clients", "policies",
		"chats", "messages", "approvals", "outbox", "exports", "cooldowns",
		"refresh_state", "audit", "settings", "relay_state",
		"ai_chat_settings", "ai_drafts", "ai_style_profiles", "ai_knowledge_items",
		"ai_test_sessions", "ai_test_messages", "ai_test_images", "ai_usage",
		"ai_repos", "ai_knowledge", "ai_sites", "ai_site_pages",
	}
	for _, table := range want {
		var name string
		err := store.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("missing table %q: %v", table, err)
		}
	}
	var version int
	if err := store.DB.QueryRow(`SELECT version FROM schema_version LIMIT 1`).Scan(&version); err != nil {
		t.Fatalf("schema_version: %v", err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}
	// Assistant columns added by idempotent migrations must exist.
	checkCols := map[string][]string{
		"ai_chat_settings":   {"mode", "triggers_json", "knowledge_scope"},
		"ai_drafts":          {"decision", "reason", "confidence", "evidence_json", "tokens_in", "tokens_out", "latency_ms", "dry_run", "verify_status", "verify_reason", "verify_checks_json"},
		"ai_knowledge":       {"branch", "url"},
		"ai_knowledge_items": {"content_hash", "source", "learned_at", "valid_at"},
	}
	for table, cols := range checkCols {
		for _, col := range cols {
			if !sqliteHasColumn(t, store, table, col) {
				t.Errorf("missing column %s.%s", table, col)
			}
		}
	}
}

func sqliteHasColumn(t *testing.T, store *Store, table, column string) bool {
	t.Helper()
	rows, err := store.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		t.Fatalf("table_info %s: %v", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid       int
			name      string
			colType   string
			notNull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			t.Fatalf("scan table_info %s: %v", table, err)
		}
		if name == column {
			return true
		}
	}
	return false
}

// TestMigrationsUpgradeLegacyAITables verifies that a database created by an
// older build (without the assistant columns/tables) is upgraded in place,
// preserving rows, and that re-running the migration is a no-op.
func TestMigrationsUpgradeLegacyAITables(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir, false, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Simulate a legacy database: drop assistant tables and rebuild the old
	// ai_chat_settings / ai_drafts schema without the new columns.
	legacy := []string{
		`DROP TABLE ai_style_profiles`,
		`DROP TABLE ai_knowledge_items`,
		`DROP TABLE ai_test_sessions`,
		`DROP TABLE ai_test_messages`,
		`DROP TABLE ai_usage`,
		`DROP TABLE ai_chat_settings`,
		`CREATE TABLE ai_chat_settings (account_id TEXT NOT NULL, chat_id TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, approval_mode TEXT NOT NULL DEFAULT 'approval', system_prompt TEXT NOT NULL DEFAULT '', response_rules TEXT NOT NULL DEFAULT '', context_notes TEXT NOT NULL DEFAULT '', model_override TEXT NOT NULL DEFAULT '', updated_at INTEGER NOT NULL, PRIMARY KEY (account_id, chat_id))`,
		`INSERT INTO ai_chat_settings(account_id, chat_id, enabled, approval_mode, updated_at) VALUES ('acc1','chat1',1,'auto',123)`,
		`DROP TABLE ai_drafts`,
		`CREATE TABLE ai_drafts (id TEXT PRIMARY KEY, account_id TEXT NOT NULL, chat_id TEXT NOT NULL, chat_title TEXT NOT NULL DEFAULT '', connection_id TEXT NOT NULL DEFAULT '', connection_kind TEXT NOT NULL DEFAULT '', incoming_message_id TEXT NOT NULL DEFAULT '', incoming_text TEXT NOT NULL DEFAULT '', incoming_sender TEXT NOT NULL DEFAULT '', draft_text TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', auto INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'pending', error TEXT NOT NULL DEFAULT '', owner_message_id TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, decided_at INTEGER NOT NULL DEFAULT 0, sent_at INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO ai_drafts(id, account_id, chat_id, incoming_text, draft_text, created_at, updated_at) VALUES ('d1','acc1','chat1','hi','hello',1,1)`,
	}
	for _, stmt := range legacy {
		if _, err := store.DB.Exec(stmt); err != nil {
			t.Fatalf("legacy setup: %v", err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := Open(dir, false, "")
	if err != nil {
		t.Fatalf("reopen after legacy: %v", err)
	}
	defer reopened.Close()
	for _, table := range []string{"ai_style_profiles", "ai_knowledge_items", "ai_test_sessions", "ai_test_messages", "ai_usage", "ai_shared_groups", "ai_shared_chats", "ai_memory_files", "ai_meta", "ai_sites", "ai_site_pages"} {
		var name string
		if err := reopened.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Errorf("legacy upgrade missing table %q: %v", table, err)
		}
	}
	for _, col := range []string{"mode", "triggers_json", "knowledge_scope", "always_store"} {
		if !sqliteHasColumn(t, reopened, "ai_chat_settings", col) {
			t.Errorf("legacy upgrade missing ai_chat_settings.%s", col)
		}
	}
	for _, col := range []string{"decision", "reason", "confidence", "evidence_json", "tokens_in", "tokens_out", "latency_ms", "dry_run", "verify_status", "verify_reason", "verify_checks_json"} {
		if !sqliteHasColumn(t, reopened, "ai_drafts", col) {
			t.Errorf("legacy upgrade missing ai_drafts.%s", col)
		}
	}
	var mode, approval string
	if err := reopened.DB.QueryRow(`SELECT mode, approval_mode FROM ai_chat_settings WHERE chat_id='chat1'`).Scan(&mode, &approval); err != nil {
		t.Fatalf("read migrated chat setting: %v", err)
	}
	if mode != "auto" || approval != "auto" {
		t.Errorf("legacy row defaults: mode=%q approval=%q, want both auto", mode, approval)
	}
	var draftText string
	if err := reopened.DB.QueryRow(`SELECT draft_text FROM ai_drafts WHERE id='d1'`).Scan(&draftText); err != nil {
		t.Fatalf("legacy draft preserved: %v", err)
	}
	if draftText != "hello" {
		t.Errorf("legacy draft text = %q", draftText)
	}
}
