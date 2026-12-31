package core

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func vaultCleanRel(raw string, needFile bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." {
		if needFile {
			return "", fmt.Errorf("%w: a file path is required", ErrInvalidInput)
		}
		return ".", nil
	}
	if len(raw) > 1024 {
		return "", fmt.Errorf("%w: path too long", ErrInvalidInput)
	}
	if strings.ContainsRune(raw, 0) || strings.Contains(raw, "\\") {
		return "", fmt.Errorf("%w: invalid path", ErrInvalidInput)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: absolute paths are not allowed", ErrInvalidInput)
	}
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" {
		if needFile {
			return "", fmt.Errorf("%w: a file path is required", ErrInvalidInput)
		}
		return ".", nil
	}
	for _, comp := range strings.Split(raw, "/") {
		if comp == "" || comp == "." || comp == ".." {
			return "", fmt.Errorf("%w: path traversal is not allowed", ErrInvalidInput)
		}
		if strings.HasPrefix(comp, ".") {
			return "", fmt.Errorf("%w: hidden files and directories are not accessible", ErrInvalidInput)
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: invalid path", ErrInvalidInput)
	}
	if needFile && cleaned == "." {
		return "", fmt.Errorf("%w: a file path is required", ErrInvalidInput)
	}
	return cleaned, nil
}

func vaultJoinRel(rel, name string) string {
	if rel == "" || rel == "." {
		return name
	}
	return rel + "/" + name
}

func vaultInside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// storageBaseDir returns the canonical directory that contains all vaults and
// creates it when missing.
func (s *Service) storageBaseDir() (string, error) {
	if s.Store == nil || strings.TrimSpace(s.Store.DataDir) == "" {
		return "", errors.New("storage directory is unavailable")
	}
	abs, err := filepath.Abs(s.Store.DataDir)
	if err != nil {
		return "", errors.New("storage directory is unavailable")
	}
	base := filepath.Join(abs, "storage")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", errors.New("storage directory is unavailable")
	}
	info, err := os.Lstat(base)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("storage directory is unavailable")
	}
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", errors.New("storage directory is unavailable")
	}
	ri, err := os.Stat(real)
	if err != nil || !ri.IsDir() {
		return "", errors.New("storage directory is unavailable")
	}
	return real, nil
}

// vaultRoot returns the canonical vault directory, creating it when missing.
// Symlinks or non-directories at the vault path are rejected.
func (s *Service) vaultRoot(id string) (string, error) {
	if !validStorageVaultID(id) {
		return "", fmt.Errorf("%w: invalid storage vault id", ErrInvalidInput)
	}
	base, err := s.storageBaseDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, id)
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", errors.New("storage vault folder is unavailable")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", errors.New("storage vault folder is unavailable")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("storage vault folder cannot be used")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errors.New("storage vault folder is unavailable")
	}
	if !vaultInside(base, real) {
		return "", errors.New("storage vault folder cannot be used")
	}
	return real, nil
}

// vaultRootExisting returns the canonical vault directory or "" when it does
// not exist. Symlinks and non-directories are rejected.
func (s *Service) vaultRootExisting(id string) (string, error) {
	if !validStorageVaultID(id) {
		return "", fmt.Errorf("%w: invalid storage vault id", ErrInvalidInput)
	}
	base, err := s.storageBaseDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, id)
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("storage vault folder is unavailable")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", errors.New("storage vault folder cannot be used")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errors.New("storage vault folder is unavailable")
	}
	if !vaultInside(base, real) {
		return "", errors.New("storage vault folder cannot be used")
	}
	return real, nil
}

func vaultTotalUsed(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func (s *Service) storageVaultUsage(id string) (int64, error) {
	root, err := s.vaultRootExisting(id)
	if err != nil {
		return 0, err
	}
	if root == "" {
		return 0, nil
	}
	return vaultTotalUsed(root)
}

// vaultSafeRemove deletes p recursively without ever following symlinks.
func vaultSafeRemove(p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return os.Remove(p)
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		child := filepath.Join(p, e.Name())
		ci, lerr := os.Lstat(child)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				continue
			}
			return lerr
		}
		if ci.Mode()&os.ModeSymlink != 0 || !ci.IsDir() {
			if rerr := os.Remove(child); rerr != nil && !os.IsNotExist(rerr) {
				return rerr
			}
			continue
		}
		if err := vaultSafeRemove(child); err != nil {
			return err
		}
	}
	return os.Remove(p)
}

