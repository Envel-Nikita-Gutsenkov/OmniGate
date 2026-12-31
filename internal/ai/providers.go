package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Message is one chat message passed to a provider.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Usage captures token accounting returned by a provider. Missing fields are
// tolerated and default to zero (some providers omit usage for some models).
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	CachedTokens     int `json:"cached_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ImagePart is an optional image attached to a vision request. Either Data
// (raw bytes, base64-encoded before sending) or URL (a data or remote URL) is
// used; Data takes precedence.
type ImagePart struct {
	MimeType string
	Data     []byte
	URL      string
}

// dataURL renders the part as a data URL suitable for OpenAI vision payloads.
func (p ImagePart) dataURL() string {
	if p.URL != "" {
		return p.URL
	}
	mime := p.MimeType
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
}

// CompletionOptions controls optional provider features.
type CompletionOptions struct {
	// JSONMode requests a JSON-object response (OpenAI-compatible formats).
	JSONMode bool
	// Images are attached to the last user message as vision content parts.
	Images []ImagePart
	// MaxTokens overrides the configured completion token budget when > 0.
	MaxTokens int
}

// CompletionResult is a completion together with token usage.
type CompletionResult struct {
	Text  string
	Usage Usage
}

// Client is a thin provider client implementing the wire requirements of
// Command Code and OpenCode (session headers, user-agent, API formats).
type Client struct {
	cfg  Config
	http *http.Client
}

// NewClient builds a client for a validated config.
func NewClient(cfg Config) *Client {
	timeout := time.Duration(cfg.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &Client{cfg: cfg, http: &http.Client{Timeout: timeout}}
}

// SessionIDFor derives a stable, printable session id for one account/chat
// conversation. The provider requires the same value for the whole dialog and
// a new value for a new dialog.
func SessionIDFor(accountID, chatID string) string {
	sum := sha256.Sum256([]byte("vibepro-session:" + accountID + ":" + chatID))
	return "pgw-" + hex.EncodeToString(sum[:16])
}

func randomSessionID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "pgw-fallback-session"
	}
	return "pgw-" + hex.EncodeToString(b)
}

func cleanSessionID(id string) string {
	if id == "" {
		id = randomSessionID()
	}
	var sb strings.Builder
	for _, r := range id {
		if r >= 0x21 && r <= 0x7e {
			sb.WriteRune(r)
		}
		if sb.Len() >= 256 {
			break
		}
	}
	if sb.Len() == 0 {
		return randomSessionID()
	}
	return sb.String()
}

// SanitizeError removes the API key and other secret material from errors.
func (c *Client) SanitizeError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if c.cfg.APIKey != "" {
		msg = strings.ReplaceAll(msg, c.cfg.APIKey, "***")
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return errors.New(msg)
}

func (c *Client) setHeaders(req *http.Request, sessionID string, format string, withBody bool) {
	cfg := c.cfg
	req.Header.Set("Accept", "application/json")
	if withBody {
		req.Header.Set("Content-Type", "application/json")
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	switch cfg.Provider {
	case ProviderCommandCode:
		req.Header.Set("CommandCode-Session-Id", sessionID)
		if cfg.ZDR {
			req.Header.Set("x-cmd-zdr", "1")
		}
		if format == FormatAnthropicMessages {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	case ProviderOpenCodeGo:
		req.Header.Set("x-opencode-session", sessionID)
	case ProviderOpenCodeConsole:
		req.Header.Set("x-opencode-session", sessionID)
		if format == FormatAnthropicMessages {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	}
}

func buildCompletionBody(cfg Config, format string, msgs []Message) (any, error) {
	return buildCompletionBodyWithOptions(cfg, format, msgs, CompletionOptions{})
}

// attachImages returns the content value for a message with optional image
// parts. Without images it returns the plain string to keep the body compact.
func openAIContent(text string, images []ImagePart) any {
	if len(images) == 0 {
		return text
	}
	parts := make([]map[string]any, 0, len(images)+1)
	if strings.TrimSpace(text) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": img.dataURL()},
		})
	}
	return parts
}

func anthropicContent(text string, images []ImagePart) any {
	if len(images) == 0 {
		return text
	}
	parts := make([]map[string]any, 0, len(images)+1)
	if strings.TrimSpace(text) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	for _, img := range images {
		if img.URL != "" {
			parts = append(parts, map[string]any{
				"type":   "image",
				"source": map[string]any{"type": "url", "url": img.URL},
			})
			continue
		}
		mime := img.MimeType
		if mime == "" {
			mime = "image/png"
		}
		parts = append(parts, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mime,
				"data":       base64.StdEncoding.EncodeToString(img.Data),
			},
		})
	}
	return parts
}

func effectiveMaxTokens(cfg Config, opts CompletionOptions) int {
	if opts.MaxTokens > 0 {
		return opts.MaxTokens
	}
	return cfg.MaxTokens
}

func buildCompletionBodyWithOptions(cfg Config, format string, msgs []Message, opts CompletionOptions) (any, error) {
	if len(msgs) == 0 {
		return nil, errors.New("no messages to send")
	}
	lastUser := -1
	for i, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "system" && role != "assistant" {
			lastUser = i
		}
	}
	switch format {
	case FormatAnthropicMessages:
		var system []string
		out := make([]map[string]any, 0, len(msgs))
		for i, m := range msgs {
			role := strings.ToLower(strings.TrimSpace(m.Role))
			switch role {
			case "system":
				if strings.TrimSpace(m.Content) != "" {
					system = append(system, m.Content)
				}
			case "assistant":
				out = append(out, map[string]any{"role": "assistant", "content": m.Content})
			default:
				var imgs []ImagePart
				if i == lastUser {
					imgs = opts.Images
				}
				out = append(out, map[string]any{"role": "user", "content": anthropicContent(m.Content, imgs)})
			}
		}
		if len(out) == 0 {
			return nil, errors.New("no user messages to send")
		}
		body := map[string]any{
			"model": cfg.Model, "max_tokens": effectiveMaxTokens(cfg, opts), "messages": out,
		}
		if len(system) > 0 {
			body["system"] = strings.Join(system, "\n\n")
		}
		return body, nil
	default:
		out := make([]map[string]any, 0, len(msgs))
		for i, m := range msgs {
			role := strings.ToLower(strings.TrimSpace(m.Role))
			switch role {
			case "system", "assistant":
			default:
				role = "user"
			}
			content := any(m.Content)
			if role == "user" && i == lastUser {
				content = openAIContent(m.Content, opts.Images)
			}
			out = append(out, map[string]any{"role": role, "content": content})
		}
		body := map[string]any{
			"model": cfg.Model, "max_tokens": effectiveMaxTokens(cfg, opts), "messages": out, "stream": false,
		}
		if opts.JSONMode {
			body["response_format"] = map[string]any{"type": "json_object"}
		}
		return body, nil
	}
}

// Complete sends one completion request and returns the assistant text.
func (c *Client) Complete(ctx context.Context, sessionID string, msgs []Message) (string, error) {
	res, err := c.CompleteDetailed(ctx, sessionID, msgs, CompletionOptions{})
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

// CompleteDetailed sends one completion request and returns the text plus token
// usage. Units of retry/timeout/auditing are handled by callers.
func (c *Client) CompleteDetailed(ctx context.Context, sessionID string, msgs []Message, opts CompletionOptions) (CompletionResult, error) {
	if c.cfg.Model == "" {
		return CompletionResult{}, errors.New("model is not configured")
	}
	if c.cfg.APIKey == "" {
		return CompletionResult{}, errors.New("api_key is not configured")
	}
	format := c.cfg.ResolveFormat()
	body, err := buildCompletionBodyWithOptions(c.cfg, format, msgs, opts)
	if err != nil {
		return CompletionResult{}, err
	}
	rawBody, err := json.Marshal(body)
	if err != nil {
		return CompletionResult{}, err
	}
	endpoint := c.cfg.MessagesURL(format)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return CompletionResult{}, c.SanitizeError(err)
	}
	c.setHeaders(req, cleanSessionID(sessionID), format, true)
	resp, err := c.http.Do(req)
	if err != nil {
		return CompletionResult{}, c.SanitizeError(fmt.Errorf("provider request failed: %v", err))
	}
	defer resp.Body.Close()
	// Reasoning models can emit hundreds of thousands of tokens; allow a large
	// response body instead of truncating at 4 MB.
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return CompletionResult{}, c.SanitizeError(fmt.Errorf("provider response read failed: %v", err))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return CompletionResult{}, c.SanitizeError(fmt.Errorf("provider %s returned HTTP %d: %s", c.cfg.Provider, resp.StatusCode, extractError(data)))
	}
	text, usage, err := parseCompletionResponseUsage(format, data)
	if err != nil {
		return CompletionResult{}, c.SanitizeError(err)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return CompletionResult{}, errors.New("provider returned an empty response")
	}
	return CompletionResult{Text: text, Usage: usage}, nil
}

func parseCompletionResponse(format string, data []byte) (string, error) {
	text, _, err := parseCompletionResponseUsage(format, data)
	return text, err
}

func parseCompletionResponseUsage(format string, data []byte) (string, Usage, error) {
	if format == FormatAnthropicMessages {
		var out struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Usage struct {
				InputTokens      int `json:"input_tokens"`
				OutputTokens     int `json:"output_tokens"`
				CacheReadTokens  int `json:"cache_read_input_tokens"`
				CacheWriteTokens int `json:"cache_creation_input_tokens"`
			} `json:"usage"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return "", Usage{}, fmt.Errorf("invalid provider response: %v", err)
		}
		if out.Error != nil && out.Error.Message != "" {
			return "", Usage{}, fmt.Errorf("provider error: %s", out.Error.Message)
		}
		var sb strings.Builder
		for _, part := range out.Content {
			if part.Type == "text" || part.Type == "" {
				sb.WriteString(part.Text)
			}
		}
		usage := Usage{
			PromptTokens:     out.Usage.InputTokens,
			CompletionTokens: out.Usage.OutputTokens,
			CachedTokens:     out.Usage.CacheReadTokens,
		}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		return sb.String(), usage, nil
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Usage struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			TotalTokens         int `json:"total_tokens"`
			CachedTokens        int `json:"cached_tokens"`
			PromptTokensDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", Usage{}, fmt.Errorf("invalid provider response: %v", err)
	}
	if out.Error != nil {
		return "", Usage{}, fmt.Errorf("provider error: %s", extractError(data))
	}
	if len(out.Choices) == 0 {
		return "", Usage{}, errors.New("provider response has no choices")
	}
	usage := Usage{
		PromptTokens:     out.Usage.PromptTokens,
		CompletionTokens: out.Usage.CompletionTokens,
		TotalTokens:      out.Usage.TotalTokens,
		CachedTokens:     out.Usage.CachedTokens,
	}
	if usage.CachedTokens == 0 && out.Usage.PromptTokensDetails != nil {
		usage.CachedTokens = out.Usage.PromptTokensDetails.CachedTokens
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	ch := out.Choices[0]
	if len(ch.Message.Content) > 0 {
		if text := contentText(ch.Message.Content); text != "" {
			return text, usage, nil
		}
	}
	return ch.Text, usage, nil
}

