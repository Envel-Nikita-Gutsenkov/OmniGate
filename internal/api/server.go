// Package api exposes the password-protected web administration API and serves
// the embedded single-page interface.
package api

import (
	"io/fs"
	"net/http"
	"time"

	"private-gateway/internal/auth"
	"private-gateway/internal/config"
	"private-gateway/internal/core"
	"private-gateway/internal/modules"
	"private-gateway/internal/oauth"
	"private-gateway/web"
)

const Version = "1.0.0"

// Server wires the administration HTTP API to the core service.
type Server struct {
	svc     *core.Service
	cfg     config.Config
	limiter *auth.LoginLimiter
	mux     *http.ServeMux
	assets  http.Handler
	now     func() time.Time
	mods    *modules.Manager
	oauth   *oauth.Service
}

// SetModules wires the optional module manager for the admin API. It must be
// called before the server starts serving requests.
func (s *Server) SetModules(m *modules.Manager) { s.mods = m }

// SetOAuth wires the shared OAuth service for the admin API.
func (s *Server) SetOAuth(o *oauth.Service) { s.oauth = o }

// New constructs the API server and registers all routes.
func New(svc *core.Service, cfg config.Config) *Server {
	s := &Server{
		svc:     svc,
		cfg:     cfg,
		limiter: auth.NewLoginLimiter(cfg.Security.MaxLoginAttempts, 5*time.Minute),
		mux:     http.NewServeMux(),
		now:     time.Now,
	}
	sub, err := fs.Sub(web.FS, "static")
	if err != nil {
		panic(err)
	}
	s.assets = http.FileServer(http.FS(sub))
	s.routes()
	return s
}
