package api

import (
	"context"
	"net/http"
	"time"

	"private-gateway/internal/audit"
	"private-gateway/internal/auth"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
)

const cookieName = "pgw_session"

type session struct {
	ID       string
	Username string
	CSRF     string
	Expires  int64
}

func (s *Server) hasAdmin(ctx context.Context) bool {
	var n int
	_ = s.svc.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin`).Scan(&n)
	return n > 0
}

func (s *Server) createSession(ctx context.Context, w http.ResponseWriter, username string) (session, error) {
	token := auth.RandomToken(32)
	csrf := auth.RandomToken(24)
	now := time.Now()
	exp := now.Add(s.cfg.SessionTimeout()).Unix()
	_, err := s.svc.Store.DB.ExecContext(ctx,
		`INSERT INTO sessions(id, kind, csrf, username, expires_at, created_at) VALUES(?,?,?,?,?,?)`,
		auth.HashToken(token), "web", csrf, username, exp, now.Unix())
	if err != nil {
		return session{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: s.cfg.Server.TLSCertFile != "" && s.cfg.Server.PublicTLSHost != "", MaxAge: s.cfg.Security.SessionTimeoutMinutes * 60,
	})
	return session{ID: auth.HashToken(token), Username: username, CSRF: csrf, Expires: exp}, nil
}

func (s *Server) currentSession(r *http.Request) (session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return session{}, false
	}
	id := auth.HashToken(c.Value)
	var sess session
	var revoked int
	now := time.Now().Unix()
	err = s.svc.Store.DB.QueryRowContext(r.Context(),
		`SELECT id, username, csrf, expires_at, revoked FROM sessions WHERE id=?`, id).
		Scan(&sess.ID, &sess.Username, &sess.CSRF, &sess.Expires, &revoked)
	if err != nil || revoked != 0 || sess.Expires < now {
		return session{}, false
	}
	return sess, true
}

func (s *Server) revokeSession(ctx context.Context, id string) {
	_, _ = s.svc.Store.DB.ExecContext(ctx, `UPDATE sessions SET revoked=1 WHERE id=?`, id)
}

func (s *Server) cleanupSessions(ctx context.Context) {
	_, _ = s.svc.Store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ? OR revoked=1`, time.Now().Unix()-3600)
}

func (s *Server) adminIdentity(sess session) core.Identity {
	return core.Identity{ID: "admin", Name: sess.Username, IsAdmin: true, Policy: policies.AdminPolicy()}
}

func (s *Server) auditAdmin(ctx context.Context, op, result, detail string) {
	s.svc.Audit.Record(ctx, audit.Event{
		ClientID: "admin", Operation: op, PolicyDecision: "admin", Result: result,
		Records: 1, Detail: detail, Timestamp: time.Now().Unix(),
	})
}
