package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"private-gateway/internal/assistant"
	"strings"
	"time"
)

const aiDraftCols = `id, account_id, chat_id, chat_title, connection_id, connection_kind, incoming_message_id,
 incoming_text, incoming_sender, draft_text, model, auto, status, error, owner_message_id, created_at, updated_at, decided_at, sent_at,
 decision, reason, confidence, evidence_json, tokens_in, tokens_out, latency_ms, dry_run,
 verify_status, verify_reason, verify_checks_json, vision_note`

func scanAIDraft(row interface{ Scan(...any) error }) (AIDraft, error) {
	var d AIDraft
	var auto, dryRun int
	var evidenceRaw, verifyChecksRaw string
	err := row.Scan(&d.ID, &d.AccountID, &d.ChatID, &d.ChatTitle, &d.ConnectionID, &d.ConnectionKind,
		&d.IncomingMessageID, &d.IncomingText, &d.IncomingSender, &d.DraftText, &d.Model, &auto,
		&d.Status, &d.Error, &d.OwnerMessageID, &d.CreatedAt, &d.UpdatedAt, &d.DecidedAt, &d.SentAt,
		&d.Decision, &d.Reason, &d.Confidence, &evidenceRaw, &d.TokensIn, &d.TokensOut, &d.LatencyMs, &dryRun,
		&d.VerifyStatus, &d.VerifyReason, &verifyChecksRaw, &d.VisionNote)
	d.Auto = auto == 1
	d.DryRun = dryRun == 1
	evidenceRaw = strings.TrimSpace(evidenceRaw)
	if evidenceRaw != "" && evidenceRaw != "null" {
		var evidence []string
		if json.Unmarshal([]byte(evidenceRaw), &evidence) == nil {
			d.Evidence = evidence
		}
	}
	verifyChecksRaw = strings.TrimSpace(verifyChecksRaw)
	if verifyChecksRaw != "" && verifyChecksRaw != "null" {
		var checks []assistant.VerifyCheck
		if json.Unmarshal([]byte(verifyChecksRaw), &checks) == nil {
			d.VerifyChecks = checks
		}
	}
	return d, err
}

// GetAIDraft loads one draft.
func (s *Service) GetAIDraft(ctx context.Context, id string) (AIDraft, error) {
	d, err := scanAIDraft(s.Store.DB.QueryRowContext(ctx, `SELECT `+aiDraftCols+` FROM ai_drafts WHERE id=?`, strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return d, ErrNotFound
	}
	return d, err
}

// ListAIDrafts lists drafts, optionally filtered by status.
func (s *Service) ListAIDrafts(ctx context.Context, status string, limit int) []AIDraft {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT ` + aiDraftCols + ` FROM ai_drafts`
	var args []any
	if st := strings.TrimSpace(status); st != "" {
		q += ` WHERE status=?`
		args = append(args, st)
	}
	q += ` ORDER BY CASE status WHEN 'pending' THEN 0 ELSE 1 END, created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return []AIDraft{}
	}
	defer rows.Close()
	out := []AIDraft{}
	for rows.Next() {
		d, err := scanAIDraft(rows)
		if err != nil {
			continue
		}
		out = append(out, d)
	}
	return out
}

func (s *Service) aiDraftExists(ctx context.Context, accountID, chatID, incomingID string) bool {
	if incomingID == "" {
		return false
	}
	var id string
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT id FROM ai_drafts WHERE account_id=? AND chat_id=? AND incoming_message_id=? LIMIT 1`,
		accountID, chatID, incomingID).Scan(&id)
	return err == nil && id != ""
}

// EditAIDraft changes the proposed text of a still-pending draft.
func (s *Service) EditAIDraft(ctx context.Context, id, text string) (AIDraft, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return AIDraft{}, fmt.Errorf("%w: draft text is required", ErrInvalidInput)
	}
	if len(text) > 8000 {
		text = text[:8000]
	}
	now := time.Now().Unix()
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE ai_drafts SET draft_text=?, updated_at=? WHERE id=? AND status='pending'`, text, now, strings.TrimSpace(id))
	if err != nil {
		return AIDraft{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, gerr := s.GetAIDraft(ctx, id); gerr != nil {
			return AIDraft{}, gerr
		}
		return AIDraft{}, fmt.Errorf("%w: only pending drafts can be edited", ErrInvalidInput)
	}
	d, err := s.GetAIDraft(ctx, id)
	if err == nil && d.OwnerMessageID != "" && d.ConnectionID != "" {
		s.aiNotifyDraft(ctx, d, false)
	}
	return d, err
}

