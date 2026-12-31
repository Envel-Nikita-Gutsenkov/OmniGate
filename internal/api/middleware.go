package api

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type authedHandler func(w http.ResponseWriter, r *http.Request, sess session)

// Handler wraps the mux with security headers, host protection, origin checks
// and cache policy.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if s.cfg.Server.TLSCertFile != "" {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if !s.sessionsAllowed(r) {
			s.writeError(w, http.StatusForbidden, "host not allowed")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !s.checkOrigin(r) {
				s.writeError(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		s.mux.ServeHTTP(w, r)
	})
}

// auth requires a valid session cookie and CSRF header on mutating methods.
func (s *Server) auth(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.currentSession(r)
		if !ok {
			s.writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !s.requireCSRF(r, sess) {
				s.writeError(w, http.StatusForbidden, "invalid csrf token")
				return
			}
		}
		next(w, r, sess)
	}
}

func (s *Server) remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) sessionsAllowed(r *http.Request) bool {
	if s.cfg.Server.PublicAdmin {
		return true
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	host = strings.Trim(host, "[]")
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if s.cfg.Server.PublicTLSHost != "" && strings.EqualFold(host, s.cfg.Server.PublicTLSHost) {
		return true
	}
	for _, o := range s.cfg.Server.AllowedOrigins {
		u, err := url.Parse(strings.TrimSpace(o))
		if err != nil || u.Host == "" {
			continue
		}
		// Compare exact hostnames; substring matching would accept lookalike
		// hosts such as "admin.example.evil.com" for origin "https://admin.example".
		if strings.EqualFold(u.Hostname(), host) {
			return true
		}
	}
	return false
}

// checkOrigin enforces same-origin on state-changing requests when an Origin
// header is present, and additionally allows configured origins.
func (s *Server) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if strings.EqualFold(origin, "http://"+r.Host) || strings.EqualFold(origin, "https://"+r.Host) {
		return true
	}
	for _, o := range s.cfg.Server.AllowedOrigins {
		if strings.TrimRight(o, "/") == origin {
			return true
		}
	}
	return false
}

func (s *Server) requireCSRF(r *http.Request, sess session) bool {
	got := r.Header.Get("X-CSRF-Token")
	return len(got) > 0 && subtle.ConstantTimeCompare([]byte(got), []byte(sess.CSRF)) == 1
}
