package publicapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"private-gateway/internal/audit"
	"private-gateway/internal/auth"
	"private-gateway/internal/oauth"
)

var pkceChallengeRe = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)

type authorizeRequest struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	Scope               string
	State               string
	Resource            string
	CodeChallenge       string
	CodeChallengeMethod string
}

// onlyMCP reports whether the requested scope consists solely of the single
// scope this gateway supports. Any other value is rejected up front.
func onlyMCP(scope string) bool {
	for _, p := range strings.FieldsFunc(scope, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r'
	}) {
		if p != "mcp" {
			return false
		}
	}
	return true
}

func parseAuthorizeRequest(get func(string) string) authorizeRequest {
	pick := func(k string) string { return strings.TrimSpace(get(k)) }
	return authorizeRequest{
		ClientID:            pick("client_id"),
		RedirectURI:         pick("redirect_uri"),
		ResponseType:        pick("response_type"),
		Scope:               pick("scope"),
		State:               pick("state"),
		Resource:            pick("resource"),
		CodeChallenge:       pick("code_challenge"),
		CodeChallengeMethod: pick("code_challenge_method"),
	}
}

type boundClientOption struct {
	ID   string
	Name string
}

type consentPageData struct {
	Issuer              string
	ClientName          string
	ClientID            string
	RedirectURI         string
	ResponseType        string
	Scope               string
	State               string
	Resource            string
	CodeChallenge       string
	CodeChallengeMethod string
	BoundClients        []boundClientOption
	SelectedBound       string
	CSRFToken           string
	Error               string
	HasError            bool
}

func (s *Server) validateAuthorize(r *http.Request, p authorizeRequest) (oauth.Client, string, string) {
	if s.oauth == nil {
		return oauth.Client{}, "", "OAuth is not enabled."
	}
	if len(p.ClientID) == 0 || len(p.ClientID) > 200 {
		return oauth.Client{}, "", "Missing or invalid client_id."
	}
	if len(p.RedirectURI) == 0 || len(p.RedirectURI) > 1024 {
		return oauth.Client{}, "", "Missing or invalid redirect_uri."
	}
	if len(p.State) > 512 || len(p.Scope) > 256 || len(p.Resource) > 512 {
		return oauth.Client{}, "", "Authorization request parameters are too long."
	}
	if p.Scope != "" && !onlyMCP(p.Scope) {
		return oauth.Client{}, "", "Only the 'mcp' scope is supported."
	}
	c, err := s.oauth.GetClient(r.Context(), p.ClientID)
	if err != nil || c.Disabled {
		return oauth.Client{}, "", "Unknown or disabled OAuth client."
	}
	uriOK := false
	for _, u := range c.RedirectURIs {
		if u == p.RedirectURI {
			uriOK = true
			break
		}
	}
	if !uriOK {
		return oauth.Client{}, "", "redirect_uri is not registered for this client."
	}
	if p.ResponseType != "code" {
		return oauth.Client{}, "", "Only response_type=code is supported."
	}
	if p.CodeChallengeMethod != "S256" {
		return oauth.Client{}, "", "PKCE with code_challenge_method=S256 is required."
	}
	if !pkceChallengeRe.MatchString(p.CodeChallenge) {
		return oauth.Client{}, "", "Invalid code_challenge."
	}
	res := p.Resource
	switch {
	case res == "" || res == s.oauth.ResourceURI():
		res = s.oauth.ResourceURI()
	case res == s.oauth.Issuer() || res == strings.TrimRight(s.oauth.Issuer(), "/"):
		res = s.oauth.ResourceURI()
	default:
		return oauth.Client{}, "", "resource must be the gateway MCP endpoint."
	}
	return c, res, ""
}

func (s *Server) handleAuthorizeGet(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		renderConsentError(w, http.StatusNotFound, "OAuth is not enabled on this gateway.")
		return
	}
	if !s.authorizeGetLm.Allow(s.remoteHost(r)) {
		w.Header().Set("Retry-After", "10")
		renderConsentError(w, http.StatusTooManyRequests, "Too many attempts. Please wait and try again.")
		return
	}
	p := parseAuthorizeRequest(r.URL.Query().Get)
	c, res, problem := s.validateAuthorize(r, p)
	if problem != "" {
		renderConsentError(w, http.StatusBadRequest, problem)
		return
	}
	csrf := s.issueCSRF(s.consentNonce(w, r), p, res)
	data := consentPageData{
		Issuer: s.oauth.Issuer(), ClientName: c.Name, ClientID: c.ID,
		RedirectURI: p.RedirectURI, ResponseType: p.ResponseType,
		Scope: p.Scope, State: p.State, Resource: res,
		CodeChallenge: p.CodeChallenge, CodeChallengeMethod: p.CodeChallengeMethod,
		CSRFToken: csrf,
	}
	data.BoundClients = s.boundClients(r)
	if len(data.BoundClients) > 0 {
		data.SelectedBound = data.BoundClients[0].ID
	}
	renderConsentForm(w, http.StatusOK, data)
}

