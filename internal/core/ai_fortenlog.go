package core

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/assistant"
	"private-gateway/internal/fortenlog"
)

// aiFortenlogCache holds short-lived read-only FortenLog results so prompt
// construction never hammers the API. Maps are capped so a long-running
// process cannot accumulate entries for arbitrarily many projects.
type aiFortenlogCache struct {
	mu           sync.Mutex
	projects     []fortenlog.Project
	projectsAt   time.Time
	projectsErr  string
	releases     map[string]aiFortenlogReleasesEntry
	issues       map[string]aiFortenlogIssuesEntry
	lastNotified map[string]time.Time
}

type aiFortenlogReleasesEntry struct {
	releases []string
	err      string
	at       time.Time
}

type aiFortenlogIssuesEntry struct {
	issues []fortenlog.Issue
	total  int
	err    string
	at     time.Time
}

const aiFortenlogMaxCachedProjects = 8

func (s *Service) fortenlogClient() *fortenlog.Client {
	if !s.Cfg.FortenLog.Configured() {
		return nil
	}
	timeout := time.Duration(s.Cfg.FortenLog.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	return fortenlog.New(fortenlog.Options{
		BaseURL:   s.Cfg.FortenLog.BaseURL,
		Token:     s.Cfg.FortenLog.Token,
		ProjectID: s.Cfg.FortenLog.ProjectID,
		Timeout:   timeout,
	})
}

// aiFortenlogResolveProjectID prefers an explicit id, then the configured
// project, then the first accessible project.
func (s *Service) aiFortenlogResolveProjectID(ctx context.Context, projectID string) string {
	projectID = strings.TrimSpace(projectID)
	if projectID != "" {
		return projectID
	}
	if pid := strings.TrimSpace(s.Cfg.FortenLog.ProjectID); pid != "" {
		return pid
	}
	projects := s.aiFortenlogProjectsCached(ctx)
	if len(projects) > 0 {
		return projects[0].ID.String()
	}
	return ""
}

func (s *Service) aiFortenlogProjectsCached(ctx context.Context) []fortenlog.Project {
	c := s.fortenlogClient()
	if c == nil {
		return nil
	}
	s.aiFortenLog.mu.Lock()
	if time.Since(s.aiFortenLog.projectsAt) < 5*time.Minute && s.aiFortenLog.projects != nil {
		out := append([]fortenlog.Project(nil), s.aiFortenLog.projects...)
		s.aiFortenLog.mu.Unlock()
		return out
	}
	s.aiFortenLog.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	pl, err := c.ListProjects(cctx)
	s.aiFortenLog.mu.Lock()
	defer s.aiFortenLog.mu.Unlock()
	if err != nil {
		s.aiFortenLog.projectsErr = sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token)
		return nil
	}
	s.aiFortenLog.projects = pl.Projects
	s.aiFortenLog.projectsAt = time.Now()
	s.aiFortenLog.projectsErr = ""
	return append([]fortenlog.Project(nil), pl.Projects...)
}

func (s *Service) aiFortenlogReleasesCached(ctx context.Context, projectID string) ([]string, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, nil
	}
	projectID = s.aiFortenlogResolveProjectID(ctx, projectID)
	if projectID == "" {
		return nil, nil
	}
	s.aiFortenLog.mu.Lock()
	if e, ok := s.aiFortenLog.releases[projectID]; ok && time.Since(e.at) < 5*time.Minute && e.err == "" {
		out := append([]string(nil), e.releases...)
		s.aiFortenLog.mu.Unlock()
		return out, nil
	}
	s.aiFortenLog.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	rl, err := c.ListReleases(cctx, projectID)
	s.aiFortenLog.mu.Lock()
	defer s.aiFortenLog.mu.Unlock()
	if s.aiFortenLog.releases == nil {
		s.aiFortenLog.releases = map[string]aiFortenlogReleasesEntry{}
	}
	if err != nil {
		msg := sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token)
		s.aiFortenlogSetReleaseLocked(projectID, aiFortenlogReleasesEntry{err: msg, at: time.Now()})
		return nil, err
	}
	rel := append([]string(nil), rl.Releases...)
	if len(rel) > fortenlog.MaxLimit {
		rel = rel[:fortenlog.MaxLimit]
	}
	s.aiFortenlogSetReleaseLocked(projectID, aiFortenlogReleasesEntry{releases: rel, at: time.Now()})
	return rel, nil
}

