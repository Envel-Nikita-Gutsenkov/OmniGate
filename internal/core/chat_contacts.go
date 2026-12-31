package core

import (
	"context"
	"errors"
	"private-gateway/internal/adapters"
	"private-gateway/internal/policies"
	"private-gateway/internal/scheduler"
	"time"
)

func (s *Service) GetMembers(ctx context.Context, id Identity, accountID, chatID string, limit int) ([]adapters.Member, error) {
	start := time.Now()
	in := policies.Input{Operation: "chats.read_members", AccountID: accountID, ChatID: chatID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []adapters.Member
	err = s.callAdapter(ctx, accountID, "get_chat_members", func(a adapters.Adapter) error {
		m, e := a.GetChatMembers(ctx, chatID, limit)
		out = m
		return e
	})
	if err != nil {
		s.auditError(ctx, id, accountID, "chats.read_members", string(res.Decision), errorCategory(err), start)
		return nil, err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "chats.read_members", string(res.Decision), "ok", len(out), time.Since(start), "", ""))
	return out, nil
}

func (s *Service) GetContacts(ctx context.Context, id Identity, accountID string, limit int) ([]adapters.Contact, error) {
	start := time.Now()
	in := policies.Input{Operation: "contacts.list", AccountID: accountID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []adapters.Contact
	err = s.callAdapter(ctx, accountID, "get_contacts", func(a adapters.Adapter) error {
		c, e := a.GetContacts(ctx, limit)
		out = c
		return e
	})
	if err != nil {
		s.auditError(ctx, id, accountID, "contacts.list", string(res.Decision), errorCategory(err), start)
		return nil, err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "contacts.list", string(res.Decision), "ok", len(out), time.Since(start), "", ""))
	return out, nil
}

func (s *Service) GetAccountInfo(ctx context.Context, id Identity, accountID string) (adapters.AccountInfo, error) {
	start := time.Now()
	res, err := s.authorizeOrAudit(ctx, id, policies.Input{Operation: "account.info", AccountID: accountID, Now: time.Now()}, start)
	if err != nil {
		return adapters.AccountInfo{}, err
	}
	var info adapters.AccountInfo
	err = s.callAdapter(ctx, accountID, "get_account_info", func(a adapters.Adapter) error {
		i, e := a.GetAccountInfo(ctx)
		info = i
		return e
	})
	if err != nil {
		s.auditError(ctx, id, accountID, "account.info", string(res.Decision), errorCategory(err), start)
		return adapters.AccountInfo{}, err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "account.info", string(res.Decision), "ok", 1, time.Since(start), "", ""))
	return info, nil
}

func (s *Service) DownloadAttachment(ctx context.Context, id Identity, accountID, chatID, messageID, attachmentID string) ([]byte, adapters.Attachment, error) {
	start := time.Now()
	in := policies.Input{Operation: "attachments.download", AccountID: accountID, ChatID: chatID, Now: time.Now()}
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return nil, adapters.Attachment{}, err
	}
	if res.Decision == policies.CacheOnly || res.CacheMode == "cache_only" {
		return nil, adapters.Attachment{}, ErrCacheOnly
	}
	if res.Decision != policies.Allow && res.Decision != policies.AllowRedacted {
		return nil, adapters.Attachment{}, &PolicyError{Operation: "attachments.download", Result: res}
	}
	maxMB := int64(s.Cfg.Storage.AttachmentLimitMB)
	if res.Limits.MaximumAttachmentMB > 0 && int64(res.Limits.MaximumAttachmentMB) < maxMB {
		maxMB = int64(res.Limits.MaximumAttachmentMB)
	}
	if maxMB <= 0 {
		maxMB = 10
	}
	if data, att, ok := s.cachedSecretaryAttachment(ctx, accountID, chatID, messageID, attachmentID); ok {
		s.metrics.cacheHits.Add(1)
		s.Audit.Record(ctx, auditEvent(id, accountID, "attachments.download", string(res.Decision), "ok", 1, time.Since(start), "", "cache"))
		return data, att, nil
	}
	var data []byte
	var att adapters.Attachment
	err = s.callAdapter(ctx, accountID, "download_attachment", func(a adapters.Adapter) error {
		d, at, e := a.DownloadAttachment(ctx, chatID, messageID, attachmentID, maxMB<<20)
		data, att = d, at
		return e
	})
	if err != nil {
		s.auditError(ctx, id, accountID, "attachments.download", string(res.Decision), errorCategory(err), start)
		return nil, adapters.Attachment{}, err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "attachments.download", string(res.Decision), "ok", 1, time.Since(start), "", ""))
	return data, att, nil
}

func errorCategory(err error) string {
	var pe *PolicyError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &pe):
		return "policy_denied"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, adapters.ErrUnsupported):
		return "unsupported"
	case errors.Is(err, adapters.ErrNotAuthenticated):
		return "unauthenticated"
	case errors.Is(err, scheduler.ErrLocalRateLimit), errors.Is(err, scheduler.ErrCooldown):
		return "rate_limited"
	default:
		var rl *adapters.RateLimitError
		if errors.As(err, &rl) {
			return "rate_limited"
		}
		var cd *scheduler.CooldownError
		if errors.As(err, &cd) {
			return "cooldown"
		}
		return "adapter_error"
	}
}

// UnreadCounts returns unread counts for permitted chats from cache.
func (s *Service) UnreadCounts(ctx context.Context, id Identity, accountID string) (map[string]int, error) {
	start := time.Now()
	res, err := s.authorizeOrAudit(ctx, id, policies.Input{Operation: "chats.read_unread_count", AccountID: accountID, Now: time.Now()}, start)
	if err != nil {
		return nil, err
	}
	chats, _, err := s.loadCachedChats(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, c := range chats {
		if policyAllowsChat(id.Policy, c.ID) {
			out[c.ID] = c.UnreadCount
		}
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "chats.read_unread_count", string(res.Decision), "ok", len(out), time.Since(start), "", ""))
	return out, nil
}

// ListTopics derives topics from cached chat metadata.
func (s *Service) ListTopics(ctx context.Context, id Identity, accountID, chatID string) ([]map[string]string, error) {
	start := time.Now()
	res, err := s.authorizeOrAudit(ctx, id, policies.Input{Operation: "chats.read_metadata", AccountID: accountID, ChatID: chatID, Now: time.Now()}, start)
	if err != nil {
		return nil, err
	}
	chats, _, err := s.loadCachedChats(ctx, accountID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := []map[string]string{}
	for _, c := range chats {
		if c.ID == chatID && c.TopicID != "" && !seen[c.TopicID] {
			seen[c.TopicID] = true
			out = append(out, map[string]string{"id": c.TopicID, "title": c.TopicTitle})
		}
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, "chats.read_metadata", string(res.Decision), "ok", len(out), time.Since(start), "", ""))
	return out, nil
}
