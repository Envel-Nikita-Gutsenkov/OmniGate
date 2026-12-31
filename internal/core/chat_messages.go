package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"private-gateway/internal/adapters"
	"private-gateway/internal/policies"
	"private-gateway/internal/scheduler"
	"sort"
	"strings"
	"time"
)

func (s *Service) saveMessages(ctx context.Context, accountID, chatID string, msgs []adapters.Message) error {
	now := time.Now().Unix()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range msgs {
		if m.ID == "" {
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES(?,?,?,?,?,?)
			 ON CONFLICT(account_id, chat_id, message_id) DO UPDATE SET date_col=excluded.date_col, data_json=excluded.data_json, fetched_at=excluded.fetched_at`,
			accountID, chatID, m.ID, m.Date, string(raw), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetMessages returns cached messages and, when authorized and permitted by
// the effective cache mode, explicitly refreshes a bounded page upstream.
func (s *Service) GetMessages(ctx context.Context, id Identity, accountID string, q MessageQuery) (MessagePage, error) {
	start := time.Now()
	if q.ChatID == "" {
		return MessagePage{}, fmt.Errorf("%w: chat_id required", ErrInvalidInput)
	}
	if q.Limit < 0 {
		return MessagePage{}, fmt.Errorf("%w: limit must be positive", ErrInvalidInput)
	}
	effPerm := policyPermission(id.Policy, q.ChatID, "messages.read")
	in := policies.Input{Operation: "messages.read", AccountID: accountID, ChatID: q.ChatID,
		DateFrom: q.DateFrom, Now: time.Now()}
	if q.Limit > 0 {
		in.MessageCount = q.Limit
	}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return MessagePage{}, err
	}
	maxAllowed := s.Cfg.Synchronization.MaxMessagesPerRequest
	if res.Limits.MessagesPerRequest > 0 && (maxAllowed == 0 || res.Limits.MessagesPerRequest < maxAllowed) {
		maxAllowed = res.Limits.MessagesPerRequest
	}
	limit := q.Limit
	if limit == 0 {
		limit = s.Cfg.Synchronization.InitialMessageLimit
		if res.Limits.MessagesPerRequest > 0 && res.Limits.MessagesPerRequest < limit {
			limit = res.Limits.MessagesPerRequest
		}
	}
	if maxAllowed > 0 && limit > maxAllowed {
		s.metrics.denied.Add(1)
		return MessagePage{}, &PolicyError{Operation: "messages.read", Result: policies.Result{Decision: policies.Deny,
			Reasons: []string{fmt.Sprintf("requested limit %d exceeds maximum %d", limit, maxAllowed)}}}
	}
	if err := s.accountExists(ctx, accountID); err != nil {
		return MessagePage{}, err
	}
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)
	canUpstream := res.Decision != policies.CacheOnly && res.CacheMode != "cache_only" &&
		freshness != "cache_only" && freshness != "offline" &&
		s.Cfg.Synchronization.Mode != "cache_only" && s.Cfg.Synchronization.Mode != "offline"
	// Historical backfill beyond default window is never automatic.
	if q.Refresh && q.DateFrom.IsZero() && q.DateTo.IsZero() && s.Cfg.Synchronization.HistoricalBackfill == false {
		// explicit refresh is still allowed; HistoricalBackfill only disables background crawling.
	}

	// Check upstream history permission only for network fetches.
	needFetch := false
	if q.Refresh && canUpstream {
		if effPerm != policies.Allow && effPerm != policies.AllowRedacted {
			return MessagePage{}, &PolicyError{Operation: "messages.read", Result: policies.Result{Decision: policies.Deny,
				Reasons: []string{"history refresh requires messages.read allow"}}}
		}
		hres, herr := s.Authorize(ctx, id, policies.Input{Operation: "chats.read_history", AccountID: accountID, ChatID: q.ChatID, Now: time.Now()})
		if herr != nil {
			return MessagePage{}, herr
		}
		if hres.Decision == policies.CacheOnly || hres.CacheMode == "cache_only" {
			canUpstream = false
		}
		needFetch = canUpstream
	} else if q.Refresh && !canUpstream {
		needFetch = false
	}

	cached, cachedAt, err := s.loadMessages(ctx, accountID, q, limit+1)
	if err != nil {
		return MessagePage{}, err
	}
	source := "cache"
	if len(cached) == 0 && canUpstream && (freshness == "cache_first" || freshness == "live") {
		needFetch = true // cache-first lazy missing fetch
	}
	if needFetch {
		allowed, wait, aerr := s.Sched.AllowManualRefresh(ctx, accountID, "messages:"+q.ChatID, s.Cfg.RefreshInterval())
		if aerr != nil {
			return MessagePage{}, aerr
		}
		if !allowed {
			s.Audit.Record(ctx, auditEvent(id, accountID, "messages.read", string(res.Decision), "throttled", 0, time.Since(start), "refresh_throttled", ""))
			return MessagePage{}, fmt.Errorf("%w: retry in %s", ErrRefreshThrottled, wait.Round(time.Second))
		}
		req := adapters.HistoryRequest{ChatID: q.ChatID, Limit: limit, BeforeID: q.BeforeID, DateFrom: q.DateFrom, DateTo: q.DateTo}
		key := "history|" + s.chatScopeKey(id, accountID, q.ChatID) + fmt.Sprintf("|%d|%s|%d|%d", limit, q.BeforeID, q.DateFrom.Unix(), q.DateTo.Unix())
		fetched, ferr := scheduler.FlightDo(s.Sched, key, func(_ context.Context) ([]adapters.Message, error) {
			var msgs []adapters.Message
			err := s.callAdapter(ctx, accountID, "get_history", func(a adapters.Adapter) error {
				m, e := a.GetHistory(ctx, req)
				msgs = m
				return e
			})
			if err != nil {
				return nil, err
			}
			for i := range msgs {
				if msgs[i].ChatID == "" {
					msgs[i].ChatID = q.ChatID
				}
				if msgs[i].AccountID == "" {
					msgs[i].AccountID = accountID
				}
			}
			if err := s.saveMessages(ctx, accountID, q.ChatID, msgs); err != nil {
				return nil, err
			}
			_ = s.Sched.MarkRefreshed(ctx, accountID, "messages:"+q.ChatID)
			return msgs, nil
		})
		if ferr != nil {
			s.auditError(ctx, id, accountID, "messages.read", string(res.Decision), errorCategory(ferr), start)
			return MessagePage{}, ferr
		}
		_ = fetched
		cached, cachedAt, err = s.loadMessages(ctx, accountID, q, limit+1)
		if err != nil {
			return MessagePage{}, err
		}
		source = "upstream"
		freshness = "live"
	} else if source == "cache" {
		s.metrics.cacheHits.Add(1)
	}
	hasMore := len(cached) > limit
	if hasMore {
		cached = cached[:limit]
	}
	// Apply redaction for AllowRedacted or explicit redaction flags.
	if res.Decision == policies.AllowRedacted || hasRedaction(res.Redaction) {
		for i := range cached {
			cached[i].Text = policies.Redact(cached[i].Text, res.Redaction)
		}
	}
	if cached == nil {
		cached = []adapters.Message{}
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "messages.read", string(res.Decision), "ok", len(cached), time.Since(start), "", ""))
	return MessagePage{Messages: cached, Freshness: freshness, Source: source, CachedAt: cachedAt, Limit: limit, HasMore: hasMore}, nil
}

func hasRedaction(r policies.Redaction) bool {
	return r.PhoneNumbers || r.EmailAddresses || r.AuthenticationCodes || r.PaymentInformation
}

// GetMessagesAcrossChats returns cached messages merged across every chat on
// the account the client may read. Chat-level policy checks, per-chat
// permission overrides and redaction are applied per conversation; denied
// chats are skipped without leaking their existence. Refresh is rejected here
// because an account-wide upstream crawl is never performed implicitly.
func (s *Service) GetMessagesAcrossChats(ctx context.Context, id Identity, accountID string, q MessageQuery, f ChatFilter) (MessagePage, error) {
	return s.messagesAcrossChats(ctx, id, accountID, q, f, "messages.read")
}

// SearchMessagesAcrossChats searches cached message text across all readable
// chats on the account.
func (s *Service) SearchMessagesAcrossChats(ctx context.Context, id Identity, accountID string, q MessageQuery, f ChatFilter) (MessagePage, error) {
	return s.messagesAcrossChats(ctx, id, accountID, q, f, "messages.search")
}

func (s *Service) messagesAcrossChats(ctx context.Context, id Identity, accountID string, q MessageQuery, f ChatFilter, operation string) (MessagePage, error) {
	start := time.Now()
	if q.ChatID != "" {
		return MessagePage{}, fmt.Errorf("%w: use chat_id-specific retrieval when chat_id is set", ErrInvalidInput)
	}
	if q.Refresh {
		return MessagePage{}, fmt.Errorf("%w: refresh requires chat_id; account-wide queries read cache only", ErrInvalidInput)
	}
	if q.BeforeID != "" {
		return MessagePage{}, fmt.Errorf("%w: before_id requires chat_id", ErrInvalidInput)
	}
	if operation == "messages.search" && strings.TrimSpace(q.Query) == "" {
		return MessagePage{}, fmt.Errorf("%w: query required", ErrInvalidInput)
	}
	in := policies.Input{Operation: operation, AccountID: accountID, DateFrom: q.DateFrom, Now: time.Now()}
	if q.Limit > 0 {
		in.MessageCount = q.Limit
	}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return MessagePage{}, err
	}
	maxAllowed := s.Cfg.Synchronization.MaxMessagesPerRequest
	if res.Limits.MessagesPerRequest > 0 && (maxAllowed == 0 || res.Limits.MessagesPerRequest < maxAllowed) {
		maxAllowed = res.Limits.MessagesPerRequest
	}
	limit := q.Limit
	if limit == 0 {
		limit = s.Cfg.Synchronization.InitialMessageLimit
		if res.Limits.MessagesPerRequest > 0 && res.Limits.MessagesPerRequest < limit {
			limit = res.Limits.MessagesPerRequest
		}
	}
	if maxAllowed > 0 && limit > maxAllowed {
		s.metrics.denied.Add(1)
		return MessagePage{}, &PolicyError{Operation: operation, Result: policies.Result{Decision: policies.Deny,
			Reasons: []string{fmt.Sprintf("requested limit %d exceeds maximum %d", limit, maxAllowed)}}}
	}
	if err := s.accountExists(ctx, accountID); err != nil {
		return MessagePage{}, err
	}
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)
	chats, cachedAt, err := s.loadCachedChats(ctx, accountID)
	if err != nil {
		return MessagePage{}, err
	}
	kindFilter := adapters.NormalizeChatKind(f.Kind)
	qLower := strings.ToLower(strings.TrimSpace(f.Query))

	type allowedChat struct {
		chat adapters.Chat
		res  policies.Result
	}
	allowed := make([]allowedChat, 0, len(chats))
	seen := map[string]bool{}
	for _, c := range chats {
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		if !policyAllowsChat(id.Policy, c.ID) {
			continue
		}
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
		if qLower != "" && !strings.Contains(strings.ToLower(c.Title), qLower) && !strings.Contains(strings.ToLower(c.Username), qLower) {
			continue
		}
		cres, cerr := s.Authorize(ctx, id, policies.Input{Operation: operation, AccountID: accountID, ChatID: c.ID, DateFrom: q.DateFrom, MessageCount: q.Limit, Now: time.Now()})
		if cerr != nil || cres.Decision == policies.Deny {
			continue
		}
		allowed = append(allowed, allowedChat{chat: c, res: cres})
	}
	sort.SliceStable(allowed, func(i, j int) bool {
		if allowed[i].chat.LastMessageDate != allowed[j].chat.LastMessageDate {
			return allowed[i].chat.LastMessageDate > allowed[j].chat.LastMessageDate
		}
		return allowed[i].chat.ID < allowed[j].chat.ID
	})
	truncated := false
	if len(allowed) > 200 {
		allowed = allowed[:200]
		truncated = true
	}
	collected := make([]adapters.Message, 0, limit)
	hasMore := false
	for _, item := range allowed {
		mq := q
		mq.ChatID = item.chat.ID
		mq.Refresh = false
		msgs, _, lerr := s.loadMessages(ctx, accountID, mq, limit+1)
		if lerr != nil {
			return MessagePage{}, lerr
		}
		if len(msgs) > limit {
			hasMore = true
			msgs = msgs[:limit]
		}
		redact := item.res.Decision == policies.AllowRedacted || hasRedaction(item.res.Redaction)
		for _, m := range msgs {
			m.AccountID = accountID
			m.ChatID = item.chat.ID
			if redact {
				m.Text = policies.Redact(m.Text, item.res.Redaction)
			}
			collected = append(collected, m)
		}
	}
	sort.SliceStable(collected, func(i, j int) bool {
		if collected[i].Date != collected[j].Date {
			return collected[i].Date > collected[j].Date
		}
		return collected[i].ID > collected[j].ID
	})
	if len(collected) > limit {
		hasMore = true
		collected = collected[:limit]
	}
	s.metrics.cacheHits.Add(1)
	s.Audit.Record(ctx, auditEvent(id, accountID, operation, string(res.Decision), "ok", len(collected), time.Since(start), "", ""))
	return MessagePage{Messages: collected, Freshness: freshness, Source: "cache", CachedAt: cachedAt, Limit: limit, HasMore: hasMore, ChatsScanned: len(allowed), Truncated: truncated}, nil
}

func policyPermission(p *policies.Policy, chatID, op string) policies.Decision {
	if p == nil {
		return policies.Deny
	}
	if chatID != "" {
		if override, ok := p.ChatPermissions[chatID]; ok {
			if od, ok := override[op]; ok {
				return od
			}
		}
	}
	d, ok := p.Permissions[op]
	if !ok {
		return policies.Deny
	}
	return d
}

func (s *Service) loadMessages(ctx context.Context, accountID string, q MessageQuery, limit int) ([]adapters.Message, int64, error) {
	if limit <= 0 {
		limit = 21
	}
	query := `SELECT data_json, fetched_at FROM messages WHERE account_id=? AND chat_id=?`
	args := []any{accountID, q.ChatID}
	if q.BeforeID != "" {
		query += ` AND (date_col, message_id) < (SELECT date_col, message_id FROM messages WHERE account_id=? AND chat_id=? AND message_id=?)`
		args = append(args, accountID, q.ChatID, q.BeforeID)
	}
	if !q.DateFrom.IsZero() {
		query += ` AND date_col >= ?`
		args = append(args, q.DateFrom.Unix())
	}
	if !q.DateTo.IsZero() {
		query += ` AND date_col <= ?`
		args = append(args, q.DateTo.Unix())
	}
	if q.Query != "" {
		query += ` AND lower(data_json) LIKE ?`
		args = append(args, "%"+strings.ToLower(q.Query)+"%")
	}
	if q.Pinned {
		query += ` AND data_json LIKE '%"pinned":true%'`
	}
	query += ` ORDER BY date_col DESC, message_id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Store.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []adapters.Message
	var maxFetched int64
	for rows.Next() {
		var raw string
		var fetched int64
		if err := rows.Scan(&raw, &fetched); err != nil {
			return nil, 0, err
		}
		var m adapters.Message
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			continue
		}
		m.AccountID = accountID
		m.ChatID = q.ChatID
		out = append(out, m)
		if fetched > maxFetched {
			maxFetched = fetched
		}
	}
	return out, maxFetched, rows.Err()
}

// SearchMessages searches cached messages (and optionally refreshes a bounded
// page upstream). Query must be non-empty.
func (s *Service) SearchMessages(ctx context.Context, id Identity, accountID string, q MessageQuery) (MessagePage, error) {
	start := time.Now()
	if q.ChatID == "" || strings.TrimSpace(q.Query) == "" {
		return MessagePage{}, fmt.Errorf("%w: chat_id and query required", ErrInvalidInput)
	}
	in := policies.Input{Operation: "messages.search", AccountID: accountID, ChatID: q.ChatID, DateFrom: q.DateFrom, Now: time.Now()}
	if q.Limit > 0 {
		in.MessageCount = q.Limit
	}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return MessagePage{}, err
	}
	if q.Limit <= 0 {
		q.Limit = s.Cfg.Synchronization.InitialMessageLimit
	}
	if res.Limits.MessagesPerRequest > 0 && q.Limit > res.Limits.MessagesPerRequest {
		return MessagePage{}, &PolicyError{Operation: "messages.search", Result: policies.Result{Decision: policies.Deny,
			Reasons: []string{"search limit exceeds policy maximum"}}}
	}
	if q.Limit > s.Cfg.Synchronization.MaxMessagesPerRequest {
		return MessagePage{}, fmt.Errorf("%w: limit too high", ErrInvalidInput)
	}
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)
	canUpstream := q.Refresh && res.Decision != policies.CacheOnly && res.CacheMode != "cache_only" &&
		freshness != "cache_only" && freshness != "offline" &&
		s.Cfg.Synchronization.Mode != "cache_only" && s.Cfg.Synchronization.Mode != "offline"
	if canUpstream {
		allowed, wait, aerr := s.Sched.AllowManualRefresh(ctx, accountID, "search:"+q.ChatID, s.Cfg.RefreshInterval())
		if aerr != nil {
			return MessagePage{}, aerr
		}
		if !allowed {
			return MessagePage{}, fmt.Errorf("%w: retry in %s", ErrRefreshThrottled, wait.Round(time.Second))
		}
		req := adapters.HistoryRequest{ChatID: q.ChatID, Limit: q.Limit, DateFrom: q.DateFrom, DateTo: q.DateTo, Query: q.Query}
		key := "search|" + s.chatScopeKey(id, accountID, q.ChatID) + "|" + q.Query + fmt.Sprintf("|%d", q.Limit)
		_, ferr := scheduler.FlightDo(s.Sched, key, func(_ context.Context) ([]adapters.Message, error) {
			var msgs []adapters.Message
			err := s.callAdapter(ctx, accountID, "search_messages", func(a adapters.Adapter) error {
				m, e := a.SearchMessages(ctx, req)
				msgs = m
				return e
			})
			if err != nil {
				return nil, err
			}
			for i := range msgs {
				if msgs[i].ChatID == "" {
					msgs[i].ChatID = q.ChatID
				}
			}
			return msgs, s.saveMessages(ctx, accountID, q.ChatID, msgs)
		})
		if ferr != nil {
			s.auditError(ctx, id, accountID, "messages.search", string(res.Decision), errorCategory(ferr), start)
			return MessagePage{}, ferr
		}
	}
	cached, cachedAt, err := s.loadMessages(ctx, accountID, q, q.Limit+1)
	if err != nil {
		return MessagePage{}, err
	}
	hasMore := len(cached) > q.Limit
	if hasMore {
		cached = cached[:q.Limit]
	}
	if res.Decision == policies.AllowRedacted || hasRedaction(res.Redaction) {
		for i := range cached {
			cached[i].Text = policies.Redact(cached[i].Text, res.Redaction)
		}
	}
	source := "cache"
	if canUpstream {
		source = "upstream"
		freshness = "live"
	}
	if cached == nil {
		cached = []adapters.Message{}
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "messages.search", string(res.Decision), "ok", len(cached), time.Since(start), "", ""))
	return MessagePage{Messages: cached, Freshness: freshness, Source: source, CachedAt: cachedAt, Limit: q.Limit, HasMore: hasMore}, nil
}

