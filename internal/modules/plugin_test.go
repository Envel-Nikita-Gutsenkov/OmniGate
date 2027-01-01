package modules

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"private-gateway/internal/config"
)

type fakePluginHandler struct {
	status int
	closed bool
	builds *int
}

func (f *fakePluginHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(f.status)
}

func (f *fakePluginHandler) Close() error {
	f.closed = true
	return nil
}

func demoTradingPlugin(masterEnabled *bool, handler *fakePluginHandler, builds *int) Plugin {
	return Plugin{
		ID:            "demo",
		MasterEnabled: func(config.Config) bool { return *masterEnabled },
		DefaultConfig: func() map[string]any { return map[string]any{"limit": 10.0} },
		ParseConfig: func(in map[string]any) (map[string]any, error) {
			out := map[string]any{"limit": 10.0}
			if in != nil {
				if raw, ok := in["limit"]; ok {
					n, ok := raw.(float64)
					if !ok {
						if i, okInt := raw.(int); okInt {
							n = float64(i)
						} else {
							return nil, errors.New("limit must be a number")
						}
					}
					if n < 1 || n > 100 {
						return nil, errors.New("limit must be between 1 and 100")
					}
					out["limit"] = n
				}
			}
			// Drop unknown keys so stored config stays normalized.
			return out, nil
		},
		Handler: func(*Manager) http.Handler {
			if builds != nil {
				*builds = *builds + 1
			}
			return handler
		},
		Test: func(_ context.Context, _ *Manager, st State) (bool, []map[string]any) {
			return true, []map[string]any{{"name": "config", "ok": st.ID == "demo", "detail": "ok"}}
		},
	}
}

func hasID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func TestRegisterPluginValidation(t *testing.T) {
	mgr := newTestManager(t)
	valid := demoTradingPlugin(new(bool), &fakePluginHandler{status: http.StatusOK}, nil)

	cases := []struct {
		name string
		p    Plugin
	}{
		{"empty id", Plugin{Handler: valid.Handler}},
		{"uppercase id", Plugin{ID: "Demo", Handler: valid.Handler}},
		{"slash id", Plugin{ID: "a/b", Handler: valid.Handler}},
		{"leading dash", Plugin{ID: "-demo", Handler: valid.Handler}},
		{"too long", Plugin{ID: strings.Repeat("a", 33), Handler: valid.Handler}},
		{"reserved browser", Plugin{ID: "browser", Handler: valid.Handler}},
		{"reserved drive", Plugin{ID: "drive", Handler: valid.Handler}},
		{"reserved ai", Plugin{ID: "ai", Handler: valid.Handler}},
		{"reserved mcp", Plugin{ID: "mcp", Handler: valid.Handler}},
		{"reserved oauth", Plugin{ID: "oauth", Handler: valid.Handler}},
		{"reserved vk", Plugin{ID: "vk", Handler: valid.Handler}},
		{"no handler", Plugin{ID: "demo"}},
	}
	for _, tc := range cases {
		if err := mgr.RegisterPlugin(tc.p); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		} else if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("%s: expected ErrInvalidConfig, got %v", tc.name, err)
		}
	}

	if err := mgr.RegisterPlugin(valid); err != nil {
		t.Fatalf("RegisterPlugin: %v", err)
	}
	if err := mgr.RegisterPlugin(valid); err == nil {
		t.Fatalf("duplicate registration must fail")
	}
	if !hasID(mgr.IDs(), "demo") || !hasID(mgr.IDs(), Browser) || !hasID(mgr.IDs(), Drive) || !hasID(mgr.IDs(), AI) {
		t.Fatalf("IDs missing expected modules: %v", mgr.IDs())
	}
}