// vaultResolveExisting walks rel component by component with Lstat, rejects
// symlinks and traversal, and returns the absolute path, cleaned relative path
// and final FileInfo.
func vaultResolveExisting(root, relRaw string, allowRoot bool) (string, string, os.FileInfo, error) {
	rel, err := vaultCleanRel(relRaw, false)
	if err != nil {
		return "", "", nil, err
	}
	if rel == "." {
		if !allowRoot {
			return "", "", nil, fmt.Errorf("%w: a path is required", ErrInvalidInput)
		}
		info, err := os.Lstat(root)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", "", nil, errors.New("storage vault folder is unavailable")
		}
		return root, ".", info, nil
	}
	cur := root
	parts := strings.Split(rel, "/")
	var info os.FileInfo
	for i, comp := range parts {
		cur = filepath.Join(cur, comp)
		if !vaultInside(root, cur) {
			return "", "", nil, fmt.Errorf("%w: invalid path", ErrInvalidInput)
		}
		fi, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return "", "", nil, fmt.Errorf("%w: path not found", ErrNotFound)
			}
			return "", "", nil, errors.New("cannot access path")
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", "", nil, fmt.Errorf("%w: refusing to use a symlinked path", ErrInvalidInput)
		}
		if i < len(parts)-1 && !fi.IsDir() {
			return "", "", nil, fmt.Errorf("%w: path component is not a directory", ErrInvalidInput)
		}
		info = fi
	}
	return cur, rel, info, nil
}

// vaultEnsureDir creates missing directory components under root. Existing
// components must be real directories; symlinks are rejected.
func vaultEnsureDir(root, relSlash string) (string, error) {
	cur := root
	if relSlash == "." || relSlash == "" {
		return root, nil
	}
	for _, comp := range strings.Split(relSlash, "/") {
		cur = filepath.Join(cur, comp)
		if !vaultInside(root, cur) {
			return "", fmt.Errorf("%w: invalid path", ErrInvalidInput)
		}
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("%w: refusing to traverse a symlink", ErrInvalidInput)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("%w: path component is not a directory", ErrInvalidInput)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return "", errors.New("cannot access path")
		}
		if err := os.Mkdir(cur, 0o750); err != nil {
			if os.IsExist(err) {
				ci, lerr := os.Lstat(cur)
				if lerr != nil || ci.Mode()&os.ModeSymlink != 0 || !ci.IsDir() {
					return "", fmt.Errorf("%w: path component is not a directory", ErrInvalidInput)
				}
				continue
			}
			return "", errors.New("cannot create directory")
		}
	}
	return cur, nil
}

func vaultAtomicWrite(parent, target string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(parent, ".vault-tmp-*")
	if err != nil {
		return errors.New("cannot write file")
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return errors.New("cannot write file")
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return errors.New("cannot write file")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return errors.New("cannot write file")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("cannot write file")
	}
	if err := os.Rename(tmpName, target); err != nil {
		return errors.New("cannot write file")
	}
	cleanup = false
	return nil
}

func (s *Service) clientStorageIdentity(ctx context.Context, id Identity) (Client, error) {
	if id.IsAdmin {
		return Client{}, fmt.Errorf("%w: storage vaults are available to MCP clients only", ErrInvalidInput)
	}
	cid := strings.TrimSpace(id.ID)
	if cid == "" || cid == "admin" {
		return Client{}, fmt.Errorf("%w: invalid client identity", ErrInvalidInput)
	}
	c, err := s.GetClient(ctx, cid)
	if err != nil {
		return Client{}, err
	}
	if c.IsAdmin {
		return Client{}, errors.New("administrator clients cannot use storage vaults")
	}
	if !c.Enabled {
		return Client{}, errors.New("client is disabled")
	}
	return c, nil
}

