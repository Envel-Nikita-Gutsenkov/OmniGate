package drive

import (
	"os"
	"path/filepath"
	"testing"

	"private-gateway/internal/modules"
)

func TestCleanRelRejectsUnsafePaths(t *testing.T) {
	for _, in := range []string{"..", "../x", "/etc/passwd", "a/../../b", ".secret", "a/.hidden", `a\b`, "a\x00b"} {
		if got, err := cleanRel(in, false); err == nil {
			t.Fatalf("cleanRel(%q) = %q, want error", in, got)
		}
	}
	if _, err := cleanRel("", true); err == nil {
		t.Fatalf("empty path must fail when a file is required")
	}
	if got, err := cleanRel("", false); err != nil || got != "." {
		t.Fatalf("cleanRel(empty) = %q, %v, want root", got, err)
	}
	if got, err := cleanRel("docs/a.txt", true); err != nil || got != "docs/a.txt" {
		t.Fatalf("cleanRel(docs/a.txt) = %q, %v", got, err)
	}
}

func TestRootAndSymlinkContainment(t *testing.T) {
	base := t.TempDir()
	rootPath := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(rootPath, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(rootPath, "leak.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	root, err := rootOf(modules.DriveShare{Name: "s", Path: rootPath})
	if err != nil {
		t.Fatalf("rootOf: %v", err)
	}
	if _, _, err := resolveExisting(root, "leak.txt"); err == nil {
		t.Fatalf("symlink escape must be rejected")
	}
	// Symlinks pointing inside the root are rejected as well: shares must not
	// be traversed through links at all.
	if err := os.WriteFile(filepath.Join(rootPath, "inside.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(rootPath, "inside.txt"), filepath.Join(rootPath, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(rootPath, "sub"), filepath.Join(rootPath, "sublink")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := resolveExisting(root, "alias.txt"); err == nil {
		t.Fatalf("in-root file symlink must be rejected")
	}
	if _, _, err := resolveExisting(root, "sublink"); err == nil {
		t.Fatalf("in-root directory symlink must be rejected")
	}
	if _, _, err := resolveExisting(root, "sublink/child.txt"); err == nil {
		t.Fatalf("path through in-root symlink must be rejected")
	}
	abs, rel, err := resolveExisting(root, "sub")
	if err != nil || !inside(root, abs) || rel != "sub" {
		t.Fatalf("resolveExisting(sub) = %q, %q, %v", abs, rel, err)
	}
}
