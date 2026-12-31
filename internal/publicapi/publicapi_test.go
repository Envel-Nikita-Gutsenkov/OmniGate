package publicapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"private-gateway/internal/adapters"
	"private-gateway/internal/config"
	"private-gateway/internal/core"

	"private-gateway/internal/oauth"
	"private-gateway/internal/storage"
)

func newTestServer(t *testing.T) (*Server, *core.Service) {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Public.Enabled = true
	cfg.Public.URL = "https://mcp.example.test"
	cfg.OAuth.Enabled = true
	cfg.OAuth.AllowDynamicRegistration = true
	cfg.Modules.Browser.Enabled = true
	cfg.Modules.Drive.Enabled = true
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := core.New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	osvc := oauth.New(svc, cfg.OAuth, cfg.Public.URL)
	s := New(svc, cfg, Options{OAuth: osvc})
	return s, svc
}

func doReq(h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://mcp.example.test"+path, strings.NewReader(body))
	req.Host = "mcp.example.test"
	req.RemoteAddr = "203.0.113.10:1234"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestMetadataAndHostValidation(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()

	rr := doReq(h, http.MethodGet, "/.well-known/oauth-authorization-server", "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("metadata status = %d body=%s", rr.Code, rr.Body.String())
	}
	var meta map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["issuer"] != "https://mcp.example.test" {
		t.Fatalf("unexpected issuer: %v", meta["issuer"])
	}
	if meta["registration_endpoint"] != "https://mcp.example.test/oauth/register" {
		t.Fatalf("missing dynamic registration endpoint")
	}

	req := httptest.NewRequest(http.MethodGet, "https://evil.example/mcp", nil)
	req.Host = "evil.example"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMisdirectedRequest {
		t.Fatalf("wrong host status = %d, want 421", w.Code)
	}
}

func TestRootEndpointIsMCPAlias(t *testing.T) {
	s, svc := newTestServer(t)
	h := s.Handler()

	// Unauthenticated POST / must be treated as MCP, not 404.
	rr := doReq(h, http.MethodPost, "/", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("POST / without token status = %d body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Header().Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("POST / missing resource_metadata challenge: %q", rr.Header().Get("WWW-Authenticate"))
	}

	// Build a real bound OAuth access token and verify root alias works end to end.
	ctx := context.Background()
	bound, _, err := svc.CreateClient(ctx, core.Identity{ID: "admin", IsAdmin: true}, core.ClientInput{Name: "bound-chat"})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	cl, _, err := s.oauth.CreateClient(ctx, oauth.ClientInput{
		Name: "OpenAI", RedirectURIs: []string{"https://chatgpt.com/cb"}, Public: true,
	}, "manual")
	if err != nil {
		t.Fatalf("CreateClient(oauth): %v", err)
	}
	verifier := "verifier-abcdefghijklmnopqrstuvwxyz0123456789-._~"
	sum := sha256.Sum256([]byte(verifier))
	code, oerr := s.oauth.CreateAuthorizationCode(ctx, oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "https://chatgpt.com/cb", Scope: "mcp",
		CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), CodeChallengeMethod: "S256",
		BoundClientID: bound.ID, Username: "admin",
	})
	if oerr != nil {
		t.Fatalf("CreateAuthorizationCode: %v", oerr)
	}
	tok, oerr := s.oauth.ExchangeCode(ctx, cl.ID, "", code, "https://chatgpt.com/cb", verifier)
	if oerr != nil {
		t.Fatalf("ExchangeCode: %v", oerr)
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	for _, path := range []string{"/", "/mcp"} {
		rr = doReq(h, http.MethodPost, path, body, tok.AccessToken)
		if rr.Code != http.StatusOK {
			t.Fatalf("POST %s with token status = %d body=%s", path, rr.Code, rr.Body.String())
		}
		if !strings.Contains(rr.Body.String(), `"serverInfo"`) {
			t.Fatalf("POST %s unexpected body: %s", path, rr.Body.String())
		}
	}
	if rr := doReq(h, http.MethodGet, "/", "", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET / status = %d, want 405", rr.Code)
	}
}

func TestMCPRequiresTokenAndRejectsAdminPath(t *testing.T) {
	s, svc := newTestServer(t)
	h := s.Handler()

	rr := doReq(h, http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, "")
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", rr.Code)
	}
	wa := rr.Header().Get("WWW-Authenticate")
	if !strings.Contains(wa, "resource_metadata=") || !strings.Contains(wa, "/.well-known/oauth-protected-resource") {
		t.Fatalf("WWW-Authenticate missing resource_metadata: %q", wa)
	}

	// Admin interface routes must not exist on the public listener.
	if rr := doReq(h, http.MethodGet, "/api/settings", "", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("public /api route exposed: %d", rr.Code)
	}
	if svc == nil {
		t.Fatal("service missing")
	}
}

