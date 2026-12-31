package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/core"
)

const aiImportMaxBytes = 32 << 20

var errAIImportTooLarge = errors.New("export file is too large")

func (s *Server) handleAIStats(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, s.svc.AIStats(r.Context()))
}

// handleAIProviders returns the built-in provider templates and defaults for
// the chain editor. No secrets are involved.
func (s *Server) handleAIProviders(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{
		"templates":                   ai.ProviderTemplates(),
		"providers":                   ai.Providers(),
		"default_model":               ai.DefaultModel,
		"default_synthetic_base":      ai.DefaultSyntheticBase,
		"default_monthly_token_limit": ai.DefaultMonthlyTokenLimit,
		"default_min_auto_confidence": 0.55,
		"max_chain_entries":           ai.MaxChainEntries,
		"verify_defaults": map[string]bool{
			"verify_reply":          true,
			"verify_system_errors":  true,
			"verify_hallucinations": true,
			"verify_unsafe":         true,
			"verify_leaks":          true,
			"verify_structure":      true,
			"verify_rework":         true,
		},
		"agent_defaults": map[string]any{
			"agent_enabled":         true,
			"agent_timeout_ms":      1800000,
			"agent_tool_timeout_ms": 900000,
			"agent_max_tokens":      3000000,
		},
	})
}

// handleAIDashboard returns the Stats view payload (range cards, charts,
// limit gauge, service chain, paginated drafts/usage tables).
func (s *Server) handleAIDashboard(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	days, _ := strconv.Atoi(q.Get("days"))
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("page_size"))
	out := s.svc.AIDashboard(r.Context(), core.AIDashboardInput{
		Days:      days,
		AccountID: q.Get("account_id"),
		ChatID:    q.Get("chat_id"),
		Page:      page,
		PageSize:  pageSize,
	})
	s.writeJSON(w, http.StatusOK, out)
}

// aiConfigWithOverrides merges optional unsaved form values onto the saved
// module config so the user can test / list models before saving. Blank
// api_key keeps the stored secret; other fields are applied when present.
// The returned role is "primary", "fallback" or "chain"; the returned config
// is already resolved to the provider that should be exercised.
func (s *Server) aiConfigWithOverrides(r *http.Request, saved ai.Config) (ai.Config, string, error) {
	if r.Body == nil {
		return saved, "primary", nil
	}
	var body map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return saved, "primary", nil
		}
		return saved, "primary", err
	}
	if len(body) == 0 {
		return saved, "primary", nil
	}
	role := "primary"
	if rv, ok := body["role"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(rv)) {
		case "fallback":
			role = "fallback"
		case "chain":
			role = "chain"
		}
	}
	str := func(key string) (string, bool) {
		v, ok := body[key]
		if !ok {
			return "", false
		}
		s, ok := v.(string)
		if !ok {
			return "", false
		}
		return strings.TrimSpace(s), true
	}
	chainIndex := 0
	if v, ok := body["chain_index"].(float64); ok {
		chainIndex = int(v)
	}
	if chainIndex < 0 {
		chainIndex = 0
	}
	if role == "chain" {
		for len(saved.Chain) <= chainIndex {
			saved.Chain = append(saved.Chain, ai.ChainEntry{})
		}
		e := &saved.Chain[chainIndex]
		if v, ok := str("provider"); ok && v != "" {
			e.Provider = v
		}
		if v, ok := str("base_url"); ok {
			e.BaseURL = v
		}
		if v, ok := str("api_key"); ok && v != "" {
			e.APIKey = v
		}
		if v, ok := str("api_format"); ok {
			e.APIFormat = v
		}
		if v, ok := str("model"); ok {
			e.Model = v
		}
	} else {
		if v, ok := str("provider"); ok && v != "" {
			saved.Provider = v
		}
		if v, ok := str("base_url"); ok {
			saved.BaseURL = v
		}
		if v, ok := str("api_key"); ok && v != "" {
			saved.APIKey = v
		}
		if v, ok := str("api_format"); ok {
			saved.APIFormat = v
		}
		if v, ok := str("model"); ok {
			saved.Model = v
		}
	}
	if v, ok := str("fallback_provider"); ok {
		saved.FallbackProvider = v
	}
	if v, ok := str("fallback_base_url"); ok {
		saved.FallbackBaseURL = v
	}
	if v, ok := str("fallback_api_key"); ok && v != "" {
		saved.FallbackAPIKey = v
	}
	if v, ok := str("fallback_model"); ok {
		saved.FallbackModel = v
	}
	if v, ok := str("fallback_api_format"); ok {
		saved.FallbackAPIFormat = v
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return saved, role, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return saved, role, err
	}
	cfg, err := ai.ParseConfig(m)
	if err != nil {
		return cfg, role, err
	}
	switch role {
	case "fallback":
		fb, ok := cfg.FallbackConfig()
		if !ok {
			return ai.Config{}, role, errors.New("fallback provider is not configured")
		}
		return fb, role, nil
	case "chain":
		entries := cfg.ChainConfigs()
		if chainIndex >= len(entries) || cfg.Chain[chainIndex].Model == "" {
			return ai.Config{}, role, errors.New("chain entry is not configured")
		}
		return entries[chainIndex], role, nil
	}
	return cfg, role, nil
}

