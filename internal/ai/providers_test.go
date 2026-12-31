package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompleteDetailedJSONModeAndUsage(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &gotBody); err != nil {
			t.Errorf("request body is not valid JSON: %v", err)
		}
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"content":"{\"action\":\"reply\",\"reply\":\"hi\"}"}}],
			"usage":{
				"prompt_tokens":100,
				"completion_tokens":20,
				"total_tokens":120,
				"prompt_tokens_details":{"cached_tokens":64}
			}
		}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": srv.URL,
		"api_key": "k", "model": "syn:large:text", "api_format": FormatChatCompletions,
	})
	res, err := NewClient(cfg).CompleteDetailed(context.Background(), "sess", []Message{{Role: "user", Content: "hi"}}, CompletionOptions{JSONMode: true})
	if err != nil {
		t.Fatalf("CompleteDetailed: %v", err)
	}
	if res.Text != `{"action":"reply","reply":"hi"}` {
		t.Fatalf("unexpected text %q", res.Text)
	}
	if res.Usage.PromptTokens != 100 || res.Usage.CompletionTokens != 20 || res.Usage.TotalTokens != 120 || res.Usage.CachedTokens != 64 {
		t.Fatalf("unexpected usage %+v", res.Usage)
	}
	rf, ok := gotBody["response_format"].(map[string]any)
	if !ok || rf["type"] != "json_object" {
		t.Fatalf("expected response_format json_object, got %#v", gotBody["response_format"])
	}
}

func TestCompleteDetailedVisionContentParts(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"picture of a cat"}}]}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": srv.URL,
		"api_key": "k", "model": "syn:large:vision", "api_format": FormatChatCompletions,
	})
	img := ImagePart{MimeType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47}}
	res, err := NewClient(cfg).CompleteDetailed(context.Background(), "sess", []Message{
		{Role: "system", Content: "describe images"},
		{Role: "user", Content: "what is in this photo?"},
	}, CompletionOptions{Images: []ImagePart{img}})
	if err != nil {
		t.Fatalf("CompleteDetailed vision: %v", err)
	}
	if res.Text != "picture of a cat" {
		t.Fatalf("unexpected text %q", res.Text)
	}
	msgs, ok := gotBody["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("unexpected messages payload %#v", gotBody["messages"])
	}
	userMsg := msgs[1].(map[string]any)
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 content parts, got %#v", userMsg["content"])
	}
	imgPart := parts[1].(map[string]any)
	if imgPart["type"] != "image_url" {
		t.Fatalf("expected image_url part, got %#v", imgPart)
	}
	url := imgPart["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Fatalf("expected data URL prefix, got %q", url)
	}
}

func TestCompleteDetailedToleratesMissingUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": srv.URL,
		"api_key": "k", "model": "m", "api_format": FormatChatCompletions,
	})
	res, err := NewClient(cfg).CompleteDetailed(context.Background(), "sess", []Message{{Role: "user", Content: "hi"}}, CompletionOptions{})
	if err != nil {
		t.Fatalf("CompleteDetailed without usage: %v", err)
	}
	if res.Text != "ok" || res.Usage != (Usage{}) {
		t.Fatalf("unexpected result %+v", res)
	}
}

func TestCompleteDetailedAnthropicUsageAndEmptyError(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == "empty" {
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"   "}],"usage":{"input_tokens":5,"output_tokens":0}}`))
			return
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"answer"}],"usage":{"input_tokens":30,"output_tokens":7,"cache_read_input_tokens":12}}`))
	}))
	defer srv.Close()
	cfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": srv.URL,
		"api_key": "k", "model": "claude-sonnet-4", "api_format": FormatAnthropicMessages,
	})
	res, err := NewClient(cfg).CompleteDetailed(context.Background(), "sess", []Message{{Role: "user", Content: "hi"}}, CompletionOptions{})
	if err != nil {
		t.Fatalf("CompleteDetailed anthropic: %v", err)
	}
	if res.Usage.PromptTokens != 30 || res.Usage.CompletionTokens != 7 || res.Usage.CachedTokens != 12 || res.Usage.TotalTokens != 37 {
		t.Fatalf("unexpected anthropic usage %+v", res.Usage)
	}
	mode = "empty"
	if _, err := NewClient(cfg).CompleteDetailed(context.Background(), "sess", []Message{{Role: "user", Content: "hi"}}, CompletionOptions{}); err == nil {
		t.Fatalf("expected empty response error")
	}
}

func TestCompleteJSONModeIgnoresAnthropicFormat(t *testing.T) {
	body, err := buildCompletionBodyWithOptions(Config{Model: "claude", MaxTokens: 100}, FormatAnthropicMessages,
		[]Message{{Role: "user", Content: "hi"}}, CompletionOptions{JSONMode: true})
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	m, ok := body.(map[string]any)
	if !ok {
		t.Fatalf("unexpected body type %T", body)
	}
	if _, exists := m["response_format"]; exists {
		t.Fatalf("anthropic format should not receive response_format: %#v", m)
	}
}

func TestClientModels(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"id":"b-model"},{"id":"a-model"},{"id":"b-model"}]}`))
	}))
	defer srv.Close()
	cfg, err := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": srv.URL,
		"api_key": "secret-key", "model": "m",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	models, err := NewClient(cfg).Models(context.Background())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 2 || models[0] != "a-model" || models[1] != "b-model" {
		t.Fatalf("unexpected models %v", models)
	}
	if gotPath != "/models" {
		t.Fatalf("unexpected models path %q", gotPath)
	}

	// opencode-console uses /v1/models relative to its base.
	consoleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer consoleSrv.Close()
	consoleCfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenCodeConsole, "base_url": consoleSrv.URL, "api_key": "k", "model": "m",
	})
	if _, err := NewClient(consoleCfg).Models(context.Background()); err != nil {
		t.Fatalf("console Models: %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("unexpected console models path %q", gotPath)
	}

	// HTTP errors are sanitized and never leak the API key.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid token secret-key"}`))
	}))
	defer errSrv.Close()
	errCfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": errSrv.URL, "api_key": "secret-key", "model": "m",
	})
	if _, err := NewClient(errCfg).Models(context.Background()); err == nil {
		t.Fatalf("expected error for unauthorized models request")
	} else if strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("models error leaks API key: %v", err)
	}

	// Empty list is an error.
	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer emptySrv.Close()
	emptyCfg, _ := ParseConfig(map[string]any{
		"provider": ProviderOpenAICompatible, "base_url": emptySrv.URL, "api_key": "k", "model": "m",
	})
	if _, err := NewClient(emptyCfg).Models(context.Background()); err == nil {
		t.Fatalf("expected error for empty model list")
	}
}
