package core

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"private-gateway/internal/adapters"
)

// StartBackground launches the single outbox worker and maintenance loop.
// Calling it more than once is safe and starts only one set of goroutines.
func (s *Service) StartBackground(ctx context.Context) {
	s.bgOnce.Do(func() {
		go s.outboxWorker()
		go s.cleanupLoop()
		go s.authSyncLoop()
		go s.observedLoop()
		go s.aiWorker()
		go s.aiOwnerLearnBackfill()
	})
}

// observedLoop ingests push updates buffered by adapters implementing
// adapters.ObservedAdapter (Telegram, Viber, VK community bot) into the local
// cache so they become visible to MCP clients and the admin UI.
func (s *Service) observedLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
		}
		s.mu.RLock()
		snapshot := make(map[string]adapters.Adapter, len(s.adapters))
		for id, a := range s.adapters {
			snapshot[id] = a
		}
		s.mu.RUnlock()
		for id, a := range snapshot {
			observed, hasObserved := a.(adapters.ObservedAdapter)
			secretary, hasSecretary := a.(adapters.SecretaryAdapter)
			if !hasObserved && !hasSecretary {
				continue
			}
			var chats []adapters.Chat
			var msgs []adapters.Message
			if hasObserved {
				chats, msgs = observed.DrainObserved()
			}
			var secEvents []adapters.SecretaryEvent
			var secState adapters.SecretaryState
			if hasSecretary {
				secEvents = secretary.DrainSecretaryEvents()
				secState = secretary.SecretaryState()
			}
			if len(chats) == 0 && len(msgs) == 0 && len(secEvents) == 0 && !hasSecretary {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if len(chats) > 0 {
				if err := s.saveChats(ctx, id, chats); err != nil {
					slog.Warn("save observed chats failed", "account", id, "error", err)
				}
			}
			buckets := make(map[string][]adapters.Message)
			for _, m := range msgs {
				if m.ID == "" {
					continue
				}
				chatID := m.ChatID
				if m.AccountID == "" {
					m.AccountID = id
				}
				buckets[chatID] = append(buckets[chatID], m)
			}
			for chatID, list := range buckets {
				if chatID == "" {
					continue
				}
				if err := s.saveMessages(ctx, id, chatID, list); err != nil {
					slog.Warn("save observed messages failed", "account", id, "chat", chatID, "error", err)
				}
			}
			if hasObserved && len(msgs) > 0 && a.Messenger() == "vk" {
				s.enqueueAIForObserved(ctx, id, msgs)
			}
			if hasSecretary {
				if len(secEvents) > 0 {
					s.ingestSecretaryEvents(ctx, id, secEvents)
				}
				s.saveSecretaryState(ctx, id, secState)
			}
			cancel()
		}
	}
}

// authSyncLoop mirrors adapter authentication states that change
// asynchronously (for example TDLib waiting for a code, 2FA or QR confirmation)
// into the accounts table so the admin UI can follow login progress.
func (s *Service) authSyncLoop() {
	type synced struct {
		adapter adapters.Adapter
		state   adapters.AuthState
		status  string
	}
	last := map[string]synced{}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
		}
		s.mu.RLock()
		snapshot := make(map[string]adapters.Adapter, len(s.adapters))
		for id, a := range s.adapters {
			snapshot[id] = a
		}
		s.mu.RUnlock()
		for id := range last {
			if _, ok := snapshot[id]; !ok {
				delete(last, id)
			}
		}
		for id, a := range snapshot {
			state := a.AuthState()
			status := "pending_auth"
			switch state {
			case adapters.AuthReady:
				status = "connected"
			case adapters.AuthError:
				status = "error"
			}
			prev, ok := last[id]
			if ok && prev.adapter == a && prev.state == state && prev.status == status {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s.setAccountState(ctx, id, status, string(state))
			cancel()
			last[id] = synced{adapter: a, state: state, status: status}
		}
	}
}

func (s *Service) outboxWorker() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			if err := s.ProcessOutboxOnce(ctx); err != nil {
				slog.Warn("outbox worker iteration failed", "error", err)
			}
			cancel()
		}
	}
}