func (s *Server) handleAuthorizePost(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		renderConsentError(w, http.StatusNotFound, "OAuth is not enabled on this gateway.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	if err := r.ParseForm(); err != nil {
		renderConsentError(w, http.StatusBadRequest, "Invalid form submission.")
		return
	}
	if !s.authorizeLim.Allow(s.remoteHost(r)) {
		w.Header().Set("Retry-After", "30")
		renderConsentError(w, http.StatusTooManyRequests, "Too many attempts. Please wait and try again.")
		return
	}
	p := parseAuthorizeRequest(r.PostForm.Get)
	c, res, problem := s.validateAuthorize(r, p)
	if problem != "" {
		renderConsentError(w, http.StatusBadRequest, problem)
		return
	}
	bound := strings.TrimSpace(r.PostForm.Get("bound_client_id"))
	csrfOK, csrfReason := s.verifyCSRF(r, r.PostForm.Get("csrf_token"), p, res)
	username := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	second := r.PostForm.Get("second_factor")

	csrf := s.issueCSRF(s.consentNonce(w, r), p, res)
	data := consentPageData{
		Issuer: s.oauth.Issuer(), ClientName: c.Name, ClientID: c.ID,
		RedirectURI: p.RedirectURI, ResponseType: p.ResponseType,
		Scope: p.Scope, State: p.State, Resource: res,
		CodeChallenge: p.CodeChallenge, CodeChallengeMethod: p.CodeChallengeMethod,
		BoundClients: s.boundClients(r), SelectedBound: bound,
		CSRFToken: csrf,
	}
	if len(data.BoundClients) > 0 && data.SelectedBound == "" {
		data.SelectedBound = data.BoundClients[0].ID
	}
	if !csrfOK {
		slog.Warn("consent csrf rejected",
			"reason", csrfReason,
			"remote", s.remoteHost(r),
			"origin", publicOriginLabel(r),
			"sec_fetch_site", r.Header.Get("Sec-Fetch-Site"))
		data.Error = "Security check failed. Please reload the page and try again."
		data.HasError = true
		renderConsentForm(w, http.StatusForbidden, data)
		return
	}
	if bound == "" {
		if len(data.BoundClients) == 0 {
			data.Error = "В OmniGate нет обычных (не админских) MCP-клиентов. Откройте админку OmniGate → «Доступы» → «Создать клиента», задайте имя и профиль прав, затем обновите эту страницу. OAuth-клиента создавать не нужно: ChatGPT регистрируется автоматически."
		} else {
			data.Error = "Choose which MCP client the new connection will act as."
		}
		data.HasError = true
		renderConsentForm(w, http.StatusBadRequest, data)
		return
	}
	ip := s.remoteHost(r)
	if blocked, retry := s.consentIPGuard.Blocked(ip); blocked {
		w.Header().Set("Retry-After", retryAfterSeconds(retry))
		data.Error = "Too many failed sign-in attempts. Please wait and try again."
		data.HasError = true
		renderConsentForm(w, http.StatusTooManyRequests, data)
		return
	}
	if blocked, retry := s.consentGlobalGuard.Blocked("global"); blocked {
		w.Header().Set("Retry-After", retryAfterSeconds(retry))
		data.Error = "Sign-in is temporarily paused after repeated failures. Please wait and try again."
		data.HasError = true
		renderConsentForm(w, http.StatusTooManyRequests, data)
		return
	}
	user, ok := s.oauth.VerifyAdmin(r.Context(), username, password, second)
	if !ok {
		s.consentIPGuard.Fail(ip)
		s.consentGlobalGuard.Fail("global")
		data.Error = "Incorrect administrator credentials or second factor."
		data.HasError = true
		renderConsentForm(w, http.StatusUnauthorized, data)
		return
	}
	s.consentIPGuard.Reset(ip)
	s.consentGlobalGuard.Reset("global")
	code, oerr := s.oauth.CreateAuthorizationCode(r.Context(), oauth.CodeInput{
		ClientID: c.ID, RedirectURI: p.RedirectURI, Scope: p.Scope, Resource: res,
		CodeChallenge: p.CodeChallenge, CodeChallengeMethod: p.CodeChallengeMethod,
		BoundClientID: bound, Username: user,
	})
	if oerr != nil {
		data.Error = "Could not authorize: " + oerr.Description
		data.HasError = true
		renderConsentForm(w, http.StatusBadRequest, data)
		return
	}
	scope := p.Scope
	if strings.TrimSpace(scope) == "" {
		scope = "mcp"
	}
	_ = s.oauth.SaveConsent(r.Context(), oauth.Consent{
		ClientID: c.ID, Subject: user, BoundClientID: bound, Resource: res, Scope: scope,
	})
	s.svc.Audit.Record(r.Context(), audit.Event{
		ClientID: "oauth:" + c.ID, Operation: "oauth.consent.approve", PolicyDecision: "oauth",
		Result: "ok", Detail: "bound=" + bound, Timestamp: time.Now().Unix(),
	})
	u, err := url.Parse(p.RedirectURI)
	if err != nil {
		renderConsentError(w, http.StatusInternalServerError, "Invalid redirect_uri.")
		return
	}
	q := u.Query()
	q.Set("code", code)
	if p.State != "" {
		q.Set("state", p.State)
	}
	u.RawQuery = q.Encode()
	w.Header().Set("Location", u.String())
	w.WriteHeader(http.StatusFound)
}

