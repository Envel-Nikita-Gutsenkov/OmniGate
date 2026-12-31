package modules

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func newAITestManager(t *testing.T, master bool) *Manager {
	t.Helper()
	m := newTestManager(t)
	m.cfg.Modules.AI.Enabled = master
	return m
}

func TestAIModuleLifecycleAndSecretRedaction(t *testing.T) {
	m := newAITestManager(t, false)
	ctx := context.Background()

	st, err := m.Get(ctx, AI)
	if err != nil {
		t.Fatalf("Get fresh AI: %v", err)
	}
	if st.Active || st.Enabled || st.HasToken {
		t.Fatalf("fresh AI module must be inactive: %+v", st)
	}
	if _, err := m.Set(ctx, AI, true, map[string]any{
		"provider": "commandcode", "api_key": "sk-secret-commandcode", "model": "claude-sonnet-4-5",
	}); err != nil {
		t.Fatalf("Set AI config: %v", err)
	}
	st, err = m.Get(ctx, AI)
	if err != nil {
		t.Fatalf("Get AI: %v", err)
	}
	if !st.Enabled || !st.HasToken {
		t.Fatalf("enabled/key flags missing: %+v", st)
	}
	if st.Active {
		t.Fatalf("module must not be active without master switch: %+v", st)
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "sk-secret-commandcode") {
		t.Fatalf("module state leaks API key: %s", raw)
	}
	if v, ok := st.Config["api_key"]; ok && v != nil && v != "" {
		t.Fatalf("public config leaks API key: %v", st.Config)
	}
	if st.Config["has_api_key"] != true {
		t.Fatalf("public config must expose has_api_key: %v", st.Config)
	}

	// Blank key on update preserves the stored encrypted secret.
	if _, err := m.Set(ctx, AI, true, map[string]any{
		"provider": "commandcode", "api_key": "", "model": "claude-sonnet-4-5",
	}); err != nil {
		t.Fatalf("Set with blank key: %v", err)
	}
	cfg, err := m.AIConfig(ctx)
	if err != nil {
		t.Fatalf("AIConfig: %v", err)
	}
	if cfg.APIKey != "sk-secret-commandcode" {
		t.Fatalf("blank api_key did not preserve stored secret")
	}

	// Invalid provider must be rejected without corrupting the stored config.
	if _, err := m.Set(ctx, AI, true, map[string]any{"provider": "bad", "api_key": "x"}); err == nil {
		t.Fatalf("invalid provider accepted")
	}
	if _, err := m.Set(ctx, AI, true, map[string]any{"provider": "openai-compatible", "base_url": "ftp://nope"}); err == nil {
		t.Fatalf("invalid base url accepted")
	}

	// Enable master switch: module becomes active.
	m.cfg.Modules.AI.Enabled = true
	st, err = m.Get(ctx, AI)
	if err != nil {
		t.Fatalf("Get AI after master: %v", err)
	}
	if !st.Active || st.Config["has_api_key"] != true {
		t.Fatalf("AI module should be active after master switch: %+v", st)
	}
	active, err := m.Active(ctx, AI)
	if err != nil || !active.Active {
		t.Fatalf("Active(AI) = %+v, %v", active, err)
	}
	if _, err := m.RotateToken(ctx, AI); err == nil {
		t.Fatalf("AI module must not support bearer token rotation")
	}
}

func TestAIModuleFallbackSecretHandling(t *testing.T) {
	m := newAITestManager(t, true)
	ctx := context.Background()
	base := map[string]any{
		"provider": "openai-compatible", "api_key": "sk-primary", "model": "primary-model",
		"base_url":          "https://primary.example.test/v1",
		"fallback_provider": "openai-compatible", "fallback_api_key": "sk-fallback",
		"fallback_base_url": "https://fallback.example.test/v1",
		"fallback_model":    "fallback-model", "fallback_api_format": "chat",
	}
	if _, err := m.Set(ctx, AI, true, base); err != nil {
		t.Fatalf("Set AI fallback config: %v", err)
	}
	st, err := m.Get(ctx, AI)
	if err != nil {
		t.Fatalf("Get AI: %v", err)
	}
	raw, _ := json.Marshal(st)
	for _, secret := range []string{"sk-primary", "sk-fallback"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("module state leaks %q: %s", secret, raw)
		}
	}
	if _, ok := st.Config["fallback_api_key"]; ok {
		t.Fatalf("public config leaks fallback_api_key: %v", st.Config)
	}
	if st.Config["has_fallback_api_key"] != true {
		t.Fatalf("expected has_fallback_api_key true: %v", st.Config)
	}
	if st.Config["fallback_provider"] != "openai-compatible" || st.Config["fallback_model"] != "fallback-model" {
		t.Fatalf("fallback fields missing from public config: %v", st.Config)
	}

	// Blank fallback key preserves the stored fallback secret without touching primary.
	upd := map[string]any{
		"provider": "openai-compatible", "api_key": "", "model": "primary-model",
		"base_url":          "https://primary.example.test/v1",
		"fallback_provider": "openai-compatible", "fallback_api_key": "",
		"fallback_base_url": "https://fallback.example.test/v1",
		"fallback_model":    "fallback-model-v2",
	}
	if _, err := m.Set(ctx, AI, true, upd); err != nil {
		t.Fatalf("Set AI blank fallback key: %v", err)
	}
	cfg, err := m.AIConfig(ctx)
	if err != nil {
		t.Fatalf("AIConfig: %v", err)
	}
	if cfg.APIKey != "sk-primary" || cfg.FallbackAPIKey != "sk-fallback" {
		t.Fatalf("blank keys did not preserve secrets: primary=%q fallback=%q", cfg.APIKey, cfg.FallbackAPIKey)
	}
	if cfg.FallbackModel != "fallback-model-v2" {
		t.Fatalf("fallback model not updated: %q", cfg.FallbackModel)
	}

	// Clearing the fallback provider clears all fallback fields.
	if _, err := m.Set(ctx, AI, true, map[string]any{
		"provider": "openai-compatible", "api_key": "", "model": "primary-model",
		"base_url": "https://primary.example.test/v1", "fallback_provider": "",
	}); err != nil {
		t.Fatalf("Set AI clearing fallback: %v", err)
	}
	cfg, _ = m.AIConfig(ctx)
	if cfg.FallbackProvider != "" || cfg.FallbackAPIKey != "" || cfg.FallbackModel != "" || cfg.FallbackBaseURL != "" {
		t.Fatalf("fallback not cleared: %+v", cfg)
	}
	if st, _ := m.Get(ctx, AI); st.Config["has_fallback_api_key"] != false {
		t.Fatalf("has_fallback_api_key should be false after clearing: %v", st.Config)
	}
}
