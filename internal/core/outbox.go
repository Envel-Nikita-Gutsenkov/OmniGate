package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/policies"
	"private-gateway/internal/scheduler"
)

const ApprovalTTL = 15 * time.Minute

var outgoingOps = map[string]bool{
	"messages.send": true, "messages.reply": true, "messages.edit_own": true,
	"messages.delete_own": true, "messages.forward": true, "messages.react": true,
	"messages.pin": true, "messages.schedule": true, "attachments.send": true,
}

// Approval is a single-use, expiring authorization for one exact payload.
type Approval struct {
	ID          string          `json:"id"`
	ClientID    string          `json:"client_id"`
	AccountID   string          `json:"account_id"`
	ChatID      string          `json:"chat_id"`
	Operation   string          `json:"operation"`
	Payload     json.RawMessage `json:"payload"`
	PayloadHash string          `json:"payload_hash"`
	Status      string          `json:"status"`
	ExpiresAt   int64           `json:"expires_at"`
	CreatedAt   int64           `json:"created_at"`
	DecidedAt   int64           `json:"decided_at,omitempty"`
	DecidedBy   string          `json:"decided_by,omitempty"`
	UsedAt      int64           `json:"used_at,omitempty"`
}

// OutboxItem is a persistent outgoing operation with idempotency.
type OutboxItem struct {
	ID             string          `json:"id"`
	ClientID       string          `json:"client_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	AccountID      string          `json:"account_id"`
	ChatID         string          `json:"chat_id"`
	Operation      string          `json:"operation"`
	Payload        json.RawMessage `json:"payload"`
	PayloadHash    string          `json:"payload_hash"`
	Status         string          `json:"status"`
	ApprovalID     string          `json:"approval_id,omitempty"`
	Result         json.RawMessage `json:"result,omitempty"`
	Error          string          `json:"error,omitempty"`
	Attempts       int             `json:"attempts"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
}

