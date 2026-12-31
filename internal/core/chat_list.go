package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"private-gateway/internal/adapters"
	"private-gateway/internal/policies"
	"private-gateway/internal/scheduler"
	"sort"
	"strings"
	"time"
)

func (s *Service) chatScopeKey(id Identity, accountID, chatID string) string {
	// Scope includes identity permissions relevant to dedupe so results are
	// never shared between differently authorized clients.
	sb := strings.Builder{}
	sb.WriteString(id.ID)
	sb.WriteByte('|')
	sb.WriteString(accountID)
	sb.WriteByte('|')
	sb.WriteString(chatID)
	if id.Policy != nil {
		sb.WriteByte('|')
		sb.WriteString(string(id.Policy.CacheMode))
		if len(id.Policy.AllowedChats) > 0 {
			sb.WriteByte('|')
			sb.WriteString(strings.Join(id.Policy.AllowedChats, ","))
		}
	}
	return sb.String()
}

func policyAllowsChat(p *policies.Policy, chatID string) bool {
	if p == nil || !p.Enabled {
		return false
	}
	for _, d := range p.DeniedChats {
		if d == chatID {
			return false
		}
	}
	if len(p.AllowedChats) > 0 {
		found := false
		for _, a := range p.AllowedChats {
			if a == chatID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if override, ok := p.ChatPermissions[chatID]; ok {
		if d, ok := override["chats.list"]; ok && d == policies.Deny {
			return false
		}
		if d, ok := override["chats.read_metadata"]; ok && d == policies.Deny {
			return false
		}
	}
	return true
}

// ListChats returns cached conversation metadata. Upstream listing happens
// only on explicit refresh and never in cache_only/offline modes.
func (s *Service) ListChats(ctx context.Context, id Identity, accountID string, limit, offset int, refresh bool) (ChatPage, error) {
	return s.listChatsFiltered(ctx, id, accountID, limit, offset, refresh, "chats.list", ChatFilter{})
}

// ListChatsFiltered returns cached conversations narrowed by ChatFilter.
func (s *Service) ListChatsFiltered(ctx context.Context, id Identity, accountID string, limit, offset int, refresh bool, f ChatFilter) (ChatPage, error) {
	return s.listChatsFiltered(ctx, id, accountID, limit, offset, refresh, "chats.list", f)
}

func (s *Service) listChatsFiltered(ctx context.Context, id Identity, accountID string, limit, offset int, refresh bool, operation string, f ChatFilter) (ChatPage, error) {
	start := time.Now()
	in := policies.Input{Operation: operation, AccountID: accountID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return ChatPage{}, err
	}
	query := strings.TrimSpace(f.Query)
	if operation == "chats.search" && query == "" {
		return ChatPage{}, fmt.Errorf("%w: query required", ErrInvalidInput)
	}
	if err := s.accountExists(ctx, accountID); err != nil {
		return ChatPage{}, err
	}
	if limit <= 0 {
		if operation == "chats.search" {
			limit = 20
		} else {
			limit = s.Cfg.Synchronization.InitialChatLimit
		}
	}
	maxLimit := 100
	if operation == "chats.search" {
		maxLimit = 50
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	source := "cache"
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)

	allowUpstream := refresh && res.Decision != policies.CacheOnly &&
		res.CacheMode != "cache_only" && freshness != "cache_only" && freshness != "offline" &&
		s.Cfg.Synchronization.Mode != "cache_only" && s.Cfg.Synchronization.Mode != "offline"

	if allowUpstream {
		allowed, wait, aerr := s.Sched.AllowManualRefresh(ctx, accountID, "chats", s.Cfg.RefreshInterval())
		if aerr != nil {
			return ChatPage{}, aerr
		}
		if !allowed {
			s.Audit.Record(ctx, auditEvent(id, accountID, operation, string(res.Decision), "throttled", 0, time.Since(start), "refresh_throttled", ""))
			return ChatPage{}, fmt.Errorf("%w: retry in %s", ErrRefreshThrottled, wait.Round(time.Second))
		}
		key := "chats|" + s.chatScopeKey(id, accountID, "")
		fetched, ferr := scheduler.FlightDo(s.Sched, key, func(_ context.Context) ([]adapters.Chat, error) {
			var chats []adapters.Chat
			err := s.callAdapter(ctx, accountID, "chats.list", func(a adapters.Adapter) error {
				c, e := a.ListChats(ctx, limit, offset)
				chats = c
				return e
			})
			if err != nil {
				return nil, err
			}
			if err := s.saveChats(ctx, accountID, chats); err != nil {
				return nil, err
			}
			_ = s.Sched.MarkRefreshed(ctx, accountID, "chats")
			return chats, nil
		})
		if ferr != nil {
			s.auditError(ctx, id, accountID, operation, string(res.Decision), errorCategory(ferr), start)
			return ChatPage{}, ferr
		}
		_ = fetched
		source = "upstream"
		freshness = "live"
	} else {
		if refresh && (res.Decision == policies.CacheOnly || res.CacheMode == "cache_only" || freshness == "offline" || freshness == "cache_only") {
			source = "cache"
			freshness = "cache_only"
		}
	}

	chats, cachedAt, err := s.loadCachedChats(ctx, accountID)
	if err != nil {
		return ChatPage{}, err
	}
	kindFilter := adapters.NormalizeChatKind(f.Kind)
	q := strings.ToLower(query)
	filtered := make([]adapters.Chat, 0, len(chats))
	for _, c := range chats {
		if !policyAllowsChat(id.Policy, c.ID) {
			continue
		}
		c.AccountID = accountID
		c.Messenger = s.messengerOf(ctx, accountID)
		c.AccessAllowed = true
		c.RefreshDerived()
		if kindFilter != "" && c.Kind != kindFilter {
			continue
		}
		if f.ExcludeArchived && c.Archived {
			continue
		}
		if f.UnreadOnly && c.UnreadCount <= 0 {
			continue
		}
		if f.PinnedOnly && !c.Pinned {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Title), q) && !strings.Contains(strings.ToLower(c.Username), q) {
			continue
		}
		filtered = append(filtered, c)
	}
	// Stable pagination by last message date desc, then id.
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].LastMessageDate != filtered[j].LastMessageDate {
			return filtered[i].LastMessageDate > filtered[j].LastMessageDate
		}
		return filtered[i].ID < filtered[j].ID
	})
	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := append([]adapters.Chat(nil), filtered[offset:end]...)
	if source == "cache" {
		s.metrics.cacheHits.Add(1)
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, operation, string(res.Decision), "ok", len(page), time.Since(start), "", ""))
	return ChatPage{Chats: page, Freshness: freshness, Source: source, CachedAt: cachedAt, Limit: limit, Offset: offset, Total: total, HasMore: end < total || (source == "cache" && total == 0)}, nil
}