func (s *Server) boundClients(r *http.Request) []boundClientOption {
	clients, err := s.svc.ListClients(r.Context())
	if err != nil {
		return nil
	}
	out := make([]boundClientOption, 0, len(clients))
	for _, c := range clients {
		if c.IsAdmin || !c.Enabled {
			continue
		}
		out = append(out, boundClientOption{ID: c.ID, Name: c.Name})
	}
	return out
}

func (s *Server) handleConsentCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(consentCSS))
}

// consentCSRFCookie carries a stable per-browser nonce. The form token is a
// stateless HMAC over this nonce and the OAuth request parameters, so a gateway
// restart, a retried submission or a second tab/prefetch of the same consent
// page cannot invalidate a form the user already has open.
const consentCSRFCookie = "pgw_consent_csrf"

const consentCSRFTTL = 15 * time.Minute

type csrfTokenPayload struct {
	Nonce               string `json:"n"`
	ClientID            string `json:"c"`
	RedirectURI         string `json:"r"`
	ResponseType        string `json:"t"`
	Scope               string `json:"s"`
	State               string `json:"st"`
	Resource            string `json:"res"`
	CodeChallenge       string `json:"cc"`
	CodeChallengeMethod string `json:"cm"`
	Expires             int64  `json:"e"`
}

// loadConsentKey keeps the HMAC key stable across restarts so that a consent
// page loaded before a restart still validates afterwards. The key file is
// private to the data directory; if it cannot be created the process falls
// back to an ephemeral key.
func loadConsentKey(dataDir string) []byte {
	path := filepath.Join(dataDir, "consent_csrf.key")
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b[:32]
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil
	}
	if dataDir != "" {
		if err := os.WriteFile(path, key, 0o600); err == nil {
			return key
		}
	}
	return key
}