type OutgoingRequest struct {
	Operation      string `json:"operation"`
	AccountID      string `json:"account_id"`
	ChatID         string `json:"chat_id"`
	MessageID      string `json:"message_id,omitempty"`
	Text           string `json:"text,omitempty"`
	Format         string `json:"format,omitempty"`
	ReplyToID      string `json:"reply_to_id,omitempty"`
	Emoji          string `json:"emoji,omitempty"`
	FromChatID     string `json:"from_chat_id,omitempty"`
	AttachmentName string `json:"attachment_name,omitempty"`
	AttachmentMime string `json:"attachment_mime,omitempty"`
	AttachmentData []byte `json:"attachment_data,omitempty"`
	ScheduledAt    int64  `json:"scheduled_at,omitempty"`
	TopicID        string `json:"topic_id,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type SubmitResult struct {
	Outbox   OutboxItem `json:"outbox"`
	Approval *Approval  `json:"approval,omitempty"`
	Decision string     `json:"decision"`
}

func validateOutgoing(req OutgoingRequest) error {
	if !outgoingOps[req.Operation] {
		return fmt.Errorf("%w: unsupported outgoing operation %q", ErrInvalidInput, req.Operation)
	}
	if req.AccountID == "" {
		return fmt.Errorf("%w: account_id required", ErrInvalidInput)
	}
	if req.ChatID == "" {
		return fmt.Errorf("%w: chat_id required", ErrInvalidInput)
	}
	switch req.Operation {
	case "messages.edit_own", "messages.delete_own", "messages.react", "messages.pin":
		if req.MessageID == "" {
			return fmt.Errorf("%w: message_id required", ErrInvalidInput)
		}
	}
	switch req.Operation {
	case "messages.send", "messages.reply", "messages.edit_own", "messages.schedule":
		if strings.TrimSpace(req.Text) == "" {
			return fmt.Errorf("%w: text required", ErrInvalidInput)
		}
	}
	if req.Operation == "attachments.send" && (req.AttachmentName == "" || len(req.AttachmentData) == 0) {
		return fmt.Errorf("%w: attachment required", ErrInvalidInput)
	}
	if req.Operation == "messages.react" && strings.TrimSpace(req.Emoji) == "" {
		return fmt.Errorf("%w: emoji required", ErrInvalidInput)
	}
	if req.Operation == "messages.forward" && req.FromChatID == "" {
		return fmt.Errorf("%w: from_chat_id required", ErrInvalidInput)
	}
	if req.ScheduledAt < 0 {
		return fmt.Errorf("%w: scheduled_at must be positive", ErrInvalidInput)
	}
	return nil
}

func inputForOutgoing(req OutgoingRequest) policies.Input {
	mt := "text"
	if req.Operation == "attachments.send" {
		mt = "attachment"
	}
	return policies.Input{
		Operation: req.Operation, AccountID: req.AccountID, ChatID: req.ChatID,
		MessageType: mt, AttachmentMB: int((int64(len(req.AttachmentData)) + 512*1024 - 1) / (512 * 1024)),
		Now: time.Now(),
	}
}

// SubmitOutgoing validates, checks policy, and stores a durable outbox item.
// It either queues the operation or creates an approval request. Identical
// idempotency keys for the same client never create duplicates.
func (s *Service) SubmitOutgoing(ctx context.Context, id Identity, req OutgoingRequest) (SubmitResult, error) {
	start := time.Now()
	if err := validateOutgoing(req); err != nil {
		return SubmitResult{}, err
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = "auto-" + randomTokenHex(8)
	}
	if len(req.IdempotencyKey) > 128 {
		return SubmitResult{}, fmt.Errorf("%w: idempotency_key too long", ErrInvalidInput)
	}
	if len(req.AttachmentData) > s.Cfg.Storage.AttachmentLimitMB<<20 {
		return SubmitResult{}, fmt.Errorf("%w: attachment exceeds size limit", ErrInvalidInput)
	}
	if err := s.accountExists(ctx, req.AccountID); err != nil {
		return SubmitResult{}, err
	}
	in := inputForOutgoing(req)
	res, err := s.authorizeOrAudit(ctx, id, in, start)
	if err != nil {
		return SubmitResult{}, err
	}
	if res.Decision != policies.Allow && res.Decision != policies.RequireApproval {
		s.metrics.denied.Add(1)
		return SubmitResult{}, &PolicyError{Operation: req.Operation, Result: policies.Result{Decision: policies.Deny, Reasons: []string{"operation decision not allowed: " + string(res.Decision)}}}
	}
	payload, poptions, err := encodePayload(req)
	if err != nil {
		return SubmitResult{}, err
	}
	_ = poptions

	now := time.Now().Unix()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return SubmitResult{}, err
	}
	defer tx.Rollback()

	// Idempotent replay: return existing row if key already used.
	if existing, eerr := s.scanOutboxRow(ctx, tx.QueryRowContext(ctx,
		`SELECT id, client_id, idempotency_key, account_id, chat_id, operation, payload_json, payload_hash, status,
		        approval_id, result_json, error, attempts, created_at, updated_at
		 FROM outbox WHERE client_id=? AND idempotency_key=?`, id.ID, req.IdempotencyKey)); eerr == nil {
		if existing.PayloadHash != payloadHash(payload) {
			return SubmitResult{}, fmt.Errorf("%w: idempotency key already used with different payload", ErrInvalidInput)
		}
		ap, _ := s.getApproval(ctx, existing.ApprovalID)
		_ = tx.Commit()
		return SubmitResult{Outbox: existing, Approval: ap, Decision: existing.Status}, nil
	} else if eerr != sql.ErrNoRows {
		return SubmitResult{}, eerr
	}

	outboxID := "out-" + randomTokenHex(8)
	status := "queued"
	var approvalID string
	if res.Decision == policies.RequireApproval {
		status = "pending_approval"
		approvalID = "apr-" + randomTokenHex(8)
		s.metrics.approvalNeeded.Add(1)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO approvals(id, client_id, account_id, chat_id, operation, payload_json, payload_hash, status, expires_at, created_at)
			 VALUES(?,?,?,?,?,?,?,?,?,?)`,
			approvalID, id.ID, req.AccountID, req.ChatID, req.Operation, string(payload), payloadHash(payload),
			"pending", time.Now().Add(ApprovalTTL).Unix(), now); err != nil {
			return SubmitResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO outbox(id, client_id, idempotency_key, account_id, chat_id, operation, payload_json, payload_hash, status, approval_id, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		outboxID, id.ID, req.IdempotencyKey, req.AccountID, req.ChatID, req.Operation, string(payload),
		payloadHash(payload), status, approvalID, now, now); err != nil {
		return SubmitResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return SubmitResult{}, err
	}
	item, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil {
		return SubmitResult{}, err
	}
	var ap *Approval
	if approvalID != "" {
		ap, _ = s.getApproval(ctx, approvalID)
	}
	s.Audit.Record(ctx, auditEvent(id, req.AccountID, req.Operation, string(res.Decision), "queued", 0, time.Since(start), "", ""))
	return SubmitResult{Outbox: item, Approval: ap, Decision: string(res.Decision)}, nil
}

