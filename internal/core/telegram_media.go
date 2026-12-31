package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

const (
	secretaryMediaMaxFileBytes = 20 << 20
	secretaryMediaTimeout      = 60 * time.Second
)

func secretaryIsImage(att adapters.Attachment) bool {
	if att.Type == "photo" {
		return true
	}
	if att.Type == "sticker" {
		return false
	}
	return strings.HasPrefix(strings.ToLower(att.MimeType), "image/")
}

func secretaryImageExt(att adapters.Attachment) string {
	mime := strings.ToLower(att.MimeType)
	switch mime {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	}
	if name := att.FileName; name != "" {
		if ext := strings.ToLower(filepath.Ext(name)); ext != "" && len(ext) <= 6 {
			return ext
		}
	}
	return ".jpg"
}

func secretaryMediaFileName(att adapters.Attachment) string {
	id := att.ID
	if id == "" {
		id = att.RemoteID
	}
	sum := sha256.Sum256([]byte(id))
	prefix := hex.EncodeToString(sum[:6])
	name := safeArchiveName(att.FileName, "")
	if name == "" {
		name = "image" + secretaryImageExt(att)
	} else if filepath.Ext(name) == "" {
		name += secretaryImageExt(att)
	}
	return prefix + "_" + name
}

func (s *Service) secretaryMediaRoot() string {
	root := strings.TrimSpace(s.Cfg.Storage.DataDir)
	if root == "" {
		root = "data"
	}
	return filepath.Join(root, "media", "secretary")
}

func (s *Service) secretaryMediaAccountDir(accountID string) string {
	return filepath.Join(s.secretaryMediaRoot(), safeArchiveName(accountID, "account"))
}

func (s *Service) secretaryMediaChatDir(accountID, chatID string) string {
	return filepath.Join(s.secretaryMediaAccountDir(accountID), safeArchiveName(chatID, "chat"))
}

func (s *Service) secretaryMediaMessageDir(accountID, chatID, messageID string) string {
	return filepath.Join(s.secretaryMediaChatDir(accountID, chatID), safeArchiveName(messageID, "message"))
}

func (s *Service) secretaryMediaPath(accountID, chatID, messageID string, att adapters.Attachment) string {
	return filepath.Join(s.secretaryMediaMessageDir(accountID, chatID, messageID), secretaryMediaFileName(att))
}

func hasSecretaryImage(msg adapters.Message) bool {
	for _, att := range msg.Attachments {
		if secretaryIsImage(att) {
			return true
		}
	}
	return false
}

// startSecretaryMediaCache downloads image attachments in the background so
// the Telegram poll loop is never blocked. Files are best-effort; failures are
// logged without message content or tokens.
func (s *Service) startSecretaryMediaCache(accountID string, msg adapters.Message) {
	if !hasSecretaryImage(msg) {
		return
	}
	go func() {
		select {
		case s.mediaSem <- struct{}{}:
		case <-s.stopCh:
			return
		}
		defer func() { <-s.mediaSem }()
		ctx, cancel := context.WithTimeout(context.Background(), secretaryMediaTimeout)
		defer cancel()
		s.cacheSecretaryMessageMedia(ctx, accountID, msg)
	}()
}

func (s *Service) secretaryCacheLimitBytes(ctx context.Context, accountID string) int64 {
	acc, err := s.GetAccount(ctx, accountID)
	if err != nil {
		return int64(100) << 20
	}
	mb := int64(secretaryIntConfig(acc.Config, "cache_limit_mb", 100, 1, 4096))
	return mb << 20
}

func (s *Service) cacheSecretaryMessageMedia(ctx context.Context, accountID string, msg adapters.Message) {
	adapter, err := s.GetAdapter(accountID)
	if err != nil {
		return
	}
	limit := s.secretaryCacheLimitBytes(ctx, accountID)
	if limit <= 0 {
		return
	}
	maxFile := int64(secretaryMediaMaxFileBytes)
	if limit < maxFile {
		maxFile = limit
	}
	for _, att := range msg.Attachments {
		if !secretaryIsImage(att) {
			continue
		}
		id := att.ID
		if id == "" {
			id = att.RemoteID
		}
		if id == "" {
			continue
		}
		path := s.secretaryMediaPath(accountID, msg.ChatID, msg.ID, att)
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			continue
		}
		data, _, err := adapter.DownloadAttachment(ctx, msg.ChatID, msg.ID, id, maxFile)
		if err != nil || len(data) == 0 || int64(len(data)) > maxFile {
			if err != nil {
				slog.Debug("secretary media download skipped", "account", accountID, "error", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			continue
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			continue
		}
		s.enforceSecretaryMediaLimit(accountID, limit)
	}
}

func directorySize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

type mediaFileEntry struct {
	path string
	size int64
	mod  time.Time
}

// enforceSecretaryMediaLimit keeps the per-account image cache within
// maxBytes by deleting the oldest files (modification time).
func (s *Service) enforceSecretaryMediaLimit(accountID string, maxBytes int64) {
	root := s.secretaryMediaAccountDir(accountID)
	if _, err := os.Stat(root); err != nil {
		return
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	var files []mediaFileEntry
	var total int64
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		total += info.Size()
		files = append(files, mediaFileEntry{path: path, size: info.Size(), mod: info.ModTime()})
		return nil
	})
	if total <= maxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			return files[i].path < files[j].path
		}
		return files[i].mod.Before(files[j].mod)
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
	pruneEmptyDirs(root)
}

func pruneEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && d != nil && d.IsDir() && path != root {
			dirs = append(dirs, path)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
}

func (s *Service) removeSecretaryMessageMedia(accountID, chatID, messageID string) {
	_ = os.RemoveAll(s.secretaryMediaMessageDir(accountID, chatID, messageID))
}

func (s *Service) removeSecretaryAccountMedia(accountID string) {
	_ = os.RemoveAll(s.secretaryMediaAccountDir(accountID))
}

// cachedSecretaryAttachment returns a previously downloaded image for a cached
// message. It lets attachments.download work from cache without calling the
// adapter again.
func (s *Service) cachedSecretaryAttachment(ctx context.Context, accountID, chatID, messageID, attachmentID string) ([]byte, adapters.Attachment, bool) {
	var raw string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT data_json FROM messages WHERE account_id=? AND chat_id=? AND message_id=?`,
		accountID, chatID, messageID).Scan(&raw); err != nil {
		return nil, adapters.Attachment{}, false
	}
	var msg adapters.Message
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return nil, adapters.Attachment{}, false
	}
	for _, att := range msg.Attachments {
		if att.ID != attachmentID && att.RemoteID != attachmentID {
			continue
		}
		path := s.secretaryMediaPath(accountID, chatID, messageID, att)
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			return nil, adapters.Attachment{}, false
		}
		att.SizeBytes = int64(len(data))
		att.LocalPath = path
		return data, att, true
	}
	return nil, adapters.Attachment{}, false
}