func (s *Service) resolveClientVault(ctx context.Context, clientID, vaultID string) (storageVaultRow, error) {
	vaultID = strings.TrimSpace(vaultID)
	if vaultID != "" {
		if !validStorageVaultID(vaultID) {
			return storageVaultRow{}, fmt.Errorf("%w: invalid storage vault id", ErrInvalidInput)
		}
		row, err := s.assignedVaultRow(ctx, vaultID, clientID)
		if err == sql.ErrNoRows {
			return storageVaultRow{}, fmt.Errorf("%w: storage vault not found or not assigned to this client", ErrNotFound)
		}
		if err != nil {
			return storageVaultRow{}, err
		}
		if !row.Enabled {
			return row, errors.New("storage vault is disabled")
		}
		return row, nil
	}
	rows, err := s.clientVaultRows(ctx, clientID)
	if err != nil {
		return storageVaultRow{}, err
	}
	if len(rows) == 0 {
		return storageVaultRow{}, fmt.Errorf("%w: no storage vault assigned to this client", ErrNotFound)
	}
	if len(rows) > 1 {
		return storageVaultRow{}, fmt.Errorf("%w: multiple storage vaults are assigned; specify vault_id", ErrInvalidInput)
	}
	row := rows[0]
	if !row.Enabled {
		return row, errors.New("storage vault is disabled")
	}
	return row, nil
}

// openClientVault authenticates the client, resolves the vault (explicitly or
// implicitly when only one is assigned), opens its confined directory and
// records denied attempts against known vaults.
func (s *Service) openClientVault(ctx context.Context, id Identity, vaultID, op, rawPath string) (Client, storageVaultRow, string, error) {
	client, err := s.clientStorageIdentity(ctx, id)
	if err != nil {
		return Client{}, storageVaultRow{}, "", err
	}
	row, rerr := s.resolveClientVault(ctx, client.ID, vaultID)
	if rerr != nil {
		denied := errors.Is(rerr, ErrNotFound) || strings.Contains(rerr.Error(), "disabled")
		if denied {
			if row.ID != "" {
				s.logStorageAccess(ctx, row.ID, client.ID, op, rawPath, 0, "denied", rerr.Error(), row.RetentionDays)
			} else if vid := strings.TrimSpace(vaultID); validStorageVaultID(vid) {
				if vrow, verr := s.storageVaultRow(ctx, vid); verr == nil {
					s.logStorageAccess(ctx, vrow.ID, client.ID, op, rawPath, 0, "denied", rerr.Error(), vrow.RetentionDays)
				}
			}
		}
		return Client{}, storageVaultRow{}, "", rerr
	}
	root, err := s.vaultRoot(row.ID)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, op, rawPath, err)
		return Client{}, storageVaultRow{}, "", err
	}
	return client, row, root, nil
}

// ClientStorageVaults lists enabled vaults assigned to the client.
func (s *Service) ClientStorageVaults(ctx context.Context, id Identity) ([]StorageVault, error) {
	out := []StorageVault{}
	client, err := s.clientStorageIdentity(ctx, id)
	if err != nil {
		return out, err
	}
	rows, err := s.clientVaultRows(ctx, client.ID)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		v, err := s.hydrateStorageVault(ctx, row, false)
		if err != nil {
			return out, err
		}
		out = append(out, v)
		s.logStorageOK(ctx, row, client.ID, "storage.list_vaults", "", 0)
	}
	return out, nil
}