// GetMessage fetches a single cached message; refresh may fetch upstream.
func (s *Service) GetMessage(ctx context.Context, id Identity, accountID, chatID, messageID string, refresh bool) (adapters.Message, string, error) {
	start := time.Now()
	if chatID == "" || messageID == "" {
		return adapters.Message{}, "", fmt.Errorf("%w: chat_id and message_id required", ErrInvalidInput)
	}
	in := policies.Input{Operation: "messages.read", AccountID: accountID, ChatID: chatID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return adapters.Message{}, "", err
	}
	freshness := effectiveCacheMode(s.Cfg.Synchronization.Mode, res.CacheMode)
	var raw string
	err = s.Store.DB.QueryRowContext(ctx,
		`SELECT data_json FROM messages WHERE account_id=? AND chat_id=? AND message_id=?`,
		accountID, chatID, messageID).Scan(&raw)
	if err == nil {
		var m adapters.Message
		if uerr := json.Unmarshal([]byte(raw), &m); uerr == nil {
			if res.Decision == policies.AllowRedacted || hasRedaction(res.Redaction) {
				m.Text = policies.Redact(m.Text, res.Redaction)
			}
			s.metrics.cacheHits.Add(1)
			s.Audit.Record(ctx, auditEvent(id, accountID, "messages.read", string(res.Decision), "ok", 1, time.Since(start), "", ""))
			return m, freshness, nil
		}
	} else if err != sql.ErrNoRows {
		return adapters.Message{}, "", err
	}
	canUpstream := refresh && res.Decision != policies.CacheOnly && res.CacheMode != "cache_only" && freshness != "cache_only" && freshness != "offline"
	if !canUpstream {
		return adapters.Message{}, freshness, fmt.Errorf("%w: message not cached", ErrNotFound)
	}
	var m adapters.Message
	err = s.callAdapter(ctx, accountID, "get_message", func(a adapters.Adapter) error {
		got, e := a.GetMessage(ctx, chatID, messageID)
		if e != nil {
			return e
		}
		m = got
		return nil
	})
	if err != nil {
		return adapters.Message{}, "", err
	}
	if m.ChatID == "" {
		m.ChatID = chatID
	}
	if m.AccountID == "" {
		m.AccountID = accountID
	}
	_ = s.saveMessages(ctx, accountID, chatID, []adapters.Message{m})
	if res.Decision == policies.AllowRedacted || hasRedaction(res.Redaction) {
		m.Text = policies.Redact(m.Text, res.Redaction)
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "messages.read", string(res.Decision), "ok", 1, time.Since(start), "", ""))
	return m, "live", nil
}

