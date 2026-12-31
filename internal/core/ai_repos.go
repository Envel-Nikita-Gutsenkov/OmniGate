package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"private-gateway/internal/ai"
	"strings"
	"time"
)

// AddAIRepo adds or updates a GitHub documentation source. A blank token keeps
// the previously stored encrypted token.
func (s *Service) AddAIRepo(ctx context.Context, repo, branch, token string, enabled bool) (AIRepo, error) {
	return s.AddAIRepoForGroup(ctx, repo, branch, token, enabled, "")
}

// AddAIRepoForGroup adds or updates a GitHub source assigned to a project
// (shared group). An empty groupID keeps the repo legacy/global.
func (s *Service) AddAIRepoForGroup(ctx context.Context, repo, branch, token string, enabled bool, groupID string) (AIRepo, error) {
	groupID = strings.TrimSpace(groupID)
	repo, err := ai.ValidateRepo(repo)
	if err != nil {
		return AIRepo{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	branch = strings.TrimSpace(branch)
	if len(branch) > 200 {
		return AIRepo{}, fmt.Errorf("%w: branch is too long", ErrInvalidInput)
	}
	token = strings.TrimSpace(token)
	if len(token) > 500 {
		return AIRepo{}, fmt.Errorf("%w: token is too long", ErrInvalidInput)
	}
	now := time.Now().Unix()
	var existingID, existingEnc string
	err = s.Store.DB.QueryRowContext(ctx, `SELECT id, token_enc FROM ai_repos WHERE repo=?`, repo).Scan(&existingID, &existingEnc)
	if err != nil && err != sql.ErrNoRows {
		return AIRepo{}, err
	}
	enc := existingEnc
	if token != "" {
		enc, err = s.Store.Encrypt(token)
		if err != nil {
			return AIRepo{}, err
		}
	}
	en := 0
	if enabled {
		en = 1
	}
	id := existingID
	if err == sql.ErrNoRows || id == "" {
		id = "repo-" + randomTokenHex(8)
		_, err = s.Store.DB.ExecContext(ctx,
			`INSERT INTO ai_repos(id, repo, branch, group_id, token_enc, enabled, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, repo, branch, groupID, enc, en, now, now)
	} else {
		_, err = s.Store.DB.ExecContext(ctx,
			`UPDATE ai_repos SET branch=?, group_id=?, token_enc=?, enabled=?, updated_at=? WHERE id=?`,
			branch, groupID, enc, en, now, id)
	}
	if err != nil {
		return AIRepo{}, err
	}
	repoRow, err := s.getAIRepo(ctx, id)
	if err != nil {
		return AIRepo{}, err
	}
	return repoRow, nil
}

func (s *Service) getAIRepo(ctx context.Context, id string) (AIRepo, error) {
	var r AIRepo
	var enabled int
	var enc string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT id, repo, branch, group_id, token_enc, enabled, docs_count, last_sync_at, last_error, created_at, updated_at
		 FROM ai_repos WHERE id=?`, id).Scan(&r.ID, &r.Repo, &r.Branch, &r.GroupID, &enc, &enabled, &r.DocsCount, &r.LastSyncAt, &r.LastError, &r.CreatedAt, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.Enabled = enabled == 1
	r.HasToken = enc != ""
	return r, nil
}

// ListAIRepos returns configured GitHub sources without tokens.
func (s *Service) ListAIRepos(ctx context.Context) []AIRepo {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, repo, branch, group_id, token_enc, enabled, docs_count, last_sync_at, last_error, created_at, updated_at
		 FROM ai_repos ORDER BY created_at ASC LIMIT 100`)
	if err != nil {
		return []AIRepo{}
	}
	defer rows.Close()
	out := []AIRepo{}
	for rows.Next() {
		var r AIRepo
		var enabled int
		var enc string
		if err := rows.Scan(&r.ID, &r.Repo, &r.Branch, &r.GroupID, &enc, &enabled, &r.DocsCount, &r.LastSyncAt, &r.LastError, &r.CreatedAt, &r.UpdatedAt); err != nil {
			continue
		}
		r.Enabled = enabled == 1
		r.HasToken = enc != ""
		out = append(out, r)
	}
	return out
}

// DeleteAIRepo removes a repo source and its knowledge documents.
func (s *Service) DeleteAIRepo(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM ai_repos WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_knowledge WHERE repo_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SyncAIRepo downloads documentation from GitHub and replaces stored snippets.
func (s *Service) SyncAIRepo(ctx context.Context, id string) (AIRepo, error) {
	return s.syncAIRepo(ctx, id, true)
}

// syncAIRepo implements repo synchronization. A full refresh (fetching the file
// tree and downloading UI/doc files) can legitimately take 10-15 minutes, so the
// timeout is generous; emitEvents is false when invoked from the agent stage to
// keep virtual/simulated runs free of event side effects.
func (s *Service) syncAIRepo(ctx context.Context, id string, emitEvents bool) (AIRepo, error) {
	r, err := s.getAIRepo(ctx, id)
	if err != nil {
		return r, err
	}
	var enc string
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT token_enc FROM ai_repos WHERE id=?`, id).Scan(&enc)
	token := ""
	if enc != "" {
		plain, derr := s.Store.Decrypt(enc)
		if derr != nil {
			return r, errors.New("stored GitHub token cannot be decrypted")
		}
		token = plain
	}
	sctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	docs, syncErr := ai.SyncRepo(sctx, token, r.Repo, r.Branch)
	now := time.Now().Unix()
	if syncErr != nil {
		msg := sanitizeAIText(syncErr.Error(), token)
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_repos SET last_error=?, updated_at=? WHERE id=?`, msg, now, id)
		if emitEvents {
			s.aiEvent(ctx, "", "", "repo_sync", "error", r.Repo+": "+msg)
		}
		out, _ := s.getAIRepo(ctx, id)
		return out, syncErr
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_knowledge WHERE repo_id=?`, id); err != nil {
		return r, err
	}
	for _, d := range docs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO ai_knowledge(repo_id, repo, branch, url, path, title, content, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, d.Repo, d.Branch, d.URL, d.Path, d.Title, d.Content, now); err != nil {
			return r, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE ai_repos SET docs_count=?, last_sync_at=?, last_error='', updated_at=? WHERE id=?`,
		len(docs), now, now, id); err != nil {
		return r, err
	}
	if err := tx.Commit(); err != nil {
		return r, err
	}
	if emitEvents {
		s.aiEvent(ctx, "", "", "repo_sync", "ok", fmt.Sprintf("%s: %d docs", r.Repo, len(docs)))
	}
	out, _ := s.getAIRepo(ctx, id)
	return out, nil
}

func sanitizeAIText(msg, secret string) string {
	msg = strings.TrimSpace(msg)
	secret = strings.TrimSpace(secret)
	if secret != "" {
		msg = strings.ReplaceAll(msg, secret, "***")
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func (s *Service) aiLoadKnowledge(ctx context.Context) []ai.KnowledgeDoc {
	return s.aiLoadKnowledgeForGroup(ctx, "")
}

// aiLoadKnowledgeForGroup loads repository documentation visible to a project:
// docs of repos assigned to the project plus legacy (ungrouped) repos.
func (s *Service) aiLoadKnowledgeForGroup(ctx context.Context, groupID string) []ai.KnowledgeDoc {
	groupID = strings.TrimSpace(groupID)
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT k.repo, k.branch, k.url, k.path, k.title, k.content FROM ai_knowledge k JOIN ai_repos r ON k.repo_id=r.id
		 WHERE r.enabled=1 AND (r.group_id='' OR r.group_id=?) ORDER BY k.id LIMIT 250`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var docs []ai.KnowledgeDoc
	for rows.Next() {
		var d ai.KnowledgeDoc
		if err := rows.Scan(&d.Repo, &d.Branch, &d.URL, &d.Path, &d.Title, &d.Content); err != nil {
			continue
		}
		if len(d.Content) > 6000 {
			d.Content = d.Content[:6000]
		}
		docs = append(docs, d)
	}
	return docs
}
