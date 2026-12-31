// Package oauth implements a compact OAuth 2.1 authorization server for
// exposing the gateway's MCP endpoint to external clients such as ChatGPT.
// Everything (clients, codes, grants, tokens) is stored locally in SQLite;
// opaque token values are only ever stored as SHA-256 hashes.
package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"private-gateway/internal/audit"
	"private-gateway/internal/auth"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
)

const (
	prefixClient      = "pgw_oc_"
	prefixSecret      = "ocs_"
	prefixAccess      = "pgo_at_"
	prefixRefresh     = "pgo_rt_"
	prefixCode        = "pgo_ac_"
	prefixTokenID     = "ot_"
	prefixFamily      = "of_"
	defaultScope      = "mcp"
	maxRedirectURIs   = 8
	maxRedirectURILn  = 1024
	maxDynamicClients = 100
)

var (
	ErrNotFound = errors.New("oauth: not found")

	verifierRe = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)
	scopeSep   = regexp.MustCompile(`[\s,]+`)
)

// Error is an OAuth protocol error with an HTTP status hint.
type Error struct {
	Code        string `json:"error"`
	Description string `json:"error_description,omitempty"`
	Status      int    `json:"-"`
}

func (e *Error) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func oerr(code, desc string, status int) *Error {
	if status == 0 {
		status = 400
	}
	return &Error{Code: code, Description: desc, Status: status}
}

func serverError(desc string) *Error { return oerr("server_error", desc, 500) }

// Client is a registered OAuth client. Confidential secrets are never returned.
type Client struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Public       bool     `json:"public"`
	Registration string   `json:"registration"`
	Disabled     bool     `json:"disabled"`
	CreatedAt    int64    `json:"created_at"`
	LastUsedAt   int64    `json:"last_used_at"`
}

// ClientInput describes a new OAuth client.
type ClientInput struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Public       bool     `json:"public"`
}

// TokenInfo is a non-secret view of an issued token.
type TokenInfo struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	ClientID      string `json:"client_id"`
	BoundClientID string `json:"bound_client_id"`
	Scope         string `json:"scope"`
	Resource      string `json:"resource"`
	ExpiresAt     int64  `json:"expires_at"`
	Revoked       bool   `json:"revoked"`
	CreatedAt     int64  `json:"created_at"`
	LastUsedAt    int64  `json:"last_used_at"`
}

