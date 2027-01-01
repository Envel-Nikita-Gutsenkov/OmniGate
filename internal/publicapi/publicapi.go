// Package publicapi implements the internet-facing HTTP surface of OmniGate:
// OAuth 2.1 metadata and endpoints for remote MCP clients (such as ChatGPT),
// the OAuth-protected /mcp endpoint, and the optional module MCP endpoints.
//
// It is deliberately separate from the admin web interface: no /api routes,
// no admin cookies and no static UI are served here. Requests are expected to
// arrive either through local port forwarding or over the pinned relay tunnel.
package publicapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/mcp"
	"private-gateway/internal/oauth"
	"private-gateway/internal/policies"
)

// Server is the public HTTP handler.
type Server struct {
	svc     *core.Service
	cfg     config.Config
	oauth   *oauth.Service
	mcp     *mcp.Server
	browser http.Handler
	drive   http.Handler
	plugins map[string]http.Handler
	mux     *http.ServeMux
	now     func() time.Time

	registerLimit  *rateLimiter
	authorizeLim   *rateLimiter
	authorizeGetLm *rateLimiter
	tokenLimit     *rateLimiter
	mcpLimit       *rateLimiter
	registerGlobal *rateLimiter

	// External consent login brute-force guards. Per-IP limits slow one
	// attacker down; the global guard caps a distributed botnet and is
	// intentionally far above the single-IP threshold.
	consentIPGuard     *attemptGuard
	consentGlobalGuard *attemptGuard

	// csrfKey signs stateless consent form tokens (persisted in the data dir
	// so restarts do not invalidate open consent pages).
	csrfKey []byte

	// trustedProxies are the only peers whose X-Real-IP / X-Forwarded-For
	// headers are honoured for client attribution and rate limiting.
	trustedProxies []*net.IPNet
}

// Options wires the optional handlers and services into the public server.
type Options struct {
	OAuth   *oauth.Service
	Browser http.Handler
	Drive   http.Handler
	Plugins map[string]http.Handler
}

// New builds the public API handler.
func New(svc *core.Service, cfg config.Config, opts Options) *Server {
	s := &Server{
		svc:                svc,
		cfg:                cfg,
		oauth:              opts.OAuth,
		mcp:                mcp.New(svc, cfg),
		browser:            opts.Browser,
		drive:              opts.Drive,
		plugins:            opts.Plugins,
		mux:                http.NewServeMux(),
		now:                time.Now,
		registerLimit:      newRateLimiter(20, 5*time.Minute),
		authorizeLim:       newRateLimiter(30, 5*time.Minute),
		authorizeGetLm:     newRateLimiter(60, time.Minute),
		tokenLimit:         newRateLimiter(120, time.Minute),
		mcpLimit:           newRateLimiter(240, time.Minute),
		registerGlobal:     newRateLimiter(30, time.Hour),
		consentIPGuard:     newAttemptGuard(5, 15*time.Second, 15*time.Minute),
		consentGlobalGuard: newAttemptGuard(100, 30*time.Second, 15*time.Minute),
		csrfKey:            loadConsentKey(cfg.Storage.DataDir),
		trustedProxies:     parseTrustedProxies(cfg.Public.TrustedProxies),
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	m.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleProtectedResourceMetadata)
	m.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleASMetadata)
	m.HandleFunc("POST /oauth/register", s.handleRegister)
	m.HandleFunc("GET /oauth/authorize", s.handleAuthorizeGet)
	m.HandleFunc("POST /oauth/authorize", s.handleAuthorizePost)
	m.HandleFunc("POST /oauth/token", s.handleToken)
	m.HandleFunc("POST /oauth/revoke", s.handleRevoke)
	m.HandleFunc("GET /oauth/assets/consent.css", s.handleConsentCSS)
	m.HandleFunc("POST /mcp", s.handleMCP)
	m.HandleFunc("POST /vk/callback", s.handleVKCallback)
	// Some MCP clients (notably OpenAI's connector platform) are configured
	// with the bare origin URL instead of /mcp. Treat the root as an alias of
	// the MCP endpoint: the same auth, policy, host and body-limit checks apply.
	m.HandleFunc("POST /{$}", s.handleMCP)
	if s.browser != nil {
		m.Handle("/browser/mcp", s.browser)
	}
	if s.drive != nil {
		m.Handle("/drive/mcp", s.drive)
	}
	for id, h := range s.plugins {
		if h == nil || id == "" {
			continue
		}
		m.Handle("/"+id+"/mcp", h)
	}
}