func validCSRFNonce(v string) bool {
	if len(v) < 16 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// consentNonce returns the browser's existing nonce or issues a new one. It
// reuses an existing cookie so concurrent GETs produce tokens that remain
// valid against the same cookie in either tab.
func (s *Server) consentNonce(w http.ResponseWriter, r *http.Request) string {
	if ck, err := r.Cookie(consentCSRFCookie); err == nil && ck != nil && validCSRFNonce(ck.Value) {
		return ck.Value
	}
	nonce := auth.RandomToken(24)
	http.SetCookie(w, &http.Cookie{
		Name:     consentCSRFCookie,
		Value:    nonce,
		Path:     "/oauth/",
		MaxAge:   int((24 * time.Hour).Seconds()),
		HttpOnly: true,
		Secure:   s.secureCookies(r),
		SameSite: http.SameSiteStrictMode,
	})
	return nonce
}

func (s *Server) issueCSRF(nonce string, p authorizeRequest, res string) string {
	payload := csrfTokenPayload{
		Nonce: nonce, ClientID: p.ClientID, RedirectURI: p.RedirectURI,
		ResponseType: p.ResponseType, Scope: p.Scope, State: p.State,
		Resource: res, CodeChallenge: p.CodeChallenge,
		CodeChallengeMethod: p.CodeChallengeMethod,
		Expires:             time.Now().Add(consentCSRFTTL).Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, s.csrfKey)
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyCSRF validates a consent form token. The token is accepted when the
// browser nonce cookie matches, or when the submission is demonstrably
// same-origin (Origin/Referer/Fetch Metadata). A stale cookie from a concurrent
// first GET or a webview that blocks storage must not break a same-origin form
// submission; an explicit cross-origin Origin/Referer is always rejected.
func (s *Server) verifyCSRF(r *http.Request, formTok string, p authorizeRequest, res string) (bool, string) {
	if formTok == "" || len(formTok) > 4096 {
		return false, "missing_or_oversized"
	}
	parts := strings.Split(formTok, ".")
	if len(parts) != 2 {
		return false, "malformed"
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false, "bad_payload_base64"
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false, "bad_signature_base64"
	}
	mac := hmac.New(sha256.New, s.csrfKey)
	mac.Write(raw)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return false, "bad_signature"
	}
	var payload csrfTokenPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return false, "bad_payload_json"
	}
	if time.Now().Unix() > payload.Expires || payload.Expires <= 0 {
		return false, "expired"
	}
	if payload.ClientID != p.ClientID || payload.RedirectURI != p.RedirectURI ||
		payload.ResponseType != p.ResponseType || payload.Scope != p.Scope ||
		payload.State != p.State || payload.Resource != res ||
		payload.CodeChallenge != p.CodeChallenge || payload.CodeChallengeMethod != p.CodeChallengeMethod {
		return false, "parameter_mismatch"
	}
	if crossOriginConsentRequest(r) {
		return false, "cross_origin"
	}
	if ck, err := r.Cookie(consentCSRFCookie); err == nil && ck != nil && constEq(ck.Value, payload.Nonce) {
		return true, ""
	}
	if sameOriginConsentRequest(r) {
		return true, ""
	}
	return false, "cookie_mismatch_and_not_same_origin"
}

// publicOriginLabel returns a safe, loggable label for Origin/Referer headers.
func publicOriginLabel(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("Origin"))
	if v == "" {
		v = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if v == "" {
		return "none"
	}
	if strings.EqualFold(v, "null") {
		return "null"
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return "invalid"
	}
	return hostOnly(u.Host)
}

// crossOriginConsentRequest reports an explicit cross-site Origin or Referer.
// An opaque Origin ("null") is not treated as proof either way; callers fall
// back to Fetch Metadata for that case.
func crossOriginConsentRequest(r *http.Request) bool {
	for _, h := range []string{"Origin", "Referer"} {
		v := strings.TrimSpace(r.Header.Get(h))
		if v == "" || strings.EqualFold(v, "null") {
			continue
		}
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return true
		}
		if !strings.EqualFold(hostOnly(u.Host), hostOnly(r.Host)) {
			return true
		}
	}
	return false
}

func sameOriginConsentRequest(r *http.Request) bool {
	if crossOriginConsentRequest(r) {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" && !strings.EqualFold(origin, "null") {
		return true
	}
	if ref := strings.TrimSpace(r.Header.Get("Referer")); ref != "" {
		return true
	}
	// Some embedded webviews omit Origin/Referer on same-origin form posts
	// but still send Fetch Metadata. Only trust an explicit same-origin hint.
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "same-origin")
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

func (s *Server) secureCookies(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if s.cfg.Public.TLSCertFile != "" && s.cfg.Public.TLSKeyFile != "" {
		return true
	}
	// Public URL is validated as https whenever OAuth is enabled, including
	// deployments where TLS terminates at the relay or a reverse proxy.
	return strings.HasPrefix(strings.ToLower(s.cfg.Public.URL), "https://")
}

var consentTpl = template.Must(template.New("consent").Parse(consentHTML))

type consentErrorData struct {
	Message string
}

var consentErrorTpl = template.Must(template.New("consent-error").Parse(consentErrorHTML))

// consentFormAction builds the CSP form-action allowlist for the consent form.
// Browsers apply form-action to the form target *and* to every redirect that
// follows the submission, so the registered client redirect_uri origin must be
// allowed explicitly; otherwise a successful login is blocked when OmniGate
// redirects back to the client (observed in ChatGPT's browser).
func consentFormAction(redirectURI string) string {
	const fallback = "'self'"
	u, err := url.Parse(redirectURI)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fallback
	}
	origin := u.Scheme + "://" + u.Host
	return "'self' " + origin
}

func renderConsentForm(w http.ResponseWriter, status int, data consentPageData) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action "+consentFormAction(data.RedirectURI)+"; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = consentTpl.Execute(w, data)
}

func renderConsentError(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = consentErrorTpl.Execute(w, consentErrorData{Message: msg})
}

