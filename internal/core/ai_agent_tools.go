package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

func (s *Service) aiRunAgentTools(ctx context.Context, cfg ai.Config, chatSet AIChatSetting, job AIJob, query string, round int, live bool) []aiAgentToolResult {
	_ = round
	toolTimeoutMs := cfg.AgentToolTimeoutMs
	if toolTimeoutMs <= 0 {
		toolTimeoutMs = 900000
	}
	timeout := time.Duration(toolTimeoutMs) * time.Millisecond
	group, hasGroup := s.aiGroupForChat(ctx, job.AccountID, job.ChatID)
	scopeRaw := chatSet.KnowledgeScope
	if strings.TrimSpace(scopeRaw) == "" && hasGroup {
		scopeRaw = group.KnowledgeScope
	}
	sc := parseAIKnowledgeScope(scopeRaw)

	tools := []string{"knowledge", "github", "site", "history", "sentry", "fortenlog", "ui_map", "image"}
	results := make([]aiAgentToolResult, len(tools))
	var wg sync.WaitGroup
	for i, name := range tools {
		wg.Add(1)
		go func(idx int, tool string) {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			start := time.Now()
			defer func() {
				if r := recover(); r != nil {
					results[idx] = aiAgentToolResult{
						Tool:   tool,
						Status: "error",
						Ms:     int(time.Since(start).Milliseconds()),
						Detail: fmt.Sprintf("panic: %v", r),
					}
				}
			}()
			var res aiAgentToolResult
			switch tool {
			case "knowledge":
				res = s.aiToolKnowledge(tctx, job, query, sc)
			case "github":
				res = s.aiToolGithub(tctx, job, query, sc, live)
			case "site":
				res = s.aiToolSite(tctx, job, query, sc, live)
			case "history":
				res = s.aiToolHistory(tctx, job, query)
			case "sentry":
				res = s.aiToolSentry(tctx, job, chatSet)
			case "fortenlog":
				res = s.aiToolFortenlog(tctx, job, chatSet)
			case "ui_map":
				res = s.aiToolUIMap(tctx, job, query)
			case "image":
				res = s.aiToolImage(tctx, cfg, job, query)
			}
			res.Tool = tool
			res.Ms = int(time.Since(start).Milliseconds())
			if res.Status == "" {
				if res.Hits > 0 {
					res.Status = "ok"
				} else {
					res.Status = "empty"
				}
			}
			if tctx.Err() != nil {
				res.Status = "timeout"
			}
			results[idx] = res
		}(i, name)
	}
	wg.Wait()
	return results
}

func (s *Service) aiToolKnowledge(ctx context.Context, job AIJob, query string, sc aiKnowledgeScope) aiAgentToolResult {
	if sc.none {
		return aiAgentToolResult{Status: "skipped", Detail: "scope=none"}
	}
	facts := s.aiLoadPromptKnowledgeItems(ctx, job.AccountID, job.ChatID, query, sc)
	var res aiAgentToolResult
	res.Knowledge = facts
	res.Hits = len(facts)
	for _, f := range facts {
		if len(res.Excerpts) >= 2 {
			break
		}
		text := strings.TrimSpace(f.Title)
		if text != "" {
			text += ": "
		}
		text += f.Content
		res.Excerpts = append(res.Excerpts, aiTruncateRunes(text, 240))
	}
	res.Detail = fmt.Sprintf("scope=%s facts=%d", aiScopeLabel(sc), len(facts))
	return res
}

