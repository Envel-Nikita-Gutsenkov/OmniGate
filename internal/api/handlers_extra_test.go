package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// apiRawJSON sends a request with an arbitrary JSON body, bypassing the
// convenience encoding in testEnv.do. The caller still gets CSRF handling.
func apiRawJSON(t *testing.T, e *testEnv, method, path, body string) (int, map[string]any, http.Header) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.csrf != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(bytes.TrimSpace(raw)) > 0 && strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, resp.Header
}

func TestDocsEndpointsListAndValidation(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/docs", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list docs status = %d body=%v", code, m)
	}
	if _, ok := m["docs"].([]any); !ok {
		t.Fatalf("docs list missing: %v", m)
	}

	for _, name := range []string{"not-a-markdown-file", "notes.txt", "a.md.bak"} {
		code, m, _ := e.do(http.MethodGet, "/api/docs/"+name, nil, nil)
		if code != http.StatusBadRequest || strField(m, "error") != "invalid doc name" {
			t.Fatalf("invalid doc %q: %d %v", name, code, m)
		}
	}

	code, m, _ = e.do(http.MethodGet, "/api/docs/missing-file-xyz.md", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing doc status = %d body=%v", code, m)
	}

	// If the repository docs directory is reachable from the test working
	// directory, verify one document can be fetched end to end.
	_, list, _ := e.do(http.MethodGet, "/api/docs", nil, nil)
	if docs := listField(list, "docs"); len(docs) > 0 {
		first, _ := docs[0].(map[string]any)
		name := strField(first, "name")
		if strField(first, "title") == "" {
			t.Fatalf("doc list item missing title: %v", first)
		}
		if _, ok := first["updated_at"]; !ok {
			t.Fatalf("doc list item missing updated_at: %v", first)
		}
		if name != "" {
			code, doc, _ := e.do(http.MethodGet, "/api/docs/"+url.PathEscape(name), nil, nil)
			if code != http.StatusOK {
				t.Fatalf("get doc %q: %d %v", name, code, doc)
			}
			if strField(doc, "name") != name || strField(doc, "content") == "" {
				t.Fatalf("doc payload: %v", doc)
			}
		}
	}
}

