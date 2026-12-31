package drive

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"private-gateway/internal/modules"
)

func TestDriveNewAndListArgsExtra(t *testing.T) {
	m := New(nil)
	if m == nil || m.now == nil {
		t.Fatalf("New produced incomplete Module: %+v", m)
	}

	share, rel, limit, err := listArgs(map[string]any{"share": " docs ", "path": " sub ", "limit": float64(500)})
	if err != nil || share != "docs" || rel != "sub" || limit != 500 {
		t.Fatalf("listArgs trimmed = %q %q %d %v", share, rel, limit, err)
	}
	if _, _, limit, err = listArgs(map[string]any{"share": "docs", "limit": float64(1)}); err != nil || limit != 1 {
		t.Fatalf("listArgs min limit = %d %v", limit, err)
	}
	if _, _, limit, err = listArgs(map[string]any{"share": "docs", "limit": nil}); err != nil || limit != 200 {
		t.Fatalf("listArgs nil limit = %d %v", limit, err)
	}
	// Out-of-range numeric limits are clamped by mcpkit.ArgInt.
	if _, _, limit, err = listArgs(map[string]any{"share": "docs", "limit": float64(0)}); err != nil || limit != 1 {
		t.Fatalf("listArgs low limit = %d %v", limit, err)
	}
	if _, _, limit, err = listArgs(map[string]any{"share": "docs", "limit": float64(-1)}); err != nil || limit != 1 {
		t.Fatalf("listArgs negative limit = %d %v", limit, err)
	}
	if _, _, limit, err = listArgs(map[string]any{"share": "docs", "limit": float64(501)}); err != nil || limit != 500 {
		t.Fatalf("listArgs high limit = %d %v", limit, err)
	}
	bad := []map[string]any{
		{"share": "   "},
		{"share": float64(1)},
		{"share": "docs", "path": float64(1)},
		{"share": "docs", "limit": float64(1.5)},
		{"share": "docs", "limit": "2"},
	}
	for _, args := range bad {
		if _, _, _, err := listArgs(args); err == nil {
			t.Errorf("listArgs(%v) should fail", args)
		}
	}
}

func TestDriveSafeTokenAndNonNilStringsExtra(t *testing.T) {
	if got := safeToken("a\tb\nc\r\x00d\x7fe f\x1f"); got != "abcde f" {
		t.Fatalf("safeToken controls = %q", got)
	}
	if got := safeToken("éclair"); got != "éclair" {
		t.Fatalf("safeToken unicode = %q", got)
	}
	if got := safeToken("a b"); got != "a b" {
		t.Fatalf("safeToken spaces = %q", got)
	}
	if got := safeToken(strings.Repeat("y", 64)); len(got) != 64 {
		t.Fatalf("safeToken 64 bytes length = %d", len(got))
	}
	if got := nonNilStrings([]string{}); got == nil || len(got) != 0 {
		t.Fatalf("nonNilStrings(empty) = %#v", got)
	}
}

func TestDriveCleanRelEdges(t *testing.T) {
	valid := []struct {
		in       string
		needFile bool
		want     string
	}{
		{" a/b.txt ", false, "a/b.txt"},
		{"a/", false, "a"},
		{"a/", true, "a"},
		{"docs/", false, "docs"},
		{"a b", true, "a b"},
		{"名字/文件.txt", true, "名字/文件.txt"},
	}
	for _, tc := range valid {
		got, err := cleanRel(tc.in, tc.needFile)
		if err != nil || got != tc.want {
			t.Errorf("cleanRel(%q, %v) = %q %v, want %q", tc.in, tc.needFile, got, err, tc.want)
		}
	}

	invalid := []struct {
		in       string
		needFile bool
	}{
		{strings.Repeat("a", 1025), false},
		{"a\x00b", false},
		{`a\b`, false},
		{`\a`, false},
		{"/abs", false},
		{"a//b", false},
		{"a/./b", false},
		{"./", false},
		{"a/..", false},
		{"a/../b", false},
		{"..hidden", false},
		{"a/.hidden", false},
		{"a/.b/c", false},
		{".", true},
		{"", true},
	}
	for _, tc := range invalid {
		if got, err := cleanRel(tc.in, tc.needFile); err == nil {
			t.Errorf("cleanRel(%q, %v) = %q, want error", tc.in, tc.needFile, got)
		}
	}
}