// Handler returns the public HTTP handler with host validation and strict
// security headers. Admin sessions/cookies are never consulted here.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Pragma", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		if r.TLS != nil || (s.cfg.Public.TLSCertFile != "" && s.cfg.Public.TLSKeyFile != "") || strings.HasPrefix(strings.ToLower(s.cfg.Public.URL), "https://") {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if !s.hostAllowed(r) {
			writePublicError(w, http.StatusMisdirectedRequest, "host not allowed")
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(r *http.Request) bool {
	want := strings.TrimSpace(s.cfg.Public.Host)
	if want == "" {
		u, err := url.Parse(s.cfg.Public.URL)
		if err != nil || u.Hostname() == "" {
			return false
		}
		want = u.Hostname()
	} else if h, _, err := net.SplitHostPort(want); err == nil {
		want = h
	}
	got := r.Host
	if h, _, err := net.SplitHostPort(got); err == nil {
		got = h
	}
	got = strings.Trim(got, "[]")
	want = strings.Trim(want, "[]")
	return strings.EqualFold(got, want)
}

// handleVKCallback answers the VK Callback API confirmation request. VK calls
// this endpoint directly without admin auth; it only ever returns the
// configured confirmation string for the configured community.
func (s *Server) handleVKCallback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type    string `json:"type"`
		GroupID int64  `json:"group_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writePublicError(w, http.StatusBadRequest, "invalid json")
		return
	}
	group := ""
	if req.GroupID != 0 {
		group = strings.TrimSpace(strconv.FormatInt(req.GroupID, 10))
	}
	reply, ok := s.svc.VKCallbackReply(req.Type, group)
	if !ok {
		writePublicError(w, http.StatusNotFound, "unknown callback")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(reply))
}

// ---- metadata ----

func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writePublicError(w, http.StatusNotFound, "oauth is not enabled")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.oauth.ResourceURI(),
		"resource_name":            "OmniGate MCP",
		"authorization_servers":    []string{s.oauth.Issuer()},
		"scopes_supported":         []string{"mcp"},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) handleASMetadata(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writePublicError(w, http.StatusNotFound, "oauth is not enabled")
		return
	}
	iss := s.oauth.Issuer()
	meta := map[string]any{
		"issuer":                                     iss,
		"authorization_endpoint":                     iss + "/oauth/authorize",
		"token_endpoint":                             iss + "/oauth/token",
		"revocation_endpoint":                        iss + "/oauth/revoke",
		"response_types_supported":                   []string{"code"},
		"grant_types_supported":                      []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":           []string{"S256"},
		"scopes_supported":                           []string{"mcp"},
		"token_endpoint_auth_methods_supported":      []string{"none", "client_secret_basic", "client_secret_post"},
		"revocation_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"service_documentation":                      iss + "/oauth/authorize",
	}
	if s.oauth.AllowDynamic() {
		meta["registration_endpoint"] = iss + "/oauth/register"
	}
	writeJSON(w, http.StatusOK, meta)
}

// ---- /mcp ----

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if !s.mcpLimit.Allow(s.remoteHost(r)) {
		w.Header().Set("Retry-After", "10")
		writePublicError(w, http.StatusTooManyRequests, "too many requests")
		return
	}
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		s.challenge(w, "")
		return
	}
	id, err := s.identityForToken(r, token)
	if err != nil {
		s.challenge(w, "invalid_token")
		return
	}
	if s.svc.Emergency().DisableMCP || s.svc.Emergency().DisableExternal {
		writePublicError(w, http.StatusServiceUnavailable, "MCP access is disabled by emergency switch")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := readAllLimited(r.Body, 1<<20)
	if err != nil {
		writePublicError(w, http.StatusRequestEntityTooLarge, "request too large")
		return
	}
	out := s.mcp.HandleRPC(r.Context(), id, body)
	w.Header().Set("Content-Type", "application/json")
	if len(out) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (s *Server) identityForToken(r *http.Request, token string) (core.Identity, error) {
	if strings.HasPrefix(token, "pgo_at_") {
		if s.oauth == nil {
			return core.Identity{}, fmt.Errorf("oauth is not enabled")
		}
		id, err := s.oauth.AuthenticateToken(r.Context(), token, s.oauth.ResourceURI())
		if err != nil {
			return core.Identity{}, err
		}
		id.ViaMCP = true
		id.Network = "mcp"
		return id, nil
	}
	id, err := s.svc.AuthenticateClient(r.Context(), token)
	if err != nil {
		return core.Identity{}, err
	}
	if id.IsAdmin {
		return core.Identity{}, fmt.Errorf("administrator tokens cannot be used for MCP")
	}
	p := id.Policy
	if p == nil {
		p = policies.AdminPolicy()
	}
	id.Policy = p
	id.ViaMCP = true
	id.Network = "mcp"
	return id, nil
}

func (s *Server) challenge(w http.ResponseWriter, errCode string) {
	v := `Bearer realm="omnigate"`
	if s.oauth != nil {
		v += `, resource_metadata="` + s.oauth.Issuer() + `/.well-known/oauth-protected-resource"`
	}
	if errCode != "" {
		v += `, error="` + errCode + `"`
	}
	w.Header().Set("WWW-Authenticate", v)
	writePublicError(w, http.StatusUnauthorized, "bearer token required")
}

// ---- helpers ----

func bearerToken(v string) string {
	const prefix = "bearer "
	if len(v) <= len(prefix) || !strings.EqualFold(v[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(v[len(prefix):])
}

// remoteHost returns the client IP used for rate limiting and auditing. When
// the request arrives from an explicitly configured trusted proxy (the VPS
// bridge over WireGuard, a local reverse proxy, or loopback), the forwarded
// client IP is used instead of the proxy address, otherwise every external
// client would share a single rate-limit bucket. Forwarding headers are never
// trusted from any other peer, including arbitrary LAN/WireGuard hosts.
func (s *Server) remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.trustedProxy(host) {
		return host
	}
	if ip := parseIPHeader(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	for _, part := range strings.Split(r.Header.Get("X-Forwarded-For"), ",") {
		if ip := parseIPHeader(part); ip != "" {
			return ip
		}
	}
	return host
}

func (s *Server) trustedProxy(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	for _, n := range s.trustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// parseTrustedProxies builds the trusted proxy list. A nil list (config
// constructed without defaults) falls back to loopback; an explicit empty list
// disables proxy header trust entirely. Invalid entries are ignored because
// config validation rejects them before the server starts.
func parseTrustedProxies(entries []string) []*net.IPNet {
	if entries == nil {
		entries = []string{"127.0.0.0/8", "::1/128"}
	}
	out := make([]*net.IPNet, 0, len(entries))
	for _, raw := range entries {
		e := strings.TrimSpace(raw)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			_, ipnet, err := net.ParseCIDR(e)
			if err == nil && ipnet != nil {
				if ones, _ := ipnet.Mask.Size(); ones > 0 {
					out = append(out, ipnet)
				}
			}
			continue
		}
		ip := net.ParseIP(e)
		if ip == nil {
			continue
		}
		bits := 128
		if ip.To4() != nil {
			bits = 32
		}
		out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return out
}

func parseIPHeader(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	ip := net.ParseIP(v)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writePublicError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "status": status})
}

type rateLimiter struct {
	mu      sync.Mutex
	entries map[string]*rateEntry
	max     int
	window  time.Duration
	clock   func() time.Time
}

type rateEntry struct {
	count int
	reset time.Time
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{entries: map[string]*rateEntry{}, max: max, window: window, clock: time.Now}
}

func (l *rateLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clock()
	e, ok := l.entries[key]
	if !ok || !now.Before(e.reset) {
		l.entries[key] = &rateEntry{count: 1, reset: now.Add(l.window)}
		if len(l.entries) > 10000 {
			for k, v := range l.entries {
				if now.After(v.reset) {
					delete(l.entries, k)
				}
			}
		}
		return true
	}
	if e.count >= l.max {
		return false
	}
	e.count++
	return true
}

func constEq(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("body too large")
	}
	return b, nil
}
