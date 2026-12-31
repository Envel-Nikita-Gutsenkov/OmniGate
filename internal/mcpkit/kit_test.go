package mcpkit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func newTestCatalog() *Catalog {
	c := NewCatalog("demo", "2.0", "demo instructions")
	c.Add(Tool{
		Name:        "echo",
		Description: "Echo text",
		Required:    []string{"text"},
		Props: map[string]any{
			"text":  Prop("string", "text to echo"),
			"upper": Prop("boolean", "uppercase"),
		},
		Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
			text, _ := ArgStr(args, "text")
			upper, _ := ArgBool(args, "upper", false)
			if upper {
				text = strings.ToUpper(text)
			}
			return map[string]any{"text": text}, nil
		},
	})
	c.Add(Tool{
		Name:        "fail",
		Description: "Always fails",
		Props:       map[string]any{},
		Handler: func(context.Context, map[string]any) (map[string]any, error) {
			return nil, context.DeadlineExceeded
		},
	})
	return c
}

func rpc(t *testing.T, c *Catalog, body string) map[string]any {
	t.Helper()
	out := c.HandleRPC(context.Background(), []byte(body))
	if out == nil {
		return nil
	}
	var resp map[string]any
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("invalid JSON response %q: %v", out, err)
	}
	return resp
}

func TestHandleRPCParseAndValidate(t *testing.T) {
	c := newTestCatalog()
	if got := rpc(t, c, `{`); got["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Fatalf("expected parse error, got %#v", got)
	}
	if got := rpc(t, c, `{"id":1,"method":"tools/list"}`); got["error"].(map[string]any)["code"].(float64) != -32600 {
		t.Fatalf("expected invalid request, got %#v", got)
	}
	if got := c.HandleRPC(context.Background(), []byte(`{"jsonrpc":"2.0","method":"tools/list"}`)); got != nil {
		t.Fatalf("notification should not produce response, got %s", got)
	}
}

func TestHandleRPCLifecycleAndDiscovery(t *testing.T) {
	c := newTestCatalog()
	init := rpc(t, c, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	result := init["result"].(map[string]any)
	if result["protocolVersion"] != Protocol {
		t.Fatalf("unexpected protocol: %#v", result["protocolVersion"])
	}
	if result["instructions"] != "demo instructions" {
		t.Fatalf("unexpected instructions: %#v", result["instructions"])
	}

	list := rpc(t, c, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("want 2 tools, got %d", len(tools))
	}
	first := tools[0].(map[string]any)
	if first["name"] != "echo" {
		t.Fatalf("tools must be sorted by name, got %#v", first["name"])
	}
	schema := first["inputSchema"].(map[string]any)
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("unexpected schema: %#v", schema)
	}
	if req := schema["required"].([]any); len(req) != 1 || req[0] != "text" {
		t.Fatalf("unexpected required: %#v", schema["required"])
	}

	for _, method := range []string{"notifications/initialized", "ping", "resources/list", "resources/templates/list", "prompts/list"} {
		resp := rpc(t, c, `{"jsonrpc":"2.0","id":3,"method":"`+method+`"}`)
		if resp["error"] != nil || resp["result"] == nil {
			t.Fatalf("%s failed: %#v", method, resp)
		}
	}
	unknown := rpc(t, c, `{"jsonrpc":"2.0","id":4,"method":"nope"}`)
	if unknown["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("expected method-not-found, got %#v", unknown)
	}
}

func TestHandleRPCToolCall(t *testing.T) {
	c := newTestCatalog()
	ok := rpc(t, c, `{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"echo","arguments":{"text":"hi","upper":true}}}`)
	res := ok["result"].(map[string]any)
	if res["isError"] != false {
		t.Fatalf("expected success: %#v", res)
	}
	sc := res["structuredContent"].(map[string]any)
	if sc["text"] != "HI" {
		t.Fatalf("unexpected structured content: %#v", sc)
	}

	bad := rpc(t, c, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"arguments":{}}}`)
	if bad["error"].(map[string]any)["code"].(float64) != -32602 {
		t.Fatalf("expected invalid params: %#v", bad)
	}
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"missing"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"fail"}}`,
	} {
		resp := rpc(t, c, body)
		result := resp["result"].(map[string]any)
		if result["isError"] != true {
			t.Fatalf("expected tool error for %s: %#v", body, resp)
		}
	}
}

func TestCatalogRegistrationAndHelpers(t *testing.T) {
	c := NewCatalog("n", "v", "")
	c.Add(Tool{Name: "b", Props: map[string]any{"x": Prop("string", "x")}})
	c.Add(Tool{Name: "a"})
	c.Add(Tool{Name: "b", Description: "replaced", Props: map[string]any{"x": Prop("string", "x")}})
	if names := c.Names(); len(names) != 2 || names[0] != "b" || names[1] != "a" {
		t.Fatalf("unexpected names: %#v", names)
	}
	defs := c.ToolDefs()
	if defs[0]["name"] != "a" || defs[1]["description"] != "replaced" {
		t.Fatalf("unexpected defs: %#v", defs)
	}

	s, err := ArgStr(map[string]any{"k": "  v "}, "k")
	if err != nil || s != "v" {
		t.Fatalf("ArgStr: %q %v", s, err)
	}
	if s, err := ArgStr(nil, "k"); err != nil || s != "" {
		t.Fatalf("ArgStr missing: %q %v", s, err)
	}
	if _, err := ArgStr(map[string]any{"k": 1}, "k"); err == nil {
		t.Fatal("ArgStr must reject non-string")
	}
	if s, _ := ArgRawStr(map[string]any{"k": "  v "}, "k"); s != "  v " {
		t.Fatalf("ArgRawStr trimmed: %q", s)
	}
	if _, err := ArgRawStr(map[string]any{"k": 1}, "k"); err == nil {
		t.Fatal("ArgRawStr must reject non-string")
	}
	if _, err := ArgReqStr(map[string]any{}, "k"); err == nil {
		t.Fatal("ArgReqStr must require a value")
	}
	if s, _ := ArgReqStr(map[string]any{"k": " ok "}, "k"); s != "ok" {
		t.Fatalf("ArgReqStr: %q", s)
	}
	if n, _ := ArgInt(map[string]any{"k": float64(99)}, "k", 5, 1, 10); n != 10 {
		t.Fatalf("ArgInt max clamp: %d", n)
	}
	if n, _ := ArgInt(map[string]any{"k": float64(-3)}, "k", 5, 1, 10); n != 1 {
		t.Fatalf("ArgInt min clamp: %d", n)
	}
	if n, _ := ArgInt(map[string]any{}, "k", 5, 1, 10); n != 5 {
		t.Fatalf("ArgInt default: %d", n)
	}
	if _, err := ArgInt(map[string]any{"k": 1.5}, "k", 5, 1, 10); err == nil {
		t.Fatal("ArgInt must reject fractional values")
	}
	if _, err := ArgInt(map[string]any{"k": "1"}, "k", 5, 1, 10); err == nil {
		t.Fatal("ArgInt must reject strings")
	}
	if b, _ := ArgBool(map[string]any{"k": true}, "k", false); !b {
		t.Fatal("ArgBool true")
	}
	if b, _ := ArgBool(nil, "k", true); !b {
		t.Fatal("ArgBool default")
	}
	if _, err := ArgBool(map[string]any{"k": "true"}, "k", false); err == nil {
		t.Fatal("ArgBool must reject non-bool")
	}
	enum := PropEnum("pick", "a", "b")
	if enum["type"] != "string" {
		t.Fatalf("PropEnum: %#v", enum)
	}
}
