package oauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/auth"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/oauth"
	"private-gateway/internal/policies"
	"private-gateway/internal/storage"
)

func newEnv(t *testing.T) (*core.Service, *oauth.Service, string) {
	t.Helper()
	cfg := config.Default()
	cfg.Storage.DataDir = t.TempDir()
	cfg.Storage.Encrypted = true
	cfg.Public.Enabled = true
	cfg.Public.URL = "https://mcp.example.test"
	cfg.OAuth.Enabled = true
	store, err := storage.Open(cfg.Storage.DataDir, cfg.Storage.Encrypted, "")
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := core.New(cfg, store, adapters.NewRegistry())
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	admin := core.Identity{ID: "admin", Name: "admin", IsAdmin: true, Policy: policies.AdminPolicy()}
	cl, _, err := svc.CreateClient(context.Background(), admin, core.ClientInput{
		Name: "Test MCP", Policy: &policies.Policy{Version: 1, Enabled: true},
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return svc, oauth.New(svc, cfg.OAuth, "https://mcp.example.test"), cl.ID
}

func pkcePair(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

const verifier = "abcdefghijklmnopqrstuvwxyz0123456789-._~ABCDE"

func TestRedirectURIValidation(t *testing.T) {
	_, osvc, _ := newEnv(t)
	bad := [][]string{
		{},
		{"http://example.com/cb"},
		{"https://user:pass@example.com/cb"},
		{"https://example.com/cb#frag"},
		{"https://example.com/*"},
		{"javascript:alert(1)"},
	}
	for _, uris := range bad {
		if _, _, err := osvc.CreateClient(context.Background(), oauth.ClientInput{Name: "x", RedirectURIs: uris, Public: true}, "manual"); err == nil {
			t.Fatalf("expected invalid redirect_uris %v", uris)
		}
	}
	if _, _, err := osvc.CreateClient(context.Background(), oauth.ClientInput{
		Name: "ok", RedirectURIs: []string{"https://chatgpt.com/connector_platform_oauth_redirect", "http://localhost:8080/cb"}, Public: true,
	}, "manual"); err != nil {
		t.Fatalf("valid redirect rejected: %v", err)
	}
}

func TestAuthorizationCodePKCEFlow(t *testing.T) {
	ctx := context.Background()
	_, osvc, mcpClientID := newEnv(t)
	cl, secret, err := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/cb"}, Public: false,
	}, "manual")
	if err != nil || secret == "" {
		t.Fatalf("create client: %v", err)
	}
	if _, ok := osvc.VerifyClientSecret(ctx, cl.ID, secret); !ok {
		t.Fatal("secret verification failed")
	}
	if _, ok := osvc.VerifyClientSecret(ctx, cl.ID, "wrong"); ok {
		t.Fatal("wrong secret accepted")
	}
	code, oerr := osvc.CreateAuthorizationCode(ctx, oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "https://chatgpt.com/cb", Scope: "mcp",
		CodeChallenge: pkcePair(verifier), CodeChallengeMethod: "S256",
		BoundClientID: mcpClientID, Username: "admin",
	})
	if oerr != nil {
		t.Fatalf("create code: %v", oerr)
	}
	// Wrong verifier must fail.
	if _, oerr := osvc.ExchangeCode(ctx, cl.ID, secret, code, "https://chatgpt.com/cb", "wrong-verifier-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"); oerr == nil || oerr.Code != "invalid_grant" {
		t.Fatalf("expected invalid_grant for wrong verifier, got %v", oerr)
	}
	// Mismatched redirect must fail.
	if _, oerr := osvc.ExchangeCode(ctx, cl.ID, secret, code, "https://chatgpt.com/other", verifier); oerr == nil {
		t.Fatal("expected redirect mismatch failure")
	}
	resp, oerr := osvc.ExchangeCode(ctx, cl.ID, secret, code, "https://chatgpt.com/cb", verifier)
	if oerr != nil {
		t.Fatalf("exchange: %v", oerr)
	}
	if !strings.HasPrefix(resp.AccessToken, "pgo_at_") || !strings.HasPrefix(resp.RefreshToken, "pgo_rt_") {
		t.Fatalf("unexpected grant prefixes")
	}
	// Replaying the code must fail.
	if _, oerr := osvc.ExchangeCode(ctx, cl.ID, secret, code, "https://chatgpt.com/cb", verifier); oerr == nil {
		t.Fatal("code replay accepted")
	}
	// Access token resolves to the bound identity.
	id, err := osvc.AuthenticateToken(ctx, resp.AccessToken, osvc.ResourceURI())
	if err != nil || id.ID != mcpClientID {
		t.Fatalf("authenticate: %v id=%s", err, id.ID)
	}
	if _, err := osvc.AuthenticateToken(ctx, resp.AccessToken, "https://other.example/mcp"); err == nil {
		t.Fatal("audience mismatch accepted")
	}
	// Wrong prefixed token is rejected.
	if _, err := osvc.AuthenticateToken(ctx, "pgw_something", osvc.ResourceURI()); err == nil {
		t.Fatal("non-oauth token accepted by oauth service")
	}
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	ctx := context.Background()
	_, osvc, mcpClientID := newEnv(t)
	cl, _, _ := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "CLI", RedirectURIs: []string{"http://localhost:9000/cb"}, Public: true,
	}, "manual")
	code, oerr := osvc.CreateAuthorizationCode(ctx, oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "http://localhost:9000/cb",
		CodeChallenge: pkcePair(verifier), CodeChallengeMethod: "S256", BoundClientID: mcpClientID,
	})
	if oerr != nil {
		t.Fatalf("code: %v", oerr)
	}
	first, oerr := osvc.ExchangeCode(ctx, cl.ID, "", code, "http://localhost:9000/cb", verifier)
	if oerr != nil {
		t.Fatalf("exchange: %v", oerr)
	}
	second, oerr := osvc.Refresh(ctx, cl.ID, "", first.RefreshToken)
	if oerr != nil {
		t.Fatalf("refresh: %v", oerr)
	}
	if second.RefreshToken == first.RefreshToken {
		t.Fatal("refresh grant was not rotated")
	}
	// Reusing the rotated grant must revoke the whole family, including the
	// newest access grant.
	if _, oerr := osvc.Refresh(ctx, cl.ID, "", first.RefreshToken); oerr == nil {
		t.Fatal("reuse of rotated grant accepted")
	}
	if _, err := osvc.AuthenticateToken(ctx, second.AccessToken, osvc.ResourceURI()); err == nil {
		t.Fatal("family was not revoked after reuse detection")
	}
}