func (s *Service) aiFortenlogSetReleaseLocked(projectID string, e aiFortenlogReleasesEntry) {
	if _, exists := s.aiFortenLog.releases[projectID]; !exists && len(s.aiFortenLog.releases) >= aiFortenlogMaxCachedProjects {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.aiFortenLog.releases {
			if oldestKey == "" || v.at.Before(oldest) {
				oldestKey, oldest = k, v.at
			}
		}
		if oldestKey != "" {
			delete(s.aiFortenLog.releases, oldestKey)
		}
	}
	s.aiFortenLog.releases[projectID] = e
}

func (s *Service) aiFortenlogIssuesCached(ctx context.Context, projectID string) ([]fortenlog.Issue, int, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, 0, nil
	}
	projectID = s.aiFortenlogResolveProjectID(ctx, projectID)
	if projectID == "" {
		return nil, 0, nil
	}
	s.aiFortenLog.mu.Lock()
	if e, ok := s.aiFortenLog.issues[projectID]; ok && time.Since(e.at) < 3*time.Minute && e.err == "" {
		out := append([]fortenlog.Issue(nil), e.issues...)
		s.aiFortenLog.mu.Unlock()
		return out, e.total, nil
	}
	s.aiFortenLog.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	page, err := c.ListIssues(cctx, projectID, fortenlog.IssueQuery{Status: "unhandled", Limit: 25, Sort: "last_seen"})
	s.aiFortenLog.mu.Lock()
	defer s.aiFortenLog.mu.Unlock()
	if s.aiFortenLog.issues == nil {
		s.aiFortenLog.issues = map[string]aiFortenlogIssuesEntry{}
	}
	if err != nil {
		msg := sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token)
		s.aiFortenlogSetIssuesLocked(projectID, aiFortenlogIssuesEntry{err: msg, at: time.Now()})
		return nil, 0, err
	}
	items := append([]fortenlog.Issue(nil), page.Items...)
	s.aiFortenlogSetIssuesLocked(projectID, aiFortenlogIssuesEntry{issues: items, total: page.Total, at: time.Now()})
	return items, page.Total, nil
}

func (s *Service) aiFortenlogSetIssuesLocked(projectID string, e aiFortenlogIssuesEntry) {
	if _, exists := s.aiFortenLog.issues[projectID]; !exists && len(s.aiFortenLog.issues) >= aiFortenlogMaxCachedProjects {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.aiFortenLog.issues {
			if oldestKey == "" || v.at.Before(oldest) {
				oldestKey, oldest = k, v.at
			}
		}
		if oldestKey != "" {
			delete(s.aiFortenLog.issues, oldestKey)
		}
	}
	s.aiFortenLog.issues[projectID] = e
}

// aiFortenlogLatestRelease returns the highest semantic version from the list
// rather than assuming a particular sort order.
func aiFortenlogLatestRelease(releases []string) string {
	best := ""
	var bestParts []int
	for _, raw := range releases {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		parts := fortenlogVersionParts(v)
		if best == "" || fortenlogVersionCompare(parts, bestParts) > 0 {
			best, bestParts = v, parts
		}
	}
	return best
}

func fortenlogVersionParts(v string) []int {
	v = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "v")
	if i := strings.IndexAny(v, "+-"); i >= 0 {
		v = v[:i]
	}
	out := []int{}
	for _, seg := range strings.Split(v, ".") {
		n := 0
		for _, r := range seg {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}

func fortenlogVersionCompare(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		if av != bv {
			if av > bv {
				return 1
			}
			return -1
		}
	}
	return 0
}

