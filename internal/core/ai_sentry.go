package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"private-gateway/internal/assistant"
	"private-gateway/internal/sentry"
)

// aiSentryCache holds short-lived read-only Sentry results so that prompt
// construction never hammers the API.
type aiSentryCache struct {
	mu             sync.Mutex
	releases       []sentry.Release
	releasesAt     time.Time
	issues         []sentry.Issue
	issuesAt       time.Time
	issuesErr      string
	releasesErr    string
	lastNotifiedAt time.Time
}

var (
	sentryVersionRe  = regexp.MustCompile(`(?i)(?:exampleapp@|v)?(\d+\.\d+(?:\.\d+)?)`)
	sentryErrorWords = []string{
		"ошибк", "вылет", "крэш", "краш", "exception", "error", "crash",
		"не запускается", "не работает", "зависает", "вылетает", "лагает",
		"тормозит", "белый экран", "чёрный экран", "черный экран", "не открывается",
		"failed", "stacktrace", "stack trace", "sentry", "traceback",
	}
)

func (s *Service) sentryClient() *sentry.Client {
	if !s.Cfg.Sentry.Configured() {
		return nil
	}
	return sentry.New(sentry.Options{
		BaseURL:   s.Cfg.Sentry.APIURL,
		Org:       s.Cfg.Sentry.Org,
		Project:   s.Cfg.Sentry.Project,
		ProjectID: s.Cfg.Sentry.ProjectID,
		Region:    s.Cfg.Sentry.Region,
		Token:     s.Cfg.Sentry.AuthToken,
		Timeout:   12 * time.Second,
	})
}

// aiSentryLatestReleases returns cached releases (5 minute TTL).
func (s *Service) aiSentryLatestReleases(ctx context.Context) ([]sentry.Release, error) {
	c := s.sentryClient()
	if c == nil {
		return nil, nil
	}
	s.aiSentry.mu.Lock()
	if time.Since(s.aiSentry.releasesAt) < 5*time.Minute && s.aiSentry.releases != nil {
		out := append([]sentry.Release(nil), s.aiSentry.releases...)
		s.aiSentry.mu.Unlock()
		return out, nil
	}
	s.aiSentry.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	rels, err := c.ListReleases(cctx, 15)
	s.aiSentry.mu.Lock()
	defer s.aiSentry.mu.Unlock()
	if err != nil {
		s.aiSentry.releasesErr = sanitizeAIText(err.Error(), "")
		return nil, err
	}
	s.aiSentry.releases = rels
	s.aiSentry.releasesAt = time.Now()
	s.aiSentry.releasesErr = ""
	return append([]sentry.Release(nil), rels...), nil
}

// aiSentryIssues returns cached unresolved issues (3 minute TTL).
func (s *Service) aiSentryIssues(ctx context.Context) ([]sentry.Issue, error) {
	c := s.sentryClient()
	if c == nil {
		return nil, nil
	}
	s.aiSentry.mu.Lock()
	if time.Since(s.aiSentry.issuesAt) < 3*time.Minute && s.aiSentry.issues != nil {
		out := append([]sentry.Issue(nil), s.aiSentry.issues...)
		s.aiSentry.mu.Unlock()
		return out, nil
	}
	s.aiSentry.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	issues, err := c.ListIssues(cctx, "is:unresolved", "14d", 25)
	s.aiSentry.mu.Lock()
	defer s.aiSentry.mu.Unlock()
	if err != nil {
		s.aiSentry.issuesErr = sanitizeAIText(err.Error(), "")
		return nil, err
	}
	s.aiSentry.issues = issues
	s.aiSentry.issuesAt = time.Now()
	s.aiSentry.issuesErr = ""
	return append([]sentry.Issue(nil), issues...), nil
}

