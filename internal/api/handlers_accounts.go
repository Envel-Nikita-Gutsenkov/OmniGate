package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
)

func queryInt(r *http.Request, key string, def, min, max int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return def
	}
	return n
}

func queryBool(r *http.Request, key string) bool {
	v := strings.ToLower(r.URL.Query().Get(key))
	return v == "1" || v == "true" || v == "yes"
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request, _ session) {
	accounts, err := s.svc.ListAccounts(r.Context())
	if err != nil {
		s.fail(w, r, "accounts.list", err)
		return
	}
	for i := range accounts {
		if caps, err := s.svc.AccountCapabilities(r.Context(), accounts[i].ID); err == nil {
			accounts[i].Capabilities = caps
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Messenger string            `json:"messenger"`
		Name      string            `json:"name"`
		Config    map[string]string `json:"config"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		s.writeError(w, http.StatusBadRequest, "name required")
		return
	}
	acc, err := s.svc.CreateAccount(r.Context(), req.Messenger, req.Name, req.Config)
	if err != nil {
		s.fail(w, r, "accounts.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.accounts", "ok", "account="+acc.ID)
	s.writeJSON(w, http.StatusCreated, acc)
}

func (s *Server) handleGetAccount(w http.ResponseWriter, r *http.Request, _ session) {
	acc, err := s.svc.GetAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "accounts.get", err)
		return
	}
	if caps, err := s.svc.AccountCapabilities(r.Context(), acc.ID); err == nil {
		acc.Capabilities = caps
	}
	s.writeJSON(w, http.StatusOK, acc)
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Name    *string           `json:"name,omitempty"`
		Enabled *bool             `json:"enabled,omitempty"`
		Locked  *bool             `json:"locked,omitempty"`
		Config  map[string]string `json:"config,omitempty"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	acc, err := s.svc.UpdateAccount(r.Context(), r.PathValue("id"), req.Name, req.Enabled, req.Locked, req.Config)
	if err != nil {
		s.fail(w, r, "accounts.update", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.accounts", "ok", "account="+acc.ID)
	s.writeJSON(w, http.StatusOK, acc)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAccount(r.Context(), id); err != nil {
		s.fail(w, r, "accounts.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.accounts", "ok", "account="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleRestartAccount(w http.ResponseWriter, r *http.Request, _ session) {
	acc, err := s.svc.RestartAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "accounts.restart", err)
		return
	}
	s.writeJSON(w, http.StatusOK, acc)
}

func (s *Server) handleLogoutAccount(w http.ResponseWriter, r *http.Request, _ session) {
	if err := s.svc.LogoutAccount(r.Context(), r.PathValue("id")); err != nil {
		s.fail(w, r, "accounts.logout", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.accounts", "ok", "account="+r.PathValue("id"))
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request, _ session) {
	caps, err := s.svc.AccountCapabilities(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "accounts.capabilities", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"capabilities": caps})
}

func (s *Server) handleAuthCode(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Code string `json:"code"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.SubmitAuthCode(r.Context(), r.PathValue("id"), strings.TrimSpace(req.Code)); err != nil {
		s.fail(w, r, "accounts.auth_code", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthPassword(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Password string `json:"password"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.SubmitAuthPassword(r.Context(), r.PathValue("id"), req.Password); err != nil {
		s.fail(w, r, "accounts.auth_password", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthQR(w http.ResponseWriter, r *http.Request, _ session) {
	url, err := s.svc.RequestAuthQR(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "accounts.auth_qr", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"qr": url})
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request, sess session) {
	limit := queryInt(r, "limit", 50, 1, 100)
	offset := queryInt(r, "offset", 0, 0, 1000000)
	q := r.URL.Query()
	filter := core.ChatFilter{
		Kind:            adapters.NormalizeChatKind(q.Get("kind")),
		Query:           strings.TrimSpace(q.Get("query")),
		UnreadOnly:      queryBool(r, "unread_only"),
		PinnedOnly:      queryBool(r, "pinned_only"),
		ExcludeArchived: queryBool(r, "exclude_archived"),
	}
	page, err := s.svc.ListChatsFiltered(r.Context(), s.adminIdentity(sess), r.PathValue("id"), limit, offset, queryBool(r, "refresh"), filter)
	if err != nil {
		s.fail(w, r, "chats.list", err)
		return
	}
	if page.Chats == nil {
		page.Chats = []adapters.Chat{}
	}
	s.writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleDeleteChat(w http.ResponseWriter, r *http.Request, sess session) {
	accountID := r.PathValue("id")
	chatID := r.PathValue("chatID")
	deleted, err := s.svc.DeleteCachedChat(r.Context(), accountID, chatID)
	if err != nil {
		s.fail(w, r, "chats.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.chats", "ok", "delete account="+accountID+" chat="+chatID)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (s *Server) handleRefreshChat(w http.ResponseWriter, r *http.Request, sess session) {
	chat, source, err := s.svc.GetChat(r.Context(), s.adminIdentity(sess), r.PathValue("id"), r.PathValue("chatID"), true)
	if err != nil {
		s.fail(w, r, "chats.refresh", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"chat": chat, "source": source, "freshness": "live"})
}

func parseTimeQuery(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(n, 0)
	}
	return time.Time{}
}

func messageRangeFromQuery(q url.Values, now time.Time) (time.Time, time.Time, error) {
	from := parseTimeQuery(q.Get("date_from"))
	to := parseTimeQuery(q.Get("date_to"))
	period := strings.TrimSpace(q.Get("period"))
	parseCount := func(key string) (int, error) {
		v := strings.TrimSpace(q.Get(key))
		if v == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("%s must be a positive integer", key)
		}
		return n, nil
	}
	hours, err := parseCount("hours")
	if err != nil {
		return from, to, err
	}
	days, err := parseCount("days")
	if err != nil {
		return from, to, err
	}
	relFrom, relTo, used, err := core.ResolveRelativeRange(now, period, hours, days)
	if err != nil {
		return from, to, err
	}
	if used {
		if !from.IsZero() || !to.IsZero() {
			return from, to, fmt.Errorf("use either period/hours/days or date_from/date_to, not both")
		}
		from, to = relFrom, relTo
	}
	return from, to, nil
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request, sess session) {
	q := r.URL.Query()
	from, to, err := messageRangeFromQuery(q, time.Now().UTC())
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mq := core.MessageQuery{
		ChatID:   r.PathValue("chatID"),
		Limit:    queryInt(r, "limit", 0, 0, 500),
		BeforeID: q.Get("before_id"),
		DateFrom: from,
		DateTo:   to,
		Query:    q.Get("query"),
		Refresh:  queryBool(r, "refresh"),
	}
	page, err := s.svc.GetMessages(r.Context(), s.adminIdentity(sess), r.PathValue("id"), mq)
	if err != nil {
		s.fail(w, r, "messages.read", err)
		return
	}
	if page.Messages == nil {
		page.Messages = []adapters.Message{}
	}
	if !from.IsZero() {
		page.RangeFrom = from.UTC().Format(time.RFC3339)
	}
	if !to.IsZero() {
		page.RangeTo = to.UTC().Format(time.RFC3339)
	}
	s.writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request, sess session) {
	if err := s.svc.MarkRead(r.Context(), s.adminIdentity(sess), r.PathValue("id"), r.PathValue("chatID")); err != nil {
		s.fail(w, r, "chats.mark_read", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request, sess session) {
	members, err := s.svc.GetMembers(r.Context(), s.adminIdentity(sess), r.PathValue("id"), r.PathValue("chatID"), queryInt(r, "limit", 50, 1, 200))
	if err != nil {
		s.fail(w, r, "chats.members", err)
		return
	}
	if members == nil {
		members = []adapters.Member{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"members": members})
}

func (s *Server) handleContacts(w http.ResponseWriter, r *http.Request, sess session) {
	contacts, err := s.svc.GetContacts(r.Context(), s.adminIdentity(sess), r.PathValue("id"), queryInt(r, "limit", 100, 1, 500))
	if err != nil {
		s.fail(w, r, "contacts.list", err)
		return
	}
	if contacts == nil {
		contacts = []adapters.Contact{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

func (s *Server) handleAccountInfo(w http.ResponseWriter, r *http.Request, sess session) {
	info, err := s.svc.GetAccountInfo(r.Context(), s.adminIdentity(sess), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "account.info", err)
		return
	}
	s.writeJSON(w, http.StatusOK, info)
}

var _ = context.Background
