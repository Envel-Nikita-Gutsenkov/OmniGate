-- 001_init.sql — Initial schema for OmniGate.
--
-- Reference copy of the schema created by internal/storage/storage.go
-- (`migrate`). The gateway applies these statements automatically on startup
-- inside a transaction; this file mirrors them in human-readable form and is
-- NOT executed by any separate migration runner.
--
-- All timestamps are UNIX seconds (INTEGER). Sensitive text columns are
-- stored as "enc:v1:<base64(nonce|ciphertext)>" when storage.encrypted is
-- true (AES-256-GCM via internal/storage).

CREATE TABLE IF NOT EXISTS schema_version (
    version INTEGER NOT NULL
);

-- Single administrator row (id is constrained to 1).
CREATE TABLE IF NOT EXISTS admin (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    totp_secret_enc TEXT NOT NULL DEFAULT '',
    totp_enabled INTEGER NOT NULL DEFAULT 0,
    recovery_codes_json TEXT NOT NULL DEFAULT '[]',
    created_at INTEGER NOT NULL
);

-- Web/MCP sessions with CSRF tokens and expiry.
CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    csrf TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    revoked INTEGER NOT NULL DEFAULT 0
);

-- Configured messenger accounts (adapter type, encrypted config, status).
CREATE TABLE IF NOT EXISTS accounts (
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
);

-- API/MCP clients (bearer token hashes) and their policy binding.
CREATE TABLE IF NOT EXISTS clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    token_hash TEXT NOT NULL UNIQUE,
    is_admin INTEGER NOT NULL DEFAULT 0,
    policy_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL DEFAULT 0
);

-- Named security policies (JSON-encoded internal/policies.Policy).
CREATE TABLE IF NOT EXISTS policies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    profile TEXT NOT NULL DEFAULT 'custom',
    config_json TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0,
    version INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL
);

-- Cached chat metadata per account (lazy-loaded).
CREATE TABLE IF NOT EXISTS chats (
    account_id TEXT NOT NULL,
    chat_id TEXT NOT NULL,
    data_json TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    last_sync INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (account_id, chat_id)
);

-- Cached messages per account/chat for lazy loading and offline access.
CREATE TABLE IF NOT EXISTS messages (
    account_id TEXT NOT NULL,
    chat_id TEXT NOT NULL,
    message_id TEXT NOT NULL,
    date_col INTEGER NOT NULL DEFAULT 0,
    data_json TEXT NOT NULL,
    fetched_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, chat_id, message_id)
);

CREATE INDEX IF NOT EXISTS idx_messages_lookup
    ON messages(account_id, chat_id, date_col DESC);

-- Human approval requests for sensitive operations.
CREATE TABLE IF NOT EXISTS approvals (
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
);

-- Transactional outbox for reliable, idempotent outbound operations.
CREATE TABLE IF NOT EXISTS outbox (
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
);

-- Asynchronous export jobs and their generated files.
CREATE TABLE IF NOT EXISTS exports (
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
);

-- Rate-limit / flood cooldowns per account and operation.
CREATE TABLE IF NOT EXISTS cooldowns (
    account_id TEXT NOT NULL,
    operation TEXT NOT NULL,
    until INTEGER NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (account_id, operation)
);

-- Per-chat refresh tracking for lazy synchronization.
CREATE TABLE IF NOT EXISTS refresh_state (
    account_id TEXT NOT NULL,
    chat_id TEXT NOT NULL,
    last_refresh INTEGER NOT NULL,
    PRIMARY KEY (account_id, chat_id)
);

-- Audit log of client operations (metadata only, no message bodies).
CREATE TABLE IF NOT EXISTS audit (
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
);

CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit(ts DESC);

-- Key/value application settings.
CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- Key/value relay state (pairing/config metadata).
CREATE TABLE IF NOT EXISTS relay_state (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