func (s *Service) messengerOf(ctx context.Context, accountID string) string {
	var m string
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT messenger FROM accounts WHERE id=?`, accountID).Scan(&m)
	return m
}

// DeleteCachedChat removes locally cached messages, chat metadata and cached
// secretary media for one chat. It never deletes anything in the messenger;
// upstream chats may reappear after a refresh. Returns deleted message count.
func (s *Service) DeleteCachedChat(ctx context.Context, accountID, chatID string) (int64, error) {
	accountID = strings.TrimSpace(accountID)
	chatID = strings.TrimSpace(chatID)
	if accountID == "" || chatID == "" {
		return 0, fmt.Errorf("%w: account_id and chat_id required", ErrInvalidInput)
	}
	if err := s.accountExists(ctx, accountID); err != nil {
		return 0, err
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE account_id=? AND chat_id=?`, accountID, chatID)
	if err != nil {
		return 0, err
	}
	deleted, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chats WHERE account_id=? AND chat_id=?`, accountID, chatID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	_ = os.RemoveAll(s.secretaryMediaChatDir(accountID, chatID))
	return deleted, nil
}

func (s *Service) saveChats(ctx context.Context, accountID string, chats []adapters.Chat) error {
	now := time.Now().Unix()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range chats {
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO chats(account_id, chat_id, data_json, updated_at, last_sync) VALUES(?,?,?,?,?)
			 ON CONFLICT(account_id, chat_id) DO UPDATE SET data_json=excluded.data_json, updated_at=excluded.updated_at, last_sync=excluded.last_sync`,
			accountID, c.ID, string(raw), now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) loadCachedChats(ctx context.Context, accountID string) ([]adapters.Chat, int64, error) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT data_json, updated_at FROM chats WHERE account_id=?`, accountID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []adapters.Chat
	var maxUpdated int64
	for rows.Next() {
		var raw string
		var updated int64
		if err := rows.Scan(&raw, &updated); err != nil {
			return nil, 0, err
		}
		var c adapters.Chat
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			continue
		}
		out = append(out, c)
		if updated > maxUpdated {
			maxUpdated = updated
		}
	}
	return out, maxUpdated, rows.Err()
}

func (s *Service) getCachedChat(ctx context.Context, accountID, chatID string) (adapters.Chat, bool, error) {
	var raw string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT data_json FROM chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&raw)
	if err == sql.ErrNoRows {
		return adapters.Chat{}, false, nil
	}
	if err != nil {
		return adapters.Chat{}, false, err
	}
	var c adapters.Chat
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return adapters.Chat{}, false, nil
	}
	return c, true, nil
}

// GetChat returns one cached conversation; refresh fetches metadata on demand.
func (s *Service) GetChat(ctx context.Context, id Identity, accountID, chatID string, refresh bool) (adapters.Chat, string, error) {
	start := time.Now()
	if chatID == "" {
		return adapters.Chat{}, "", fmt.Errorf("%w: chat_id required", ErrInvalidInput)
	}
	in := policies.Input{Operation: "chats.read_metadata", AccountID: accountID, ChatID: chatID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return adapters.Chat{}, "", err
	}
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)
	allowUpstream := refresh && res.Decision != policies.CacheOnly && freshness != "cache_only" && freshness != "offline"
	if allowUpstream {
		allowed, wait, aerr := s.Sched.AllowManualRefresh(ctx, accountID, "chat:"+chatID, s.Cfg.RefreshInterval())
		if aerr != nil {
			return adapters.Chat{}, "", aerr
		}
		if !allowed {
			return adapters.Chat{}, "", fmt.Errorf("%w: retry in %s", ErrRefreshThrottled, wait.Round(time.Second))
		}
		var fetched adapters.Chat
		err := s.callAdapter(ctx, accountID, "get_chat", func(a adapters.Adapter) error {
			c, e := a.GetChat(ctx, chatID)
			if e != nil {
				return e
			}
			fetched = c
			return nil
		})
		if err != nil {
			s.auditError(ctx, id, accountID, "chats.read_metadata", string(res.Decision), errorCategory(err), start)
			return adapters.Chat{}, "", err
		}
		if err := s.saveChats(ctx, accountID, []adapters.Chat{fetched}); err != nil {
			return adapters.Chat{}, "", err
		}
		_ = s.Sched.MarkRefreshed(ctx, accountID, "chat:"+chatID)
		fetched.AccountID = accountID
		fetched.Messenger = s.messengerOf(ctx, accountID)
		fetched.AccessAllowed = true
		fetched.RefreshDerived()
		s.Audit.Record(ctx, auditEvent(id, accountID, "chats.read_metadata", string(res.Decision), "ok", 1, time.Since(start), "", ""))
		return fetched, "live", nil
	}
	c, ok, err := s.getCachedChat(ctx, accountID, chatID)
	if err != nil {
		return adapters.Chat{}, "", err
	}
	if !ok {
		return adapters.Chat{}, freshness, fmt.Errorf("%w: chat not cached", ErrNotFound)
	}
	c.AccountID = accountID
	c.Messenger = s.messengerOf(ctx, accountID)
	c.AccessAllowed = true
	c.RefreshDerived()
	s.metrics.cacheHits.Add(1)
	s.Audit.Record(ctx, auditEvent(id, accountID, "chats.read_metadata", string(res.Decision), "ok", 1, time.Since(start), "", ""))
	return c, freshness, nil
}

// SearchChats searches cached chat titles; explicit refresh can list the next
// upstream page, but no full traversal is ever initiated.
func (s *Service) SearchChats(ctx context.Context, id Identity, accountID, query string, limit int, refresh bool) (ChatPage, error) {
	return s.SearchChatsFiltered(ctx, id, accountID, query, limit, refresh, ChatFilter{})
}

// SearchChatsFiltered searches cached chats and applies additional filters.
func (s *Service) SearchChatsFiltered(ctx context.Context, id Identity, accountID, query string, limit int, refresh bool, f ChatFilter) (ChatPage, error) {
	f.Query = query
	return s.listChatsFiltered(ctx, id, accountID, limit, 0, refresh, "chats.search", f)
}
