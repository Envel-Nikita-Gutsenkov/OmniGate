package core

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"time"
)

const (
	aiSafeRemoteHelpRule = "Remote assistance is arranged only by a human specialist. The assistant must not ask a customer to install, download, run or open remote-access software and must not send links to it. The assistant must not promise a transfer to a specialist; when remote help is needed, escalate to the owner without telling the customer about a transfer."
	aiSafeLauncherDiag   = "If startup fails, check Settings → Performance and ask the customer for a screenshot; if download fails, ask for a screenshot of the error window."
	aiSafeLauncherURL    = "The application can be downloaded from https://example.com/."
)

// aiSanitizeKnowledge rewrites stale knowledge items that still mention retired
// remote-access tools (AnyDesk) or dead download links. It is idempotent and
// safe to run repeatedly; it returns the number of updated rows.
func (s *Service) aiSanitizeKnowledge(ctx context.Context) (int, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, kind, title, content FROM ai_knowledge_items WHERE active=1`)
	if err != nil {
		return 0, err
	}
	type item struct {
		id, kind, title, content string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.kind, &it.title, &it.content); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	updated := 0
	for _, it := range items {
		kind, title, content := it.kind, it.title, it.content
		normTitle := aiNormalizeForMatch(it.title)
		normContent := aiNormalizeForMatch(it.content)
		changed := false

		if aiMentionsRemoteTool(normTitle+" "+normContent) || strings.Contains(normContent, "anydesk") {
			switch {
			case strings.Contains(normTitle, "удаленн") && strings.Contains(normTitle, "помощ"):
				if it.kind != "rule" || it.content != aiSafeRemoteHelpRule {
					kind, title, content = "rule", it.title, aiSafeRemoteHelpRule
					changed = true
				}
			case strings.Contains(normTitle, "диагностик") || strings.Contains(normTitle, "diagnostic"):
				if it.content != aiSafeLauncherDiag {
					content = aiSafeLauncherDiag
					changed = true
				}
			default:
				if _, err := s.Store.DB.ExecContext(ctx,
					`UPDATE ai_knowledge_items SET active=0, updated_at=? WHERE id=?`, now, it.id); err != nil {
					return updated, err
				}
				updated++
				continue
			}
		}

		if strings.Contains(content, "legacy.example.com") {
			content = strings.ReplaceAll(content, "https://legacy.example.com/ru", "https://example.com/")
			content = strings.ReplaceAll(content, "http://legacy.example.com/ru", "https://example.com/")
			content = strings.ReplaceAll(content, "legacy.example.com", "example.com")
			changed = true
		}
		if rewritten, ok := aiRewriteLauncherDomains(content); ok {
			content = rewritten
			changed = true
		}
		if !changed {
			continue
		}
		if _, err := s.Store.DB.ExecContext(ctx,
			`UPDATE ai_knowledge_items SET kind=?, title=?, content=?, content_hash=?, tokens=?, updated_at=? WHERE id=?`,
			normalizeKnowledgeKind(kind), title, content, knowledgeHash(content), knowledgeTokens(content), now, it.id); err != nil {
			return updated, err
		}
		updated++
	}
	if updated > 0 {
		slog.Info("ai knowledge sanitized", "updated", updated)
	}
	return updated, nil
}

// aiLauncherDomainRE matches the retired public launcher site host with an
// optional scheme and www. prefix while preserving the path that follows.
var aiLauncherDomainRE = regexp.MustCompile(`(?i)(https?://)?(www\.)?old\.example\.com`)

// aiRewriteLauncherDomains rewrites old public launcher site links to the
// current domain, preserving scheme and path. The admin panel host
// panel.old.example.com is left intact because it is a separate service.
func aiRewriteLauncherDomains(content string) (string, bool) {
	if content == "" || !strings.Contains(strings.ToLower(content), "old.example.com") {
		return content, false
	}
	const panelSentinel = "\x00panel-host\x00"
	protected := strings.ReplaceAll(content, "panel.old.example.com", panelSentinel)
	protected = strings.ReplaceAll(protected, "PANEL.old.example.com", panelSentinel)
	out := aiLauncherDomainRE.ReplaceAllStringFunc(protected, func(match string) string {
		lower := strings.ToLower(match)
		if strings.HasPrefix(lower, "http") {
			return "https://example.com"
		}
		return "example.com"
	})
	out = strings.ReplaceAll(out, panelSentinel, "panel.old.example.com")
	return out, out != content
}

// aiNormalizeForMatch lowercases and collapses whitespace for keyword matching,
// folding Cyrillic ё to е so «Удалённая» matches «удаленн».
func aiNormalizeForMatch(s string) string {
	return strings.ReplaceAll(normalizeKnowledgeText(s), "ё", "е")
}

func aiMentionsRemoteTool(norm string) bool {
	for _, word := range []string{"anydesk", "rustdesk", "teamviewer", "anyviewer", "ammyy"} {
		if strings.Contains(norm, word) {
			return true
		}
	}
	return false
}
