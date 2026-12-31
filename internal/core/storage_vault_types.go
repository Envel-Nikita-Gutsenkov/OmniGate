package core

import (
	"errors"
)

// Storage vault limits. Quotas are configured in MiB and stored as bytes.
const (
	storageDefaultQuotaMB      = int64(10240)
	storageMinQuotaMB          = int64(1)
	storageMaxQuotaMB          = int64(1048576) // 1 TiB
	storageDefaultRetentionDay = 14
	storageMinRetentionDays    = 1
	storageMaxRetentionDays    = 3650
	storageDefaultReadBytes    = int64(256 << 10)
	storageMaxReadBytes        = int64(16 << 20)
	storageMaxEditBytes        = int64(64 << 20)
	storageListDefaultLimit    = 200
	storageListMaxLimit        = 500
	storageSearchDefaultLimit  = 50
	storageSearchMaxLimit      = 100
	storageSearchVisitedCap    = 20000
	storageLogsDefaultLimit    = 200
	storageLogsMaxLimit        = 1000
)

var errVaultWalkStop = errors.New("storage vault walk stopped")

// StorageVault is the administrator-facing view of a sandboxed per-client
// storage directory. Clients receive a sanitized copy without host folders or
// assignment details.
type StorageVault struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Folder           string   `json:"folder,omitempty"`
	QuotaBytes       int64    `json:"quota_bytes"`
	QuotaMB          int64    `json:"quota_mb"`
	UsedBytes        int64    `json:"used_bytes"`
	AvailableBytes   int64    `json:"available_bytes"`
	LogRetentionDays int      `json:"log_retention_days"`
	Enabled          bool     `json:"enabled"`
	ClientIDs        []string `json:"client_ids,omitempty"`
	ClientNames      []string `json:"client_names,omitempty"`
	LastAccessAt     int64    `json:"last_access_at"`
	CreatedAt        int64    `json:"created_at"`
	UpdatedAt        int64    `json:"updated_at"`
}

// StorageVaultInput creates or partially updates a storage vault. Pointer
// fields distinguish "leave unchanged" from explicit values.
type StorageVaultInput struct {
	Name             string    `json:"name,omitempty"`
	QuotaMB          *int64    `json:"quota_mb,omitempty"`
	LogRetentionDays *int      `json:"log_retention_days,omitempty"`
	Enabled          *bool     `json:"enabled,omitempty"`
	ClientIDs        *[]string `json:"client_ids,omitempty"`
}

// StorageVaultLog is one recorded client access attempt.
type StorageVaultLog struct {
	ID         int64  `json:"id"`
	VaultID    string `json:"vault_id"`
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name,omitempty"`
	TS         int64  `json:"ts"`
	Operation  string `json:"operation"`
	Path       string `json:"path,omitempty"`
	Bytes      int64  `json:"bytes"`
	Result     string `json:"result"`
	Error      string `json:"error,omitempty"`
}

type StorageEntry struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedAt int64  `json:"modified_at"`
}

type StorageListResult struct {
	VaultID   string         `json:"vault_id"`
	Path      string         `json:"path"`
	Entries   []StorageEntry `json:"entries"`
	Count     int            `json:"count"`
	Truncated bool           `json:"truncated"`
	Recursive bool           `json:"recursive"`
}

type StorageStatResult struct {
	VaultID    string `json:"vault_id"`
	Path       string `json:"path"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedAt int64  `json:"modified_at"`
	IsDir      bool   `json:"is_dir"`
}

type StorageReadResult struct {
	VaultID       string `json:"vault_id"`
	Path          string `json:"path"`
	SizeBytes     int64  `json:"size_bytes"`
	Offset        int64  `json:"offset"`
	BytesRead     int64  `json:"bytes_read"`
	NextOffset    int64  `json:"next_offset"`
	Truncated     bool   `json:"truncated"`
	Encoding      string `json:"encoding"`
	Content       string `json:"content"`
	ContentBase64 string `json:"content_base64,omitempty"`
	ModifiedAt    int64  `json:"modified_at"`
}

type StorageWriteResult struct {
	VaultID      string `json:"vault_id"`
	Path         string `json:"path"`
	Mode         string `json:"mode"`
	BytesWritten int64  `json:"bytes_written"`
	SizeBytes    int64  `json:"size_bytes"`
	Created      bool   `json:"created"`
	UsedBytes    int64  `json:"used_bytes"`
	QuotaBytes   int64  `json:"quota_bytes"`
}

type StorageEditResult struct {
	VaultID      string `json:"vault_id"`
	Path         string `json:"path"`
	Replacements int    `json:"replacements"`
	SizeBytes    int64  `json:"size_bytes"`
	UsedBytes    int64  `json:"used_bytes"`
	QuotaBytes   int64  `json:"quota_bytes"`
}

type StorageMoveResult struct {
	VaultID   string `json:"vault_id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Type      string `json:"type"`
	SizeBytes int64  `json:"size_bytes"`
}

type StorageDeleteResult struct {
	VaultID    string `json:"vault_id"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	Recursive  bool   `json:"recursive"`
	FreedBytes int64  `json:"freed_bytes"`
	UsedBytes  int64  `json:"used_bytes"`
}

type StorageMkdirResult struct {
	VaultID string `json:"vault_id"`
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

type StorageSearchResult struct {
	VaultID   string         `json:"vault_id"`
	Query     string         `json:"query"`
	Path      string         `json:"path"`
	Entries   []StorageEntry `json:"entries"`
	Count     int            `json:"count"`
	Truncated bool           `json:"truncated"`
	Visited   int            `json:"visited"`
}

type StorageInfoResult struct {
	VaultID          string `json:"vault_id"`
	Name             string `json:"name"`
	UsedBytes        int64  `json:"used_bytes"`
	QuotaBytes       int64  `json:"quota_bytes"`
	AvailableBytes   int64  `json:"available_bytes"`
	LogRetentionDays int    `json:"log_retention_days"`
	LastAccessAt     int64  `json:"last_access_at"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}
