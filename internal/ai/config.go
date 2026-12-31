// Package ai implements the optional AI assistant helpers: provider clients
// (Command Code, OpenCode Go/Console and a generic OpenAI-compatible endpoint),
// Telegram export parsing and GitHub knowledge source loading.
//
// The package is deliberately independent from the core service so it can be
// unit tested without a database or Telegram adapter.
package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	ProviderCommandCode      = "commandcode"
	ProviderOpenCodeGo       = "opencode-go"
	ProviderOpenCodeConsole  = "opencode-console"
	ProviderOpenAICompatible = "openai-compatible"
	FormatAuto               = "auto"
	FormatChatCompletions    = "chat"
	FormatAnthropicMessages  = "messages"

	defaultCommandCodeBase     = "https://api.commandcode.ai/provider/v1"
	defaultOpenCodeGoBase      = "https://opencode.ai/inference/go/v1"
	defaultOpenCodeConsoleBase = "https://opencode.ai/inference"
	defaultUserAgent           = "private-gateway/1.0 (omnigate ai-assistant)"
	// DefaultSyntheticBase is the OpenAI-compatible endpoint used when the
	// provider template is selected without a custom base URL.
	DefaultSyntheticBase = "https://api.synthetic.new/openai/v1"
	// DefaultModel is the model pre-selected for every provider/chain field.
	DefaultModel = "hf:deepseek-ai/DeepSeek-V4.1-Flash-1214"
	// DefaultMonthlyTokenLimit is the global monthly token budget (50M tokens).
	DefaultMonthlyTokenLimit int64 = 50_000_000
	// MaxChainEntries bounds the ordered fallback chain length.
	MaxChainEntries = 8
)

// ChainEntry is one ordered fallback provider in the AI chain. APIKey is
// write-only and omitted from public payloads; a blank key inherits the
// primary provider key (useful for another model on the same provider).
type ChainEntry struct {
	Provider  string `json:"provider"`
	APIKey    string `json:"api_key,omitempty"`
	BaseURL   string `json:"base_url,omitempty"`
	Model     string `json:"model,omitempty"`
	APIFormat string `json:"api_format,omitempty"`
}

// ProviderTemplate describes a provider preset for the settings UI.
// API keys and other secrets are never included.
type ProviderTemplate struct {
	ID            string `json:"id"`
	LabelRU       string `json:"label_ru"`
	LabelEN       string `json:"label_en"`
	BaseURL       string `json:"base_url"`
	APIFormat     string `json:"api_format"`
	DefaultModel  string `json:"default_model"`
	ModelsURL     string `json:"models_url"`
	CompletionURL string `json:"completion_url"`
	NotesRU       string `json:"notes_ru"`
	NotesEN       string `json:"notes_en"`
}

// ProviderTemplates returns ordered provider presets with the default
// completion/model endpoints and the default model (DeepSeek V4.1 Flash).
func ProviderTemplates() []ProviderTemplate {
	return []ProviderTemplate{
		{
			ID: ProviderCommandCode, LabelRU: "Command Code", LabelEN: "Command Code",
			BaseURL: defaultCommandCodeBase, APIFormat: FormatAuto, DefaultModel: DefaultModel,
			ModelsURL: defaultCommandCodeBase + "/models", CompletionURL: defaultCommandCodeBase + "/chat/completions",
			NotesRU: "Anthropic-совместимый формат для claude/deepseek/glm/kimi.",
			NotesEN: "Anthropic-compatible format for claude/deepseek/glm/kimi models.",
		},
		{
			ID: ProviderOpenCodeGo, LabelRU: "OpenCode Go", LabelEN: "OpenCode Go",
			BaseURL: defaultOpenCodeGoBase, APIFormat: FormatChatCompletions, DefaultModel: DefaultModel,
			ModelsURL: defaultOpenCodeGoBase + "/models", CompletionURL: defaultOpenCodeGoBase + "/chat/completions",
			NotesRU: "OpenAI-совместимый /chat/completions.",
			NotesEN: "OpenAI-compatible /chat/completions.",
		},
		{
			ID: ProviderOpenCodeConsole, LabelRU: "OpenCode Console", LabelEN: "OpenCode Console",
			BaseURL: defaultOpenCodeConsoleBase, APIFormat: FormatAuto, DefaultModel: DefaultModel,
			ModelsURL: defaultOpenCodeConsoleBase + "/v1/models", CompletionURL: defaultOpenCodeConsoleBase + "/anthropic/v1/messages",
			NotesRU: "Anthropic /anthropic/v1/messages или OpenAI /openai/v1/chat/completions.",
			NotesEN: "Anthropic /anthropic/v1/messages or OpenAI /openai/v1/chat/completions.",
		},
		{
			ID: ProviderOpenAICompatible, LabelRU: "OpenAI-совместимый (Synthetic)", LabelEN: "OpenAI-compatible (Synthetic)",
			BaseURL: DefaultSyntheticBase, APIFormat: FormatChatCompletions, DefaultModel: DefaultModel,
			ModelsURL: DefaultSyntheticBase + "/models", CompletionURL: DefaultSyntheticBase + "/chat/completions",
			NotesRU: "Любой OpenAI-совместимый endpoint; по умолчанию Synthetic API.",
			NotesEN: "Any OpenAI-compatible endpoint; defaults to Synthetic API.",
		},
	}
}

