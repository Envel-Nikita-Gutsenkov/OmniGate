package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/audit"
	"private-gateway/internal/core"
)

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	f := audit.Filter{
		Limit:     queryInt(r, "limit", 100, 1, 500),
		ClientID:  q.Get("client_id"),
		AccountID: q.Get("account_id"),
		Operation: q.Get("operation"),
		Result:    q.Get("result"),
		Decision:  q.Get("decision"),
		Query:     q.Get("q"),
	}
	if b := q.Get("before_id"); b != "" {
		if n, err := strconv.ParseInt(b, 10, 64); err == nil {
			f.BeforeID = n
		}
	}
	events, err := s.svc.Audit.List(r.Context(), f)
	if err != nil {
		s.fail(w, r, "audit.list", err)
		return
	}
	if events == nil {
		events = []audit.Event{}
	}
	total, _ := s.svc.Audit.Count(r.Context(), f)
	s.writeJSON(w, http.StatusOK, map[string]any{"events": events, "total": total})
}

func (s *Server) handleAuditStats(w http.ResponseWriter, r *http.Request, _ session) {
	total, failed, err := s.svc.Audit.Counts(r.Context())
	if err != nil {
		s.fail(w, r, "audit.stats", err)
		return
	}
	byOp, _ := s.svc.Audit.Stats(r.Context(), time.Now().Add(-24*time.Hour).Unix())
	s.writeJSON(w, http.StatusOK, map[string]any{"total": total, "failed": failed, "last_24h": byOp})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.Stats(r.Context()))
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request, _ session) {
	var ids []string
	if raw := r.URL.Query().Get("ids"); raw != "" {
		ids = strings.Split(raw, ",")
	}
	list, err := s.svc.DiagnosticsAccounts(r.Context(), ids)
	if err != nil {
		s.fail(w, r, "diagnostics", err)
		return
	}
	if list == nil {
		list = []core.AccountDiagnostics{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"accounts": list})
}
