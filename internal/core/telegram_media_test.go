package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
)

func TestSecretaryMediaPathIsDeterministicAndSafe(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	s := &Service{Cfg: cfg}
	att := adapters.Attachment{ID: "file-1", Type: "photo", MimeType: "image/jpeg"}
	p1 := s.secretaryMediaPath("acc-1", "-1001234567890", "77", att)
	p2 := s.secretaryMediaPath("acc-1", "-1001234567890", "77", att)
	if p1 == "" || p1 != p2 {
		t.Fatalf("media path must be deterministic: %q vs %q", p1, p2)
	}
	if !strings.HasSuffix(p1, ".jpg") {
		t.Fatalf("expected jpg extension, got %q", p1)
	}
	if !strings.HasPrefix(p1, s.secretaryMediaAccountDir("acc-1")) {
		t.Fatalf("path %q outside account media dir", p1)
	}
	doc := adapters.Attachment{ID: "doc-1", Type: "document", FileName: "../evil report.tar.gz", MimeType: "image/png"}
	dp := s.secretaryMediaPath("acc-1", "chat", "78", doc)
	if !strings.Contains(filepath.Base(dp), "evil_report.tar.gz") || strings.Contains(dp, "..") {
		t.Fatalf("unsafe media filename: %q", dp)
	}
}

func TestSecretaryMediaLimitEvictsOldestAndDeleteRemoves(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	s := &Service{Cfg: cfg}
	oldPath := s.secretaryMediaPath("acc-1", "chat", "1", adapters.Attachment{ID: "old", Type: "photo"})
	newPath := s.secretaryMediaPath("acc-1", "chat", "2", adapters.Attachment{ID: "new", Type: "photo"})
	for _, p := range []string{oldPath, newPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 60), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	_ = os.Chtimes(oldPath, now.Add(-time.Hour), now.Add(-time.Hour))
	_ = os.Chtimes(newPath, now, now)

	s.enforceSecretaryMediaLimit("acc-1", 70)
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expected oldest media file to be evicted, err=%v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("expected newest media file to remain: %v", err)
	}

	s.removeSecretaryMessageMedia("acc-1", "chat", "2")
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("expected media removed with message, err=%v", err)
	}
}