// Config is the validated runtime configuration of the AI assistant module.
// APIKey is encrypted at rest and must never be returned to clients or logged.
type Config struct {
	Provider      string `json:"provider"`
	APIKey        string `json:"api_key,omitempty"`
	BaseURL       string `json:"base_url,omitempty"`
	Model         string `json:"model,omitempty"`
	APIFormat     string `json:"api_format,omitempty"`
	ZDR           bool   `json:"zdr,omitempty"`
	TimeoutSec    int    `json:"timeout_sec"`
	MaxTokens     int    `json:"max_tokens"`
	UserAgent     string `json:"user_agent,omitempty"`
	SystemPrompt  string `json:"system_prompt,omitempty"`
	ResponseRules string `json:"response_rules,omitempty"`
	// VisionEnabled turns on attachment image description for incoming messages.
	VisionEnabled bool `json:"vision_enabled,omitempty"`
	// VisionUsePrimary reuses the primary chat model for image recognition
	// instead of a separate VisionModel.
	VisionUsePrimary bool   `json:"vision_use_primary,omitempty"`
	VisionModel      string `json:"vision_model,omitempty"`
	// Optional legacy single fallback provider used when the primary provider
	// fails and no ordered Chain is configured.
	FallbackProvider  string `json:"fallback_provider,omitempty"`
	FallbackAPIKey    string `json:"fallback_api_key,omitempty"`
	FallbackBaseURL   string `json:"fallback_base_url,omitempty"`
	FallbackModel     string `json:"fallback_model,omitempty"`
	FallbackAPIFormat string `json:"fallback_api_format,omitempty"`
	// Chain is the ordered list of fallback providers tried after the primary.
	// When non-empty it takes precedence over the legacy single fallback.
	Chain []ChainEntry `json:"chain,omitempty"`
	// Reply verification: every proposed reply passes a deterministic decision
	// stage before it can be sent. All policies are enabled by default.
	VerifyReply          bool `json:"verify_reply"`
	VerifySystemErrors   bool `json:"verify_system_errors"`
	VerifyHallucinations bool `json:"verify_hallucinations"`
	VerifyUnsafe         bool `json:"verify_unsafe"`
	VerifyLeaks          bool `json:"verify_leaks"`
	VerifyStructure      bool `json:"verify_structure"`
	VerifyRework         bool `json:"verify_rework"`
	// MonthlyTokenLimit caps total tokens (input+output) per UTC calendar month.
	// Zero disables the cap.
	MonthlyTokenLimit int64 `json:"monthly_token_limit"`
	// AgentEnabled turns on the bounded investigation round that runs when the
	// first answer attempt is an escalation or a failed reply, before escalating
	// to the owner. Tools run in parallel and are bounded by AgentTimeoutMs.
	AgentEnabled bool `json:"agent_enabled"`
	// AgentTimeoutMs caps the whole investigation round. The reasoning model may
	// think for several minutes and a repository refresh can take 10-15 minutes,
	// so the default is deliberately generous; stuck protection comes from the
	// bounded number of rounds/tools and these deadlines, not from a short timeout.
	AgentTimeoutMs int `json:"agent_timeout_ms"`
	// AgentToolTimeoutMs caps each individual investigation tool.
	AgentToolTimeoutMs int `json:"agent_tool_timeout_ms"`
	// AgentMaxTokens caps tokens spent by the investigation stage per task.
	// A couple of million tokens per task is acceptable; zero disables the
	// per-task cap (the monthly token limit still applies).
	AgentMaxTokens int64 `json:"agent_max_tokens"`
}

