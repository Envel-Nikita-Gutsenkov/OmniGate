package core

import (
	"context"
	"strconv"
	"strings"
	"time"

	"private-gateway/internal/adapters"
)

// vkAIDisclaimer is appended to every assistant reply sent to VK. VK community
// bots may answer immediately without human approval, so the customer must be
// told that the answer came from the AI and a human will follow up.
const vkAIDisclaimer = "Подсказка дана системой ИИ. Человек скоро подключится."

// aiReplyForVK reports whether a reply for this account/connection is sent to
// a VK community chat.
func (s *Service) aiReplyForVK(ctx context.Context, accountID, connectionKind string) bool {
	if strings.EqualFold(strings.TrimSpace(connectionKind), "vk") {
		return true
	}
	acc, err := s.GetAccount(ctx, accountID)
	return err == nil && acc.Messenger == "vk"
}

// appendVKDisclaimer adds the VK AI disclosure once, preserving the reply
// text and avoiding duplicate markers if the model already included one.
func appendVKDisclaimer(text string) string {
	if strings.Contains(text, vkAIDisclaimer) {
		return text
	}
	text = strings.TrimRight(text, " \t\r\n")
	if text == "" {
		return vkAIDisclaimer
	}
	return text + "\n\n" + vkAIDisclaimer
}

// aiSelfEchoWindow bounds how long after sending a draft an echoed copy of that
// text is still recognised as the assistant's own message.
const aiSelfEchoWindow = 15 * time.Minute

// aiIsSelfMessage reports whether a message was produced by the account owner
// or by the assistant itself, so it must never trigger a new AI draft. This
// prevents reply loops where the bot answers its own sent messages or where a
// VK owner message (negative sender id) is treated as a customer question.
func (s *Service) aiIsSelfMessage(ctx context.Context, accountID string, m adapters.Message) bool {
	if m.IsOutgoing {
		return true
	}
	if sid := strings.TrimSpace(m.SenderID); strings.HasPrefix(sid, "-") {
		if _, err := strconv.ParseInt(sid, 10, 64); err == nil {
			return true
		}
	}
	chatID := strings.TrimSpace(m.ChatID)
	text := aiNormalizeSelfText(m.Text)
	if chatID == "" || text == "" || s.Store == nil {
		return false
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT draft_text FROM ai_drafts WHERE account_id=? AND chat_id=? AND status='sent' AND sent_at >= ? ORDER BY sent_at DESC LIMIT 20`,
		strings.TrimSpace(accountID), chatID, time.Now().Add(-aiSelfEchoWindow).Unix())
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var draft string
		if rows.Scan(&draft) != nil {
			continue
		}
		if aiNormalizeSelfText(draft) == text {
			return true
		}
	}
	return false
}

// aiNormalizeSelfText lower-cases, collapses whitespace and strips the VK AI
// disclaimer so an echoed sent draft matches the stored draft text.
func aiNormalizeSelfText(s string) string {
	s = strings.ReplaceAll(s, vkAIDisclaimer, " ")
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// enqueueAIForObserved feeds incoming VK community messages from the generic
// observed-adapter ingestion path into the assistant queue. Other adapters keep
// their existing behavior and are not auto-answered here.
func (s *Service) enqueueAIForObserved(ctx context.Context, accountID string, msgs []adapters.Message) {
	acc, err := s.GetAccount(ctx, accountID)
	if err != nil || acc.Messenger != "vk" {
		return
	}
	for i := range msgs {
		m := msgs[i]
		if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.ChatID) == "" {
			continue
		}
		if s.aiIsOwnerChatMessage(ctx, accountID, strings.TrimSpace(m.ChatID), "", m) {
			s.aiScheduleOwnerLearn(accountID, strings.TrimSpace(m.ChatID))
			continue
		}
		if s.aiIsSelfMessage(ctx, accountID, m) {
			continue
		}
		if m.Messenger != "" && m.Messenger != "vk" {
			continue
		}
		if m.AccountID == "" {
			m.AccountID = accountID
		}
		chatID := strings.TrimSpace(m.ChatID)
		chat := adapters.Chat{ID: chatID, AccountID: accountID, Messenger: "vk"}
		s.enqueueAIForIncoming(ctx, accountID, adapters.SecretaryEvent{
			Kind:           "vk_message",
			ConnectionID:   "vk:" + chatID,
			ConnectionKind: "vk",
			Chat:           &chat,
			Message:        &m,
			Ts:             time.Now().Unix(),
		})
	}
}
