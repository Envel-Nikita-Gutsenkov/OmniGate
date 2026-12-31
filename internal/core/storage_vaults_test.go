package core_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
)

func vaultI64(v int64) *int64 { return &v }
func vaultInt(v int) *int     { return &v }
func vaultBool(v bool) *bool  { return &v }
func vaultSlice(vals ...string) *[]string {
	out := append([]string(nil), vals...)
	return &out
}

func vaultRootPath(e *testEnv, id string) string {
	return filepath.Join(e.svc.Store.DataDir, "storage", id)
}

func vaultWantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err.Error(), want)
	}
}

func vaultEntryMap(entries []core.StorageEntry) map[string]core.StorageEntry {
	out := make(map[string]core.StorageEntry, len(entries))
	for _, entry := range entries {
		out[entry.Path] = entry
	}
	return out
}

func vaultDBCount(t *testing.T, e *testEnv, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.svc.Store.DB.QueryRowContext(e.ctx, query, args...).Scan(&n); err != nil {
		t.Fatalf("count query %q: %v", query, err)
	}
	return n
}

func TestStorageVaultAdminCRUDAndValidation(t *testing.T) {
	e := newTestEnv(t)
	c1, id1, _ := e.createClient("client-one", allowAllPolicy())
	c2, _, _ := e.createClient("client-two", allowAllPolicy())
	adminClient, _, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: "admin-client", IsAdmin: true, Policy: allowAllPolicy()})
	if err != nil {
		t.Fatalf("CreateClient admin: %v", err)
	}

	v, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "ChatGPT", ClientIDs: vaultSlice(c1.ID)})
	if err != nil {
		t.Fatalf("CreateStorageVault: %v", err)
	}
	if v.ID == "" || !strings.HasPrefix(v.ID, "vault-") {
		t.Fatalf("unexpected vault id: %q", v.ID)
	}
	if v.QuotaMB != 10240 || v.QuotaBytes != 10240<<20 {
		t.Fatalf("default quota mismatch: mb=%d bytes=%d", v.QuotaMB, v.QuotaBytes)
	}
	if v.LogRetentionDays != 14 || !v.Enabled {
		t.Fatalf("defaults mismatch: retention=%d enabled=%v", v.LogRetentionDays, v.Enabled)
	}
	if v.Folder != "storage/"+v.ID {
		t.Fatalf("folder = %q, want storage/%s", v.Folder, v.ID)
	}
	if len(v.ClientIDs) != 1 || v.ClientIDs[0] != c1.ID {
		t.Fatalf("client ids = %v, want [%s]", v.ClientIDs, c1.ID)
	}
	if len(v.ClientNames) != 1 || v.ClientNames[0] != c1.Name {
		t.Fatalf("client names = %v, want [%s]", v.ClientNames, c1.Name)
	}
	if fi, err := os.Stat(vaultRootPath(e, v.ID)); err != nil || !fi.IsDir() {
		t.Fatalf("vault folder missing: %v", err)
	}

	invalid := []struct {
		name string
		in   core.StorageVaultInput
		want string
	}{
		{"empty name", core.StorageVaultInput{Name: "   "}, "name"},
		{"quota low", core.StorageVaultInput{Name: "x", QuotaMB: vaultI64(0)}, "quota_mb"},
		{"quota high", core.StorageVaultInput{Name: "x", QuotaMB: vaultI64(1048577)}, "quota_mb"},
		{"retention low", core.StorageVaultInput{Name: "x", LogRetentionDays: vaultInt(0)}, "log_retention_days"},
		{"retention high", core.StorageVaultInput{Name: "x", LogRetentionDays: vaultInt(3651)}, "log_retention_days"},
		{"unknown client", core.StorageVaultInput{Name: "x", ClientIDs: vaultSlice("cli-missing")}, "unknown client"},
		{"admin client", core.StorageVaultInput{Name: "x", ClientIDs: vaultSlice(adminClient.ID)}, "admin client"},
	}
	for _, tc := range invalid {
		_, err := e.svc.CreateStorageVault(e.ctx, e.admin, tc.in)
		vaultWantErr(t, err, tc.want)
	}

	upd, err := e.svc.UpdateStorageVault(e.ctx, e.admin, v.ID, core.StorageVaultInput{
		Name: "Shared", QuotaMB: vaultI64(256), LogRetentionDays: vaultInt(30),
		ClientIDs: vaultSlice(c1.ID, c2.ID),
	})
	if err != nil {
		t.Fatalf("UpdateStorageVault: %v", err)
	}
	if upd.Name != "Shared" || upd.QuotaMB != 256 || upd.LogRetentionDays != 30 || len(upd.ClientIDs) != 2 {
		t.Fatalf("update mismatch: %+v", upd)
	}
	disabled, err := e.svc.UpdateStorageVault(e.ctx, e.admin, v.ID, core.StorageVaultInput{Enabled: vaultBool(false)})
	if err != nil || disabled.Enabled {
		t.Fatalf("disable vault: enabled=%v err=%v", disabled.Enabled, err)
	}
	enabled, err := e.svc.UpdateStorageVault(e.ctx, e.admin, v.ID, core.StorageVaultInput{Enabled: vaultBool(true)})
	if err != nil || !enabled.Enabled {
		t.Fatalf("enable vault: enabled=%v err=%v", enabled.Enabled, err)
	}

	got, err := e.svc.GetStorageVault(e.ctx, e.admin, v.ID)
	if err != nil || got.ID != v.ID {
		t.Fatalf("GetStorageVault: %+v err=%v", got, err)
	}
	list, err := e.svc.ListStorageVaults(e.ctx, e.admin)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListStorageVaults: len=%d err=%v", len(list), err)
	}
	if _, err := e.svc.CreateStorageVault(e.ctx, id1, core.StorageVaultInput{Name: "nope"}); err == nil {
		t.Fatal("non-admin created a vault")
	}
	if _, err := e.svc.ListStorageVaults(e.ctx, id1); err == nil {
		t.Fatal("non-admin listed vaults")
	}
	if _, err := e.svc.GetStorageVault(e.ctx, id1, v.ID); err == nil {
		t.Fatal("non-admin got vault")
	}
	if _, err := e.svc.UpdateStorageVault(e.ctx, id1, v.ID, core.StorageVaultInput{Name: "x"}); err == nil {
		t.Fatal("non-admin updated vault")
	}
	if err := e.svc.DeleteStorageVault(e.ctx, id1, v.ID); err == nil {
		t.Fatal("non-admin deleted vault")
	}
	if _, err := e.svc.GetStorageVault(e.ctx, e.admin, "vault-missing"); err == nil {
		t.Fatal("GetStorageVault unknown id succeeded")
	}
}

