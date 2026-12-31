package api

import (
	"net/http"

	"private-gateway/internal/core"
)

func (s *Server) handleListExports(w http.ResponseWriter, r *http.Request, _ session) {
	list, err := s.svc.ListExports(r.Context(), "", queryInt(r, "limit", 100, 1, 500))
	if err != nil {
		s.fail(w, r, "exports.list", err)
		return
	}
	if list == nil {
		list = []core.Export{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"exports": list})
}

func (s *Server) handleCreateExport(w http.ResponseWriter, r *http.Request, sess session) {
	var req core.ExportRequest
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	exp, err := s.svc.CreateExport(r.Context(), s.adminIdentity(sess), req)
	if err != nil {
		s.fail(w, r, "exports.create", err)
		return
	}
	s.writeJSON(w, http.StatusAccepted, exp)
}

func (s *Server) handleGetExport(w http.ResponseWriter, r *http.Request, _ session) {
	exp, err := s.svc.GetExport(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "exports.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, exp)
}

func (s *Server) handleDeleteExport(w http.ResponseWriter, r *http.Request, sess session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteExport(r.Context(), s.adminIdentity(sess), id); err != nil {
		s.fail(w, r, "exports.delete", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleCancelExport(w http.ResponseWriter, r *http.Request, sess session) {
	exp, err := s.svc.CancelExport(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "exports.cancel", err)
		return
	}
	s.writeJSON(w, http.StatusOK, exp)
}

func (s *Server) handleDownloadExport(w http.ResponseWriter, r *http.Request, sess session) {
	path, exp, err := s.svc.ExportFilePath(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "exports.download", err)
		return
	}
	name := sanitizeDownloadName(exp.FileName)
	if name == "" {
		name = sanitizeDownloadName(exp.ID + "." + exp.Format)
	}
	if name == "" {
		name = "export"
	}
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+"\"")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}