func aiFortenlogMatchScore(text string, iss fortenlog.Issue) int {
	words := aiQueryWords(text)
	if len(words) == 0 {
		return 0
	}
	hay := strings.ToLower(iss.Title + " " + iss.Culprit)
	score := 0
	for _, w := range words {
		if len([]rune(w)) < 4 {
			continue
		}
		if strings.Contains(hay, w) {
			score++
		}
	}
	return score
}

// aiFortenlogMatchedIssues returns the unresolved issues most related to a
// customer message.
func (s *Service) aiFortenlogMatchedIssues(ctx context.Context, text string) []fortenlog.Issue {
	if s.fortenlogClient() == nil || !aiSentryErrorLooking(text) {
		return nil
	}
	issues, _, err := s.aiFortenlogIssuesCached(ctx, "")
	if err != nil || len(issues) == 0 {
		return nil
	}
	type scored struct {
		iss   fortenlog.Issue
		score int
	}
	sc := make([]scored, 0, len(issues))
	for _, iss := range issues {
		sc = append(sc, scored{iss: iss, score: aiFortenlogMatchScore(text, iss)})
	}
	sort.SliceStable(sc, func(i, j int) bool { return sc[i].score > sc[j].score })
	out := []fortenlog.Issue{}
	for _, e := range sc {
		if e.score > 0 {
			out = append(out, e.iss)
		}
		if len(out) >= 3 {
			break
		}
	}
	if len(out) == 0 {
		for i := 0; i < len(sc) && i < 3; i++ {
			out = append(out, sc[i].iss)
		}
	}
	return out
}

func aiFortenlogIssueLine(iss fortenlog.Issue) string {
	title := strings.TrimSpace(iss.Title)
	if title == "" {
		title = "untitled"
	}
	line := iss.ID.String() + ": " + title
	if c := strings.TrimSpace(iss.Culprit); c != "" {
		line += " (at " + c + ")"
	}
	parts := []string{}
	if iss.Count > 0 {
		parts = append(parts, fmt.Sprintf("events=%d", iss.Count))
	}
	if iss.UsersAffected > 0 {
		parts = append(parts, fmt.Sprintf("users=%d", iss.UsersAffected))
	}
	if l := strings.TrimSpace(iss.LastSeen.String()); l != "" {
		parts = append(parts, "last="+l)
	}
	if len(parts) > 0 {
		line += " [" + strings.Join(parts, ", ") + "]"
	}
	return sanitizeAIText(line, "")
}

// aiFortenlogPromptFacts builds prompt memories from read-only FortenLog data.
// It returns no facts when FortenLog is not configured or unreachable, so
// prompt generation never fails because of FortenLog.
func (s *Service) aiFortenlogPromptFacts(ctx context.Context, text string) []assistant.PromptFact {
	if s.fortenlogClient() == nil {
		return nil
	}
	var facts []assistant.PromptFact
	if rels, err := s.aiFortenlogReleasesCached(ctx, ""); err == nil && len(rels) > 0 {
		latest := aiFortenlogLatestRelease(rels)
		if latest != "" {
			names := make([]string, 0, 5)
			for i := 0; i < len(rels) && i < 5; i++ {
				if v := strings.TrimSpace(rels[i]); v != "" {
					names = append(names, v)
				}
			}
			content := "FortenLog: latest known release is " + latest + ". Recent releases: " + strings.Join(names, ", ") + "."
			if cv := aiSentryVersionFromMessage(text); cv != "" {
				base := aiReleaseBaseVersion(latest)
				switch {
				case base == "":
				case cv == base:
					content += " The customer is on the latest version (" + cv + ")."
				default:
					content += " The customer mentioned version " + cv + " while the latest is " + base + " — likely outdated or a different build."
				}
			}
			facts = append(facts, assistant.PromptFact{Kind: "fortenlog", Title: "release", Content: truncateAIText(content, 600)})
		}
	}
	if !aiSentryErrorLooking(text) {
		return facts
	}
	issues := s.aiFortenlogMatchedIssues(ctx, text)
	if len(issues) == 0 {
		facts = append(facts, assistant.PromptFact{Kind: "fortenlog", Title: "no matching issue", Content: "FortenLog: no unresolved issues matched the reported problem right now."})
		return facts
	}
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		lines = append(lines, aiFortenlogIssueLine(iss))
	}
	content := "FortenLog unresolved issues possibly related:\n- " + strings.Join(lines, "\n- ") +
		"\nFortenLog is read-only evidence from crash/error reports; it may describe our side's bug. Never ask the customer for FortenLog logs or tell them internal issue IDs unless helpful."
	facts = append(facts, assistant.PromptFact{Kind: "fortenlog", Title: "issues", Content: truncateAIText(content, 900)})
	return facts
}