// Consent records an administrator's approval of a client/subject/resource.
type Consent struct {
	ClientID      string `json:"client_id"`
	ClientName    string `json:"client_name,omitempty"`
	Subject       string `json:"subject"`
	BoundClientID string `json:"bound_client_id"`
	Resource      string `json:"resource"`
	Scope         string `json:"scope"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// TokenResponse is the RFC 6749 token endpoint payload.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

// CodeInput carries the parameters of an authorization code grant.
type CodeInput struct {
	ClientID            string
	RedirectURI         string
	Scope               string
	Resource            string
	CodeChallenge       string
	CodeChallengeMethod string
	BoundClientID       string
	Username            string
}

// Service is the OAuth 2.1 authorization server.
type Service struct {
	svc         *core.Service
	issuer      string
	accessTTL   time.Duration
	refreshTTL  time.Duration
	codeTTL     time.Duration
	allowDynReg bool
	requireMFA  bool
	limiter     *auth.LoginLimiter
	now         func() time.Time
}

// New creates the OAuth service bound to the given public origin.
func New(svc *core.Service, cfg config.OAuthConfig, publicURL string) *Service {
	return &Service{
		svc:         svc,
		issuer:      strings.TrimRight(publicURL, "/"),
		accessTTL:   time.Duration(cfg.AccessTokenMinutes) * time.Minute,
		refreshTTL:  time.Duration(cfg.RefreshTokenDays) * 24 * time.Hour,
		codeTTL:     time.Duration(cfg.CodeMinutes) * time.Minute,
		allowDynReg: cfg.AllowDynamicRegistration,
		requireMFA:  cfg.RequireMFA,
		limiter:     auth.NewLoginLimiter(100, 5*time.Minute),
		now:         time.Now,
	}
}

func (s *Service) Issuer() string      { return s.issuer }
func (s *Service) ResourceURI() string { return s.issuer + "/mcp" }
func (s *Service) AllowDynamic() bool  { return s.allowDynReg }
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

func (s *Service) audit(ctx context.Context, op, result, detail, clientID string) {
	s.svc.Audit.Record(ctx, audit.Event{
		ClientID: "oauth:" + clientID, Operation: op, PolicyDecision: "oauth",
		Result: result, Detail: detail, Timestamp: s.now().Unix(),
	})
}

func sha256Hex(v string) string { return auth.HashToken(v) }

func newID(prefix string, n int) string { return prefix + auth.RandomToken(n) }

// ---- redirect URI validation ----

func normalizeRedirectURIs(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("at least one redirect_uri is required")
	}
	if len(in) > maxRedirectURIs {
		return nil, fmt.Errorf("at most %d redirect_uris allowed", maxRedirectURIs)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		uri := strings.TrimSpace(raw)
		if uri == "" || len(uri) > maxRedirectURILn {
			return nil, errors.New("invalid redirect_uri length")
		}
		u, err := url.Parse(uri)
		if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(uri, "*") {
			return nil, fmt.Errorf("invalid redirect_uri %q", uri)
		}
		switch strings.ToLower(u.Scheme) {
		case "https":
		case "http":
			if !isLoopbackHost(u.Hostname()) {
				return nil, errors.New("http redirect_uri only allowed for localhost")
			}
		default:
			return nil, fmt.Errorf("unsupported redirect_uri scheme %q", u.Scheme)
		}
		if !seen[uri] {
			seen[uri] = true
			out = append(out, uri)
		}
	}
	return out, nil
}

func isLoopbackHost(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && ip.IsLoopback()
}

// ---- client management ----

func (s *Service) CreateClient(ctx context.Context, in ClientInput, registration string) (Client, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 100 {
		return Client{}, "", errors.New("client name is required (max 100 characters)")
	}
	uris, err := normalizeRedirectURIs(in.RedirectURIs)
	if err != nil {
		return Client{}, "", err
	}
	if registration == "" {
		registration = "manual"
	}
	if registration == "dynamic" {
		var n int
		if err := s.svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_clients WHERE registration='dynamic'`).Scan(&n); err == nil && n >= maxDynamicClients {
			return Client{}, "", errors.New("too many dynamically registered clients; ask the administrator to clean up")
		}
	}
	rawJSON, _ := json.Marshal(uris)
	now := s.now().Unix()
	id := newID(prefixClient, 12)
	secret := ""
	secretHash := ""
	if !in.Public {
		secret = prefixSecret + auth.RandomToken(32)
		secretHash = sha256Hex(secret)
	}
	_, err = s.svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_clients(id, name, redirect_uris_json, client_secret_hash, public, registration, disabled, created_at)
		 VALUES(?,?,?,?,?,?,0,?)`,
		id, name, string(rawJSON), secretHash, boolInt(in.Public), registration, now)
	if err != nil {
		return Client{}, "", err
	}
	s.audit(ctx, "oauth.client.register", "ok", "registration="+registration, id)
	return Client{
		ID: id, Name: name, RedirectURIs: uris, Public: in.Public,
		Registration: registration, CreatedAt: now,
	}, secret, nil
}

func (s *Service) GetClient(ctx context.Context, id string) (Client, error) {
	row := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT id, name, redirect_uris_json, public, registration, disabled, created_at, last_used_at
		 FROM oauth_clients WHERE id=?`, id)
	c, err := scanClient(row.Scan)
	if err == sql.ErrNoRows {
		return Client{}, ErrNotFound
	}
	return c, err
}

func scanClient(scan func(...any) error) (Client, error) {
	var c Client
	var raw string
	var pub, disabled int
	if err := scan(&c.ID, &c.Name, &raw, &pub, &c.Registration, &disabled, &c.CreatedAt, &c.LastUsedAt); err != nil {
		return c, err
	}
	c.Public = pub == 1
	c.Disabled = disabled == 1
	_ = json.Unmarshal([]byte(raw), &c.RedirectURIs)
	return c, nil
}

func likePattern(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return "%" + v + "%"
}