const consentCSS = `:root{color-scheme:light dark}
*{box-sizing:border-box}
body{margin:0;font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:#0f1216;color:#e6e9ef;display:flex;justify-content:center;padding:32px 16px}
.card{width:100%;max-width:520px;background:#171b22;border:1px solid #2a313c;border-radius:14px;padding:24px;box-shadow:0 10px 30px rgba(0,0,0,.35)}
h1{font-size:20px;margin:0 0 12px}
p{margin:8px 0;line-height:1.5;color:#b7c0cf}
.mono{font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;color:#e6e9ef;word-break:break-all}
label{display:block;margin:14px 0 6px;font-size:13px;color:#b7c0cf}
input,select{width:100%;padding:10px 12px;border-radius:8px;border:1px solid #303a48;background:#0f1216;color:#e6e9ef;font-size:14px}
button{margin-top:18px;width:100%;padding:11px 14px;border:0;border-radius:8px;background:#3b82f6;color:#fff;font-size:15px;font-weight:600;cursor:pointer}
button:hover{background:#2563eb}
.error{background:#3b1417;border:1px solid #7f1d1d;color:#fecaca;padding:10px 12px;border-radius:8px;margin-bottom:12px;font-size:14px}
.note{font-size:12px;color:#8b95a7;margin-top:14px}
hr{border:0;border-top:1px solid #262e3a;margin:18px 0}
`

const consentHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>Авторизация MCP</title>
<link rel="stylesheet" href="{{.Issuer}}/oauth/assets/consent.css">
</head>
<body>
<main class="card">
  <h1>Подключение внешнего клиента</h1>
  <p>Клиент <b>{{.ClientName}}</b> запрашивает доступ к вашему шлюзу OmniGate.</p>
  <p>Redirect URI: <span class="mono">{{.RedirectURI}}</span></p>
  <p>Область доступа: <span class="mono">{{if .Scope}}{{.Scope}}{{else}}mcp{{end}}</span></p>
  {{if .HasError}}<div class="error">{{.Error}}</div>{{end}}
  <form method="post" action="{{.Issuer}}/oauth/authorize" autocomplete="off">
    <input type="hidden" name="client_id" value="{{.ClientID}}">
    <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
    <input type="hidden" name="response_type" value="{{.ResponseType}}">
    <input type="hidden" name="scope" value="{{.Scope}}">
    <input type="hidden" name="state" value="{{.State}}">
    <input type="hidden" name="resource" value="{{.Resource}}">
    <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
    <input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
    <input type="hidden" name="csrf_token" value="{{.CSRFToken}}">

    {{if .BoundClients}}
    <label for="bound_client_id">Действовать от имени MCP-клиента</label>
    <select id="bound_client_id" name="bound_client_id" required>
      {{range .BoundClients}}
      <option value="{{.ID}}"{{if eq .ID $.SelectedBound}} selected{{end}}>{{.Name}} ({{.ID}})</option>
      {{end}}
    </select>
    <p class="note">Внешний клиент получит только права выбранного обычного (не админского) MCP-клиента из админки OmniGate → «Доступы». Если он уже есть в списке (например <b>local-agent</b>), просто выберите его — создавать ничего не нужно. OAuth-клиента вручную создавать не нужно: ChatGPT регистрируется сам.</p>
    {{else}}
    <p class="error">В OmniGate пока нет обычных (не админских) MCP-клиентов. Откройте админку OmniGate → «Доступы» → «Создать клиента», задайте имя и профиль прав, затем обновите эту страницу. OAuth-клиента создавать не нужно: ChatGPT регистрируется автоматически.</p>
    {{end}}

    <hr>
    <p>Подтвердите действие учётной записью администратора шлюза. Пароль передаётся только по защищённому соединению.</p>

    <label for="username">Логин администратора</label>
    <input id="username" name="username" type="text" autocomplete="username" required>

    <label for="password">Пароль</label>
    <input id="password" name="password" type="password" autocomplete="current-password" required>

    <label for="second_factor">Код 2FA или recovery-код (если включён)</label>
    <input id="second_factor" name="second_factor" type="text" inputmode="numeric" autocomplete="one-time-code">

    <button type="submit">Разрешить подключение</button>
  </form>
  <p class="note">Если вы не запускали это подключение, просто закройте страницу. Доступ выдан не будет.</p>
</main>
</body>
</html>
`

const consentErrorHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>Ошибка авторизации MCP</title>
<link rel="stylesheet" href="/oauth/assets/consent.css">
</head>
<body>
<main class="card">
  <h1>Не удалось выполнить запрос</h1>
  <div class="error">{{.Message}}</div>
  <p class="note">Вернитесь к клиенту и повторите подключение. Если проблема повторяется, проверьте настройки публичного доступа и OAuth в админке OmniGate.</p>
</main>
</body>
</html>
`
