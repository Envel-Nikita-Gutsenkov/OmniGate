package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/botcmd"
)

func aiCommandArg(text string) (cmd, arg string) {
	c := botcmd.Parse(text)
	return c.Name, c.Arg
}

var aiOwnerHelpEntries = []botcmd.HelpEntry{
	{Usage: "/help", Description: "show this help"},
	{Usage: "/status", Description: "module status, pending drafts and access summary"},
	{Usage: "/stats", Description: "clear summary of today and all-time analytics"},
	{Usage: "/chats", Description: "list chats with AI settings and quick mode buttons"},
	{Usage: "/chat <chat_id>", Description: "show effective AI settings for one chat"},
	{Usage: "/pending", Description: "list pending drafts with approve/reject buttons"},
	{Usage: "/approve <draft_id>", Description: "approve and send one draft"},
	{Usage: "/reject <draft_id>", Description: "reject one draft"},
	{Usage: "/approveall <chat_id>", Description: "approve all pending drafts in a chat"},
	{Usage: "/rejectall <chat_id>", Description: "reject all pending drafts in a chat"},
	{Usage: "/auto <chat_id>", Description: "send replies automatically in this chat"},
	{Usage: "/approval <chat_id>", Description: "require owner approval in this chat"},
	{Usage: "/learn <chat_id>", Description: "analyze and log only; never generate, send or notify"},
	{Usage: "/mode <chat_id> <learn|approval|auto>", Description: "set the chat assistant mode explicitly"},
	{Usage: "/enable <chat_id>", Description: "enable the AI assistant for a chat"},
	{Usage: "/disable <chat_id>", Description: "disable the AI assistant for a chat"},
	{Usage: "/chatrule <chat_id> <text>", Description: "add a learned rule for one chat"},
	{Usage: "/rule <text>", Description: "add a global rule"},
	{Usage: "/remember <text>", Description: "add a global fact"},
	{Usage: "/context <text>", Description: "add global context"},
	{Usage: "/memories [global|chat_id]", Description: "list learned memories"},
	{Usage: "/forget <memory_id>", Description: "delete a learned memory"},
	{Usage: "/events [count]", Description: "show recent AI events"},
}

const aiOwnerHelpFooter = `Free-form messages are stored as global context.
Reply to an AI draft message with corrections (e.g. "never write that") to teach chat-specific rules.
Chat access is controlled by approved Telegram connections in the web GUI; the whitelist above only controls who may use these owner commands and receive alerts.`

const aiOwnerHelp = `Telegram Secretary — AI assistant

Commands:
/status — module status and pending drafts
/pending — list pending drafts
/approve <draft_id> — approve and send a draft
/reject <draft_id> — reject a draft
/auto <chat_id> — disable approval for a chat (auto-send)
/approval <chat_id> — require approval for a chat
/learn <chat_id> — analyze and log only (no replies or notifications)
/rule <text> — add a global rule
/remember <text> — add a global fact
/context <text> — add global context
/forget <memory_id> — delete a learned memory

Free-form messages are stored as global context.
Reply to an AI draft message with corrections (e.g. "never write that") to teach chat-specific rules.`

func aiOwnerHelpText() string {
	return botcmd.FormatHelp("Telegram Secretary — AI assistant", aiOwnerHelpEntries, aiOwnerHelpFooter)
}

func (s *Service) aiBotStats(ctx context.Context) botcmd.Stats {
	st := s.AIStats(ctx)
	sum := st.Summary
	return botcmd.Stats{
		Active: st.Active, Provider: st.Provider, Model: st.Model,
		Pending: st.PendingDrafts, Chats: st.ChatSettings, Memories: st.Memories, Repos: st.Repos,
		Requests: sum.Requests, Drafts: sum.Drafts, Approved: sum.Approved, Rejected: sum.Rejected,
		Sent: sum.Sent, AutoSent: sum.AutoSent, Errors: sum.Errors, Feedbacks: sum.Feedbacks,
		TodayRequests: sum.Today.Requests, TodayDrafts: sum.Today.Drafts, TodaySent: sum.Today.Sent,
		TodayAutoSent: sum.Today.AutoSent, TodayErrors: sum.Today.Errors, TodayApproved: sum.Today.Approved,
		TodayRejected: sum.Today.Rejected, TodayFeedbacks: sum.Today.Feedbacks,
	}
}