func clampPage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// ListClientsPage returns oauth clients with optional status filter ("active",
// "disabled", "" for all), search and pagination, plus per-status counters.
func (s *Service) ListClientsPage(ctx context.Context, status, query string, limit, offset int) ([]Client, int, map[string]int, error) {
	limit, offset = clampPage(limit, offset)
	where := ` WHERE 1=1`
	args := []any{}
	if q := strings.TrimSpace(query); q != "" {
		where += ` AND LOWER(COALESCE(name,'')||' '||id||' '||COALESCE(redirect_uris_json,'')) LIKE ? ESCAPE '\'`
		args = append(args, likePattern(q))
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		where += ` AND disabled=0`
	case "disabled":
		where += ` AND disabled=1`
	}
	counts := map[string]int{}
	var all, active, disabled int
	if err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN disabled=0 THEN 1 ELSE 0 END),0),
		 COALESCE(SUM(CASE WHEN disabled=1 THEN 1 ELSE 0 END),0) FROM oauth_clients`).Scan(&all, &active, &disabled); err != nil {
		return nil, 0, counts, err
	}
	counts["all"], counts["active"], counts["disabled"] = all, active, disabled
	totalSQL := `SELECT COUNT(*) FROM oauth_clients` + where
	var total int
	if err := s.svc.Store.DB.QueryRowContext(ctx, totalSQL, args...).Scan(&total); err != nil {
		return nil, 0, counts, err
	}
	listSQL := `SELECT id, name, redirect_uris_json, public, registration, disabled, created_at, last_used_at FROM oauth_clients` + where + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.svc.Store.DB.QueryContext(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, counts, err
	}
	defer rows.Close()
	out := []Client{}
	for rows.Next() {
		c, err := scanClient(rows.Scan)
		if err != nil {
			return nil, 0, counts, err
		}
		out = append(out, c)
	}
	return out, total, counts, rows.Err()
}

func (s *Service) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := s.svc.Store.DB.QueryContext(ctx,
		`SELECT id, name, redirect_uris_json, public, registration, disabled, created_at, last_used_at
		 FROM oauth_clients ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Client{}
	for rows.Next() {
		c, err := scanClient(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) SetClientDisabled(ctx context.Context, id string, disabled bool) error {
	res, err := s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_clients SET disabled=? WHERE id=?`, boolInt(disabled), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if disabled {
		_ = s.RevokeAllForClient(ctx, id)
	}
	return nil
}

func (s *Service) DeleteClient(ctx context.Context, id string) error {
	tx, err := s.svc.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM oauth_tokens WHERE client_id=?`,
		`DELETE FROM oauth_codes WHERE client_id=?`,
		`DELETE FROM oauth_consents WHERE client_id=?`,
		`DELETE FROM oauth_clients WHERE id=?`,
	} {
		res, err := tx.ExecContext(ctx, q, id)
		if err != nil {
			return err
		}
		if strings.Contains(q, "oauth_clients") {
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
	}
	return tx.Commit()
}

// VerifyClientSecret returns true when the presented secret authenticates the
// client. Public clients have no secret.
func (s *Service) VerifyClientSecret(ctx context.Context, clientID, secret string) (Client, bool) {
	c, err := s.GetClient(ctx, clientID)
	if err != nil || c.Disabled {
		return c, false
	}
	if c.Public {
		return c, true
	}
	if secret == "" {
		return c, false
	}
	var hash string
	if err := s.svc.Store.DB.QueryRowContext(ctx, `SELECT client_secret_hash FROM oauth_clients WHERE id=?`, clientID).Scan(&hash); err != nil {
		return c, false
	}
	return c, subtle.ConstantTimeCompare([]byte(hash), []byte(sha256Hex(secret))) == 1
}

// ---- authorization codes ----

func (s *Service) CreateAuthorizationCode(ctx context.Context, in CodeInput) (string, *Error) {
	c, err := s.GetClient(ctx, in.ClientID)
	if err != nil || c.Disabled {
		return "", oerr("invalid_client", "unknown or disabled client", 401)
	}
	if !contains(c.RedirectURIs, in.RedirectURI) {
		return "", oerr("invalid_request", "redirect_uri is not registered for this client", 400)
	}
	if in.CodeChallengeMethod != "S256" {
		return "", oerr("invalid_request", "PKCE with S256 is required", 400)
	}
	if !verifierRe.MatchString(in.CodeChallenge) {
		return "", oerr("invalid_request", "invalid code_challenge", 400)
	}
	if in.BoundClientID == "" {
		return "", oerr("invalid_request", "bound MCP client is required", 400)
	}
	if _, err := s.svc.ClientIdentity(ctx, in.BoundClientID); err != nil {
		return "", oerr("invalid_request", "bound MCP client is not usable: "+err.Error(), 400)
	}
	scope, scopeErr := normalizeScope(in.Scope)
	if scopeErr != nil {
		return "", oerr("invalid_scope", scopeErr.Error(), 400)
	}
	resource, err := s.normalizeResource(in.Resource)
	if err != nil {
		return "", oerr("invalid_target", err.Error(), 400)
	}
	code := prefixCode + auth.RandomToken(32)
	_, err = s.svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_codes(code_hash, client_id, redirect_uri, scope, resource, code_challenge, code_challenge_method, bound_client_id, username, expires_at, used, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,0,?)`,
		sha256Hex(code), in.ClientID, in.RedirectURI, scope, resource, in.CodeChallenge,
		in.CodeChallengeMethod, in.BoundClientID, in.Username, s.now().Add(s.codeTTL).Unix(), s.now().Unix())
	if err != nil {
		return "", serverError("could not store code")
	}
	s.audit(ctx, "oauth.code.issue", "ok", "bound="+in.BoundClientID, in.ClientID)
	return code, nil
}

func (s *Service) ExchangeCode(ctx context.Context, clientID, clientSecret, code, redirectURI, verifier string) (*TokenResponse, *Error) {
	c, ok := s.VerifyClientSecret(ctx, clientID, clientSecret)
	if !ok {
		return nil, oerr("invalid_client", "client authentication failed", 401)
	}
	if code == "" || verifier == "" || redirectURI == "" {
		return nil, oerr("invalid_request", "code, redirect_uri and code_verifier are required", 400)
	}
	if !verifierRe.MatchString(verifier) {
		return nil, oerr("invalid_grant", "invalid code_verifier", 400)
	}
	tx, err := s.svc.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, serverError("storage error")
	}
	defer tx.Rollback()
	var storedClient, storedRedirect, scope, resource, challenge, method, bound, username string
	var expiresAt int64
	var used int
	err = tx.QueryRowContext(ctx,
		`SELECT client_id, redirect_uri, scope, resource, code_challenge, code_challenge_method, bound_client_id, username, expires_at, used
		 FROM oauth_codes WHERE code_hash=?`, sha256Hex(code)).
		Scan(&storedClient, &storedRedirect, &scope, &resource, &challenge, &method, &bound, &username, &expiresAt, &used)
	if err == sql.ErrNoRows {
		return nil, oerr("invalid_grant", "unknown authorization code", 400)
	}
	if err != nil {
		return nil, serverError("storage error")
	}
	if used != 0 || storedClient != c.ID || storedRedirect != redirectURI || method != "S256" ||
		expiresAt < s.now().Unix() {
		return nil, oerr("invalid_grant", "authorization code is invalid or expired", 400)
	}
	sum := sha256.Sum256([]byte(verifier))
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(base64.RawURLEncoding.EncodeToString(sum[:]))) != 1 {
		return nil, oerr("invalid_grant", "PKCE verification failed", 400)
	}
	res, err := tx.ExecContext(ctx, `UPDATE oauth_codes SET used=1 WHERE code_hash=? AND used=0`, sha256Hex(code))
	if err != nil {
		return nil, serverError("storage error")
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, oerr("invalid_grant", "authorization code already used", 400)
	}
	family := newID(prefixFamily, 12)
	resp, oerr2 := s.issuePair(ctx, tx, c.ID, bound, scope, resource, family)
	if oerr2 != nil {
		return nil, oerr2
	}
	if err := tx.Commit(); err != nil {
		return nil, serverError("storage error")
	}
	s.audit(ctx, "oauth.grant.exchange", "ok", "bound="+bound+" user="+username, c.ID)
	return resp, nil
}

func (s *Service) issuePair(ctx context.Context, tx *sql.Tx, clientID, bound, scope, resource, family string) (*TokenResponse, *Error) {
	now := s.now()
	access := prefixAccess + auth.RandomToken(32)
	refresh := prefixRefresh + auth.RandomToken(32)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO oauth_tokens(id, kind, token_hash, family_id, client_id, bound_client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,0,?)`,
		newID(prefixTokenID, 12), "access", sha256Hex(access), family, clientID, bound, scope, resource,
		now.Add(s.accessTTL).Unix(), now.Unix()); err != nil {
		return nil, serverError("could not issue access grant")
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO oauth_tokens(id, kind, token_hash, family_id, client_id, bound_client_id, scope, resource, expires_at, revoked, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,0,?)`,
		newID(prefixTokenID, 12), "refresh", sha256Hex(refresh), family, clientID, bound, scope, resource,
		now.Add(s.refreshTTL).Unix(), now.Unix()); err != nil {
		return nil, serverError("could not issue refresh grant")
	}
	return &TokenResponse{
		AccessToken: access, TokenType: "Bearer",
		ExpiresIn: int(s.accessTTL.Seconds()), RefreshToken: refresh, Scope: scope,
	}, nil
}

// Refresh rotates a refresh token. Reuse of a revoked/rotated refresh token
// revokes the whole family (OAuth 2.1 refresh token reuse detection).
func (s *Service) Refresh(ctx context.Context, clientID, clientSecret, refreshToken string) (*TokenResponse, *Error) {
	c, ok := s.VerifyClientSecret(ctx, clientID, clientSecret)
	if !ok {
		return nil, oerr("invalid_client", "client authentication failed", 401)
	}
	if !strings.HasPrefix(refreshToken, prefixRefresh) {
		return nil, oerr("invalid_grant", "invalid refresh_token", 400)
	}
	tx, err := s.svc.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, serverError("storage error")
	}
	defer tx.Rollback()
	var id, kind, family, storedClient, bound, scope, resource string
	var expiresAt int64
	var revoked int
	err = tx.QueryRowContext(ctx,
		`SELECT id, kind, family_id, client_id, bound_client_id, scope, resource, expires_at, revoked
		 FROM oauth_tokens WHERE token_hash=?`, sha256Hex(refreshToken)).
		Scan(&id, &kind, &family, &storedClient, &bound, &scope, &resource, &expiresAt, &revoked)
	if err == sql.ErrNoRows || kind != "refresh" || storedClient != c.ID {
		return nil, oerr("invalid_grant", "invalid refresh_token", 400)
	}
	if err != nil {
		return nil, serverError("storage error")
	}
	if revoked != 0 {
		_, _ = tx.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE family_id=?`, family)
		_ = tx.Commit()
		s.audit(ctx, "oauth.grant.reuse", "denied", "family="+family, c.ID)
		return nil, oerr("invalid_grant", "refresh grant was already rotated or revoked", 400)
	}
	if expiresAt < s.now().Unix() {
		return nil, oerr("invalid_grant", "refresh grant expired", 400)
	}
	if _, err := s.svc.ClientIdentity(ctx, bound); err != nil {
		return nil, oerr("invalid_grant", "bound MCP client is not usable", 400)
	}
	res, err := tx.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE id=? AND revoked=0`, id)
	if err != nil {
		return nil, serverError("storage error")
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, oerr("invalid_grant", "refresh grant already rotated", 400)
	}
	resp, oerr2 := s.issuePair(ctx, tx, c.ID, bound, scope, resource, family)
	if oerr2 != nil {
		return nil, oerr2
	}
	if err := tx.Commit(); err != nil {
		return nil, serverError("storage error")
	}
	s.audit(ctx, "oauth.grant.refresh", "ok", "bound="+bound, c.ID)
	return resp, nil
}

// Revoke implements RFC 7009. Unknown grants are a successful no-op.
func (s *Service) Revoke(ctx context.Context, clientID, clientSecret, token string) *Error {
	c, ok := s.VerifyClientSecret(ctx, clientID, clientSecret)
	if !ok {
		return oerr("invalid_client", "client authentication failed", 401)
	}
	if token == "" {
		return oerr("invalid_request", "token is required", 400)
	}
	var id, kind, family, storedClient string
	err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT id, kind, family_id, client_id FROM oauth_tokens WHERE token_hash=?`, sha256Hex(token)).
		Scan(&id, &kind, &family, &storedClient)
	if err == sql.ErrNoRows || storedClient != c.ID {
		return nil
	}
	if err != nil {
		return serverError("storage error")
	}
	if kind == "refresh" {
		_, _ = s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE family_id=?`, family)
	} else {
		_, _ = s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE id=?`, id)
	}
	s.audit(ctx, "oauth.grant.revoke", "ok", "kind="+kind, c.ID)
	return nil
}

