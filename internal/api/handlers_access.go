package api

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"private-gateway/internal/bridgestats"
	"private-gateway/internal/modules"
	"private-gateway/internal/oauth"
)

func (s *Server) requireModules(w http.ResponseWriter) bool {
	if s.mods == nil {
		s.writeError(w, http.StatusServiceUnavailable, "modules are not available")
		return false
	}
	return true
}

func (s *Server) requireOAuth(w http.ResponseWriter) bool {
	if s.oauth == nil || !s.cfg.OAuth.Enabled {
		s.writeError(w, http.StatusServiceUnavailable, "oauth is not enabled (set oauth.enabled and public.url in config)")
		return false
	}
	return true
}

func (s *Server) handlePublicStatus(w http.ResponseWriter, r *http.Request, _ session) {
	out := map[string]any{
		"public": map[string]any{
			"enabled":     s.cfg.Public.Enabled,
			"url":         s.cfg.Public.URL,
			"listen_addr": s.cfg.Public.ListenAddr,
			"tls":         s.cfg.Public.TLSCertFile != "" && s.cfg.Public.TLSKeyFile != "",
		},
		"oauth": map[string]any{
			"enabled":                    s.cfg.OAuth.Enabled,
			"allow_dynamic_registration": s.cfg.OAuth.AllowDynamicRegistration,
			"access_token_minutes":       s.cfg.OAuth.AccessTokenMinutes,
			"refresh_token_days":         s.cfg.OAuth.RefreshTokenDays,
			"code_minutes":               s.cfg.OAuth.CodeMinutes,
			"require_mfa":                s.cfg.OAuth.RequireMFA,
		},
		"modules": map[string]any{
			"browser_enabled": s.cfg.Modules.Browser.Enabled,
			"drive_enabled":   s.cfg.Modules.Drive.Enabled,
		},
		"relay": map[string]any{
			"enabled":         s.cfg.Relay.Enabled,
			"endpoint":        s.cfg.Relay.Endpoint,
			"domain":          s.cfg.Relay.Domain,
			"fingerprint_set": s.cfg.Relay.CertFingerprint != "",
			"pairing_set":     s.cfg.Relay.PairingToken != "",
		},
	}
	if s.oauth != nil && s.cfg.OAuth.Enabled {
		iss := s.oauth.Issuer()
		out["endpoints"] = map[string]any{
			"issuer":             iss,
			"resource":           s.oauth.ResourceURI(),
			"mcp":                iss + "/mcp",
			"authorization":      iss + "/oauth/authorize",
			"token":              iss + "/oauth/token",
			"revocation":         iss + "/oauth/revoke",
			"metadata":           iss + "/.well-known/oauth-authorization-server",
			"protected_resource": iss + "/.well-known/oauth-protected-resource",
			"registration":       iss + "/oauth/register",
		}
	}
	s.writeJSON(w, http.StatusOK, out)
}

// handleBridgeStats returns the latest non-sensitive counters reported by the
// external MCP bridge, or 404 when none have been received yet.
func (s *Server) handleBridgeStats(w http.ResponseWriter, r *http.Request, _ session) {
	configured := strings.TrimSpace(os.Getenv("GATEWAY_BRIDGE_STATS_TOKEN")) != ""
	path := filepath.Join(s.cfg.Storage.DataDir, "bridge_stats.json")
	snap, err := bridgestats.Read(path)
	if err != nil {
		if os.IsNotExist(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]any{"error": "bridge stats unavailable", "configured": configured})
			return
		}
		s.fail(w, r, "bridge.stats.read", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"configured": configured, "bridge": snap})
}

// ---- OAuth clients ----

func (s *Server) handleOAuthClients(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	q := r.URL.Query()
	list, total, counts, err := s.oauth.ListClientsPage(r.Context(), q.Get("status"), q.Get("q"),
		queryInt(r, "limit", 25, 1, 100), queryInt(r, "offset", 0, 0, 1000000))
	if err != nil {
		s.fail(w, r, "oauth.clients.list", err)
		return
	}
	if list == nil {
		list = []oauth.Client{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"clients": list, "total": total, "counts": counts})
}

func (s *Server) handleOAuthCreateClient(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	var in oauth.ClientInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cl, secret, err := s.oauth.CreateClient(r.Context(), in, "manual")
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.client.create", "ok", "client="+cl.ID)
	s.writeJSON(w, http.StatusCreated, map[string]any{"client": cl, "client_secret": secret})
}

