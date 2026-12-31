package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"private-gateway/internal/adapters"
	"strings"
	"time"
)

func (s *Service) aiBumpDaily(ctx context.Context, accountID, field string, auto int) {
	if accountID == "" {
		accountID = ""
	}
	day := time.Now().UTC().Format("2006-01-02")
	col := ""
	switch field {
	case "requests":
		col = "requests"
	case "drafts":
		col = "drafts"
	case "approved":
		col = "approved"
	case "rejected":
		col = "rejected"
	case "sent":
		col = "sent"
	case "errors":
		col = "errors"
	case "feedbacks":
		col = "feedbacks"
	default:
		return
	}
	autoN := 0
	if field == "sent" && auto > 0 {
		autoN = 1
	}
	_, _ = s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_daily_stats(account_id, day, `+col+`, autosent) VALUES(?,?,?,?)
		 ON CONFLICT(account_id, day) DO UPDATE SET `+col+`=`+col+`+excluded.`+col+`, autosent=autosent+excluded.autosent`,
		accountID, day, 1, autoN)
}

func (s *Service) aiEvent(ctx context.Context, accountID, chatID, kind, status, detail string) {
	if s.Store == nil {
		return
	}
	detail = strings.TrimSpace(detail)
	if len(detail) > 300 {
		detail = detail[:300]
	}
	_, _ = s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_events(ts, account_id, chat_id, kind, status, detail) VALUES(?,?,?,?,?,?)`,
		time.Now().Unix(), accountID, chatID, kind, status, detail)
}

// enqueueAIForIncoming decides whether an incoming secretary message should
// trigger a draft reply and enqueues generation without blocking ingestion.
func (s *Service) enqueueAIForIncoming(ctx context.Context, accountID string, ev adapters.SecretaryEvent) {
	if ev.Message == nil || ev.Chat == nil {
		return
	}
	chatID := ev.Message.ChatID
	if chatID == "" {
		chatID = ev.Chat.ID
	}
	if s.aiIsSelfMessage(ctx, accountID, *ev.Message) {
		return
	}
	if strings.TrimSpace(ev.Message.Text) == "" {
		cfg, master, enabled, err := s.AIModuleState(ctx)
		if err != nil || !master || !enabled || cfg.APIKey == "" || cfg.Model == "" {
			return
		}
		if !cfg.VisionEnabled || !aiMessageHasImage(*ev.Message) {
			return
		}
	}
	cfg, master, enabled, err := s.AIModuleState(ctx)
	if err != nil || !master || !enabled || cfg.APIKey == "" || cfg.Model == "" {
		return
	}
	st, err := s.GetAIChatSetting(ctx, accountID, chatID)
	if err != nil || !st.Enabled {
		return
	}
	if s.aiDraftExists(ctx, accountID, chatID, ev.Message.ID) {
		return
	}
	job := AIJob{AccountID: accountID, ChatID: chatID, ConnectionID: ev.ConnectionID,
		ConnectionKind: ev.ConnectionKind, Message: *ev.Message}
	if s.aiQueue == nil {
		return
	}
	select {
	case s.aiQueue <- job:
	default:
		s.aiEvent(ctx, accountID, chatID, "queue", "error", "generation queue is full")
		slog.Warn("ai generation queue is full", "account", accountID, "chat", chatID)
	}
}

// aiWorker starts generation workers and fans out queued jobs with a bounded
// concurrency limit.
func (s *Service) aiWorker() {
	sem := s.aiSem
	if sem == nil {
		sem = make(chan struct{}, 4)
	}
	for {
		select {
		case <-s.stopCh:
			return
		case job := <-s.aiQueue:
			select {
			case sem <- struct{}{}:
			case <-s.stopCh:
				return
			}
			go func(j AIJob) {
				defer func() {
					<-sem
					if r := recover(); r != nil {
						slog.Error("ai generation panic", "panic", r)
					}
				}()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				go func() {
					select {
					case <-s.stopCh:
						cancel()
					case <-ctx.Done():
					}
				}()
				s.generateAIDraft(ctx, j)
			}(job)
		}
	}
}

func aiRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, fatal := range []string{
		"status 400", "status 401", "status 403", "status 404", "status 422",
		"http 400", "http 401", "http 403", "http 404", "http 422",
		"invalid api key", "invalid_api_key", "unauthorized", "forbidden", "bad request",
	} {
		if strings.Contains(s, fatal) {
			return false
		}
	}
	return true
}

func truncateAIText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}

func (s *Service) aiChatTitle(ctx context.Context, accountID, chatID string) (string, bool) {
	var raw string
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT data_json FROM chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&raw); err != nil {
		return "", false
	}
	var chat adapters.Chat
	if json.Unmarshal([]byte(raw), &chat) != nil {
		return "", false
	}
	return chat.Title, chat.Title != ""
}