// ApproveAIDraft atomically claims a pending draft and sends it through the
// existing secretary-aware admin send path.
func (s *Service) ApproveAIDraft(ctx context.Context, id, decidedBy string) (AIDraft, error) {
	return s.aiSendDraft(ctx, id, decidedBy, false)
}

// RejectAIDraft marks a pending draft as rejected.
func (s *Service) RejectAIDraft(ctx context.Context, id, decidedBy string) (AIDraft, error) {
	now := time.Now().Unix()
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE ai_drafts SET status='rejected', decided_at=?, updated_at=? WHERE id=? AND status='pending'`,
		now, now, strings.TrimSpace(id))
	if err != nil {
		return AIDraft{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		d, gerr := s.GetAIDraft(ctx, id)
		if gerr != nil {
			return d, gerr
		}
		return d, fmt.Errorf("%w: draft is %s", ErrInvalidInput, d.Status)
	}
	d, err := s.GetAIDraft(ctx, id)
	s.aiBumpDaily(ctx, d.AccountID, "rejected", 0)
	s.aiEvent(ctx, d.AccountID, d.ChatID, "draft_rejected", "ok", "by="+decidedBy)
	s.aiNotifyDraft(ctx, d, true)
	return d, err
}

func (s *Service) aiSendDraft(ctx context.Context, id, decidedBy string, auto bool) (AIDraft, error) {
	id = strings.TrimSpace(id)
	now := time.Now().Unix()
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE ai_drafts SET status='sending', decided_at=?, updated_at=? WHERE id=? AND status='pending'`, now, now, id)
	if err != nil {
		return AIDraft{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		d, gerr := s.GetAIDraft(ctx, id)
		if gerr != nil {
			return d, gerr
		}
		return d, fmt.Errorf("%w: draft is %s", ErrInvalidInput, d.Status)
	}
	d, err := s.GetAIDraft(ctx, id)
	if err != nil {
		return d, err
	}
	sctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	outText := d.DraftText
	if s.aiReplyForVK(ctx, d.AccountID, d.ConnectionKind) {
		outText = appendVKDisclaimer(outText)
	}
	_, sendErr := s.SendAdminMessage(sctx, Identity{ID: "ai-assistant", Name: "AI assistant", IsAdmin: true},
		d.AccountID, OutgoingRequest{Operation: "messages.send", AccountID: d.AccountID, ChatID: d.ChatID, Text: outText})
	now = time.Now().Unix()
	if sendErr != nil {
		msg := sanitizeAIText(sendErr.Error(), "")
		_, _ = s.Store.DB.ExecContext(context.Background(),
			`UPDATE ai_drafts SET status='failed', error=?, updated_at=? WHERE id=?`, msg, now, id)
		s.aiBumpDaily(context.Background(), d.AccountID, "errors", 0)
		s.aiEvent(context.Background(), d.AccountID, d.ChatID, "draft_send", "error", msg)
		updated, _ := s.GetAIDraft(context.Background(), id)
		s.aiNotifyDraft(context.Background(), updated, true)
		return updated, sendErr
	}
	_, _ = s.Store.DB.ExecContext(context.Background(),
		`UPDATE ai_drafts SET status='sent', error='', draft_text=?, sent_at=?, updated_at=? WHERE id=?`, outText, now, now, id)
	if auto {
		s.aiBumpDaily(context.Background(), d.AccountID, "sent", 1)
		s.aiEvent(context.Background(), d.AccountID, d.ChatID, "draft_autosent", "ok", "by="+decidedBy)
	} else {
		s.aiBumpDaily(context.Background(), d.AccountID, "approved", 0)
		s.aiBumpDaily(context.Background(), d.AccountID, "sent", 0)
		s.aiEvent(context.Background(), d.AccountID, d.ChatID, "draft_sent", "ok", "by="+decidedBy)
	}
	updated, _ := s.GetAIDraft(context.Background(), id)
	s.aiNotifyDraft(context.Background(), updated, true)
	return updated, nil
}