func (s *Service) aiOwnerStatusText(ctx context.Context, acc Account) string {
	cfg, master, enabled, _ := s.AIModuleState(ctx)
	active := master && enabled && cfg.APIKey != "" && cfg.Model != ""
	pending := len(s.ListAIDrafts(ctx, "pending", 100))
	var approved, pendingConn int
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(CASE WHEN status='approved' THEN 1 ELSE 0 END),0),
		        COALESCE(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0)
		 FROM secretary_connections WHERE account_id=?`, acc.ID).Scan(&approved, &pendingConn)
	ids := parseSecretaryIDList(acc.Config["allowed_user_ids"])
	names := parseSecretaryUsernames(acc.Config["allowed_usernames"])
	return fmt.Sprintf("AI assistant: %v\nProvider: %s · Model: %s\nModule: master=%v runtime=%v active=%v\nPending drafts: %d\nTelegram connections: approved=%d pending=%d\n\nOwner control whitelist (commands and alerts only — NOT chat reading access):\nIDs: %v\nUsernames: %v\n\nChat access is granted by approved Telegram connections/groups in the web GUI.",
		active, valueOrDash(cfg.Provider), valueOrDash(cfg.Model), master, enabled, active, pending,
		approved, pendingConn, ids, names)
}

func (s *Service) aiOwnerChatsText(ctx context.Context, acc Account) (string, [][]adapters.OwnerButton) {
	chats := s.ListAIChats(ctx, acc.ID)
	if len(chats) == 0 {
		return "No chats cached or configured yet. Send a message in an approved connection or add a chat in the web GUI.", nil
	}
	var b strings.Builder
	b.WriteString("Chats (AI settings):\n")
	buttons := [][]adapters.OwnerButton{}
	for i, c := range chats {
		if i >= 25 {
			fmt.Fprintf(&b, "…and %d more\n", len(chats)-25)
			break
		}
		state := "off"
		if c.Enabled {
			state = "on"
		}
		mode := aiChatInfoMode(c)
		title := c.Title
		if title == "" {
			title = c.ChatID
		}
		fmt.Fprintf(&b, "%d. %s — %s · AI %s · %s\n", i+1, title, c.ChatID, state, mode)
		if i < 5 {
			toggleData := "toggle:" + c.ChatID
			toggleText := "🔄 Toggle mode"
			stateData := "disable:" + c.ChatID
			stateText := "⏸ Disable"
			if !c.Enabled {
				stateData = "enable:" + c.ChatID
				stateText = "▶️ Enable"
			}
			buttons = append(buttons, []adapters.OwnerButton{
				{Text: fmt.Sprintf("%s #%d", toggleText, i+1), Data: toggleData},
				{Text: fmt.Sprintf("%s #%d", stateText, i+1), Data: stateData},
			})
		}
	}
	return strings.TrimRight(b.String(), "\n"), buttons
}

func (s *Service) aiOwnerChatText(ctx context.Context, acc Account, chatID string) string {
	st, err := s.GetAIChatSetting(ctx, acc.ID, chatID)
	if err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	title := chatID
	for _, c := range s.ListAIChats(ctx, acc.ID) {
		if c.ChatID == chatID {
			if c.Title != "" {
				title = c.Title
			}
			break
		}
	}
	state := "disabled"
	if st.Enabled {
		state = "enabled"
	}
	return fmt.Sprintf("Chat: %s\nChat ID: %s\nAI: %s\nMode: %s\nCustom prompt: %d chars\nResponse rules: %d chars\nContext notes: %d chars\nModel override: %s",
		title, chatID, state, aiEffectiveMode(st), len(st.SystemPrompt), len(st.ResponseRules), len(st.ContextNotes), valueOrDash(st.ModelOverride))
}

func (s *Service) aiOwnerSetChatMode(ctx context.Context, acc Account, chatID, mode string) string {
	st, err := s.GetAIChatSetting(ctx, acc.ID, chatID)
	if err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	st.Mode = mode
	st.ApprovalMode = mode
	if _, err := s.SaveAIChatSetting(ctx, st); err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	s.aiEvent(ctx, acc.ID, chatID, "chat_mode", "ok", "mode="+mode+" source=owner")
	return fmt.Sprintf("Chat %s mode set to %s.", chatID, mode)
}

func (s *Service) aiOwnerSetChatEnabled(ctx context.Context, acc Account, chatID string, enabled bool) string {
	st, err := s.GetAIChatSetting(ctx, acc.ID, chatID)
	if err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	st.Enabled = enabled
	if _, err := s.SaveAIChatSetting(ctx, st); err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	s.aiEvent(ctx, acc.ID, chatID, "chat_enabled", "ok", fmt.Sprintf("enabled=%v source=owner", enabled))
	return fmt.Sprintf("AI assistant for chat %s is now %v.", chatID, enabled)
}

func (s *Service) aiOwnerPendingText(ctx context.Context) (string, [][]adapters.OwnerButton) {
	drafts := s.ListAIDrafts(ctx, "pending", 8)
	if len(drafts) == 0 {
		return "No pending drafts.", nil
	}
	var b strings.Builder
	b.WriteString("Pending drafts:\n")
	buttons := make([][]adapters.OwnerButton, 0, len(drafts))
	for i, d := range drafts {
		fmt.Fprintf(&b, "\n%d. %s — %s (%s)\n%s", i+1, d.ID, valueOrDash(d.ChatTitle), d.ChatID, truncateAIText(d.DraftText, 300))
		buttons = append(buttons, []adapters.OwnerButton{
			{Text: fmt.Sprintf("✅ Approve #%d", i+1), Data: "approve:" + d.ID},
			{Text: fmt.Sprintf("🚫 Reject #%d", i+1), Data: "reject:" + d.ID},
		})
	}
	return b.String(), buttons
}

func (s *Service) aiOwnerEventsText(ctx context.Context, args string) string {
	n := 10
	if args != "" {
		var v int
		if _, err := fmt.Sscanf(args, "%d", &v); err == nil && v > 0 {
			if v > 20 {
				v = 20
			}
			n = v
		}
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT ts, kind, status, chat_id, detail FROM ai_events ORDER BY ts DESC, id DESC LIMIT ?`, n)
	if err != nil {
		return "Error: " + sanitizeAIText(err.Error(), "")
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("Recent AI events:\n")
	count := 0
	for rows.Next() {
		var ts int64
		var kind, status, chat, detail string
		if err := rows.Scan(&ts, &kind, &status, &chat, &detail); err != nil {
			continue
		}
		fmt.Fprintf(&b, "• %s %s/%s", time.Unix(ts, 0).UTC().Format("01-02 15:04"), kind, valueOrDash(status))
		if chat != "" {
			fmt.Fprintf(&b, " chat=%s", chat)
		}
		if detail != "" {
			fmt.Fprintf(&b, " — %s", truncateAIText(sanitizeAIText(detail, ""), 120))
		}
		b.WriteString("\n")
		count++
	}
	if count == 0 {
		return "No AI events yet."
	}
	return strings.TrimRight(b.String(), "\n")
}

func (s *Service) aiOwnerMemoriesText(ctx context.Context, args string) string {
	args = strings.TrimSpace(args)
	mems := s.ListAIMemories(ctx)
	var out []string
	for _, m := range mems {
		if args == "global" && m.Scope != "global" {
			continue
		}
		if args != "" && args != "global" && m.ChatID != args {
			continue
		}
		state := ""
		if !m.Active {
			state = " (inactive)"
		}
		out = append(out, fmt.Sprintf("• %s [%s/%s]%s %s", m.ID, m.Kind, m.Scope, state, truncateAIText(m.Content, 220)))
	}
	if len(out) == 0 {
		return "No learned memories found."
	}
	if len(out) > 20 {
		out = append(out[:20], fmt.Sprintf("…and %d more", len(out)-20))
	}
	return "Learned memories:\n" + strings.Join(out, "\n") + "\n\nUse /forget <memory_id> to delete one."
}