// fortenlogLink expands a configurable link template. Relative templates are
// resolved against fortenlog.ui_url. Only https links are returned.
func (s *Service) fortenlogLink(tmpl, projectID, issueID, eventID string) string {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		return ""
	}
	r := strings.NewReplacer(
		"{project_id}", url.PathEscape(strings.TrimSpace(projectID)),
		"{issue_id}", url.PathEscape(strings.TrimSpace(issueID)),
		"{event_id}", url.PathEscape(strings.TrimSpace(eventID)),
	)
	out := r.Replace(tmpl)
	if strings.HasPrefix(out, "/") {
		base := strings.TrimRight(strings.TrimSpace(s.Cfg.FortenLog.UIURL), "/")
		if base == "" {
			return ""
		}
		out = base + out
	}
	if !strings.HasPrefix(out, "https://") {
		return ""
	}
	return out
}

func (s *Service) fortenlogIssueLinks(projectID string, iss fortenlog.Issue) map[string]any {
	links := map[string]any{}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = iss.ProjectID.String()
	}
	if l := s.fortenlogLink(s.Cfg.FortenLog.ProjectURLTemplate, pid, "", ""); l != "" {
		links["project"] = l
	}
	if l := s.fortenlogLink(s.Cfg.FortenLog.IssueURLTemplate, pid, iss.ID.String(), ""); l != "" {
		links["issue"] = l
	}
	return links
}

func (s *Service) fortenlogIssueMap(projectID string, iss fortenlog.Issue) map[string]any {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = iss.ProjectID.String()
	}
	out := map[string]any{
		"id":                  iss.ID.String(),
		"title":               sanitizeAIText(iss.Title, ""),
		"culprit":             sanitizeAIText(iss.Culprit, ""),
		"status":              iss.Status,
		"count":               iss.Count,
		"users_affected":      iss.UsersAffected,
		"first_seen":          iss.FirstSeen.String(),
		"last_seen":           iss.LastSeen.String(),
		"is_suppressed":       iss.IsSuppressed,
		"resolved_in_version": sanitizeAIText(iss.ResolvedInVersion, ""),
		"project_id":          pid,
	}
	if links := s.fortenlogIssueLinks(pid, iss); len(links) > 0 {
		out["links"] = links
	}
	return out
}

func (s *Service) fortenlogEventMap(projectID string, ev fortenlog.Event) map[string]any {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		pid = strings.TrimSpace(s.Cfg.FortenLog.ProjectID)
	}
	out := map[string]any{
		"id":              ev.ID.String(),
		"issue_id":        ev.IssueID.String(),
		"timestamp":       ev.Timestamp.String(),
		"event_type":      sanitizeAIText(ev.EventType, ""),
		"os":              sanitizeAIText(ev.OS, ""),
		"browser":         sanitizeAIText(ev.Browser, ""),
		"region":          sanitizeAIText(ev.Region, ""),
		"release_version": sanitizeAIText(ev.ReleaseVersion, ""),
		"environment":     sanitizeAIText(ev.Environment, ""),
		"hwid":            sanitizeAIText(ev.HWID, ""),
	}
	if l := s.fortenlogLink(s.Cfg.FortenLog.EventURLTemplate, pid, ev.IssueID.String(), ev.ID.String()); l != "" {
		out["link"] = l
	}
	return out
}

