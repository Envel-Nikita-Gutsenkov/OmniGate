package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func (s *Service) ClientStorageMove(ctx context.Context, id Identity, vaultID, fromRaw, toRaw string) (StorageMoveResult, error) {
	out := StorageMoveResult{}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.move", fromRaw)
	if err != nil {
		return out, err
	}
	from, err := vaultCleanRel(fromRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw, err)
		return out, err
	}
	if from == "." {
		err = errors.New("cannot move the vault root")
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw, err)
		return out, err
	}
	to, err := vaultCleanRel(toRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	if to == "." {
		err = fmt.Errorf("%w: destination path is required", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	if from == to {
		err = fmt.Errorf("%w: source and destination are the same path", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	absFrom, _, info, err := vaultResolveExisting(root, from, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	isDir := info.IsDir()
	if !isDir && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: path is not a regular file or directory", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	if isDir && strings.HasPrefix(to, from+"/") {
		err = errors.New("cannot move a directory into itself")
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	parentRel := path.Dir(to)
	if parentRel == "" {
		parentRel = "."
	}
	parentDir, err := vaultEnsureDir(root, parentRel)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	absTo := filepath.Join(parentDir, path.Base(to))
	if !vaultInside(root, absTo) {
		err = fmt.Errorf("%w: invalid path", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	if _, lerr := os.Lstat(absTo); lerr == nil {
		err = fmt.Errorf("%w: destination already exists", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	} else if !os.IsNotExist(lerr) {
		err = errors.New("cannot access destination path")
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	if rerr := os.Rename(absFrom, absTo); rerr != nil {
		err = errors.New("cannot move path")
		s.logStorageErr(ctx, row, client.ID, "storage.move", fromRaw+" -> "+toRaw, err)
		return out, err
	}
	size := info.Size()
	typ := "file"
	if isDir {
		typ = "dir"
		size = 0
		if u, uerr := vaultTotalUsed(absTo); uerr == nil {
			size = u
		}
	}
	out = StorageMoveResult{VaultID: row.ID, From: from, To: to, Type: typ, SizeBytes: size}
	s.logStorageOK(ctx, row, client.ID, "storage.move", from+" -> "+to, size)
	return out, nil
}

func (s *Service) ClientStorageDelete(ctx context.Context, id Identity, vaultID, pathRaw string, recursive bool) (StorageDeleteResult, error) {
	out := StorageDeleteResult{}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.delete", pathRaw)
	if err != nil {
		return out, err
	}
	rel, err := vaultCleanRel(pathRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
		return out, err
	}
	if rel == "." {
		err = errors.New("cannot delete the vault root")
		s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
		return out, err
	}
	abs, rel, info, err := vaultResolveExisting(root, rel, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
		return out, err
	}
	isDir := info.IsDir()
	if !isDir && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: path is not a regular file or directory", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
		return out, err
	}
	if isDir && !recursive {
		des, rerr := os.ReadDir(abs)
		if rerr != nil {
			err = errors.New("cannot read directory")
			s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
			return out, err
		}
		if len(des) > 0 {
			err = fmt.Errorf("%w: directory is not empty; set recursive=true", ErrInvalidInput)
			s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
			return out, err
		}
	}
	freed := info.Size()
	if isDir {
		freed = 0
		if u, uerr := vaultTotalUsed(abs); uerr == nil {
			freed = u
		}
	}
	if isDir {
		if rerr := vaultSafeRemove(abs); rerr != nil {
			err = errors.New("cannot delete directory")
			s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
			return out, err
		}
	} else if rerr := os.Remove(abs); rerr != nil {
		err = errors.New("cannot delete file")
		s.logStorageErr(ctx, row, client.ID, "storage.delete", pathRaw, err)
		return out, err
	}
	used, uerr := vaultTotalUsed(root)
	if uerr != nil {
		used = 0
	}
	typ := "file"
	if isDir {
		typ = "dir"
	}
	out = StorageDeleteResult{
		VaultID: row.ID, Path: rel, Type: typ, Recursive: recursive,
		FreedBytes: freed, UsedBytes: used,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.delete", rel, freed)
	return out, nil
}

func (s *Service) ClientStorageMkdir(ctx context.Context, id Identity, vaultID, pathRaw string) (StorageMkdirResult, error) {
	out := StorageMkdirResult{}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.mkdir", pathRaw)
	if err != nil {
		return out, err
	}
	rel, err := vaultCleanRel(pathRaw, false)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
		return out, err
	}
	if rel == "." {
		out = StorageMkdirResult{VaultID: row.ID, Path: ".", Created: false}
		s.logStorageOK(ctx, row, client.ID, "storage.mkdir", ".", 0)
		return out, nil
	}
	parentRel := path.Dir(rel)
	if parentRel == "" {
		parentRel = "."
	}
	parentDir, err := vaultEnsureDir(root, parentRel)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
		return out, err
	}
	target := filepath.Join(parentDir, path.Base(rel))
	if !vaultInside(root, target) {
		err = fmt.Errorf("%w: invalid path", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
		return out, err
	}
	created := false
	if info, lerr := os.Lstat(target); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			err = fmt.Errorf("%w: refusing to create a directory over a symlink", ErrInvalidInput)
			s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
			return out, err
		}
		if !info.IsDir() {
			err = errors.New("path exists and is not a directory")
			s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
			return out, err
		}
	} else if !os.IsNotExist(lerr) {
		err = errors.New("cannot access path")
		s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
		return out, err
	} else {
		if merr := os.Mkdir(target, 0o750); merr != nil {
			if os.IsExist(merr) {
				info, lerr := os.Lstat(target)
				if lerr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
					err = errors.New("path exists and is not a directory")
					s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
					return out, err
				}
			} else {
				err = errors.New("cannot create directory")
				s.logStorageErr(ctx, row, client.ID, "storage.mkdir", pathRaw, err)
				return out, err
			}
		} else {
			created = true
		}
	}
	out = StorageMkdirResult{VaultID: row.ID, Path: rel, Created: created}
	s.logStorageOK(ctx, row, client.ID, "storage.mkdir", rel, 0)
	return out, nil
}

func (s *Service) ClientStorageSearch(ctx context.Context, id Identity, vaultID, query, pathRaw string, limit int) (StorageSearchResult, error) {
	out := StorageSearchResult{}
	q := strings.TrimSpace(query)
	if q == "" {
		return out, fmt.Errorf("%w: query is required", ErrInvalidInput)
	}
	client, row, root, err := s.openClientVault(ctx, id, vaultID, "storage.search", pathRaw)
	if err != nil {
		return out, err
	}
	if limit <= 0 {
		limit = storageSearchDefaultLimit
	}
	if limit > storageSearchMaxLimit {
		limit = storageSearchMaxLimit
	}
	abs, rel, info, err := vaultResolveExisting(root, pathRaw, true)
	if err != nil {
		s.logStorageErr(ctx, row, client.ID, "storage.search", pathRaw, err)
		return out, err
	}
	if !info.IsDir() {
		err = fmt.Errorf("%w: path is not a directory", ErrInvalidInput)
		s.logStorageErr(ctx, row, client.ID, "storage.search", pathRaw, err)
		return out, err
	}
	entries := []StorageEntry{}
	truncated := false
	visited := 0
	lowerQ := strings.ToLower(q)
	stop := false
	var walk func(rel, dir string) error
	walk = func(rel, dir string) error {
		des, rerr := os.ReadDir(dir)
		if rerr != nil {
			return rerr
		}
		for _, de := range des {
			if stop {
				return errVaultWalkStop
			}
			visited++
			if visited > storageSearchVisitedCap {
				truncated = true
				stop = true
				return errVaultWalkStop
			}
			name := de.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			child := filepath.Join(dir, name)
			if !vaultInside(root, child) {
				continue
			}
			fi, lerr := os.Lstat(child)
			if lerr != nil {
				continue
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			childRel := vaultJoinRel(rel, name)
			if fi.IsDir() {
				if werr := walk(childRel, child); werr != nil {
					if werr == errVaultWalkStop {
						return werr
					}
					continue
				}
				continue
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			if !strings.Contains(strings.ToLower(childRel), lowerQ) {
				continue
			}
			if len(entries) >= limit {
				truncated = true
				stop = true
				return errVaultWalkStop
			}
			entries = append(entries, StorageEntry{
				Path: childRel, Name: name, Type: "file", SizeBytes: fi.Size(),
				ModifiedAt: fi.ModTime().Unix(),
			})
		}
		return nil
	}
	if werr := walk(rel, abs); werr != nil && werr != errVaultWalkStop {
		s.logStorageErr(ctx, row, client.ID, "storage.search", pathRaw, werr)
		return out, werr
	}
	out = StorageSearchResult{
		VaultID: row.ID, Query: q, Path: rel, Entries: entries, Count: len(entries),
		Truncated: truncated, Visited: visited,
	}
	s.logStorageOK(ctx, row, client.ID, "storage.search", rel, 0)
	return out, nil
}
