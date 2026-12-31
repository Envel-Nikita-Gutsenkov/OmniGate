package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"private-gateway/internal/core"
)

func newTestClientToken(t *testing.T, srv *core.Service, admin core.Identity, name string) (core.Identity, string) {
	t.Helper()
	ctx := context.Background()
	_, token, err := srv.CreateClient(ctx, admin, core.ClientInput{Name: name, Policy: mcpAllowAllPolicy()})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	id, err := srv.AuthenticateClient(ctx, token)
	if err != nil {
		t.Fatalf("authenticate client: %v", err)
	}
	return id, token
}

func TestHandleRPCProtocolErrorsAndMethods(t *testing.T) {
	env := newMCPTestEnv(t)
	client := env.createClient("rpc-client", mcpAllowAllPolicy())

	decode := func(t *testing.T, raw []byte) map[string]any {
		t.Helper()
		parsed := map[string]any{}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("invalid response JSON %q: %v", raw, err)
		}
		return parsed
	}

	t.Run("parse error", func(t *testing.T) {
		m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte("{bad")))
		if code := int(objFieldTest(t, m, "error")["code"].(float64)); code != -32700 {
			t.Fatalf("code = %d", code)
		}
	})

	t.Run("invalid request version", func(t *testing.T) {
		m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"1.0","id":1,"method":"ping"}`)))
		if m["id"] == nil {
			t.Fatal("expected id echoed")
		}
		if code := int(objFieldTest(t, m, "error")["code"].(float64)); code != -32600 {
			t.Fatalf("code = %d", code)
		}
	})

	t.Run("notification no id", func(t *testing.T) {
		if out := env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","method":"ping"}`)); len(out) != 0 {
			t.Fatalf("notification response = %q", out)
		}
		// Explicit null id is not a notification.
		out := env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":null,"method":"ping"}`))
		if len(out) == 0 {
			t.Fatal("null id should receive a response")
		}
	})

	t.Run("ping and initialized", func(t *testing.T) {
		for _, method := range []string{"ping", "initialized", "notifications/initialized"} {
			m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"`+method+`"}`)))
			if _, ok := m["result"]; !ok {
				t.Fatalf("%s result missing: %v", method, m)
			}
		}
	})

	t.Run("list endpoints", func(t *testing.T) {
		for _, method := range []string{"resources/list", "resources/templates/list", "prompts/list", "tools/list"} {
			m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"`+method+`"}`)))
			if _, ok := m["result"]; !ok {
				t.Fatalf("%s result missing: %v", method, m)
			}
		}
	})

	t.Run("unknown method", func(t *testing.T) {
		m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"does/not/exist"}`)))
		e := objFieldTest(t, m, "error")
		if int(e["code"].(float64)) != -32601 || !strings.Contains(e["message"].(string), "does/not/exist") {
			t.Fatalf("unexpected error: %v", e)
		}
	})

	t.Run("tools call invalid params", func(t *testing.T) {
		for _, body := range []string{
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"   "}}`,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":"oops"}`,
		} {
			m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(body)))
			if e := objFieldTest(t, m, "error"); e == nil || int(e["code"].(float64)) != -32602 {
				t.Fatalf("params body %s: %v", body, m)
			}
		}
	})

	t.Run("tools call error and success shapes", func(t *testing.T) {
		m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`)))
		res := objFieldTest(t, m, "result")
		if res["isError"] != true {
			t.Fatalf("expected isError: %v", res)
		}
		sc := objFieldTest(t, res, "structuredContent")
		if !strings.Contains(sc["error"].(string), "unknown tool") {
			t.Fatalf("structured error: %v", sc)
		}

		m = decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_profile"}}`)))
		res = objFieldTest(t, m, "result")
		if res["isError"] != false {
			t.Fatalf("expected success: %v", res)
		}
		content := res["content"].([]any)
		if len(content) != 1 || content[0].(map[string]any)["type"] != "text" {
			t.Fatalf("content shape: %v", content)
		}
		sc = objFieldTest(t, res, "structuredContent")
		if sc["client_id"] != client.ID {
			t.Fatalf("structured profile client_id = %v", sc["client_id"])
		}
	})

	t.Run("emergency disabled", func(t *testing.T) {
		if err := env.svc.SetEmergency(env.ctx, core.EmergencyState{DisableMCP: true}); err != nil {
			t.Fatalf("set emergency: %v", err)
		}
		t.Cleanup(func() { _ = env.svc.SetEmergency(env.ctx, core.EmergencyState{}) })
		m := decode(t, env.srv.HandleRPC(env.ctx, client, []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)))
		if m["id"] != nil {
			t.Fatalf("disabled response should not echo id: %v", m)
		}
		e := objFieldTest(t, m, "error")
		if int(e["code"].(float64)) != -32000 || !strings.Contains(e["message"].(string), "disabled") {
			t.Fatalf("disabled error: %v", e)
		}
	})
}

func objFieldTest(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("field %q is %T in %v", key, m[key], m)
	}
	return v
}