func TestDriveInsideAndRootOfEdges(t *testing.T) {
	root := t.TempDir()
	if !inside(root, root) {
		t.Fatal("inside(root, root) should be true")
	}
	if !inside(root, filepath.Join(root, "a", "b")) {
		t.Fatal("inside should accept non-existent descendants lexically")
	}
	if inside(root, root+"2") {
		t.Fatal("inside should reject sibling with shared prefix")
	}
	if inside(root, filepath.Dir(root)) {
		t.Fatal("inside should reject parent")
	}

	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := rootOf(modules.DriveShare{Name: "m", Path: missing}); err == nil {
		t.Fatal("rootOf missing path should fail")
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rootOf(modules.DriveShare{Name: "f", Path: file}); err == nil {
		t.Fatal("rootOf regular file should fail")
	}

	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(realDir, link); err == nil {
		got, err := rootOf(modules.DriveShare{Name: "s", Path: link})
		want, _ := filepath.EvalSymlinks(realDir)
		if err != nil || got != want {
			t.Fatalf("rootOf symlink = %q %v, want %q", got, err, want)
		}
	}
	abs, err := rootOf(modules.DriveShare{Name: "r", Path: realDir})
	want, _ := filepath.EvalSymlinks(realDir)
	if err != nil || abs != want {
		t.Fatalf("rootOf real = %q %v", abs, err)
	}
}

func TestDriveResolveExistingEdges(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"", "."} {
		got, relOut, err := resolveExisting(root, rel)
		if err != nil || got != root || relOut != "." {
			t.Fatalf("resolveExisting(%q) = %q %q %v", rel, got, relOut, err)
		}
		gotDir, err := resolveExistingDir(root, rel)
		if err != nil || gotDir != root {
			t.Fatalf("resolveExistingDir(%q) = %q %v", rel, gotDir, err)
		}
	}
	got, relOut, err := resolveExisting(root, "sub/f.txt")
	if err != nil || got != filepath.Join(sub, "f.txt") || relOut != "sub/f.txt" {
		t.Fatalf("resolveExisting(file) = %q %q %v", got, relOut, err)
	}
	got, relOut, err = resolveExisting(root, "sub/")
	if err != nil || got != sub || relOut != "sub" {
		t.Fatalf("resolveExisting(dir/) = %q %q %v", got, relOut, err)
	}
	if _, _, err := resolveExisting(root, "missing"); err == nil {
		t.Fatal("resolveExisting(missing) should fail")
	}
	if _, _, err := resolveExisting(root, "sub/f.txt/child"); err == nil {
		t.Fatal("resolveExisting through a file should fail")
	}
	if _, _, err := resolveExisting(root, ".secret"); err == nil {
		t.Fatal("resolveExisting(hidden) should fail")
	}
	if _, err := resolveExistingDir(root, "sub/f.txt"); err == nil {
		t.Fatal("resolveExistingDir(file) should fail")
	}
	if _, err := resolveExistingDir(root, "missing"); err == nil {
		t.Fatal("resolveExistingDir(missing) should fail")
	}
	if _, err := resolveExistingDir(root, "../escape"); err == nil {
		t.Fatal("resolveExistingDir traversal should fail")
	}
}