func (s *Service) aiToolGithub(ctx context.Context, job AIJob, query string, sc aiKnowledgeScope, live bool) aiAgentToolResult {
	if sc.none || (!sc.github && len(sc.repos) == 0) {
		return aiAgentToolResult{Status: "skipped", Detail: "scope excludes github"}
	}
	groupID := ""
	if g, ok := s.aiGroupForChat(ctx, job.AccountID, job.ChatID); ok {
		groupID = g.ID
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, COALESCE(last_sync_at,0) FROM ai_repos WHERE enabled=1 AND (group_id='' OR group_id=?) ORDER BY created_at ASC LIMIT 20`, groupID)
	if err != nil {
		return aiAgentToolResult{Status: "error", Detail: truncateAIText(sanitizeAIText(err.Error(), ""), 120)}
	}
	type repoRow struct {
		id   string
		last int64
	}
	var repos []repoRow
	for rows.Next() {
		var r repoRow
		if rows.Scan(&r.id, &r.last) != nil {
			continue
		}
		repos = append(repos, r)
	}
	rows.Close()
	refreshed, errs := 0, 0
	if live {
		now := time.Now().Unix()
		for _, r := range repos {
			if refreshed >= 3 {
				break
			}
			if r.last != 0 && now-r.last <= 6*3600 {
				continue
			}
			if _, err := s.syncAIRepo(ctx, r.id, false); err != nil {
				errs++
			} else {
				refreshed++
			}
		}
	}
	all := s.aiLoadKnowledgeForGroup(ctx, groupID)
	filtered := make([]ai.KnowledgeDoc, 0, len(all))
	for _, d := range all {
		if sc.docsAllowed(d.Repo) {
			filtered = append(filtered, d)
		}
	}
	qwords := aiQueryWords(query)
	var matched []ai.KnowledgeDoc
	for _, d := range filtered {
		words := aiWordSet(aiNormalizeForMatch(d.Repo + " " + d.Path + " " + d.Title + " " + d.Content))
		for _, w := range qwords {
			if aiWordHit(w, words) {
				matched = append(matched, d)
				break
			}
		}
	}
	sel := ai.SelectKnowledge(matched, query, 4, 6000)
	var res aiAgentToolResult
	for _, d := range sel {
		res.Docs = append(res.Docs, assistant.PromptFact{Kind: "docs", Title: d.Repo + "/" + d.Path, Content: d.Content})
		label := d.Repo + "/" + d.Path
		if strings.TrimSpace(d.URL) != "" {
			label += " (" + d.URL + ")"
		}
		res.DocLabels = append(res.DocLabels, label)
		if len(res.Excerpts) < 3 {
			res.Excerpts = append(res.Excerpts, aiTruncateRunes(d.Content, 240))
		}
	}
	res.Hits = len(sel)
	res.Detail = fmt.Sprintf("repos=%d docs=%d matched=%d selected=%d refreshed=%d err=%d",
		len(repos), len(filtered), len(matched), len(sel), refreshed, errs)
	if errs > 0 && len(sel) == 0 {
		res.Status = "error"
	}
	return res
}

// aiToolSite queries crawled website knowledge sources (for example the
// launcher handbook) and returns the best-matching pages with exact guide and
// screenshot URLs so the assistant can point a customer to them.
func (s *Service) aiToolSite(ctx context.Context, job AIJob, query string, sc aiKnowledgeScope, live bool) aiAgentToolResult {
	if !sc.sitesAllowed() {
		return aiAgentToolResult{Status: "skipped", Detail: "scope excludes sites"}
	}
	groupID := ""
	if g, ok := s.aiGroupForChat(ctx, job.AccountID, job.ChatID); ok {
		groupID = g.ID
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, COALESCE(last_sync_at,0) FROM ai_sites WHERE enabled=1 AND (group_id='' OR group_id=?) ORDER BY created_at ASC LIMIT 20`, groupID)
	if err != nil {
		return aiAgentToolResult{Status: "error", Detail: truncateAIText(sanitizeAIText(err.Error(), ""), 120)}
	}
	type siteRow struct {
		id   string
		last int64
	}
	var sites []siteRow
	for rows.Next() {
		var sr siteRow
		if rows.Scan(&sr.id, &sr.last) != nil {
			continue
		}
		sites = append(sites, sr)
	}
	rows.Close()
	refreshed, errs := 0, 0
	if live {
		now := time.Now().Unix()
		for _, sr := range sites {
			if refreshed >= 2 {
				break
			}
			if sr.last != 0 && now-sr.last <= 6*3600 {
				continue
			}
			if _, err := s.syncAISite(ctx, sr.id, false); err != nil {
				errs++
			} else {
				refreshed++
			}
		}
	}
	all := s.aiLoadSitePagesForGroup(ctx, groupID)
	qwords := aiQueryWords(query)
	var matched []ai.SitePage
	for _, p := range all {
		if len(qwords) == 0 {
			matched = append(matched, p)
			continue
		}
		words := aiWordSet(aiNormalizeForMatch(ai.SitePageHaystack(p)))
		for _, w := range qwords {
			if aiWordHit(w, words) {
				matched = append(matched, p)
				break
			}
		}
	}
	sel := ai.SelectSitePages(matched, query, 4, 6000)
	var res aiAgentToolResult
	for _, p := range sel {
		res.Docs = append(res.Docs, assistant.PromptFact{
			Kind: "site", Title: p.Title + " — " + p.URL, Content: ai.SitePageExcerpt(p, 2000),
		})
		res.DocLabels = append(res.DocLabels, p.Title+" ("+p.URL+")")
		if len(res.Excerpts) < 3 {
			res.Excerpts = append(res.Excerpts, aiTruncateRunes(ai.SitePageExcerpt(p, 1000), 240))
		}
	}
	res.Hits = len(sel)
	res.Detail = fmt.Sprintf("sites=%d pages=%d matched=%d selected=%d refreshed=%d err=%d",
		len(sites), len(all), len(matched), len(sel), refreshed, errs)
	if errs > 0 && len(sel) == 0 {
		res.Status = "error"
	}
	return res
}