func (s *Service) ClientStorageInfo(ctx context.Context, id Identity, vaultID string) (StorageInfoResult, error) {
	var out StorageInfoResult
	client, row, _, err := s.openClientVault(ctx, id, vaultID, "storage.info", "")
	if err != nil {
		return out, err
	}
	v, err := s.hydrateStorageVault(ctx, row, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.info", "", err)
		return out, err
	}
	s.logStorageOK(ctx, row, client.ID, "storage.info", "", 0)
	out = StorageInfoResult{
		VaultID: v.ID, Name: v.Name, UsedBytes: v.UsedBytes, QuotaBytes: v.QuotaBytes,
		AvailableBytes: v.AvailableBytes, LogRetentionDays: v.LogRetentionDays,
		LastAccessAt: v.LastAccessAt, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
	return out, nil
}

func (s *Service) ClientStorageList(ctx context.Context, id Identity, vaultID, pathRaw string, limit int, recursive bool) (StorageListResult, error) {
	out := StorageListResult{}
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.list", pathRaw)
	if err != nil {
		return out, err
	}
	if limit <= 0 {
		limit = storageListDefaultLimit
	}
	if limit > storageListMaxLimit {
		limit = storageListMaxLimit
	}
	abs, rel, info, err := vaultResolveExisting(root, pathRaw, true)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.list", pathRaw, err)
		return out, err
	}
	if !info.IsDir() {
		err = fmt.Errorf("%w: path is not a directory", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.list", pathRaw, err)
		return out, err
	}
	entries, truncated, err := vaultListDir(root, abs, rel, limit, recursive)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.list", pathRaw, err)
		return out, err
	}
	out = StorageListResult{
		VaultID: row.ID, Path: rel, Entries: entries, Count: len(entries),
		Truncated: truncated, Recursive: recursive,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.list", rel, 0)
	return out, nil
}

func vaultListDir(root, absDir, relDir string, limit int, recursive bool) ([]StorageEntry, bool, error) {
	entries := []StorageEntry{}
	truncated := false
	var walk func(rel, dir string) error
	walk = func(rel, dir string) error {
		des, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, de := range des {
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			child := filepath.Join(dir, name)
			if !vaultInside(root, child) {
				continue
			}
			info, lerr := os.Lstat(child)
			if lerr != nil {
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			isDir := info.IsDir()
			if !isDir && !info.Mode().IsRegular() {
				continue
			}
			if len(entries) >= limit {
				truncated = true
				return errVaultWalkStop
			}
			childRel := vaultJoinRel(rel, name)
			entry := StorageEntry{
				Path: childRel, Name: name, Type: "file", SizeBytes: info.Size(),
				ModifiedAt: info.ModTime().Unix(),
			}
			if isDir {
				entry.Type = "dir"
				entry.SizeBytes = 0
			}
			entries = append(entries, entry)
			if recursive && isDir {
				if werr := walk(childRel, child); werr != nil {
					if werr == errVaultWalkStop {
						return werr
					}
					// Unreadable nested directory is skipped rather than failing
					// the entire listing.
					continue
				}
			}
		}
		return nil
	}
	if err := walk(relDir, absDir); err != nil && err != errVaultWalkStop {
		return nil, false, err
	}
	return entries, truncated, nil
}

func (s *Service) ClientStorageStat(ctx context.Context, id Identity, vaultID, pathRaw string) (StorageStatResult, error) {
	out := StorageStatResult{}
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.stat", pathRaw)
	if err != nil {
		return out, err
	}
	abs, rel, info, err := vaultResolveExisting(root, pathRaw, true)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.stat", pathRaw, err)
		return out, err
	}
	isDir := info.IsDir()
	if !isDir && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: path is not a regular file or directory", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.stat", pathRaw, err)
		return out, err
	}
	size := int64(0)
	name := "."
	typ := "file"
	if rel != "." {
		name = path.Base(rel)
	}
	if isDir {
		typ = "dir"
		if used, uerr := vaultTotalUsed(abs); uerr == nil {
			size = used
		}
	} else {
		size = info.Size()
	}
	out = StorageStatResult{
		VaultID: row.ID, Path: rel, Name: name, Type: typ, SizeBytes: size,
		ModifiedAt: info.ModTime().Unix(), IsDir: isDir,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.stat", rel, 0)
	return out, nil
}