func (s *Server) handleAITest(w http.ResponseWriter, r *http.Request, _ session) {
	saved, err := s.svc.AIModuleConfig(r.Context())
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "invalid configuration: " + err.Error()})
		return
	}
	cfg, role, err := s.aiConfigWithOverrides(r, saved)
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "invalid configuration: " + err.Error()})
		return
	}
	if cfg.MonthlyTokenLimit > 0 {
		if used, uerr := s.svc.AIMonthlyTokensUsed(r.Context()); uerr == nil && used >= cfg.MonthlyTokenLimit {
			s.writeJSON(w, http.StatusOK, map[string]any{
				"ok":     false,
				"role":   role,
				"detail": fmt.Sprintf("monthly AI token limit exceeded: used %d of %d tokens this month", used, cfg.MonthlyTokenLimit),
			})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(cfg.TimeoutSec)*time.Second+5*time.Second)
	defer cancel()
	client := ai.NewClient(cfg)
	res := client.Test(ctx)
	if _, ok := res["ok"]; !ok {
		res["ok"] = false
	}
	res["role"] = role
	s.writeJSON(w, http.StatusOK, res)
}

// handleAIModels lists model ids from the provider (saved or unsaved form
// values) without spending tokens on a completion.
func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request, _ session) {
	out := map[string]any{"ok": false, "models": []string{}}
	saved, err := s.svc.AIModuleConfig(r.Context())
	if err != nil {
		out["detail"] = "invalid configuration: " + err.Error()
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	cfg, role, err := s.aiConfigWithOverrides(r, saved)
	if err != nil {
		out["detail"] = "invalid configuration: " + err.Error()
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	out["role"] = role
	out["provider"] = cfg.Provider
	out["base_url"] = cfg.BaseURL
	out["format"] = cfg.ResolveFormat()
	if cfg.APIKey == "" {
		out["detail"] = "api_key is not configured"
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, merr := ai.NewClient(cfg).Models(ctx)
	if merr != nil {
		out["detail"] = merr.Error()
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	out["ok"] = true
	out["models"] = models
	out["detail"] = "models endpoint reachable"
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAIChats(w http.ResponseWriter, r *http.Request, _ session) {
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	chats := s.svc.ListAIChats(r.Context(), accountID)
	s.writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

func (s *Server) handleGetAIChat(w http.ResponseWriter, r *http.Request, _ session) {
	setting, err := s.svc.GetAIChatSetting(r.Context(), r.PathValue("accountID"), r.PathValue("chatID"))
	if err != nil {
		s.fail(w, r, "ai.chat.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, setting)
}

func (s *Server) handleSaveAIChat(w http.ResponseWriter, r *http.Request, _ session) {
	var in core.AIChatSetting
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.AccountID = r.PathValue("accountID")
	in.ChatID = r.PathValue("chatID")
	saved, err := s.svc.SaveAIChatSetting(r.Context(), in)
	if err != nil {
		s.fail(w, r, "ai.chat.save", err)
		return
	}
	mode := saved.Mode
	if mode == "" {
		mode = saved.ApprovalMode
	}
	s.auditAdmin(r.Context(), "admin.ai.chat.save", "ok",
		"account="+saved.AccountID+" chat="+saved.ChatID+" mode="+mode)
	s.writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleAIDraftApprove(w http.ResponseWriter, r *http.Request, _ session) {
	d, err := s.svc.GetAIDraft(r.Context(), r.PathValue("id"))
	if err == nil {
		s.auditAdmin(r.Context(), "admin.ai.draft.approve", "requested", "draft="+d.ID+" chat="+d.ChatID)
	}
	out, err := s.svc.ApproveAIDraft(r.Context(), r.PathValue("id"), "admin")
	if err != nil {
		s.fail(w, r, "ai.draft.approve", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.draft.approve", out.Status, "draft="+out.ID+" chat="+out.ChatID)
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAIDraftReject(w http.ResponseWriter, r *http.Request, _ session) {
	out, err := s.svc.RejectAIDraft(r.Context(), r.PathValue("id"), "admin")
	if err != nil {
		s.fail(w, r, "ai.draft.reject", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.draft.reject", "ok", "draft="+out.ID+" chat="+out.ChatID)
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAIDraftEdit(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Text string `json:"text"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	out, err := s.svc.EditAIDraft(r.Context(), r.PathValue("id"), req.Text)
	if err != nil {
		s.fail(w, r, "ai.draft.edit", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.draft.edit", "ok", "draft="+out.ID)
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAIDraftBulk(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID string `json:"account_id"`
		ChatID    string `json:"chat_id"`
		Action    string `json:"action"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.AccountID) == "" || strings.TrimSpace(req.ChatID) == "" {
		s.writeError(w, http.StatusBadRequest, "account_id and chat_id are required")
		return
	}
	var n int
	var err error
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "approve":
		n, err = s.svc.ApproveAllPendingDrafts(r.Context(), req.AccountID, req.ChatID, "admin")
	case "reject":
		n, err = s.svc.RejectAllPendingDrafts(r.Context(), req.AccountID, req.ChatID, "admin")
	default:
		s.writeError(w, http.StatusBadRequest, "action must be approve or reject")
		return
	}
	if err != nil {
		s.fail(w, r, "ai.draft.bulk", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.draft.bulk."+strings.ToLower(req.Action), "ok",
		"chat="+req.ChatID+" count="+strconv.Itoa(n))
	s.writeJSON(w, http.StatusOK, map[string]any{"updated": n})
}

func (s *Server) handleListAIMemories(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"memories": s.svc.ListAIMemories(r.Context())})
}

func (s *Server) handleAddAIMemory(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Scope     string `json:"scope"`
		AccountID string `json:"account_id"`
		ChatID    string `json:"chat_id"`
		Kind      string `json:"kind"`
		Content   string `json:"content"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	m, err := s.svc.AddAIMemory(r.Context(), req.Scope, req.AccountID, req.ChatID, req.Kind, req.Content, "admin")
	if err != nil {
		s.fail(w, r, "ai.memory.add", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory.add", "ok", "id="+m.ID+" kind="+m.Kind)
	s.writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteAIMemory(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAIMemory(r.Context(), id); err != nil {
		s.fail(w, r, "ai.memory.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.memory.delete", "ok", "id="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSetAIMemoryActive(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Active *bool `json:"active"`
	}
	if err := s.decode(w, r, &req); err != nil || req.Active == nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.SetAIMemoryActive(r.Context(), r.PathValue("id"), *req.Active); err != nil {
		s.fail(w, r, "ai.memory.active", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "active": *req.Active})
}

func (s *Server) handleListAIRepos(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"repos": s.svc.ListAIRepos(r.Context())})
}

func (s *Server) handleAddAIRepo(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Repo      string `json:"repo"`
		Branch    string `json:"branch"`
		Token     string `json:"token"`
		Enabled   *bool  `json:"enabled"`
		GroupID   string `json:"group_id"`
		ProjectID string `json:"project_id"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" {
		groupID = strings.TrimSpace(req.ProjectID)
	}
	repo, err := s.svc.AddAIRepoForGroup(r.Context(), req.Repo, req.Branch, req.Token, enabled, groupID)
	if err != nil {
		s.fail(w, r, "ai.repo.add", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.repo.add", "ok", "repo="+repo.Repo+" has_token="+boolWord(repo.HasToken))
	s.writeJSON(w, http.StatusOK, repo)
}

func (s *Server) handleDeleteAIRepo(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAIRepo(r.Context(), id); err != nil {
		s.fail(w, r, "ai.repo.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.repo.delete", "ok", "id="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSyncAIRepo(w http.ResponseWriter, r *http.Request, _ session) {
	out, err := s.svc.SyncAIRepo(r.Context(), r.PathValue("id"))
	if err != nil {
		s.auditAdmin(r.Context(), "admin.ai.repo.sync", "error", "id="+r.PathValue("id"))
		s.fail(w, r, "ai.repo.sync", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.repo.sync", "ok", "repo="+out.Repo+" docs="+strconv.FormatInt(out.DocsCount, 10))
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListAISites(w http.ResponseWriter, r *http.Request, _ session) {
	s.writeJSON(w, http.StatusOK, map[string]any{"sites": s.svc.ListAISites(r.Context())})
}

func (s *Server) handleAddAISite(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		URL       string `json:"url"`
		Enabled   *bool  `json:"enabled"`
		GroupID   string `json:"group_id"`
		ProjectID string `json:"project_id"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	groupID := strings.TrimSpace(req.GroupID)
	if groupID == "" {
		groupID = strings.TrimSpace(req.ProjectID)
	}
	site, err := s.svc.AddAISiteForGroup(r.Context(), req.URL, enabled, groupID)
	if err != nil {
		s.fail(w, r, "ai.site.add", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.site.add", "ok", "url="+site.URL)
	s.writeJSON(w, http.StatusOK, site)
}

func (s *Server) handleDeleteAISite(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAISite(r.Context(), id); err != nil {
		s.fail(w, r, "ai.site.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.site.delete", "ok", "id="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSyncAISite(w http.ResponseWriter, r *http.Request, _ session) {
	out, err := s.svc.SyncAISite(r.Context(), r.PathValue("id"))
	if err != nil {
		s.auditAdmin(r.Context(), "admin.ai.site.sync", "error", "id="+r.PathValue("id"))
		s.fail(w, r, "ai.site.sync", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.site.sync", "ok", "site="+out.URL+" pages="+strconv.FormatInt(out.PagesCount, 10))
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAIImport(w http.ResponseWriter, r *http.Request, _ session) {
	r.Body = http.MaxBytesReader(w, r.Body, aiImportMaxBytes)
	if err := r.ParseMultipartForm(aiImportMaxBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.writeError(w, http.StatusRequestEntityTooLarge, "export file is too large (max 32 MB)")
			return
		}
		s.writeError(w, http.StatusBadRequest, "multipart form with a file field is required")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	var headers []*multipart.FileHeader
	if r.MultipartForm != nil {
		headers = r.MultipartForm.File["file"]
	}
	if len(headers) == 0 {
		s.writeError(w, http.StatusBadRequest, "file field is required")
		return
	}
	if len(headers) > 100 {
		s.writeError(w, http.StatusBadRequest, "too many export files (max 100)")
		return
	}
	readFile := func(h *multipart.FileHeader) ([]byte, error) {
		f, err := h.Open()
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, aiImportMaxBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > aiImportMaxBytes {
			return nil, errAIImportTooLarge
		}
		return data, nil
	}
	data, err := readFile(headers[0])
	if err == errAIImportTooLarge {
		s.writeError(w, http.StatusRequestEntityTooLarge, "export file is too large (max 32 MB)")
		return
	}
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "failed to read uploaded file")
		return
	}
	var extraFiles []core.AIImportFile
	for _, h := range headers[1:] {
		extraData, rerr := readFile(h)
		if rerr == errAIImportTooLarge {
			s.writeError(w, http.StatusRequestEntityTooLarge, "export file is too large (max 32 MB)")
			return
		}
		if rerr != nil {
			s.writeError(w, http.StatusBadRequest, "failed to read uploaded file")
			return
		}
		extraFiles = append(extraFiles, core.AIImportFile{Filename: h.Filename, Data: extraData})
	}
	header := headers[0]
	idx := 0
	if raw := strings.TrimSpace(r.FormValue("export_chat_index")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			idx = n
		}
	}
	in := core.AIImportInput{
		AccountID:       strings.TrimSpace(r.FormValue("account_id")),
		Filename:        header.Filename,
		Data:            data,
		ExtraFiles:      extraFiles,
		Mode:            strings.TrimSpace(r.FormValue("mode")),
		ExportChatIndex: idx,
		TargetChatID:    strings.TrimSpace(r.FormValue("target_chat_id")),
		TargetTitle:     strings.TrimSpace(r.FormValue("target_title")),
		ConnectionID:    strings.TrimSpace(r.FormValue("connection_id")),
		Purpose:         strings.TrimSpace(r.FormValue("purpose")),
		OwnerName:       strings.TrimSpace(r.FormValue("owner_name")),
	}
	preview, result, err := s.svc.ImportTelegramExport(r.Context(), in)
	if err != nil {
		s.fail(w, r, "ai.import", err)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "apply" || mode == "analyze" {
		detail := "account=" + result.AccountID + " chat=" + result.ChatID + " imported=" + strconv.Itoa(result.Imported) + " updated=" + strconv.Itoa(result.Updated)
		if result.Analysis != nil {
			detail += " analyzed=" + strconv.Itoa(result.Analysis.Messages) + " rules=" + strconv.Itoa(result.Analysis.StyleRules) +
				" knowledge_added=" + strconv.Itoa(result.Analysis.KnowledgeAdded)
		}
		s.auditAdmin(r.Context(), "admin.ai.import."+mode, "ok", detail)
		s.writeJSON(w, http.StatusOK, map[string]any{"preview": preview, "result": result})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"preview": preview})
}

func (s *Server) handleListAIKnowledge(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	includeGlobal := true
	if raw := strings.TrimSpace(q.Get("include_global")); raw != "" {
		includeGlobal = raw != "0" && !strings.EqualFold(raw, "false")
	}
	items := s.svc.ListAIKnowledgeItems(r.Context(), strings.TrimSpace(q.Get("account_id")), strings.TrimSpace(q.Get("chat_id")), includeGlobal)
	s.writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAddAIKnowledge(w http.ResponseWriter, r *http.Request, _ session) {
	var in core.AIKnowledgeItem
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	item, err := s.svc.AddAIKnowledgeItem(r.Context(), in)
	if err != nil {
		s.fail(w, r, "ai.knowledge.add", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.knowledge.add", "ok", "id="+item.ID+" kind="+item.Kind+" source="+item.Source)
	s.writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteAIKnowledge(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAIKnowledgeItem(r.Context(), id); err != nil {
		s.fail(w, r, "ai.knowledge.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.knowledge.delete", "ok", "id="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSetAIKnowledgeActive(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Active *bool `json:"active"`
	}
	if err := s.decode(w, r, &req); err != nil || req.Active == nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.svc.SetAIKnowledgeItemActive(r.Context(), r.PathValue("id"), *req.Active); err != nil {
		s.fail(w, r, "ai.knowledge.active", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "active": *req.Active})
}

func (s *Server) handleListAIProfiles(w http.ResponseWriter, r *http.Request, _ session) {
	profiles := s.svc.ListAIProfiles(r.Context(), strings.TrimSpace(r.URL.Query().Get("account_id")))
	s.writeJSON(w, http.StatusOK, map[string]any{"profiles": profiles})
}

func (s *Server) handleRebuildAIProfile(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID string `json:"account_id"`
		ChatID    string `json:"chat_id"`
	}
	if err := s.decode(w, r, &req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	profile, analysis, err := s.svc.RebuildAIProfile(r.Context(), req.AccountID, req.ChatID)
	if err != nil {
		s.fail(w, r, "ai.profile.rebuild", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.profile.rebuild", "ok",
		"account="+req.AccountID+" chat="+req.ChatID+" rules="+strconv.Itoa(analysis.StyleRules)+" added="+strconv.Itoa(analysis.KnowledgeAdded))
	s.writeJSON(w, http.StatusOK, map[string]any{"profile": profile, "analysis": analysis})
}

func (s *Server) handleAIDecisions(w http.ResponseWriter, r *http.Request, _ session) {
	q := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	items := s.svc.ListAIDecisions(r.Context(), core.AIDecisionFilter{
		AccountID: strings.TrimSpace(q.Get("account_id")),
		ChatID:    strings.TrimSpace(q.Get("chat_id")),
		Action:    strings.TrimSpace(q.Get("action")),
		Status:    strings.TrimSpace(q.Get("status")),
		Limit:     limit,
	})
	s.writeJSON(w, http.StatusOK, map[string]any{"decisions": items})
}

func (s *Server) handleAISimulate(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		AccountID string             `json:"account_id"`
		ChatID    string             `json:"chat_id"`
		SessionID string             `json:"session_id"`
		Text      string             `json:"text"`
		Images    []core.AITestImage `json:"images,omitempty"`
		Sender    string             `json:"sender"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, aiImportMaxBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.AccountID = strings.TrimSpace(req.AccountID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	if (strings.TrimSpace(req.Text) == "" && len(req.Images) == 0) || (req.AccountID == "" && req.SessionID == "") {
		s.writeError(w, http.StatusBadRequest, "text or images, and account_id (or session_id), are required")
		return
	}
	res, err := s.svc.SimulateAI(r.Context(), core.AISimulateInput{
		AccountID: req.AccountID,
		ChatID:    req.ChatID,
		SessionID: req.SessionID,
		Text:      req.Text,
		Images:    req.Images,
		Sender:    req.Sender,
	})
	if err != nil {
		s.fail(w, r, "ai.simulate", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.simulate", "ok",
		"account="+req.AccountID+" chat="+req.ChatID+" action="+res.Action+" mode="+res.Mode)
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleListAITestSessions(w http.ResponseWriter, r *http.Request, _ session) {
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	var sessions []core.AITestSession
	var err error
	if projectID != "" {
		sessions, err = s.svc.ListAIProjectTestSessions(r.Context(), projectID)
	} else {
		sessions, err = s.svc.ListAITestSessions(r.Context(), accountID)
	}
	if err != nil {
		s.fail(w, r, "ai.test_session.list", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}

func (s *Server) handleCreateAITestSession(w http.ResponseWriter, r *http.Request, _ session) {
	var in core.AITestSessionInput
	if err := s.decode(w, r, &in); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	sess, err := s.svc.CreateAITestSession(r.Context(), in)
	if err != nil {
		s.fail(w, r, "ai.test_session.create", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.test_session.create", "ok",
		"session="+sess.ID+" account="+sess.AccountID+" chat="+sess.ChatID+" mode="+sess.ModeSnapshot)
	s.writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleGetAITestSession(w http.ResponseWriter, r *http.Request, _ session) {
	sess, msgs, err := s.svc.GetAITestSession(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, "ai.test_session.get", err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"session": sess, "messages": msgs})
}

func (s *Server) handleDeleteAITestSession(w http.ResponseWriter, r *http.Request, _ session) {
	id := r.PathValue("id")
	if err := s.svc.DeleteAITestSession(r.Context(), id); err != nil {
		s.fail(w, r, "ai.test_session.delete", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.test_session.delete", "ok", "session="+id)
	s.writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleSendAITestMessage(w http.ResponseWriter, r *http.Request, _ session) {
	var req struct {
		Text   string             `json:"text"`
		Images []core.AITestImage `json:"images,omitempty"`
		Sender string             `json:"sender"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, aiImportMaxBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.Text) == "" && len(req.Images) == 0 {
		s.writeError(w, http.StatusBadRequest, "text or images are required")
		return
	}
	sess, msgs, res, err := s.svc.SendAITestMessage(r.Context(), r.PathValue("id"), req.Text, req.Sender, req.Images...)
	if err != nil {
		s.fail(w, r, "ai.test_session.message", err)
		return
	}
	s.auditAdmin(r.Context(), "admin.ai.test_session.message", "ok",
		"session="+sess.ID+" action="+res.Action+" latency_ms="+strconv.Itoa(res.LatencyMs))
	s.writeJSON(w, http.StatusOK, map[string]any{"session": sess, "messages": msgs, "result": res})
}