func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for _, p := range parts {
			if p.Type == "text" || p.Type == "" {
				sb.WriteString(p.Text)
			}
		}
		return sb.String()
	}
	var obj struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Text
	}
	return ""
}

func extractError(data []byte) string {
	var envelope struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
		Type    string `json:"type"`
	}
	if json.Unmarshal(data, &envelope) == nil {
		if envelope.Error != nil {
			switch v := envelope.Error.(type) {
			case string:
				if v != "" {
					return v
				}
			case map[string]any:
				if m, ok := v["message"].(string); ok && m != "" {
					return m
				}
				if t, ok := v["type"].(string); ok && t != "" {
					return t
				}
			}
		}
		if envelope.Message != "" {
			return envelope.Message
		}
		if envelope.Detail != "" {
			return envelope.Detail
		}
	}
	text := strings.TrimSpace(string(data))
	if len(text) > 300 {
		text = text[:300]
	}
	if text == "" {
		text = "empty error response"
	}
	return text
}

// Test checks provider connectivity. It prefers listing models and falls back
// to a tiny completion request when the endpoint has no models route.
func (c *Client) Test(ctx context.Context) map[string]any {
	out := map[string]any{
		"ok": false, "provider": c.cfg.Provider, "base_url": c.cfg.BaseURL,
		"model": c.cfg.Model, "format": c.cfg.ResolveFormat(),
	}
	if c.cfg.APIKey == "" {
		out["detail"] = "api_key is not configured"
		return out
	}
	if c.cfg.Model == "" {
		out["detail"] = "model is not configured"
		return out
	}
	format := c.cfg.ResolveFormat()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ModelsURL(), nil)
	if err == nil {
		c.setHeaders(req, cleanSessionID(SessionIDFor("test", "models")), format, false)
		resp, rerr := c.http.Do(req)
		if rerr == nil {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				models := parseModelList(data)
				out["ok"] = true
				out["detail"] = "models endpoint reachable"
				if len(models) > 0 {
					out["models"] = models
				}
				return out
			}
		}
	}
	// Fallback: minimal completion. This may consume a small number of tokens.
	tctx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.TimeoutSec)*time.Second)
	defer cancel()
	text, err := c.Complete(tctx, SessionIDFor("test", "ping"), []Message{
		{Role: "system", Content: "Reply with the single word: ok"},
		{Role: "user", Content: "ping"},
	})
	if err != nil {
		out["detail"] = c.SanitizeError(err).Error()
		return out
	}
	out["ok"] = true
	if len(text) > 40 {
		text = text[:40]
	}
	out["detail"] = "completion reachable"
	out["sample"] = text
	return out
}

// Models lists the model ids exposed by the provider. Unlike Test it never
// falls back to a completion request and never consumes tokens.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	if c.cfg.APIKey == "" {
		return nil, errors.New("api_key is not configured")
	}
	format := c.cfg.ResolveFormat()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ModelsURL(), nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req, cleanSessionID(SessionIDFor("models", "list")), format, false)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.SanitizeError(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, c.SanitizeError(fmt.Errorf("models endpoint HTTP %d: %s", resp.StatusCode, extractError(data)))
	}
	models := parseModelList(data)
	if len(models) == 0 {
		return nil, errors.New("models endpoint returned no models")
	}
	return models, nil
}

func parseModelList(data []byte) []string {
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &out) != nil {
		return nil
	}
	const maxModels = 500
	ids := make([]string, 0, 32)
	seen := make(map[string]bool, 32)
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || len(ids) >= maxModels {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, m := range out.Data {
		add(m.ID)
	}
	for _, m := range out.Models {
		id := m.ID
		if id == "" {
			id = m.Name
		}
		add(id)
	}
	sort.Strings(ids)
	return ids
}
