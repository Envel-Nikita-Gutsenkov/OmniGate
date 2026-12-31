package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

func (s *Service) aiOwnerMessenger(accountID string) adapters.SecretaryOwnerMessenger {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return nil
	}
	m, _ := a.(adapters.SecretaryOwnerMessenger)
	return m
}

func (s *Service) aiConnectionOwner(ctx context.Context, accountID, connectionID string) (int64, string) {
	if connectionID == "" {
		return 0, ""
	}
	var owner int64
	var username string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT owner_user_id, COALESCE(username,'') FROM secretary_connections WHERE account_id=? AND connection_id=?`,
		accountID, connectionID).Scan(&owner, &username); err != nil {
		return 0, ""
	}
	return owner, username
}

// aiOwnerNotifyTarget finds a Telegram-capable owner DM for a draft. Chats in
// a shared memory group often have no connection of their own (for example a
// VK support chat); in that case route the notification to an owner connected
// to any linked chat of the same group.
func (s *Service) aiOwnerNotifyTarget(ctx context.Context, accountID, chatID, connectionID string) (string, int64, string) {
	try := func(accID, connID string) (string, int64, string) {
		if strings.TrimSpace(accID) == "" || strings.TrimSpace(connID) == "" {
			return "", 0, ""
		}
		owner, username := s.aiConnectionOwner(ctx, accID, connID)
		if owner <= 0 || s.aiOwnerMessenger(accID) == nil {
			return "", 0, ""
		}
		acc, err := s.GetAccount(ctx, accID)
		if err != nil || !secretaryAccountAllows(acc, owner, username) {
			return "", 0, ""
		}
		return accID, owner, username
	}
	if accID, owner, username := try(accountID, connectionID); owner > 0 {
		return accID, owner, username
	}
	if strings.TrimSpace(chatID) != "" {
		if connID, _ := s.aiChatConnectionID(ctx, accountID, chatID); connID != "" {
			if accID, owner, username := try(accountID, connID); owner > 0 {
				return accID, owner, username
			}
		}
	}
	group, ok := s.aiGroupForChat(ctx, accountID, chatID)
	if !ok || strings.TrimSpace(group.ID) == "" {
		return "", 0, ""
	}
	groupID := group.ID
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT c.account_id, c.chat_id, sc.connection_id
		   FROM ai_shared_chats c
		   JOIN secretary_connections sc
		     ON sc.account_id=c.account_id AND sc.chat_id=c.chat_id
		  WHERE c.group_id=? AND sc.owner_user_id>0
		  ORDER BY c.created_at ASC`, groupID)
	if err != nil {
		return "", 0, ""
	}
	defer rows.Close()
	for rows.Next() {
		var accID, cid, connID string
		if rows.Scan(&accID, &cid, &connID) != nil || (accID == accountID && cid == chatID) {
			continue
		}
		if accID2, owner, username := try(accID, connID); owner > 0 {
			return accID2, owner, username
		}
	}
	return "", 0, ""
}