func TestStorageVaultCRUDAndLogs(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/storage/vaults", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list vaults: %d %v", code, m)
	}
	if _, ok := m["vaults"].([]any); !ok {
		t.Fatalf("vaults missing: %v", m)
	}

	code, m, _ = apiRawJSON(t, e, http.MethodPost, "/api/storage/vaults", "{not-json")
	if code != http.StatusBadRequest {
		t.Fatalf("bad create json: %d %v", code, m)
	}

	code, m, _ = e.do(http.MethodPost, "/api/storage/vaults", map[string]any{"name": "Vault One", "quota_mb": 128, "log_retention_days": 7}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create vault: %d %v", code, m)
	}
	vault := objField(m, "vault")
	id := strField(vault, "id")
	if id == "" || strField(vault, "name") != "Vault One" {
		t.Fatalf("vault payload: %v", vault)
	}

	// Validation failures map to 400 for quota/retention boundaries.
	code, m, _ = e.do(http.MethodPost, "/api/storage/vaults", map[string]any{"name": "Bad quota", "quota_mb": -5}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bad quota status = %d body=%v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/storage/vaults", map[string]any{"name": "Bad retention", "log_retention_days": 100000}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bad retention status = %d body=%v", code, m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/storage/vaults/"+id, nil, nil)
	if code != http.StatusOK || strField(objField(m, "vault"), "id") != id {
		t.Fatalf("get vault: %d %v", code, m)
	}

	code, m, _ = e.do(http.MethodPut, "/api/storage/vaults/"+id, map[string]any{"name": "Vault Renamed", "enabled": false}, nil)
	if code != http.StatusOK {
		t.Fatalf("update vault: %d %v", code, m)
	}
	updated := objField(m, "vault")
	if strField(updated, "name") != "Vault Renamed" || updated["enabled"] != false {
		t.Fatalf("updated vault: %v", updated)
	}
	code, m, _ = apiRawJSON(t, e, http.MethodPut, "/api/storage/vaults/"+id, "{oops")
	if code != http.StatusBadRequest {
		t.Fatalf("bad update json: %d %v", code, m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/storage/vaults/"+id+"/logs?days=-1", nil, nil)
	if code != http.StatusBadRequest || strField(m, "error") != "invalid days" {
		t.Fatalf("bad days: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/storage/vaults/"+id+"/logs?limit=abc", nil, nil)
	if code != http.StatusBadRequest || strField(m, "error") != "invalid limit" {
		t.Fatalf("bad limit: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/storage/vaults/"+id+"/logs?days=30&limit=10", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("logs: %d %v", code, m)
	}
	if _, ok := m["logs"].([]any); !ok {
		t.Fatalf("logs missing: %v", m)
	}

	code, m, _ = e.do(http.MethodDelete, "/api/storage/vaults/"+id, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != id {
		t.Fatalf("delete vault: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodGet, "/api/storage/vaults/"+id, nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("deleted vault status = %d", code)
	}
	code, _, _ = e.do(http.MethodGet, "/api/storage/vaults/no-such-vault", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing vault status = %d", code)
	}
}

func TestExportsOutboxAndApprovalsAPI(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()
	acct := e.createMockAccount()

	// ---- exports ----
	code, m, _ := e.do(http.MethodGet, "/api/exports", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list exports: %d %v", code, m)
	}
	if _, ok := m["exports"].([]any); !ok {
		t.Fatalf("exports missing: %v", m)
	}
	code, m, _ = apiRawJSON(t, e, http.MethodPost, "/api/exports", "{bad")
	if code != http.StatusBadRequest {
		t.Fatalf("bad export json: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/exports", map[string]any{
		"account_id": acct, "format": "json", "chat_ids": []string{"chat-work"},
	}, nil)
	if code != http.StatusAccepted {
		t.Fatalf("create export: %d %v", code, m)
	}
	exportID := strField(m, "id")
	if exportID == "" {
		t.Fatalf("export missing id: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/exports/"+exportID, nil, nil)
	if code != http.StatusOK || strField(m, "id") != exportID {
		t.Fatalf("get export: %d %v", code, m)
	}
	if strField(m, "status") == "completed" {
		resp, err := e.client.Get(e.ts.URL + "/api/exports/" + exportID + "/download")
		if err != nil {
			t.Fatalf("download export: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Fatalf("download export status=%d len=%d", resp.StatusCode, len(body))
		}
		if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
			t.Fatalf("download disposition = %q", cd)
		}
	}
	code, _, _ = e.do(http.MethodGet, "/api/exports/missing-export", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing export status = %d", code)
	}
	code, _, _ = e.do(http.MethodDelete, "/api/exports/missing-export", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("delete missing export status = %d", code)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/exports/"+exportID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != exportID {
		t.Fatalf("delete export: %d %v", code, m)
	}

	// ---- outbox + approvals ----
	code, m, _ = e.do(http.MethodGet, "/api/outbox", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list outbox: %d %v", code, m)
	}
	code, m, _ = apiRawJSON(t, e, http.MethodPost, "/api/outbox", "{bad")
	if code != http.StatusBadRequest {
		t.Fatalf("bad outbox json: %d %v", code, m)
	}
	// Missing required fields.
	code, m, _ = e.do(http.MethodPost, "/api/outbox", map[string]any{"operation": "messages.send"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid outbox status = %d body=%v", code, m)
	}
	// Default security config requires approval for outgoing messages.
	code, m, _ = e.do(http.MethodPost, "/api/outbox", map[string]any{
		"operation": "messages.send", "account_id": acct, "chat_id": "chat-work", "text": "hello",
	}, nil)
	if code != http.StatusAccepted {
		t.Fatalf("submit outbox: %d %v", code, m)
	}
	outbox := objField(m, "outbox")
	outboxID := strField(outbox, "id")
	approval := objField(m, "approval")
	approvalID := strField(approval, "id")
	if outboxID == "" || approvalID == "" {
		t.Fatalf("expected approval for outgoing submit: %v", m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/approvals", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list approvals: %d %v", code, m)
	}
	code, _, _ = apiRawJSON(t, e, http.MethodPost, "/api/approvals/"+approvalID+"/decide", "{bad")
	if code != http.StatusBadRequest {
		t.Fatalf("bad decide json: %d", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/approvals/"+approvalID+"/decide", map[string]any{"approve": true}, nil)
	if code != http.StatusOK {
		t.Fatalf("approve: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/approvals/"+approvalID+"/revoke", nil, nil)
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("revoke approval: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodPost, "/api/approvals/no-such-approval/decide", map[string]any{"approve": true}, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing approval decide status = %d", code)
	}
	code, _, _ = e.do(http.MethodPost, "/api/approvals/no-such-approval/revoke", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing approval revoke status = %d", code)
	}

	// The approval revoke already canceled the outbox item; cancel is a 409 and
	// retry refuses the canceled item.
	code, m, _ = e.do(http.MethodPost, "/api/outbox/"+outboxID+"/cancel", nil, nil)
	if code != http.StatusConflict {
		t.Fatalf("cancel canceled outbox expected 409: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/outbox/"+outboxID+"/retry", nil, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("retry canceled outbox should fail: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodPost, "/api/outbox/no-such-outbox/cancel", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing outbox cancel status = %d", code)
	}
}

func TestIntegrationConfigValidationAndStats(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	for _, path := range []string{
		"/api/vk/stats",
		"/api/viber-local/discover",
		"/api/viber-local/stats",
		"/api/telegram-tdlib/stats",
		"/api/telegram-secretary/stats",
	} {
		code, m, _ := e.do(http.MethodGet, path, nil, nil)
		if code != http.StatusOK {
			t.Fatalf("GET %s: %d %v", path, code, m)
		}
		if m == nil {
			t.Fatalf("GET %s: empty JSON body", path)
		}
	}

	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/vk/config", map[string]any{"group_id": "not-a-number"}},
		{"/api/vk/config", map[string]any{"group_id": 123, "api_version": "bad version!"}},
		{"/api/vk/config", map[string]any{"group_id": 123, "access_token": "short"}},
		{"/api/telegram-secretary/config", map[string]any{"bot_token": "short", "poll_timeout_seconds": 999}},
		{"/api/telegram-secretary/config", map[string]any{"allowed_user_ids": []any{"not-a-number"}}},
		{"/api/telegram-tdlib/config", map[string]any{"api_id": "abc"}},
		{"/api/telegram-tdlib/config", map[string]any{"api_hash": strings.Repeat("a", 300)}},
	} {
		code, m, _ := e.do(http.MethodPost, tc.path, tc.body, nil)
		if code != http.StatusBadRequest {
			t.Fatalf("POST %s %v: got %d body=%v", tc.path, tc.body, code, m)
		}
	}

	for _, path := range []string{"/api/vk/config", "/api/telegram-secretary/config", "/api/telegram-tdlib/config", "/api/telegram-secretary/connections/status", "/api/telegram-secretary/connections/bulk"} {
		code, m, _ := apiRawJSON(t, e, http.MethodPost, path, "{bad")
		if code != http.StatusBadRequest {
			t.Fatalf("POST %s malformed: %d %v", path, code, m)
		}
	}

	code, m, _ := e.do(http.MethodPost, "/api/telegram-secretary/connections/status", map[string]any{"connection_id": "", "status": "approved"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("missing connection_id: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/telegram-secretary/connections/status", map[string]any{"connection_id": "conn-1", "status": "bogus"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bad connection status: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/telegram-secretary/connections/status", map[string]any{"connection_id": "conn-1", "status": "approved"}, nil)
	if code != http.StatusNotFound {
		t.Fatalf("update unknown connection expected 404: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/telegram-secretary/connections/bulk", map[string]any{"status": "bogus"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bad bulk status: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/telegram-secretary/connections/bulk", map[string]any{"status": "approved"}, nil)
	if code != http.StatusOK {
		t.Fatalf("bulk status: %d %v", code, m)
	}
}

func TestVKCallbackPublicEndpoint(t *testing.T) {
	e := newTestEnv(t)

	code, m, _ := apiRawJSON(t, e, http.MethodPost, "/api/vk/callback", "{bad")
	if code != http.StatusBadRequest {
		t.Fatalf("bad callback json: %d %v", code, m)
	}

	// Default config has no confirmation code, so confirmation events 404.
	code, m, _ = e.do(http.MethodPost, "/api/vk/callback", map[string]any{"type": "confirmation"}, nil)
	if code != http.StatusNotFound {
		t.Fatalf("unconfigured confirmation: %d %v", code, m)
	}

	// Non-confirmation events receive the plain "ok" acknowledgment.
	resp, err := http.Post(e.ts.URL+"/api/vk/callback", "application/json", strings.NewReader(`{"type":"message_new","group_id":1}`))
	if err != nil {
		t.Fatalf("callback post: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		t.Fatalf("callback response: %d %q", resp.StatusCode, string(body))
	}

	// With a configured confirmation code the endpoint echoes it.
	e.svc.Cfg.Integrations.VK.Confirmation = "confirm-123"
	resp, err = http.Post(e.ts.URL+"/api/vk/callback", "application/json", strings.NewReader(`{"type":"confirmation"}`))
	if err != nil {
		t.Fatalf("confirmation post: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "confirm-123" {
		t.Fatalf("configured confirmation: %d %q", resp.StatusCode, string(body))
	}
}

func TestViberLocalSendAndAttachmentErrors(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()
	acct := e.createMockAccount()

	code, m, _ := apiRawJSON(t, e, http.MethodPost, "/api/accounts/"+acct+"/chats/chat-work/send", "{bad")
	if code != http.StatusBadRequest || strField(m, "error") != "invalid json" {
		t.Fatalf("send invalid json: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/accounts/"+acct+"/chats/chat-work/send", map[string]any{
		"text": "hi", "attachment_data_base64": "!!!not-base64!!!", "attachment_name": "x.txt",
	}, nil)
	if code != http.StatusBadRequest || strField(m, "error") != "invalid attachment data" {
		t.Fatalf("send invalid attachment: %d %v", code, m)
	}

	// The mock adapter serves attachment bytes for any requested ID; verify the
	// download headers and inline toggle enforced by the handler.
	code, _, h := e.do(http.MethodGet, "/api/accounts/"+acct+"/chats/chat-work/messages/missing/attachments/missing", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("attachment download status = %d", code)
	}
	if got := h.Get("Content-Type"); got != "text/plain" {
		t.Fatalf("attachment Content-Type = %q", got)
	}
	if got := h.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Fatalf("attachment Content-Disposition = %q", got)
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("attachment security headers missing: %v", h)
	}
	code, _, h = e.do(http.MethodGet, "/api/accounts/"+acct+"/chats/chat-work/messages/missing/attachments/missing?inline=true", nil, nil)
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Disposition"), "inline;") {
		t.Fatalf("inline attachment: %d %q", code, h.Get("Content-Disposition"))
	}
}

func TestAIMemoryRepoKnowledgeAndSessionValidation(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()
	acct := e.createMockAccount()

	// ---- memories ----
	code, m, _ := e.do(http.MethodGet, "/api/ai/memories", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list memories: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memories", map[string]any{"content": ""}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("empty memory content: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memories", map[string]any{"scope": "chat", "content": "hello"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("chat memory without ids: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memories", map[string]any{
		"scope": "global", "kind": "fact", "content": "Remember this",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("add memory: %d %v", code, m)
	}
	memID := strField(m, "id")
	if memID == "" {
		t.Fatalf("memory missing id: %v", m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memories/"+memID+"/active", map[string]any{}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("memory active missing field: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memories/"+memID+"/active", map[string]any{"active": false}, nil)
	if code != http.StatusOK {
		t.Fatalf("memory active: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/memories/"+memID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != memID {
		t.Fatalf("delete memory: %d %v", code, m)
	}

	// ---- repos ----
	code, m, _ = e.do(http.MethodGet, "/api/ai/repos", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list repos: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/repos", map[string]any{"repo": "not-owner-slash-name"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid repo: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/repos", map[string]any{"repo": "owner/name", "branch": "main"}, nil)
	if code != http.StatusOK {
		t.Fatalf("add repo: %d %v", code, m)
	}
	repoID := strField(m, "id")
	if repoID == "" {
		t.Fatalf("repo missing id: %v", m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/repos/"+repoID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete repo: %d %v", code, m)
	}

	// ---- sites ----
	code, m, _ = e.do(http.MethodGet, "/api/ai/sites", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list sites: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/sites", map[string]any{"url": ""}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("empty site url: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/sites", map[string]any{"url": "example.com/docs"}, nil)
	if code != http.StatusOK {
		t.Fatalf("add site: %d %v", code, m)
	}
	siteID := strField(m, "id")
	if siteID == "" || !strings.HasPrefix(strField(m, "url"), "https://") {
		t.Fatalf("site payload: %v", m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/sites/"+siteID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete site: %d %v", code, m)
	}

	// ---- knowledge ----
	code, m, _ = e.do(http.MethodGet, "/api/ai/knowledge?include_global=false", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("list knowledge: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge", map[string]any{"account_id": "", "content": "x"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("knowledge missing account: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge", map[string]any{
		"account_id": acct, "kind": "fact", "content": "knowledge content",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("add knowledge: %d %v", code, m)
	}
	knowID := strField(m, "id")
	if knowID == "" {
		t.Fatalf("knowledge missing id: %v", m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge/"+knowID+"/active", map[string]any{}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("knowledge active missing field: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge/"+knowID+"/active", map[string]any{"active": false}, nil)
	if code != http.StatusOK {
		t.Fatalf("knowledge active: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/knowledge/"+knowID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete knowledge: %d %v", code, m)
	}

	// ---- AI test sessions ----
	code, m, _ = e.do(http.MethodPost, "/api/ai/test-sessions", map[string]any{}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("session missing account: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/test-sessions", map[string]any{"account_id": "missing-account"}, nil)
	if code != http.StatusNotFound {
		t.Fatalf("session unknown account: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/test-sessions", map[string]any{"account_id": acct, "title": "Test"}, nil)
	if code != http.StatusOK {
		t.Fatalf("create session: %d %v", code, m)
	}
	sessID := strField(m, "id")
	if sessID == "" {
		t.Fatalf("session missing id: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/test-sessions/"+sessID, nil, nil)
	if code != http.StatusOK || objField(m, "session") == nil {
		t.Fatalf("get session: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodGet, "/api/ai/test-sessions/missing-session", nil, nil)
	if code != http.StatusNotFound {
		t.Fatalf("missing session status = %d", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/test-sessions/"+sessID+"/messages", map[string]any{"text": ""}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("empty test message: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/test-sessions/"+sessID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete session: %d %v", code, m)
	}

	// ---- AI drafts / simulate validation ----
	code, m, _ = e.do(http.MethodPost, "/api/ai/drafts/bulk", map[string]any{"account_id": "", "chat_id": "", "action": "approve"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bulk drafts missing ids: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/drafts/bulk", map[string]any{"account_id": acct, "chat_id": "chat-work", "action": "bogus"}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("bulk drafts bad action: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/drafts/bulk", map[string]any{"account_id": acct, "chat_id": "chat-work", "action": "approve"}, nil)
	if code != http.StatusOK {
		t.Fatalf("bulk drafts approve: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/simulate", map[string]any{"text": "", "account_id": acct}, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("simulate empty: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/profile/rebuild", map[string]any{"account_id": "missing-account"}, nil)
	if code != http.StatusNotFound {
		t.Fatalf("rebuild missing account: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/decisions?limit=not-a-number", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("decisions: %d %v", code, m)
	}
}

func TestImportMultipartValidation(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := apiRawJSON(t, e, http.MethodPost, "/api/ai/import", `{"not":"multipart"}`)
	if code != http.StatusBadRequest || !strings.Contains(strField(m, "error"), "multipart") {
		t.Fatalf("import non-multipart: %d %v", code, m)
	}

	// Multipart request without the expected file field.
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("mode", "preview")
	_ = w.Close()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/ai/import", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("X-CSRF-Token", e.csrf)
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("import no file: %v", err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(strField(out, "error"), "file") {
		t.Fatalf("import missing file: %d %v", resp.StatusCode, out)
	}
}

func TestOAuthAndModulesUnavailable(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/modules", nil, nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("modules unavailable: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/oauth/clients", nil, nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("oauth unavailable: %d %v", code, m)
	}
}

func TestQueryHelpersAndDecodeAttachment(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/x?a=5&b=999&c=abc&d=true&e=0", nil)
	if got := queryInt(r, "a", 1, 1, 10); got != 5 {
		t.Fatalf("queryInt a = %d", got)
	}
	if got := queryInt(r, "b", 1, 1, 10); got != 1 {
		t.Fatalf("queryInt out-of-range default = %d", got)
	}
	if got := queryInt(r, "c", 7, 1, 10); got != 7 {
		t.Fatalf("queryInt malformed default = %d", got)
	}
	if !queryBool(r, "d") || queryBool(r, "e") || queryBool(r, "missing") {
		t.Fatalf("queryBool results unexpected")
	}

	for _, tc := range []struct {
		name string
		raw  string
		mime string
		want int
		err  bool
	}{
		{name: "empty", raw: "", mime: "", want: 0},
		{name: "plain base64", raw: "aGVsbG8=", mime: "text/plain", want: 5},
		{name: "data url", raw: "data:image/png;base64,aGVsbG8=", mime: "", want: 5},
		{name: "invalid", raw: "!!!", mime: "text/plain", want: 0, err: true},
	} {
		data, mime, err := decodeAttachment(tc.raw, tc.mime)
		if tc.err {
			if err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.name, err)
		}
		if len(data) != tc.want {
			t.Fatalf("%s: len = %d want %d", tc.name, len(data), tc.want)
		}
		if tc.name == "data url" && mime != "image/png" {
			t.Fatalf("data url mime = %q", mime)
		}
	}

	// inlineSafeMime behavior is covered elsewhere; assert a couple of edge
	// cases via the same function used by the attachment handler.
	if !inlineSafeMime("image/png") || inlineSafeMime("") || inlineSafeMime("text/html\r\n") {
		t.Fatalf("inlineSafeMime unexpected results")
	}
}
