package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// storageVaultRow is the raw database row for a vault.
type storageVaultRow struct {
	ID            string
	Name          string
	QuotaBytes    int64
	RetentionDays int
	Enabled       bool
	CreatedAt     int64
	UpdatedAt     int64
}

func validStorageVaultID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func scanVaultRow(scan func(...any) error) (storageVaultRow, error) {
	var row storageVaultRow
	var enabled, retention int
	if err := scan(&row.ID, &row.Name, &row.QuotaBytes, &retention, &enabled, &row.CreatedAt, &row.UpdatedAt); err != nil {
		return row, err
	}
	if retention < 1 {
		retention = storageDefaultRetentionDay
	}
	row.RetentionDays = retention
	row.Enabled = enabled == 1
	return row, nil
}

func (s *Service) storageVaultRow(ctx context.Context, id string) (storageVaultRow, error) {
	if !validStorageVaultID(id) {
		return storageVaultRow{}, fmt.Errorf("%w: storage vault not found", ErrNotFound)
	}
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, name, quota_bytes, log_retention_days, enabled, created_at, updated_at
		 FROM storage_vaults WHERE id=?`, id)
	out, err := scanVaultRow(row.Scan)
	if err == sql.ErrNoRows {
		return storageVaultRow{}, fmt.Errorf("%w: storage vault not found", ErrNotFound)
	}
	return out, err
}

func (s *Service) clientVaultRows(ctx context.Context, clientID string) ([]storageVaultRow, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT v.id, v.name, v.quota_bytes, v.log_retention_days, v.enabled, v.created_at, v.updated_at
		 FROM storage_vaults v
		 JOIN storage_vault_clients vc ON vc.vault_id=v.id
		 WHERE vc.client_id=?
		 ORDER BY v.name COLLATE NOCASE, v.id`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]storageVaultRow, 0, 2)
	for rows.Next() {
		row, err := scanVaultRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Service) assignedVaultRow(ctx context.Context, vaultID, clientID string) (storageVaultRow, error) {
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT v.id, v.name, v.quota_bytes, v.log_retention_days, v.enabled, v.created_at, v.updated_at
		 FROM storage_vaults v
		 JOIN storage_vault_clients vc ON vc.vault_id=v.id
		 WHERE v.id=? AND vc.client_id=?`, vaultID, clientID)
	out, err := scanVaultRow(row.Scan)
	if err == sql.ErrNoRows {
		return storageVaultRow{}, sql.ErrNoRows
	}
	return out, err
}

func (s *Service) hydrateStorageVault(ctx context.Context, row storageVaultRow, admin bool) (StorageVault, error) {
	v := StorageVault{
		ID:               row.ID,
		Name:             row.Name,
		Folder:           path.Join("storage", row.ID),
		QuotaBytes:       row.QuotaBytes,
		QuotaMB:          row.QuotaBytes / (1 << 20),
		LogRetentionDays: row.RetentionDays,
		Enabled:          row.Enabled,
		ClientIDs:        []string{},
		ClientNames:      []string{},
		CreatedAt:        row.CreatedAt,
		UpdatedAt:        row.UpdatedAt,
	}
	used, err := s.storageVaultUsage(row.ID)
	if err != nil {
		return v, err
	}
	v.UsedBytes = used
	if row.QuotaBytes > used {
		v.AvailableBytes = row.QuotaBytes - used
	}
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(ts),0) FROM storage_access_log WHERE vault_id=?`, row.ID).Scan(&v.LastAccessAt)
	if admin {
		rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT c.id, c.name FROM storage_vault_clients vc
			 JOIN clients c ON c.id=vc.client_id
			 WHERE vc.vault_id=? ORDER BY c.name COLLATE NOCASE, c.id`, row.ID)
		if err != nil {
			return v, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return v, err
			}
			v.ClientIDs = append(v.ClientIDs, id)
			v.ClientNames = append(v.ClientNames, name)
		}
		if err := rows.Err(); err != nil {
			return v, err
		}
	} else {
		// Client-facing responses must not reveal host folders or sibling MCP
		// clients sharing the vault.
		v.Folder = ""
		v.ClientIDs = nil
		v.ClientNames = nil
	}
	return v, nil
}

func (s *Service) resolveStorageClientIDs(ctx context.Context, ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		c, err := s.GetClient(ctx, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w: unknown client %q", ErrInvalidInput, id)
			}
			return nil, err
		}
		if c.IsAdmin {
			return nil, fmt.Errorf("%w: admin client %q is not allowed", ErrInvalidInput, id)
		}
		out = append(out, id)
	}
	return out, nil
}

func validateStorageVaultName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: name required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > 200 {
		return "", fmt.Errorf("%w: name is too long", ErrInvalidInput)
	}
	return name, nil
}

// ListStorageVaults returns all vaults with usage, assignments and last access.
func (s *Service) ListStorageVaults(ctx context.Context, admin Identity) ([]StorageVault, error) {
	if err := requireAdmin(admin); err != nil {
		return nil, err
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, name, quota_bytes, log_retention_days, enabled, created_at, updated_at
		 FROM storage_vaults ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	var list []storageVaultRow
	for rows.Next() {
		row, err := scanVaultRow(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]StorageVault, 0, len(list))
	for _, row := range list {
		v, err := s.hydrateStorageVault(ctx, row, true)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// GetStorageVault returns a single vault for the administrator.
func (s *Service) GetStorageVault(ctx context.Context, admin Identity, id string) (StorageVault, error) {
	if err := requireAdmin(admin); err != nil {
		return StorageVault{}, err
	}
	row, err := s.storageVaultRow(ctx, id)
	if err != nil {
		return StorageVault{}, err
	}
	return s.hydrateStorageVault(ctx, row, true)
}

// CreateStorageVault creates a vault row and its confined directory.
func (s *Service) CreateStorageVault(ctx context.Context, admin Identity, in StorageVaultInput) (StorageVault, error) {
	if err := requireAdmin(admin); err != nil {
		return StorageVault{}, err
	}
	name, err := validateStorageVaultName(in.Name)
	if err != nil {
		return StorageVault{}, err
	}
	quotaMB := storageDefaultQuotaMB
	if in.QuotaMB != nil {
		quotaMB = *in.QuotaMB
	}
	if quotaMB < storageMinQuotaMB || quotaMB > storageMaxQuotaMB {
		return StorageVault{}, fmt.Errorf("%w: quota_mb must be between %d and %d", ErrInvalidInput, storageMinQuotaMB, storageMaxQuotaMB)
	}
	retention := storageDefaultRetentionDay
	if in.LogRetentionDays != nil {
		retention = *in.LogRetentionDays
	}
	if retention < storageMinRetentionDays || retention > storageMaxRetentionDays {
		return StorageVault{}, fmt.Errorf("%w: log_retention_days must be between %d and %d", ErrInvalidInput, storageMinRetentionDays, storageMaxRetentionDays)
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	clientIDs := []string{}
	if in.ClientIDs != nil {
		clientIDs, err = s.resolveStorageClientIDs(ctx, *in.ClientIDs)
		if err != nil {
			return StorageVault{}, err
		}
	}
	quotaBytes := quotaMB << 20

	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	id := ""
	for i := 0; i < 8; i++ {
		cand := "vault-" + randomTokenHex(6)
		var one int
		err := s.Store.DB.QueryRowContext(ctx, `SELECT 1 FROM storage_vaults WHERE id=?`, cand).Scan(&one)
		if err == sql.ErrNoRows {
			id = cand
			break
		}
		if err != nil {
			return StorageVault{}, err
		}
	}
	if id == "" {
		return StorageVault{}, errors.New("cannot allocate storage vault id")
	}
	if _, err := s.vaultRoot(id); err != nil {
		return StorageVault{}, err
	}
	now := time.Now().Unix()
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		s.removeVaultFolderQuietly(id)
		return StorageVault{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO storage_vaults(id, name, quota_bytes, log_retention_days, enabled, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?)`,
		id, name, quotaBytes, retention, enabledInt, now, now); err != nil {
		return StorageVault{}, err
	}
	for _, cid := range clientIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO storage_vault_clients(vault_id, client_id, created_at) VALUES(?,?,?)`,
			id, cid, now); err != nil {
			return StorageVault{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		s.removeVaultFolderQuietly(id)
		return StorageVault{}, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.storage", "create", "ok", 1, 0, "", "vault="+id))
	return s.GetStorageVault(ctx, admin, id)
}

func (s *Service) removeVaultFolderQuietly(id string) {
	root, err := s.vaultRootExisting(id)
	if err != nil || root == "" {
		return
	}
	_ = vaultSafeRemove(root)
}

// UpdateStorageVault partially updates a vault and optionally replaces its
// client assignments.
func (s *Service) UpdateStorageVault(ctx context.Context, admin Identity, id string, in StorageVaultInput) (StorageVault, error) {
	if err := requireAdmin(admin); err != nil {
		return StorageVault{}, err
	}
	row, err := s.storageVaultRow(ctx, id)
	if err != nil {
		return StorageVault{}, err
	}
	name := row.Name
	if strings.TrimSpace(in.Name) != "" {
		name, err = validateStorageVaultName(in.Name)
		if err != nil {
			return StorageVault{}, err
		}
	}
	quotaBytes := row.QuotaBytes
	if in.QuotaMB != nil {
		if *in.QuotaMB < storageMinQuotaMB || *in.QuotaMB > storageMaxQuotaMB {
			return StorageVault{}, fmt.Errorf("%w: quota_mb must be between %d and %d", ErrInvalidInput, storageMinQuotaMB, storageMaxQuotaMB)
		}
		quotaBytes = *in.QuotaMB << 20
	}
	retention := row.RetentionDays
	if in.LogRetentionDays != nil {
		if *in.LogRetentionDays < storageMinRetentionDays || *in.LogRetentionDays > storageMaxRetentionDays {
			return StorageVault{}, fmt.Errorf("%w: log_retention_days must be between %d and %d", ErrInvalidInput, storageMinRetentionDays, storageMaxRetentionDays)
		}
		retention = *in.LogRetentionDays
	}
	enabled := row.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var clientIDs []string
	if in.ClientIDs != nil {
		clientIDs, err = s.resolveStorageClientIDs(ctx, *in.ClientIDs)
		if err != nil {
			return StorageVault{}, err
		}
	}

	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	now := time.Now().Unix()
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return StorageVault{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE storage_vaults SET name=?, quota_bytes=?, log_retention_days=?, enabled=?, updated_at=? WHERE id=?`,
		name, quotaBytes, retention, enabledInt, now, id); err != nil {
		return StorageVault{}, err
	}
	if in.ClientIDs != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM storage_vault_clients WHERE vault_id=?`, id); err != nil {
			return StorageVault{}, err
		}
		for _, cid := range clientIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO storage_vault_clients(vault_id, client_id, created_at) VALUES(?,?,?)`,
				id, cid, now); err != nil {
				return StorageVault{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return StorageVault{}, err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.storage", "update", "ok", 1, 0, "", "vault="+id))
	return s.GetStorageVault(ctx, admin, id)
}

// DeleteStorageVault removes the vault directory and all associated rows.
func (s *Service) DeleteStorageVault(ctx context.Context, admin Identity, id string) error {
	if err := requireAdmin(admin); err != nil {
		return err
	}
	if _, err := s.storageVaultRow(ctx, id); err != nil {
		return err
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	root, err := s.vaultRootExisting(id)
	if err != nil {
		return err
	}
	if root != "" {
		if err := vaultSafeRemove(root); err != nil {
			return errors.New("storage vault folder cannot be removed")
		}
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_access_log WHERE vault_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_vault_clients WHERE vault_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_vaults WHERE id=?`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.Audit.Record(ctx, auditEvent(admin, "", "admin.storage", "delete", "ok", 1, 0, "", "vault="+id))
	return nil
}

// StorageVaultLogs returns recent access attempts for a vault, prunes entries
// beyond the vault retention window and clamps the requested day range.
func (s *Service) StorageVaultLogs(ctx context.Context, admin Identity, id string, days, limit int) ([]StorageVaultLog, int, int, error) {
	if err := requireAdmin(admin); err != nil {
		return nil, 0, 0, err
	}
	row, err := s.storageVaultRow(ctx, id)
	if err != nil {
		return nil, 0, 0, err
	}
	retention := row.RetentionDays
	if retention < storageMinRetentionDays {
		retention = storageDefaultRetentionDay
	}
	effective := retention
	if days > 0 {
		effective = days
		if effective > retention {
			effective = retention
		}
	}
	if effective < 1 {
		effective = 1
	}
	if limit <= 0 {
		limit = storageLogsDefaultLimit
	}
	if limit > storageLogsMaxLimit {
		limit = storageLogsMaxLimit
	}
	now := time.Now().Unix()
	retCutoff := now - int64(retention)*86400
	_, _ = s.Store.DB.ExecContext(ctx,
		`DELETE FROM storage_access_log WHERE vault_id=? AND ts < ?`, id, retCutoff)
	cutoff := now - int64(effective)*86400
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT l.id, l.vault_id, l.client_id, COALESCE(c.name,''), l.ts, l.operation, l.path, l.bytes, l.result, l.error
		 FROM storage_access_log l
		 LEFT JOIN clients c ON c.id=l.client_id
		 WHERE l.vault_id=? AND l.ts >= ?
		 ORDER BY l.ts DESC, l.id DESC
		 LIMIT ?`, id, cutoff, limit)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	logs := make([]StorageVaultLog, 0, limit)
	for rows.Next() {
		var lg StorageVaultLog
		if err := rows.Scan(&lg.ID, &lg.VaultID, &lg.ClientID, &lg.ClientName, &lg.TS,
			&lg.Operation, &lg.Path, &lg.Bytes, &lg.Result, &lg.Error); err != nil {
			return nil, 0, 0, err
		}
		logs = append(logs, lg)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	return logs, effective, retention, nil
}

func truncateStorageLog(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	r := []rune(s)
	if len(r) > max {
		s = string(r[:max])
	}
	return s
}

// logStorageAccess records one client access attempt and prunes log rows
// outside the vault retention window. Logging failures never break operations.
func (s *Service) logStorageAccess(ctx context.Context, vaultID, clientID, op, p string, bytes int64, result, errMsg string, retentionDays int) {
	if retentionDays < storageMinRetentionDays {
		retentionDays = storageDefaultRetentionDay
	}
	now := time.Now().Unix()
	p = truncateStorageLog(p, 512)
	errMsg = truncateStorageLog(errMsg, 512)
	if _, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO storage_access_log(vault_id, client_id, ts, operation, path, bytes, result, error)
		 VALUES(?,?,?,?,?,?,?,?)`,
		vaultID, clientID, now, op, p, bytes, result, errMsg); err != nil {
		return
	}
	cutoff := now - int64(retentionDays)*86400
	_, _ = s.Store.DB.ExecContext(ctx,
		`DELETE FROM storage_access_log WHERE vault_id=? AND ts < ?`, vaultID, cutoff)
}

func (s *Service) logStorageOK(ctx context.Context, row storageVaultRow, clientID, op, p string, bytes int64) {
	s.logStorageAccess(ctx, row.ID, clientID, op, p, bytes, "ok", "", row.RetentionDays)
}

func (s *Service) logStorageErr(ctx context.Context, row storageVaultRow, clientID, op, p string, err error) {
	s.logStorageAccess(ctx, row.ID, clientID, op, p, 0, "error", err.Error(), row.RetentionDays)
}