func TestDriveExistingDirAndEnsureDirEdges(t *testing.T) {
	root := t.TempDir()
	if got, err := existingDir(root, ""); err != nil || got != root {
		t.Fatalf("existingDir empty = %q %v", got, err)
	}
	if got, err := existingDir(root, "."); err != nil || got != root {
		t.Fatalf("existingDir dot = %q %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "f.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := existingDir(root, "sub/missing"); err == nil {
		t.Fatal("existingDir missing component should fail")
	}
	if _, err := existingDir(root, "sub/f.txt"); err == nil {
		t.Fatal("existingDir file component should fail")
	}
	if _, err := existingDir(root, "../escape"); err == nil {
		t.Fatal("existingDir traversal should fail")
	}

	if got, err := ensureDir(root, ""); err != nil || got != root {
		t.Fatalf("ensureDir empty = %q %v", got, err)
	}
	if got, err := ensureDir(root, "."); err != nil || got != root {
		t.Fatalf("ensureDir dot = %q %v", got, err)
	}
	dir, err := ensureDir(root, "new/nested")
	if err != nil {
		t.Fatalf("ensureDir new = %v", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("ensureDir result = %v", err)
	}
	if got, err := ensureDir(root, "new/nested"); err != nil || got != dir {
		t.Fatalf("ensureDir existing = %q %v", got, err)
	}
	if _, err := ensureDir(root, "sub/f.txt/child"); err == nil {
		t.Fatal("ensureDir through a file should fail")
	}
	if _, err := ensureDir(root, "../escape"); err == nil {
		t.Fatal("ensureDir traversal should fail")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape")); err == nil {
		t.Fatal("ensureDir created a directory outside the root")
	}

	link := filepath.Join(root, "dirlink")
	if err := os.Symlink(filepath.Join(root, "new"), link); err == nil {
		if _, err := ensureDir(root, "dirlink"); err == nil {
			t.Fatal("ensureDir must reject a symlink leaf")
		}
		if _, err := ensureDir(root, "dirlink/child"); err == nil {
			t.Fatal("ensureDir must reject traversal through a symlink")
		}
	}
}

func TestDriveExtAllowedAndTotalUsedExtra(t *testing.T) {
	share := modules.DriveShare{AllowedExtensions: []string{".txt", ".GZ"}}
	if !extAllowed(share, "a.tar.gz") {
		t.Fatal("multi-dot extension should use the final suffix")
	}
	if extAllowed(modules.DriveShare{AllowedExtensions: []string{".tar.gz"}}, "a.tar.gz") {
		t.Fatal("multi-part allowlist entry should not match filepath.Ext result")
	}
	if extAllowed(share, "README") {
		t.Fatal("extensionless file should fail when extensions are restricted")
	}
	if extAllowed(share, "a.png") {
		t.Fatal("disallowed extension should fail")
	}
	if !extAllowed(modules.DriveShare{}, "anything") {
		t.Fatal("unrestricted share should allow extensionless files")
	}
	if extAllowed(modules.DriveShare{AllowedExtensions: []string{""}}, "anything") {
		t.Fatal("empty extension entry should not allow extensionless files")
	}

	root := t.TempDir()
	used, err := totalUsed(root)
	if err != nil || used != 0 {
		t.Fatalf("totalUsed empty = %d %v", used, err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".hidden"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(root, "linked.bin"))
	used, err = totalUsed(root)
	if err != nil || used != 3+5+2 {
		t.Fatalf("totalUsed nested = %d %v, want %d", used, err, 3+5+2)
	}
}

func TestDriveCatalogToolsAndArgumentValidation(t *testing.T) {
	m := New(nil)
	c := m.catalog(modules.DefaultDriveConfig())
	names := c.Names()
	want := []string{
		"drive_list_shares", "drive_list", "drive_stat", "drive_read",
		"drive_search", "drive_mkdir", "drive_write",
	}
	if len(names) != len(want) {
		t.Fatalf("catalog tools = %v", names)
	}
	for i, name := range want {
		if names[i] != name {
			t.Fatalf("catalog tool[%d] = %q, want %q", i, names[i], name)
		}
	}

	ctx := context.Background()
	cases := []struct {
		name string
		args map[string]any
	}{
		{"drive_stat", map[string]any{"share": "s", "path": float64(1)}},
		{"drive_read", map[string]any{"share": "s", "path": "a", "max_bytes": "bad"}},
		{"drive_search", map[string]any{"share": "s", "query": strings.Repeat("q", 101)}},
		{"drive_mkdir", map[string]any{"share": "s", "path": float64(1)}},
		{"drive_write", map[string]any{"share": "s", "path": "a", "content": float64(1)}},
	}
	for _, tc := range cases {
		if _, err := c.CallTool(ctx, tc.name, tc.args); err == nil {
			t.Errorf("%s(%v) should fail validation", tc.name, tc.args)
		}
	}
}

func TestDriveHandlerBearerExtra(t *testing.T) {
	cases := map[string]string{
		"Bearer token":     "token",
		"bearer token":     "token",
		"Bearer   spaced ": "spaced",
		"Bearer    ":       "",
		"BearerToken":      "",
		" Bearer token":    "",
		"Basic abc":        "",
		"":                 "",
	}
	for in, want := range cases {
		if got := bearer(in); got != want {
			t.Errorf("bearer(%q) = %q, want %q", in, got, want)
		}
	}
}