func TestRevokeAndDisableClient(t *testing.T) {
	ctx := context.Background()
	_, osvc, mcpClientID := newEnv(t)
	cl, secret, _ := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "App", RedirectURIs: []string{"https://app.example/cb"}, Public: false,
	}, "manual")
	code, _ := osvc.CreateAuthorizationCode(ctx, oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "https://app.example/cb",
		CodeChallenge: pkcePair(verifier), CodeChallengeMethod: "S256", BoundClientID: mcpClientID,
	})
	resp, oerr := osvc.ExchangeCode(ctx, cl.ID, secret, code, "https://app.example/cb", verifier)
	if oerr != nil {
		t.Fatalf("exchange: %v", oerr)
	}
	if oerr := osvc.Revoke(ctx, cl.ID, secret, resp.RefreshToken); oerr != nil {
		t.Fatalf("revoke: %v", oerr)
	}
	if _, err := osvc.AuthenticateToken(ctx, resp.AccessToken, osvc.ResourceURI()); err == nil {
		t.Fatal("access grant survived refresh revocation")
	}
	// Unknown grant is a no-op.
	if oerr := osvc.Revoke(ctx, cl.ID, secret, "unknown"); oerr != nil {
		t.Fatalf("unknown revoke should succeed: %v", oerr)
	}
	// Disabling the client revokes its tokens and blocks refreshes.
	code2, _ := osvc.CreateAuthorizationCode(ctx, oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "https://app.example/cb",
		CodeChallenge: pkcePair(verifier), CodeChallengeMethod: "S256", BoundClientID: mcpClientID,
	})
	resp2, _ := osvc.ExchangeCode(ctx, cl.ID, secret, code2, "https://app.example/cb", verifier)
	if resp2 == nil {
		t.Fatal("second exchange failed")
	}
	if err := osvc.SetClientDisabled(ctx, cl.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := osvc.AuthenticateToken(ctx, resp2.AccessToken, osvc.ResourceURI()); err == nil {
		t.Fatal("disabled client token still accepted")
	}
	if _, oerr := osvc.Refresh(ctx, cl.ID, secret, resp2.RefreshToken); oerr == nil || oerr.Code != "invalid_client" {
		t.Fatalf("disabled client refresh should be invalid_client, got %v", oerr)
	}
}

