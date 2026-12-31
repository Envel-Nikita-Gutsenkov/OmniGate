package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/botcmd"
)

// aiOwnerMessenger resolves the telegram adapter for an account as an owner DM
// messenger. It returns nil when the adapter does not support owner DMs.
func (s *Service) handleOwnerMessage(ctx context.Context, acc Account, ev adapters.SecretaryEvent) {
	if ev.Message == nil || ev.OwnerUserID <= 0 {
		return
	}
	owner := ev.OwnerUserID
	text := strings.TrimSpace(ev.Message.Text)
	if text == "" {
		return
	}
	if s.aiOwnerLimited != nil && !s.aiOwnerLimited.Allow(owner) {
		s.aiEvent(ctx, acc.ID, "", "owner_rate_limited", "warn", "command limit exceeded")
		return
	}
	cmd, arg := aiCommandArg(text)
	reply := func(t string, buttons [][]adapters.OwnerButton) {
		if _, err := s.aiSendOwnerDM(ctx, acc.ID, owner, t, buttons); err != nil {
			slog.Warn("ai owner reply failed", "account", acc.ID, "error", sanitizeAIText(err.Error(), ""))
		}
	}
	if cmd != "" {
		switch cmd {
		case "/start", "/help":
			reply(aiOwnerHelpText(), [][]adapters.OwnerButton{
				{{Text: "📊 Status", Data: "status"}, {Text: "📈 Stats", Data: "stats"}},
				{{Text: "💬 Chats", Data: "chats"}, {Text: "⏳ Pending", Data: "pending"}},
			})
		case "/status":
			reply(s.aiOwnerStatusText(ctx, acc), [][]adapters.OwnerButton{
				{{Text: "📈 Stats", Data: "stats"}, {Text: "⏳ Pending", Data: "pending"}},
			})
		case "/stats":
			reply(botcmd.FormatStats(s.aiBotStats(ctx)), [][]adapters.OwnerButton{
				{{Text: "📊 Status", Data: "status"}, {Text: "⏳ Pending", Data: "pending"}},
			})
		case "/chats":
			txt, buttons := s.aiOwnerChatsText(ctx, acc)
			reply(txt, buttons)
		case "/chat":
			if arg == "" {
				reply("Usage: /chat <chat_id>", nil)
				return
			}
			reply(s.aiOwnerChatText(ctx, acc, arg), nil)
		case "/pending":
			txt, buttons := s.aiOwnerPendingText(ctx)
			reply(txt, buttons)
		case "/approve", "/reject":
			if arg == "" {
				reply("Usage: /approve <draft_id> or /reject <draft_id>", nil)
				return
			}
			var err error
			if cmd == "/approve" {
				_, err = s.ApproveAIDraft(ctx, arg, "owner")
			} else {
				_, err = s.RejectAIDraft(ctx, arg, "owner")
			}
			if err != nil {
				reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
				return
			}
			reply("Done: "+strings.TrimPrefix(cmd, "/")+" "+arg, nil)
		case "/approveall", "/rejectall":
			if arg == "" {
				reply("Usage: "+cmd+" <chat_id>", nil)
				return
			}
			if cmd == "/approveall" {
				n, err := s.ApproveAllPendingDrafts(ctx, acc.ID, arg, "owner")
				if err != nil {
					reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
					return
				}
				reply(fmt.Sprintf("Approved and sent %d draft(s) in chat %s.", n, arg), nil)
			} else {
				n, err := s.RejectAllPendingDrafts(ctx, acc.ID, arg, "owner")
				if err != nil {
					reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
					return
				}
				reply(fmt.Sprintf("Rejected %d draft(s) in chat %s.", n, arg), nil)
			}
		case "/auto", "/approval", "/learn":
			if arg == "" {
				reply("Usage: "+cmd+" <chat_id>", nil)
				return
			}
			mode := aiApprovalModeAuto
			switch cmd {
			case "/approval":
				mode = aiApprovalModeWait
			case "/learn":
				mode = aiModeLearn
			}
			reply(s.aiOwnerSetChatMode(ctx, acc, arg, mode), nil)
		case "/mode":
			chatID, rest := botcmd.SplitArg(arg)
			mode := strings.ToLower(strings.TrimSpace(rest))
			if chatID == "" || !aiValidMode(mode) {
				reply("Usage: /mode <chat_id> <learn|approval|auto>", nil)
				return
			}
			reply(s.aiOwnerSetChatMode(ctx, acc, chatID, mode), nil)
		case "/enable", "/disable":
			if arg == "" {
				reply("Usage: "+cmd+" <chat_id>", nil)
				return
			}
			reply(s.aiOwnerSetChatEnabled(ctx, acc, arg, cmd == "/enable"), nil)
		case "/chatrule":
			chatID, content := botcmd.SplitArg(arg)
			if chatID == "" || content == "" {
				reply("Usage: /chatrule <chat_id> <text>", nil)
				return
			}
			m, err := s.AddAIMemory(ctx, "chat", acc.ID, chatID, "rule", content, "owner_dm")
			if err != nil {
				reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
				return
			}
			s.aiBumpDaily(ctx, acc.ID, "feedbacks", 0)
			s.aiEvent(ctx, acc.ID, chatID, "memory_added", "ok", "id="+m.ID+" kind=rule")
			reply("Saved chat rule: "+m.ID, nil)
		case "/memories":
			reply(s.aiOwnerMemoriesText(ctx, arg), nil)
		case "/events":
			reply(s.aiOwnerEventsText(ctx, arg), nil)
		case "/forget":
			if arg == "" {
				reply("Usage: /forget <memory_id>", nil)
				return
			}
			if err := s.DeleteAIMemory(ctx, arg); err != nil {
				reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
				return
			}
			reply("Memory deleted: "+arg, nil)
		case "/rule", "/remember", "/context":
			if arg == "" {
				reply("Usage: "+cmd+" <text>", nil)
				return
			}
			kind := "rule"
			if cmd == "/remember" {
				kind = "fact"
			} else if cmd == "/context" {
				kind = "context"
			}
			m, err := s.AddAIMemory(ctx, "global", "", "", kind, arg, "owner_dm")
			if err != nil {
				reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
				return
			}
			s.aiBumpDaily(ctx, acc.ID, "feedbacks", 0)
			s.aiEvent(ctx, acc.ID, "", "memory_added", "ok", "id="+m.ID+" kind="+kind)
			reply("Saved to learned memory: "+m.ID, nil)
		default:
			reply("Unknown command. Use /help.", nil)
		}
		return
	}

	// Free-form owner message. If it is a reply to an AI draft notification,
	// store chat-scoped feedback; otherwise store a global context note.
	replyTo := strings.TrimSpace(ev.Message.ReplyToID)
	var draft AIDraft
	var found bool
	if replyTo != "" {
		d, err := s.aiDraftByOwnerMessage(ctx, acc.ID, replyTo)
		if err == nil {
			draft = d
			found = true
		}
	}
	lower := strings.ToLower(text)
	kind := "context"
	if strings.Contains(lower, "never") || strings.Contains(lower, "always") || strings.Contains(lower, "don't") ||
		strings.Contains(lower, "не пиши") || strings.Contains(lower, "никогда") || strings.Contains(lower, "всегда") {
		kind = "rule"
	}
	if found {
		m, err := s.AddAIMemory(ctx, "chat", draft.AccountID, draft.ChatID, kind, text, "owner_dm")
		if err != nil {
			reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
			return
		}
		s.aiBumpDaily(ctx, acc.ID, "feedbacks", 0)
		s.aiEvent(ctx, acc.ID, draft.ChatID, "feedback_added", "ok", "id="+m.ID+" kind="+kind+" draft="+draft.ID)
		reply(fmt.Sprintf("Learned for this chat (%s): %s", valueOrDash(draft.ChatTitle), m.ID), nil)
		return
	}
	m, err := s.AddAIMemory(ctx, "global", "", "", kind, text, "owner_dm")
	if err != nil {
		reply("Error: "+sanitizeAIText(err.Error(), ""), nil)
		return
	}
	s.aiBumpDaily(ctx, acc.ID, "feedbacks", 0)
	s.aiEvent(ctx, acc.ID, "", "memory_added", "ok", "id="+m.ID+" kind="+kind)
	reply("Saved to global learned memory: "+m.ID+"\nReply to a draft message to teach chat-specific rules. Use /help for commands.", nil)
}