func aiSentryErrorLooking(text string) bool {
	low := strings.ToLower(text)
	for _, w := range sentryErrorWords {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

func aiSentryVersionFromMessage(text string) string {
	m := sentryVersionRe.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func aiReleaseBaseVersion(version string) string {
	v := strings.TrimSpace(version)
	if i := strings.Index(v, "@"); i >= 0 {
		v = v[i+1:]
	}
	if i := strings.IndexAny(v, "+-"); i >= 0 {
		v = v[:i]
	}
	return v
}

func aiSentryMatchScore(text string, iss sentry.Issue) int {
	words := aiQueryWords(text)
	if len(words) == 0 {
		return 0
	}
	hay := strings.ToLower(iss.Title + " " + iss.Culprit + " " + fmt.Sprint(iss.Metadata))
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

// aiSentryMatchedIssues returns the issues most related to a customer message.
func (s *Service) aiSentryMatchedIssues(ctx context.Context, text string) []sentry.Issue {
	if s.sentryClient() == nil || !aiSentryErrorLooking(text) {
		return nil
	}
	issues, err := s.aiSentryIssues(ctx)
	if err != nil || len(issues) == 0 {
		return nil
	}
	type scored struct {
		iss   sentry.Issue
		score int
	}
	sc := make([]scored, 0, len(issues))
	for _, iss := range issues {
		sc = append(sc, scored{iss: iss, score: aiSentryMatchScore(text, iss)})
	}
	// Stable sort by relevance, keeping API frequency order for ties.
	for i := 1; i < len(sc); i++ {
		for j := i; j > 0 && sc[j].score > sc[j-1].score; j-- {
			sc[j], sc[j-1] = sc[j-1], sc[j]
		}
	}
	out := []sentry.Issue{}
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

func aiSentryIssueLine(iss sentry.Issue) string {
	parts := []string{}
	label := strings.TrimSpace(iss.ShortID)
	if label == "" {
		label = iss.ID
	}
	title := strings.TrimSpace(iss.Title)
	if title == "" {
		title = "untitled"
	}
	line := label + ": " + title
	if c := strings.TrimSpace(iss.Culprit); c != "" {
		line += " (at " + c + ")"
	}
	if strings.TrimSpace(iss.Count) != "" {
		parts = append(parts, "events="+iss.Count)
	}
	if iss.UserCount > 0 {
		parts = append(parts, fmt.Sprintf("users=%d", iss.UserCount))
	}
	if l := strings.TrimSpace(iss.LastSeen); l != "" {
		parts = append(parts, "last="+l)
	}
	if len(parts) > 0 {
		line += " [" + strings.Join(parts, ", ") + "]"
	}
	return sanitizeAIText(line, "")
}

// aiSentryPromptFacts builds prompt memories from read-only Sentry data. It
// returns no facts when Sentry is not configured or unreachable, so prompt
// generation never fails because of Sentry.
func (s *Service) aiSentryPromptFacts(ctx context.Context, text string) []assistant.PromptFact {
	if s.sentryClient() == nil {
		return nil
	}
	var facts []assistant.PromptFact
	if rels, err := s.aiSentryLatestReleases(ctx); err == nil && len(rels) > 0 {
		latest := strings.TrimSpace(rels[0].Version)
		if latest != "" {
			content := "Sentry: latest launcher release is " + latest
			if d := strings.TrimSpace(rels[0].DateCreated); d != "" {
				content += " (created " + d + ")"
			}
			content += ". Latest known releases: "
			names := []string{}
			for i := 0; i < len(rels) && i < 5; i++ {
				if v := strings.TrimSpace(rels[i].Version); v != "" {
					names = append(names, v)
				}
			}
			content += strings.Join(names, ", ") + "."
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
			facts = append(facts, assistant.PromptFact{Kind: "sentry", Title: "release", Content: truncateAIText(content, 600)})
		}
	}
	if !aiSentryErrorLooking(text) {
		return facts
	}
	issues := s.aiSentryMatchedIssues(ctx, text)
	if len(issues) == 0 {
		facts = append(facts, assistant.PromptFact{Kind: "sentry", Title: "no matching issue", Content: "Sentry: no unresolved issues matched the reported problem right now."})
		return facts
	}
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		lines = append(lines, aiSentryIssueLine(iss))
	}
	content := "Sentry unresolved issues possibly related:\n- " + strings.Join(lines, "\n- ") +
		"\nSentry is read-only evidence from error reports; it may describe our side's bug. Never ask the customer for Sentry logs or tell them internal issue IDs unless helpful."
	facts = append(facts, assistant.PromptFact{Kind: "sentry", Title: "issues", Content: truncateAIText(content, 900)})

	// Pull the latest event of the best match so the reply can mention the
	// likely failing component.
	if c := s.sentryClient(); c != nil && len(issues) > 0 {
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if ev, err := c.LatestEvent(cctx, issues[0].ID); err == nil {
			if sum := sanitizeAIText(sentry.EventSummary(ev), ""); sum != "" {
				facts = append(facts, assistant.PromptFact{Kind: "sentry", Title: "latest event", Content: truncateAIText("Sentry latest event: "+sum, 500)})
			}
		}
	}
	return facts
}

// AISentryStatus returns a safe, secret-free status payload for the UI.
func (s *Service) AISentryStatus(ctx context.Context) map[string]any {
	return s.aiSentryStatus(ctx)
}

// AISentryReleases returns the recent releases as safe maps.
func (s *Service) AISentryReleases(ctx context.Context) []map[string]any {
	return s.aiSentryReleases(ctx)
}

// AISentryIssues lists issues for the admin UI (read-only GET).
func (s *Service) AISentryIssues(ctx context.Context, query, period string) ([]map[string]any, error) {
	c := s.sentryClient()
	if c == nil {
		return nil, fmt.Errorf("sentry is not configured")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	issues, err := c.ListIssues(cctx, query, period, 25)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), "sentry lookup failed"))
	}
	out := make([]map[string]any, 0, len(issues))
	for _, iss := range issues {
		out = append(out, map[string]any{
			"id":         iss.ID,
			"short_id":   iss.ShortID,
			"title":      sanitizeAIText(iss.Title, ""),
			"culprit":    sanitizeAIText(iss.Culprit, ""),
			"status":     iss.Status,
			"count":      iss.Count,
			"user_count": iss.UserCount,
			"last_seen":  iss.LastSeen,
			"permalink":  iss.Permalink,
		})
	}
	return out, nil
}

// aiSentryStatus returns a safe, secret-free status payload for the UI.
func (s *Service) aiSentryStatus(ctx context.Context) map[string]any {
	cfg := s.Cfg.Sentry
	out := map[string]any{
		"enabled":        cfg.Enabled,
		"configured":     cfg.Configured(),
		"org":            cfg.Org,
		"org_id":         cfg.OrgID,
		"project":        cfg.Project,
		"project_id":     cfg.ProjectID,
		"region":         cfg.Region,
		"api_url":        cfg.APIURL,
		"has_auth_token": strings.TrimSpace(cfg.AuthToken) != "",
		"has_dsn":        strings.TrimSpace(cfg.DSN) != "",
		"read_only":      true,
	}
	if c := s.sentryClient(); c != nil {
		if rels, err := s.aiSentryLatestReleases(ctx); err == nil && len(rels) > 0 {
			out["latest_release"] = rels[0].Version
		} else if err != nil {
			out["last_error"] = sanitizeAIText(err.Error(), "")
		}
		if issues, err := s.aiSentryIssues(ctx); err == nil {
			out["unresolved_issues"] = len(issues)
		}
	}
	s.aiSentry.mu.Lock()
	if s.aiSentry.releasesErr != "" {
		out["last_error"] = s.aiSentry.releasesErr
	}
	if s.aiSentry.issuesErr != "" {
		out["last_error"] = s.aiSentry.issuesErr
	}
	s.aiSentry.mu.Unlock()
	return out
}

// AISentryIssueDetail fetches a single issue and its latest event (read-only).
func (s *Service) AISentryIssueDetail(ctx context.Context, issueID string) (map[string]any, error) {
	return s.aiSentryIssueDetail(ctx, issueID)
}

// AISentryNotifyIssue sends a developer notification about a Sentry issue.
func (s *Service) AISentryNotifyIssue(ctx context.Context, accountID, chatID, connectionID, issueID, note string) (map[string]any, error) {
	return s.aiSentryNotifyIssue(ctx, accountID, chatID, connectionID, issueID, note)
}

// aiSentryIssueDetail fetches a single issue and its latest event (read-only).
func (s *Service) aiSentryIssueDetail(ctx context.Context, issueID string) (map[string]any, error) {
	c := s.sentryClient()
	if c == nil {
		return nil, fmt.Errorf("sentry is not configured")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	iss, err := c.GetIssue(cctx, issueID)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), "sentry lookup failed"))
	}
	resp := map[string]any{
		"id":         iss.ID,
		"short_id":   iss.ShortID,
		"title":      sanitizeAIText(iss.Title, ""),
		"culprit":    sanitizeAIText(iss.Culprit, ""),
		"status":     iss.Status,
		"count":      iss.Count,
		"user_count": iss.UserCount,
		"first_seen": iss.FirstSeen,
		"last_seen":  iss.LastSeen,
		"permalink":  iss.Permalink,
		"project":    iss.Project.Slug,
	}
	if ev, err := c.LatestEvent(cctx, issueID); err == nil {
		resp["latest_event"] = map[string]any{
			"event_id": ev["eventID"],
			"title":    sanitizeAIText(fmt.Sprint(ev["title"]), ""),
			"message":  sanitizeAIText(fmt.Sprint(ev["message"]), ""),
			"culprit":  sanitizeAIText(fmt.Sprint(ev["culprit"]), ""),
			"summary":  sanitizeAIText(sentry.EventSummary(ev), ""),
			"date":     ev["dateCreated"],
		}
		if r, ok := ev["release"].(map[string]any); ok {
			resp["latest_event"].(map[string]any)["release"] = r["version"]
		}
	}
	return resp, nil
}