func TestVerifyAdminAndConsents(t *testing.T) {
	ctx := context.Background()
	svc, osvc, _ := newEnv(t)
	hash, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	secretEnc, _ := svc.Store.Encrypt(auth.GenerateTOTPSecret())
	if _, err := svc.Store.DB.Exec(`INSERT INTO admin(id, username, password_hash, totp_secret_enc, totp_enabled, created_at) VALUES(1,'admin',?,?,1,1)`,
		hash, secretEnc); err != nil {
		t.Fatal(err)
	}
	if _, ok := osvc.VerifyAdmin(ctx, "admin", "wrong password", ""); ok {
		t.Fatal("wrong password accepted")
	}
	now := time.Now()
	osvc.SetClock(func() time.Time { return now })
	secret, _ := svc.Store.Decrypt(secretEnc)
	code := auth.TOTPCode(secret, uint64(now.Unix()/30))
	if user, ok := osvc.VerifyAdmin(ctx, "admin", "correct horse battery", code); !ok || user != "admin" {
		t.Fatal("valid admin + totp rejected")
	}

	c := oauth.Consent{ClientID: "c1", Subject: "admin", BoundClientID: "b1", Resource: "https://x/mcp", Scope: "mcp"}
	if err := osvc.SaveConsent(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := osvc.GetConsent(ctx, "c1", "admin", "https://x/mcp")
	if err != nil || got == nil || got.BoundClientID != "b1" {
		t.Fatalf("consent round-trip: %v %+v", err, got)
	}
	if err := osvc.DeleteConsent(ctx, "c1", "admin", "https://x/mcp"); err != nil {
		t.Fatal(err)
	}
}

func TestScopeRestrictionsTokenAndCleanup(t *testing.T) {
	ctx := context.Background()
	svc, osvc, mcpClientID := newEnv(t)
	cl, _, err := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/cb"}, Public: true,
	}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	base := oauth.CodeInput{
		ClientID: cl.ID, RedirectURI: "https://chatgpt.com/cb",
		CodeChallenge: pkcePair(verifier), CodeChallengeMethod: "S256", BoundClientID: mcpClientID,
	}
	for _, bad := range []string{"admin", "mcp admin", "openid", "mcp,admin"} {
		in := base
		in.Scope = bad
		if _, oerr := osvc.CreateAuthorizationCode(ctx, in); oerr == nil || oerr.Code != "invalid_scope" {
			t.Fatalf("scope %q: got %v, want invalid_scope", bad, oerr)
		}
	}
	in := base
	in.Scope = "mcp"
	if _, oerr := osvc.CreateAuthorizationCode(ctx, in); oerr != nil {
		t.Fatalf("scope mcp rejected: %v", oerr)
	}
	in.Scope = ""
	code, oerr := osvc.CreateAuthorizationCode(ctx, in)
	if oerr != nil {
		t.Fatalf("empty scope rejected: %v", oerr)
	}
	resp, oerr := osvc.ExchangeCode(ctx, cl.ID, "", code, "https://chatgpt.com/cb", verifier)
	if oerr != nil || resp.Scope != "mcp" {
		t.Fatalf("exchange: %v scope=%q", oerr, resp.Scope)
	}

	// An access token whose stored scope lacks "mcp" must be rejected even if
	// it is otherwise valid.
	now := time.Now().Unix()
	raw := "pgo_at_no_scope_test_token"
	if _, err := svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_tokens(id,kind,token_hash,family_id,client_id,bound_client_id,scope,resource,expires_at,revoked,created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,0,?)`,
		"tok_nomcp", "access", auth.HashToken(raw), "fam-nomcp", cl.ID, mcpClientID, "", osvc.ResourceURI(), now+3600, now); err != nil {
		t.Fatal(err)
	}
	if _, err := osvc.AuthenticateToken(ctx, raw, osvc.ResourceURI()); err == nil {
		t.Fatal("token without mcp scope accepted")
	}

	// CleanupExpired removes expired codes and grants.
	if _, err := svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_codes(code_hash,client_id,redirect_uri,scope,resource,code_challenge,code_challenge_method,bound_client_id,username,expires_at,used,created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,0,?)`,
		"expired-code-hash", cl.ID, "https://chatgpt.com/cb", "mcp", osvc.ResourceURI(), pkcePair(verifier), "S256", mcpClientID, "admin", now-10, now-100); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store.DB.ExecContext(ctx,
		`INSERT INTO oauth_tokens(id,kind,token_hash,family_id,client_id,bound_client_id,scope,resource,expires_at,revoked,created_at)
		 VALUES(?,?,?,?,?,?,?,?,?,0,?)`,
		"tok_expired", "access", "expired-token-hash", "fam-exp", cl.ID, mcpClientID, "mcp", osvc.ResourceURI(), now-10, now-100); err != nil {
		t.Fatal(err)
	}
	osvc.CleanupExpired(ctx)
	var n int
	if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_codes WHERE code_hash='expired-code-hash'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("expired code not cleaned: n=%d err=%v", n, err)
	}
	if err := svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_tokens WHERE id='tok_expired'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("expired token not cleaned: n=%d err=%v", n, err)
	}
}

func TestDynamicClientCap(t *testing.T) {
	ctx := context.Background()
	_, osvc, _ := newEnv(t)
	for i := 0; i < 100; i++ {
		if _, _, err := osvc.CreateClient(ctx, oauth.ClientInput{
			Name: fmt.Sprintf("dyn-%d", i), RedirectURIs: []string{"https://example.com/cb"}, Public: true,
		}, "dynamic"); err != nil {
			t.Fatalf("dynamic client %d: %v", i, err)
		}
	}
	if _, _, err := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "too-many", RedirectURIs: []string{"https://example.com/cb"}, Public: true,
	}, "dynamic"); err == nil {
		t.Fatal("dynamic client cap not enforced")
	}
	if _, _, err := osvc.CreateClient(ctx, oauth.ClientInput{
		Name: "manual", RedirectURIs: []string{"https://example.com/cb"}, Public: true,
	}, "manual"); err != nil {
		t.Fatalf("manual client blocked by dynamic cap: %v", err)
	}
}
