package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/ai"
)

// AIImportChatPreview describes one chat parsed from an uploaded export.
type AIImportChatPreview struct {
	Index         int    `json:"index"`
	ExportID      string `json:"export_id"`
	Title         string `json:"title"`
	Type          string `json:"type"`
	Username      string `json:"username,omitempty"`
	Messages      int    `json:"messages"`
	Outgoing      int    `json:"outgoing"`
	Attachments   int    `json:"attachments"`
	FirstDate     int64  `json:"first_date,omitempty"`
	LastDate      int64  `json:"last_date,omitempty"`
	SuggestedID   string `json:"suggested_chat_id"`
	AlreadyCached bool   `json:"already_cached"`
}

// AIImportSender is a sender candidate the owner can pick as the export owner.
type AIImportSender struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// AIImportPreview is returned before the owner confirms an import.
type AIImportPreview struct {
	Filename        string                `json:"filename"`
	OwnerUserID     string                `json:"owner_user_id,omitempty"`
	OwnerCandidates []AIImportSender      `json:"owner_candidates,omitempty"`
	Chats           []AIImportChatPreview `json:"chats"`
	TotalMsgs       int                   `json:"total_messages"`
	AccountID       string                `json:"account_id"`
}

// AIImportFile is an additional uploaded export page/file merged with the main
// one (for example, multipage VK chat exports).
type AIImportFile struct {
	Filename string
	Data     []byte
}

// AIImportInput is the request to preview, apply or analyze a Telegram export import.
type AIImportInput struct {
	AccountID       string
	Filename        string
	Data            []byte
	ExtraFiles      []AIImportFile
	Mode            string // "preview", "apply" or "analyze"
	ExportChatIndex int
	TargetChatID    string
	TargetTitle     string
	ConnectionID    string
	Purpose         string
	OwnerName       string // sender name/id that identifies the owner's messages
}

// AIImportResult summarizes an applied import.
type AIImportResult struct {
	AccountID     string            `json:"account_id"`
	ChatID        string            `json:"chat_id"`
	Title         string            `json:"title"`
	Type          string            `json:"type"`
	Imported      int               `json:"imported"`
	Updated       int               `json:"updated"`
	Attachments   int               `json:"attachments"`
	TotalMessages int               `json:"total_messages"`
	ImportSetting bool              `json:"setting_created"`
	Purpose       string            `json:"purpose,omitempty"`
	Analysis      *AIImportAnalysis `json:"analysis,omitempty"`
}

const aiImportMaxMessages = 50000

