package api

import (
	"net/http"

	"private-gateway/internal/core"
)

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request, _ session) {
	limit := queryInt(r, "limit", 100, 1, 500)
	list, err := s.svc.ListApprovals(r.Context(), r.URL.Query().Get("status"), limit)
	if err != nil {
		s.fail(w, r, "approvals.list", err)
		return
	}
	if list == nil {
		list = []core.Approval{}
	}
	// AI reply drafts are a separate approval flow (ai_drafts). Expose them
	// alongside MCP client approvals so one page shows actionable history.
	drafts := s.svc.ListAIDrafts(r.Context(), "", limit)
	if drafts == nil {
		drafts = []core.AIDraft{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"approvals": list, "ai_drafts": drafts})
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request, sess session) {
	var req struct {
		Approve bool `json:"approve"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ap, err := s.svc.DecideApproval(r.Context(), s.adminIdentity(sess), r.PathValue("id"), req.Approve)
	if err != nil {
		s.fail(w, r, "approvals.decide", err)
		return
	}
	s.writeJSON(w, http.StatusOK, ap)
}

func (s *Server) handleRevokeApproval(w http.ResponseWriter, r *http.Request, sess session) {
	if err := s.svc.RevokeApproval(r.Context(), s.adminIdentity(sess), r.PathValue("id")); err != nil {
		s.fail(w, r, "approvals.revoke", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