// aiSentryReleases returns the cached release list with a safe shape.
func (s *Service) aiSentryReleases(ctx context.Context) []map[string]any {
	rels, err := s.aiSentryLatestReleases(ctx)
	if err != nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(rels))
	for _, r := range rels {
		out = append(out, map[string]any{
			"version":       r.Version,
			"date_created":  r.DateCreated,
			"date_released": r.DateReleased,
		})
	}
	return out
}

// aiSentryNotifyIssue sends a developer notification about a Sentry issue via
// the owner Telegram DM. When no DM channel is available the attempt is
// recorded in the event journal so it is still visible in the admin UI.
func (s *Service) aiSentryNotifyIssue(ctx context.Context, accountID, chatID, connectionID, issueID, note string) (map[string]any, error) {
	c := s.sentryClient()
	if c == nil {
		return nil, fmt.Errorf("sentry is not configured")
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var iss sentry.Issue
	if strings.TrimSpace(issueID) != "" {
		found, err := c.GetIssue(cctx, issueID)
		if err != nil {
			return nil, fmt.Errorf("%s", sanitizeAIText(err.Error(), "sentry issue lookup failed"))
		}
		iss = found
	}
	if strings.TrimSpace(connectionID) == "" && strings.TrimSpace(accountID) != "" && strings.TrimSpace(chatID) != "" {
		var conn string
		_ = s.Store.DB.QueryRowContext(ctx,
			`SELECT connection_id FROM ai_drafts WHERE account_id=? AND chat_id=? AND connection_id <> '' ORDER BY id DESC LIMIT 1`,
			accountID, chatID).Scan(&conn)
		connectionID = conn
	}
	title := "Sentry issue"
	body := "Possible problem on our side"
	if iss.ID != "" {
		label := iss.ShortID
		if label == "" {
			label = iss.ID
		}
		title = "Sentry " + label
		body = aiSentryIssueLine(iss)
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
	s.aiEvent(ctx, accountID, chatID, "sentry_notify", status, sanitizeAIText(title+": "+body, ""))
	return map[string]any{"notified": sent, "channel": via, "title": title, "issue_id": iss.ID, "short_id": iss.ShortID}, nil
}

func chatTitleOrID(ctx context.Context, s *Service, accountID, chatID string) string {
	var data string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT data_json FROM chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&data); err == nil {
		var c struct {
			Title string `json:"title"`
		}
		if json.Unmarshal([]byte(data), &c) == nil && strings.TrimSpace(c.Title) != "" {
			return c.Title
		}
	}
	return chatID
}

// aiSentryAutoNotifyOnEscalation notifies the developer when an escalated
// customer problem matches an unresolved Sentry issue.
func (s *Service) aiSentryAutoNotifyOnEscalation(ctx context.Context, d AIDraft, text string) {
	if s.sentryClient() == nil {
		return
	}
	matched := s.aiSentryMatchedIssues(ctx, text)
	if len(matched) == 0 {
		return
	}
	// Best match only, and only when it looks relevant rather than a fallback.
	if aiSentryMatchScore(text, matched[0]) == 0 {
		return
	}
	if _, err := s.aiSentryNotifyIssue(ctx, d.AccountID, d.ChatID, d.ConnectionID, matched[0].ID, d.Reason); err != nil {
		s.aiEvent(ctx, d.AccountID, d.ChatID, "sentry_notify", "warn", sanitizeAIText(err.Error(), ""))
	}
}
