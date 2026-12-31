// Package storage provides encrypted local SQLite storage and migrations.
package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

type Store struct {
	DB      *sql.DB
	Key     []byte // nil when encryption disabled
	DataDir string
}

// Open opens or creates the SQLite database in dataDir.
func Open(dataDir string, encrypted bool, keyFile string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	// Tighten an existing directory too: dataDir holds the database and keys.
	if err := os.Chmod(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("chmod data dir: %w", err)
	}
	s := &Store{DataDir: dataDir}
	if encrypted {
		key, err := loadOrCreateKey(dataDir, keyFile)
		if err != nil {
			return nil, err
		}
		s.Key = key
	}
	dbPath := filepath.Join(dataDir, "gateway.db")
	dsn := "file:" + dbPath + "?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on&_synchronous=NORMAL"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	// Single process, single writer keeps memory and locking predictable.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	s.DB = db
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	// SQLite creates the database (and WAL/SHM sidecars) with the process
	// umask, which is commonly 0644. Restrict sensitive state to the owner.
	for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Chmod(path, 0o600); err != nil && !os.IsNotExist(err) {
			db.Close()
			return nil, fmt.Errorf("chmod %s: %w", filepath.Base(path), err)
		}
	}
	return s, nil
}

func loadOrCreateKey(dataDir, keyFile string) ([]byte, error) {
	path := keyFile
	if path == "" {
		path = filepath.Join(dataDir, "keys", "master.key")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(path); err == nil {
		key, decErr := decodeKey(data)
		if decErr != nil {
			return nil, fmt.Errorf("invalid master key: %w", decErr)
		}
		return key, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func decodeKey(data []byte) ([]byte, error) {
	trimmed := string(data)
	for len(trimmed) > 0 && (trimmed[len(trimmed)-1] == '\n' || trimmed[len(trimmed)-1] == '\r' || trimmed[len(trimmed)-1] == ' ') {
		trimmed = trimmed[:len(trimmed)-1]
	}
	if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("expected 32-byte hex or base64 key")
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS admin (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			username TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			totp_secret_enc TEXT NOT NULL DEFAULT '',
			totp_enabled INTEGER NOT NULL DEFAULT 0,
			recovery_codes_json TEXT NOT NULL DEFAULT '[]',
			created_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			csrf TEXT NOT NULL,
			username TEXT NOT NULL DEFAULT '',
			expires_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			revoked INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS accounts (
			id TEXT PRIMARY KEY,
			messenger TEXT NOT NULL,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			locked INTEGER NOT NULL DEFAULT 0,
			config_enc TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'disconnected',
			auth_state TEXT NOT NULL DEFAULT 'unauthenticated',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS clients (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			token_hash TEXT NOT NULL UNIQUE,
			is_admin INTEGER NOT NULL DEFAULT 0,
			policy_json TEXT NOT NULL DEFAULT '{}',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS policies (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			profile TEXT NOT NULL DEFAULT 'custom',
			config_json TEXT NOT NULL,
			is_default INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS chats (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			data_json TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			last_sync INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, chat_id)
		)`,
		`CREATE TABLE IF NOT EXISTS messages (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			message_id TEXT NOT NULL,
			date_col INTEGER NOT NULL DEFAULT 0,
			data_json TEXT NOT NULL,
			fetched_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id, message_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_lookup ON messages(account_id, chat_id, date_col DESC)`,
		`CREATE TABLE IF NOT EXISTS approvals (
			id TEXT PRIMARY KEY,
			client_id TEXT NOT NULL,
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			operation TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			payload_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			expires_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			decided_at INTEGER NOT NULL DEFAULT 0,
			decided_by TEXT NOT NULL DEFAULT '',
			used_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS outbox (
			id TEXT PRIMARY KEY,
			client_id TEXT NOT NULL,
			idempotency_key TEXT NOT NULL,
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			operation TEXT NOT NULL,
			payload_json TEXT NOT NULL,
			payload_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			approval_id TEXT NOT NULL DEFAULT '',
			result_json TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			attempts INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE (client_id, idempotency_key)
		)`,
		`CREATE TABLE IF NOT EXISTS exports (
			id TEXT PRIMARY KEY,
			client_id TEXT NOT NULL,
			account_id TEXT NOT NULL,
			filter_json TEXT NOT NULL,
			format TEXT NOT NULL,
			include_media INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL,
			total INTEGER NOT NULL DEFAULT 0,
			done INTEGER NOT NULL DEFAULT 0,
			approval_id TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL DEFAULT '',
			size_bytes INTEGER NOT NULL DEFAULT 0,
			error TEXT NOT NULL DEFAULT '',
			canceled INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS cooldowns (
			account_id TEXT NOT NULL,
			operation TEXT NOT NULL,
			until INTEGER NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (account_id, operation)
		)`,
		`CREATE TABLE IF NOT EXISTS refresh_state (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			last_refresh INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id)
		)`,
		`CREATE TABLE IF NOT EXISTS audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			client_id TEXT NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			operation TEXT NOT NULL,
			policy_decision TEXT NOT NULL DEFAULT '',
			result TEXT NOT NULL DEFAULT '',
			records INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_category TEXT NOT NULL DEFAULT '',
			correlation_id TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit(ts DESC)`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS relay_state (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS oauth_clients (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			redirect_uris_json TEXT NOT NULL,
			client_secret_hash TEXT NOT NULL DEFAULT '',
			public INTEGER NOT NULL DEFAULT 1,
			registration TEXT NOT NULL DEFAULT 'manual',
			disabled INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			last_used_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS oauth_codes (
			code_hash TEXT PRIMARY KEY,
			client_id TEXT NOT NULL,
			redirect_uri TEXT NOT NULL,
			scope TEXT NOT NULL,
			resource TEXT NOT NULL DEFAULT '',
			code_challenge TEXT NOT NULL,
			code_challenge_method TEXT NOT NULL,
			bound_client_id TEXT NOT NULL,
			username TEXT NOT NULL DEFAULT '',
			expires_at INTEGER NOT NULL,
			used INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS oauth_tokens (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			family_id TEXT NOT NULL,
			client_id TEXT NOT NULL,
			bound_client_id TEXT NOT NULL,
			scope TEXT NOT NULL,
			resource TEXT NOT NULL DEFAULT '',
			expires_at INTEGER NOT NULL,
			revoked INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			last_used_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_oauth_tokens_family ON oauth_tokens(family_id)`,
		`CREATE TABLE IF NOT EXISTS oauth_consents (
			client_id TEXT NOT NULL,
			subject TEXT NOT NULL,
			bound_client_id TEXT NOT NULL,
			resource TEXT NOT NULL,
			scope TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (client_id, subject, resource)
		)`,
		`CREATE TABLE IF NOT EXISTS secretary_connections (
			account_id TEXT NOT NULL,
			connection_id TEXT NOT NULL,
			kind TEXT NOT NULL DEFAULT 'business',
			owner_user_id INTEGER NOT NULL DEFAULT 0,
			user_chat_id INTEGER NOT NULL DEFAULT 0,
			username TEXT NOT NULL DEFAULT '',
			first_name TEXT NOT NULL DEFAULT '',
			last_name TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			can_reply INTEGER NOT NULL DEFAULT 0,
			is_enabled INTEGER NOT NULL DEFAULT 0,
			approval_status TEXT NOT NULL DEFAULT 'pending',
			connected_at INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, connection_id)
		)`,
		`CREATE TABLE IF NOT EXISTS secretary_state (
			account_id TEXT PRIMARY KEY,
			update_offset INTEGER NOT NULL DEFAULT 0,
			last_poll_at INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			poll_errors INTEGER NOT NULL DEFAULT 0,
			dropped INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS secretary_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			account_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			day TEXT NOT NULL,
			kind TEXT NOT NULL,
			connection_id TEXT NOT NULL DEFAULT '',
			owner_user_id INTEGER NOT NULL DEFAULT 0,
			chat_id TEXT NOT NULL DEFAULT '',
			message_id TEXT NOT NULL DEFAULT '',
			message_ids_json TEXT NOT NULL DEFAULT '[]',
			text_preview TEXT NOT NULL DEFAULT '',
			details_json TEXT NOT NULL DEFAULT '',
			dropped INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_secretary_events_account_ts ON secretary_events(account_id, ts DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_secretary_events_ts ON secretary_events(ts)`,
		`CREATE TABLE IF NOT EXISTS secretary_daily_stats (
			account_id TEXT NOT NULL,
			day TEXT NOT NULL,
			updates INTEGER NOT NULL DEFAULT 0,
			messages INTEGER NOT NULL DEFAULT 0,
			outgoing INTEGER NOT NULL DEFAULT 0,
			edits INTEGER NOT NULL DEFAULT 0,
			deletes INTEGER NOT NULL DEFAULT 0,
			dropped INTEGER NOT NULL DEFAULT 0,
			connections INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, day)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_secretary_daily_day ON secretary_daily_stats(day)`,
		`CREATE TABLE IF NOT EXISTS ai_chat_settings (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			approval_mode TEXT NOT NULL DEFAULT 'approval',
			system_prompt TEXT NOT NULL DEFAULT '',
			response_rules TEXT NOT NULL DEFAULT '',
			context_notes TEXT NOT NULL DEFAULT '',
			model_override TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id)
		)`,
		`CREATE TABLE IF NOT EXISTS ai_drafts (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			chat_title TEXT NOT NULL DEFAULT '',
			connection_id TEXT NOT NULL DEFAULT '',
			connection_kind TEXT NOT NULL DEFAULT '',
			incoming_message_id TEXT NOT NULL DEFAULT '',
			incoming_text TEXT NOT NULL DEFAULT '',
			incoming_sender TEXT NOT NULL DEFAULT '',
			draft_text TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			auto INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'pending',
			error TEXT NOT NULL DEFAULT '',
			owner_message_id TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			decided_at INTEGER NOT NULL DEFAULT 0,
			sent_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_drafts_status ON ai_drafts(status, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_drafts_account ON ai_drafts(account_id, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS ai_memories (
			id TEXT PRIMARY KEY,
			scope TEXT NOT NULL DEFAULT 'global',
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'rule',
			content TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT 'owner',
			active INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_memories_scope ON ai_memories(account_id, chat_id, active)`,
		`CREATE TABLE IF NOT EXISTS ai_repos (
			id TEXT PRIMARY KEY,
			repo TEXT NOT NULL UNIQUE,
			branch TEXT NOT NULL DEFAULT '',
			token_enc TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			docs_count INTEGER NOT NULL DEFAULT 0,
			last_sync_at INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ai_knowledge (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_id TEXT NOT NULL,
			repo TEXT NOT NULL DEFAULT '',
			branch TEXT NOT NULL DEFAULT '',
			path TEXT NOT NULL DEFAULT '',
			url TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_knowledge_repo ON ai_knowledge(repo_id)`,
		`CREATE TABLE IF NOT EXISTS ai_sites (
			id TEXT PRIMARY KEY,
			url TEXT NOT NULL UNIQUE,
			enabled INTEGER NOT NULL DEFAULT 1,
			pages_count INTEGER NOT NULL DEFAULT 0,
			images_count INTEGER NOT NULL DEFAULT 0,
			last_sync_at INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ai_site_pages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			site_id TEXT NOT NULL,
			url TEXT NOT NULL,
			path TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			images_json TEXT NOT NULL DEFAULT '[]',
			links_json TEXT NOT NULL DEFAULT '[]',
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_site_pages_site ON ai_site_pages(site_id)`,
		`CREATE TABLE IF NOT EXISTS ai_daily_stats (
			account_id TEXT NOT NULL DEFAULT '',
			day TEXT NOT NULL,
			requests INTEGER NOT NULL DEFAULT 0,
			drafts INTEGER NOT NULL DEFAULT 0,
			approved INTEGER NOT NULL DEFAULT 0,
			rejected INTEGER NOT NULL DEFAULT 0,
			sent INTEGER NOT NULL DEFAULT 0,
			autosent INTEGER NOT NULL DEFAULT 0,
			errors INTEGER NOT NULL DEFAULT 0,
			feedbacks INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (account_id, day)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_daily_day ON ai_daily_stats(day)`,
		`CREATE TABLE IF NOT EXISTS ai_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_events_ts ON ai_events(ts DESC)`,
		`CREATE TABLE IF NOT EXISTS ai_style_profiles (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			scope TEXT NOT NULL DEFAULT 'global',
			summary TEXT NOT NULL DEFAULT '',
			rules_json TEXT NOT NULL DEFAULT '[]',
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id, scope)
		)`,
		`CREATE TABLE IF NOT EXISTS ai_knowledge_items (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'fact',
			title TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT 'owner',
			content_hash TEXT NOT NULL DEFAULT '',
			tokens INTEGER NOT NULL DEFAULT 0,
			active INTEGER NOT NULL DEFAULT 1,
			valid_at INTEGER NOT NULL DEFAULT 0,
			learned_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_knowledge_items_scope ON ai_knowledge_items(account_id, chat_id, active)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_knowledge_items_hash ON ai_knowledge_items(account_id, content_hash)`,
		`CREATE TABLE IF NOT EXISTS ai_test_sessions (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			mode_snapshot TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_test_sessions_account ON ai_test_sessions(account_id, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS ai_test_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL DEFAULT 'client',
			text TEXT NOT NULL DEFAULT '',
			decision_json TEXT NOT NULL DEFAULT '{}',
			latency_ms INTEGER NOT NULL DEFAULT 0,
			tokens_in INTEGER NOT NULL DEFAULT 0,
			tokens_out INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_test_messages_session ON ai_test_messages(session_id, id)`,
		`CREATE TABLE IF NOT EXISTS ai_test_images (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			message_id INTEGER NOT NULL DEFAULT 0,
			idx INTEGER NOT NULL DEFAULT 0,
			name TEXT NOT NULL DEFAULT '',
			mime TEXT NOT NULL DEFAULT '',
			data BLOB NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_test_images_session ON ai_test_images(session_id, id)`,
		`CREATE TABLE IF NOT EXISTS ai_usage (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT '',
			provider TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			tokens_in INTEGER NOT NULL DEFAULT 0,
			tokens_out INTEGER NOT NULL DEFAULT 0,
			cached_tokens INTEGER NOT NULL DEFAULT 0,
			latency_ms INTEGER NOT NULL DEFAULT 0,
			detail TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_usage_ts ON ai_usage(ts DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_usage_chat ON ai_usage(account_id, chat_id, ts DESC)`,
		`CREATE TABLE IF NOT EXISTS ai_shared_groups (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ai_shared_chats (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			group_id TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_shared_chats_group ON ai_shared_chats(group_id)`,
		`CREATE TABLE IF NOT EXISTS ai_memory_files (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			scope TEXT NOT NULL DEFAULT 'global',
			account_id TEXT NOT NULL DEFAULT '',
			chat_id TEXT NOT NULL DEFAULT '',
			group_id TEXT NOT NULL DEFAULT '',
			active INTEGER NOT NULL DEFAULT 1,
			source TEXT NOT NULL DEFAULT 'owner',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_memory_files_scope ON ai_memory_files(scope, account_id, chat_id, group_id, active)`,
		`CREATE TABLE IF NOT EXISTS ai_owner_learned (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			message_id TEXT NOT NULL,
			learned_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id, message_id)
		)`,
		`CREATE TABLE IF NOT EXISTS ai_owner_ids (
			account_id TEXT NOT NULL,
			chat_id TEXT NOT NULL DEFAULT '',
			user_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			PRIMARY KEY (account_id, chat_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS ai_meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS storage_vaults (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			quota_bytes INTEGER NOT NULL,
			log_retention_days INTEGER NOT NULL DEFAULT 14,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS storage_vault_clients (
			vault_id TEXT NOT NULL,
			client_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			PRIMARY KEY (vault_id, client_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_storage_vault_clients_client ON storage_vault_clients(client_id)`,
		`CREATE TABLE IF NOT EXISTS storage_access_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			vault_id TEXT NOT NULL,
			client_id TEXT NOT NULL,
			ts INTEGER NOT NULL,
			operation TEXT NOT NULL,
			path TEXT NOT NULL DEFAULT '',
			bytes INTEGER NOT NULL DEFAULT 0,
			result TEXT NOT NULL DEFAULT 'ok',
			error TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_storage_access_log_vault ON storage_access_log(vault_id, ts DESC)`,
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// Idempotent column additions for databases created by older builds.
	if added, err := ensureSQLiteColumn(tx, "ai_chat_settings", "mode", "TEXT NOT NULL DEFAULT 'approval'"); err != nil {
		return err
	} else if added {
		// Seed mode from the legacy approval_mode so both stay in sync.
		if _, err := tx.Exec(`UPDATE ai_chat_settings SET mode = CASE WHEN approval_mode = 'auto' THEN 'auto' ELSE 'approval' END`); err != nil {
			return fmt.Errorf("migrate: backfill ai_chat_settings.mode: %w", err)
		}
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "triggers_json", "TEXT NOT NULL DEFAULT '{}'"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "knowledge_scope", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "always_store", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "tags_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "sentry_enabled", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_chat_settings", "fortenlog_enabled", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	groupColumns := []struct{ name, ddl string }{
		{"system_prompt", "TEXT NOT NULL DEFAULT ''"},
		{"response_rules", "TEXT NOT NULL DEFAULT ''"},
		{"context_notes", "TEXT NOT NULL DEFAULT ''"},
		{"knowledge_scope", "TEXT NOT NULL DEFAULT ''"},
		{"sentry_enabled", "INTEGER NOT NULL DEFAULT 1"},
		{"fortenlog_enabled", "INTEGER NOT NULL DEFAULT 1"},
		{"tags_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"auto_link", "INTEGER NOT NULL DEFAULT 0"},
		{"auto_created", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, col := range groupColumns {
		if _, err := ensureSQLiteColumn(tx, "ai_shared_groups", col.name, col.ddl); err != nil {
			return err
		}
	}
	if _, err := ensureSQLiteColumn(tx, "ai_shared_groups", "description", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_sites", "group_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_repos", "group_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_test_sessions", "project_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_test_messages", "sender", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_shared_chats", "source", "TEXT NOT NULL DEFAULT 'manual'"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_knowledge_items", "content_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_ai_knowledge_items_hash ON ai_knowledge_items(account_id, content_hash)`); err != nil {
		return fmt.Errorf("migrate: idx_ai_knowledge_items_hash: %w", err)
	}
	// Provider attribution lets the dashboard match a service's errors and
	// token totals to the provider that produced them, not just the model id.
	if _, err := ensureSQLiteColumn(tx, "ai_usage", "provider", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_ai_usage_provider_model ON ai_usage(provider, model, ts DESC)`); err != nil {
		return fmt.Errorf("migrate: idx_ai_usage_provider_model: %w", err)
	}
	if _, err := ensureSQLiteColumn(tx, "ai_knowledge", "branch", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if _, err := ensureSQLiteColumn(tx, "ai_knowledge", "url", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	draftColumns := []struct{ name, ddl string }{
		{"decision", "TEXT NOT NULL DEFAULT ''"},
		{"reason", "TEXT NOT NULL DEFAULT ''"},
		{"confidence", "REAL NOT NULL DEFAULT 0"},
		{"evidence_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"tokens_in", "INTEGER NOT NULL DEFAULT 0"},
		{"tokens_out", "INTEGER NOT NULL DEFAULT 0"},
		{"latency_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"dry_run", "INTEGER NOT NULL DEFAULT 0"},
		{"verify_status", "TEXT NOT NULL DEFAULT ''"},
		{"verify_reason", "TEXT NOT NULL DEFAULT ''"},
		{"verify_checks_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"vision_note", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range draftColumns {
		if _, err := ensureSQLiteColumn(tx, "ai_drafts", col.name, col.ddl); err != nil {
			return err
		}
	}
	// One-time adoption of sources created before projects existed: when there
	// is exactly one manual project, attach legacy unassigned sites/repos to it
	// so they remain visible inside that project. Fresh installs and multi-project
	// databases are unaffected.
	var legacyProjectFlag string
	_ = tx.QueryRow(`SELECT value FROM ai_meta WHERE key='ai_project_legacy_sources'`).Scan(&legacyProjectFlag)
	if legacyProjectFlag == "" {
		var groupCount int
		var onlyGroup string
		_ = tx.QueryRow(`SELECT COUNT(*) FROM ai_shared_groups WHERE auto_created=0`).Scan(&groupCount)
		if groupCount == 1 {
			_ = tx.QueryRow(`SELECT id FROM ai_shared_groups WHERE auto_created=0 LIMIT 1`).Scan(&onlyGroup)
		}
		if onlyGroup != "" {
			if _, err := tx.Exec(`UPDATE ai_sites SET group_id=? WHERE group_id=''`, onlyGroup); err != nil {
				return fmt.Errorf("migrate: adopt legacy ai_sites: %w", err)
			}
			if _, err := tx.Exec(`UPDATE ai_repos SET group_id=? WHERE group_id=''`, onlyGroup); err != nil {
				return fmt.Errorf("migrate: adopt legacy ai_repos: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO ai_meta(key, value) VALUES('ai_project_legacy_sources', '1') ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
			return fmt.Errorf("migrate: mark legacy sources: %w", err)
		}
	}
	var version int
	_ = tx.QueryRow(`SELECT version FROM schema_version LIMIT 1`).Scan(&version)
	if version == 0 {
		if _, err := tx.Exec(`INSERT INTO schema_version(version) VALUES (1)`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ensureSQLiteColumn adds a column to an existing table when it is missing and
// reports whether it was added. It relies on PRAGMA table_info so repeated
// migrations stay idempotent.
func ensureSQLiteColumn(tx *sql.Tx, table, column, ddl string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, fmt.Errorf("migrate: inspect %s: %w", table, err)
	}
	exists := false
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
			rows.Close()
			return false, fmt.Errorf("migrate: scan %s: %w", table, err)
		}
		if name == column {
			exists = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	if exists {
		return false, nil
	}
	if _, err := tx.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + ddl); err != nil {
		return false, fmt.Errorf("migrate: add %s.%s: %w", table, column, err)
	}
	return true, nil
}

func (s *Store) gcm() (cipher.AEAD, error) {
	if len(s.Key) == 0 {
		return nil, errors.New("encryption disabled")
	}
	block, err := aes.NewCipher(s.Key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt seals plaintext as "enc:v1:<base64(nonce|ciphertext)>".
func (s *Store) Encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if len(s.Key) == 0 {
		return plain, nil
	}
	aead, err := s.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := aead.Seal(nonce, nonce, []byte(plain), nil)
	return "enc:v1:" + base64.StdEncoding.EncodeToString(ct), nil
}

func (s *Store) Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	const prefix = "enc:v1:"
	if len(value) < len(prefix) || value[:len(prefix)] != prefix {
		return value, nil
	}
	if len(s.Key) == 0 {
		return "", errors.New("encrypted value but no key loaded")
	}
	raw, err := base64.StdEncoding.DecodeString(value[len(prefix):])
	if err != nil {
		return "", err
	}
	aead, err := s.gcm()
	if err != nil {
		return "", err
	}
	if len(raw) < aead.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("decryption failed")
	}
	return string(plain), nil
}

func (s *Store) Close() error {
	if s.DB == nil {
		return nil
	}
	return s.DB.Close()
}

func NowUnix() int64 { return time.Now().Unix() }