func encodePayload(req OutgoingRequest) (json.RawMessage, string, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, "", err
	}
	return raw, payloadHash(raw), nil
}

func decodePayload(raw json.RawMessage) (OutgoingRequest, error) {
	var req OutgoingRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return req, err
	}
	return req, nil
}

const outboxCols = `id, client_id, idempotency_key, account_id, chat_id, operation, payload_json, payload_hash, status,
 approval_id, result_json, error, attempts, created_at, updated_at`

func (s *Service) scanOutboxRow(ctx context.Context, row *sql.Row) (OutboxItem, error) {
	var it OutboxItem
	var payload, result string
	err := row.Scan(&it.ID, &it.ClientID, &it.IdempotencyKey, &it.AccountID, &it.ChatID, &it.Operation,
		&payload, &it.PayloadHash, &it.Status, &it.ApprovalID, &result, &it.Error, &it.Attempts, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return it, err
	}
	it.Payload = json.RawMessage(payload)
	if result != "" {
		it.Result = json.RawMessage(result)
	}
	return it, nil
}

func (s *Service) GetOutboxItem(ctx context.Context, id string) (OutboxItem, error) {
	it, err := s.scanOutboxRow(ctx, s.Store.DB.QueryRowContext(ctx, `SELECT `+outboxCols+` FROM outbox WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return it, ErrNotFound
	}
	return it, err
}

func (s *Service) ListOutbox(ctx context.Context, status string, limit int) ([]OutboxItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + outboxCols + ` FROM outbox`
	var args []any
	if status != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxItem
	for rows.Next() {
		var it OutboxItem
		var payload, result string
		if err := rows.Scan(&it.ID, &it.ClientID, &it.IdempotencyKey, &it.AccountID, &it.ChatID, &it.Operation,
			&payload, &it.PayloadHash, &it.Status, &it.ApprovalID, &result, &it.Error, &it.Attempts, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.Payload = json.RawMessage(payload)
		if result != "" {
			it.Result = json.RawMessage(result)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

const approvalCols = `id, client_id, account_id, chat_id, operation, payload_json, payload_hash, status, expires_at, created_at, decided_at, decided_by, used_at`

func (s *Service) scanApprovalRow(row *sql.Row) (Approval, error) {
	var a Approval
	var payload string
	err := row.Scan(&a.ID, &a.ClientID, &a.AccountID, &a.ChatID, &a.Operation, &payload, &a.PayloadHash,
		&a.Status, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt, &a.DecidedBy, &a.UsedAt)
	if err != nil {
		return a, err
	}
	a.Payload = json.RawMessage(payload)
	return a, nil
}

func (s *Service) getApproval(ctx context.Context, id string) (*Approval, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	a, err := s.scanApprovalRow(s.Store.DB.QueryRowContext(ctx, `SELECT `+approvalCols+` FROM approvals WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.Status == "pending" && a.ExpiresAt < time.Now().Unix() {
		a.Status = "expired"
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE approvals SET status='expired', decided_at=? WHERE id=? AND status='pending'`, time.Now().Unix(), id)
	}
	return &a, nil
}

func (s *Service) ListApprovals(ctx context.Context, status string, limit int) ([]Approval, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + approvalCols + ` FROM approvals`
	var args []any
	if status != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Approval
	now := time.Now().Unix()
	for rows.Next() {
		var a Approval
		var payload string
		if err := rows.Scan(&a.ID, &a.ClientID, &a.AccountID, &a.ChatID, &a.Operation, &payload, &a.PayloadHash,
			&a.Status, &a.ExpiresAt, &a.CreatedAt, &a.DecidedAt, &a.DecidedBy, &a.UsedAt); err != nil {
			return nil, err
		}
		a.Payload = json.RawMessage(payload)
		if a.Status == "pending" && a.ExpiresAt < now {
			a.Status = "expired"
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DecideApproval approves or rejects a pending request. Only the local
// administrator identity may call it; MCP/AI clients never can.
func (s *Service) DecideApproval(ctx context.Context, admin Identity, approvalID string, approve bool) (Approval, error) {
	if !admin.IsAdmin {
		return Approval{}, fmt.Errorf("only administrator may decide approvals")
	}
	start := time.Now()
	ap, err := s.getApproval(ctx, approvalID)
	if err != nil {
		return Approval{}, err
	}
	if ap.Status != "pending" {
		return *ap, fmt.Errorf("approval is %s", ap.Status)
	}
	if ap.ExpiresAt < time.Now().Unix() {
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE approvals SET status='expired', decided_at=? WHERE id=?`, time.Now().Unix(), approvalID)
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE outbox SET status='canceled', error='approval expired', updated_at=? WHERE approval_id=? AND status IN ('pending_approval','queued')`, time.Now().Unix(), approvalID)
		return Approval{}, errors.New("approval expired")
	}
	now := time.Now().Unix()
	newStatus := "rejected"
	outboxStatus := "canceled"
	if approve {
		newStatus = "approved"
		outboxStatus = "queued"
	}
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE approvals SET status=?, decided_at=?, decided_by=? WHERE id=? AND status='pending'`,
		newStatus, now, admin.Name, approvalID)
	if err != nil {
		return Approval{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return Approval{}, errors.New("approval already decided")
	}
	// Bind execution to the exact payload hash recorded at request time.
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET status=?, updated_at=?
		 WHERE approval_id=? AND status='pending_approval' AND payload_hash=?`,
		outboxStatus, now, approvalID, ap.PayloadHash)
	s.Audit.Record(ctx, auditEvent(admin, ap.AccountID, "approvals.decide", newStatus, newStatus, 1, time.Since(start), "", ""))
	updated, _ := s.getApproval(ctx, approvalID)
	if updated != nil {
		return *updated, nil
	}
	return *ap, nil
}

// RevokeApproval invalidates an approved or pending approval and cancels any
// outbox item that has not started sending.
func (s *Service) RevokeApproval(ctx context.Context, admin Identity, approvalID string) error {
	if !admin.IsAdmin {
		return fmt.Errorf("only administrator may revoke approvals")
	}
	ap, err := s.getApproval(ctx, approvalID)
	if err != nil {
		return err
	}
	if ap.UsedAt != 0 {
		return errors.New("approval already used")
	}
	now := time.Now().Unix()
	if _, err := s.Store.DB.ExecContext(ctx, `UPDATE approvals SET status='revoked', decided_at=? WHERE id=?`, now, approvalID); err != nil {
		return err
	}
	_, _ = s.Store.DB.ExecContext(ctx, `UPDATE outbox SET status='canceled', error='approval revoked', updated_at=? WHERE approval_id=? AND status IN ('pending_approval','queued')`, now, approvalID)
	return nil
}

// GetApproval returns one approval (admin or owning client via service check).
func (s *Service) GetApproval(ctx context.Context, approvalID string) (*Approval, error) {
	return s.getApproval(ctx, approvalID)
}

// CancelOutboxItem cancels a draft or queued item that has not been sent.
func (s *Service) CancelOutboxItem(ctx context.Context, id Identity, outboxID string) (OutboxItem, error) {
	it, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil {
		return it, err
	}
	if !id.IsAdmin && it.ClientID != id.ID {
		return it, fmt.Errorf("forbidden")
	}
	if it.Status != "draft" && it.Status != "queued" && it.Status != "pending_approval" {
		return it, fmt.Errorf("outbox item cannot be canceled in status %s", it.Status)
	}
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx, `UPDATE outbox SET status='canceled', updated_at=? WHERE id=? AND status IN ('draft','queued','pending_approval')`, now, outboxID)
	if err != nil {
		return it, err
	}
	if it.ApprovalID != "" {
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE approvals SET status='revoked', decided_at=? WHERE id=? AND status IN ('pending','approved') AND used_at=0`, now, it.ApprovalID)
	}
	return s.GetOutboxItem(ctx, outboxID)
}

