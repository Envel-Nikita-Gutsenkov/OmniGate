package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/mock"
	"private-gateway/internal/auth"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/storage"
)

type testEnv struct {
	t      *testing.T
	srv    *Server
	ts     *httptest.Server
	svc    *core.Service
	client *http.Client
	csrf   string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = false
	store, err := storage.Open(cfg.Storage.DataDir, false, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	reg := adapters.NewRegistry()
	reg.Register("mock", mock.New)
	svc, err := core.New(cfg, store, reg)
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	srv := New(svc, cfg)
	ts := httptest.NewServer(srv.Handler())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	t.Cleanup(func() {
		ts.Close()
		svc.Close()
		_ = store.Close()
	})
	return &testEnv{
		t: t, srv: srv, ts: ts, svc: svc,
		client: &http.Client{Jar: jar, Timeout: 10 * time.Second},
	}
}

// do sends a JSON request. mutate can adjust headers/host before sending.
func (e *testEnv) do(method, path string, body any, mutate func(*http.Request)) (int, map[string]any, http.Header) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal request: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rdr)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.csrf != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	if mutate != nil {
		mutate(req)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read response: %v", err)
	}
	var out map[string]any
	if len(bytes.TrimSpace(raw)) > 0 && strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, resp.Header
}

func (e *testEnv) rawGet(path string) (int, string, http.Header) {
	e.t.Helper()
	resp, err := e.client.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), resp.Header
}

func (e *testEnv) setupAdmin() {
	e.t.Helper()
	code, m, _ := e.do(http.MethodPost, "/api/setup", map[string]any{
		"username": "admin", "password": "correct horse battery staple",
	}, nil)
	if code != http.StatusOK {
		e.t.Fatalf("setup status = %d body=%v", code, m)
	}
	e.csrf = strField(m, "csrf")
	if e.csrf == "" {
		e.t.Fatal("setup did not return csrf")
	}
}

func (e *testEnv) createMockAccount() string {
	e.t.Helper()
	code, m, _ := e.do(http.MethodPost, "/api/accounts", map[string]any{
		"messenger": "mock", "name": "Mock account",
	}, nil)
	if code != http.StatusCreated {
		e.t.Fatalf("create account status = %d body=%v", code, m)
	}
	id := strField(m, "id")
	if id == "" {
		e.t.Fatalf("missing account id: %v", m)
	}
	return id
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func objField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}

func listField(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	v, _ := m[key].([]any)
	return v
}

