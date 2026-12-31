package publicapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
	"private-gateway/internal/oauth"
)

// TestConsentCSRFStateless covers the regression where the consent form failed
// with "Security check failed" after a gateway restart, a retried submission
// or a duplicate GET of the authorize page. Tokens are HMAC-signed with a key
// persisted in the data dir, bound to the browser nonce cookie and to the
// exact OAuth parameters.
func TestConsentCSRFStateless(t *testing.T) {
	s, svc := newTestServer(t)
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
	// Keep brute-force guards out of this test's way.
	s.consentIPGuard = newAttemptGuard(1000, time.Second, time.Minute)
	s.consentGlobalGuard = newAttemptGuard(1000, time.Second, time.Minute)

	q := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"state":                 {"st-1"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	h := s.Handler()
	extract := func(w *httptest.ResponseRecorder) (string, *http.Cookie) {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("authorize GET = %d body=%s", w.Code, w.Body.String())
		}
		var ck *http.Cookie
		for _, c := range w.Result().Cookies() {
			if c.Name == consentCSRFCookie {
				ck = c
			}
		}
		body := w.Body.String()
		const marker = `name="csrf_token" value="`
		i := strings.Index(body, marker)
		if i < 0 {
			t.Fatal("csrf_token hidden input missing")
		}
		tok := body[i+len(marker):]
		if j := strings.Index(tok, `"`); j >= 0 {
			tok = tok[:j]
		}
		if tok == "" {
			t.Fatal("empty csrf token")
		}
		return tok, ck
	}
	getForm := func(h http.Handler, cookie *http.Cookie) (string, *http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "https://mcp.example.test/oauth/authorize?"+q.Encode(), nil)
		req.Host = "mcp.example.test"
		req.RemoteAddr = "203.0.113.10:1234"
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return extract(w)
	}
	post := func(h http.Handler, tok string, ck *http.Cookie, origin string) *httptest.ResponseRecorder {
		form := url.Values{
			"client_id":             {cl.ID},
			"redirect_uri":          {"https://chatgpt.com/cb"},
			"response_type":         {"code"},
			"state":                 {"st-1"},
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
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	tok, ck := getForm(h, nil)
	if ck == nil || ck.Value == "" {
		t.Fatal("csrf cookie missing")
	}

	// The same token can be retried (wrong password then retry) without
	// being consumed by a failed attempt.
	if w := post(h, tok, ck, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("first POST = %d, want 401", w.Code)
	}
	if w := post(h, tok, ck, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("retry POST = %d, want 401 (token must not be one-shot)", w.Code)
	}

	// A second GET reusing the browser cookie keeps the same nonce and yields
	// tokens that are both valid (no cookie/token race across tabs/prefetch).
	tok2, ck2 := getForm(h, ck)
	if ck2 != nil && ck2.Value != ck.Value {
		t.Fatalf("second GET rotated the nonce: %q -> %q", ck.Value, ck2.Value)
	}
	if w := post(h, tok2, ck, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("second-tab token POST = %d, want 401", w.Code)
	}

	// Simulated gateway restart: a new Server instance with the same data dir
	// keeps the signing key, so a page loaded before the restart still works.
	s2 := New(svc, s.cfg, Options{OAuth: s.oauth})
	s2.consentIPGuard = newAttemptGuard(1000, time.Second, time.Minute)
	s2.consentGlobalGuard = newAttemptGuard(1000, time.Second, time.Minute)
	if w := post(s2.Handler(), tok, ck, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("POST after restart = %d, want 401", w.Code)
	}

	// Cookie-less same-origin submission (webviews blocking storage) passes
	// CSRF but a cross-origin Origin header is still rejected.
	if w := post(h, tok, nil, "https://mcp.example.test"); w.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-less same-origin POST = %d, want 401", w.Code)
	}
	if w := post(h, tok, nil, "https://evil.example"); w.Code != http.StatusForbidden {
		t.Fatalf("cookie-less cross-origin POST = %d, want 403", w.Code)
	}
	if w := post(h, tok, nil, ""); w.Code != http.StatusForbidden {
		t.Fatalf("cookie-less POST without Origin = %d, want 403", w.Code)
	}

	// Some webviews omit Origin/Referer entirely but send Fetch Metadata.
	fetchForm := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"state":                 {"st-1"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
		"bound_client_id":       {boundCl.ID},
		"csrf_token":            {tok},
		"username":              {"admin"},
		"password":              {"wrong-password"},
	}
	freq := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/oauth/authorize", strings.NewReader(fetchForm.Encode()))
	freq.Host = "mcp.example.test"
	freq.RemoteAddr = "203.0.113.10:1234"
	freq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	freq.Header.Set("Sec-Fetch-Site", "same-origin")
	fw := httptest.NewRecorder()
	h.ServeHTTP(fw, freq)
	if fw.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-less Sec-Fetch-Site same-origin POST = %d, want 401", fw.Code)
	}
	if csp := fw.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "https://chatgpt.com") {
		t.Fatalf("consent CSP must allow redirect origin after form POST, got %q", csp)
	}

	// Cross-parameter reuse: token for st-1 submitted with st-2 must fail.
	form := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"state":                 {"st-2"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
		"bound_client_id":       {boundCl.ID},
		"csrf_token":            {tok},
		"username":              {"admin"},
		"password":              {"wrong-password"},
	}
	req2 := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/oauth/authorize", strings.NewReader(form.Encode()))
	req2.Host = "mcp.example.test"
	req2.RemoteAddr = "203.0.113.10:1234"
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.AddCookie(ck)
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("token reused with different state = %d, want 403", w2.Code)
	}
}