// CreateDraft stores an unapproved draft; no messenger call occurs.
func (s *Service) CreateDraft(ctx context.Context, id Identity, req OutgoingRequest) (OutboxItem, error) {
	if err := validateOutgoing(req); err != nil {
		return OutboxItem{}, err
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = "draft-" + randomTokenHex(8)
	}
	res, err := s.Authorize(ctx, id, inputForOutgoing(req))
	if err != nil {
		return OutboxItem{}, err
	}
	if res.Decision == policies.Deny || res.Decision == policies.CacheOnly {
		return OutboxItem{}, &PolicyError{Operation: req.Operation, Result: res}
	}
	payload, _, err := encodePayload(req)
	if err != nil {
		return OutboxItem{}, err
	}
	now := time.Now().Unix()
	outboxID := "out-" + randomTokenHex(8)
	_, err = s.Store.DB.ExecContext(ctx,
		`INSERT INTO outbox(id, client_id, idempotency_key, account_id, chat_id, operation, payload_json, payload_hash, status, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		outboxID, id.ID, req.IdempotencyKey, req.AccountID, req.ChatID, req.Operation, string(payload), payloadHash(payload), "draft", now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return OutboxItem{}, fmt.Errorf("%w: idempotency key already used", ErrInvalidInput)
		}
		return OutboxItem{}, err
	}
	return s.GetOutboxItem(ctx, outboxID)
}

// UpdateDraft replaces the payload of an unapproved draft.
func (s *Service) UpdateDraft(ctx context.Context, id Identity, outboxID string, req OutgoingRequest) (OutboxItem, error) {
	if err := validateOutgoing(req); err != nil {
		return OutboxItem{}, err
	}
	it, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil {
		return it, err
	}
	if it.ClientID != id.ID {
		return it, fmt.Errorf("forbidden")
	}
	if it.Status != "draft" {
		return it, fmt.Errorf("only drafts can be updated (status %s)", it.Status)
	}
	res, err := s.Authorize(ctx, id, inputForOutgoing(req))
	if err != nil {
		return it, err
	}
	if res.Decision == policies.Deny || res.Decision == policies.CacheOnly {
		return it, &PolicyError{Operation: req.Operation, Result: res}
	}
	payload, _, err := encodePayload(req)
	if err != nil {
		return it, err
	}
	now := time.Now().Unix()
	_, err = s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET operation=?, payload_json=?, payload_hash=?, account_id=?, chat_id=?, updated_at=? WHERE id=? AND status='draft'`,
		req.Operation, string(payload), payloadHash(payload), req.AccountID, req.ChatID, now, outboxID)
	if err != nil {
		return it, err
	}
	return s.GetOutboxItem(ctx, outboxID)
}

