package publicapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"private-gateway/internal/oauth"
)

const maxOAuthBody = 64 << 10

// handleRegister implements OAuth 2.0 Dynamic Client Registration (RFC 7591)
// when dynamic registration is enabled in the configuration.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil || !s.oauth.AllowDynamic() {
		writePublicError(w, http.StatusNotFound, "dynamic client registration is disabled")
		return
	}
	if !s.registerLimit.Allow(s.remoteHost(r)) || !s.registerGlobal.Allow("global") {
		w.Header().Set("Retry-After", "60")
		writeOAuthError(w, oauthError("slow_down", "too many registration attempts"), http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	body, err := readAllLimited(r.Body, maxOAuthBody)
	if err != nil {
		writeOAuthError(w, oauthError("invalid_client_metadata", "request body is too large"), http.StatusRequestEntityTooLarge)
		return
	}
	var req struct {
		Name              string   `json:"client_name"`
		RedirectURIs      []string `json:"redirect_uris"`
		TokenEndpointAuth string   `json:"token_endpoint_auth_method"`
		GrantTypes        []string `json:"grant_types"`
		ResponseTypes     []string `json:"response_types"`
		Scope             string   `json:"scope"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeOAuthError(w, oauthError("invalid_client_metadata", "invalid JSON body"), http.StatusBadRequest)
		return
	}
	public := true
	switch req.TokenEndpointAuth {
	case "", "none":
		public = true
	case "client_secret_basic", "client_secret_post":
		public = false
	default:
		writeOAuthError(w, oauthError("invalid_client_metadata", "unsupported token_endpoint_auth_method"), http.StatusBadRequest)
		return
	}
	cl, secret, err := s.oauth.CreateClient(r.Context(), oauth.ClientInput{
		Name: req.Name, RedirectURIs: req.RedirectURIs, Public: public,
	}, "dynamic")
	if err != nil {
		writeOAuthError(w, oauthError("invalid_client_metadata", err.Error()), http.StatusBadRequest)
		return
	}
	authMethod := "none"
	if !public {
		authMethod = "client_secret_basic"
	}
	resp := map[string]any{
		"client_id":                  cl.ID,
		"client_name":                cl.Name,
		"redirect_uris":              cl.RedirectURIs,
		"token_endpoint_auth_method": authMethod,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"client_id_issued_at":        cl.CreatedAt,
	}
	if secret != "" {
		resp["client_secret"] = secret
		resp["client_secret_expires_at"] = 0
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if s.oauth == nil {
		writePublicError(w, http.StatusNotFound, "oauth is not enabled")
		return
	}
	if !s.tokenLimit.Allow(s.remoteHost(r)) {
		w.Header().Set("Retry-After", "5")
		writeOAuthError(w, oauthError("slow_down", "too many requests"), http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, oauthError("invalid_request", "invalid form body"), http.StatusBadRequest)
		return
	}
	clientID, secret := clientCredentials(r)
	if clientID == "" {
		writeOAuthError(w, oauthError("invalid_client", "client authentication is required"), http.StatusUnauthorized)
		return
	}
	var resp *oauth.TokenResponse
	var oerr *oauth.Error
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		resp, oerr = s.oauth.ExchangeCode(r.Context(), clientID, secret,
			r.PostForm.Get("code"), r.PostForm.Get("redirect_uri"), r.PostForm.Get("code_verifier"))
	case "refresh_token":
		resp, oerr = s.oauth.Refresh(r.Context(), clientID, secret, r.PostForm.Get("refresh_token"))
	default:
		oerr = oauthError("unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
	}
	if oerr != nil {
		writeOAuthError(w, oerr, statusOf(oerr))
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if s.oauth == nil {
		writePublicError(w, http.StatusNotFound, "oauth is not enabled")
		return
	}
	if !s.tokenLimit.Allow(s.remoteHost(r)) {
		w.Header().Set("Retry-After", "5")
		writeOAuthError(w, oauthError("slow_down", "too many requests"), http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxOAuthBody)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, oauthError("invalid_request", "invalid form body"), http.StatusBadRequest)
		return
	}
	clientID, secret := clientCredentials(r)
	if clientID == "" {
		writeOAuthError(w, oauthError("invalid_client", "client authentication is required"), http.StatusUnauthorized)
		return
	}
	if oerr := s.oauth.Revoke(r.Context(), clientID, secret, r.PostForm.Get("token")); oerr != nil {
		writeOAuthError(w, oerr, statusOf(oerr))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func clientCredentials(r *http.Request) (string, string) {
	if id, secret, ok := r.BasicAuth(); ok && id != "" {
		return id, secret
	}
	return strings.TrimSpace(r.PostForm.Get("client_id")), r.PostForm.Get("client_secret")
}

func oauthError(code, desc string) *oauth.Error {
	return &oauth.Error{Code: code, Description: desc, Status: http.StatusBadRequest}
}

func statusOf(e *oauth.Error) int {
	if e == nil {
		return http.StatusBadRequest
	}
	if e.Status != 0 {
		return e.Status
	}
	return http.StatusBadRequest
}

func writeOAuthError(w http.ResponseWriter, e *oauth.Error, status int) {
	if status == 0 {
		status = http.StatusBadRequest
	}
	body := map[string]any{"error": e.Code}
	if e.Description != "" {
		body["error_description"] = e.Description
	}
	writeJSON(w, status, body)
}
