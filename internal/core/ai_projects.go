package core

import (
	"context"
	"fmt"
	"strings"
)

// AIProject is the user-facing view of an AI project: a shared group (prompt,
// rules, scope, Sentry) plus its own isolated chats, sites, repositories,
// knowledge, memory files and test sessions.
type AIProject struct {
	AISharedGroup
	Sites             []AISite `json:"sites"`
	Repos             []AIRepo `json:"repos"`
	KnowledgeCount    int64    `json:"knowledge_count"`
	MemoryFilesCount  int64    `json:"memory_files_count"`
	TestSessionsCount int64    `json:"test_sessions_count"`
	LastActivity      int64    `json:"last_activity"`
}

// ListAIProjects returns all projects (shared groups) with their aggregates.
func (s *Service) ListAIProjects(ctx context.Context) []AIProject {
	groups := s.ListAISharedGroups(ctx)
	sites := s.ListAISites(ctx)
	repos := s.ListAIRepos(ctx)
	out := make([]AIProject, 0, len(groups))
	for _, g := range groups {
		out = append(out, s.buildAIProject(ctx, g, sites, repos))
	}
	return out
}

// GetAIProject returns one project with its aggregates.
func (s *Service) GetAIProject(ctx context.Context, id string) (AIProject, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AIProject{}, fmt.Errorf("%w: project id is required", ErrInvalidInput)
	}
	g, err := s.aiSharedGroup(ctx, id)
	if err != nil {
		return AIProject{}, err
	}
	return s.buildAIProject(ctx, g, s.ListAISites(ctx), s.ListAIRepos(ctx)), nil
}

// CreateAIProject creates an empty project.
func (s *Service) CreateAIProject(ctx context.Context, in AISharedGroup) (AIProject, error) {
	g, err := s.CreateAISharedGroup(ctx, in)
	if err != nil {
		return AIProject{}, err
	}
	return s.GetAIProject(ctx, g.ID)
}

// UpdateAIProject saves a project's name/description/prompt/scope/settings.
func (s *Service) UpdateAIProject(ctx context.Context, id string, in AISharedGroup) (AIProject, error) {
	g, err := s.UpdateAISharedGroup(ctx, id, in)
	if err != nil {
		return AIProject{}, err
	}
	return s.GetAIProject(ctx, g.ID)
}

// DeleteAIProject removes an empty project. Projects with linked chats or
// knowledge sources are refused so live support data cannot be lost by accident.
func (s *Service) DeleteAIProject(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: project id is required", ErrInvalidInput)
	}
	g, err := s.aiSharedGroup(ctx, id)
	if err != nil {
		return err
	}
	if len(g.Chats) > 0 {
		return fmt.Errorf("%w: project has linked chats; unlink them first", ErrInvalidInput)
	}
	var sites, repos int
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_sites WHERE group_id=?`, id).Scan(&sites)
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_repos WHERE group_id=?`, id).Scan(&repos)
	if sites > 0 || repos > 0 {
		return fmt.Errorf("%w: project has sites or repositories; remove them first", ErrInvalidInput)
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_memory_files WHERE scope='group' AND group_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_test_images WHERE session_id IN (SELECT id FROM ai_test_sessions WHERE project_id=?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_test_messages WHERE session_id IN (SELECT id FROM ai_test_sessions WHERE project_id=?)`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_test_sessions WHERE project_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_shared_groups WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) buildAIProject(ctx context.Context, g AISharedGroup, sites []AISite, repos []AIRepo) AIProject {
	p := AIProject{
		AISharedGroup: g,
		Sites:         []AISite{},
		Repos:         []AIRepo{},
		LastActivity:  g.UpdatedAt,
	}
	for _, site := range sites {
		if site.GroupID == g.ID {
			p.Sites = append(p.Sites, site)
			if site.UpdatedAt > p.LastActivity {
				p.LastActivity = site.UpdatedAt
			}
		}
	}
	for _, repo := range repos {
		if repo.GroupID == g.ID {
			p.Repos = append(p.Repos, repo)
			if repo.UpdatedAt > p.LastActivity {
				p.LastActivity = repo.UpdatedAt
			}
		}
	}
	if p.LastActivity == 0 {
		p.LastActivity = g.CreatedAt
	}
	for _, c := range g.Chats {
		if c.UpdatedAt > p.LastActivity {
			p.LastActivity = c.UpdatedAt
		}
	}
	p.KnowledgeCount = s.aiProjectKnowledgeCount(ctx, g.Chats)
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_memory_files WHERE scope='group' AND group_id=?`, g.ID).Scan(&p.MemoryFilesCount)
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_test_sessions WHERE project_id=?`, g.ID).Scan(&p.TestSessionsCount)
	var lastSession int64
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(updated_at),0) FROM ai_test_sessions WHERE project_id=?`, g.ID).Scan(&lastSession); err == nil && lastSession > p.LastActivity {
		p.LastActivity = lastSession
	}
	return p
}

// aiProjectKnowledgeCount counts knowledge items tied to the project's linked
// chats plus account-level (global) items for the accounts those chats use.
func (s *Service) aiProjectKnowledgeCount(ctx context.Context, chats []AISharedChat) int64 {
	var total int64
	seenAccount := map[string]bool{}
	for _, c := range chats {
		accountID := strings.TrimSpace(c.AccountID)
		chatID := strings.TrimSpace(c.ChatID)
		if accountID == "" || chatID == "" {
			continue
		}
		if !seenAccount[accountID] {
			seenAccount[accountID] = true
			var n int64
			if err := s.Store.DB.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM ai_knowledge_items WHERE account_id=? AND chat_id=''`, accountID).Scan(&n); err == nil {
				total += n
			}
		}
		var n int64
		if err := s.Store.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM ai_knowledge_items WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&n); err == nil {
			total += n
		}
	}
	return total
}

// aiGroupIDForChat returns the shared group id of a chat or "" when unlinked.
func (s *Service) aiGroupIDForChat(ctx context.Context, accountID, chatID string) string {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if accountID == "" || chatID == "" {
		return ""
	}
	var groupID string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT group_id FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&groupID); err != nil {
		return ""
	}
	return groupID
}

// aiProjectTestSessions returns test sessions bound to a project.
func (s *Service) ListAIProjectTestSessions(ctx context.Context, projectID string) ([]AITestSession, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return s.ListAITestSessions(ctx, "")
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiTestSessionCols+` FROM ai_test_sessions WHERE project_id=? ORDER BY updated_at DESC, created_at DESC LIMIT 100`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AITestSession{}
	for rows.Next() {
		st, err := scanAITestSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
