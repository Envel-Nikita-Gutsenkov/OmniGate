package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func storageMCPClients(ids ...string) *[]string {
	out := append([]string(nil), ids...)
	return &out
}

func storageMCPInt64(v int64) *int64 { return &v }
func storageMCPInt(v int) *int       { return &v }
func storageMCPBoolPtr(v bool) *bool { return &v }

func storageMCPWantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err.Error(), want)
	}
}

func storageMCPNum(t *testing.T, m map[string]any, key string) float64 {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("result missing %q: %+v", key, m)
	}
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		t.Fatalf("result %q = %T (%v), want number", key, v, v)
	}
	return 0
}

func storageMCPStr(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("result missing %q: %+v", key, m)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("result %q = %T (%v), want string", key, v, v)
	}
	return s
}

func storageMCPBool(t *testing.T, m map[string]any, key string) bool {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("result missing %q: %+v", key, m)
	}
	b, ok := v.(bool)
	if !ok {
		t.Fatalf("result %q = %T (%v), want bool", key, v, v)
	}
	return b
}

func storageMCPMaps(t *testing.T, m map[string]any, key string) []map[string]any {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("result missing %q: %+v", key, m)
	}
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, item := range x {
			mm, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("result %q item = %T, want object", key, item)
			}
			out = append(out, mm)
		}
		return out
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal result %q: %v", key, err)
		}
		var out []map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("result %q = %T (%v), want array: %v", key, v, v, err)
		}
		return out
	}
}

func storageMCPHasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

func storageMCPPaths(entries []map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		p, _ := entry["path"].(string)
		out[p] = entry
	}
	return out
}