func (s *Service) aiToolHistory(ctx context.Context, job AIJob, query string) aiAgentToolResult {
	rel := s.aiLoadRelatedHistory(ctx, job.AccountID, job.ChatID, job.Message.ID, query, 8, 3000)
	var res aiAgentToolResult
	res.Related = rel
	res.Hits = len(rel)
	for _, ln := range rel {
		if len(res.Excerpts) >= 3 {
			break
		}
		res.Excerpts = append(res.Excerpts, aiTruncateRunes(ln.When+" "+ln.Who+": "+ln.Text, 240))
	}
	res.Detail = fmt.Sprintf("messages=%d", len(rel))
	return res
}

func (s *Service) aiToolSentry(ctx context.Context, job AIJob, chatSet AIChatSetting) aiAgentToolResult {
	if s.sentryClient() == nil || !s.aiSentryEnabledForChat(ctx, job.AccountID, job.ChatID, chatSet.SentryEnabled) {
		return aiAgentToolResult{Status: "skipped", Detail: "disabled"}
	}
	facts := s.aiSentryPromptFacts(ctx, job.Message.Text)
	var res aiAgentToolResult
	res.Knowledge = facts
	res.Hits = len(facts)
	for _, f := range facts {
		if len(res.Excerpts) >= 2 {
			break
		}
		text := strings.TrimSpace(f.Title)
		if text != "" {
			text += ": "
		}
		text += f.Content
		res.Excerpts = append(res.Excerpts, aiTruncateRunes(text, 240))
	}
	res.Detail = fmt.Sprintf("facts=%d", len(facts))
	return res
}

func (s *Service) aiToolFortenlog(ctx context.Context, job AIJob, chatSet AIChatSetting) aiAgentToolResult {
	if s.fortenlogClient() == nil || !s.aiFortenlogEnabledForChat(ctx, job.AccountID, job.ChatID, chatSet.FortenLogEnabled) {
		return aiAgentToolResult{Status: "skipped", Detail: "disabled"}
	}
	facts := s.aiFortenlogPromptFacts(ctx, job.Message.Text)
	var res aiAgentToolResult
	res.Knowledge = facts
	res.Hits = len(facts)
	for _, f := range facts {
		if len(res.Excerpts) >= 2 {
			break
		}
		text := strings.TrimSpace(f.Title)
		if text != "" {
			text += ": "
		}
		text += f.Content
		res.Excerpts = append(res.Excerpts, aiTruncateRunes(text, 240))
	}
	res.Detail = fmt.Sprintf("facts=%d", len(facts))
	return res
}

func (s *Service) aiToolUIMap(ctx context.Context, job AIJob, query string) aiAgentToolResult {
	files := s.aiLoadPromptMemoryFiles(ctx, job.AccountID, job.ChatID)
	qwords := aiQueryWords(query)
	var res aiAgentToolResult
	matched := 0
	for _, f := range files {
		ex := aiExtractMemoryExcerpt(f.Content, qwords, 2000)
		if strings.TrimSpace(ex) == "" {
			continue
		}
		matched++
		res.Docs = append(res.Docs, assistant.PromptFact{Kind: "memory", Title: f.Title, Content: ex})
		res.DocLabels = append(res.DocLabels, f.Title)
		if len(res.Excerpts) < 3 {
			res.Excerpts = append(res.Excerpts, aiTruncateRunes(f.Title+": "+ex, 240))
		}
	}
	res.Hits = matched
	res.Detail = fmt.Sprintf("files=%d excerpts=%d", len(files), matched)
	return res
}

// aiBuildAgentNote renders the internal investigation note injected into the
// dynamic prompt suffix for the next round.