func TestStorageVaultClientIsolationAndAssignment(t *testing.T) {
	e := newTestEnv(t)
	c1, id1, _ := e.createClient("alpha", allowAllPolicy())
	c2, id2, _ := e.createClient("beta", allowAllPolicy())
	c3, id3, _ := e.createClient("gamma", allowAllPolicy())

	shared, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Shared", ClientIDs: vaultSlice(c1.ID, c2.ID)})
	if err != nil {
		t.Fatalf("create shared vault: %v", err)
	}
	for _, id := range []core.Identity{id1, id2} {
		vaults, err := e.svc.ClientStorageVaults(e.ctx, id)
		if err != nil {
			t.Fatalf("ClientStorageVaults: %v", err)
		}
		if len(vaults) != 1 || vaults[0].ID != shared.ID {
			t.Fatalf("assigned client sees %+v", vaults)
		}
		if vaults[0].Folder != "" || len(vaults[0].ClientIDs) != 0 || len(vaults[0].ClientNames) != 0 {
			t.Fatalf("client view leaked admin fields: %+v", vaults[0])
		}
	}

	vaults3, err := e.svc.ClientStorageVaults(e.ctx, id3)
	if err != nil || len(vaults3) != 0 {
		t.Fatalf("unassigned client vaults=%+v err=%v", vaults3, err)
	}
	_, err = e.svc.ClientStorageInfo(e.ctx, id3, shared.ID)
	vaultWantErr(t, err, "not assigned")
	_, err = e.svc.ClientStorageWrite(e.ctx, id3, shared.ID, "x.txt", []byte("x"), false, 0)
	vaultWantErr(t, err, "not assigned")
	_, err = e.svc.ClientStorageRead(e.ctx, id3, "", "x.txt", 0, 0)
	vaultWantErr(t, err, "no storage vault assigned")

	// Separate vaults per client after detaching beta from the shared vault.
	if _, err := e.svc.UpdateStorageVault(e.ctx, e.admin, shared.ID, core.StorageVaultInput{ClientIDs: vaultSlice(c1.ID)}); err != nil {
		t.Fatalf("detach c2: %v", err)
	}
	other, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Beta only", ClientIDs: vaultSlice(c2.ID)})
	if err != nil {
		t.Fatalf("create beta vault: %v", err)
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id1, "", "a.txt", []byte("one"), false, 0); err != nil {
		t.Fatalf("c1 implicit vault write: %v", err)
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id2, "", "b.txt", []byte("two"), false, 0); err != nil {
		t.Fatalf("c2 implicit vault write: %v", err)
	}
	if _, err := e.svc.ClientStorageRead(e.ctx, id1, other.ID, "b.txt", 0, 0); err == nil || !strings.Contains(err.Error(), "not assigned") {
		t.Fatalf("c1 read from c2 vault: err=%v", err)
	}
	if got, err := e.svc.ClientStorageRead(e.ctx, id2, "", "b.txt", 0, 0); err != nil || got.Content != "two" {
		t.Fatalf("c2 read own vault: %+v err=%v", got, err)
	}
	if got, err := e.svc.ClientStorageRead(e.ctx, id1, "", "a.txt", 0, 0); err != nil || got.Content != "one" {
		t.Fatalf("c1 read own vault: %+v err=%v", got, err)
	}

	// Multiple vaults assigned to one client require an explicit vault_id.
	second, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Second", ClientIDs: vaultSlice(c1.ID)})
	if err != nil {
		t.Fatalf("create second vault: %v", err)
	}
	_, err = e.svc.ClientStorageInfo(e.ctx, id1, "")
	if err == nil || !strings.Contains(err.Error(), "multiple") || !strings.Contains(err.Error(), "vault_id") {
		t.Fatalf("implicit selection with multiple vaults: err=%v", err)
	}
	if _, err := e.svc.ClientStorageInfo(e.ctx, id1, second.ID); err != nil {
		t.Fatalf("explicit selection with multiple vaults: %v", err)
	}

	// Disabled vaults are hidden and rejected.
	if _, err := e.svc.UpdateStorageVault(e.ctx, e.admin, second.ID, core.StorageVaultInput{Enabled: vaultBool(false)}); err != nil {
		t.Fatalf("disable second: %v", err)
	}
	_, err = e.svc.ClientStorageInfo(e.ctx, id1, second.ID)
	vaultWantErr(t, err, "disabled")
	vaults1, err := e.svc.ClientStorageVaults(e.ctx, id1)
	if err != nil {
		t.Fatalf("ClientStorageVaults after disable: %v", err)
	}
	if len(vaults1) != 1 || vaults1[0].ID != shared.ID {
		t.Fatalf("disabled vault listed to client: %+v", vaults1)
	}

	// Disabled client cannot use storage.
	if _, err := e.svc.UpdateClient(e.ctx, e.admin, c3.ID, core.ClientInput{Enabled: vaultBool(false)}); err != nil {
		t.Fatalf("disable client: %v", err)
	}
	_, err = e.svc.ClientStorageVaults(e.ctx, id3)
	vaultWantErr(t, err, "disabled")

	// Administrator identities and administrator client tokens cannot use storage.
	_, err = e.svc.ClientStorageVaults(e.ctx, e.admin)
	vaultWantErr(t, err, "MCP clients only")
	adminClient, adminToken, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: "admin-storage", IsAdmin: true, Policy: allowAllPolicy()})
	if err != nil {
		t.Fatalf("create admin client: %v", err)
	}
	adminIdent, err := e.svc.AuthenticateClient(e.ctx, adminToken)
	if err != nil {
		t.Fatalf("authenticate admin client: %v", err)
	}
	_, err = e.svc.ClientStorageVaults(e.ctx, adminIdent)
	vaultWantErr(t, err, "MCP clients only")
	_, err = e.svc.ClientStorageVaults(e.ctx, core.Identity{ID: adminClient.ID, Name: adminClient.Name})
	vaultWantErr(t, err, "administrator clients")
}