// AIFortenlogStatus returns a safe, secret-free status payload for the UI.
func (s *Service) AIFortenlogStatus(ctx context.Context) map[string]any {
	return s.aiFortenlogStatus(ctx)
}

func (s *Service) aiFortenlogStatus(ctx context.Context) map[string]any {
	cfg := s.Cfg.FortenLog
	out := map[string]any{
		"enabled":               cfg.Enabled,
		"configured":            cfg.Configured(),
		"base_url":              cfg.BaseURL,
		"project_id":            cfg.ProjectID,
		"has_token":             strings.TrimSpace(cfg.Token) != "",
		"read_only":             true,
		"ui_url":                cfg.UIURL,
		"has_link_templates":    cfg.ProjectURLTemplate != "" || cfg.IssueURLTemplate != "" || cfg.EventURLTemplate != "",
		"project_link_template": cfg.ProjectURLTemplate,
		"issue_link_template":   cfg.IssueURLTemplate,
		"event_link_template":   cfg.EventURLTemplate,
	}
	if c := s.fortenlogClient(); c != nil {
		if projects := s.aiFortenlogProjectsCached(ctx); len(projects) > 0 {
			out["accessible_projects"] = len(projects)
			if strings.TrimSpace(cfg.ProjectID) == "" {
				out["resolved_project_id"] = projects[0].ID.String()
			}
		}
		pmap := map[string]string{}
		if projects := s.aiFortenlogProjectsCached(ctx); len(projects) > 0 {
			for _, p := range projects {
				if len(pmap) >= 50 {
					break
				}
				pmap[p.ID.String()] = sanitizeAIText(p.Name, "")
			}
			out["projects"] = pmap
		}
		pid := s.aiFortenlogResolveProjectID(ctx, "")
		if pid != "" {
			if rels, err := s.aiFortenlogReleasesCached(ctx, pid); err == nil && len(rels) > 0 {
				out["latest_release"] = aiFortenlogLatestRelease(rels)
				out["releases_total"] = len(rels)
			} else if err != nil {
				out["last_error"] = sanitizeAIText(err.Error(), cfg.Token)
			}
			if _, total, err := s.aiFortenlogIssuesCached(ctx, pid); err == nil {
				out["unresolved_issues"] = total
			} else if err != nil {
				out["last_error"] = sanitizeAIText(err.Error(), cfg.Token)
			}
			if l := s.fortenlogLink(cfg.ProjectURLTemplate, pid, "", ""); l != "" {
				out["project_url"] = l
			}
		}
	}
	s.aiFortenLog.mu.Lock()
	if s.aiFortenLog.projectsErr != "" {
		out["last_error"] = s.aiFortenLog.projectsErr
	}
	for _, e := range s.aiFortenLog.releases {
		if e.err != "" {
			out["last_error"] = e.err
			break
		}
	}
	for _, e := range s.aiFortenLog.issues {
		if e.err != "" {
			out["last_error"] = e.err
			break
		}
	}
	s.aiFortenLog.mu.Unlock()
	return out
}

// AIFortenlogProjects returns accessible projects with safe links.
func (s *Service) AIFortenlogProjects(ctx context.Context) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	pl, err := c.ListProjects(cctx)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	items := make([]map[string]any, 0, len(pl.Projects))
	for i, p := range pl.Projects {
		if i >= 200 {
			break
		}
		item := map[string]any{
			"id":             p.ID.String(),
			"name":           sanitizeAIText(p.Name, ""),
			"created_at":     p.CreatedAt.String(),
			"retention_days": p.RetentionDays,
		}
		if l := s.fortenlogLink(s.Cfg.FortenLog.ProjectURLTemplate, p.ID.String(), "", ""); l != "" {
			item["link"] = l
		}
		items = append(items, item)
	}
	return map[string]any{"total": pl.Total, "projects": items}, nil
}

