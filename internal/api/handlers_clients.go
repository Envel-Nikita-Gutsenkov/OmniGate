package api

import (
	"net/http"
	"strings"
	"time"

	"private-gateway/internal/core"
	"private-gateway/internal/policies"
)

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	page, err := s.svc.ListClientsPage(r.Context(), q.Get("status"), q.Get("q"),
		queryInt(r, "limit", 25, 1, 100), queryInt(r, "offset", 0, 0, 1000000))
	if err != nil {
		s.fail(w, r, "clients.list", err)
		return
	}
	if page.Clients == nil {
		page.Clients = []core.Client{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"clients": page.Clients,
		"total":   page.Total,
		"counts":  page.Counts,
	})
}

func (s *Server) handleGetClient(w http.ResponseWriter, r *http.Request, _ session) {
	c, err := s.svc.GetClient(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "clients.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request, sess session) {
	var in core.ClientInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	c, token, err := s.svc.CreateClient(r.Context(), s.adminIdentity(sess), in)
	if err != nil {
		s.fail(w, r, "clients.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.clients", "ok", "client="+c.ID)
	s.writeJSON(w, http.StatusCreated, map[string]any{"client": c, "token": token})
}

func (s *Server) handleUpdateClient(w http.ResponseWriter, r *http.Request, sess session) {
	var in core.ClientInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	c, err := s.svc.UpdateClient(r.Context(), s.adminIdentity(sess), r.PathValue("id"), in)
	if err != nil {
		s.fail(w, r, "clients.update", err)
		return
	}
	s.writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request, sess session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteClient(r.Context(), s.adminIdentity(sess), id); err != nil {
		s.fail(w, r, "clients.delete", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handlePutClientPolicy(w http.ResponseWriter, r *http.Request, sess session) {
	var p policies.Policy
	if err := s.decode(w, r, &p); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	c, err := s.svc.PutClientPolicy(r.Context(), s.adminIdentity(sess), r.PathValue("id"), p)
	if err != nil {
		s.fail(w, r, "clients.policy", err)
		return
	}
	s.writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleRotateToken(w http.ResponseWriter, r *http.Request, sess session) {
	token, err := s.svc.RotateClientToken(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "clients.rotate", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"token": token})
}

func (s *Server) handleAccessLevels(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"levels": core.ChatAccessLevels()})
}

func (s *Server) handleSetChatAccess(w http.ResponseWriter, r *http.Request, sess session) {
	var req struct {
		ChatID      string                       `json:"chat_id"`
		Level       string                       `json:"level"`
		Permissions map[string]policies.Decision `json:"permissions,omitempty"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	c, err := s.svc.SetChatAccess(r.Context(), s.adminIdentity(sess), r.PathValue("id"), req.ChatID, req.Level, req.Permissions)
	if err != nil {
		s.fail(w, r, "clients.chat_access", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.clients.chat_access", "ok", "client="+c.ID+" chat="+strings.TrimSpace(req.ChatID)+" level="+strings.ToLower(req.Level))
	s.writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleRemoveChatAccess(w http.ResponseWriter, r *http.Request, sess session) {
	c, err := s.svc.RemoveChatAccess(r.Context(), s.adminIdentity(sess), r.PathValue("id"), r.PathValue("chatID"))
	if err != nil {
		s.fail(w, r, "clients.chat_access.remove", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.clients.chat_access", "ok", "client="+c.ID+" removed chat="+r.PathValue("chatID"))
	s.writeJSON(w, http.StatusOK, c)
}

// handleAccessPreview evaluates a hypothetical policy input against a client's
// effective policy (including per-chat overrides) without performing any action.
func (s *Server) handleAccessPreview(w http.ResponseWriter, r *http.Request, sess session) {
	var req struct {
		ClientID string         `json:"client_id"`
		Input    policies.Input `json:"input"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	c, err := s.svc.GetClient(r.Context(), req.ClientID)
	if err != nil {
		s.fail(w, r, "clients.preview", err)
		return
	}
	if req.Input.Now.IsZero() {
		req.Input.Now = time.Now()
	}
	res := policies.Simulate(&c.Policy, req.Input)
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request, _ session) {
	list, err := s.svc.ListPolicies(r.Context())
	if err != nil {
		s.fail(w, r, "policies.list", err)
		return
	}
	if list == nil {
		list = []core.PolicyRecord{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"policies": list})
}

func (s *Server) handleGetPolicy(w http.ResponseWriter, r *http.Request, _ session) {
	p, err := s.svc.GetPolicy(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "policies.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleSavePolicy(w http.ResponseWriter, r *http.Request, sess session) {
	var p core.PolicyRecord
	if err := s.decode(w, r, &p); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if id := r.PathValue("id"); id != "" {
		p.ID = id
	}
	saved, err := s.svc.SavePolicy(r.Context(), s.adminIdentity(sess), p)
	if err != nil {
		s.fail(w, r, "policies.save", err)
		return
	}
	s.writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeletePolicy(w http.ResponseWriter, r *http.Request, sess session) {
	if err := s.svc.DeletePolicy(r.Context(), s.adminIdentity(sess), r.PathValue("id")); err != nil {
		s.fail(w, r, "policies.delete", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSimulator(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Policy   *policies.Policy `json:"policy,omitempty"`
		PolicyID string           `json:"policy_id,omitempty"`
		ClientID string           `json:"client_id,omitempty"`
		Input    policies.Input   `json:"input"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var p *policies.Policy
	switch {
	case req.ClientID != "":
		c, err := s.svc.GetClient(r.Context(), req.ClientID)
		if err != nil {
			s.fail(w, r, "simulator", err)
			return
		}
		p = &c.Policy
	case req.PolicyID != "":
		rec, err := s.svc.GetPolicy(r.Context(), req.PolicyID)
		if err != nil {
			s.fail(w, r, "simulator", err)
			return
		}
		p = &rec.Config
	case req.Policy != nil:
		req.Policy.Normalize()
		p = req.Policy
	default:
		p = policies.AdminPolicy()
	}
	if req.Input.Now.IsZero() {
		req.Input.Now = time.Now()
	}
	s.writeJSON(w, http.StatusOK, policies.Simulate(p, req.Input))
}