func (s *Service) aiDraftByOwnerMessage(ctx context.Context, accountID, ownerMessageID string) (AIDraft, error) {
	row := s.Store.DB.QueryRowContext(ctx,
		`SELECT `+aiDraftCols+` FROM ai_drafts WHERE account_id=? AND owner_message_id=? ORDER BY created_at DESC LIMIT 1`,
		accountID, ownerMessageID)
	return scanAIDraft(row)
}

func (s *Service) handleOwnerCallback(ctx context.Context, acc Account, ev adapters.SecretaryEvent) {
	if ev.OwnerUserID <= 0 {
		return
	}
	messenger := s.aiOwnerMessenger(acc.ID)
	answer := func(msg string) {
		if messenger == nil || ev.CallbackID == "" {
			return
		}
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_ = messenger.AnswerCallback(sctx, ev.CallbackID, msg)
	}
	if s.aiCallbackLimited != nil && !s.aiCallbackLimited.Allow(ev.OwnerUserID) {
		answer("Too many actions, please wait.")
		return
	}
	data := strings.TrimSpace(ev.CallbackData)
	action, arg := data, ""
	if i := strings.Index(data, ":"); i > 0 {
		action, arg = data[:i], data[i+1:]
	}
	replyDM := func(text string, buttons [][]adapters.OwnerButton) {
		if _, err := s.aiSendOwnerDM(ctx, acc.ID, ev.OwnerUserID, text, buttons); err != nil {
			slog.Warn("ai owner callback dm failed", "account", acc.ID, "error", sanitizeAIText(err.Error(), ""))
		}
	}
	switch action {
	case "status":
		answer("AI assistant status sent")
		replyDM(s.aiOwnerStatusText(ctx, acc), [][]adapters.OwnerButton{
			{{Text: "📈 Stats", Data: "stats"}, {Text: "⏳ Pending", Data: "pending"}},
		})
	case "stats":
		answer("AI statistics sent")
		replyDM(botcmd.FormatStats(s.aiBotStats(ctx)), [][]adapters.OwnerButton{
			{{Text: "📊 Status", Data: "status"}, {Text: "⏳ Pending", Data: "pending"}},
		})
	case "chats":
		answer("Chats sent")
		txt, buttons := s.aiOwnerChatsText(ctx, acc)
		replyDM(txt, buttons)
	case "help":
		answer("Help sent")
		replyDM(aiOwnerHelpText(), [][]adapters.OwnerButton{
			{{Text: "📊 Status", Data: "status"}, {Text: "📈 Stats", Data: "stats"}},
			{{Text: "💬 Chats", Data: "chats"}, {Text: "⏳ Pending", Data: "pending"}},
		})
	case "pending":
		answer("Pending drafts sent")
		txt, buttons := s.aiOwnerPendingText(ctx)
		replyDM(txt, buttons)
	case "approve":
		if _, err := s.ApproveAIDraft(ctx, arg, "owner"); err != nil {
			answer("Error: " + truncateAIText(sanitizeAIText(err.Error(), ""), 180))
			return
		}
		answer("Approved and sent")
		s.aiEvent(ctx, acc.ID, "", "owner_callback", "ok", "approve="+arg)
	case "reject":
		if _, err := s.RejectAIDraft(ctx, arg, "owner"); err != nil {
			answer("Error: " + truncateAIText(sanitizeAIText(err.Error(), ""), 180))
			return
		}
		answer("Rejected")
		s.aiEvent(ctx, acc.ID, "", "owner_callback", "ok", "reject="+arg)
	case "edit":
		answer("Edit this draft in the web GUI")
	case "toggle":
		if arg == "" {
			answer("Missing chat id")
			return
		}
		st, err := s.GetAIChatSetting(ctx, acc.ID, arg)
		if err != nil {
			answer("Error: " + truncateAIText(sanitizeAIText(err.Error(), ""), 160))
			return
		}
		next := aiApprovalModeWait
		if aiEffectiveMode(st) == aiApprovalModeWait {
			next = aiApprovalModeAuto
		}
		msg := s.aiOwnerSetChatMode(ctx, acc, arg, next)
		if strings.HasPrefix(msg, "Error") {
			answer(msg)
			return
		}
		answer("Mode: " + next)
		replyDM(msg, nil)
	case "auto", "approval", "learn":
		if arg == "" {
			answer("Missing chat id")
			return
		}
		mode := aiApprovalModeAuto
		switch action {
		case "approval":
			mode = aiApprovalModeWait
		case "learn":
			mode = aiModeLearn
		}
		msg := s.aiOwnerSetChatMode(ctx, acc, arg, mode)
		if strings.HasPrefix(msg, "Error") {
			answer(msg)
			return
		}
		answer("Mode: " + mode)
		replyDM(msg, nil)
	case "enable", "disable":
		if arg == "" {
			answer("Missing chat id")
			return
		}
		enabled := action == "enable"
		msg := s.aiOwnerSetChatEnabled(ctx, acc, arg, enabled)
		if strings.HasPrefix(msg, "Error") {
			answer(msg)
			return
		}
		answer("Done")
		replyDM(msg, nil)
	case "approveall", "rejectall":
		d, err := s.GetAIDraft(ctx, arg)
		if err != nil {
			answer("Draft not found")
			return
		}
		if action == "approveall" {
			n, err := s.ApproveAllPendingDrafts(ctx, d.AccountID, d.ChatID, "owner")
			if err != nil {
				answer("Error: " + truncateAIText(sanitizeAIText(err.Error(), ""), 180))
				return
			}
			answer(fmt.Sprintf("Approved and sent %d draft(s)", n))
		} else {
			n, err := s.RejectAllPendingDrafts(ctx, d.AccountID, d.ChatID, "owner")
			if err != nil {
				answer("Error: " + truncateAIText(sanitizeAIText(err.Error(), ""), 180))
				return
			}
			answer(fmt.Sprintf("Rejected %d draft(s)", n))
		}
	default:
		answer("Unknown action")
	}
}