func (s *Service) cleanupLoop() {
	// Run one pass shortly after start, then every 10 minutes.
	initial := time.NewTimer(5 * time.Second)
	defer initial.Stop()
	select {
	case <-s.stopCh:
		return
	case <-initial.C:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	s.cleanupOnce(ctx)
	cancel()
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			s.cleanupOnce(ctx)
			cancel()
		}
	}
}

// cleanupOnce enforces retention and expiry policies. Failures are logged and
// never crash the gateway.
func (s *Service) cleanupOnce(ctx context.Context) {
	now := time.Now()
	nowUnix := now.Unix()

	// Expired exports: remove file and row.
	expiredDir, _ := s.exportRowsExpired(ctx, nowUnix)
	_ = expiredDir

	// Cached messages beyond retention window.
	if s.Cfg.Storage.RetentionDays > 0 {
		cutoff := now.AddDate(0, 0, -s.Cfg.Storage.RetentionDays).Unix()
		if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM messages WHERE date_col > 0 AND date_col < ? AND message_id NOT LIKE 'import:%'
			AND NOT EXISTS (SELECT 1 FROM ai_chat_settings st WHERE st.always_store=1 AND st.account_id=messages.account_id AND st.chat_id=messages.chat_id)`, cutoff); err != nil {
			slog.Warn("cleanup messages failed", "error", err)
		}
	}

	// Approval expiry and stale outbox bookkeeping.
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE approvals SET status='expired', decided_at=? WHERE status='pending' AND expires_at <= ?`, nowUnix, nowUnix)

	// Expired/revoked admin sessions.
	_, _ = s.Store.DB.ExecContext(ctx,
		`DELETE FROM sessions WHERE expires_at < ? OR (revoked = 1 AND expires_at < ?)`, nowUnix, now.Add(24*time.Hour).Unix())

	// Audit retention (kept longer than messages, bounded to avoid disk growth).
	if s.Cfg.Storage.RetentionDays > 0 {
		cutoff := now.AddDate(0, 0, -(s.Cfg.Storage.RetentionDays + 60)).Unix()
		_, _ = s.Store.DB.ExecContext(ctx, `DELETE FROM audit WHERE ts < ?`, cutoff)
	}
	_, _ = s.Store.DB.ExecContext(ctx,
		`DELETE FROM refresh_state WHERE last_refresh < ?`, now.AddDate(0, 0, -s.Cfg.Storage.RetentionDays-1).Unix())

	s.cleanupSecretary(ctx, now, nowUnix)
	if _, err := s.aiSanitizeKnowledge(ctx); err != nil {
		slog.Warn("ai knowledge sanitize failed", "error", err)
	}
	// AI assistant logs/events are retained for 30 days.
	_, _ = s.Store.DB.ExecContext(ctx,
		`DELETE FROM ai_events WHERE ts < ?`, now.AddDate(0, 0, -30).Unix())
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE ai_drafts SET status='expired', updated_at=? WHERE status='pending' AND created_at < ?`,
		nowUnix, now.AddDate(0, 0, -30).Unix())
	s.Sched.Cleanup(ctx)
	s.Store.DB.SetMaxIdleConns(2)
}

// exportRowsExpired deletes expired export rows and their files.
func (s *Service) exportRowsExpired(ctx context.Context, nowUnix int64) (int, error) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT id, file_path FROM exports WHERE expires_at > 0 AND expires_at <= ?`, nowUnix)
	if err != nil {
		return 0, err
	}
	type victim struct{ id, path string }
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.path); err == nil {
			victims = append(victims, v)
		}
	}
	rows.Close()
	n := 0
	for _, v := range victims {
		if v.path != "" {
			safe := filepath.Clean(s.Cfg.AbsPath(v.path))
			// Only remove files inside the configured data directory.
			root := filepath.Clean(s.Cfg.Storage.DataDir)
			if rel, err := filepath.Rel(root, safe); err == nil && rel != "." && len(rel) > 0 && rel[0] != '.' && filepath.IsAbs(safe) == filepath.IsAbs(root) {
				_ = os.Remove(safe)
			}
		}
		if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM exports WHERE id=?`, v.id); err == nil {
			n++
		}
	}
	return n, nil
}