func TestStorageVaultFilesRoundtrip(t *testing.T) {
	e := newTestEnv(t)
	c, id, _ := e.createClient("files", allowAllPolicy())
	v, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Files", ClientIDs: vaultSlice(c.ID)})
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	root := vaultRootPath(e, v.ID)

	mk, err := e.svc.ClientStorageMkdir(e.ctx, id, "", "docs")
	if err != nil || !mk.Created || mk.Path != "docs" {
		t.Fatalf("mkdir docs: %+v err=%v", mk, err)
	}
	mk, err = e.svc.ClientStorageMkdir(e.ctx, id, "", "docs")
	if err != nil || mk.Created {
		t.Fatalf("mkdir docs again: %+v err=%v", mk, err)
	}
	mk, err = e.svc.ClientStorageMkdir(e.ctx, id, "", "docs/sub")
	if err != nil || !mk.Created || mk.Path != "docs/sub" {
		t.Fatalf("mkdir docs/sub: %+v err=%v", mk, err)
	}
	mk, err = e.svc.ClientStorageMkdir(e.ctx, id, "", ".")
	if err != nil || mk.Created || mk.Path != "." {
		t.Fatalf("mkdir root: %+v err=%v", mk, err)
	}

	const notesContent = "  hello\nworld\n  "
	w, err := e.svc.ClientStorageWrite(e.ctx, id, "", "docs/notes.txt", []byte(notesContent), false, 0)
	if err != nil {
		t.Fatalf("write notes: %v", err)
	}
	if w.Mode != "overwrite" || w.BytesWritten != 16 || w.SizeBytes != 16 || !w.Created {
		t.Fatalf("write result mismatch: %+v", w)
	}
	if w.QuotaBytes != 10240<<20 || w.UsedBytes != 16 {
		t.Fatalf("quota/used mismatch: %+v", w)
	}
	hostData, err := os.ReadFile(filepath.Join(root, "docs", "notes.txt"))
	if err != nil || string(hostData) != notesContent {
		t.Fatalf("host file mismatch: %q err=%v", hostData, err)
	}

	r, err := e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 0, 0)
	if err != nil {
		t.Fatalf("read notes: %v", err)
	}
	if r.Content != notesContent || r.Encoding != "utf-8" || r.SizeBytes != 16 || r.BytesRead != 16 ||
		r.NextOffset != 16 || r.Truncated || r.Offset != 0 {
		t.Fatalf("read result mismatch: %+v", r)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 0, 4)
	if err != nil || r.Content != "  he" || r.BytesRead != 4 || r.NextOffset != 4 || !r.Truncated {
		t.Fatalf("read chunk 0: %+v err=%v", r, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 4, 4)
	if err != nil || r.Content != "llo\n" || r.BytesRead != 4 || r.NextOffset != 8 || !r.Truncated {
		t.Fatalf("read chunk 4: %+v err=%v", r, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 16, 4)
	if err != nil || r.Content != "" || r.BytesRead != 0 || r.NextOffset != 16 || r.Truncated {
		t.Fatalf("read at EOF: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", -1, 4)
	vaultWantErr(t, err, "offset must not be negative")

	w, err = e.svc.ClientStorageWrite(e.ctx, id, "", "docs/notes.txt", []byte("TAIL"), true, 0)
	if err != nil || w.Mode != "append" || w.SizeBytes != 20 || w.BytesWritten != 4 || w.Created {
		t.Fatalf("append: %+v err=%v", w, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 0, 0)
	if err != nil || r.Content != notesContent+"TAIL" || r.SizeBytes != 20 {
		t.Fatalf("read after append: %+v err=%v", r, err)
	}
	w, err = e.svc.ClientStorageWrite(e.ctx, id, "", "docs/notes.txt", []byte("HE"), false, 2)
	if err != nil || w.Mode != "offset" || w.SizeBytes != 20 {
		t.Fatalf("offset write: %+v err=%v", w, err)
	}
	const afterOffset = "  HEllo\nworld\n  TAIL"
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 0, 0)
	if err != nil || r.Content != afterOffset || r.SizeBytes != 20 {
		t.Fatalf("read after offset write: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "docs/notes.txt", []byte("x"), false, 1000)
	vaultWantErr(t, err, "offset exceeds current file size")
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "no-such-file.txt", []byte("x"), false, 1)
	vaultWantErr(t, err, "path not found for offset write")
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "docs/notes.txt", []byte("x"), true, 1)
	vaultWantErr(t, err, "append cannot be combined with offset")

	w, err = e.svc.ClientStorageWrite(e.ctx, id, "", "empty.txt", []byte(""), false, 0)
	if err != nil || w.BytesWritten != 0 || w.SizeBytes != 0 || !w.Created {
		t.Fatalf("write empty: %+v err=%v", w, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "empty.txt", 0, 0)
	if err != nil || r.Content != "" || r.SizeBytes != 0 || r.BytesRead != 0 || r.Truncated {
		t.Fatalf("read empty: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "docs", []byte("x"), false, 0)
	vaultWantErr(t, err, "path exists and is not a regular file")

	raw := []byte{0x00, 0xff, 0x01, 0xfe, 0x02}
	rawB64 := "AP8B/gI="
	w, err = e.svc.ClientStorageWrite(e.ctx, id, "", "bin.dat", raw, false, 0)
	if err != nil || w.BytesWritten != 5 || w.SizeBytes != 5 {
		t.Fatalf("write binary: %+v err=%v", w, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "bin.dat", 0, 0)
	if err != nil || r.Encoding != "base64" || r.Content != "" || r.ContentBase64 != rawB64 || r.BytesRead != 5 {
		t.Fatalf("read binary: %+v err=%v", r, err)
	}
	hostData, err = os.ReadFile(filepath.Join(root, "bin.dat"))
	if err != nil || !bytes.Equal(hostData, raw) {
		t.Fatalf("binary host file mismatch: %v err=%v", hostData, err)
	}

	if _, err := e.svc.ClientStorageWrite(e.ctx, id, "", "edit.txt", []byte("foo foo foo"), false, 0); err != nil {
		t.Fatalf("write edit.txt: %v", err)
	}
	ed, err := e.svc.ClientStorageEdit(e.ctx, id, "", "edit.txt", "foo", "bar", false)
	if err != nil || ed.Replacements != 1 || ed.SizeBytes != 11 {
		t.Fatalf("edit first: %+v err=%v", ed, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "edit.txt", 0, 0)
	if err != nil || r.Content != "bar foo foo" {
		t.Fatalf("read after edit first: %+v err=%v", r, err)
	}
	ed, err = e.svc.ClientStorageEdit(e.ctx, id, "", "edit.txt", "foo", "baz", true)
	if err != nil || ed.Replacements != 2 || ed.SizeBytes != 11 {
		t.Fatalf("edit all: %+v err=%v", ed, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "edit.txt", 0, 0)
	if err != nil || r.Content != "bar baz baz" {
		t.Fatalf("read after edit all: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "edit.txt", "nope", "x", false)
	vaultWantErr(t, err, "old_text not found in file")
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "edit.txt", "", "x", false)
	vaultWantErr(t, err, "old_text is required")
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "docs", "a", "b", false)
	vaultWantErr(t, err, "path is not a regular file")
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "bin.dat", "a", "b", false)
	vaultWantErr(t, err, "not valid UTF-8")

	mv, err := e.svc.ClientStorageMove(e.ctx, id, "", "docs/notes.txt", "moved/notes.txt")
	if err != nil || mv.Type != "file" || mv.SizeBytes != 20 || mv.From != "docs/notes.txt" || mv.To != "moved/notes.txt" {
		t.Fatalf("move: %+v err=%v", mv, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "moved/notes.txt", 0, 0)
	if err != nil || r.Content != afterOffset {
		t.Fatalf("read moved: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageRead(e.ctx, id, "", "docs/notes.txt", 0, 0)
	vaultWantErr(t, err, "not found")
	_, err = e.svc.ClientStorageMove(e.ctx, id, "", "moved/notes.txt", "docs")
	vaultWantErr(t, err, "destination already exists")
	_, err = e.svc.ClientStorageMove(e.ctx, id, "", "docs", "docs/sub/inner")
	vaultWantErr(t, err, "cannot move a directory into itself")
	_, err = e.svc.ClientStorageMove(e.ctx, id, "", ".", "other")
	vaultWantErr(t, err, "cannot move the vault root")

	if _, err := e.svc.ClientStorageWrite(e.ctx, id, "", "docs/sub/a.txt", []byte("abc"), false, 0); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id, "", "docs/ReadMe.txt", []byte("readme"), false, 0); err != nil {
		t.Fatalf("write ReadMe.txt: %v", err)
	}

	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("top secret"), 0o644); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden"), 0o644); err != nil {
		t.Fatalf("write hidden file: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}

	lst, err := e.svc.ClientStorageList(e.ctx, id, "", "", 200, false)
	if err != nil {
		t.Fatalf("list root: %v", err)
	}
	if lst.Path != "." || lst.Recursive || lst.Truncated {
		t.Fatalf("list root metadata mismatch: %+v", lst)
	}
	lm := vaultEntryMap(lst.Entries)
	for _, want := range []string{"docs", "moved", "edit.txt", "empty.txt", "bin.dat"} {
		if _, ok := lm[want]; !ok {
			t.Fatalf("list root missing %q: %+v", want, lst.Entries)
		}
	}
	if _, ok := lm["docs/ReadMe.txt"]; ok {
		t.Fatalf("non-recursive list included nested path: %+v", lst.Entries)
	}
	if _, ok := lm[".secret"]; ok {
		t.Fatalf("list exposed hidden file: %+v", lst.Entries)
	}
	if _, ok := lm["escape.txt"]; ok {
		t.Fatalf("list exposed symlink: %+v", lst.Entries)
	}
	if lm["docs"].Type != "dir" || lm["edit.txt"].Type != "file" || lm["edit.txt"].SizeBytes != 11 {
		t.Fatalf("list entry types/sizes mismatch: %+v", lm)
	}
	if lst.Count != len(lst.Entries) || len(lst.Entries) != 5 {
		t.Fatalf("list count mismatch: count=%d entries=%d", lst.Count, len(lst.Entries))
	}

	lst, err = e.svc.ClientStorageList(e.ctx, id, "", "docs", 200, false)
	if err != nil {
		t.Fatalf("list docs: %v", err)
	}
	lm = vaultEntryMap(lst.Entries)
	if _, ok := lm["docs/ReadMe.txt"]; !ok {
		t.Fatalf("list docs missing ReadMe: %+v", lst.Entries)
	}
	if _, ok := lm["docs/sub"]; !ok || lm["docs/sub"].Type != "dir" {
		t.Fatalf("list docs missing sub: %+v", lst.Entries)
	}
	if len(lst.Entries) != 2 {
		t.Fatalf("list docs entries = %d, want 2", len(lst.Entries))
	}

	lst, err = e.svc.ClientStorageList(e.ctx, id, "", "", 200, true)
	if err != nil {
		t.Fatalf("list recursive: %v", err)
	}
	if !lst.Recursive || len(lst.Entries) != 9 {
		t.Fatalf("recursive list mismatch: recursive=%v entries=%d %+v", lst.Recursive, len(lst.Entries), lst.Entries)
	}
	lm = vaultEntryMap(lst.Entries)
	for _, want := range []string{"docs", "docs/ReadMe.txt", "docs/sub", "docs/sub/a.txt", "moved", "moved/notes.txt", "edit.txt", "empty.txt", "bin.dat"} {
		if _, ok := lm[want]; !ok {
			t.Fatalf("recursive list missing %q: %+v", want, lst.Entries)
		}
	}
	if _, ok := lm[".secret"]; ok {
		t.Fatalf("recursive list exposed hidden file: %+v", lst.Entries)
	}
	if _, ok := lm["escape.txt"]; ok {
		t.Fatalf("recursive list exposed symlink: %+v", lst.Entries)
	}

	lst, err = e.svc.ClientStorageList(e.ctx, id, "", "", 1, true)
	if err != nil || lst.Count != 1 || !lst.Truncated || len(lst.Entries) != 1 {
		t.Fatalf("list limit 1: %+v err=%v", lst, err)
	}
	_, err = e.svc.ClientStorageList(e.ctx, id, "", "edit.txt", 200, false)
	vaultWantErr(t, err, "path is not a directory")

	st, err := e.svc.ClientStorageStat(e.ctx, id, "", "edit.txt")
	if err != nil || st.Type != "file" || st.Name != "edit.txt" || st.SizeBytes != 11 || st.IsDir {
		t.Fatalf("stat edit.txt: %+v err=%v", st, err)
	}
	st, err = e.svc.ClientStorageStat(e.ctx, id, "", "docs")
	if err != nil || st.Type != "dir" || !st.IsDir || st.SizeBytes != 9 || st.Name != "docs" {
		t.Fatalf("stat docs: %+v err=%v", st, err)
	}
	st, err = e.svc.ClientStorageStat(e.ctx, id, "", ".")
	if err != nil || st.Path != "." || st.Name != "." || st.Type != "dir" || !st.IsDir || st.SizeBytes <= 0 {
		t.Fatalf("stat root: %+v err=%v", st, err)
	}

	sr, err := e.svc.ClientStorageSearch(e.ctx, id, "", "README", "", 50)
	if err != nil || sr.Count != 1 || len(sr.Entries) != 1 || sr.Entries[0].Path != "docs/ReadMe.txt" {
		t.Fatalf("search README: %+v err=%v", sr, err)
	}
	sr, err = e.svc.ClientStorageSearch(e.ctx, id, "", "NOTES", "", 50)
	if err != nil || sr.Count != 1 || sr.Entries[0].Path != "moved/notes.txt" {
		t.Fatalf("search NOTES: %+v err=%v", sr, err)
	}
	sr, err = e.svc.ClientStorageSearch(e.ctx, id, "", "sub", "", 50)
	if err != nil || sr.Count != 1 || sr.Entries[0].Path != "docs/sub/a.txt" {
		t.Fatalf("search sub: %+v err=%v", sr, err)
	}
	sr, err = e.svc.ClientStorageSearch(e.ctx, id, "", "readme", "docs", 50)
	if err != nil || sr.Path != "docs" || sr.Count != 1 || sr.Entries[0].Path != "docs/ReadMe.txt" {
		t.Fatalf("search scoped docs: %+v err=%v", sr, err)
	}
	sr, err = e.svc.ClientStorageSearch(e.ctx, id, "", "readme", "moved", 50)
	if err != nil || sr.Count != 0 {
		t.Fatalf("search scoped moved: %+v err=%v", sr, err)
	}
	_, err = e.svc.ClientStorageSearch(e.ctx, id, "", "readme", "edit.txt", 50)
	vaultWantErr(t, err, "path is not a directory")
	_, err = e.svc.ClientStorageSearch(e.ctx, id, "", "  ", "", 50)
	vaultWantErr(t, err, "query is required")
	sr, err = e.svc.ClientStorageSearch(e.ctx, id, "", "e", "", 1)
	if err != nil || sr.Count != 1 || !sr.Truncated {
		t.Fatalf("search limited: %+v err=%v", sr, err)
	}

	del, err := e.svc.ClientStorageDelete(e.ctx, id, "", "empty.txt", false)
	if err != nil || del.Type != "file" || del.FreedBytes != 0 {
		t.Fatalf("delete empty.txt: %+v err=%v", del, err)
	}
	_, err = e.svc.ClientStorageStat(e.ctx, id, "", "empty.txt")
	vaultWantErr(t, err, "not found")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "docs", false)
	vaultWantErr(t, err, "directory is not empty")
	del, err = e.svc.ClientStorageDelete(e.ctx, id, "", "docs", true)
	if err != nil || del.Type != "dir" || !del.Recursive || del.FreedBytes != 9 {
		t.Fatalf("delete docs recursive: %+v err=%v", del, err)
	}
	_, err = e.svc.ClientStorageStat(e.ctx, id, "", "docs")
	vaultWantErr(t, err, "not found")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", ".", false)
	vaultWantErr(t, err, "cannot delete the vault root")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "", false)
	vaultWantErr(t, err, "cannot delete the vault root")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "missing.txt", false)
	vaultWantErr(t, err, "not found")

	if err := os.WriteFile(filepath.Join(root, "host.txt"), []byte("host content"), 0o644); err != nil {
		t.Fatalf("host drop file: %v", err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "host.txt", 0, 0)
	if err != nil || r.Content != "host content" || r.SizeBytes != 12 {
		t.Fatalf("read host file: %+v err=%v", r, err)
	}
	st, err = e.svc.ClientStorageStat(e.ctx, id, "", "host.txt")
	if err != nil || st.SizeBytes != 12 {
		t.Fatalf("stat host file: %+v err=%v", st, err)
	}
	info, err := e.svc.ClientStorageInfo(e.ctx, id, "")
	if err != nil || info.UsedBytes < 12 || info.LastAccessAt <= 0 {
		t.Fatalf("info with host file: %+v err=%v", info, err)
	}
	if err := os.WriteFile(filepath.Join(root, "host.txt"), []byte("host v2"), 0o644); err != nil {
		t.Fatalf("host update file: %v", err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id, "", "host.txt", 0, 0)
	if err != nil || r.Content != "host v2" {
		t.Fatalf("read updated host file: %+v err=%v", r, err)
	}
}

func TestStorageVaultPathSafetyAndSymlinks(t *testing.T) {
	e := newTestEnv(t)
	c, id, _ := e.createClient("safety", allowAllPolicy())
	v, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Safety", ClientIDs: vaultSlice(c.ID)})
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	root := vaultRootPath(e, v.ID)

	badPaths := []struct {
		name string
		path string
		want string
	}{
		{"parent traversal", "../escape.txt", "path traversal is not allowed"},
		{"embedded traversal", "a/../b.txt", "path traversal is not allowed"},
		{"absolute", "/etc/passwd", "absolute paths are not allowed"},
		{"backslash", "a\\b.txt", "invalid path"},
		{"nested hidden", "a/.hidden", "hidden files and directories are not accessible"},
		{"hidden root", ".secret", "hidden files and directories are not accessible"},
		{"too long", strings.Repeat("a", 1100), "path too long"},
		{"nul byte", "bad\x00name", "invalid path"},
	}
	for _, tc := range badPaths {
		_, err := e.svc.ClientStorageWrite(e.ctx, id, "", tc.path, []byte("x"), false, 0)
		vaultWantErr(t, err, tc.want)
		_, err = e.svc.ClientStorageRead(e.ctx, id, "", tc.path, 0, 0)
		vaultWantErr(t, err, tc.want)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "", []byte("x"), false, 0)
	vaultWantErr(t, err, "a file path is required")
	_, err = e.svc.ClientStorageMkdir(e.ctx, id, "", "../evil")
	vaultWantErr(t, err, "path traversal is not allowed")
	_, err = e.svc.ClientStorageMkdir(e.ctx, id, "", ".evil")
	vaultWantErr(t, err, "hidden files and directories are not accessible")
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "../x", "a", "b", false)
	vaultWantErr(t, err, "path traversal is not allowed")
	_, err = e.svc.ClientStorageSearch(e.ctx, id, "", "x", "../", 10)
	vaultWantErr(t, err, "path traversal is not allowed")
	_, err = e.svc.ClientStorageMove(e.ctx, id, "", "ok.txt", "../out.txt")
	vaultWantErr(t, err, "path traversal is not allowed")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "../x", false)
	vaultWantErr(t, err, "path traversal is not allowed")

	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("top secret"), 0o644); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	outsideDir := filepath.Join(outside, "outside-dir")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatalf("mkdir outside dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "inside.txt"), []byte("outside dir"), 0o644); err != nil {
		t.Fatalf("write outside dir file: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(root, "link.txt")); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}

	_, err = e.svc.ClientStorageRead(e.ctx, id, "", "link.txt", 0, 0)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageRead(e.ctx, id, "", "linkdir/inside.txt", 0, 0)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "link.txt", []byte("x"), false, 0)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "linkdir/inside/new.txt", []byte("x"), false, 0)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageEdit(e.ctx, id, "", "link.txt", "a", "b", false)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageStat(e.ctx, id, "", "link.txt")
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageMkdir(e.ctx, id, "", "linkdir/sub")
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageMove(e.ctx, id, "", "linkdir/inside.txt", "moved.txt")
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "link.txt", false)
	vaultWantErr(t, err, "symlink")
	_, err = e.svc.ClientStorageDelete(e.ctx, id, "", "linkdir", false)
	vaultWantErr(t, err, "symlink")

	if data, err := os.ReadFile(outsideFile); err != nil || string(data) != "top secret" {
		t.Fatalf("outside file changed: %q err=%v", data, err)
	}
	if entries, err := os.ReadDir(outsideDir); err != nil || len(entries) != 1 || entries[0].Name() != "inside.txt" {
		t.Fatalf("outside dir changed: %v err=%v", entries, err)
	}
	if data, err := os.ReadFile(filepath.Join(outsideDir, "inside.txt")); err != nil || string(data) != "outside dir" {
		t.Fatalf("outside dir file changed: %q err=%v", data, err)
	}

	lst, err := e.svc.ClientStorageList(e.ctx, id, "", "", 200, true)
	if err != nil || len(lst.Entries) != 0 {
		t.Fatalf("list should skip symlinks: %+v err=%v", lst, err)
	}
	sr, err := e.svc.ClientStorageSearch(e.ctx, id, "", "inside", "", 50)
	if err != nil || sr.Count != 0 {
		t.Fatalf("search should skip symlinks: %+v err=%v", sr, err)
	}

	// A symlink swapped in place of the vault root must be rejected everywhere.
	escapeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(escapeDir, "secret.txt"), []byte("outside top secret"), 0o644); err != nil {
		t.Fatalf("write escape dir file: %v", err)
	}
	rootReal := root + "-real"
	if err := os.Rename(root, rootReal); err != nil {
		t.Fatalf("rename vault root: %v", err)
	}
	if err := os.Symlink(escapeDir, root); err != nil {
		t.Fatalf("symlink vault root: %v", err)
	}
	_, err = e.svc.ClientStorageRead(e.ctx, id, "", "secret.txt", 0, 0)
	vaultWantErr(t, err, "cannot be")
	_, err = e.svc.ClientStorageWrite(e.ctx, id, "", "new.txt", []byte("x"), false, 0)
	vaultWantErr(t, err, "cannot be")
	_, err = e.svc.GetStorageVault(e.ctx, e.admin, v.ID)
	vaultWantErr(t, err, "cannot be")
	err = e.svc.DeleteStorageVault(e.ctx, e.admin, v.ID)
	vaultWantErr(t, err, "cannot be")
	if entries, err := os.ReadDir(escapeDir); err != nil || len(entries) != 1 || entries[0].Name() != "secret.txt" {
		t.Fatalf("escape dir was modified: %v err=%v", entries, err)
	}
	if data, err := os.ReadFile(filepath.Join(escapeDir, "secret.txt")); err != nil || string(data) != "outside top secret" {
		t.Fatalf("escape dir file changed: %q err=%v", data, err)
	}

	if err := os.Remove(root); err != nil {
		t.Fatalf("remove root symlink: %v", err)
	}
	if err := os.Rename(rootReal, root); err != nil {
		t.Fatalf("restore vault root: %v", err)
	}
	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, v.ID); err != nil {
		t.Fatalf("delete restored vault: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("vault folder still exists: %v", err)
	}
	if data, err := os.ReadFile(outsideFile); err != nil || string(data) != "top secret" {
		t.Fatalf("outside file changed after delete: %q err=%v", data, err)
	}
	if entries, err := os.ReadDir(outsideDir); err != nil || len(entries) != 1 || entries[0].Name() != "inside.txt" {
		t.Fatalf("outside dir changed after delete: %v err=%v", entries, err)
	}
}

func TestStorageVaultQuotaAndHostFiles(t *testing.T) {
	e := newTestEnv(t)
	c1, id1, _ := e.createClient("quota-one", allowAllPolicy())
	c2, id2, _ := e.createClient("quota-two", allowAllPolicy())

	q := int64(1) << 20
	v1, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "One MiB", QuotaMB: vaultI64(1), ClientIDs: vaultSlice(c1.ID)})
	if err != nil {
		t.Fatalf("create vault 1: %v", err)
	}
	root1 := vaultRootPath(e, v1.ID)

	tooBig := bytes.Repeat([]byte("a"), int(q)+1)
	_, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "big.txt", tooBig, false, 0)
	vaultWantErr(t, err, "write exceeds storage vault quota")
	_, err = e.svc.ClientStorageStat(e.ctx, id1, "", "big.txt")
	vaultWantErr(t, err, "not found")
	if _, err := os.Stat(filepath.Join(root1, "big.txt")); !os.IsNotExist(err) {
		t.Fatalf("rejected write left a file: %v", err)
	}

	chunk := bytes.Repeat([]byte("b"), 600*1024)
	w, err := e.svc.ClientStorageWrite(e.ctx, id1, "", "chunk.bin", chunk, false, 0)
	if err != nil || w.BytesWritten != 614400 || w.SizeBytes != 614400 || w.UsedBytes != 614400 || w.QuotaBytes != q {
		t.Fatalf("write chunk: %+v err=%v", w, err)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "chunk.bin", chunk, true, 0)
	vaultWantErr(t, err, "write exceeds storage vault quota")
	st, err := e.svc.ClientStorageStat(e.ctx, id1, "", "chunk.bin")
	if err != nil || st.SizeBytes != 614400 {
		t.Fatalf("chunk changed after rejected append: %+v err=%v", st, err)
	}
	del, err := e.svc.ClientStorageDelete(e.ctx, id1, "", "chunk.bin", false)
	if err != nil || del.FreedBytes != 614400 || del.UsedBytes != 0 {
		t.Fatalf("delete chunk: %+v err=%v", del, err)
	}

	fillSize := q - 5
	fill := bytes.Repeat([]byte("c"), int(fillSize))
	w, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "fill.bin", fill, false, 0)
	if err != nil || w.UsedBytes != fillSize || w.SizeBytes != fillSize {
		t.Fatalf("write fill: %+v err=%v", w, err)
	}
	w, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "fill.bin", []byte("Z"), false, 1)
	if err != nil || w.Mode != "offset" || w.SizeBytes != fillSize || w.UsedBytes != fillSize {
		t.Fatalf("same-size offset write: %+v err=%v", w, err)
	}
	r, err := e.svc.ClientStorageRead(e.ctx, id1, "", "fill.bin", 0, 4)
	if err != nil || r.Content != "cZcc" {
		t.Fatalf("read after same-size offset write: %+v err=%v", r, err)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "fill.bin", []byte("0123456789"), false, fillSize)
	vaultWantErr(t, err, "write exceeds storage vault quota")
	st, err = e.svc.ClientStorageStat(e.ctx, id1, "", "fill.bin")
	if err != nil || st.SizeBytes != fillSize {
		t.Fatalf("fill changed after rejected offset write: %+v err=%v", st, err)
	}
	del, err = e.svc.ClientStorageDelete(e.ctx, id1, "", "fill.bin", false)
	if err != nil || del.UsedBytes != 0 {
		t.Fatalf("delete fill: %+v err=%v", del, err)
	}

	v2, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Two", QuotaMB: vaultI64(1), ClientIDs: vaultSlice(c2.ID)})
	if err != nil {
		t.Fatalf("create vault 2: %v", err)
	}
	root2 := vaultRootPath(e, v2.ID)
	if _, err := e.svc.ClientStorageWrite(e.ctx, id2, "", "note.txt", bytes.Repeat([]byte("A"), 100), false, 0); err != nil {
		t.Fatalf("write note: %v", err)
	}
	_, err = e.svc.ClientStorageEdit(e.ctx, id2, "", "note.txt", "A", strings.Repeat("B", int(q)+5), false)
	vaultWantErr(t, err, "write exceeds storage vault quota")
	if data, err := os.ReadFile(filepath.Join(root2, "note.txt")); err != nil || len(data) != 100 {
		t.Fatalf("note changed after rejected edit: len=%d err=%v", len(data), err)
	}
	ed, err := e.svc.ClientStorageEdit(e.ctx, id2, "", "note.txt", "A", "Z", false)
	if err != nil || ed.Replacements != 1 || ed.SizeBytes != 100 || ed.QuotaBytes != q {
		t.Fatalf("edit note: %+v err=%v", ed, err)
	}
	r, err = e.svc.ClientStorageRead(e.ctx, id2, "", "note.txt", 0, 1)
	if err != nil || r.Content != "Z" {
		t.Fatalf("read note prefix: %+v err=%v", r, err)
	}

	// Host-placed files count against the quota and are visible to the client.
	hostData := bytes.Repeat([]byte("h"), int(q))
	if err := os.WriteFile(filepath.Join(root1, "host.bin"), hostData, 0o644); err != nil {
		t.Fatalf("host write: %v", err)
	}
	info, err := e.svc.ClientStorageInfo(e.ctx, id1, "")
	if err != nil || info.UsedBytes != q || info.AvailableBytes != 0 {
		t.Fatalf("info at quota: %+v err=%v", info, err)
	}
	st, err = e.svc.ClientStorageStat(e.ctx, id1, "", "host.bin")
	if err != nil || st.SizeBytes != q {
		t.Fatalf("stat host.bin: %+v err=%v", st, err)
	}
	_, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "one.txt", []byte("x"), false, 0)
	vaultWantErr(t, err, "write exceeds storage vault quota")
	if err := os.Remove(filepath.Join(root1, "host.bin")); err != nil {
		t.Fatalf("host remove: %v", err)
	}
	info, err = e.svc.ClientStorageInfo(e.ctx, id1, "")
	if err != nil || info.UsedBytes != 0 || info.AvailableBytes != q {
		t.Fatalf("info after host remove: %+v err=%v", info, err)
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id1, "", "small.txt", []byte("x"), false, 0); err != nil {
		t.Fatalf("write small: %v", err)
	}
	upd, err := e.svc.UpdateStorageVault(e.ctx, e.admin, v1.ID, core.StorageVaultInput{QuotaMB: vaultI64(2)})
	if err != nil || upd.QuotaBytes != 2<<20 || upd.QuotaMB != 2 {
		t.Fatalf("update quota: %+v err=%v", upd, err)
	}
	medium := bytes.Repeat([]byte("z"), 1572864)
	w, err = e.svc.ClientStorageWrite(e.ctx, id1, "", "medium.bin", medium, false, 0)
	if err != nil || w.QuotaBytes != 2<<20 || w.UsedBytes != 1572865 {
		t.Fatalf("write medium: %+v err=%v", w, err)
	}
}