func (s *Service) ClientStorageRead(ctx context.Context, id Identity, vaultID, pathRaw string, offset, maxBytes int64) (StorageReadResult, error) {
	out := StorageReadResult{}
	if offset < 0 {
		return out, fmt.Errorf("%w: offset must not be negative", ErrInvalidInput)
	}
	if maxBytes <= 0 {
		maxBytes = storageDefaultReadBytes
	}
	if maxBytes > storageMaxReadBytes {
		maxBytes = storageMaxReadBytes
	}
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.read", pathRaw)
	if err != nil {
		return out, err
	}
	abs, rel, info, err := vaultResolveExisting(root, pathRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.read", pathRaw, err)
		return out, err
	}
	if !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: path is not a regular file", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.read", pathRaw, err)
		return out, err
	}
	size := info.Size()
	modified := info.ModTime().Unix()
	encoding := "utf-8"
	content := ""
	contentB64 := ""
	var bytesRead int64
	nextOffset := offset
	truncated := false
	if offset < size {
		limit := maxBytes
		if offset+limit > size {
			limit = size - offset
		}
		buf := make([]byte, int(limit))
		f, oerr := os.Open(abs)
		if oerr != nil {
			err = errors.New("cannot read file")
			s.logStorageErr(ctx, row, client.ID, "storage.read", pathRaw, err)
			return out, err
		}
		n, rerr := f.ReadAt(buf, offset)
		_ = f.Close()
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			err = errors.New("cannot read file")
			s.logStorageErr(ctx, row, client.ID, "storage.read", pathRaw, err)
			return out, err
		}
		data := buf[:n]
		bytesRead = int64(n)
		truncated = offset+bytesRead < size
		switch {
		case utf8.Valid(data):
			content = string(data)
		case truncated:
			trimmed := false
			for drop := 1; drop <= 3 && drop < len(data); drop++ {
				cand := data[:len(data)-drop]
				if utf8.Valid(cand) {
					data = cand
					bytesRead = int64(len(cand))
					content = string(cand)
					trimmed = true
					break
				}
			}
			if !trimmed {
				encoding = "base64"
				contentB64 = base64.StdEncoding.EncodeToString(data)
			}
		default:
			encoding = "base64"
			contentB64 = base64.StdEncoding.EncodeToString(data)
		}
		nextOffset = offset + bytesRead
	}
	out = StorageReadResult{
		VaultID: row.ID, Path: rel, SizeBytes: size, Offset: offset, BytesRead: bytesRead,
		NextOffset: nextOffset, Truncated: truncated, Encoding: encoding,
		Content: content, ContentBase64: contentB64, ModifiedAt: modified,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.read", rel, bytesRead)
	return out, nil
}

