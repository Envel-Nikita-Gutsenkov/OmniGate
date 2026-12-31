package api

import (
	"net/http"
	"strconv"
	"strings"

	"private-gateway/internal/core"
)

func (s *Server) handleListStorageVaults(w http.ResponseWriter, r *http.Request, sess session) {
	vaults, err := s.svc.ListStorageVaults(r.Context(), s.adminIdentity(sess))
	if err != nil {
		s.fail(w, r, "storage.list", err)
		return
	}
	if vaults == nil {
		vaults = []core.StorageVault{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"vaults": vaults})
}

func (s *Server) handleCreateStorageVault(w http.ResponseWriter, r *http.Request, sess session) {
	var in core.StorageVaultInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	v, err := s.svc.CreateStorageVault(r.Context(), s.adminIdentity(sess), in)
	if err != nil {
		s.fail(w, r, "storage.create", err)
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]any{"vault": v})
}

func (s *Server) handleGetStorageVault(w http.ResponseWriter, r *http.Request, sess session) {
	v, err := s.svc.GetStorageVault(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "storage.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"vault": v})
}

func (s *Server) handleUpdateStorageVault(w http.ResponseWriter, r *http.Request, sess session) {
	var in core.StorageVaultInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	v, err := s.svc.UpdateStorageVault(r.Context(), s.adminIdentity(sess), r.PathValue("id"), in)
	if err != nil {
		s.fail(w, r, "storage.update", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"vault": v})
}

func (s *Server) handleDeleteStorageVault(w http.ResponseWriter, r *http.Request, sess session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteStorageVault(r.Context(), s.adminIdentity(sess), id); err != nil {
		s.fail(w, r, "storage.delete", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleStorageVaultLogs(w http.ResponseWriter, r *http.Request, sess session) {
	days := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			s.writeError(w, http.StatusBadRequest, "invalid days")
			return
		}
		days = n
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			s.writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = n
	}
	logs, effective, retention, err := s.svc.StorageVaultLogs(r.Context(), s.adminIdentity(sess), r.PathValue("id"), days, limit)
	if err != nil {
		s.fail(w, r, "storage.logs", err)
		return
	}
	if logs == nil {
		logs = []core.StorageVaultLog{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"logs": logs, "days": effective, "retention_days": retention,
	})
}
