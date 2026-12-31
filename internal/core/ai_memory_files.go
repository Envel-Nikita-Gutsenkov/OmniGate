package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type AIMemoryFile struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Scope     string `json:"scope"`
	AccountID string `json:"account_id,omitempty"`
	ChatID    string `json:"chat_id,omitempty"`
	GroupID   string `json:"group_id,omitempty"`
	Active    bool   `json:"active"`
	Source    string `json:"source"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

var aiMemoryFileScopes = map[string]bool{"global": true, "chat": true, "group": true}

func normalizeMemoryFileScope(scope, accountID, chatID, groupID string) (string, string, string, string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	accountID, chatID, groupID = strings.TrimSpace(accountID), strings.TrimSpace(chatID), strings.TrimSpace(groupID)
	if scope == "" {
		switch {
		case groupID != "":
			scope = "group"
		case chatID != "":
			scope = "chat"
		default:
			scope = "global"
		}
	}
	if !aiMemoryFileScopes[scope] {
		return "", "", "", "", fmt.Errorf("%w: scope must be global, chat or group", ErrInvalidInput)
	}
	switch scope {
	case "global":
		return scope, "", "", "", nil
	case "chat":
		if accountID == "" || chatID == "" {
			return "", "", "", "", fmt.Errorf("%w: chat scope requires account_id and chat_id", ErrInvalidInput)
		}
		return scope, accountID, chatID, "", nil
	default:
		if groupID == "" {
			return "", "", "", "", fmt.Errorf("%w: group scope requires group_id", ErrInvalidInput)
		}
		return scope, "", "", groupID, nil
	}
}

const aiMemoryFileCols = `id, title, content, scope, account_id, chat_id, group_id, active, source, created_at, updated_at`

func scanAIMemoryFile(row interface{ Scan(...any) error }) (AIMemoryFile, error) {
	var f AIMemoryFile
	var active int
	if err := row.Scan(&f.ID, &f.Title, &f.Content, &f.Scope, &f.AccountID, &f.ChatID, &f.GroupID, &active, &f.Source, &f.CreatedAt, &f.UpdatedAt); err != nil {
		return f, err
	}
	f.Active = active == 1
	return f, nil
}

// ListAIMemoryFiles returns every memory file, active first.
func (s *Service) ListAIMemoryFiles(ctx context.Context) []AIMemoryFile {
	out := []AIMemoryFile{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiMemoryFileCols+` FROM ai_memory_files ORDER BY active DESC, scope ASC, updated_at DESC LIMIT 500`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if f, err := scanAIMemoryFile(rows); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// CreateAIMemoryFile validates and inserts a memory file.
func (s *Service) CreateAIMemoryFile(ctx context.Context, in AIMemoryFile) (AIMemoryFile, error) {
	title := truncateAIText(strings.TrimSpace(in.Title), 200)
	content := strings.TrimSpace(in.Content)
	if title == "" {
		title = "Memory file"
	}
	if content == "" {
		return AIMemoryFile{}, fmt.Errorf("%w: content is required", ErrInvalidInput)
	}
	if len(content) > 20000 {
		content = content[:20000]
	}
	scope, accountID, chatID, groupID, err := normalizeMemoryFileScope(in.Scope, in.AccountID, in.ChatID, in.GroupID)
	if err != nil {
		return AIMemoryFile{}, err
	}
	if scope == "group" {
		var exists int
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT 1 FROM ai_shared_groups WHERE id=?`, groupID).Scan(&exists); err != nil {
			return AIMemoryFile{}, fmt.Errorf("%w: shared group not found", ErrInvalidInput)
		}
	}
	source := strings.ToLower(strings.TrimSpace(in.Source))
	if source == "" {
		source = "owner"
	}
	now := time.Now().Unix()
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = "aimf-" + randomTokenHex(8)
	}
	// New files are active immediately; they can be toggled off afterwards.
	active := 1
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_memory_files(id, title, content, scope, account_id, chat_id, group_id, active, source, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, title, content, scope, accountID, chatID, groupID, active, source, now, now)
	if err != nil {
		return AIMemoryFile{}, err
	}
	return AIMemoryFile{ID: id, Title: title, Content: content, Scope: scope, AccountID: accountID, ChatID: chatID,
		GroupID: groupID, Active: active == 1, Source: source, CreatedAt: now, UpdatedAt: now}, nil
}

