package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"private-gateway/internal/core"
	"private-gateway/internal/fortenlog"
)

func (s *Server) handleListAIMemoryFiles(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"files": s.svc.ListAIMemoryFiles(r.Context())})
}

func (s *Server) handleCreateAIMemoryFile(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AIMemoryFile
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	f, err := s.svc.CreateAIMemoryFile(r.Context(), req)
	if err != nil {
		s.fail(w, r, "ai.memory_file.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory_file.create", "ok", "id="+f.ID)
	s.writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleUpdateAIMemoryFile(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AIMemoryFile
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.ID = r.PathValue("id")
	f, err := s.svc.UpdateAIMemoryFile(r.Context(), req)
	if err != nil {
		s.fail(w, r, "ai.memory_file.update", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory_file.update", "ok", "id="+f.ID)
	s.writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleDeleteAIMemoryFile(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAIMemoryFile(r.Context(), id); err != nil {
		s.fail(w, r, "ai.memory_file.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory_file.delete", "ok", "id="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSetAIMemoryFileActive(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Active bool `json:"active"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	f, err := s.svc.SetAIMemoryFileActive(r.Context(), r.PathValue("id"), req.Active)
	if err != nil {
		s.fail(w, r, "ai.memory_file.active", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory_file.active", "ok", "id="+f.ID)
	s.writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleListAIProjects(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"projects": s.svc.ListAIProjects(r.Context())})
}

func (s *Server) handleCreateAIProject(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AISharedGroup
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.svc.CreateAIProject(r.Context(), req)
	if err != nil {
		s.fail(w, r, "ai.project.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.project.create", "ok", "project="+p.ID)
	s.writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleGetAIProject(w http.ResponseWriter, r *http.Request, _ session) {
	p, err := s.svc.GetAIProject(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "ai.project.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleUpdateAIProject(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AISharedGroup
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.svc.UpdateAIProject(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.fail(w, r, "ai.project.update", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.project.update", "ok", "project="+p.ID)
	s.writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeleteAIProject(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAIProject(r.Context(), id); err != nil {
		s.fail(w, r, "ai.project.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.project.delete", "ok", "project="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleListAISharedGroups(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"groups": s.svc.ListAISharedGroups(r.Context())})
}

func (s *Server) handleCreateAISharedGroup(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AISharedGroup
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	g, err := s.svc.CreateAISharedGroup(r.Context(), req)
	if err != nil {
		s.fail(w, r, "ai.shared.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.shared.create", "ok", "group="+g.ID)
	s.writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleUpdateAISharedGroup(w http.ResponseWriter, r *http.Request, _ session) {
	var req core.AISharedGroup
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	g, err := s.svc.UpdateAISharedGroup(r.Context(), r.PathValue("id"), req)
	if err != nil {
		s.fail(w, r, "ai.shared.update", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.shared.update", "ok", "group="+g.ID)
	s.writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleAutoLinkAISharedChats(w http.ResponseWriter, r *http.Request, _ session) {
	groups := s.svc.AutoLinkAISharedChatsByTags(r.Context())
	s.auditAdmin(r.Context(), "admin.ai.shared.auto_link", "ok", "groups="+strconv.Itoa(len(groups)))
	s.writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

func (s *Server) handleLinkAISharedChat(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID string `json:"account_id"`
		ChatID    string `json:"chat_id"`
		Title     string `json:"title"`
		GroupID   string `json:"group_id"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	g, err := s.svc.LinkAISharedChat(r.Context(), req.AccountID, req.ChatID, req.Title, req.GroupID)
	if err != nil {
		s.fail(w, r, "ai.shared.link", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.shared.link", "ok", "group="+g.ID+" chat="+req.ChatID)
	s.writeJSON(w, http.StatusOK, g)
}

func (s *Server) handleUnlinkAISharedChat(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID string `json:"account_id"`
		ChatID    string `json:"chat_id"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.UnlinkAISharedChat(r.Context(), req.AccountID, req.ChatID); err != nil {
		s.fail(w, r, "ai.shared.unlink", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.shared.unlink", "ok", "chat="+req.ChatID)
	s.writeJSON(w, http.StatusOK, map[string]any{"unlinked": true})
}

func (s *Server) handleAISentryStatus(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.AISentryStatus(r.Context()))
}

func (s *Server) handleAISentryIssues(w http.ResponseWriter, r *http.Request, _ session) {
	q := strings.TrimSpace(r.URL.Query().Get("query"))
	if q == "" {
		q = "is:unresolved"
	}
	items, err := s.svc.AISentryIssues(r.Context(), q, r.URL.Query().Get("period"))
	if err != nil {
		s.writeError(w, http.StatusBadGateway, "sentry lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"issues": items})
}

func (s *Server) handleAISentryIssue(w http.ResponseWriter, r *http.Request, _ session) {
	item, err := s.svc.AISentryIssueDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeError(w, http.StatusBadGateway, "sentry issue lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAISentryReleases(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"releases": s.svc.AISentryReleases(r.Context())})
}

func fortenlogQueryInt(r *http.Request, name string) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(name)))
	if err != nil || n < 0 {
		return 0
	}
	if n > 100000 {
		return 100000
	}
	return n
}

func (s *Server) fortenlogWriteErr(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, core.ErrInvalidInput) {
		s.writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	s.writeError(w, http.StatusBadGateway, fallback)
}

func (s *Server) handleAIFortenlogStatus(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.AIFortenlogStatus(r.Context()))
}

func (s *Server) handleAIFortenlogProjects(w http.ResponseWriter, r *http.Request, _ session) {
	res, err := s.svc.AIFortenlogProjects(r.Context())
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogReleases(w http.ResponseWriter, r *http.Request, _ session) {
	res, err := s.svc.AIFortenlogReleases(r.Context(), r.URL.Query().Get("project_id"), fortenlogQueryInt(r, "limit"), fortenlogQueryInt(r, "offset"))
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogIssues(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	res, err := s.svc.AIFortenlogIssues(r.Context(), q.Get("project_id"), fortenlog.IssueQuery{
		Status: q.Get("status"),
		Q:      q.Get("q"),
		Sort:   q.Get("sort"),
		Limit:  fortenlogQueryInt(r, "limit"),
		Offset: fortenlogQueryInt(r, "offset"),
	})
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogIssue(w http.ResponseWriter, r *http.Request, _ session) {
	res, err := s.svc.AIFortenlogIssueDetail(r.Context(), r.URL.Query().Get("project_id"), r.PathValue("id"))
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog issue lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogIssueEvents(w http.ResponseWriter, r *http.Request, _ session) {
	res, err := s.svc.AIFortenlogIssueEvents(r.Context(), r.URL.Query().Get("project_id"), r.PathValue("id"), fortenlogQueryInt(r, "limit"), fortenlogQueryInt(r, "offset"))
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogEvents(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	res, err := s.svc.AIFortenlogEvents(r.Context(), q.Get("project_id"), fortenlog.EventQuery{
		EventType:   q.Get("event_type"),
		Environment: q.Get("environment"),
		Release:     q.Get("release"),
		Since:       q.Get("since"),
		Until:       q.Get("until"),
		Limit:       fortenlogQueryInt(r, "limit"),
		Offset:      fortenlogQueryInt(r, "offset"),
	})
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogEventDetail(w http.ResponseWriter, r *http.Request, _ session) {
	res, err := s.svc.AIFortenlogEventDetail(r.Context(), r.URL.Query().Get("project_id"), r.PathValue("id"), r.PathValue("eventID"))
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog event lookup failed")
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIFortenlogNotify(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID    string `json:"account_id"`
		ChatID       string `json:"chat_id"`
		ConnectionID string `json:"connection_id"`
		ProjectID    string `json:"project_id"`
		IssueID      string `json:"issue_id"`
		Note         string `json:"note"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.svc.AIFortenlogNotify(r.Context(), req.AccountID, req.ChatID, req.ConnectionID, req.ProjectID, req.IssueID, req.Note)
	if err != nil {
		s.fortenlogWriteErr(w, err, "fortenlog notify failed")
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.fortenlog.notify", "ok", "issue="+req.IssueID)
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAISentryNotify(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID    string `json:"account_id"`
		ChatID       string `json:"chat_id"`
		ConnectionID string `json:"connection_id"`
		IssueID      string `json:"issue_id"`
		Note         string `json:"note"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.svc.AISentryNotifyIssue(r.Context(), req.AccountID, req.ChatID, req.ConnectionID, req.IssueID, req.Note)
	if err != nil {
		s.fail(w, r, "ai.sentry.notify", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.sentry.notify", "ok", "issue="+req.IssueID)
	s.writeJSON(w, http.StatusOK, res)
}
