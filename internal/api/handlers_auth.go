package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"private-gateway/internal/auth"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	err := s.svc.Store.DB.PingContext(r.Context())
	status := "ok"
	if err != nil {
		status = "degraded"
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"status": status, "version": Version, "time": s.now().Unix()})
}

type setupReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	sess, authed := s.currentSession(r)
	out := map[string]any{
		"initialized":   s.hasAdmin(r.Context()),
		"authenticated": authed,
		"require_mfa":   s.cfg.Security.RequireMFA,
		"version":       Version,
	}
	if authed {
		out["username"] = sess.Username
		out["csrf"] = sess.CSRF
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	if s.hasAdmin(r.Context()) {
		s.writeError(w, http.StatusConflict, "administrator already configured")
		return
	}
	var req setupReq
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 3 || len(req.Username) > 64 {
		s.writeError(w, http.StatusBadRequest, "username must be 3-64 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.svc.Store.DB.ExecContext(r.Context(),
		`INSERT INTO admin(id, username, password_hash, created_at) VALUES(1, ?, ?, ?)`,
		req.Username, hash, s.now().Unix()); err != nil {
		s.writeError(w, http.StatusConflict, "administrator already configured")
		return
	}
	sess, err := s.createSession(r.Context(), w, req.Username)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "session creation failed")
		return
	}
	s.auditAdmin(r.Context(), "admin.setup", "ok", "initialized")
	s.writeJSON(w, http.StatusOK, map[string]any{"username": sess.Username, "csrf": sess.CSRF})
}

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	TOTP     string `json:"totp,omitempty"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	key := s.remoteIP(r)
	if blocked, wait := s.limiter.Blocked(key, s.now()); blocked {
		s.writeError(w, http.StatusTooManyRequests, fmt.Sprintf("too many attempts, retry in %s", wait.Round(time.Second)))
		return
	}
	var req loginReq
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var username, hash string
	var totpEnabled int
	var totpEnc string
	err := s.svc.Store.DB.QueryRowContext(r.Context(),
		`SELECT username, password_hash, totp_enabled, totp_secret_enc FROM admin WHERE id=1`).
		Scan(&username, &hash, &totpEnabled, &totpEnc)
	if err != nil {
		// Constant-time-ish dummy work avoids trivial user enumeration only when no admin exists.
		s.limiter.Fail(key, s.now())
		s.writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !auth.VerifyPassword(req.Password, hash) || !strings.EqualFold(strings.TrimSpace(req.Username), username) {
		s.limiter.Fail(key, s.now())
		s.auditAdmin(r.Context(), "admin.login", "denied", "credentials rejected")
		s.writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if totpEnabled == 1 || s.cfg.Security.RequireMFA {
		if totpEnc == "" || !s.verifySecondFactor(r, totpEnc, req.TOTP) {
			s.limiter.Fail(key, s.now())
			s.writeError(w, http.StatusUnauthorized, "valid totp code required")
			return
		}
	}
	s.limiter.Reset(key)
	sess, err := s.createSession(r.Context(), w, username)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "session creation failed")
		return
	}
	s.auditAdmin(r.Context(), "admin.login", "ok", "")
	s.writeJSON(w, http.StatusOK, map[string]any{"username": sess.Username, "csrf": sess.CSRF})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if sess, ok := s.currentSession(r); ok {
		s.revokeSession(r.Context(), sess.ID)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, MaxAge: -1, SameSite: http.SameSiteStrictMode})
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.currentSession(r)
	if !ok {
		s.writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"username": sess.Username, "csrf": sess.CSRF, "is_admin": true})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	messengers := make([]string, 0, 4)
	for _, m := range s.svc.Registry.Messengers() {
		if m != "mock" {
			messengers = append(messengers, m)
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"version":                 Version,
		"messengers":              messengers,
		"permissions":             policies.SortPermissions(),
		"access_levels":           core.ChatAccessLevels(),
		"profiles":                policies.Profiles(),
		"cache_mode":              s.cfg.Synchronization.Mode,
		"outgoing_enabled":        s.cfg.Security.OutgoingMessages,
		"session_timeout_minutes": s.cfg.Security.SessionTimeoutMinutes,
		"require_mfa":             s.cfg.Security.RequireMFA,
		"retention_days":          s.cfg.Storage.RetentionDays,
	})
}