func TestStorageVaultMCPToolsRoundtrip(t *testing.T) {
	e := newMCPTestEnv(t)
	id := e.createClient("chatgpt", mcpAllowAllPolicy())
	ids := []string{id.ID}
	vault, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "ChatGPT", ClientIDs: &ids})
	if err != nil {
		t.Fatalf("CreateStorageVault: %v", err)
	}
	root := filepath.Join(e.svc.Store.DataDir, "storage", vault.ID)

	res, err := e.call(id, "storage_list_vaults", map[string]any{})
	if err != nil {
		t.Fatalf("storage_list_vaults: %v", err)
	}
	if got := storageMCPNum(t, res, "count"); got != 1 {
		t.Fatalf("list_vaults count = %v, want 1", got)
	}
	vaults := storageMCPMaps(t, res, "vaults")
	if len(vaults) != 1 {
		t.Fatalf("list_vaults vaults = %+v", vaults)
	}
	vm := vaults[0]
	if storageMCPStr(t, vm, "id") != vault.ID || storageMCPStr(t, vm, "name") != "ChatGPT" {
		t.Fatalf("list_vaults vault = %+v", vm)
	}
	if storageMCPHasKey(vm, "folder") {
		t.Fatalf("client vault view leaked folder: %+v", vm)
	}
	if got := storageMCPNum(t, vm, "quota_bytes"); got != float64(10240<<20) {
		t.Fatalf("quota_bytes = %v", got)
	}
	if got := storageMCPNum(t, vm, "log_retention_days"); got != 14 {
		t.Fatalf("log_retention_days = %v", got)
	}

	for _, args := range []map[string]any{{}, {"vault_id": vault.ID}} {
		res, err = e.call(id, "storage_info", args)
		if err != nil {
			t.Fatalf("storage_info %v: %v", args, err)
		}
		if storageMCPStr(t, res, "vault_id") != vault.ID || storageMCPStr(t, res, "name") != "ChatGPT" {
			t.Fatalf("storage_info = %+v", res)
		}
		if storageMCPHasKey(res, "folder") {
			t.Fatalf("storage_info leaked folder: %+v", res)
		}
		if storageMCPNum(t, res, "used_bytes") != 0 {
			t.Fatalf("storage_info used_bytes = %+v", res)
		}
		if storageMCPNum(t, res, "quota_bytes") != float64(10240<<20) {
			t.Fatalf("storage_info quota_bytes = %+v", res)
		}
		if storageMCPNum(t, res, "log_retention_days") != 14 {
			t.Fatalf("storage_info retention = %+v", res)
		}
	}

	res, err = e.call(id, "storage_mkdir", map[string]any{"path": "docs"})
	if err != nil || storageMCPStr(t, res, "path") != "docs" || !storageMCPBool(t, res, "created") {
		t.Fatalf("mkdir docs: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_mkdir", map[string]any{"path": "docs"})
	if err != nil || storageMCPBool(t, res, "created") {
		t.Fatalf("mkdir docs again: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_mkdir", map[string]any{"path": "docs/sub"})
	if err != nil || storageMCPStr(t, res, "path") != "docs/sub" || !storageMCPBool(t, res, "created") {
		t.Fatalf("mkdir docs/sub: %+v err=%v", res, err)
	}

	const notesContent = "  hello\nworld\n  "
	res, err = e.call(id, "storage_write", map[string]any{"path": "docs/notes.txt", "content": notesContent})
	if err != nil {
		t.Fatalf("storage_write notes: %v", err)
	}
	if storageMCPStr(t, res, "mode") != "overwrite" || storageMCPNum(t, res, "bytes_written") != 16 ||
		storageMCPNum(t, res, "size_bytes") != 16 || !storageMCPBool(t, res, "created") {
		t.Fatalf("storage_write notes result: %+v", res)
	}
	if data, err := os.ReadFile(filepath.Join(root, "docs", "notes.txt")); err != nil || string(data) != notesContent {
		t.Fatalf("host file mismatch: %q err=%v", data, err)
	}

	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt"})
	if err != nil {
		t.Fatalf("storage_read notes: %v", err)
	}
	if storageMCPStr(t, res, "content") != notesContent || storageMCPStr(t, res, "encoding") != "utf-8" ||
		storageMCPNum(t, res, "size_bytes") != 16 || storageMCPNum(t, res, "bytes_read") != 16 ||
		storageMCPNum(t, res, "next_offset") != 16 || storageMCPBool(t, res, "truncated") {
		t.Fatalf("storage_read notes result: %+v", res)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt", "offset": float64(0), "max_bytes": float64(4)})
	if err != nil || storageMCPStr(t, res, "content") != "  he" || !storageMCPBool(t, res, "truncated") ||
		storageMCPNum(t, res, "bytes_read") != 4 || storageMCPNum(t, res, "next_offset") != 4 {
		t.Fatalf("storage_read chunk 0: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt", "offset": float64(4), "max_bytes": float64(4)})
	if err != nil || storageMCPStr(t, res, "content") != "llo\n" || !storageMCPBool(t, res, "truncated") ||
		storageMCPNum(t, res, "next_offset") != 8 {
		t.Fatalf("storage_read chunk 4: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt", "offset": float64(16)})
	if err != nil || storageMCPStr(t, res, "content") != "" || storageMCPNum(t, res, "bytes_read") != 0 ||
		storageMCPNum(t, res, "next_offset") != 16 || storageMCPBool(t, res, "truncated") {
		t.Fatalf("storage_read EOF: %+v err=%v", res, err)
	}
	_, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt", "offset": float64(-1)})
	storageMCPWantErr(t, err, "offset must not be negative")

	res, err = e.call(id, "storage_write", map[string]any{"path": "docs/notes.txt", "content": "TAIL", "append": true})
	if err != nil || storageMCPStr(t, res, "mode") != "append" || storageMCPNum(t, res, "size_bytes") != 20 {
		t.Fatalf("storage_write append: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_write", map[string]any{"path": "docs/notes.txt", "content": "HE", "offset": float64(2)})
	if err != nil || storageMCPStr(t, res, "mode") != "offset" || storageMCPNum(t, res, "size_bytes") != 20 {
		t.Fatalf("storage_write offset: %+v err=%v", res, err)
	}
	const afterOffset = "  HEllo\nworld\n  TAIL"
	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt"})
	if err != nil || storageMCPStr(t, res, "content") != afterOffset || storageMCPNum(t, res, "size_bytes") != 20 {
		t.Fatalf("storage_read after offset write: %+v err=%v", res, err)
	}

	res, err = e.call(id, "storage_write", map[string]any{"path": "empty.txt", "content": ""})
	if err != nil || storageMCPNum(t, res, "bytes_written") != 0 || storageMCPNum(t, res, "size_bytes") != 0 ||
		!storageMCPBool(t, res, "created") {
		t.Fatalf("storage_write empty: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "empty.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "" || storageMCPNum(t, res, "size_bytes") != 0 {
		t.Fatalf("storage_read empty: %+v err=%v", res, err)
	}

	raw := []byte{0x00, 0xff, 0x01, 0xfe, 0x02}
	rawB64 := base64.StdEncoding.EncodeToString(raw)
	res, err = e.call(id, "storage_write", map[string]any{"path": "bin.dat", "content_base64": rawB64})
	if err != nil || storageMCPNum(t, res, "bytes_written") != 5 {
		t.Fatalf("storage_write binary: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "bin.dat"})
	if err != nil || storageMCPStr(t, res, "encoding") != "base64" || storageMCPStr(t, res, "content") != "" ||
		storageMCPStr(t, res, "content_base64") != rawB64 {
		t.Fatalf("storage_read binary: %+v err=%v", res, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "bin.dat")); err != nil || !bytes.Equal(data, raw) {
		t.Fatalf("binary host file mismatch: %v err=%v", data, err)
	}

	_, err = e.call(id, "storage_write", map[string]any{"path": "x.txt", "content": "a", "content_base64": rawB64})
	storageMCPWantErr(t, err, "exactly one")
	_, err = e.call(id, "storage_write", map[string]any{"path": "x.txt"})
	storageMCPWantErr(t, err, "exactly one")
	_, err = e.call(id, "storage_write", map[string]any{"path": "x.txt", "content_base64": "***"})
	storageMCPWantErr(t, err, "valid base64")
	_, err = e.call(id, "storage_write", map[string]any{"content": "x"})
	storageMCPWantErr(t, err, "missing required argument")

	if _, err := e.call(id, "storage_write", map[string]any{"path": "edit.txt", "content": "foo foo foo"}); err != nil {
		t.Fatalf("write edit.txt: %v", err)
	}
	res, err = e.call(id, "storage_edit", map[string]any{"path": "edit.txt", "old_text": "foo", "new_text": "bar"})
	if err != nil || storageMCPNum(t, res, "replacements") != 1 || storageMCPNum(t, res, "size_bytes") != 11 {
		t.Fatalf("storage_edit first: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "edit.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "bar foo foo" {
		t.Fatalf("storage_read after edit: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_edit", map[string]any{"path": "edit.txt", "old_text": "foo", "new_text": "baz", "replace_all": true})
	if err != nil || storageMCPNum(t, res, "replacements") != 2 {
		t.Fatalf("storage_edit all: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "edit.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "bar baz baz" {
		t.Fatalf("storage_read after edit all: %+v err=%v", res, err)
	}
	_, err = e.call(id, "storage_edit", map[string]any{"path": "edit.txt", "old_text": "nope", "new_text": "x"})
	storageMCPWantErr(t, err, "old_text not found")
	_, err = e.call(id, "storage_edit", map[string]any{"path": "edit.txt", "old_text": "", "new_text": "x"})
	storageMCPWantErr(t, err, "old_text")
	_, err = e.call(id, "storage_edit", map[string]any{"path": "edit.txt", "new_text": "x"})
	storageMCPWantErr(t, err, "missing required argument")

	res, err = e.call(id, "storage_move", map[string]any{"from": "docs/notes.txt", "to": "docs/renamed.txt"})
	if err != nil || storageMCPStr(t, res, "type") != "file" || storageMCPNum(t, res, "size_bytes") != 20 ||
		storageMCPStr(t, res, "from") != "docs/notes.txt" || storageMCPStr(t, res, "to") != "docs/renamed.txt" {
		t.Fatalf("storage_move: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "docs/renamed.txt"})
	if err != nil || storageMCPStr(t, res, "content") != afterOffset {
		t.Fatalf("storage_read moved: %+v err=%v", res, err)
	}
	_, err = e.call(id, "storage_read", map[string]any{"path": "docs/notes.txt"})
	storageMCPWantErr(t, err, "not found")
	_, err = e.call(id, "storage_move", map[string]any{"from": "docs/renamed.txt", "to": "docs"})
	storageMCPWantErr(t, err, "destination already exists")

	if _, err := e.call(id, "storage_write", map[string]any{"path": "docs/sub/deep.txt", "content": "deep"}); err != nil {
		t.Fatalf("write deep.txt: %v", err)
	}

	res, err = e.call(id, "storage_list", map[string]any{})
	if err != nil {
		t.Fatalf("storage_list root: %v", err)
	}
	if storageMCPStr(t, res, "path") != "." || storageMCPBool(t, res, "recursive") {
		t.Fatalf("storage_list root metadata: %+v", res)
	}
	entries := storageMCPMaps(t, res, "entries")
	paths := storageMCPPaths(entries)
	for _, want := range []string{"docs", "edit.txt", "empty.txt", "bin.dat"} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("storage_list root missing %q: %+v", want, entries)
		}
	}
	if _, ok := paths["docs/renamed.txt"]; ok {
		t.Fatalf("storage_list root included nested file: %+v", entries)
	}
	if _, ok := paths["docs/sub"]; ok {
		t.Fatalf("storage_list root included nested dir: %+v", entries)
	}
	if len(entries) != 4 || storageMCPNum(t, res, "count") != 4 {
		t.Fatalf("storage_list root entries = %d count=%v", len(entries), res["count"])
	}

	res, err = e.call(id, "storage_list", map[string]any{"path": "docs"})
	if err != nil {
		t.Fatalf("storage_list docs: %v", err)
	}
	paths = storageMCPPaths(storageMCPMaps(t, res, "entries"))
	if _, ok := paths["docs/renamed.txt"]; !ok {
		t.Fatalf("storage_list docs missing renamed.txt: %+v", res)
	}
	if _, ok := paths["docs/sub"]; !ok {
		t.Fatalf("storage_list docs missing sub: %+v", res)
	}

	res, err = e.call(id, "storage_list", map[string]any{"recursive": true})
	if err != nil {
		t.Fatalf("storage_list recursive: %v", err)
	}
	paths = storageMCPPaths(storageMCPMaps(t, res, "entries"))
	for _, want := range []string{"bin.dat", "docs", "docs/renamed.txt", "docs/sub", "docs/sub/deep.txt", "edit.txt", "empty.txt"} {
		if _, ok := paths[want]; !ok {
			t.Fatalf("recursive storage_list missing %q: %+v", want, res)
		}
	}
	if len(paths) != 7 {
		t.Fatalf("recursive storage_list entries = %d, want 7", len(paths))
	}

	res, err = e.call(id, "storage_list", map[string]any{"recursive": true, "limit": float64(2)})
	if err != nil || storageMCPNum(t, res, "count") != 2 || !storageMCPBool(t, res, "truncated") {
		t.Fatalf("storage_list limited: %+v err=%v", res, err)
	}

	res, err = e.call(id, "storage_stat", map[string]any{"path": "docs/renamed.txt"})
	if err != nil || storageMCPStr(t, res, "name") != "renamed.txt" || storageMCPStr(t, res, "type") != "file" ||
		storageMCPNum(t, res, "size_bytes") != 20 || storageMCPBool(t, res, "is_dir") {
		t.Fatalf("storage_stat file: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_stat", map[string]any{"path": "docs"})
	if err != nil || storageMCPStr(t, res, "type") != "dir" || !storageMCPBool(t, res, "is_dir") ||
		storageMCPNum(t, res, "size_bytes") != 24 {
		t.Fatalf("storage_stat docs: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_stat", map[string]any{"path": "."})
	if err != nil || storageMCPStr(t, res, "path") != "." || storageMCPStr(t, res, "name") != "." ||
		storageMCPStr(t, res, "type") != "dir" || storageMCPNum(t, res, "size_bytes") <= 0 {
		t.Fatalf("storage_stat root: %+v err=%v", res, err)
	}

	res, err = e.call(id, "storage_search", map[string]any{"query": "RENAMED"})
	if err != nil || storageMCPNum(t, res, "count") != 1 {
		t.Fatalf("storage_search RENAMED: %+v err=%v", res, err)
	}
	matches := storageMCPMaps(t, res, "entries")
	if len(matches) != 1 || storageMCPStr(t, matches[0], "path") != "docs/renamed.txt" {
		t.Fatalf("storage_search RENAMED matches: %+v", matches)
	}
	res, err = e.call(id, "storage_search", map[string]any{"query": "DEEP", "path": "docs"})
	if err != nil || storageMCPNum(t, res, "count") != 1 {
		t.Fatalf("storage_search DEEP docs: %+v err=%v", res, err)
	}
	matches = storageMCPMaps(t, res, "entries")
	if len(matches) != 1 || storageMCPStr(t, matches[0], "path") != "docs/sub/deep.txt" {
		t.Fatalf("storage_search DEEP matches: %+v", matches)
	}
	_, err = e.call(id, "storage_search", map[string]any{"query": "DEEP", "path": "docs/renamed.txt"})
	storageMCPWantErr(t, err, "path is not a directory")
	_, err = e.call(id, "storage_search", map[string]any{"query": "   "})
	storageMCPWantErr(t, err, "query")
	res, err = e.call(id, "storage_search", map[string]any{"query": "e", "limit": float64(1)})
	if err != nil || storageMCPNum(t, res, "count") != 1 || !storageMCPBool(t, res, "truncated") {
		t.Fatalf("storage_search limited: %+v err=%v", res, err)
	}

	res, err = e.call(id, "storage_delete", map[string]any{"path": "empty.txt"})
	if err != nil || storageMCPStr(t, res, "type") != "file" {
		t.Fatalf("storage_delete empty.txt: %+v err=%v", res, err)
	}
	_, err = e.call(id, "storage_read", map[string]any{"path": "empty.txt"})
	storageMCPWantErr(t, err, "not found")
	_, err = e.call(id, "storage_delete", map[string]any{"path": "docs"})
	storageMCPWantErr(t, err, "directory is not empty")
	res, err = e.call(id, "storage_delete", map[string]any{"path": "docs", "recursive": true})
	if err != nil || storageMCPStr(t, res, "type") != "dir" || !storageMCPBool(t, res, "recursive") ||
		storageMCPNum(t, res, "freed_bytes") != 24 {
		t.Fatalf("storage_delete docs: %+v err=%v", res, err)
	}
	_, err = e.call(id, "storage_stat", map[string]any{"path": "docs"})
	storageMCPWantErr(t, err, "not found")
	_, err = e.call(id, "storage_delete", map[string]any{"path": "."})
	storageMCPWantErr(t, err, "cannot delete the vault root")

	if err := os.WriteFile(filepath.Join(root, "host.txt"), []byte("host content"), 0o644); err != nil {
		t.Fatalf("host drop: %v", err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "host.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "host content" || storageMCPNum(t, res, "size_bytes") != 12 {
		t.Fatalf("storage_read host.txt: %+v err=%v", res, err)
	}
	res, err = e.call(id, "storage_info", map[string]any{})
	if err != nil || storageMCPNum(t, res, "used_bytes") < 12 || storageMCPNum(t, res, "last_access_at") <= 0 {
		t.Fatalf("storage_info after host drop: %+v err=%v", res, err)
	}
	if err := os.WriteFile(filepath.Join(root, "host.txt"), []byte("host v2"), 0o644); err != nil {
		t.Fatalf("host update: %v", err)
	}
	res, err = e.call(id, "storage_read", map[string]any{"path": "host.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "host v2" {
		t.Fatalf("storage_read updated host.txt: %+v err=%v", res, err)
	}
}

func TestStorageVaultMCPAssignmentErrors(t *testing.T) {
	e := newMCPTestEnv(t)
	one := e.createClient("vault-one", mcpAllowAllPolicy())
	two := e.createClient("vault-two", mcpAllowAllPolicy())
	three := e.createClient("vault-three", mcpAllowAllPolicy())

	sharedIDs := []string{one.ID, three.ID}
	shared, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Shared", ClientIDs: &sharedIDs})
	if err != nil {
		t.Fatalf("create shared vault: %v", err)
	}

	res, err := e.call(two, "storage_list_vaults", map[string]any{})
	if err != nil {
		t.Fatalf("unassigned storage_list_vaults: %v", err)
	}
	if storageMCPNum(t, res, "count") != 0 || len(storageMCPMaps(t, res, "vaults")) != 0 {
		t.Fatalf("unassigned list_vaults = %+v", res)
	}
	_, err = e.call(two, "storage_info", map[string]any{})
	storageMCPWantErr(t, err, "no storage vault assigned")
	_, err = e.call(two, "storage_write", map[string]any{"path": "x.txt", "content": "x"})
	storageMCPWantErr(t, err, "no storage vault assigned")
	_, err = e.call(two, "storage_read", map[string]any{"vault_id": shared.ID, "path": "x.txt"})
	storageMCPWantErr(t, err, "not assigned")
	_, err = e.call(two, "storage_write", map[string]any{"vault_id": shared.ID, "path": "x.txt", "content": "x"})
	storageMCPWantErr(t, err, "not assigned")

	if _, err := e.call(one, "storage_write", map[string]any{"path": "shared.txt", "content": "from one"}); err != nil {
		t.Fatalf("one write shared: %v", err)
	}
	res, err = e.call(three, "storage_read", map[string]any{"path": "shared.txt"})
	if err != nil || storageMCPStr(t, res, "content") != "from one" {
		t.Fatalf("three read shared: %+v err=%v", res, err)
	}

	oneIDs := []string{one.ID}
	second, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Second", ClientIDs: &oneIDs})
	if err != nil {
		t.Fatalf("create second vault: %v", err)
	}
	_, err = e.call(one, "storage_info", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "multiple") || !strings.Contains(err.Error(), "vault_id") {
		t.Fatalf("implicit info with multiple vaults: err=%v", err)
	}
	res, err = e.call(one, "storage_info", map[string]any{"vault_id": second.ID})
	if err != nil || storageMCPStr(t, res, "vault_id") != second.ID {
		t.Fatalf("explicit info second: %+v err=%v", res, err)
	}
	_, err = e.call(one, "storage_write", map[string]any{"path": "y.txt", "content": "y"})
	if err == nil || !strings.Contains(err.Error(), "vault_id") {
		t.Fatalf("implicit write with multiple vaults: err=%v", err)
	}
	if _, err := e.call(one, "storage_write", map[string]any{"vault_id": second.ID, "path": "y.txt", "content": "y"}); err != nil {
		t.Fatalf("explicit write second: %v", err)
	}
	res, err = e.call(one, "storage_list_vaults", map[string]any{})
	if err != nil || storageMCPNum(t, res, "count") != 2 {
		t.Fatalf("list_vaults with two vaults: %+v err=%v", res, err)
	}

	if _, err := e.svc.UpdateStorageVault(e.ctx, e.admin, second.ID, core.StorageVaultInput{Enabled: storageMCPBoolPtr(false)}); err != nil {
		t.Fatalf("disable second: %v", err)
	}
	res, err = e.call(one, "storage_list_vaults", map[string]any{})
	if err != nil || storageMCPNum(t, res, "count") != 1 {
		t.Fatalf("list_vaults after disable: %+v err=%v", res, err)
	}
	vaults := storageMCPMaps(t, res, "vaults")
	if len(vaults) != 1 || storageMCPStr(t, vaults[0], "id") != shared.ID {
		t.Fatalf("list_vaults after disable entries: %+v", vaults)
	}
	_, err = e.call(one, "storage_info", map[string]any{"vault_id": second.ID})
	storageMCPWantErr(t, err, "disabled")
	_, err = e.call(one, "storage_write", map[string]any{"vault_id": second.ID, "path": "z.txt", "content": "z"})
	storageMCPWantErr(t, err, "disabled")

	if _, err := e.svc.UpdateClient(e.ctx, e.admin, three.ID, core.ClientInput{Enabled: storageMCPBoolPtr(false)}); err != nil {
		t.Fatalf("disable three: %v", err)
	}
	_, err = e.call(three, "storage_list_vaults", map[string]any{})
	storageMCPWantErr(t, err, "disabled")

	adminClient, adminToken, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: "mcp-admin", IsAdmin: true, Policy: mcpAllowAllPolicy()})
	if err != nil {
		t.Fatalf("create admin client: %v", err)
	}
	adminIdent, err := e.svc.AuthenticateClient(e.ctx, adminToken)
	if err != nil {
		t.Fatalf("authenticate admin client: %v", err)
	}
	_, err = e.call(adminIdent, "storage_list_vaults", map[string]any{})
	storageMCPWantErr(t, err, "MCP clients only")
	_, err = e.call(core.Identity{ID: adminClient.ID, Name: adminClient.Name}, "storage_list_vaults", map[string]any{})
	storageMCPWantErr(t, err, "administrator clients")
}

func TestStorageVaultMCPCatalogAndInstructions(t *testing.T) {
	e := newMCPTestEnv(t)
	storageTools := []string{
		"storage_list_vaults", "storage_info", "storage_list", "storage_stat",
		"storage_read", "storage_write", "storage_edit", "storage_move",
		"storage_delete", "storage_mkdir", "storage_search",
	}
	if len(tools) < 53 {
		t.Fatalf("tool count = %d, want at least 53", len(tools))
	}
	entries := toolCatalog()
	byName := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		byName[name] = entry
	}
	for _, name := range storageTools {
		def, ok := tools[name]
		if !ok {
			t.Fatalf("tool %q missing from tools map", name)
		}
		if def.Title == "" || def.Description == "" {
			t.Fatalf("tool %q missing title/description: %+v", name, def)
		}
		entry, ok := byName[name]
		if !ok {
			t.Fatalf("tool %q missing from catalog", name)
		}
		title, _ := entry["title"].(string)
		if title == "" {
			t.Fatalf("tool %q catalog title empty: %+v", name, entry)
		}
		ann, ok := entry["annotations"].(map[string]any)
		if !ok {
			t.Fatalf("tool %q catalog annotations missing: %+v", name, entry)
		}
		openWorld, ok := ann["openWorldHint"].(bool)
		if !ok || openWorld {
			t.Fatalf("tool %q openWorldHint = %v, want false", name, ann["openWorldHint"])
		}
	}
	if def := tools["storage_read"]; def.Annotations["readOnlyHint"] != true {
		t.Fatalf("storage_read readOnlyHint = %v", def.Annotations["readOnlyHint"])
	}
	if def := tools["storage_delete"]; def.Annotations["destructiveHint"] != true {
		t.Fatalf("storage_delete destructiveHint = %v", def.Annotations["destructiveHint"])
	}
	if def := tools["storage_write"]; def.Annotations["destructiveHint"] != false {
		t.Fatalf("storage_write destructiveHint = %v", def.Annotations["destructiveHint"])
	}

	id := e.createClient("init-client", mcpAllowAllPolicy())
	raw := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	respBytes := e.srv.HandleRPC(e.ctx, id, raw)
	var resp map[string]any
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("unmarshal initialize response: %v", err)
	}
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize response missing result: %+v", resp)
	}
	instructions, ok := result["instructions"].(string)
	if !ok {
		t.Fatalf("initialize result missing instructions: %+v", result)
	}
	for _, want := range []string{"storage_list_vaults", "storage_", "untrusted"} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions missing %q: %s", want, instructions)
		}
	}
}

// TestStorageVaultLocalHTTPMCP verifies that the loopback HTTP MCP transport
// used by local agents exposes the same storage tools and sandbox as the
// public OAuth endpoint.
func TestStorageVaultLocalHTTPMCP(t *testing.T) {
	e := newMCPTestEnv(t)
	_, token, err := e.svc.CreateClient(e.ctx, e.admin, core.ClientInput{Name: "local-agent", Policy: mcpAllowAllPolicy()})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	id, err := e.svc.AuthenticateClient(e.ctx, token)
	if err != nil {
		t.Fatalf("AuthenticateClient: %v", err)
	}
	ids := []string{id.ID}
	vault, err := e.svc.CreateStorageVault(e.ctx, e.admin, core.StorageVaultInput{Name: "Local Agent", ClientIDs: &ids})
	if err != nil {
		t.Fatalf("CreateStorageVault: %v", err)
	}
	root := filepath.Join(e.svc.Store.DataDir, "storage", vault.ID)

	ts := httptest.NewServer(e.srv.HTTPHandler())
	defer ts.Close()

	rpc := func(method string, params map[string]any) map[string]any {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if err != nil {
			t.Fatalf("marshal %s: %v", method, err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("new request %s: %v", method, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", method, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", method, resp.StatusCode, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal %s response: %v (%s)", method, err, raw)
		}
		return out
	}

	initResp := rpc("initialize", map[string]any{})
	initResult, ok := initResp["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize response missing result: %+v", initResp)
	}
	instructions, _ := initResult["instructions"].(string)
	if !strings.Contains(instructions, "storage_list_vaults") {
		t.Fatalf("local initialize instructions missing storage tools: %s", instructions)
	}

	listResp := rpc("tools/list", map[string]any{})
	listResult, ok := listResp["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/list response missing result: %+v", listResp)
	}
	rawTools, _ := listResult["tools"].([]any)
	tools := make(map[string]map[string]any, len(rawTools))
	for _, item := range rawTools {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		tools[name] = m
	}
	for _, name := range []string{
		"storage_list_vaults", "storage_info", "storage_list", "storage_stat",
		"storage_read", "storage_write", "storage_edit", "storage_move",
		"storage_delete", "storage_mkdir", "storage_search",
	} {
		if _, ok := tools[name]; !ok {
			t.Fatalf("local tools/list missing %q", name)
		}
	}

	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		resp := rpc("tools/call", map[string]any{"name": name, "arguments": args})
		result, ok := resp["result"].(map[string]any)
		if !ok {
			t.Fatalf("%s response missing result: %+v", name, resp)
		}
		if isErr, _ := result["isError"].(bool); isErr {
			t.Fatalf("%s returned error: %+v", name, result)
		}
		sc, ok := result["structuredContent"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing structuredContent: %+v", name, result)
		}
		return sc
	}

	write := call("storage_write", map[string]any{"path": "local.txt", "content": "hello local"})
	if storageMCPStr(t, write, "path") != "local.txt" {
		t.Fatalf("storage_write result = %+v", write)
	}
	onDisk, err := os.ReadFile(filepath.Join(root, "local.txt"))
	if err != nil || string(onDisk) != "hello local" {
		t.Fatalf("vault file on disk = %q err=%v", onDisk, err)
	}
	read := call("storage_read", map[string]any{"path": "local.txt"})
	if storageMCPStr(t, read, "content") != "hello local" {
		t.Fatalf("storage_read result = %+v", read)
	}
	escapedResp := rpc("tools/call", map[string]any{"name": "storage_read", "arguments": map[string]any{"path": "../escape.txt"}})
	escapedResult, ok := escapedResp["result"].(map[string]any)
	if !ok {
		t.Fatalf("escape response missing result: %+v", escapedResp)
	}
	if isErr, _ := escapedResult["isError"].(bool); !isErr {
		t.Fatalf("path traversal was not rejected: %+v", escapedResult)
	}
	if sc, ok := escapedResult["structuredContent"].(map[string]any); ok {
		if msg, _ := sc["error"].(string); !strings.Contains(msg, "traversal") && !strings.Contains(msg, "hidden") && !strings.Contains(msg, "invalid") {
			t.Fatalf("unexpected path traversal error: %q", msg)
		}
	}
}