func TestConsentCSRFBindsFormToCookie(t *testing.T) {
	s, svc := newTestServer(t)
	h := s.Handler()
	ctx := context.Background()
	boundCl, _, err := svc.CreateClient(ctx, core.Identity{ID: "admin", IsAdmin: true}, core.ClientInput{Name: "bound-chat"})
	if err != nil {
		t.Fatalf("CreateClient(bound): %v", err)
	}
	cl, _, err := s.oauth.CreateClient(ctx, oauth.ClientInput{
		Name: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/cb"}, Public: true,
	}, "manual")
	if err != nil {
		t.Fatalf("CreateClient(ext): %v", err)
	}
	q := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	getForm := func() (string, *http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "https://mcp.example.test/oauth/authorize?"+q.Encode(), nil)
		req.Host = "mcp.example.test"
		req.RemoteAddr = "203.0.113.10:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("authorize GET status = %d body=%s", w.Code, w.Body.String())
		}
		var ck *http.Cookie
		for _, c := range w.Result().Cookies() {
			if c.Name == consentCSRFCookie {
				ck = c
			}
		}
		if ck == nil || ck.Value == "" || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
			t.Fatalf("consent CSRF cookie missing or weak: %+v", ck)
		}
		body := w.Body.String()
		const marker = `name="csrf_token" value="`
		i := strings.Index(body, marker)
		if i < 0 {
			t.Fatal("csrf_token hidden input missing from consent form")
		}
		tok := body[i+len(marker):]
		if j := strings.Index(tok, `"`); j >= 0 {
			tok = tok[:j]
		}
		if tok == "" {
			t.Fatal("empty csrf token in form")
		}
		return tok, ck
	}
	postForm := func(tok string, ck *http.Cookie) *httptest.ResponseRecorder {
		form := url.Values{
			"client_id":             {cl.ID},
			"redirect_uri":          {"https://chatgpt.com/cb"},
			"response_type":         {"code"},
			"code_challenge":        {strings.Repeat("a", 43)},
			"code_challenge_method": {"S256"},
			"bound_client_id":       {boundCl.ID},
			"csrf_token":            {tok},
			"username":              {"admin"},
			"password":              {"wrong-password"},
		}
		req := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/oauth/authorize", strings.NewReader(form.Encode()))
		req.Host = "mcp.example.test"
		req.RemoteAddr = "203.0.113.10:1234"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if ck != nil {
			req.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// A valid token without the browser cookie must fail the CSRF check.
	tok, _ := getForm()
	if w := postForm(tok, nil); w.Code != http.StatusForbidden {
		t.Fatalf("POST without cookie status = %d, want 403", w.Code)
	}
	// A valid cookie without the matching form token must fail too.
	tok, ck := getForm()
	if w := postForm("bogus", ck); w.Code != http.StatusForbidden {
		t.Fatalf("POST with mismatched token status = %d, want 403", w.Code)
	}
	// With both cookie and token, CSRF passes and the request reaches admin auth.
	tok, ck = getForm()
	if w := postForm(tok, ck); w.Code != http.StatusUnauthorized {
		t.Fatalf("POST with valid CSRF and wrong credentials status = %d, want 401", w.Code)
	}
}

func TestOAuthDisabledHidesEndpoints(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Public.Host = "localhost"
	store, err := storage.Open(cfg.Storage.DataDir, false, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := core.New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	s := New(svc, cfg, Options{})
	h := s.Handler()
	host := "localhost"
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/oauth/authorize"} {
		req := httptest.NewRequest(http.MethodGet, "https://"+host+path, nil)
		req.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s with oauth disabled = %d, want 404", path, w.Code)
		}
	}
}