func TestConsentCSRFSameOriginFallbacks(t *testing.T) {
	s, svc := newTestServer(t)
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
	s.consentIPGuard = newAttemptGuard(1000, time.Second, time.Minute)
	s.consentGlobalGuard = newAttemptGuard(1000, time.Second, time.Minute)

	params := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"state":                 {"st-1"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	h := s.Handler()
	get := httptest.NewRequest(http.MethodGet, "https://mcp.example.test/oauth/authorize?"+params.Encode(), nil)
	get.Host = "mcp.example.test"
	get.RemoteAddr = "203.0.113.10:1234"
	gw := httptest.NewRecorder()
	h.ServeHTTP(gw, get)
	if gw.Code != http.StatusOK {
		t.Fatalf("authorize GET = %d body=%s", gw.Code, gw.Body.String())
	}
	body := gw.Body.String()
	const marker = `name="csrf_token" value="`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatal("csrf_token hidden input missing")
	}
	tok := body[i+len(marker):]
	tok = tok[:strings.Index(tok, `"`)]
	var ck *http.Cookie
	for _, c := range gw.Result().Cookies() {
		if c.Name == consentCSRFCookie {
			ck = c
		}
	}
	if ck == nil {
		t.Fatal("csrf cookie missing")
	}

	post := func(cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
		form := url.Values{
			"client_id":             {cl.ID},
			"redirect_uri":          {"https://chatgpt.com/cb"},
			"response_type":         {"code"},
			"state":                 {"st-1"},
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
		if cookie != nil {
			req.AddCookie(cookie)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// A stale cookie from a concurrent first GET must not reject a same-origin
	// form submission.
	stale := &http.Cookie{Name: consentCSRFCookie, Value: "stale-nonce-from-another-tab"}
	if w := post(stale, map[string]string{"Origin": "https://mcp.example.test"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("stale cookie + same-origin Origin = %d, want 401", w.Code)
	}

	// Opaque Origin (webview/sandbox) is acceptable only with Fetch Metadata
	// confirming same-origin.
	if w := post(nil, map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}); w.Code != http.StatusUnauthorized {
		t.Fatalf("Origin null + same-origin fetch metadata = %d, want 401", w.Code)
	}
	if w := post(nil, map[string]string{"Origin": "null"}); w.Code != http.StatusForbidden {
		t.Fatalf("Origin null without same-origin signal = %d, want 403", w.Code)
	}

	// Even a matching cookie must not authorize an explicit cross-origin form.
	if w := post(ck, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden {
		t.Fatalf("matching cookie + cross-origin Origin = %d, want 403", w.Code)
	}
	if w := post(ck, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("matching cookie without Origin = %d, want 401", w.Code)
	}
}

func TestConsentFormActionAllowsRedirectOrigin(t *testing.T) {
	s, svc := newTestServer(t)
	ctx := context.Background()
	cl, _, err := s.oauth.CreateClient(ctx, oauth.ClientInput{
		Name: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/connector/oauth/abc"}, Public: true,
	}, "manual")
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	_ = svc
	q := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/connector/oauth/abc"},
		"response_type":         {"code"},
		"scope":                 {"mcp"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	h := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "https://mcp.example.test/oauth/authorize?"+q.Encode(), nil)
	req.Host = "mcp.example.test"
	req.RemoteAddr = "203.0.113.10:1234"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("authorize GET = %d body=%s", w.Code, w.Body.String())
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "form-action 'self' https://chatgpt.com;") {
		t.Fatalf("form-action must include redirect origin, got %q", csp)
	}
	if strings.Contains(csp, "form-action 'self';") {
		t.Fatalf("form-action must not be self-only, got %q", csp)
	}
	if strings.Contains(strings.ToLower(w.Body.String()), "<script") {
		t.Fatal("consent page must not contain inline scripts; CSP default-src 'none' blocks them")
	}
}
