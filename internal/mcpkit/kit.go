// Package mcpkit provides a small, dependency-free MCP JSON-RPC layer used by
// the optional module endpoints (browser, drive). The core gateway MCP server
// keeps its own richer catalog; modules share this compact implementation.
package mcpkit

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Protocol is the MCP protocol revision advertised to clients.
const Protocol = "2025-03-26"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Tool describes one MCP tool.
type Tool struct {
	Name        string
	Description string
	Required    []string
	Props       map[string]any
	Handler     func(ctx context.Context, args map[string]any) (map[string]any, error)
}

// Catalog is a named set of tools exposed over MCP JSON-RPC.
type Catalog struct {
	Name         string
	Version      string
	Instructions string

	tools map[string]Tool
	order []string
}

// NewCatalog creates an empty catalog.
func NewCatalog(name, version, instructions string) *Catalog {
	return &Catalog{Name: name, Version: version, Instructions: instructions, tools: map[string]Tool{}}
}

// Add registers a tool. Duplicate names overwrite the previous definition.
func (c *Catalog) Add(t Tool) {
	if _, ok := c.tools[t.Name]; !ok {
		c.order = append(c.order, t.Name)
	}
	c.tools[t.Name] = t
}

// Names returns registered tool names in registration order.
func (c *Catalog) Names() []string { return append([]string(nil), c.order...) }

// ToolDefs returns MCP tools/list descriptors sorted by name.
func (c *Catalog) ToolDefs() []map[string]any {
	names := append([]string(nil), c.order...)
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		t := c.tools[n]
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": ObjSchema(t.Required, t.Props),
		})
	}
	return out
}

// CallTool validates arguments and invokes a tool.
func (c *Catalog) CallTool(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	t, ok := c.tools[name]
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	for k := range args {
		if _, ok := t.Props[k]; !ok {
			return nil, fmt.Errorf("unexpected argument %q", k)
		}
	}
	for _, req := range t.Required {
		if _, ok := args[req]; !ok {
			return nil, fmt.Errorf("missing required argument %q", req)
		}
	}
	return t.Handler(ctx, args)
}

// HandleRPC processes one JSON-RPC request body and returns the response body.
// Notifications produce a nil slice.
func (c *Catalog) HandleRPC(ctx context.Context, raw []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return mustMarshal(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}})
	}
	if req.JSONRPC != "2.0" {
		return mustMarshal(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "invalid request"}})
	}
	if len(req.ID) == 0 {
		return nil
	}
	resp := c.dispatch(ctx, req)
	return mustMarshal(resp)
}

func (c *Catalog) dispatch(ctx context.Context, req rpcRequest) rpcResponse {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": Protocol,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo":   map[string]any{"name": c.Name, "version": c.Version},
			"instructions": c.Instructions,
		}
	case "notifications/initialized", "initialized":
		resp.Result = map[string]any{}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": c.ToolDefs()}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: name and arguments required"}
			return resp
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}
		res, err := c.CallTool(ctx, p.Name, p.Arguments)
		if err != nil {
			resp.Result = map[string]any{
				"content":           []map[string]any{{"type": "text", "text": err.Error()}},
				"isError":           true,
				"structuredContent": map[string]any{"error": err.Error()},
			}
			return resp
		}
		text, _ := json.Marshal(res)
		resp.Result = map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"structuredContent": res,
			"isError":           false,
		}
	case "resources/list":
		resp.Result = map[string]any{"resources": []any{}}
	case "resources/templates/list":
		resp.Result = map[string]any{"resourceTemplates": []any{}}
	case "prompts/list":
		resp.Result = map[string]any{"prompts": []any{}}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal error"}}`)
	}
	return b
}

// ---- schema and argument helpers ----

// ObjSchema builds a strict JSON schema object.
func ObjSchema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// Prop builds a property schema.
func Prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

// PropEnum builds an enumerated string property schema.
func PropEnum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

// ArgStr returns a trimmed string argument ("" when absent or null).
func ArgStr(args map[string]any, key string) (string, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %q must be a string", key)
	}
	return strings.TrimSpace(s), nil
}

// ArgRawStr returns a string argument without trimming (useful for file content).
func ArgRawStr(args map[string]any, key string) (string, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("argument %q must be a string", key)
	}
	return s, nil
}

// ArgReqStr returns a required non-empty string argument.
func ArgReqStr(args map[string]any, key string) (string, error) {
	s, err := ArgStr(args, key)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", fmt.Errorf("argument %q is required", key)
	}
	return s, nil
}

// ArgInt returns an integer argument clamped to [min, max] with a fallback.
func ArgInt(args map[string]any, key string, def, min, max int) (int, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, nil
	}
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) {
		return 0, fmt.Errorf("argument %q must be an integer", key)
	}
	n := int(f)
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n, nil
}

// ArgBool returns a boolean argument with a default.
func ArgBool(args map[string]any, key string, def bool) (bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("argument %q must be a boolean", key)
	}
	return b, nil
}
