package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"private-gateway/internal/ai"
)

func aiOverrideRequest(body string, nilBody bool) *http.Request {
	var r *http.Request
	if nilBody {
		r = httptest.NewRequest(http.MethodPost, "/api/ai/test", nil)
		r.Body = nil
	} else {
		r = httptest.NewRequest(http.MethodPost, "/api/ai/test", strings.NewReader(body))
	}
	return r
}

func validSavedAIConfig() ai.Config {
	cfg := ai.DefaultConfig()
	cfg.APIKey = "saved-key"
	cfg.Model = "saved-model"
	return cfg
}

func TestAIConfigWithOverridesBasics(t *testing.T) {
	s := &Server{}

	saved := validSavedAIConfig()
	cfg, role, err := s.aiConfigWithOverrides(aiOverrideRequest("", true), saved)
	if err != nil || role != "primary" || cfg.Model != saved.Model {
		t.Fatalf("nil body: cfg=%+v role=%q err=%v", cfg, role, err)
	}

	cfg, role, err = s.aiConfigWithOverrides(aiOverrideRequest("", false), saved)
	if err != nil || role != "primary" || cfg.Model != saved.Model {
		t.Fatalf("empty body: cfg=%+v role=%q err=%v", cfg, role, err)
	}

	if _, _, err := s.aiConfigWithOverrides(aiOverrideRequest("{bad", false), saved); err == nil {
		t.Fatal("invalid JSON should error")
	}

	// Primary overrides: non-empty values applied, blank api_key keeps secret.
	cfg, role, err = s.aiConfigWithOverrides(aiOverrideRequest(`{
		"provider": "commandcode",
		"model": "override-model",
		"api_key": "   ",
		"base_url": "https://example.com/v1"
	}`, false), saved)
	if err != nil || role != "primary" {
		t.Fatalf("primary override: role=%q err=%v", role, err)
	}
	if cfg.Model != "override-model" || cfg.APIKey != "saved-key" {
		t.Fatalf("primary override unexpected: model=%q key=%q", cfg.Model, cfg.APIKey)
	}
	if !strings.HasPrefix(cfg.BaseURL, "https://example.com") {
		t.Fatalf("base url override = %q", cfg.BaseURL)
	}

	// Blank api_key plus explicit new key replaces the saved secret.
	cfg, _, err = s.aiConfigWithOverrides(aiOverrideRequest(`{"api_key": "new-key"}`, false), saved)
	if err != nil || cfg.APIKey != "new-key" {
		t.Fatalf("new key override: key=%q err=%v", cfg.APIKey, err)
	}
}

func TestAIConfigWithOverridesFallbackAndChain(t *testing.T) {
	s := &Server{}

	// Fallback requested without fallback settings fails.
	if _, role, err := s.aiConfigWithOverrides(aiOverrideRequest(`{"role":"fallback"}`, false), validSavedAIConfig()); err == nil || role != "fallback" {
		t.Fatalf("missing fallback should error: role=%q err=%v", role, err)
	}

	saved := validSavedAIConfig()
	cfg, role, err := s.aiConfigWithOverrides(aiOverrideRequest(`{
		"role": "Fallback",
		"fallback_provider": "commandcode",
		"fallback_model": "fallback-model",
		"fallback_base_url": "https://fallback.example.com",
		"fallback_api_key": "fb-key"
	}`, false), saved)
	if err != nil || role != "fallback" {
		t.Fatalf("fallback inline: role=%q err=%v", role, err)
	}
	if cfg.Provider != "commandcode" || cfg.Model != "fallback-model" || cfg.APIKey != "fb-key" {
		t.Fatalf("fallback config: %+v", cfg)
	}

	// Chain entry index beyond current slice is appended and populated.
	saved = validSavedAIConfig()
	cfg, role, err = s.aiConfigWithOverrides(aiOverrideRequest(`{
		"role": "chain",
		"chain_index": 1,
		"provider": "commandcode",
		"model": "chain-model",
		"api_key": "chain-key",
		"base_url": "https://chain.example.com"
	}`, false), saved)
	if err != nil || role != "chain" {
		t.Fatalf("chain inline: role=%q err=%v", role, err)
	}
	if cfg.Model != "chain-model" || cfg.APIKey != "chain-key" {
		t.Fatalf("chain config: %+v", cfg)
	}

	// Negative index is clamped to zero rather than panicking.
	saved = validSavedAIConfig()
	cfg, role, err = s.aiConfigWithOverrides(aiOverrideRequest(`{
		"role": "chain",
		"chain_index": -3,
		"model": "first-model"
	}`, false), saved)
	if err != nil || role != "chain" {
		t.Fatalf("clamped chain index: role=%q err=%v", role, err)
	}
	if cfg.Model != "first-model" {
		t.Fatalf("clamped chain model = %q", cfg.Model)
	}

	// Absurd chain index is rejected by ParseConfig validation.
	if _, _, err := s.aiConfigWithOverrides(aiOverrideRequest(`{"role":"chain","chain_index":100}`, false), validSavedAIConfig()); err == nil {
		t.Fatal("expected chain limit validation error")
	}

	// Unknown role falls back to primary.
	cfg, role, err = s.aiConfigWithOverrides(aiOverrideRequest(`{"role":"nonsense","model":"m2"}`, false), validSavedAIConfig())
	if err != nil || role != "primary" || cfg.Model != "m2" {
		t.Fatalf("unknown role: role=%q cfg=%+v err=%v", role, cfg, err)
	}

	// Invalid provider is rejected by ParseConfig.
	if _, _, err := s.aiConfigWithOverrides(aiOverrideRequest(`{"provider":"not-a-provider"}`, false), validSavedAIConfig()); err == nil {
		t.Fatal("expected invalid provider error")
	}
}
