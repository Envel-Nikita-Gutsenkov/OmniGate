package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

func normalizeMemoryScope(scope, accountID, chatID string) (string, string, string) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if scope == "" {
		if chatID != "" {
			scope = "chat"
		} else {
			scope = "global"
		}
	}
	if scope == "global" {
		return "global", "", ""
	}
	return "chat", accountID, chatID
}

// AddAIMemory stores one learned rule/fact/context item.
func (s *Service) AddAIMemory(ctx context.Context, scope, accountID, chatID, kind, content, source string) (AIMemory, error) {
	scope, accountID, chatID = normalizeMemoryScope(scope, accountID, chatID)
	content = strings.TrimSpace(content)
	if content == "" {
		return AIMemory{}, fmt.Errorf("%w: memory content is required", ErrInvalidInput)
	}
	if len(content) > 4000 {
		content = content[:4000]
	}
	if scope == "chat" && (accountID == "" || chatID == "") {
		return AIMemory{}, fmt.Errorf("%w: chat-scoped memory requires account_id and chat_id", ErrInvalidInput)
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case "rule", "preference", "fact", "context":
	default:
		kind = "context"
	}
	source = strings.TrimSpace(source)
	if source == "" {
		source = "owner"
	}
	now := time.Now().Unix()
	id := "aim-" + randomTokenHex(8)
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_memories(id, scope, account_id, chat_id, kind, content, source, active, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,1,?,?)`,
		id, scope, accountID, chatID, kind, content, source, now, now)
	if err != nil {
		return AIMemory{}, err
	}
	return AIMemory{ID: id, Scope: scope, AccountID: accountID, ChatID: chatID, Kind: kind,
		Content: content, Source: source, Active: true, CreatedAt: now, UpdatedAt: now}, nil
}

// ListAIMemories returns all memories newest first.
func (s *Service) ListAIMemories(ctx context.Context) []AIMemory {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, scope, account_id, chat_id, kind, content, source, active, created_at, updated_at
		 FROM ai_memories ORDER BY active DESC, created_at DESC LIMIT 500`)
	if err != nil {
		return []AIMemory{}
	}
	defer rows.Close()
	out := []AIMemory{}
	for rows.Next() {
		var m AIMemory
		var active int
		if err := rows.Scan(&m.ID, &m.Scope, &m.AccountID, &m.ChatID, &m.Kind, &m.Content, &m.Source, &active, &m.CreatedAt, &m.UpdatedAt); err != nil {
			continue
		}
		m.Active = active == 1
		out = append(out, m)
	}
	return out
}

// DeleteAIMemory removes one memory item.
func (s *Service) DeleteAIMemory(ctx context.Context, id string) error {
	res, err := s.Store.DB.ExecContext(ctx, `DELETE FROM ai_memories WHERE id=?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAIMemoryActive toggles whether a memory is injected into prompts.
func (s *Service) SetAIMemoryActive(ctx context.Context, id string, active bool) error {
	v := 0
	if active {
		v = 1
	}
	res, err := s.Store.DB.ExecContext(ctx, `UPDATE ai_memories SET active=?, updated_at=? WHERE id=?`, v, time.Now().Unix(), strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) aiPromptMemories(ctx context.Context, accountID, chatID string) []AIMemory {
	_, refs := s.aiSharedContext(ctx, accountID, chatID)
	const cols = `id, scope, account_id, chat_id, kind, content, source, active, created_at, updated_at`
	seen := map[string]bool{}
	var out []AIMemory
	scan := func(rows *sql.Rows) {
		defer rows.Close()
		for rows.Next() {
			var m AIMemory
			var active int
			if err := rows.Scan(&m.ID, &m.Scope, &m.AccountID, &m.ChatID, &m.Kind, &m.Content, &m.Source, &active, &m.CreatedAt, &m.UpdatedAt); err != nil {
				continue
			}
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			m.Active = active == 1
			out = append(out, m)
		}
	}
	for _, ref := range refs {
		if ref.AccountID == "" || ref.ChatID == "" {
			continue
		}
		if len(out) >= 100 {
			break
		}
		rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT `+cols+` FROM ai_memories
			 WHERE active=1 AND scope='chat' AND account_id=? AND chat_id=? ORDER BY created_at ASC LIMIT 100`,
			ref.AccountID, ref.ChatID)
		if err == nil {
			scan(rows)
		}
	}
	if len(out) < 100 {
		rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT `+cols+` FROM ai_memories
			 WHERE active=1 AND scope='global' ORDER BY created_at ASC LIMIT 100`)
		if err == nil {
			scan(rows)
		}
	}
	return out
}
