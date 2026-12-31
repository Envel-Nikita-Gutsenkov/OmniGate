package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/adapters/viberlocal"
	"private-gateway/internal/policies"
)

// SendAdminMessage sends a message as the user through the personal Viber
// desktop adapter. It is intentionally restricted to admins and enforces the
// emergency switches and account state before injecting anything.
func (s *Service) SendAdminMessage(ctx context.Context, id Identity, accountID string, req OutgoingRequest) (adapters.Message, error) {
	start := time.Now()
	if !id.IsAdmin {
		return adapters.Message{}, &PolicyError{Operation: "messages.send", Result: policies.Result{Decision: policies.Deny, Reasons: []string{"admin required"}}}
	}
	op := "messages.send"
	if len(req.AttachmentData) > 0 || strings.TrimSpace(req.AttachmentName) != "" || strings.TrimSpace(req.AttachmentMime) != "" {
		op = "attachments.send"
	}
	if req.Operation != "" {
		op = req.Operation
	}
	if op != "messages.send" && op != "attachments.send" {
		return adapters.Message{}, fmt.Errorf("unsupported operation %s", op)
	}
	em := s.Emergency()
	if em.GlobalReadOnly {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"global read-only mode active"}}
		return adapters.Message{}, &PolicyError{Operation: op, Result: r}
	}
	if em.DisableOutgoing {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"outgoing operations disabled"}}
		return adapters.Message{}, &PolicyError{Operation: op, Result: r}
	}
	acc, err := s.GetAccount(ctx, accountID)
	if err != nil {
		return adapters.Message{}, err
	}
	if acc.Messenger != viberlocal.Messenger && acc.Messenger != "vk" && !isPersonalTelegramAccount(acc) && !telegramSecretaryAccountOf(acc) {
		return adapters.Message{}, fmt.Errorf("unsupported messenger %q for admin send", acc.Messenger)
	}
	if !acc.Enabled || acc.Locked {
		r := policies.Result{Decision: policies.Deny, Reasons: []string{"account disabled or locked"}}
		return adapters.Message{}, &PolicyError{Operation: op, Result: r}
	}
	if !isChatIDString(req.ChatID) {
		return adapters.Message{}, fmt.Errorf("chat not found")
	}
	if strings.TrimSpace(req.Text) == "" && len(req.AttachmentData) == 0 {
		return adapters.Message{}, fmt.Errorf("text or attachment required")
	}
	maxMB := int64(s.Cfg.Storage.AttachmentLimitMB)
	if maxMB <= 0 {
		maxMB = 10
	}
	if int64(len(req.AttachmentData)) > maxMB<<20 {
		return adapters.Message{}, fmt.Errorf("attachment exceeds size limit")
	}
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return adapters.Message{}, err
	}
	if a.AuthState() != adapters.AuthReady {
		return adapters.Message{}, adapters.ErrNotAuthenticated
	}
	if caps := a.Capabilities(); caps[op] != adapters.CapSupported {
		return adapters.Message{}, fmt.Errorf("unsupported operation %s", op)
	}
	sendCtx, err := s.secretaryChatContext(ctx, acc, strings.TrimSpace(req.ChatID))
	if err != nil {
		return adapters.Message{}, err
	}
	var msg adapters.Message
	err = s.callUpstream(sendCtx, accountID, "send_message", func() error {
		m, e := a.SendMessage(sendCtx, adapters.SendRequest{
			ChatID:         strings.TrimSpace(req.ChatID),
			Text:           req.Text,
			AttachmentName: req.AttachmentName,
			AttachmentMime: req.AttachmentMime,
			AttachmentData: req.AttachmentData,
		})
		msg = m
		return e
	})
	if err != nil {
		s.auditError(ctx, id, accountID, op, "allow", errorCategory(err), start)
		return adapters.Message{}, err
	}
	s.Audit.Record(ctx, auditEvent(id, accountID, op, "allow", "ok", 1, time.Since(start), "", "admin send chat="+req.ChatID))
	return msg, nil
}

// isChatIDString accepts a decimal chat id; Telegram group and channel ids are
// negative (for example -1001234567890), so one leading '-' is allowed.
func isChatIDString(s string) bool {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// isPersonalTelegramAccount reports whether the account is configured as a
// personal Telegram account backed by TDLib rather than the Bot API adapter.
func isPersonalTelegramAccount(acc Account) bool {
	if acc.Messenger != "telegram" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(acc.Config["tdlib"]), "true") {
		return true
	}
	return strings.TrimSpace(acc.Config["api_id"]) != ""
}

// DiscoverViberLocal probes the local machine for Viber DB, window and helpers.
func (s *Service) DiscoverViberLocal(ctx context.Context) viberlocal.Discovery {
	return viberlocal.Discover(ctx)
}

// ViberLocalStats returns dashboard statistics for the configured personal
// Viber account, or an empty Stats when no such account exists.
func (s *Service) ViberLocalStats(ctx context.Context) viberlocal.Stats {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return viberlocal.Stats{Error: err.Error()}
	}
	for _, acc := range accounts {
		if acc.Messenger == viberlocal.Messenger {
			return viberlocal.CollectStats(ctx, acc.Config)
		}
	}
	return viberlocal.Stats{}
}
