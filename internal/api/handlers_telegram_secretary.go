package api

import (
	"net/http"
	"strconv"

	"private-gateway/internal/core"
)

func (s *Server) handleTelegramSecretaryStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.TelegramSecretaryStats(r.Context()))
}

func (s *Server) handleSaveTelegramSecretary(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID        string `json:"account_id"`
		Name             string `json:"name"`
		Enabled          *bool  `json:"enabled"`
		BotToken         string `json:"bot_token"`
		AllowedUserIDs   string `json:"allowed_user_ids"`
		PollTimeoutSec   int    `json:"poll_timeout_seconds"`
		LogRetentionDays int    `json:"log_retention_days"`
		CacheLimitMB     int    `json:"cache_limit_mb"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	acc, err := s.svc.SaveTelegramSecretaryConfig(r.Context(), core.TelegramSecretaryConfigInput{
		AccountID:        req.AccountID,
		Name:             req.Name,
		Enabled:          enabled,
		BotToken:         req.BotToken,
		AllowedUserIDs:   req.AllowedUserIDs,
		PollTimeoutSec:   req.PollTimeoutSec,
		LogRetentionDays: req.LogRetentionDays,
		CacheLimitMB:     req.CacheLimitMB,
	})
	if err != nil {
		s.fail(w, r, "telegram_secretary.config.save", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.telegram_secretary_config", "ok", "account="+acc.ID)
	s.writeJSON(w, http.StatusOK, map[string]any{"account": acc, "stats": s.svc.TelegramSecretaryStats(r.Context())})
}

func (s *Server) handleTelegramSecretaryConnectionStatus(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		ConnectionID string `json:"connection_id"`
		Status       string `json:"status"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	n, err := s.svc.SetTelegramSecretaryConnectionStatus(r.Context(), req.ConnectionID, req.Status)
	if err != nil {
		s.fail(w, r, "telegram_secretary.connection.status", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.telegram_secretary_connection", req.Status, "connection="+req.ConnectionID)
	s.writeJSON(w, http.StatusOK, map[string]any{"updated": n, "stats": s.svc.TelegramSecretaryStats(r.Context())})
}

func (s *Server) handleTelegramSecretaryBulkStatus(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Status string `json:"status"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	n, err := s.svc.SetAllPendingTelegramSecretaryConnections(r.Context(), req.Status)
	if err != nil {
		s.fail(w, r, "telegram_secretary.connection.bulk", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.telegram_secretary_bulk", req.Status, "updated="+strconv.FormatInt(n, 10))
	s.writeJSON(w, http.StatusOK, map[string]any{"updated": n, "stats": s.svc.TelegramSecretaryStats(r.Context())})
}
