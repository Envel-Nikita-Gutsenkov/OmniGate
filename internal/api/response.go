package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"private-gateway/internal/core"
)

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeError(w http.ResponseWriter, status int, msg string) {
	s.writeJSON(w, status, map[string]any{"error": msg, "status": status})
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.Security.MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	return dec.Decode(v)
}

func statusForError(err error) int {
	switch {
	case err == nil:
		return http.StatusOK
	case err == core.ErrNotFound || strings.Contains(err.Error(), "not found"):
		return http.StatusNotFound
	case strings.Contains(err.Error(), "unsupported"):
		return http.StatusNotImplemented
	case strings.Contains(err.Error(), "already") || strings.Contains(err.Error(), "cannot be"):
		return http.StatusConflict
	default:
		var pe *core.PolicyError
		if asPolicyError(err, &pe) {
			return http.StatusForbidden
		}
		if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "required") ||
			strings.Contains(err.Error(), "must") || strings.Contains(err.Error(), "too ") ||
			strings.Contains(err.Error(), "exceeds") || strings.Contains(err.Error(), "unsupported format") {
			return http.StatusBadRequest
		}
		return http.StatusBadRequest
	}
}

func asPolicyError(err error, target **core.PolicyError) bool {
	for err != nil {
		if pe, ok := err.(*core.PolicyError); ok {
			*target = pe
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func (s *Server) logError(r *http.Request, op string, err error) {
	slog.Warn("admin api error", "op", op, "path", r.URL.Path, "error", err)
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, op string, err error) {
	s.logError(r, op, err)
	s.writeError(w, statusForError(err), err.Error())
}
