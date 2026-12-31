package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"private-gateway/internal/core"
)

func (s *Server) handleVKStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.VKStats(r.Context()))
}

func (s *Server) handleSaveVK(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID   string `json:"account_id"`
		Name        string `json:"name"`
		GroupID     string `json:"group_id"`
		AccessToken string `json:"access_token"`
		APIVersion  string `json:"api_version"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	acc, err := s.svc.SaveVKConfig(r.Context(), core.VKConfigInput{
		AccountID: req.AccountID, Name: req.Name, GroupID: req.GroupID,
		AccessToken: req.AccessToken, APIVersion: req.APIVersion,
	})
	if err != nil {
		s.fail(w, r, "vk.config.save", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.vk_config", "ok", "account="+acc.ID)
	s.writeJSON(w, http.StatusOK, map[string]any{"account": acc, "stats": s.svc.VKStats(r.Context())})
}

// handleVKCallback answers the VK Callback API confirmation request. The
// route is intentionally unauthenticated because VK calls it directly; it
// only returns the configured confirmation string for the configured
// community and ignores other events (messages arrive over Bots Long Poll).
func (s *Server) handleVKCallback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type    string `json:"type"`
		GroupID int64  `json:"group_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	group := ""
	if req.GroupID != 0 {
		group = strings.TrimSpace(strconv.FormatInt(req.GroupID, 10))
	}
	reply, ok := s.svc.VKCallbackReply(req.Type, group)
	if !ok {
		s.writeError(w, http.StatusNotFound, "unknown callback")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(reply))
}
