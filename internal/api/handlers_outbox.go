package api

import (
	"net/http"

	"private-gateway/internal/core"
)

func (s *Server) handleListOutbox(w http.ResponseWriter, r *http.Request, _ session) {
	list, err := s.svc.ListOutbox(r.Context(), r.URL.Query().Get("status"), queryInt(r, "limit", 100, 1, 500))
	if err != nil {
		s.fail(w, r, "outbox.list", err)
		return
	}
	if list == nil {
		list = []core.OutboxItem{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"outbox": list})
}

func (s *Server) handleCancelOutbox(w http.ResponseWriter, r *http.Request, sess session) {
	it, err := s.svc.CancelOutboxItem(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "outbox.cancel", err)
		return
	}
	s.writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleRetryOutbox(w http.ResponseWriter, r *http.Request, sess session) {
	res, err := s.svc.RetryOutbox(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "outbox.retry", err)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSubmitOutbox(w http.ResponseWriter, r *http.Request, sess session) {
	var req core.OutgoingRequest
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.svc.SubmitOutgoing(r.Context(), s.adminIdentity(sess), req)
	if err != nil {
		s.fail(w, r, "outbox.submit", err)
		return
	}
	s.writeJSON(w, http.StatusAccepted, res)
}