// ApproveAllPendingDrafts approves every pending draft for one chat.
func (s *Service) ApproveAllPendingDrafts(ctx context.Context, accountID, chatID, decidedBy string) (int, error) {
	drafts := s.aiPendingDraftsForChat(ctx, accountID, chatID)
	n := 0
	var lastErr error
	for _, d := range drafts {
		if _, err := s.ApproveAIDraft(ctx, d.ID, decidedBy); err != nil {
			lastErr = err
			continue
		}
		n++
	}
	if n == 0 && lastErr != nil {
		return 0, lastErr
	}
	return n, lastErr
}

// RejectAllPendingDrafts rejects every pending draft for one chat.
func (s *Service) RejectAllPendingDrafts(ctx context.Context, accountID, chatID, decidedBy string) (int, error) {
	drafts := s.aiPendingDraftsForChat(ctx, accountID, chatID)
	n := 0
	for _, d := range drafts {
		if _, err := s.RejectAIDraft(ctx, d.ID, decidedBy); err == nil {
			n++
		}
	}
	return n, nil
}

func (s *Service) aiPendingDraftsForChat(ctx context.Context, accountID, chatID string) []AIDraft {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiDraftCols+` FROM ai_drafts WHERE account_id=? AND chat_id=? AND status='pending' ORDER BY created_at ASC`,
		accountID, chatID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []AIDraft{}
	for rows.Next() {
		if d, err := scanAIDraft(rows); err == nil {
			out = append(out, d)
		}
	}
	return out
}

func (s *Service) aiPendingCount(ctx context.Context) int {
	var n int
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_drafts WHERE status='pending'`).Scan(&n); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	return n
}