func (s *Service) ClientStorageWrite(ctx context.Context, id Identity, vaultID, pathRaw string, content []byte, appendMode bool, offset int64) (StorageWriteResult, error) {
	out := StorageWriteResult{}
	if appendMode && offset != 0 {
		return out, fmt.Errorf("%w: invalid write mode: append cannot be combined with offset", ErrInvalidInput)
	}
	if offset < 0 {
		return out, fmt.Errorf("%w: offset must not be negative", ErrInvalidInput)
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.write", pathRaw)
	if err != nil {
		return out, err
	}
	rel, err := vaultCleanRel(pathRaw, true)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	parentRel := path.Dir(rel)
	if parentRel == "" {
		parentRel = "."
	}
	parentDir, err := vaultEnsureDir(root, parentRel)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	target := filepath.Join(parentDir, path.Base(rel))
	if !vaultInside(root, target) {
		err = fmt.Errorf("%w: invalid path", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	var oldSize int64
	existed := false
	if info, lerr := os.Lstat(target); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			err = fmt.Errorf("%w: refusing to write to a symlink", ErrInvalidInput)
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if !info.Mode().IsRegular() {
			err = fmt.Errorf("%w: path exists and is not a regular file", ErrInvalidInput)
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		existed = true
		oldSize = info.Size()
	} else if !os.IsNotExist(lerr) {
		err = errors.New("cannot access path")
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	newSize := int64(len(content))
	mode := "overwrite"
	switch {
	case appendMode:
		mode = "append"
		newSize = oldSize + int64(len(content))
	case offset > 0:
		mode = "offset"
		if !existed {
			err = fmt.Errorf("%w: path not found for offset write", ErrNotFound)
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if offset > oldSize {
			err = fmt.Errorf("%w: offset exceeds current file size", ErrInvalidInput)
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		newSize = oldSize
		if offset+int64(len(content)) > newSize {
			newSize = offset + int64(len(content))
		}
	}
	used, uerr := vaultTotalUsed(root)
	if uerr != nil {
		err = errors.New("cannot measure storage vault usage")
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	prospective := used - oldSize + newSize
	if prospective > row.QuotaBytes {
		err = fmt.Errorf("%w: write exceeds storage vault quota (%d bytes)", ErrInvalidInput, row.QuotaBytes)
		s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
		return out, err
	}
	switch mode {
	case "append":
		f, oerr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
		if oerr != nil {
			err = errors.New("cannot open file for writing")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if _, werr := f.Write(content); werr != nil {
			_ = f.Close()
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if serr := f.Sync(); serr != nil {
			_ = f.Close()
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if cerr := f.Close(); cerr != nil {
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
	case "offset":
		f, oerr := os.OpenFile(target, os.O_WRONLY, 0)
		if oerr != nil {
			err = errors.New("cannot open file for writing")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		n, werr := f.WriteAt(content, offset)
		if werr != nil || n != len(content) {
			_ = f.Close()
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if serr := f.Sync(); serr != nil {
			_ = f.Close()
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
		if cerr := f.Close(); cerr != nil {
			err = errors.New("cannot write file")
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, err)
			return out, err
		}
	default:
		if werr := vaultAtomicWrite(parentDir, target, content, 0o640); werr != nil {
			s.logStorageErr(ctx, row, client.ID, "storage.write", pathRaw, werr)
			return out, werr
		}
	}
	usedAfter, err2 := vaultTotalUsed(root)
	if err2 != nil {
		usedAfter = prospective
	}
	out = StorageWriteResult{
		VaultID: row.ID, Path: rel, Mode: mode, BytesWritten: int64(len(content)),
		SizeBytes: newSize, Created: !existed, UsedBytes: usedAfter, QuotaBytes: row.QuotaBytes,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.write", rel, int64(len(content)))
	return out, nil
}

func (s *Service) ClientStorageEdit(ctx context.Context, id Identity, vaultID, pathRaw, oldText, newText string, replaceAll bool) (StorageEditResult, error) {
	out := StorageEditResult{}
	if oldText == "" {
		return out, fmt.Errorf("%w: old_text is required", ErrInvalidInput)
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.edit", pathRaw)
	if err != nil {
		return out, err
	}
	abs, rel, info, err := vaultResolveExisting(root, pathRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	if !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: path is not a regular file", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	if info.Size() > storageMaxEditBytes {
		err = fmt.Errorf("%w: file is too large to edit (limit %d bytes)", ErrInvalidInput, storageMaxEditBytes)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	data, rerr := os.ReadFile(abs)
	if rerr != nil {
		err = errors.New("cannot read file")
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	if int64(len(data)) > storageMaxEditBytes {
		err = fmt.Errorf("%w: file is too large to edit (limit %d bytes)", ErrInvalidInput, storageMaxEditBytes)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	if !utf8.Valid(data) {
		err = fmt.Errorf("%w: file content is not valid UTF-8 text", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	text := string(data)
	count := strings.Count(text, oldText)
	if count == 0 {
		err = fmt.Errorf("%w: old_text not found in file", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	replacements := 1
	var updated string
	if replaceAll {
		updated = strings.ReplaceAll(text, oldText, newText)
		replacements = count
	} else {
		updated = strings.Replace(text, oldText, newText, 1)
	}
	newData := []byte(updated)
	used, uerr := vaultTotalUsed(root)
	if uerr != nil {
		err = errors.New("cannot measure storage vault usage")
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	prospective := used - info.Size() + int64(len(newData))
	if prospective > row.QuotaBytes {
		err = fmt.Errorf("%w: write exceeds storage vault quota (%d bytes)", ErrInvalidInput, row.QuotaBytes)
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, err)
		return out, err
	}
	if werr := vaultAtomicWrite(filepath.Dir(abs), abs, newData, 0o640); werr != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.edit", pathRaw, werr)
		return out, werr
	}
	usedAfter, err2 := vaultTotalUsed(root)
	if err2 != nil {
		usedAfter = prospective
	}
	out = StorageEditResult{
		VaultID: row.ID, Path: rel, Replacements: replacements,
		SizeBytes: int64(len(newData)), UsedBytes: usedAfter, QuotaBytes: row.QuotaBytes,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.edit", rel, int64(len(newData)))
	return out, nil
}