func TestPluginMasterEnabledConfigStateAndTokens(t *testing.T) {
	ctx := context.Background()
	mgr := newTestManager(t)
	master := true
	h := &fakePluginHandler{status: http.StatusOK}
	if err := mgr.RegisterPlugin(demoTradingPlugin(&master, h, nil)); err != nil {
		t.Fatalf("RegisterPlugin: %v", err)
	}

	if !mgr.MasterEnabled("demo") {
		t.Fatalf("expected plugin master enabled")
	}
	master = false
	if mgr.MasterEnabled("demo") {
		t.Fatalf("expected plugin master disabled")
	}
	if mgr.MasterEnabled("unknown") {
		t.Fatalf("unexpected master state for unknown module")
	}
	if !mgr.MasterEnabled(Browser) {
		t.Fatalf("built-in browser master switch must be unaffected")
	}
	master = true

	// Default config is visible before anything is stored.
	st, err := mgr.Get(ctx, "demo")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if st.Config["limit"] != 10.0 {
		t.Fatalf("default config=%v", st.Config)
	}
	if !st.MasterEnabled || st.Enabled || st.HasToken || st.Active {
		t.Fatalf("unexpected initial state: %+v", st)
	}
	if st.Endpoint != "https://mcp.example.test/demo/mcp" {
		t.Fatalf("endpoint=%q", st.Endpoint)
	}

	// Set normalizes and stores the config.
	st, err = mgr.Set(ctx, "demo", true, map[string]any{"limit": 50.0, "extra": "dropped"})
	if err != nil {
		t.Fatalf("Set: %v", err)
	}
	if !st.Enabled || st.Config["limit"] != 50.0 {
		t.Fatalf("state after Set: %+v", st)
	}
	if _, ok := st.Config["extra"]; ok {
		t.Fatalf("expected unknown keys to be normalized away: %v", st.Config)
	}
	if _, err := mgr.Set(ctx, "demo", true, map[string]any{"limit": 5000.0}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid limit, got %v", err)
	}
	if _, err := mgr.Set(ctx, "nope", true, nil); !errors.Is(err, ErrUnknownModule) {
		t.Fatalf("expected ErrUnknownModule, got %v", err)
	}

	// Rotate a token and verify credentials/active state.
	token, err := mgr.RotateToken(ctx, "demo")
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if !strings.HasPrefix(token, tokenPrefix+"demo_") {
		t.Fatalf("unexpected token prefix: %q", token)
	}
	st, err = mgr.Get(ctx, "demo")
	if err != nil {
		t.Fatalf("Get after rotate: %v", err)
	}
	if !st.HasToken || !st.Active {
		t.Fatalf("expected token and active state: %+v", st)
	}
	if !mgr.VerifyCredential(ctx, "demo", token) {
		t.Fatalf("VerifyCredential must accept the rotated token")
	}
	if mgr.VerifyCredential(ctx, "demo", token+"x") {
		t.Fatalf("VerifyCredential must reject a tampered token")
	}
	master = false
	if mgr.VerifyCredential(ctx, "demo", token) {
		t.Fatalf("VerifyCredential must reject when master switch is off")
	}
	if _, err := mgr.RotateToken(ctx, AI); !errors.Is(err, ErrUnknownModule) {
		t.Fatalf("AI rotate must be rejected, got %v", err)
	}
	master = true

	if err := mgr.RevokeToken(ctx, "demo"); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if mgr.VerifyCredential(ctx, "demo", token) {
		t.Fatalf("credential must fail after revoke")
	}
}

func TestPluginCheckAndHandlersLifecycle(t *testing.T) {
	ctx := context.Background()
	mgr := newTestManager(t)
	master := true
	h := &fakePluginHandler{status: http.StatusOK}
	builds := 0
	if err := mgr.RegisterPlugin(demoTradingPlugin(&master, h, &builds)); err != nil {
		t.Fatalf("RegisterPlugin: %v", err)
	}

	ok, checks, err := mgr.PluginCheck(ctx, "demo")
	if err != nil || !ok {
		t.Fatalf("PluginCheck = %v, %v, %v", ok, checks, err)
	}
	if len(checks) != 1 || checks[0]["name"] != "config" {
		t.Fatalf("unexpected checks: %v", checks)
	}
	if _, _, err := mgr.PluginCheck(ctx, "missing"); !errors.Is(err, ErrUnknownModule) {
		t.Fatalf("expected ErrUnknownModule, got %v", err)
	}

	// A plugin without diagnostics reports a default ok check.
	noTest := demoTradingPlugin(&master, h, &builds)
	noTest.ID = "notest"
	noTest.Test = nil
	if err := mgr.RegisterPlugin(noTest); err != nil {
		t.Fatalf("RegisterPlugin notest: %v", err)
	}
	ok, checks, err = mgr.PluginCheck(ctx, "notest")
	if err != nil || !ok || len(checks) != 1 {
		t.Fatalf("PluginCheck notest = %v, %v, %v", ok, checks, err)
	}

	// PluginHandlers builds each handler exactly once.
	handlers := mgr.PluginHandlers()
	if len(handlers) != 2 {
		t.Fatalf("expected 2 plugin handlers, got %d", len(handlers))
	}
	if _, ok := handlers["demo"]; !ok {
		t.Fatalf("missing demo handler: %v", handlers)
	}
	rec := httptest.NewRecorder()
	handlers["demo"].ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/demo/mcp", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("handler status=%d", rec.Code)
	}
	buildsAfterFirst := builds
	handlers = mgr.PluginHandlers()
	if len(handlers) != 2 || builds != buildsAfterFirst {
		t.Fatalf("PluginHandlers must reuse built handlers: builds=%d handlers=%d", builds, len(handlers))
	}

	// ClosePlugins closes handlers implementing io.Closer.
	mgr.ClosePlugins()
	if !h.closed {
		t.Fatalf("expected plugin handler to be closed")
	}
}