// AIFortenlogReleases returns a bounded page of release names. FortenLog caps
// releases at 500 strings; offset/limit are applied locally to that bounded
// array so the API response stays small.
func (s *Service) AIFortenlogReleases(ctx context.Context, projectID string, limit, offset int) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rl, err := c.ListReleases(cctx, pid)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	all := rl.Releases
	if len(all) > fortenlog.MaxLimit {
		all = all[:fortenlog.MaxLimit]
	}
	total := rl.Total
	if total < len(all) {
		total = len(all)
	}
	limit = fortenlog.ClampLimit(limit)
	offset = fortenlog.ClampOffset(offset)
	if offset > len(all) {
		offset = len(all)
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	page := append([]string(nil), all[offset:end]...)
	out := map[string]any{
		"project_id": pid,
		"total":      total,
		"limit":      limit,
		"offset":     offset,
		"releases":   page,
	}
	if l := s.fortenlogLink(s.Cfg.FortenLog.ProjectURLTemplate, pid, "", ""); l != "" {
		out["project_link"] = l
	}
	return out, nil
}

// AIFortenlogIssues returns one server-side page of issues.
func (s *Service) AIFortenlogIssues(ctx context.Context, projectID string, q fortenlog.IssueQuery) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	q.Limit = fortenlog.ClampLimit(q.Limit)
	q.Offset = fortenlog.ClampOffset(q.Offset)
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	page, err := c.ListIssues(cctx, pid, q)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, it := range page.Items {
		items = append(items, s.fortenlogIssueMap(pid, it))
	}
	out := map[string]any{
		"project_id": pid,
		"total":      page.Total,
		"limit":      q.Limit,
		"offset":     q.Offset,
		"items":      items,
	}
	if l := s.fortenlogLink(s.Cfg.FortenLog.ProjectURLTemplate, pid, "", ""); l != "" {
		out["project_link"] = l
	}
	return out, nil
}

// AIFortenlogIssueDetail fetches one issue (read-only).
func (s *Service) AIFortenlogIssueDetail(ctx context.Context, projectID, issueID string) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	if strings.TrimSpace(issueID) == "" {
		return nil, fmt.Errorf("%w: issue id is required", ErrInvalidInput)
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	iss, err := c.GetIssue(cctx, pid, issueID)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	return s.fortenlogIssueMap(pid, iss), nil
}

// AIFortenlogIssueEvents returns one server-side page of events for an issue.
func (s *Service) AIFortenlogIssueEvents(ctx context.Context, projectID, issueID string, limit, offset int) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	if strings.TrimSpace(issueID) == "" {
		return nil, fmt.Errorf("%w: issue id is required", ErrInvalidInput)
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	limit = fortenlog.ClampLimit(limit)
	offset = fortenlog.ClampOffset(offset)
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	page, err := c.ListIssueEvents(cctx, pid, issueID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, ev := range page.Items {
		items = append(items, s.fortenlogEventMap(pid, ev))
	}
	return map[string]any{
		"project_id": pid,
		"issue_id":   strings.TrimSpace(issueID),
		"total":      page.Total,
		"limit":      limit,
		"offset":     offset,
		"items":      items,
	}, nil
}

// AIFortenlogEvents returns one server-side page of project events.
func (s *Service) AIFortenlogEvents(ctx context.Context, projectID string, q fortenlog.EventQuery) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	q.Limit = fortenlog.ClampLimit(q.Limit)
	q.Offset = fortenlog.ClampOffset(q.Offset)
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	page, err := c.ListEvents(cctx, pid, q)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	items := make([]map[string]any, 0, len(page.Items))
	for _, ev := range page.Items {
		items = append(items, s.fortenlogEventMap(pid, ev))
	}
	return map[string]any{
		"project_id": pid,
		"total":      page.Total,
		"limit":      q.Limit,
		"offset":     q.Offset,
		"items":      items,
	}, nil
}