// GetThread returns the parent message and cached replies.
func (s *Service) GetThread(ctx context.Context, id Identity, accountID, chatID, messageID string, limit int) ([]adapters.Message, string, error) {
	if chatID == "" || messageID == "" {
		return nil, "", fmt.Errorf("%w: chat_id and message_id required", ErrInvalidInput)
	}
	parent, fresh, err := s.GetMessage(ctx, id, accountID, chatID, messageID, false)
	if err != nil {
		return nil, fresh, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT data_json FROM messages WHERE account_id=? AND chat_id=? ORDER BY date_col ASC`, accountID, chatID)
	if err != nil {
		return nil, fresh, err
	}
	defer rows.Close()
	out := []adapters.Message{parent}
	for rows.Next() && len(out) < limit {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, fresh, err
		}
		var m adapters.Message
		if json.Unmarshal([]byte(raw), &m) != nil {
			continue
		}
		if m.ReplyToID == messageID || m.ID == messageID {
			if m.ID == messageID {
				continue
			}
			out = append(out, m)
		}
	}
	return out, fresh, rows.Err()
}

// MarkRead performs an explicit, policy-checked read receipt. Automatic read
// receipts remain disabled by default.
func (s *Service) MarkRead(ctx context.Context, id Identity, accountID, chatID string) error {
	start := time.Now()
	if chatID == "" {
		return fmt.Errorf("%w: chat_id required", ErrInvalidInput)
	}
	in := policies.Input{Operation: "chats.mark_read", AccountID: accountID, ChatID: chatID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return err
	}
	if res.Decision != policies.Allow && res.Decision != policies.AllowRedacted {
		return &PolicyError{Operation: "chats.mark_read", Result: res}
	}
	err = s.callAdapter(ctx, accountID, "mark_read", func(a adapters.Adapter) error { return a.MarkAsRead(ctx, chatID) })
	if err != nil {
		s.auditError(ctx, id, accountID, "chats.mark_read", string(res.Decision), errorCategory(err), start)
		return err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "chats.mark_read", string(res.Decision), "ok", 1, time.Since(start), "", ""))
	return nil
}