// SendDraft converts a draft into a normal authorization/approval flow.
func (s *Service) SendDraft(ctx context.Context, id Identity, outboxID string) (SubmitResult, error) {
	it, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil {
		return SubmitResult{}, err
	}
	if it.ClientID != id.ID {
		return SubmitResult{}, fmt.Errorf("forbidden")
	}
	if it.Status != "draft" {
		return SubmitResult{}, fmt.Errorf("not a draft")
	}
	req, err := decodePayload(it.Payload)
	if err != nil {
		return SubmitResult{}, err
	}
	req.IdempotencyKey = it.IdempotencyKey
	// Remove draft placeholder using same idempotency key then resubmit.
	if _, err := s.Store.DB.ExecContext(ctx, `DELETE FROM outbox WHERE id=? AND status='draft'`, outboxID); err != nil {
		return SubmitResult{}, err
	}
	return s.SubmitOutgoing(ctx, id, req)
}

// ProcessOutboxOnce reconciles approved items and executes queued items.
func (s *Service) ProcessOutboxOnce(ctx context.Context) error {
	s.processExportApprovals(ctx)
	now := time.Now().Unix()
	// Expire stale approvals.
	_, _ = s.Store.DB.ExecContext(ctx, `UPDATE approvals SET status='expired', decided_at=? WHERE status='pending' AND expires_at <= ?`, now, now)
	_, _ = s.Store.DB.ExecContext(ctx, `UPDATE outbox SET status='canceled', error='approval expired', updated_at=? WHERE status='pending_approval' AND approval_id IN (SELECT id FROM approvals WHERE status='expired')`, now)
	// Reconcile approved -> queued if a previous process crashed between updates.
	if _, err := s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET status='queued', updated_at=?
		 WHERE status='pending_approval' AND approval_id IN (
		   SELECT id FROM approvals WHERE status='approved' AND used_at=0 AND expires_at > ?
		 ) AND payload_hash = (SELECT payload_hash FROM approvals WHERE approvals.id = outbox.approval_id)`,
		now, now); err != nil {
		return err
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id FROM outbox WHERE status='queued' ORDER BY created_at ASC LIMIT ?`, 20)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stopCh:
			return nil
		default:
		}
		s.executeOutboxItem(ctx, id)
	}
	return nil
}