// aiChatConnectionID looks up the secretary connection that covers a chat.
func (s *Service) aiChatConnectionID(ctx context.Context, accountID, chatID string) (string, string) {
	var connID, username string
	var owner int64
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT connection_id, owner_user_id, COALESCE(username,'')
		   FROM secretary_connections
		  WHERE account_id=? AND chat_id=? AND owner_user_id>0
		  ORDER BY CASE WHEN connection_id LIKE 'group:%' THEN 1 ELSE 0 END, connected_at ASC LIMIT 1`,
		accountID, chatID).Scan(&connID, &owner, &username); err != nil {
		return "", ""
	}
	return connID, username
}

func (s *Service) aiSendOwnerDM(ctx context.Context, accountID string, ownerID int64, text string, buttons [][]adapters.OwnerButton) (adapters.Message, error) {
	if ownerID <= 0 {
		return adapters.Message{}, errors.New("owner is unknown")
	}
	msg := s.aiOwnerMessenger(accountID)
	if msg == nil {
		return adapters.Message{}, errors.New("owner messaging is unavailable")
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return msg.SendOwnerDM(sctx, ownerID, text, buttons)
}

// aiNotifyDraft sends the pending draft to the owner through the bot private
// chat with Approve/Reject buttons, or edits the existing owner DM with the
// final state (no buttons) once the draft has been decided.
func (s *Service) aiNotifyDraft(ctx context.Context, d AIDraft, final bool) {
	if d.ID == "" {
		return
	}
	notifyAccount, owner, _ := s.aiOwnerNotifyTarget(ctx, d.AccountID, d.ChatID, d.ConnectionID)
	if owner <= 0 {
		return
	}
	messenger := s.aiOwnerMessenger(notifyAccount)
	if messenger == nil {
		return
	}
	title := d.ChatTitle
	if title == "" {
		title = d.ChatID
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if final {
		var statusLine string
		switch d.Status {
		case "sent":
			statusLine = "✅ Sent"
		case "rejected":
			statusLine = "🚫 Rejected"
		case "failed":
			statusLine = "⚠️ Send failed: " + sanitizeAIText(d.Error, "")
		default:
			statusLine = "Status: " + d.Status
		}
		text := fmt.Sprintf("AI reply — %s\n%s", title, statusLine)
		if d.DraftText != "" {
			text += "\n\n" + truncateAIText(d.DraftText, 3500)
		}
		if d.OwnerMessageID != "" {
			if err := messenger.EditOwnerDM(sctx, owner, d.OwnerMessageID, text, nil); err != nil {
				slog.Warn("ai owner dm edit failed", "draft", d.ID, "error", sanitizeAIText(err.Error(), ""))
			}
		}
		return
	}

	text := fmt.Sprintf("AI draft reply — %s\nChat ID: %s\nFrom: %s\n\n⏸ Not sent yet — press Approve to send.\n\nIncoming:\n%s\n\nProposed reply:\n%s",
		title, d.ChatID, valueOrDash(d.IncomingSender), truncateAIText(d.IncomingText, 1500), truncateAIText(d.DraftText, 3500))
	buttons := [][]adapters.OwnerButton{
		{
			{Text: "✅ Approve", Data: "approve:" + d.ID},
			{Text: "✏️ Edit in GUI", Data: "edit:" + d.ID},
			{Text: "🚫 Reject", Data: "reject:" + d.ID},
		},
		{
			{Text: "✅ Approve all in chat", Data: "approveall:" + d.ID},
			{Text: "🚫 Reject all in chat", Data: "rejectall:" + d.ID},
		},
	}
	if d.OwnerMessageID != "" {
		if err := messenger.EditOwnerDM(sctx, owner, d.OwnerMessageID, text, buttons); err != nil {
			slog.Warn("ai owner dm edit failed", "draft", d.ID, "error", sanitizeAIText(err.Error(), ""))
		}
		return
	}
	sent, err := messenger.SendOwnerDM(sctx, owner, text, buttons)
	if err != nil {
		slog.Warn("ai owner dm send failed", "draft", d.ID, "error", sanitizeAIText(err.Error(), ""))
		s.aiEvent(ctx, d.AccountID, d.ChatID, "owner_notify", "error", sanitizeAIText(err.Error(), ""))
		return
	}
	if sent.ID != "" {
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_drafts SET owner_message_id=?, updated_at=? WHERE id=?`,
			sent.ID, time.Now().Unix(), d.ID)
	}
}