// AuthenticateToken validates a bearer access token for the given resource
// and returns the bound MCP client identity.
func (s *Service) AuthenticateToken(ctx context.Context, raw, expectedResource string) (core.Identity, error) {
	if !strings.HasPrefix(raw, prefixAccess) {
		return core.Identity{}, errors.New("not an oauth access grant")
	}
	var kind, clientID, bound, scope, resource, tokenID string
	var expiresAt int64
	var revoked, disabled int
	err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT t.id, t.kind, t.client_id, t.bound_client_id, t.scope, t.resource, t.expires_at, t.revoked, c.disabled
		 FROM oauth_tokens t JOIN oauth_clients c ON c.id = t.client_id
		 WHERE t.token_hash=?`, sha256Hex(raw)).
		Scan(&tokenID, &kind, &clientID, &bound, &scope, &resource, &expiresAt, &revoked, &disabled)
	if err != nil || kind != "access" {
		return core.Identity{}, errors.New("invalid access grant")
	}
	if disabled != 0 {
		return core.Identity{}, errors.New("oauth client disabled")
	}
	if revoked != 0 {
		return core.Identity{}, errors.New("access grant revoked")
	}
	if expiresAt < s.now().Unix() {
		return core.Identity{}, errors.New("access grant expired")
	}
	if resource != "" && expectedResource != "" && resource != expectedResource {
		return core.Identity{}, errors.New("access grant audience mismatch")
	}
	if !scopeHasMCP(scope) {
		return core.Identity{}, errors.New("access grant does not include the mcp scope")
	}
	id, err := s.svc.ClientIdentity(ctx, bound)
	if err != nil {
		return core.Identity{}, err
	}
	_, _ = s.svc.Store.DB.ExecContext(ctx,
		`UPDATE oauth_tokens SET last_used_at=? WHERE id=?`, s.now().Unix(), tokenID)
	_, _ = s.svc.Store.DB.ExecContext(ctx,
		`UPDATE oauth_clients SET last_used_at=? WHERE id=?`, s.now().Unix(), clientID)
	id.ViaMCP = true
	id.Network = "mcp"
	s.svc.Audit.Record(ctx, audit.Event{
		ClientID: id.ID, Operation: "oauth.grant.use", PolicyDecision: "oauth",
		Result: "ok", Detail: "bound=" + bound, Timestamp: s.now().Unix(),
	})
	return id, nil
}

// ---- admin views of grants and consents ----

// ListTokensPage returns grants/tokens with status filter ("active",
// "revoked", "expired", "" for all), search, pagination and counters.
func (s *Service) ListTokensPage(ctx context.Context, clientID, status, query string, limit, offset int) ([]TokenInfo, int, map[string]int, error) {
	limit, offset = clampPage(limit, offset)
	now := s.now().Unix()
	baseWhere := ` WHERE 1=1`
	baseArgs := []any{}
	if clientID = strings.TrimSpace(clientID); clientID != "" {
		baseWhere += ` AND client_id=?`
		baseArgs = append(baseArgs, clientID)
	}
	statusWhere := ` WHERE 1=1`
	if clientID != "" {
		statusWhere += ` AND client_id=?`
	}
	counts := map[string]int{}
	var all, active, revoked, expired int
	if err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*),
		 COALESCE(SUM(CASE WHEN revoked=0 AND (expires_at=0 OR expires_at>?) THEN 1 ELSE 0 END),0),
		 COALESCE(SUM(CASE WHEN revoked=1 THEN 1 ELSE 0 END),0),
		 COALESCE(SUM(CASE WHEN revoked=0 AND expires_at>0 AND expires_at<=? THEN 1 ELSE 0 END),0)
		 FROM oauth_tokens`+statusWhere, append([]any{now, now}, baseArgs...)...).Scan(&all, &active, &revoked, &expired); err != nil {
		return nil, 0, counts, err
	}
	counts["all"], counts["active"], counts["revoked"], counts["expired"] = all, active, revoked, expired

	where := baseWhere
	args := append([]any{}, baseArgs...)
	if q := strings.TrimSpace(query); q != "" {
		where += ` AND LOWER(id||' '||client_id||' '||bound_client_id||' '||scope||' '||resource||' '||kind) LIKE ? ESCAPE '\'`
		args = append(args, likePattern(q))
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "revoked":
		where += ` AND revoked=1`
	case "expired":
		where += ` AND revoked=0 AND expires_at>0 AND expires_at<=?`
		args = append(args, now)
	case "active":
		where += ` AND revoked=0 AND (expires_at=0 OR expires_at>?)`
		args = append(args, now)
	}
	var total int
	if err := s.svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_tokens`+where, args...).Scan(&total); err != nil {
		return nil, 0, counts, err
	}
	q := `SELECT id, kind, client_id, bound_client_id, scope, resource, expires_at, revoked, created_at, last_used_at FROM oauth_tokens` + where + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.svc.Store.DB.QueryContext(ctx, q, listArgs...)
	if err != nil {
		return nil, 0, counts, err
	}
	defer rows.Close()
	out := []TokenInfo{}
	for rows.Next() {
		var t TokenInfo
		var rev int
		if err := rows.Scan(&t.ID, &t.Kind, &t.ClientID, &t.BoundClientID, &t.Scope, &t.Resource,
			&t.ExpiresAt, &rev, &t.CreatedAt, &t.LastUsedAt); err != nil {
			return nil, 0, counts, err
		}
		t.Revoked = rev == 1
		out = append(out, t)
	}
	return out, total, counts, rows.Err()
}

func (s *Service) ListTokens(ctx context.Context, clientID string) ([]TokenInfo, error) {
	out, _, _, err := s.ListTokensPage(ctx, clientID, "", "", 500, 0)
	return out, err
}

func (s *Service) RevokeTokenByID(ctx context.Context, id string) error {
	var kind, family string
	err := s.svc.Store.DB.QueryRowContext(ctx, `SELECT kind, family_id FROM oauth_tokens WHERE id=?`, id).Scan(&kind, &family)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind == "refresh" {
		_, err = s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE family_id=?`, family)
	} else {
		_, err = s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE id=?`, id)
	}
	return err
}

func (s *Service) RevokeAllForClient(ctx context.Context, clientID string) error {
	_, err := s.svc.Store.DB.ExecContext(ctx, `UPDATE oauth_tokens SET revoked=1 WHERE client_id=?`, clientID)
	return err
}

func (s *Service) GetConsent(ctx context.Context, clientID, subject, resource string) (*Consent, error) {
	row := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT c.client_id, COALESCE(cl.name,''), c.subject, c.bound_client_id, c.resource, c.scope, c.created_at, c.updated_at
		 FROM oauth_consents c LEFT JOIN oauth_clients cl ON cl.id=c.client_id
		 WHERE c.client_id=? AND c.subject=? AND c.resource=?`, clientID, subject, resource)
	var c Consent
	err := row.Scan(&c.ClientID, &c.ClientName, &c.Subject, &c.BoundClientID, &c.Resource, &c.Scope, &c.CreatedAt, &c.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Service) SaveConsent(ctx context.Context, c Consent) error {
	now := s.now().Unix()
	_, err := s.svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_consents(client_id, subject, bound_client_id, resource, scope, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(client_id, subject, resource) DO UPDATE SET
			bound_client_id=excluded.bound_client_id, scope=excluded.scope, updated_at=excluded.updated_at`,
		c.ClientID, c.Subject, c.BoundClientID, c.Resource, c.Scope, now, now)
	return err
}

// ListConsentsPage returns consents with search and pagination.
func (s *Service) ListConsentsPage(ctx context.Context, query string, limit, offset int) ([]Consent, int, error) {
	limit, offset = clampPage(limit, offset)
	where := ` WHERE 1=1`
	args := []any{}
	if q := strings.TrimSpace(query); q != "" {
		where += ` AND LOWER(c.client_id||' '||COALESCE(cl.name,'')||' '||c.subject||' '||c.bound_client_id||' '||c.resource||' '||c.scope) LIKE ? ESCAPE '\'`
		args = append(args, likePattern(q))
	}
	var total int
	if err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM oauth_consents c LEFT JOIN oauth_clients cl ON cl.id=c.client_id`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.svc.Store.DB.QueryContext(ctx,
		`SELECT c.client_id, COALESCE(cl.name,''), c.subject, c.bound_client_id, c.resource, c.scope, c.created_at, c.updated_at
		 FROM oauth_consents c LEFT JOIN oauth_clients cl ON cl.id=c.client_id`+where+`
		 ORDER BY c.updated_at DESC, c.client_id, c.subject, c.resource LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Consent{}
	for rows.Next() {
		var c Consent
		if err := rows.Scan(&c.ClientID, &c.ClientName, &c.Subject, &c.BoundClientID, &c.Resource, &c.Scope, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (s *Service) ListConsents(ctx context.Context) ([]Consent, error) {
	rows, err := s.svc.Store.DB.QueryContext(ctx,
		`SELECT c.client_id, COALESCE(cl.name,''), c.subject, c.bound_client_id, c.resource, c.scope, c.created_at, c.updated_at
		 FROM oauth_consents c LEFT JOIN oauth_clients cl ON cl.id=c.client_id
		 ORDER BY c.updated_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Consent{}
	for rows.Next() {
		var c Consent
		if err := rows.Scan(&c.ClientID, &c.ClientName, &c.Subject, &c.BoundClientID, &c.Resource, &c.Scope, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) DeleteConsent(ctx context.Context, clientID, subject, resource string) error {
	res, err := s.svc.Store.DB.ExecContext(ctx,
		`DELETE FROM oauth_consents WHERE client_id=? AND subject=? AND resource=?`, clientID, subject, resource)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// VerifyAdmin validates the gateway administrator credentials (password plus
// TOTP or a single-use recovery code when 2FA is enabled). It is used by the
// public authorization/consent page.
func (s *Service) VerifyAdmin(ctx context.Context, username, password, secondFactor string) (string, bool) {
	if blocked, _ := s.limiter.Blocked("oauth-consent", s.now()); blocked {
		return "", false
	}
	var storedUser, passHash, totpEnc string
	var totpEnabled int
	err := s.svc.Store.DB.QueryRowContext(ctx,
		`SELECT username, password_hash, totp_enabled, COALESCE(totp_secret_enc,'') FROM admin WHERE id=1`).
		Scan(&storedUser, &passHash, &totpEnabled, &totpEnc)
	if err != nil {
		s.limiter.Fail("oauth-consent", s.now())
		return "", false
	}
	// Evaluate both factors without short-circuiting so an unknown username
	// does not skip the relatively expensive password verification.
	userOK := strings.EqualFold(strings.TrimSpace(username), storedUser)
	passOK := auth.VerifyPassword(password, passHash)
	if !userOK || !passOK {
		s.limiter.Fail("oauth-consent", s.now())
		return "", false
	}
	if totpEnabled == 1 || s.requireMFA || s.svc.Cfg.Security.RequireMFA {
		if !s.verifySecondFactor(ctx, totpEnc, secondFactor) {
			s.limiter.Fail("oauth-consent", s.now())
			return "", false
		}
	}
	s.limiter.Reset("oauth-consent")
	return storedUser, true
}

func (s *Service) verifySecondFactor(ctx context.Context, secretEnc, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	if secret, err := s.svc.Store.Decrypt(secretEnc); err == nil && secret != "" && auth.VerifyTOTP(secret, code, s.now()) {
		return true
	}
	var raw string
	if err := s.svc.Store.DB.QueryRowContext(ctx, `SELECT COALESCE(recovery_codes_json,'') FROM admin WHERE id=1`).Scan(&raw); err != nil {
		return false
	}
	var hashes []string
	if err := json.Unmarshal([]byte(raw), &hashes); err != nil {
		return false
	}
	h := auth.HashToken(strings.ToUpper(code))
	found := -1
	for i, x := range hashes {
		if subtle.ConstantTimeCompare([]byte(x), []byte(h)) == 1 && found < 0 {
			found = i
		}
	}
	if found < 0 {
		return false
	}
	hashes = append(hashes[:found], hashes[found+1:]...)
	out, _ := json.Marshal(hashes)
	_, _ = s.svc.Store.DB.ExecContext(ctx, `UPDATE admin SET recovery_codes_json=? WHERE id=1`, string(out))
	return true
}

// CleanupExpired removes expired authorization codes and tokens. Rotated or
// revoked tokens are retained until their own expiry so refresh-token reuse
// detection keeps working. It is safe to call periodically.
func (s *Service) CleanupExpired(ctx context.Context) {
	now := s.now().Unix()
	db := s.svc.Store.DB
	_, _ = db.ExecContext(ctx, `DELETE FROM oauth_codes WHERE expires_at < ?`, now)
	_, _ = db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE expires_at < ?`, now)
}

// ---- helpers ----

// normalizeScope accepts only the single scope this gateway serves. Anything
// else is rejected so an external client can never be granted broader access.
func normalizeScope(in string) (string, error) {
	for _, p := range scopeSep.Split(strings.TrimSpace(in), -1) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if p != defaultScope {
			return "", errors.New("unsupported scope; only \"mcp\" is allowed")
		}
	}
	return defaultScope, nil
}

func scopeHasMCP(scope string) bool {
	for _, p := range scopeSep.Split(strings.TrimSpace(scope), -1) {
		if strings.TrimSpace(p) == defaultScope {
			return true
		}
	}
	return false
}

func (s *Service) normalizeResource(in string) (string, error) {
	in = strings.TrimSpace(in)
	if in == "" {
		return s.ResourceURI(), nil
	}
	if in == s.ResourceURI() || in == s.issuer || in == strings.TrimRight(s.issuer, "/") {
		return s.ResourceURI(), nil
	}
	return "", errors.New("resource must be the gateway MCP endpoint")
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