func TestAuthLifecycleAndMiddleware(t *testing.T) {
	e := newTestEnv(t)

	code, m, h := e.do(http.MethodGet, "/api/status", nil, nil)
	if code != http.StatusOK || m["initialized"] != false || m["authenticated"] != false {
		t.Fatalf("initial status: %d %v", code, m)
	}
	if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'self'") || h.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("security headers missing: %v", h)
	}
	if h.Get("Cache-Control") != "no-store" {
		t.Fatalf("api cache control: %q", h.Get("Cache-Control"))
	}

	for _, tc := range []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodGet, "/api/clients", nil, http.StatusUnauthorized},
		{http.MethodPost, "/api/clients", map[string]any{"name": "x"}, http.StatusUnauthorized},
		{http.MethodPost, "/api/setup", map[string]any{"username": "ab", "password": "correct horse battery staple"}, http.StatusBadRequest},
		{http.MethodPost, "/api/setup", map[string]any{"username": "admin", "password": "short"}, http.StatusBadRequest},
		{http.MethodPost, "/api/setup", map[string]any{"username": "admin"}, http.StatusBadRequest},
	} {
		got, body, _ := e.do(tc.method, tc.path, tc.body, nil)
		if got != tc.want {
			t.Errorf("%s %s = %d, want %d (%v)", tc.method, tc.path, got, tc.want, body)
		}
	}

	// Malformed JSON on setup must not create an admin.
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/setup", strings.NewReader("{"))
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("malformed setup: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed setup status = %d", resp.StatusCode)
	}

	e.setupAdmin()

	code, m, _ = e.do(http.MethodPost, "/api/setup", map[string]any{
		"username": "other", "password": "correct horse battery staple",
	}, nil)
	if code != http.StatusConflict {
		t.Fatalf("second setup = %d, want 409", code)
	}

	code, m, _ = e.do(http.MethodGet, "/api/status", nil, nil)
	if code != http.StatusOK || m["initialized"] != true || m["authenticated"] != true || strField(m, "username") != "admin" {
		t.Fatalf("authed status: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/me", nil, nil)
	if code != http.StatusOK || m["is_admin"] != true || strField(m, "csrf") == "" {
		t.Fatalf("me: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/meta", nil, nil)
	if code != http.StatusOK || m["version"] != Version {
		t.Fatalf("meta: %d %v", code, m)
	}

	// CSRF and origin enforcement on mutating authenticated requests.
	code, _, _ = e.do(http.MethodPost, "/api/clients", map[string]any{"name": "x"}, func(r *http.Request) {
		r.Header.Del("X-CSRF-Token")
	})
	if code != http.StatusForbidden {
		t.Fatalf("missing csrf = %d, want 403", code)
	}
	code, _, _ = e.do(http.MethodPut, "/api/settings", map[string]any{"language": "ru"}, func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example")
	})
	if code != http.StatusForbidden {
		t.Fatalf("bad origin = %d, want 403", code)
	}
	code, m, _ = e.do(http.MethodPut, "/api/settings", map[string]any{"language": "ru"}, func(r *http.Request) {
		r.Header.Set("Origin", e.ts.URL)
	})
	if code != http.StatusOK {
		t.Fatalf("same-origin settings = %d %v", code, m)
	}

	// Unknown host protection.
	code, _, _ = e.do(http.MethodGet, "/api/status", nil, func(r *http.Request) {
		r.Host = "evil.example"
	})
	if code != http.StatusForbidden {
		t.Fatalf("disallowed host = %d, want 403", code)
	}

	// Logout revokes the session; old cookie no longer authenticates.
	code, m, _ = e.do(http.MethodPost, "/api/logout", nil, nil)
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("logout: %d %v", code, m)
	}
	if code, _, _ = e.do(http.MethodGet, "/api/me", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d, want 401", code)
	}
	code, _, _ = e.do(http.MethodPost, "/api/login", map[string]any{"username": "admin", "password": "wrong password"}, nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("bad login = %d, want 401", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/login", map[string]any{"username": "admin", "password": "correct horse battery staple"}, nil)
	if code != http.StatusOK || strField(m, "csrf") == "" {
		t.Fatalf("login: %d %v", code, m)
	}
	e.csrf = strField(m, "csrf")

	// Static assets, SPA fallback and API 404.
	if code, body, _ := e.rawGet("/"); code != http.StatusOK || !strings.Contains(body, "<title>OmniGate</title>") {
		t.Fatalf("index: %d", code)
	}
	if code, body, _ := e.rawGet("/dashboard/projects"); code != http.StatusOK || !strings.Contains(body, "OmniGate") {
		t.Fatalf("spa fallback: %d", code)
	}
	if code, _, _ := e.rawGet("/api/does-not-exist"); code != http.StatusNotFound {
		t.Fatalf("api 404 = %d", code)
	}
	if code, m, _ := e.do(http.MethodGet, "/api/health", nil, nil); code != http.StatusOK || m["status"] != "ok" {
		t.Fatalf("health: %d %v", code, m)
	}
}

func TestAccountsChatsAndMockAdapter(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/accounts", nil, nil)
	if code != http.StatusOK || len(listField(m, "accounts")) != 0 {
		t.Fatalf("initial accounts: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodPost, "/api/accounts", map[string]any{"messenger": "mock"}, nil); code != http.StatusBadRequest {
		t.Fatalf("account without name = %d, want 400", code)
	}

	accountID := e.createMockAccount()
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID, nil, nil)
	if code != http.StatusOK || strField(m, "id") != accountID || strField(m, "messenger") != "mock" {
		t.Fatalf("get account: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodGet, "/api/accounts/missing", nil, nil); code != http.StatusNotFound {
		t.Fatalf("missing account = %d, want 404", code)
	}

	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/capabilities", nil, nil)
	if code != http.StatusOK || len(listField(m, "capabilities")) == 0 && len(m["capabilities"].(map[string]any)) == 0 {
		t.Fatalf("capabilities: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/chats?limit=3&refresh=1", nil, nil)
	if code != http.StatusOK || len(listField(m, "chats")) != 3 {
		t.Fatalf("chats: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/chats/chat-work/messages?limit=2&refresh=1", nil, nil)
	if code != http.StatusOK || len(listField(m, "messages")) != 2 {
		t.Fatalf("messages: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodGet, "/api/accounts/"+accountID+"/chats/chat-work/messages?period=bogus", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad message period = %d, want 400", code)
	}
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/chats/chat-work/members", nil, nil)
	if code != http.StatusOK || len(listField(m, "members")) != 2 {
		t.Fatalf("members: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/contacts", nil, nil)
	if code != http.StatusOK || len(listField(m, "contacts")) != 1 {
		t.Fatalf("contacts: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/accounts/"+accountID+"/info", nil, nil)
	if code != http.StatusOK || strField(m, "id") != accountID {
		t.Fatalf("account info: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/accounts/"+accountID+"/chats/chat-work/mark-read", nil, nil)
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("mark read: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/accounts/"+accountID+"/chats/chat-work/refresh", nil, nil)
	if code != http.StatusOK || strField(m, "source") == "" {
		t.Fatalf("refresh chat: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodPost, "/api/accounts/"+accountID+"/restart", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("restart account = %d", code)
	}

	code, m, _ = e.do(http.MethodPut, "/api/accounts/"+accountID, map[string]any{
		"name": "Renamed", "enabled": false,
	}, nil)
	if code != http.StatusOK || strField(m, "name") != "Renamed" || m["enabled"] != false {
		t.Fatalf("update account: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/accounts/"+accountID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != accountID {
		t.Fatalf("delete account: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodGet, "/api/accounts/"+accountID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("deleted account = %d, want 404", code)
	}
}

func TestClientsPoliciesAndChatAccess(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/clients", nil, nil)
	if code != http.StatusOK || len(listField(m, "clients")) != 0 {
		t.Fatalf("initial clients: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodPost, "/api/clients", map[string]any{}, nil); code != http.StatusBadRequest {
		t.Fatalf("client without name = %d, want 400", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/clients", map[string]any{"name": "CI client", "profile": "READ_ONLY"}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create client: %d %v", code, m)
	}
	if strField(m, "token") == "" {
		t.Fatal("client token missing")
	}
	clientID := strField(objField(m, "client"), "id")
	if clientID == "" {
		t.Fatalf("client id missing: %v", m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/clients", nil, nil)
	if code != http.StatusOK || len(listField(m, "clients")) != 1 {
		t.Fatalf("clients list: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/clients/"+clientID, nil, nil)
	if code != http.StatusOK || strField(m, "id") != clientID {
		t.Fatalf("get client: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPut, "/api/clients/"+clientID, map[string]any{"name": "Renamed client"}, nil)
	if code != http.StatusOK || strField(m, "name") != "Renamed client" {
		t.Fatalf("update client: %d %v", code, m)
	}

	policy := map[string]any{
		"enabled":     true,
		"cache_mode":  "cache_first",
		"permissions": map[string]any{"chats.list": "allow", "messages.send": "deny"},
	}
	code, _, _ = e.do(http.MethodPut, "/api/clients/"+clientID+"/policy", policy, nil)
	if code != http.StatusOK {
		t.Fatalf("put client policy = %d", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/clients/"+clientID+"/rotate-token", nil, nil)
	if code != http.StatusOK || strField(m, "token") == "" {
		t.Fatalf("rotate token: %d %v", code, m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/chat-access-levels", nil, nil)
	if code != http.StatusOK || len(objField(m, "levels")) == 0 {
		t.Fatalf("access levels: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/clients/"+clientID+"/chat-access", map[string]any{
		"chat_id": "chat-work", "level": "read_only",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("set chat access: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/chat-access-preview", map[string]any{
		"client_id": clientID,
		"input":     map[string]any{"operation": "chats.list", "chat_id": "chat-work"},
	}, nil)
	if code != http.StatusOK || strField(m, "decision") == "" {
		t.Fatalf("access preview: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/clients/"+clientID+"/chat-access/chat-work", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("remove chat access: %d %v", code, m)
	}

	// Named policies CRUD and simulation.
	code, m, _ = e.do(http.MethodPost, "/api/policies", map[string]any{
		"name": "Policy One", "config": policy,
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("save policy: %d %v", code, m)
	}
	policyID := strField(m, "id")
	if policyID == "" {
		t.Fatalf("policy id missing: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/policies", nil, nil)
	if code != http.StatusOK || len(listField(m, "policies")) != 1 {
		t.Fatalf("policies list: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/policies/"+policyID, nil, nil)
	if code != http.StatusOK || strField(m, "name") != "Policy One" {
		t.Fatalf("get policy: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPut, "/api/policies/"+policyID, map[string]any{
		"name": "Policy Two", "config": policy,
	}, nil)
	if code != http.StatusOK || strField(m, "name") != "Policy Two" {
		t.Fatalf("update policy: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/policies/simulate", map[string]any{
		"policy_id": policyID,
		"input":     map[string]any{"operation": "chats.list"},
	}, nil)
	if code != http.StatusOK || strField(m, "decision") == "" {
		t.Fatalf("simulate policy: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/policies/"+policyID, nil, nil)
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("delete policy: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/clients/"+clientID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != clientID {
		t.Fatalf("delete client: %d %v", code, m)
	}
}

func TestAIProjectsKnowledgeMemoryAndTestSessions(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()
	accountID := e.createMockAccount()

	code, m, _ := e.do(http.MethodGet, "/api/ai/stats", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("ai stats: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/providers", nil, nil)
	if code != http.StatusOK || m["templates"] == nil {
		t.Fatalf("ai providers: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/dashboard?days=7&page=1&page_size=5", nil, nil)
	if code != http.StatusOK {
		t.Fatalf("ai dashboard: %d %v", code, m)
	}

	// Memory files.
	code, m, _ = e.do(http.MethodGet, "/api/ai/memory-files", nil, nil)
	if code != http.StatusOK || listField(m, "files") == nil {
		t.Fatalf("memory files list: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memory-files", map[string]any{
		"title": "Notes", "content": "Initial content",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("create memory file: %d %v", code, m)
	}
	fileID := strField(m, "id")
	if fileID == "" {
		t.Fatalf("memory file id missing: %v", m)
	}
	code, m, _ = e.do(http.MethodPut, "/api/ai/memory-files/"+fileID, map[string]any{
		"title": "Notes 2", "content": "Updated content",
	}, nil)
	if code != http.StatusOK || strField(m, "title") != "Notes 2" {
		t.Fatalf("update memory file: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/memory-files/"+fileID+"/active", map[string]any{"active": false}, nil)
	if code != http.StatusOK || m["active"] != false {
		t.Fatalf("toggle memory file: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodDelete, "/api/ai/memory-files/"+fileID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete memory file = %d", code)
	}

	// Projects.
	code, m, _ = e.do(http.MethodPost, "/api/ai/projects", map[string]any{
		"name": "Support", "description": "Test project",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("create project: %d %v", code, m)
	}
	projectID := strField(m, "id")
	if projectID == "" {
		t.Fatalf("project id missing: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/projects", nil, nil)
	if code != http.StatusOK || len(listField(m, "projects")) != 1 {
		t.Fatalf("projects list: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/projects/"+projectID, nil, nil)
	if code != http.StatusOK || strField(m, "id") != projectID {
		t.Fatalf("get project: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPut, "/api/ai/projects/"+projectID, map[string]any{
		"name": "Support 2", "description": "Updated",
	}, nil)
	if code != http.StatusOK || strField(m, "name") != "Support 2" {
		t.Fatalf("update project: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/shared-groups", nil, nil)
	if code != http.StatusOK || len(listField(m, "groups")) != 1 {
		t.Fatalf("shared groups: %d %v", code, m)
	}

	// Knowledge.
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge", map[string]any{
		"account_id": accountID, "title": "FAQ", "content": "Answer is 42", "kind": "fact",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("add knowledge: %d %v", code, m)
	}
	knowledgeID := strField(m, "id")
	if knowledgeID == "" {
		t.Fatalf("knowledge id missing: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/knowledge?account_id="+accountID, nil, nil)
	if code != http.StatusOK || len(listField(m, "items"))+len(listField(m, "knowledge")) == 0 {
		t.Fatalf("knowledge list: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/ai/knowledge/"+knowledgeID+"/active", map[string]any{"active": false}, nil)
	if code != http.StatusOK {
		t.Fatalf("toggle knowledge: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodDelete, "/api/ai/knowledge/"+knowledgeID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != knowledgeID {
		t.Fatalf("delete knowledge: %d %v", code, m)
	}

	// Test sessions.
	code, m, _ = e.do(http.MethodPost, "/api/ai/test-sessions", map[string]any{
		"account_id": accountID, "title": "Simulation",
	}, nil)
	if code != http.StatusOK {
		t.Fatalf("create test session: %d %v", code, m)
	}
	sessionID := strField(m, "id")
	if sessionID == "" {
		t.Fatalf("test session id missing: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/test-sessions?account_id="+accountID, nil, nil)
	if code != http.StatusOK || len(listField(m, "sessions")) != 1 {
		t.Fatalf("list test sessions: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/ai/test-sessions/"+sessionID, nil, nil)
	if code != http.StatusOK || strField(objField(m, "session"), "id") != sessionID {
		t.Fatalf("get test session: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodDelete, "/api/ai/test-sessions/"+sessionID, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("delete test session = %d", code)
	}

	code, m, _ = e.do(http.MethodDelete, "/api/ai/projects/"+projectID, nil, nil)
	if code != http.StatusOK || strField(m, "deleted") != projectID {
		t.Fatalf("delete project: %d %v", code, m)
	}
}

func TestOpsSettingsAuditAndTOTP(t *testing.T) {
	e := newTestEnv(t)
	e.setupAdmin()

	code, m, _ := e.do(http.MethodGet, "/api/settings", nil, nil)
	if code != http.StatusOK || m["config"] == nil || m["emergency"] == nil {
		t.Fatalf("get settings: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodPut, "/api/settings", map[string]any{"language": "fr"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad language = %d, want 400", code)
	}
	code, m, _ = e.do(http.MethodPut, "/api/settings", map[string]any{"language": "ru"}, nil)
	if code != http.StatusOK || m["ok"] != true {
		t.Fatalf("put settings: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/settings", nil, nil)
	if code != http.StatusOK || strField(objField(m, "settings"), "ui.language") != "ru" {
		t.Fatalf("language preference not persisted: %d %v", code, m)
	}

	code, m, _ = e.do(http.MethodGet, "/api/emergency", nil, nil)
	if code != http.StatusOK || m["global_read_only"] != false {
		t.Fatalf("get emergency: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPut, "/api/emergency", map[string]any{"global_read_only": true}, nil)
	if code != http.StatusOK || m["global_read_only"] != true {
		t.Fatalf("set emergency: %d %v", code, m)
	}
	code, _, _ = e.do(http.MethodPut, "/api/emergency", map[string]any{"global_read_only": false}, nil)
	if code != http.StatusOK {
		t.Fatalf("reset emergency = %d", code)
	}

	for _, path := range []string{
		"/api/audit?limit=10", "/api/audit/stats", "/api/stats", "/api/diagnostics",
		"/api/approvals", "/api/outbox", "/api/exports", "/api/public/status",
	} {
		if code, _, _ := e.do(http.MethodGet, path, nil, nil); code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, code)
		}
	}
	code, m, _ = e.do(http.MethodGet, "/api/audit", nil, nil)
	if code != http.StatusOK || len(listField(m, "events")) == 0 {
		t.Fatalf("audit events missing: %d %v", code, m)
	}

	// TOTP lifecycle: setup -> enable -> status -> disable via recovery code.
	code, m, _ = e.do(http.MethodGet, "/api/totp/status", nil, nil)
	if code != http.StatusOK || m["enabled"] != false {
		t.Fatalf("totp status: %d %v", code, m)
	}
	code, m, _ = e.do(http.MethodPost, "/api/totp/setup", nil, nil)
	if code != http.StatusOK || strField(m, "secret") == "" {
		t.Fatalf("totp setup: %d %v", code, m)
	}
	secret := strField(m, "secret")
	if qr := strField(m, "qr_png"); !strings.HasPrefix(qr, "data:image/png;base64,") {
		t.Fatalf("totp setup must return a PNG QR code, got %q", qr)
	}
	if !strings.Contains(strField(m, "otpauth_url"), "issuer=OmniGate") {
		t.Fatalf("totp otpauth issuer must be OmniGate, got %q", strField(m, "otpauth_url"))
	}
	code, m, _ = e.do(http.MethodPost, "/api/totp/enable", map[string]any{
		"code": auth.TOTPCode(secret, uint64(time.Now().Unix()/30)),
	}, nil)
	if code != http.StatusOK || m["enabled"] != true {
		t.Fatalf("totp enable: %d %v", code, m)
	}
	recovery := listField(m, "recovery_codes")
	if len(recovery) != 8 {
		t.Fatalf("recovery codes: %v", m)
	}
	code, m, _ = e.do(http.MethodGet, "/api/totp/status", nil, nil)
	if code != http.StatusOK || m["enabled"] != true {
		t.Fatalf("totp enabled status: %d %v", code, m)
	}
	if code, _, _ := e.do(http.MethodPost, "/api/totp/disable", map[string]any{"code": "000000"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("bad totp disable = %d, want 401", code)
	}
	code, m, _ = e.do(http.MethodPost, "/api/totp/disable", map[string]any{"code": recovery[0]}, nil)
	if code != http.StatusOK || m["enabled"] != false {
		t.Fatalf("totp disable with recovery: %d %v", code, m)
	}
}

func TestStatusForErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
	}{
		{nil, http.StatusOK},
		{core.ErrNotFound, http.StatusNotFound},
		{errors.New("resource not found"), http.StatusNotFound},
		{errors.New("unsupported operation"), http.StatusNotImplemented},
		{errors.New("already exists"), http.StatusConflict},
		{errors.New("cannot be changed"), http.StatusConflict},
		{&core.PolicyError{Operation: "x"}, http.StatusForbidden},
		{errors.New("invalid input"), http.StatusBadRequest},
		{errors.New("something else"), http.StatusBadRequest},
	}
	for _, tc := range cases {
		if got := statusForError(tc.err); got != tc.want {
			t.Errorf("statusForError(%v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}