// aiNotifyEscalation sends the owner an escalation DM when the assistant
// cannot answer and a human is needed. Failures are reported through an event.
func (s *Service) aiNotifyEscalation(ctx context.Context, d AIDraft, mode, checked, investigation string) {
	if d.AccountID == "" {
		return
	}
	warn := func(detail string) {
		s.aiEvent(ctx, d.AccountID, d.ChatID, "escalation", "warn", sanitizeAIText(detail, ""))
	}
	notifyAccount, owner, _ := s.aiOwnerNotifyTarget(ctx, d.AccountID, d.ChatID, d.ConnectionID)
	if owner <= 0 {
		warn("owner is unknown")
		return
	}
	messenger := s.aiOwnerMessenger(notifyAccount)
	if messenger == nil {
		warn("owner messaging is unavailable")
		return
	}
	title := d.ChatTitle
	if title == "" {
		title = d.ChatID
	}
	if strings.TrimSpace(checked) == "" {
		checked = "no matching knowledge"
	}
	text := fmt.Sprintf("⚠️ AI escalation — %s\nChat ID: %s\nFrom: %s\nMode: %s\n\nIncoming:\n%s\n\nReason: %s\nConfidence: %.2f\nWhat was checked: %s",
		title, d.ChatID, valueOrDash(d.IncomingSender), valueOrDash(mode),
		truncateAIText(d.IncomingText, 900), truncateAIText(d.Reason, 300), d.Confidence, truncateAIText(checked, 350))
	text = aiAppendInvestigation(text, investigation)
	buttons := [][]adapters.OwnerButton{
		{
			{Text: "⏳ Pending", Data: "pending"},
			{Text: "📊 Status", Data: "status"},
		},
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	sent, err := messenger.SendOwnerDM(sctx, owner, text, buttons)
	if err != nil {
		warn("owner dm send failed: " + err.Error())
		return
	}
	if sent.ID != "" {
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_drafts SET owner_message_id=?, updated_at=? WHERE id=?`,
			sent.ID, time.Now().Unix(), d.ID)
	}
}

// aiNotifyVerifyBlocked tells the owner that a proposed reply was blocked by the
// verification stage. The message exposes the reason and the blocked text but
// offers no Approve action because such a draft must never be sent as-is.
func (s *Service) aiNotifyVerifyBlocked(ctx context.Context, d AIDraft, checked, investigation string) {
	if d.AccountID == "" {
		return
	}
	warn := func(detail string) {
		s.aiEvent(ctx, d.AccountID, d.ChatID, "verify", "warn", sanitizeAIText(detail, ""))
	}
	notifyAccount, owner, _ := s.aiOwnerNotifyTarget(ctx, d.AccountID, d.ChatID, d.ConnectionID)
	if owner <= 0 {
		return
	}
	messenger := s.aiOwnerMessenger(notifyAccount)
	if messenger == nil {
		return
	}
	title := d.ChatTitle
	if title == "" {
		title = d.ChatID
	}
	if strings.TrimSpace(checked) == "" {
		checked = "no matching knowledge"
	}
	text := fmt.Sprintf("⛔ AI reply blocked by verification — %s\nChat ID: %s\nFrom: %s\n\nVerification: %s\nStatus: returned for rework, not sent\n\nIncoming:\n%s\n\nBlocked draft:\n%s\n\nWhat was checked: %s",
		title, d.ChatID, valueOrDash(d.IncomingSender), truncateAIText(d.VerifyReason, 300),
		truncateAIText(d.IncomingText, 900), truncateAIText(d.DraftText, 2000), truncateAIText(checked, 350))
	text = aiAppendInvestigation(text, investigation)
	buttons := [][]adapters.OwnerButton{
		{
			{Text: "📊 Status", Data: "status"},
		},
	}
	sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	sent, err := messenger.SendOwnerDM(sctx, owner, text, buttons)
	if err != nil {
		warn("owner dm send failed: " + err.Error())
		return
	}
	if sent.ID != "" {
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_drafts SET owner_message_id=?, updated_at=? WHERE id=?`,
			sent.ID, time.Now().Unix(), d.ID)
	}
}

func valueOrDash(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "—"
	}
	return v
}

// aiAppendInvestigation appends the agent-stage investigation summary to an
// owner DM text while keeping the whole message within a safe Telegram length.
func aiAppendInvestigation(text, investigation string) string {
	text = strings.TrimRight(text, "\n")
	investigation = strings.TrimSpace(investigation)
	if investigation == "" {
		return text
	}
	const maxTotal = 3900
	header := "\n\nInvestigation:\n"
	hlen := len([]rune(header))
	if r := []rune(text); len(r)+hlen+len([]rune(investigation)) > maxTotal {
		limit := maxTotal - hlen - 2
		if limit < 0 {
			limit = 0
		}
		if len(r) > limit {
			text = string(r[:limit]) + "…"
		}
	}
	remaining := maxTotal - len([]rune(text)) - hlen
	if remaining < 80 {
		return text
	}
	if ir := []rune(investigation); len(ir) > 600 {
		investigation = string(ir[:600]) + "…"
	}
	if ir := []rune(investigation); len(ir) > remaining {
		investigation = string(ir[:remaining-1]) + "…"
	}
	return text + header + investigation
}