// ImportTelegramExport parses an uploaded Telegram Desktop export and, in apply
// mode, writes its messages idempotently into the local cache.
func (s *Service) ImportTelegramExport(ctx context.Context, in AIImportInput) (AIImportPreview, AIImportResult, error) {
	filename := strings.TrimSpace(in.Filename)
	if filename == "" {
		filename = "result.json"
	}
	exp, err := ai.ParseExport(filename, in.Data)
	if err != nil {
		return AIImportPreview{}, AIImportResult{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	for _, extra := range in.ExtraFiles {
		name := strings.TrimSpace(extra.Filename)
		if name == "" {
			name = filename
		}
		part, perr := ai.ParseExport(name, extra.Data)
		if perr != nil {
			// A multi-page VK export can end with a page that only holds
			// service events (joins/leaves/chat creation); skip it.
			if errors.Is(perr, ai.ErrEmptyVKMessages) {
				continue
			}
			return AIImportPreview{}, AIImportResult{}, fmt.Errorf("%w: %s: %v", ErrInvalidInput, name, perr)
		}
		ai.MergeExports(exp, part)
	}
	ownerName := strings.TrimSpace(in.OwnerName)
	if ownerName != "" {
		exp.ApplyOwner(ownerName)
	}
	preview := AIImportPreview{Filename: filename, OwnerUserID: exp.OwnerUserID, AccountID: strings.TrimSpace(in.AccountID)}
	senderCounts := map[string]int{}
	for i := range exp.Chats {
		ch := &exp.Chats[i]
		p := AIImportChatPreview{
			Index: i, ExportID: ch.ID, Title: ch.Title, Type: ch.Type, Username: ch.Username,
			Messages: len(ch.Messages), FirstDate: ch.FirstDate, LastDate: ch.LastDate,
			SuggestedID: ch.ID,
		}
		for _, m := range ch.Messages {
			if name := strings.TrimSpace(m.SenderName); name != "" {
				senderCounts[name]++
			}
			if m.IsOutgoing {
				p.Outgoing++
			}
			p.Attachments += len(m.Attachments)
		}
		preview.TotalMsgs += p.Messages
		if s.Store != nil && p.SuggestedID != "" {
			if _, ok, _ := s.getCachedChat(ctx, preview.AccountID, p.SuggestedID); ok {
				p.AlreadyCached = true
			}
		}
		preview.Chats = append(preview.Chats, p)
	}
	if len(senderCounts) > 0 {
		candidates := make([]AIImportSender, 0, len(senderCounts))
		for name, count := range senderCounts {
			candidates = append(candidates, AIImportSender{Name: name, Count: count})
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].Count != candidates[j].Count {
				return candidates[i].Count > candidates[j].Count
			}
			return candidates[i].Name < candidates[j].Name
		})
		if len(candidates) > 20 {
			candidates = candidates[:20]
		}
		preview.OwnerCandidates = candidates
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" || mode == "preview" {
		return preview, AIImportResult{}, nil
	}
	if mode != "apply" && mode != "analyze" {
		return preview, AIImportResult{}, fmt.Errorf("%w: mode must be preview, apply or analyze", ErrInvalidInput)
	}
	if in.ExportChatIndex < 0 || in.ExportChatIndex >= len(exp.Chats) {
		return preview, AIImportResult{}, fmt.Errorf("%w: export_chat_index is out of range", ErrInvalidInput)
	}
	accountID := strings.TrimSpace(in.AccountID)
	if accountID == "" {
		return preview, AIImportResult{}, fmt.Errorf("%w: account_id is required", ErrInvalidInput)
	}
	if _, err := s.GetAccount(ctx, accountID); err != nil {
		return preview, AIImportResult{}, err
	}
	ch := exp.Chats[in.ExportChatIndex]
	if len(ch.Messages) > aiImportMaxMessages {
		return preview, AIImportResult{}, fmt.Errorf("%w: chat has too many messages (%d, max %d)", ErrInvalidInput, len(ch.Messages), aiImportMaxMessages)
	}
	chatID := strings.TrimSpace(in.TargetChatID)
	if chatID == "" {
		chatID = ch.ID
	}
	if chatID == "" {
		return preview, AIImportResult{}, fmt.Errorf("%w: target chat id is required", ErrInvalidInput)
	}
	if len(chatID) > 128 {
		return preview, AIImportResult{}, fmt.Errorf("%w: target chat id is too long", ErrInvalidInput)
	}
	title := strings.TrimSpace(in.TargetTitle)
	if title == "" {
		title = ch.Title
	}
	if title == "" {
		title = chatID
	}
	existing, existed, _ := s.getCachedChat(ctx, accountID, chatID)
	messenger := "telegram"
	if acc, aerr := s.GetAccount(ctx, accountID); aerr == nil && strings.TrimSpace(acc.Messenger) != "" {
		messenger = acc.Messenger
	}
	chat := adapters.Chat{
		ID: chatID, AccountID: accountID, Messenger: messenger, Type: ch.Type, Title: title,
		Username: ch.Username, LastMessageDate: ch.LastDate,
	}
	if existed {
		chat.UnreadCount = existing.UnreadCount
		chat.Archived = existing.Archived
		chat.Folder = existing.Folder
		chat.Pinned = existing.Pinned
		chat.AccessAllowed = existing.AccessAllowed
		chat.BusinessConnectionID = existing.BusinessConnectionID
		if existing.LastMessageDate > chat.LastMessageDate {
			chat.LastMessageDate = existing.LastMessageDate
		}
	}
	if in.ConnectionID != "" {
		chat.BusinessConnectionID = strings.TrimSpace(in.ConnectionID)
	}
	if err := s.saveChats(ctx, accountID, []adapters.Chat{chat}); err != nil {
		return preview, AIImportResult{}, err
	}

	now := time.Now().Unix()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return preview, AIImportResult{}, err
	}
	defer tx.Rollback()
	existingIDs := map[string]bool{}
	if rows, qerr := tx.QueryContext(ctx, `SELECT message_id FROM messages WHERE account_id=? AND chat_id=?`, accountID, chatID); qerr == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				existingIDs[id] = true
			}
		}
		rows.Close()
	}
	res := AIImportResult{AccountID: accountID, ChatID: chatID, Title: title, Type: ch.Type, TotalMessages: len(ch.Messages)}
	for _, em := range ch.Messages {
		localID := "import:" + ch.ID + ":" + em.ID
		if existingIDs[localID] {
			res.Updated++
		} else {
			res.Imported++
		}
		res.Attachments += len(em.Attachments)
		msg := adapters.Message{
			ID: localID, ChatID: chatID, AccountID: accountID, Messenger: messenger,
			SenderID: em.SenderID, SenderName: em.SenderName, Date: em.Date, Text: em.Text,
			ReplyToID: aiMapReplyID(ch.ID, em.ReplyToID), ForwardedFrom: em.ForwardedFrom,
			Attachments: em.Attachments, IsOutgoing: em.IsOutgoing,
		}
		raw, merr := json.Marshal(msg)
		if merr != nil {
			continue
		}
		if _, xerr := tx.ExecContext(ctx,
			`INSERT INTO messages(account_id, chat_id, message_id, date_col, data_json, fetched_at) VALUES(?,?,?,?,?,?)
			 ON CONFLICT(account_id, chat_id, message_id) DO UPDATE SET date_col=excluded.date_col, data_json=excluded.data_json, fetched_at=excluded.fetched_at`,
			accountID, chatID, localID, msg.Date, string(raw), now); xerr != nil {
			return preview, AIImportResult{}, xerr
		}
	}
	if err := tx.Commit(); err != nil {
		return preview, AIImportResult{}, err
	}
	// Ensure a per-chat AI setting exists so the imported dialog is visible and
	// configurable; keep approval mode default (approval) for safety.
	purpose := strings.TrimSpace(in.Purpose)
	if len(purpose) > 4000 {
		purpose = purpose[:4000]
	}
	if purpose != "" || res.Imported > 0 || res.Updated > 0 {
		if st, gerr := s.GetAIChatSetting(ctx, accountID, chatID); gerr == nil {
			changed := !st.HasSetting
			st.Enabled = true
			if purpose != "" && st.ContextNotes != purpose {
				if strings.TrimSpace(st.ContextNotes) == "" {
					st.ContextNotes = purpose
				} else {
					st.ContextNotes = strings.TrimSpace(st.ContextNotes) + "\n" + purpose
				}
				st.ContextNotes = truncateAIText(st.ContextNotes, 4000)
				res.Purpose = purpose
				changed = true
			}
			if changed {
				if _, cerr := s.SaveAIChatSetting(ctx, st); cerr == nil {
					res.ImportSetting = true
				}
			}
		}
	}
	s.aiEvent(ctx, accountID, chatID, "import", "ok",
		fmt.Sprintf("file=%s imported=%d updated=%d", filename, res.Imported, res.Updated))
	if mode == "analyze" {
		analyzed := make([]analyzedMessage, 0, len(ch.Messages))
		for _, em := range ch.Messages {
			text := strings.TrimSpace(em.Text)
			if text == "" {
				continue
			}
			analyzed = append(analyzed, analyzedMessage{Text: text, Owner: em.IsOutgoing})
		}
		analysis := s.aiAnalyzeMessages(ctx, accountID, chatID, title, analyzed, true)
		res.Analysis = &analysis
	}
	return preview, res, nil
}

func aiMapReplyID(exportChatID, replyTo string) string {
	replyTo = strings.TrimSpace(replyTo)
	if replyTo == "" {
		return ""
	}
	return "import:" + exportChatID + ":" + replyTo
}