func TestBearerTokenAndLoopback(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"Bearer abc", "abc"},
		{"bearer   abc  ", "abc"},
		{"BEARER abc", "abc"},
		{"Basic abc", ""},
		{"Bearer ", ""},
		{"Bearer", ""},
	}
	for _, tc := range cases {
		if got := bearerToken(tc.in); got != tc.want {
			t.Fatalf("bearerToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	loop := map[string]bool{
		"127.0.0.1:1234": true,
		"127.0.0.1":      true,
		"[::1]:8080":     true,
		"::1":            true,
		"8.8.8.8:443":    false,
		"example.com:80": false,
		"not-an-ip":      false,
	}
	for addr, want := range loop {
		if got := isLoopback(addr); got != want {
			t.Fatalf("isLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestHTTPHandlerBehavior(t *testing.T) {
	env := newMCPTestEnv(t)
	_, token := newTestClientToken(t, env.svc, env.admin, "http-client")
	handler := env.srv.HTTPHandler()

	do := func(method, remote, auth, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
		req.RemoteAddr = remote
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("remote access disabled", func(t *testing.T) {
		rec := do(http.MethodPost, "8.8.8.8:1234", "Bearer "+token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("security headers missing: %v", rec.Header())
		}
		env.srv.cfg.MCP.RemoteAccess = true
		t.Cleanup(func() { env.srv.cfg.MCP.RemoteAccess = false })
	})

	t.Run("method not allowed", func(t *testing.T) {
		rec := do(http.MethodGet, "127.0.0.1:1", "", "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
			t.Fatalf("status=%d allow=%q", rec.Code, rec.Header().Get("Allow"))
		}
	})

	t.Run("auth failures", func(t *testing.T) {
		rec := do(http.MethodPost, "127.0.0.1:1", "", `{}`)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != `Bearer realm="mcp"` {
			t.Fatalf("missing token: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
		rec = do(http.MethodPost, "127.0.0.1:1", "Bearer bad-token", `{}`)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "invalid_token") {
			t.Fatalf("bad token: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	})

	t.Run("admin token rejected", func(t *testing.T) {
		_, adminToken, err := env.svc.CreateClient(env.ctx, env.admin, core.ClientInput{
			Name: "admin-client", IsAdmin: true, Policy: mcpAllowAllPolicy(),
		})
		if err != nil {
			t.Fatalf("create admin client: %v", err)
		}
		rec := do(http.MethodPost, "127.0.0.1:1", "Bearer "+adminToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("admin token status = %d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("oversized body", func(t *testing.T) {
		rec := do(http.MethodPost, "127.0.0.1:1", "Bearer "+token, strings.Repeat("x", (1<<20)+10))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d", rec.Code)
		}
	})

	t.Run("valid request and notification", func(t *testing.T) {
		rec := do(http.MethodPost, "127.0.0.1:1", "bearer "+token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("valid: %d %v", rec.Code, rec.Header())
		}
		var m map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("response JSON: %v", err)
		}
		if _, ok := m["result"]; !ok {
			t.Fatalf("missing result: %v", m)
		}

		rec = do(http.MethodPost, "127.0.0.1:1", "Bearer "+token, `{"jsonrpc":"2.0","method":"ping"}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("notification status = %d", rec.Code)
		}
	})

	t.Run("emergency disabled", func(t *testing.T) {
		if err := env.svc.SetEmergency(env.ctx, core.EmergencyState{DisableMCP: true}); err != nil {
			t.Fatalf("set emergency: %v", err)
		}
		t.Cleanup(func() { _ = env.svc.SetEmergency(env.ctx, core.EmergencyState{}) })
		rec := do(http.MethodPost, "127.0.0.1:1", "Bearer "+token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
		}
	})
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestServeStdio(t *testing.T) {
	env := newMCPTestEnv(t)
	_, token := newTestClientToken(t, env.svc, env.admin, "stdio-client")

	in := "\n   \n" +
		`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n" +
		`{bad json` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"initialize"}` + "\n"
	var out bytes.Buffer
	if err := env.srv.ServeStdio(env.ctx, token, strings.NewReader(in), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 response lines, got %d: %q", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[1], "parse error") || !strings.Contains(lines[2], "get_profile") {
		t.Fatalf("unexpected stdio responses: %q", lines)
	}

	if err := env.srv.ServeStdio(env.ctx, "invalid-token", strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("invalid token error: %v", err)
	}

	_, adminToken, err := env.svc.CreateClient(env.ctx, env.admin, core.ClientInput{
		Name: "stdio-admin", IsAdmin: true, Policy: mcpAllowAllPolicy(),
	})
	if err != nil {
		t.Fatalf("create admin client: %v", err)
	}
	if err := env.srv.ServeStdio(env.ctx, adminToken, strings.NewReader(""), &out); err == nil || !strings.Contains(err.Error(), "administrator tokens") {
		t.Fatalf("admin token error: %v", err)
	}

	// Writer failure is propagated.
	if err := env.srv.ServeStdio(env.ctx, token, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failingWriter{}); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("writer error: %v", err)
	}
}