func (s *Service) failOutbox(ctx context.Context, id, status, errMsg, category string) {
	now := time.Now().Unix()
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET status=?, error=?, attempts=attempts+1, updated_at=? WHERE id=?`,
		status, truncate(errMsg, 300), now, id)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Service) executeOutboxItem(ctx context.Context, outboxID string) {
	it, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil || it.Status != "queued" {
		return
	}
	start := time.Now()
	// Re-resolve the client: disabled/deleted/expired clients cannot execute.
	client, err := s.GetClient(ctx, it.ClientID)
	if err != nil || !client.Enabled || (client.ExpiresAt > 0 && time.Now().Unix() > client.ExpiresAt) {
		s.failOutbox(ctx, outboxID, "failed", "client disabled or expired", "client_invalid")
		return
	}
	policy := client.Policy.Clone()
	identity := Identity{ID: client.ID, Name: client.Name, IsAdmin: client.IsAdmin, Policy: &policy, ViaMCP: true}
	req, err := decodePayload(it.Payload)
	if err != nil {
		s.failOutbox(ctx, outboxID, "failed", "invalid payload", "invalid_input")
		return
	}
	// Re-evaluate policy immediately before execution.
	res, err := s.Authorize(ctx, identity, inputForOutgoing(req))
	if err != nil {
		s.failOutbox(ctx, outboxID, "failed", err.Error(), "policy_denied")
		s.Audit.Record(ctx, auditEvent(identity, it.AccountID, it.Operation, string(res.Decision), "denied", 0, time.Since(start), "policy_denied", ""))
		return
	}
	if res.Decision == policies.Deny || res.Decision == policies.CacheOnly {
		s.failOutbox(ctx, outboxID, "failed", "policy denied at execution", "policy_denied")
		return
	}
	// Any approval must match the exact payload and be approved/unused/unexpired.
	if it.ApprovalID != "" {
		ap, err := s.getApproval(ctx, it.ApprovalID)
		if err != nil {
			s.failOutbox(ctx, outboxID, "failed", "approval missing", "approval_invalid")
			return
		}
		if ap.Status != "approved" || ap.UsedAt != 0 || ap.ExpiresAt <= time.Now().Unix() || ap.PayloadHash != it.PayloadHash || ap.Payload != nil && payloadHash(ap.Payload) != it.PayloadHash {
			s.failOutbox(ctx, outboxID, "failed", "approval not valid for this payload", "approval_invalid")
			return
		}
		now := time.Now().Unix()
		r, err := s.Store.DB.ExecContext(ctx,
			`UPDATE approvals SET used_at=? WHERE id=? AND status='approved' AND used_at=0 AND payload_hash=?`,
			now, ap.ID, it.PayloadHash)
		if err != nil {
			s.failOutbox(ctx, outboxID, "failed", "approval consume failed", "approval_invalid")
			return
		}
		if n, _ := r.RowsAffected(); n != 1 {
			s.failOutbox(ctx, outboxID, "failed", "approval already used", "approval_invalid")
			return
		}
	} else if res.Decision == policies.RequireApproval {
		s.failOutbox(ctx, outboxID, "failed", "policy now requires approval", "policy_denied")
		return
	}

	r, err := s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET status='sending', attempts=attempts+1, updated_at=? WHERE id=? AND status='queued'`,
		time.Now().Unix(), outboxID)
	if err != nil {
		return
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return
	}

	var sent adapters.Message
	err = s.callAdapter(ctx, it.AccountID, it.Operation, func(a adapters.Adapter) error {
		opCtx, ctxErr := s.secretaryOutboxContext(ctx, it.AccountID, req)
		if ctxErr != nil {
			return ctxErr
		}
		switch req.Operation {
		case "messages.send", "messages.schedule", "attachments.send":
			sr := adapters.SendRequest{ChatID: req.ChatID, Text: req.Text, Format: req.Format,
				ReplyToID: req.ReplyToID, TopicID: req.TopicID, IdempotencyKey: it.IdempotencyKey}
			if req.Operation == "messages.schedule" {
				sr.ScheduledAt = req.ScheduledAt
				if sr.ScheduledAt == 0 {
					return fmt.Errorf("%w: scheduled_at required", ErrInvalidInput)
				}
			}
			if req.Operation == "attachments.send" {
				sr.AttachmentName = req.AttachmentName
				sr.AttachmentMime = req.AttachmentMime
				sr.AttachmentData = req.AttachmentData
			}
			m, e := a.SendMessage(opCtx, sr)
			sent = m
			return e
		case "messages.reply":
			replyTo := req.ReplyToID
			if replyTo == "" {
				replyTo = req.MessageID
			}
			m, e := a.SendMessage(opCtx, adapters.SendRequest{ChatID: req.ChatID, Text: req.Text, Format: req.Format,
				ReplyToID: replyTo, TopicID: req.TopicID, IdempotencyKey: it.IdempotencyKey})
			sent = m
			return e
		case "messages.edit_own":
			m, e := a.EditMessage(opCtx, req.ChatID, req.MessageID, req.Text)
			sent = m
			return e
		case "messages.delete_own":
			return a.DeleteMessage(opCtx, req.ChatID, req.MessageID)
		case "messages.forward":
			m, e := a.ForwardMessage(opCtx, req.FromChatID, req.MessageID, req.ChatID)
			sent = m
			return e
		case "messages.react":
			return a.AddReaction(opCtx, req.ChatID, req.MessageID, req.Emoji)
		case "messages.pin":
			return adapters.ErrUnsupported
		default:
			return adapters.ErrUnsupported
		}
	})
	now := time.Now().Unix()
	if err != nil {
		status := "unknown"
		// Known pre-submission rejections are safe to mark failed; uncertain
		// network outcomes are never automatically retried.
		switch {
		case errors.Is(err, adapters.ErrUnsupported), errors.Is(err, adapters.ErrNotAuthenticated),
			errors.Is(err, scheduler.ErrLocalRateLimit), errors.Is(err, scheduler.ErrCooldown),
			errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrInvalidInput):
			status = "failed"
		default:
			var cd *scheduler.CooldownError
			var rl *adapters.RateLimitError
			var pe *PolicyError
			if errors.As(err, &cd) || errors.As(err, &rl) || errors.As(err, &pe) {
				status = "failed"
			}
		}
		_, _ = s.Store.DB.ExecContext(ctx, `UPDATE outbox SET status=?, error=?, updated_at=? WHERE id=?`,
			status, truncate(err.Error(), 300), now, outboxID)
		s.Audit.Record(ctx, auditEvent(identity, it.AccountID, it.Operation, string(res.Decision), status, 0, time.Since(start), errorCategory(err), ""))
		return
	}
	result, _ := json.Marshal(sent)
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE outbox SET status='sent', result_json=?, error='', updated_at=? WHERE id=?`,
		string(result), now, outboxID)
	s.Audit.Record(ctx, auditEvent(identity, it.AccountID, it.Operation, string(res.Decision), "sent", 1, time.Since(start), "", ""))
}

// RetryOutbox resubmits a failed item only if policy and approval permit it.
func (s *Service) RetryOutbox(ctx context.Context, id Identity, outboxID string) (SubmitResult, error) {
	it, err := s.GetOutboxItem(ctx, outboxID)
	if err != nil {
		return SubmitResult{}, err
	}
	if !id.IsAdmin && it.ClientID != id.ID {
		return SubmitResult{}, fmt.Errorf("forbidden")
	}
	if it.Status != "failed" {
		return SubmitResult{}, fmt.Errorf("only failed items can be retried explicitly (status %s)", it.Status)
	}
	req, err := decodePayload(it.Payload)
	if err != nil {
		return SubmitResult{}, err
	}
	// New idempotency key revision because the previous attempt was recorded failed.
	req.IdempotencyKey = it.IdempotencyKey + "-r" + randomTokenHex(4)
	return s.SubmitOutgoing(ctx, id, req)
}