func TestStorageVaultLogsAndRetention(t *testing.T) {
	e := newTestEnv(t)
	c, id, _ := e.createClient("logs-client", allowAllPolicy())
	strangerClient, stranger, _ := e.createClient("logs-stranger", allowAllPolicy())
	v, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Logs", ClientIDs: vaultSlice(c.ID)})
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	if v.LogRetentionDays != 14 {
		t.Fatalf("default retention = %d, want 14", v.LogRetentionDays)
	}

	if _, err := e.svc.ClientStorageMkdir(e.ctx, id, "", "docs"); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id, "", "docs/a.txt", []byte("hello"), false, 0); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if _, err := e.svc.ClientStorageRead(e.ctx, id, "", "docs/a.txt", 0, 0); err != nil {
		t.Fatalf("read a.txt: %v", err)
	}
	if _, err := e.svc.ClientStorageRead(e.ctx, id, "", "docs/missing.txt", 0, 0); err == nil {
		t.Fatal("read missing file succeeded")
	}
	if _, err := e.svc.ClientStorageWrite(e.ctx, id, "", "../bad.txt", []byte("x"), false, 0); err == nil {
		t.Fatal("write traversal path succeeded")
	}
	if _, err := e.svc.ClientStorageRead(e.ctx, stranger, v.ID, "docs/a.txt", 0, 0); err == nil {
		t.Fatal("unassigned stranger read succeeded")
	}
	if _, err := e.svc.ClientStorageVaults(e.ctx, id); err != nil {
		t.Fatalf("ClientStorageVaults: %v", err)
	}

	logs, eff, ret, err := e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 0, 0)
	if err != nil {
		t.Fatalf("StorageVaultLogs: %v", err)
	}
	if eff != 14 || ret != 14 {
		t.Fatalf("effective/retention = %d/%d, want 14/14", eff, ret)
	}
	if len(logs) == 0 {
		t.Fatal("expected access logs")
	}
	for i := 0; i+1 < len(logs); i++ {
		if logs[i].TS < logs[i+1].TS || (logs[i].TS == logs[i+1].TS && logs[i].ID <= logs[i+1].ID) {
			t.Fatalf("logs not ordered newest-first at %d: %+v then %+v", i, logs[i], logs[i+1])
		}
	}
	var writeOK, deniedOK, victimOK, listOK bool
	errorLogs := 0
	for _, lg := range logs {
		if lg.Operation == "storage.write" && lg.Result == "ok" && lg.Path == "docs/a.txt" && lg.Bytes == 5 && lg.ClientName == "logs-client" {
			writeOK = true
		}
		if lg.Result == "denied" && lg.ClientID == strangerClient.ID && lg.ClientName == "logs-stranger" && lg.Error != "" {
			deniedOK = true
		}
		if lg.Result == "error" && lg.Error != "" {
			errorLogs++
			if lg.Operation != "" {
				victimOK = true
			}
		}
		if lg.Operation == "storage.list_vaults" && lg.Result == "ok" && lg.ClientID == id.ID {
			listOK = true
		}
	}
	if !writeOK || !deniedOK || !victimOK || errorLogs < 2 {
		t.Fatalf("missing expected logs: writeOK=%v deniedOK=%v victimOK=%v errorLogs=%d logs=%+v",
			writeOK, deniedOK, victimOK, errorLogs, logs)
	}
	if !listOK {
		t.Fatalf("missing storage.list_vaults log: %+v", logs)
	}
	got, err := e.svc.GetStorageVault(e.ctx, e.admin, v.ID)
	if err != nil || got.LastAccessAt <= 0 || got.LastAccessAt != logs[0].TS {
		t.Fatalf("LastAccessAt=%d want %d err=%v", got.LastAccessAt, logs[0].TS, err)
	}

	_, eff, ret, err = e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 7, 0)
	if err != nil || eff != 7 || ret != 14 {
		t.Fatalf("days=7: eff=%d ret=%d err=%v", eff, ret, err)
	}
	_, eff, ret, err = e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 365, 0)
	if err != nil || eff != 14 || ret != 14 {
		t.Fatalf("days=365: eff=%d ret=%d err=%v", eff, ret, err)
	}
	_, eff, ret, err = e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, -3, 0)
	if err != nil || eff != 14 || ret != 14 {
		t.Fatalf("days=-3: eff=%d ret=%d err=%v", eff, ret, err)
	}
	limited, _, _, err := e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 0, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit 1: len=%d err=%v", len(limited), err)
	}
	maxed, _, _, err := e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 0, 5000)
	if err != nil || len(maxed) > 1000 {
		t.Fatalf("limit 5000: len=%d err=%v", len(maxed), err)
	}

	// Old rows survive within the retention window and are pruned once it shrinks.
	oldTS := time.Now().Unix() - 3*86400
	if _, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO storage_access_log(vault_id, client_id, ts, operation, path, bytes, result, error)
		 VALUES(?,?,?,?,?,?,?,?)`,
		v.ID, id.ID, oldTS, "storage.read", "old.txt", 0, "ok", ""); err != nil {
		t.Fatalf("insert old log: %v", err)
	}
	logs1, _, _, err := e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 1, 0)
	if err != nil {
		t.Fatalf("StorageVaultLogs days=1: %v", err)
	}
	for _, lg := range logs1 {
		if lg.Path == "old.txt" {
			t.Fatalf("old log returned within days=1: %+v", lg)
		}
	}
	if n := vaultDBCount(t, e, `SELECT COUNT(*) FROM storage_access_log WHERE vault_id=? AND path='old.txt'`, v.ID); n != 1 {
		t.Fatalf("old log rows = %d, want 1 before retention shrink", n)
	}

	upd, err := e.svc.UpdateStorageVault(e.ctx, e.admin, v.ID, core.StorageVaultInput{LogRetentionDays: vaultInt(1)})
	if err != nil || upd.LogRetentionDays != 1 {
		t.Fatalf("update retention: %+v err=%v", upd, err)
	}
	logs2, eff, ret, err := e.svc.StorageVaultLogs(e.ctx, e.admin, v.ID, 0, 0)
	if err != nil || eff != 1 || ret != 1 {
		t.Fatalf("after retention shrink: eff=%d ret=%d err=%v", eff, ret, err)
	}
	for _, lg := range logs2 {
		if lg.Path == "old.txt" {
			t.Fatalf("pruned old row returned: %+v", lg)
		}
	}
	if n := vaultDBCount(t, e, `SELECT COUNT(*) FROM storage_access_log WHERE vault_id=? AND path='old.txt'`, v.ID); n != 0 {
		t.Fatalf("old log rows = %d, want 0 after retention shrink", n)
	}
	if len(logs2) == 0 {
		t.Fatal("recent logs missing after prune")
	}

	if _, _, _, err := e.svc.StorageVaultLogs(e.ctx, id, v.ID, 0, 0); err == nil {
		t.Fatal("non-admin read vault logs")
	}
	if _, _, _, err := e.svc.StorageVaultLogs(e.ctx, e.admin, "vault-missing", 0, 0); err == nil {
		t.Fatal("logs for unknown vault succeeded")
	}
}

func TestStorageVaultDeleteAndCleanup(t *testing.T) {
	e := newTestEnv(t)
	cli, idCli, _ := e.createClient("cleanup-cli", allowAllPolicy())
	cl2, idCl2, _ := e.createClient("cleanup-cl2", allowAllPolicy())

	v, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Cleanup", ClientIDs: vaultSlice(cli.ID, cl2.ID)})
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	root := vaultRootPath(e, v.ID)
	if _, err := e.svc.ClientStorageWrite(e.ctx, idCli, "", "keep.txt", []byte("keep"), false, 0); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}

	if err := e.svc.DeleteClient(e.ctx, e.admin, cli.ID); err != nil {
		t.Fatalf("DeleteClient: %v", err)
	}
	got, err := e.svc.GetStorageVault(e.ctx, e.admin, v.ID)
	if err != nil || len(got.ClientIDs) != 1 || got.ClientIDs[0] != cl2.ID {
		t.Fatalf("vault after client delete: %+v err=%v", got, err)
	}
	if _, err := e.svc.ClientStorageVaults(e.ctx, idCli); err == nil {
		t.Fatal("deleted client still used storage")
	}
	r, err := e.svc.ClientStorageRead(e.ctx, idCl2, "", "keep.txt", 0, 0)
	if err != nil || r.Content != "keep" {
		t.Fatalf("remaining client read: %+v err=%v", r, err)
	}

	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, v.ID); err != nil {
		t.Fatalf("DeleteStorageVault: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("vault folder still exists: %v", err)
	}
	if _, err := e.svc.GetStorageVault(e.ctx, e.admin, v.ID); err == nil {
		t.Fatal("GetStorageVault after delete succeeded")
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM storage_access_log WHERE vault_id=?`,
		`SELECT COUNT(*) FROM storage_vault_clients WHERE vault_id=?`,
		`SELECT COUNT(*) FROM storage_vaults WHERE id=?`,
	} {
		if n := vaultDBCount(t, e, q, v.ID); n != 0 {
			t.Fatalf("rows left for query %q: %d", q, n)
		}
	}
	if vaults, err := e.svc.ClientStorageVaults(e.ctx, idCl2); err != nil || len(vaults) != 0 {
		t.Fatalf("client vaults after delete: %+v err=%v", vaults, err)
	}

	// Missing folder still deletes cleanly.
	missing, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Missing folder", ClientIDs: vaultSlice(cl2.ID)})
	if err != nil {
		t.Fatalf("create missing-folder vault: %v", err)
	}
	missingRoot := vaultRootPath(e, missing.ID)
	if err := os.RemoveAll(missingRoot); err != nil {
		t.Fatalf("remove vault folder: %v", err)
	}
	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, missing.ID); err != nil {
		t.Fatalf("delete missing-folder vault: %v", err)
	}
	if _, err := e.svc.GetStorageVault(e.ctx, e.admin, missing.ID); err == nil {
		t.Fatal("GetStorageVault missing folder after delete succeeded")
	}

	// A symlink inside the vault must not cause outside files to be deleted.
	symVault, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Symlink escape", ClientIDs: vaultSlice(cl2.ID)})
	if err != nil {
		t.Fatalf("create symlink vault: %v", err)
	}
	symRoot := vaultRootPath(e, symVault.ID)
	outsideKeepDir := t.TempDir()
	outsideKeep := filepath.Join(outsideKeepDir, "keep.txt")
	if err := os.WriteFile(outsideKeep, []byte("outside keep"), 0o644); err != nil {
		t.Fatalf("write outside keep: %v", err)
	}
	if err := os.Symlink(outsideKeepDir, filepath.Join(symRoot, "escape")); err != nil {
		t.Fatalf("symlink escape dir: %v", err)
	}
	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, symVault.ID); err != nil {
		t.Fatalf("delete symlink vault: %v", err)
	}
	if data, err := os.ReadFile(outsideKeep); err != nil || string(data) != "outside keep" {
		t.Fatalf("outside keep file changed: %q err=%v", data, err)
	}

	// A symlink swapped in for the vault root blocks deletion until restored.
	rootSwap, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Root swap", ClientIDs: vaultSlice(cl2.ID)})
	if err != nil {
		t.Fatalf("create root-swap vault: %v", err)
	}
	swapRoot := vaultRootPath(e, rootSwap.ID)
	outsideRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideRoot, "secret.txt"), []byte("do not delete"), 0o644); err != nil {
		t.Fatalf("write outside root file: %v", err)
	}
	swapReal := swapRoot + "-real"
	if err := os.Rename(swapRoot, swapReal); err != nil {
		t.Fatalf("rename swap root: %v", err)
	}
	if err := os.Symlink(outsideRoot, swapRoot); err != nil {
		t.Fatalf("symlink swap root: %v", err)
	}
	err = e.svc.DeleteStorageVault(e.ctx, e.admin, rootSwap.ID)
	vaultWantErr(t, err, "cannot be")
	if n := vaultDBCount(t, e, `SELECT COUNT(*) FROM storage_vaults WHERE id=?`, rootSwap.ID); n != 1 {
		t.Fatalf("vault row deleted despite root symlink: %d", n)
	}
	if entries, err := os.ReadDir(outsideRoot); err != nil || len(entries) != 1 || entries[0].Name() != "secret.txt" {
		t.Fatalf("outside root was modified: %v err=%v", entries, err)
	}
	if err := os.Remove(swapRoot); err != nil {
		t.Fatalf("remove swap symlink: %v", err)
	}
	if err := os.Rename(swapReal, swapRoot); err != nil {
		t.Fatalf("restore swap root: %v", err)
	}
	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, rootSwap.ID); err != nil {
		t.Fatalf("delete restored root: %v", err)
	}
	if _, err := os.Stat(swapRoot); !os.IsNotExist(err) {
		t.Fatalf("swap vault folder still exists: %v", err)
	}

	// Non-admin and unknown-vault deletes are rejected.
	last, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Last", ClientIDs: vaultSlice(cl2.ID)})
	if err != nil {
		t.Fatalf("create last vault: %v", err)
	}
	if err := e.svc.DeleteStorageVault(e.ctx, idCl2, last.ID); err == nil {
		t.Fatal("non-admin deleted vault")
	}
	if err := e.svc.DeleteStorageVault(e.ctx, e.admin, "vault-missing"); err == nil {
		t.Fatal("deleted unknown vault")
	}
}
