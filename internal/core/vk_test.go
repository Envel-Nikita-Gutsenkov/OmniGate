package core_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/storage"
)

type stubVKAdapter struct {
	adapters.BaseAdapter
	state adapters.AuthState
}

func (a *stubVKAdapter) Messenger() string                   { return "vk" }
func (a *stubVKAdapter) Capabilities() adapters.Capabilities { return adapters.Capabilities{} }
func (a *stubVKAdapter) Start(context.Context) error         { a.state = adapters.AuthReady; return nil }
func (a *stubVKAdapter) Stop()                               {}
func (a *stubVKAdapter) AuthState() adapters.AuthState       { return a.state }
func (a *stubVKAdapter) GetAccountInfo(context.Context) (adapters.AccountInfo, error) {
	return adapters.AccountInfo{ID: "123", Messenger: "vk", DisplayName: "Test Community"}, nil
}

func newVKTestService(t *testing.T, enabled bool) (*core.Service, context.Context) {
	t.Helper()
	cfg := config.Default()
	cfg.Integrations.VK.Enabled = enabled
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := adapters.NewRegistry()
	reg.Register("vk", func(accountID string, c map[string]string) (adapters.Adapter, error) {
		return &stubVKAdapter{state: adapters.AuthUnauthenticated}, nil
	})
	svc, err := core.New(cfg, store, reg)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc, context.Background()
}

func TestSaveVKConfigAndTokenPersistence(t *testing.T) {
	svc, ctx := newVKTestService(t, true)

	if _, err := svc.SaveVKConfig(ctx, core.VKConfigInput{GroupID: "0", AccessToken: "token"}); err == nil {
		t.Fatal("expected invalid group_id error")
	}
	if _, err := svc.SaveVKConfig(ctx, core.VKConfigInput{GroupID: "123"}); err == nil {
		t.Fatal("expected missing access_token error")
	}
	if _, err := svc.SaveVKConfig(ctx, core.VKConfigInput{GroupID: "123", AccessToken: "bad token"}); err == nil {
		t.Fatal("expected invalid access_token error")
	}

	acc, err := svc.SaveVKConfig(ctx, core.VKConfigInput{
		GroupID: "123456789", AccessToken: "secret-token", APIVersion: "5.199",
	})
	if err != nil {
		t.Fatalf("SaveVKConfig create: %v", err)
	}
	if acc.Messenger != "vk" || acc.Name != "VK Community" {
		t.Fatalf("unexpected account: %+v", acc)
	}
	stored, err := svc.GetAccount(ctx, acc.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if stored.Config["access_token"] != "secret-token" || stored.Config["group_id"] != "123456789" {
		t.Fatalf("stored config = %+v", stored.Config)
	}
	raw, _ := json.Marshal(stored)
	if strings.Contains(string(raw), "secret-token") {
		t.Fatalf("account JSON leaks token: %s", raw)
	}

	stats := svc.VKStats(ctx)
	if !stats.Configured || !stats.TokenSet || stats.AccountID != acc.ID || stats.GroupID != "123456789" {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.AuthState != string(adapters.AuthReady) || stats.Status != "connected" {
		t.Fatalf("unexpected stats state: %+v", stats)
	}
	if stats.DisplayName != "Test Community" {
		t.Fatalf("display name = %q", stats.DisplayName)
	}

	// Blank token on an existing account keeps the stored token.
	updated, err := svc.SaveVKConfig(ctx, core.VKConfigInput{
		AccountID: acc.ID, Name: "Renamed", GroupID: "987654321",
	})
	if err != nil {
		t.Fatalf("SaveVKConfig update: %v", err)
	}
	if updated.Name != "Renamed" {
		t.Fatalf("name = %q", updated.Name)
	}
	stored, _ = svc.GetAccount(ctx, acc.ID)
	if stored.Config["access_token"] != "secret-token" || stored.Config["group_id"] != "987654321" {
		t.Fatalf("stored config after update = %+v", stored.Config)
	}

	// An existing account without a stored token still requires one.
	noTok, err := svc.CreateAccount(ctx, "vk", "NoToken", map[string]string{"group_id": "987654321"})
	if err != nil {
		t.Fatalf("CreateAccount without token: %v", err)
	}
	if _, err := svc.SaveVKConfig(ctx, core.VKConfigInput{AccountID: noTok.ID, GroupID: "987654321"}); err == nil {
		t.Fatal("expected access_token error for account without stored token")
	}
}

func TestSaveVKConfigDisabledIntegration(t *testing.T) {
	svc, ctx := newVKTestService(t, false)
	_, err := svc.SaveVKConfig(ctx, core.VKConfigInput{GroupID: "123", AccessToken: "token"})
	if err == nil || !strings.Contains(err.Error(), "vk integration disabled") {
		t.Fatalf("err = %v, want vk integration disabled", err)
	}
}