// UpdateAIMemoryFile replaces the editable fields of a memory file.
func (s *Service) UpdateAIMemoryFile(ctx context.Context, in AIMemoryFile) (AIMemoryFile, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return AIMemoryFile{}, fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	cur, err := s.aiGetMemoryFile(ctx, id)
	if err != nil {
		return AIMemoryFile{}, err
	}
	title := truncateAIText(strings.TrimSpace(in.Title), 200)
	if title == "" {
		title = cur.Title
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return AIMemoryFile{}, fmt.Errorf("%w: content is required", ErrInvalidInput)
	}
	if len(content) > 20000 {
		content = content[:20000]
	}
	scopeIn := in.Scope
	if strings.TrimSpace(scopeIn) == "" {
		scopeIn = cur.Scope
	}
	accountIn, chatIn, groupIn := in.AccountID, in.ChatID, in.GroupID
	if strings.TrimSpace(accountIn) == "" && strings.TrimSpace(chatIn) == "" && strings.TrimSpace(groupIn) == "" {
		accountIn, chatIn, groupIn = cur.AccountID, cur.ChatID, cur.GroupID
	}
	scope, accountID, chatID, groupID, err := normalizeMemoryFileScope(scopeIn, accountIn, chatIn, groupIn)
	if err != nil {
		return AIMemoryFile{}, err
	}
	if scope == "group" {
		var exists int
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT 1 FROM ai_shared_groups WHERE id=?`, groupID).Scan(&exists); err != nil {
			return AIMemoryFile{}, fmt.Errorf("%w: shared group not found", ErrInvalidInput)
		}
	}
	now := time.Now().Unix()
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE ai_memory_files SET title=?, content=?, scope=?, account_id=?, chat_id=?, group_id=?, updated_at=? WHERE id=?`,
		title, content, scope, accountID, chatID, groupID, now, id)
	if err != nil {
		return AIMemoryFile{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AIMemoryFile{}, ErrNotFound
	}
	return s.aiGetMemoryFile(ctx, id)
}

func (s *Service) aiGetMemoryFile(ctx context.Context, id string) (AIMemoryFile, error) {
	f, err := scanAIMemoryFile(s.Store.DB.QueryRowContext(ctx,
		`SELECT `+aiMemoryFileCols+` FROM ai_memory_files WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return f, ErrNotFound
	}
	return f, err
}

// DeleteAIMemoryFile removes a memory file.
func (s *Service) DeleteAIMemoryFile(ctx context.Context, id string) error {
	res, err := s.Store.DB.ExecContext(ctx, `DELETE FROM ai_memory_files WHERE id=?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAIMemoryFileActive toggles injection of a memory file.
func (s *Service) SetAIMemoryFileActive(ctx context.Context, id string, active bool) (AIMemoryFile, error) {
	v := 0
	if active {
		v = 1
	}
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE ai_memory_files SET active=?, updated_at=? WHERE id=?`, v, time.Now().Unix(), strings.TrimSpace(id))
	if err != nil {
		return AIMemoryFile{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AIMemoryFile{}, ErrNotFound
	}
	return s.aiGetMemoryFile(ctx, strings.TrimSpace(id))
}

// aiLoadPromptMemoryFiles returns active memory files applicable to the chat:
// global, chat-scoped and group-scoped files of the chat's shared group.
func (s *Service) aiLoadPromptMemoryFiles(ctx context.Context, accountID, chatID string) []AIMemoryFile {
	groupID, _ := s.aiSharedContext(ctx, accountID, chatID)
	var out []AIMemoryFile
	seen := map[string]bool{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiMemoryFileCols+` FROM ai_memory_files
		 WHERE active=1 AND (scope='global'
		   OR (scope='chat' AND account_id=? AND chat_id=?)
		   OR (scope='group' AND group_id=? AND group_id<>''))
		 ORDER BY CASE scope WHEN 'chat' THEN 0 WHEN 'group' THEN 1 ELSE 2 END, updated_at DESC LIMIT 100`,
		strings.TrimSpace(accountID), strings.TrimSpace(chatID), groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanAIMemoryFile(rows)
		if err != nil || seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		out = append(out, f)
	}
	return out
}

// aiSentryActiveFor reports whether Sentry evidence may be injected for a
// chat: the chat flag and (when linked) the shared group flag must both allow it.
