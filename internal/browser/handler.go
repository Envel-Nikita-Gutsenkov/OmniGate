package browser

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"private-gateway/internal/modules"
)

// Handler serves the module's MCP JSON-RPC endpoint at POST /browser/mcp.
// It is mounted only on the public listener and never exposes admin routes.
func (m *Module) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if !m.mod.MasterEnabled(modules.Browser) {
			writeErr(w, http.StatusNotFound, "module is not available")
			return
		}
		if r.Method != http.MethodPost {
			h.Set("Allow", "POST")
			writeErr(w, http.StatusMethodNotAllowed, "use POST for MCP JSON-RPC requests")
			return
		}
		cred := bearer(r.Header.Get("Authorization"))
		if cred == "" {
			h.Set("WWW-Authenticate", `Bearer realm="omnigate-browser"`)
			writeErr(w, http.StatusUnauthorized, "bearer credential required")
			return
		}
		if !m.mod.VerifyCredential(r.Context(), modules.Browser, cred) {
			h.Set("WWW-Authenticate", `Bearer realm="omnigate-browser", error="invalid_token"`)
			writeErr(w, http.StatusUnauthorized, "invalid credential or module is disabled")
			return
		}
		if m.mod.EmergencyDisabled() {
			writeErr(w, http.StatusServiceUnavailable, "remote access is disabled by emergency switch")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
			return
		}
		cfg, err := m.mod.Browser(r.Context())
		if err != nil {
			cfg = modules.DefaultBrowserConfig()
		}
		out := m.catalog(cfg).HandleRPC(r.Context(), body)
		h.Set("Content-Type", "application/json")
		if len(out) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)
	})
}

func bearer(v string) string {
	const prefix = "bearer "
	if len(v) <= len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(v[len(prefix):])
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg, "status": status})
}