func (s *Server) handleOAuthSetClientDisabled(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	var req struct {
		Disabled *bool `json:"disabled"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	disabled := true
	if req.Disabled != nil {
		disabled = *req.Disabled
	}
	id := r.PathValue("id")
	if err := s.oauth.SetClientDisabled(r.Context(), id, disabled); err != nil {
		s.writeError(w, http.StatusNotFound, "oauth client not found")
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.client.update", "ok", "client="+id+" disabled="+boolWord(disabled))
	cl, _ := s.oauth.GetClient(r.Context(), id)
	s.writeJSON(w, http.StatusOK, cl)
}

func (s *Server) handleOAuthDeleteClient(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.oauth.DeleteClient(r.Context(), id); err != nil {
		s.writeError(w, http.StatusNotFound, "oauth client not found")
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.client.delete", "ok", "client="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleOAuthRevokeAll(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.oauth.RevokeAllForClient(r.Context(), id); err != nil {
		s.fail(w, r, "oauth.clients.revoke_all", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.grants.revoke_all", "ok", "client="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// ---- OAuth grants and consents ----

func (s *Server) handleOAuthGrants(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	q := r.URL.Query()
	list, total, counts, err := s.oauth.ListTokensPage(r.Context(), strings.TrimSpace(q.Get("client_id")),
		q.Get("status"), q.Get("q"), queryInt(r, "limit", 25, 1, 100), queryInt(r, "offset", 0, 0, 1000000))
	if err != nil {
		s.fail(w, r, "oauth.grants.list", err)
		return
	}
	if list == nil {
		list = []oauth.TokenInfo{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"grants": list, "total": total, "counts": counts})
}

func (s *Server) handleOAuthRevokeGrant(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.oauth.RevokeTokenByID(r.Context(), id); err != nil {
		s.writeError(w, http.StatusNotFound, "grant not found")
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.grant.revoke", "ok", "grant="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"revoked": id})
}

func (s *Server) handleOAuthConsents(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	q := r.URL.Query()
	list, total, err := s.oauth.ListConsentsPage(r.Context(), q.Get("q"),
		queryInt(r, "limit", 25, 1, 100), queryInt(r, "offset", 0, 0, 1000000))
	if err != nil {
		s.fail(w, r, "oauth.consents.list", err)
		return
	}
	if list == nil {
		list = []oauth.Consent{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"consents": list, "total": total})
}

func (s *Server) handleOAuthDeleteConsent(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireOAuth(w) {
		return
	}
	var req struct {
		ClientID string `json:"client_id"`
		Subject  string `json:"subject"`
		Resource string `json:"resource"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.oauth.DeleteConsent(r.Context(), req.ClientID, req.Subject, req.Resource); err != nil {
		s.writeError(w, http.StatusNotFound, "consent not found")
		return
	}
	s.auditAdmin(r.Context(), "admin.oauth.consent.delete", "ok", "client="+req.ClientID)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// ---- MCP modules ----

func (s *Server) handleListModules(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireModules(w) {
		return
	}
	out := make([]modules.State, 0, len(s.mods.IDs()))
	for _, id := range s.mods.IDs() {
		st, err := s.mods.Get(r.Context(), id)
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"modules": out})
}

func (s *Server) handleGetModule(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireModules(w) {
		return
	}
	st, err := s.mods.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSaveModule(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireModules(w) {
		return
	}
	id := r.PathValue("id")
	var req struct {
		Enabled *bool          `json:"enabled"`
		Config  map[string]any `json:"config"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	cur, err := s.mods.Get(r.Context(), id)
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	enabled := cur.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfgMap := req.Config
	if cfgMap == nil {
		cfgMap = cur.Config
	}
	st, err := s.mods.Set(r.Context(), id, enabled, cfgMap)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditAdmin(r.Context(), "admin.modules.save", "ok", "module="+id+" enabled="+boolWord(enabled))
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleRotateModuleCredential(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireModules(w) {
		return
	}
	id := r.PathValue("id")
	plain, err := s.mods.RotateToken(r.Context(), id)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditAdmin(r.Context(), "admin.modules.credential.rotate", "ok", "module="+id)
	st, _ := s.mods.Get(r.Context(), id)
	s.writeJSON(w, http.StatusOK, map[string]any{"credential": plain, "state": st})
}

func (s *Server) handleRevokeModuleCredential(w http.ResponseWriter, r *http.Request, _ session) {
	if !s.requireModules(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.mods.RevokeToken(r.Context(), id); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.auditAdmin(r.Context(), "admin.modules.credential.revoke", "ok", "module="+id)
	st, _ := s.mods.Get(r.Context(), id)
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleTestModule(w http.ResponseWriter, r *http.Request, sess session) {
	if !s.requireModules(w) {
		return
	}
	id := r.PathValue("id")
	st, err := s.mods.Get(r.Context(), id)
	if err != nil {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	switch id {
	case modules.Browser:
		cfg, err := modules.ParseBrowserConfig(st.Config)
		if err != nil {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "checks": []map[string]any{{"name": "config", "ok": false, "detail": err.Error()}}})
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "checks": browserChecks(cfg)})
	case modules.AI:
		s.handleAITest(w, r, sess)
	case modules.Drive:
		cfg, err := modules.ParseDriveConfig(st.Config)
		if err != nil {
			s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "checks": []map[string]any{{"name": "config", "ok": false, "detail": err.Error()}}})
			return
		}
		checks := make([]map[string]any, 0, len(cfg.Shares))
		allOK := true
		for _, sh := range cfg.Shares {
			info, err := os.Stat(sh.Path)
			ok := err == nil && info.IsDir()
			detail := "directory is readable"
			if err != nil {
				detail = "path is not accessible"
			} else if !info.IsDir() {
				detail = "path is not a directory"
			} else if _, err := os.ReadDir(sh.Path); err != nil {
				ok = false
				detail = "directory cannot be read"
			}
			if !ok {
				allOK = false
			}
			checks = append(checks, map[string]any{"name": sh.Name, "ok": ok, "detail": detail, "path": sh.Path})
		}
		if len(cfg.Shares) == 0 {
			checks = append(checks, map[string]any{"name": "shares", "ok": false, "detail": "no shares configured yet"})
			allOK = false
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": allOK, "checks": checks})
	default:
		ok, checks, err := s.mods.PluginCheck(r.Context(), id)
		if err != nil {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "checks": checks})
	}
}

func browserChecks(cfg modules.BrowserConfig) []map[string]any {
	checks := browserEndpointChecks(cfg)
	checks = append(checks, browserEgressCheck(cfg))
	return checks
}

func browserEndpointChecks(cfg modules.BrowserConfig) []map[string]any {
	checks := make([]map[string]any, 0, 2)
	if cfg.CDPURL != "" {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(strings.TrimRight(cfg.CDPURL, "/") + "/json/version")
		if err != nil {
			checks = append(checks, map[string]any{"name": "cdp", "ok": false, "detail": "CDP endpoint is unreachable"})
		} else {
			_ = resp.Body.Close()
			ok := resp.StatusCode == http.StatusOK
			detail := "CDP endpoint responded"
			if !ok {
				detail = "CDP endpoint returned an unexpected status"
			}
			checks = append(checks, map[string]any{"name": "cdp", "ok": ok, "detail": detail})
		}
		return checks
	}
	checks = append(checks, map[string]any{"name": "cdp", "ok": true, "detail": "local browser launch mode"})
	candidates := []string{}
	if cfg.Executable != "" {
		candidates = append(candidates, cfg.Executable)
	} else {
		for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
			if p, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, p)
				break
			}
		}
	}
	if len(candidates) == 0 {
		checks = append(checks, map[string]any{"name": "browser", "ok": false, "detail": "no Chromium/Chrome executable found"})
		return checks
	}
	info, err := os.Stat(candidates[0])
	ok := err == nil && !info.IsDir() && info.Mode()&0o111 != 0
	detail := "browser executable found: " + filepath.Base(candidates[0])
	if !ok {
		detail = "executable is missing or not executable"
	}
	checks = append(checks, map[string]any{"name": "browser", "ok": ok, "detail": detail})
	return checks
}

func browserEgressCheck(cfg modules.BrowserConfig) map[string]any {
	if cfg.EgressMode != "direct" {
		return map[string]any{"name": "egress", "ok": true, "detail": "default server route (VPN if configured)"}
	}
	if cfg.DirectProxyURL != "" {
		u, err := url.Parse(cfg.DirectProxyURL)
		ok := false
		detail := "direct egress proxy URL is invalid"
		if err == nil && u.Hostname() != "" {
			port := u.Port()
			if port == "" {
				port = "80"
			}
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 2*time.Second)
			if err != nil {
				detail = "direct egress proxy is unreachable"
			} else {
				_ = conn.Close()
				ok = true
				detail = "direct egress proxy is reachable"
				if cfg.DirectInterface != "" {
					detail += " (interface " + cfg.DirectInterface + " requested per connection)"
				}
			}
		}
		return map[string]any{"name": "egress", "ok": ok, "detail": detail}
	}
	if cfg.DirectInterface != "" {
		if _, err := os.Stat("/sys/class/net/" + cfg.DirectInterface); err == nil {
			return map[string]any{"name": "egress", "ok": true, "detail": "interface " + cfg.DirectInterface + " is present in the gateway network namespace"}
		}
		return map[string]any{"name": "egress", "ok": false, "detail": "interface " + cfg.DirectInterface + " is not present in the gateway network namespace; use direct_proxy_url with the host-network egress sidecar"}
	}
	return map[string]any{"name": "egress", "ok": false, "detail": "direct egress requires direct_interface or direct_proxy_url"}
}

func boolWord(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
