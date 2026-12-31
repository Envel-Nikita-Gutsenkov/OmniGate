package drive

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"private-gateway/internal/modules"
)

func TestDriveArgAndTokenHelpers(t *testing.T) {
	share, rel, limit, err := listArgs(map[string]any{"share": "docs", "path": "sub", "limit": float64(5)})
	if err != nil || share != "docs" || rel != "sub" || limit != 5 {
		t.Fatalf("listArgs = %q %q %d %v", share, rel, limit, err)
	}
	if _, _, limit, err = listArgs(map[string]any{"share": "docs"}); err != nil || limit != 200 {
		t.Fatalf("default listArgs = %d %v", limit, err)
	}
	if _, _, _, err = listArgs(map[string]any{}); err == nil {
		t.Fatal("missing share should fail")
	}
	if _, _, _, err = listArgs(map[string]any{"share": "docs", "limit": 0}); err == nil {
		t.Fatal("invalid limit should fail")
	}

	cfg := modules.DriveConfig{Shares: []modules.DriveShare{{Name: "a", Path: "/a"}, {Name: "b", Path: "/b"}}}
	if s, ok := findShare(cfg, "b"); !ok || s.Path != "/b" {
		t.Fatalf("findShare = %+v %v", s, ok)
	}
	if _, ok := findShare(cfg, "missing"); ok {
		t.Fatal("findShare should miss")
	}

	if got := nonNilStrings(nil); got == nil || len(got) != 0 {
		t.Fatalf("nonNilStrings(nil) = %#v", got)
	}
	in := []string{"a", "b"}
	got := nonNilStrings(in)
	got[0] = "changed"
	if in[0] != "a" {
		t.Fatal("nonNilStrings must copy input")
	}

	if got := safeToken("a\x01b\x7fc"); got != "abc" {
		t.Fatalf("safeToken controls = %q", got)
	}
	if got := safeToken(strings.Repeat("x", 100)); len(got) != 64 {
		t.Fatalf("safeToken length = %d", len(got))
	}
	if joinRel("", "x") != "x" || joinRel(".", "x") != "x" || joinRel("a", "x") != "a/x" {
		t.Fatal("joinRel mismatch")
	}
}

func TestDriveDirectoryHelpers(t *testing.T) {
	root := t.TempDir()
	if !inside(root, filepath.Join(root, "a")) || !inside(root, root) {
		t.Fatal("inside should accept descendants and root")
	}
	if inside(root, filepath.Dir(root)) {
		t.Fatal("inside should reject parent")
	}
	if got, err := resolveExistingDir(root, ""); err != nil || got != root {
		t.Fatalf("resolveExistingDir(root) = %q %v", got, err)
	}
	if got, rel, err := resolveExistingDirWa(root, "sub"); err == nil || got != "" || rel != "" {
		t.Fatalf("missing dir should fail, got %q %q %v", got, rel, err)
	}
	dir, err := ensureDir(root, "sub/nested")
	if err != nil {
		t.Fatalf("ensureDir: %v", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("ensureDir result missing: %v", err)
	}
	if got, err := ensureDir(root, "."); err != nil || got != root {
		t.Fatalf("ensureDir(root) = %q %v", got, err)
	}
	if got, err := resolveExistingDir(root, "."); err != nil || got != root {
		t.Fatalf("resolveExistingDir dot = %q %v", got, err)
	}
	if got, rel, err := resolveExistingDirWa(root, "sub/nested"); err != nil || got != dir || rel != "sub/nested" {
		t.Fatalf("resolveExistingDirWa = %q %q %v", got, rel, err)
	}

	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureDir(root, "file.txt/child"); err == nil {
		t.Fatal("ensureDir through a regular file should fail")
	}
	if _, err := resolveExistingDir(root, "file.txt"); err == nil {
		t.Fatal("resolveExistingDir on a file should fail")
	}

	if err := os.Symlink(dir, filepath.Join(root, "link")); err == nil {
		if _, err := ensureDir(root, "link"); err == nil {
			t.Fatal("ensureDir must reject symlinks")
		}
		if _, err := existingDir(root, "link"); err == nil {
			t.Fatal("existingDir must reject symlinks")
		}
	}

	share := modules.DriveShare{AllowedExtensions: []string{".txt", ".MD"}}
	if !extAllowed(share, "a/b.TXT") || !extAllowed(share, "b.md") {
		t.Fatal("allowed extensions should match case-insensitively")
	}
	if extAllowed(share, "noext") || extAllowed(share, "a.png") {
		t.Fatal("disallowed extensions should fail")
	}
	if !extAllowed(modules.DriveShare{}, "anything") {
		t.Fatal("empty allowlist allows all extensions")
	}

	used, err := totalUsed(root)
	if err != nil {
		t.Fatalf("totalUsed: %v", err)
	}
	if used != int64(len("hello")) {
		t.Fatalf("totalUsed = %d, want %d", used, len("hello"))
	}
}

func TestDriveHandlerHelpers(t *testing.T) {
	if bearer("Bearer token") != "token" || bearer("Basic x") != "" || bearer("Bearer") != "" {
		t.Fatal("bearer mismatch")
	}
	rec := httptest.NewRecorder()
	writeErr(rec, http.StatusForbidden, "denied")
	if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("writeErr status/content-type = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "denied" {
		t.Fatalf("writeErr body = %v %v", body, err)
	}
}