// AIFortenlogEventDetail returns one event with a bounded payload preview.
func (s *Service) AIFortenlogEventDetail(ctx context.Context, projectID, issueID, eventID string) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	if strings.TrimSpace(issueID) == "" || strings.TrimSpace(eventID) == "" {
		return nil, fmt.Errorf("%w: issue and event ids are required", ErrInvalidInput)
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ev, err := c.GetEvent(cctx, pid, issueID, eventID)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	out := s.fortenlogEventMap(pid, ev.Event)
	preview := make([]string, 0, len(ev.Payload))
	for _, line := range ev.Payload {
		preview = append(preview, sanitizeAIText(line, s.Cfg.FortenLog.Token))
	}
	out["payload_preview"] = preview
	out["payload_truncated"] = ev.PayloadTruncated
	out["payload_size_original"] = ev.PayloadSizeOriginal
	out["payload_size_compressed"] = ev.PayloadSizeCompressed
	return out, nil
}

// AIFortenlogNotify sends a developer notification about a FortenLog issue.
func (s *Service) AIFortenlogNotify(ctx context.Context, accountID, chatID, connectionID, projectID, issueID, note string) (map[string]any, error) {
	c := s.fortenlogClient()
	if c == nil {
		return nil, fmt.Errorf("fortenlog is not configured")
	}
	if strings.TrimSpace(issueID) == "" {
		return nil, fmt.Errorf("%w: issue id is required", ErrInvalidInput)
	}
	pid := s.aiFortenlogResolveProjectID(ctx, projectID)
	if pid == "" {
		return nil, fmt.Errorf("fortenlog project id is required")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	iss, err := c.GetIssue(cctx, pid, issueID)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
	if strings.TrimSpace(connectionID) == "" && strings.TrimSpace(accountID) != "" && strings.TrimSpace(chatID) != "" {
		var conn string
		_ = s.Store.DB.QueryRowContext(ctx,
			`SELECT connection_id FROM ai_drafts WHERE account_id=? AND chat_id=? AND connection_id <> '' ORDER BY id DESC LIMIT 1`,
			accountID, chatID).Scan(&conn)
		connectionID = conn
	}
	title := "FortenLog issue " + iss.ID.String()
	body := aiFortenlogIssueLine(iss)
	if l := s.fortenlogLink(s.Cfg.FortenLog.IssueURLTemplate, pid, iss.ID.String(), ""); l != "" {
		body += "\n" + l
	}
	note = sanitizeAIText(note, "")
	if note != "" {
		body += "\nNote: " + truncateAIText(note, 500)
	}
	owner, ownerUsername := s.aiConnectionOwner(ctx, accountID, connectionID)
	sent := false
	via := "event"
	if owner > 0 {
		if acc, err := s.GetAccount(ctx, accountID); err == nil && secretaryAccountAllows(acc, owner, ownerUsername) {
			text := fmt.Sprintf("🐞 Developer notification — %s\nChat: %s\n\n%s", title, valueOrDash(chatTitleOrID(ctx, s, accountID, chatID)), body)
			if _, err := s.aiSendOwnerDM(ctx, accountID, owner, text, nil); err == nil {
				sent = true
				via = "telegram"
			}
		}
	}
	status := "ok"
	if !sent {
		status = "pending"
	}
	s.aiEvent(ctx, accountID, chatID, "fortenlog_notify", status, sanitizeAIText(title+": "+body, s.Cfg.FortenLog.Token))
	return map[string]any{"notified": sent, "channel": via, "title": title, "issue_id": iss.ID.String(), "project_id": pid}, nil
}

// aiFortenlogAutoNotifyOnEscalation notifies the developer when an escalated
// customer problem matches an unresolved FortenLog issue.
func (s *Service) aiFortenlogAutoNotifyOnEscalation(ctx context.Context, d AIDraft, text string) {
	if s.fortenlogClient() == nil {
		return
	}
	matched := s.aiFortenlogMatchedIssues(ctx, text)
	if len(matched) == 0 {
		return
	}
	if aiFortenlogMatchScore(text, matched[0]) == 0 {
		return
	}
	if _, err := s.AIFortenlogNotify(ctx, d.AccountID, d.ChatID, d.ConnectionID, "", matched[0].ID.String(), d.Reason); err != nil {
		s.aiEvent(ctx, d.AccountID, d.ChatID, "fortenlog_notify", "warn", sanitizeAIText(err.Error(), s.Cfg.FortenLog.Token))
	}
}