// DefaultConfig returns safe defaults for the selected provider.
func DefaultConfig() Config {
	return Config{
		Provider:             ProviderCommandCode,
		Model:                DefaultModel,
		APIFormat:            FormatAuto,
		TimeoutSec:           600,
		MaxTokens:            900,
		UserAgent:            defaultUserAgent,
		VerifyReply:          true,
		VerifySystemErrors:   true,
		VerifyHallucinations: true, VerifyUnsafe: true,
		VerifyLeaks:        true,
		VerifyStructure:    true,
		VerifyRework:       true,
		MonthlyTokenLimit:  DefaultMonthlyTokenLimit,
		AgentEnabled:       true,
		AgentTimeoutMs:     1_800_000,
		AgentToolTimeoutMs: 900_000,
		AgentMaxTokens:     3_000_000,
	}
}

// Providers lists provider ids accepted in configs.
func Providers() []string {
	return []string{ProviderCommandCode, ProviderOpenCodeGo, ProviderOpenCodeConsole, ProviderOpenAICompatible}
}

// ParseConfig decodes a raw map, applies defaults and validates the config.
func ParseConfig(in map[string]any) (Config, error) {
	cfg := DefaultConfig()
	if len(in) > 0 {
		raw, err := json.Marshal(in)
		if err != nil {
			return cfg, fmt.Errorf("invalid config: %v", err)
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return cfg, fmt.Errorf("invalid config: %v", err)
		}
	}
	cfg.Provider = strings.ToLower(strings.TrimSpace(cfg.Provider))
	if cfg.Provider == "" {
		cfg.Provider = ProviderCommandCode
	}
	switch cfg.Provider {
	case ProviderCommandCode, ProviderOpenCodeGo, ProviderOpenCodeConsole, ProviderOpenAICompatible:
	default:
		return cfg, errors.New("provider must be commandcode, opencode-go, opencode-console or openai-compatible")
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	cfg.APIFormat = strings.ToLower(strings.TrimSpace(cfg.APIFormat))
	if cfg.APIFormat == "" {
		cfg.APIFormat = FormatAuto
	}
	switch cfg.APIFormat {
	case FormatAuto, FormatChatCompletions, FormatAnthropicMessages:
	default:
		return cfg, errors.New("api_format must be auto, chat or messages")
	}
	if cfg.BaseURL == "" {
		switch cfg.Provider {
		case ProviderCommandCode:
			cfg.BaseURL = defaultCommandCodeBase
		case ProviderOpenCodeGo:
			cfg.BaseURL = defaultOpenCodeGoBase
		case ProviderOpenCodeConsole:
			cfg.BaseURL = defaultOpenCodeConsoleBase
		}
	}
	if cfg.BaseURL == "" {
		return cfg, errors.New("base_url is required for openai-compatible provider")
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cfg, errors.New("base_url must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return cfg, errors.New("base_url must not contain credentials")
	}
	if cfg.TimeoutSec == 0 {
		cfg.TimeoutSec = 600
	}
	if cfg.TimeoutSec < 5 || cfg.TimeoutSec > 86400 {
		return cfg, errors.New("timeout_sec must be 5..86400")
	}
	if cfg.MaxTokens == 0 {
		cfg.MaxTokens = 900
	}
	if cfg.MaxTokens < 64 || cfg.MaxTokens > 1_000_000 {
		return cfg, errors.New("max_tokens must be 64..1000000")
	}
	cfg.UserAgent = strings.TrimSpace(cfg.UserAgent)
	if cfg.UserAgent == "" {
		cfg.UserAgent = defaultUserAgent
	}
	if len(cfg.UserAgent) > 200 {
		return cfg, errors.New("user_agent is too long")
	}
	cfg.SystemPrompt = strings.TrimSpace(cfg.SystemPrompt)
	cfg.ResponseRules = strings.TrimSpace(cfg.ResponseRules)
	if len(cfg.SystemPrompt) > 8000 || len(cfg.ResponseRules) > 8000 {
		return cfg, errors.New("prompts are too long (max 8000 characters each)")
	}
	cfg.VisionModel = strings.TrimSpace(cfg.VisionModel)
	if len(cfg.VisionModel) > 200 {
		return cfg, errors.New("vision_model is too long (max 200 characters)")
	}
	if !cfg.VisionEnabled {
		cfg.VisionModel = ""
		cfg.VisionUsePrimary = false
	}
	cfg.FallbackProvider = strings.ToLower(strings.TrimSpace(cfg.FallbackProvider))
	cfg.FallbackAPIKey = strings.TrimSpace(cfg.FallbackAPIKey)
	cfg.FallbackBaseURL = strings.TrimRight(strings.TrimSpace(cfg.FallbackBaseURL), "/")
	cfg.FallbackModel = strings.TrimSpace(cfg.FallbackModel)
	cfg.FallbackAPIFormat = strings.ToLower(strings.TrimSpace(cfg.FallbackAPIFormat))
	if cfg.FallbackProvider == "" {
		cfg.FallbackAPIKey, cfg.FallbackBaseURL, cfg.FallbackModel, cfg.FallbackAPIFormat = "", "", "", ""
	} else {
		switch cfg.FallbackProvider {
		case ProviderCommandCode, ProviderOpenCodeGo, ProviderOpenCodeConsole, ProviderOpenAICompatible:
		default:
			return cfg, errors.New("fallback_provider must be commandcode, opencode-go, opencode-console or openai-compatible")
		}
		if cfg.FallbackAPIFormat == "" {
			cfg.FallbackAPIFormat = FormatAuto
		}
		switch cfg.FallbackAPIFormat {
		case FormatAuto, FormatChatCompletions, FormatAnthropicMessages:
		default:
			return cfg, errors.New("fallback_api_format must be auto, chat or messages")
		}
		if cfg.FallbackBaseURL == "" {
			switch cfg.FallbackProvider {
			case ProviderCommandCode:
				cfg.FallbackBaseURL = defaultCommandCodeBase
			case ProviderOpenCodeGo:
				cfg.FallbackBaseURL = defaultOpenCodeGoBase
			case ProviderOpenCodeConsole:
				cfg.FallbackBaseURL = defaultOpenCodeConsoleBase
			}
		}
		if cfg.FallbackBaseURL == "" {
			return cfg, errors.New("fallback_base_url is required for openai-compatible fallback provider")
		}
		fu, ferr := url.Parse(cfg.FallbackBaseURL)
		if ferr != nil || (fu.Scheme != "http" && fu.Scheme != "https") || fu.Host == "" {
			return cfg, errors.New("fallback_base_url must be a valid http:// or https:// URL")
		}
		if fu.User != nil {
			return cfg, errors.New("fallback_base_url must not contain credentials")
		}
		if cfg.FallbackModel == "" {
			return cfg, errors.New("fallback_model is required when fallback_provider is set")
		}
	}
	if cfg.MonthlyTokenLimit < 0 || cfg.MonthlyTokenLimit > 10_000_000_000 {
		return cfg, errors.New("monthly_token_limit must be between 0 and 10000000000")
	}
	if cfg.AgentTimeoutMs == 0 {
		cfg.AgentTimeoutMs = 1_800_000
	}
	if cfg.AgentTimeoutMs < 1000 || cfg.AgentTimeoutMs > 7_200_000 {
		return cfg, errors.New("agent_timeout_ms must be 1000..7200000")
	}
	if cfg.AgentToolTimeoutMs == 0 {
		cfg.AgentToolTimeoutMs = 900_000
	}
	if cfg.AgentToolTimeoutMs < 200 || cfg.AgentToolTimeoutMs > 3_600_000 {
		return cfg, errors.New("agent_tool_timeout_ms must be 200..3600000")
	}
	if cfg.AgentToolTimeoutMs > cfg.AgentTimeoutMs {
		cfg.AgentToolTimeoutMs = cfg.AgentTimeoutMs
	}
	if cfg.AgentMaxTokens < 0 || cfg.AgentMaxTokens > 100_000_000 {
		return cfg, errors.New("agent_max_tokens must be between 0 and 100000000")
	}
	if len(cfg.Chain) > MaxChainEntries {
		return cfg, fmt.Errorf("chain supports at most %d entries", MaxChainEntries)
	}
	for i := range cfg.Chain {
		e := &cfg.Chain[i]
		e.Provider = strings.ToLower(strings.TrimSpace(e.Provider))
		if e.Provider == "" {
			e.Provider = cfg.Provider
		}
		switch e.Provider {
		case ProviderCommandCode, ProviderOpenCodeGo, ProviderOpenCodeConsole, ProviderOpenAICompatible:
		default:
			return cfg, fmt.Errorf("chain[%d] provider must be commandcode, opencode-go, opencode-console or openai-compatible", i)
		}
		e.APIKey = strings.TrimSpace(e.APIKey)
		e.BaseURL = strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
		e.Model = strings.TrimSpace(e.Model)
		if e.Model == "" {
			e.Model = DefaultModel
		}
		e.APIFormat = strings.ToLower(strings.TrimSpace(e.APIFormat))
		if e.APIFormat == "" {
			e.APIFormat = FormatAuto
		}
		switch e.APIFormat {
		case FormatAuto, FormatChatCompletions, FormatAnthropicMessages:
		default:
			return cfg, fmt.Errorf("chain[%d] api_format must be auto, chat or messages", i)
		}
		if e.BaseURL == "" {
			if e.Provider == ProviderOpenAICompatible {
				e.BaseURL = DefaultSyntheticBase
			} else {
				e.BaseURL = defaultBaseForProvider(e.Provider)
			}
		}
		if e.BaseURL == "" {
			return cfg, fmt.Errorf("chain[%d] base_url is required for openai-compatible provider", i)
		}
		eu, eerr := url.Parse(e.BaseURL)
		if eerr != nil || (eu.Scheme != "http" && eu.Scheme != "https") || eu.Host == "" {
			return cfg, fmt.Errorf("chain[%d] base_url must be a valid http:// or https:// URL", i)
		}
		if eu.User != nil {
			return cfg, fmt.Errorf("chain[%d] base_url must not contain credentials", i)
		}
	}
	return cfg, nil
}

func defaultBaseForProvider(provider string) string {
	switch provider {
	case ProviderCommandCode:
		return defaultCommandCodeBase
	case ProviderOpenCodeGo:
		return defaultOpenCodeGoBase
	case ProviderOpenCodeConsole:
		return defaultOpenCodeConsoleBase
	case ProviderOpenAICompatible:
		return DefaultSyntheticBase
	}
	return ""
}

// ChainConfigs returns the resolved ordered fallback configs. A blank entry
// API key inherits the primary provider key. Each returned config has the
// chain/fallback fields cleared so it is a single standalone target.
func (c Config) ChainConfigs() []Config {
	out := make([]Config, 0, len(c.Chain))
	for _, e := range c.Chain {
		ch := c
		ch.Provider = e.Provider
		ch.APIKey = e.APIKey
		if ch.APIKey == "" {
			ch.APIKey = c.APIKey
		}
		ch.BaseURL = e.BaseURL
		ch.Model = e.Model
		ch.APIFormat = e.APIFormat
		ch.FallbackProvider, ch.FallbackAPIKey, ch.FallbackBaseURL, ch.FallbackModel, ch.FallbackAPIFormat = "", "", "", "", ""
		ch.Chain = nil
		out = append(out, ch)
	}
	return out
}

// PublicChain returns JSON-safe chain entries without API keys.
func (c Config) PublicChain() []map[string]any {
	out := make([]map[string]any, 0, len(c.Chain))
	for _, e := range c.Chain {
		key := e.APIKey != ""
		out = append(out, map[string]any{
			"provider":    e.Provider,
			"base_url":    e.BaseURL,
			"model":       e.Model,
			"api_format":  e.APIFormat,
			"has_api_key": key,
			"configured":  e.Model != "" && (key || c.APIKey != ""),
		})
	}
	return out
}

// EffectiveVisionModel returns the model used for image recognition. When
// VisionUsePrimary is set the primary chat model is reused.
func (c Config) EffectiveVisionModel() string {
	if c.VisionUsePrimary {
		return strings.TrimSpace(c.Model)
	}
	return strings.TrimSpace(c.VisionModel)
}

// FallbackConfig returns the resolved fallback provider configuration and
// whether a fallback is configured. An empty fallback API key reuses the
// primary key (useful for another model on the same provider).
func (c Config) FallbackConfig() (Config, bool) {
	if c.FallbackProvider == "" || c.FallbackModel == "" {
		return Config{}, false
	}
	f := c
	f.Provider = c.FallbackProvider
	f.APIKey = c.FallbackAPIKey
	if f.APIKey == "" {
		f.APIKey = c.APIKey
	}
	f.BaseURL = c.FallbackBaseURL
	f.Model = c.FallbackModel
	f.APIFormat = c.FallbackAPIFormat
	return f, true
}

// PublicMap returns a JSON-safe config map without the API key.
func (c Config) PublicMap() map[string]any {
	return map[string]any{
		"provider":           c.Provider,
		"base_url":           c.BaseURL,
		"model":              c.Model,
		"api_format":         c.APIFormat,
		"zdr":                c.ZDR,
		"timeout_sec":        c.TimeoutSec,
		"max_tokens":         c.MaxTokens,
		"user_agent":         c.UserAgent,
		"system_prompt":      c.SystemPrompt,
		"response_rules":     c.ResponseRules,
		"has_api_key":        c.APIKey != "",
		"vision_enabled":     c.VisionEnabled,
		"vision_use_primary": c.VisionUsePrimary,
		"vision_model":       c.VisionModel,
		// Fallback provider settings; the fallback key is never returned.
		"fallback_provider":    c.FallbackProvider,
		"fallback_base_url":    c.FallbackBaseURL,
		"fallback_model":       c.FallbackModel,
		"fallback_api_format":  c.FallbackAPIFormat,
		"has_fallback_api_key": c.FallbackAPIKey != "",
		"chain":                c.PublicChain(),
		"default_model":        DefaultModel,
		// Reply verification settings.
		"verify_reply":          c.VerifyReply,
		"verify_system_errors":  c.VerifySystemErrors,
		"verify_hallucinations": c.VerifyHallucinations,
		"verify_unsafe":         c.VerifyUnsafe,
		"verify_leaks":          c.VerifyLeaks,
		"verify_structure":      c.VerifyStructure,
		"verify_rework":         c.VerifyRework,
		"monthly_token_limit":   c.MonthlyTokenLimit,
		"agent_enabled":         c.AgentEnabled,
		"agent_timeout_ms":      c.AgentTimeoutMs,
		"agent_tool_timeout_ms": c.AgentToolTimeoutMs,
		"agent_max_tokens":      c.AgentMaxTokens,
	}
}

// ResolveFormat picks the wire format for the provider and model.
func (c Config) ResolveFormat() string {
	if c.APIFormat != "" && c.APIFormat != FormatAuto {
		return c.APIFormat
	}
	switch c.Provider {
	case ProviderOpenCodeGo, ProviderOpenAICompatible:
		return FormatChatCompletions
	case ProviderCommandCode, ProviderOpenCodeConsole:
		m := strings.ToLower(c.Model)
		for _, marker := range []string{"claude", "anthropic", "glm", "kimi", "deepseek"} {
			if strings.Contains(m, marker) {
				return FormatAnthropicMessages
			}
		}
		return FormatChatCompletions
	}
	return FormatChatCompletions
}

// MessagesURL returns the completion endpoint for the provider and format.
func (c Config) MessagesURL(format string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	switch c.Provider {
	case ProviderOpenCodeConsole:
		if format == FormatAnthropicMessages {
			return base + "/anthropic/v1/messages"
		}
		return base + "/openai/v1/chat/completions"
	case ProviderOpenCodeGo:
		return base + "/chat/completions"
	case ProviderCommandCode:
		if format == FormatAnthropicMessages {
			return base + "/messages"
		}
		return base + "/chat/completions"
	default:
		return base + "/chat/completions"
	}
}

// ModelsURL returns the model listing endpoint for the provider.
func (c Config) ModelsURL() string {
	base := strings.TrimRight(c.BaseURL, "/")
	if c.Provider == ProviderOpenCodeConsole {
		return base + "/v1/models"
	}
	return base + "/models"
}