func TestDynamicRegistrationAndPublicTokenFlow(t *testing.T) {
	s, svc := newTestServer(t)
	h := s.Handler()

	// A non-admin MCP client is needed to bind the OAuth grant to.
	cdata, _, err := svc.CreateClient(context.Background(), core.Identity{ID: "admin", IsAdmin: true}, core.ClientInput{Name: "bound-chat"})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	_ = cdata

	rr := doReq(h, http.MethodPost, "/oauth/register",
		`{"client_name":"ChatGPT","redirect_uris":["https://chatgpt.com/connector_platform_oauth_redirect"],"token_endpoint_auth_method":"none"}`, "")
	if rr.Code != http.StatusCreated {
		t.Fatalf("register status = %d body=%s", rr.Code, rr.Body.String())
	}
	var reg map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &reg); err != nil {
		t.Fatal(err)
	}
	if reg["client_id"] == nil || reg["token_endpoint_auth_method"] != "none" {
		t.Fatalf("unexpected registration response: %v", reg)
	}
	if _, ok := reg["client_secret"]; ok {
		t.Fatalf("public client must not receive a secret")
	}
	if rr2 := doReq(h, http.MethodPost, "/oauth/token", "grant_type=authorization_code&code=x&redirect_uri=y&code_verifier=z&client_id=unknown", ""); rr2.Code != http.StatusUnauthorized && rr2.Code != http.StatusBadRequest {
		t.Fatalf("unknown client token status = %d", rr2.Code)
	}
}

func TestRemoteHostTrustedProxy(t *testing.T) {
	s := &Server{trustedProxies: parseTrustedProxies([]string{
		"127.0.0.0/8", "::1/128", "10.20.0.1/32", "172.18.0.5/32",
	})}
	cases := []struct {
		remote, realIP, xff, want string
	}{
		{"203.0.113.5:1234", "198.51.100.1", "", "203.0.113.5"},
		{"127.0.0.1:1234", "198.51.100.1", "", "198.51.100.1"},
		{"172.18.0.5:1234", "", "198.51.100.2, 10.0.0.1", "198.51.100.2"},
		{"10.20.0.1:1234", "garbage", "198.51.100.3", "198.51.100.3"},
		{"127.0.0.1:1234", "", "", "127.0.0.1"},
		// Any other LAN/WireGuard peer is not a trusted proxy: spoofed
		// forwarding headers must be ignored and the peer IP used instead.
		{"192.168.10.55:4321", "198.51.100.9", "198.51.100.9", "192.168.10.55"},
		{"10.20.0.6:4321", "198.51.100.9", "198.51.100.9", "10.20.0.6"},
		{"10.20.0.2:4321", "198.51.100.9", "198.51.100.9", "10.20.0.2"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/mcp", nil)
		req.RemoteAddr = tc.remote
		if tc.realIP != "" {
			req.Header.Set("X-Real-IP", tc.realIP)
		}
		if tc.xff != "" {
			req.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := s.remoteHost(req); got != tc.want {
			t.Errorf("remoteHost(remote=%s real=%q xff=%q) = %q, want %q", tc.remote, tc.realIP, tc.xff, got, tc.want)
		}
	}
}

func TestRemoteHostDefaultTrustsOnlyLoopback(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/mcp", nil)
	req.RemoteAddr = "192.168.10.77:1234"
	req.Header.Set("X-Real-IP", "198.51.100.1")
	if got := s.remoteHost(req); got != "192.168.10.77" {
		t.Fatalf("spoofed LAN header trusted by default: got %q", got)
	}
	req.RemoteAddr = "127.0.0.1:1234"
	if got := s.remoteHost(req); got != "198.51.100.1" {
		t.Fatalf("loopback proxy header not trusted by default: got %q", got)
	}
}

func TestAuthorizeRejectsNonMCPScope(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	q := "client_id=nope&redirect_uri=https%3A%2F%2Fexample.com%2Fcb&response_type=code&scope=admin" +
		"&code_challenge=abcdefghijklmnopqrstuvwxyz0123456789-._~ABCDE&code_challenge_method=S256"
	rr := doReq(h, http.MethodGet, "/oauth/authorize?"+q, "", "")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "scope is supported") {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}
}

func TestRateLimits(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	for i := 0; i < 240; i++ {
		rr := doReq(h, http.MethodPost, "/mcp", "{}", "")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("mcp request %d status = %d", i+1, rr.Code)
		}
	}
	rr := doReq(h, http.MethodPost, "/mcp", "{}", "")
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("mcp 241st status = %d, want 429", rr.Code)
	}
	if rr.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After on 429")
	}

	s2, _ := newTestServer(t)
	h2 := s2.Handler()
	for i := 0; i < 60; i++ {
		rr := doReq(h2, http.MethodGet, "/oauth/authorize", "", "")
		if rr.Code == http.StatusTooManyRequests {
			t.Fatalf("authorize request %d unexpectedly rate limited", i+1)
		}
	}
	rr = doReq(h2, http.MethodGet, "/oauth/authorize", "", "")
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("authorize 61st status = %d, want 429", rr.Code)
	}
}
