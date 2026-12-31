package core

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/policies"
)

var validExportFormats = map[string]bool{
	"json": true, "jsonl": true, "csv": true, "txt": true, "markdown": true, "md": true, "html": true, "zip": true,
}

// ExportRequest selects a bounded, policy-checked export of cached messages.
type ExportRequest struct {
	AccountID    string    `json:"account_id"`
	ChatIDs      []string  `json:"chat_ids"`
	Format       string    `json:"format"`
	IncludeMedia bool      `json:"include_media,omitempty"`
	DateFrom     time.Time `json:"date_from,omitempty"`
	DateTo       time.Time `json:"date_to,omitempty"`
	Query        string    `json:"query,omitempty"`
}

type Export struct {
	ID           string   `json:"id"`
	ClientID     string   `json:"client_id"`
	AccountID    string   `json:"account_id"`
	ChatIDs      []string `json:"chat_ids"`
	Format       string   `json:"format"`
	IncludeMedia bool     `json:"include_media"`
	Status       string   `json:"status"`
	Total        int      `json:"total"`
	Done         int      `json:"done"`
	ApprovalID   string   `json:"approval_id,omitempty"`
	FileName     string   `json:"file_name,omitempty"`
	SizeBytes    int64    `json:"size_bytes,omitempty"`
	Error        string   `json:"error,omitempty"`
	Canceled     bool     `json:"canceled"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`
	ExpiresAt    int64    `json:"expires_at"`
}

type exportMessage struct {
	ChatID      string                `json:"chat_id"`
	ID          string                `json:"id"`
	Date        int64                 `json:"date"`
	SenderID    string                `json:"sender_id,omitempty"`
	Sender      string                `json:"sender_name,omitempty"`
	Text        string                `json:"text"`
	ReplyToID   string                `json:"reply_to_id,omitempty"`
	TopicID     string                `json:"topic_id,omitempty"`
	Attachments []adapters.Attachment `json:"attachments,omitempty"`
}

func (s *Service) CreateExport(ctx context.Context, id Identity, req ExportRequest) (Export, error) {
	start := time.Now()
	req.Format = strings.ToLower(strings.TrimSpace(req.Format))
	if req.Format == "" {
		req.Format = "json"
	}
	if !validExportFormats[req.Format] {
		return Export{}, fmt.Errorf("%w: unsupported format %q", ErrInvalidInput, req.Format)
	}
	if req.AccountID == "" {
		return Export{}, fmt.Errorf("%w: account_id required", ErrInvalidInput)
	}
	if len(req.ChatIDs) == 0 {
		return Export{}, fmt.Errorf("%w: chat_ids required", ErrInvalidInput)
	}
	if len(req.ChatIDs) > 50 {
		return Export{}, fmt.Errorf("%w: too many chats requested", ErrInvalidInput)
	}
	if req.IncludeMedia && req.Format != "zip" {
		req.Format = "zip"
	}
	if err := s.accountExists(ctx, req.AccountID); err != nil {
		return Export{}, err
	}
	for _, chatID := range req.ChatIDs {
		if chatID == "" {
			return Export{}, fmt.Errorf("%w: empty chat id", ErrInvalidInput)
		}
		res, err := s.authorizeOrAudit(ctx, id, policies.Input{
			Operation: "exports.create", AccountID: req.AccountID, ChatID: chatID,
			DateFrom: req.DateFrom, Now: time.Now(),
		}, start)
		if err != nil {
			return Export{}, err
		}
		if res.Decision == policies.Deny || res.Decision == policies.CacheOnly {
			return Export{}, &PolicyError{Operation: "exports.create", Result: res}
		}
		if res.Limits.HistoryDays > 0 && !req.DateFrom.IsZero() {
			cutoff := time.Now().AddDate(0, 0, -res.Limits.HistoryDays)
			if req.DateFrom.Before(cutoff) {
				return Export{}, &PolicyError{Operation: "exports.create", Result: policies.Result{Decision: policies.Deny,
					Reasons: []string{"requested range exceeds history_days"}}}
			}
		}
		if req.IncludeMedia {
			if _, err := s.authorizeOrAudit(ctx, id, policies.Input{
				Operation: "exports.include_media", AccountID: req.AccountID, ChatID: chatID, Now: time.Now(),
			}, start); err != nil {
				return Export{}, err
			}
		}
		// Selected chats must also be readable.
		if _, err := s.authorizeOrAudit(ctx, id, policies.Input{
			Operation: "messages.read", AccountID: req.AccountID, ChatID: chatID, Now: time.Now(),
		}, start); err != nil {
			return Export{}, err
		}
	}

	raw, err := json.Marshal(req)
	if err != nil {
		return Export{}, err
	}
	filterJSON, _ := json.Marshal(map[string]any{
		"chat_ids": req.ChatIDs, "date_from": req.DateFrom, "date_to": req.DateTo, "query": req.Query,
	})
	exportID := "exp-" + randomTokenHex(8)
	now := time.Now()
	status := "queued"
	var approvalID string
	decision := policies.Allow

	res, err := s.Authorize(ctx, id, policies.Input{Operation: "exports.create", AccountID: req.AccountID, Now: now})
	if err == nil {
		decision = res.Decision
	}
	// Per-chat decision may require approval even if the first check allowed.
	for _, chatID := range req.ChatIDs {
		r, e := s.Authorize(ctx, id, policies.Input{Operation: "exports.create", AccountID: req.AccountID, ChatID: chatID, Now: now})
		if e != nil {
			return Export{}, e
		}
		if r.Decision == policies.RequireApproval {
			decision = policies.RequireApproval
		}
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Export{}, err
	}
	defer tx.Rollback()
	if decision == policies.RequireApproval {
		status = "pending_approval"
		approvalID = "apr-" + randomTokenHex(8)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO approvals(id, client_id, account_id, chat_id, operation, payload_json, payload_hash, status, expires_at, created_at)
			 VALUES(?,?,?,?,?,?,?,?,?,?)`,
			approvalID, id.ID, req.AccountID, req.ChatIDs[0], "exports.create", string(raw), payloadHash(raw),
			"pending", now.Add(ApprovalTTL).Unix(), now.Unix()); err != nil {
			return Export{}, err
		}
	}
	expires := now.Add(time.Duration(s.Cfg.Storage.ExportRetentionHours) * time.Hour).Unix()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO exports(id, client_id, account_id, filter_json, format, include_media, status, approval_id, created_at, updated_at, expires_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		exportID, id.ID, req.AccountID, string(filterJSON), req.Format, boolInt(req.IncludeMedia),
		status, approvalID, now.Unix(), now.Unix(), expires); err != nil {
		return Export{}, err
	}
	if err := tx.Commit(); err != nil {
		return Export{}, err
	}
	exp, _ := s.GetExport(ctx, exportID)
	if status == "queued" {
		exp, err = s.generateExport(ctx, id, exp, req)
		if err != nil {
			return exp, err
		}
	}
	s.Audit.Record(ctx, auditEvent(id, req.AccountID, "exports.create", string(decision), exp.Status, 1, time.Since(start), "", "export="+exportID))
	return exp, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const exportCols = `id, client_id, account_id, filter_json, format, include_media, status, total, done, approval_id, file_path, size_bytes, error, canceled, created_at, updated_at, expires_at`

func (s *Service) scanExport(scan func(...any) error) (Export, string, ExportRequest, error) {
	var e Export
	var filter, format string
	var includeMedia, canceled int
	var filePath string
	if err := scan(&e.ID, &e.ClientID, &e.AccountID, &filter, &format, &includeMedia, &e.Status,
		&e.Total, &e.Done, &e.ApprovalID, &filePath, &e.SizeBytes, &e.Error, &canceled,
		&e.CreatedAt, &e.UpdatedAt, &e.ExpiresAt); err != nil {
		return e, filePath, ExportRequest{}, err
	}
	e.Format = format
	e.IncludeMedia = includeMedia == 1
	e.Canceled = canceled == 1
	var meta struct {
		ChatIDs  []string  `json:"chat_ids"`
		DateFrom time.Time `json:"date_from"`
		DateTo   time.Time `json:"date_to"`
		Query    string    `json:"query"`
	}
	_ = json.Unmarshal([]byte(filter), &meta)
	e.ChatIDs = meta.ChatIDs
	req := ExportRequest{
		AccountID: e.AccountID, ChatIDs: meta.ChatIDs, Format: e.Format,
		IncludeMedia: e.IncludeMedia, DateFrom: meta.DateFrom, DateTo: meta.DateTo, Query: meta.Query,
	}
	return e, filePath, req, nil
}

func (s *Service) GetExport(ctx context.Context, id string) (Export, error) {
	row := s.Store.DB.QueryRowContext(ctx, `SELECT `+exportCols+` FROM exports WHERE id=?`, id)
	e, _, _, err := s.scanExport(row.Scan)
	if err == sql.ErrNoRows {
		return e, ErrNotFound
	}
	return e, err
}

func (s *Service) ListExports(ctx context.Context, clientID string, limit int) ([]Export, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + exportCols + ` FROM exports`
	var args []any
	if clientID != "" {
		q += ` WHERE client_id=?`
		args = append(args, clientID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.Store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Export
	for rows.Next() {
		e, _, _, err := s.scanExport(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CancelExport cancels a queued or pending export and deletes any file.
func (s *Service) CancelExport(ctx context.Context, id Identity, exportID string) (Export, error) {
	e, err := s.GetExport(ctx, exportID)
	if err != nil {
		return e, err
	}
	if !id.IsAdmin && e.ClientID != id.ID {
		return e, fmt.Errorf("forbidden")
	}
	now := time.Now().Unix()
	res, err := s.Store.DB.ExecContext(ctx,
		`UPDATE exports SET canceled=1, status='canceled', updated_at=? WHERE id=? AND status IN ('queued','pending_approval')`,
		now, exportID)
	if err != nil {
		return e, err
	}
	if n, _ := res.RowsAffected(); n != 1 && e.Status != "canceled" {
		return e, fmt.Errorf("export cannot be canceled in status %s", e.Status)
	}
	s.Audit.Record(ctx, auditEvent(id, e.AccountID, "exports.delete", "allow", "canceled", 1, 0, "", "export="+exportID))
	return s.GetExport(ctx, exportID)
}

// DeleteExport removes the export row and its file.
func (s *Service) DeleteExport(ctx context.Context, id Identity, exportID string) error {
	e, err := s.GetExport(ctx, exportID)
	if err != nil {
		return err
	}
	if !id.IsAdmin && e.ClientID != id.ID {
		return fmt.Errorf("forbidden")
	}
	rel := s.exportRelPath(exportID, e.Format)
	_ = os.Remove(s.Cfg.AbsPath(rel))
	_, err = s.Store.DB.ExecContext(ctx, `DELETE FROM exports WHERE id=?`, exportID)
	s.Audit.Record(ctx, auditEvent(id, e.AccountID, "exports.delete", "allow", "deleted", 1, 0, "", "export="+exportID))
	return err
}

// ExportFilePath returns the absolute path and filename for an authorized download.
func (s *Service) ExportFilePath(ctx context.Context, id Identity, exportID string) (string, Export, error) {
	e, err := s.GetExport(ctx, exportID)
	if err != nil {
		return "", e, err
	}
	if !id.IsAdmin && e.ClientID != id.ID {
		return "", e, fmt.Errorf("forbidden")
	}
	if e.Status != "completed" {
		return "", e, fmt.Errorf("export is not ready (status %s)", e.Status)
	}
	if e.ExpiresAt > 0 && e.ExpiresAt < time.Now().Unix() {
		return "", e, errors.New("export expired")
	}
	if _, err := s.authorizeOrAudit(ctx, id, policies.Input{Operation: "exports.download", AccountID: e.AccountID, Now: time.Now()}, time.Now()); err != nil {
		return "", e, err
	}
	path := s.Cfg.AbsPath(s.exportRelPath(exportID, e.Format))
	if _, err := os.Stat(path); err != nil {
		return "", e, errors.New("export file missing")
	}
	return path, e, nil
}

func (s *Service) exportRelPath(exportID, format string) string {
	ext := format
	if ext == "markdown" {
		ext = "md"
	}
	if ext == "zip" {
		ext = "zip"
	}
	return filepath.Join("exports", exportID+"."+ext)
}

// processExportApprovals runs exports whose approval was granted.
func (s *Service) processExportApprovals(ctx context.Context) {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id FROM exports WHERE status='pending_approval' AND approval_id IN (
		   SELECT id FROM approvals WHERE status='approved' AND used_at=0 AND expires_at > ?
		 ) ORDER BY created_at ASC LIMIT 10`, time.Now().Unix())
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, exportID := range ids {
		exp, err := s.GetExport(ctx, exportID)
		if err != nil {
			continue
		}
		ap, err := s.getApproval(ctx, exp.ApprovalID)
		if err != nil || ap.Status != "approved" || ap.UsedAt != 0 || ap.ExpiresAt <= time.Now().Unix() {
			continue
		}
		var req ExportRequest
		if json.Unmarshal(ap.Payload, &req) != nil {
			continue
		}
		if payloadHash(ap.Payload) != ap.PayloadHash {
			continue
		}
		now := time.Now().Unix()
		// Single-use approval consumption.
		r, err := s.Store.DB.ExecContext(ctx,
			`UPDATE approvals SET used_at=? WHERE id=? AND status='approved' AND used_at=0`, now, ap.ID)
		if err != nil {
			continue
		}
		if n, _ := r.RowsAffected(); n != 1 {
			continue
		}
		var clientID string
		_ = s.Store.DB.QueryRowContext(ctx, `SELECT client_id FROM exports WHERE id=?`, exportID).Scan(&clientID)
		client, cerr := s.GetClient(ctx, clientID)
		var ident Identity
		if cerr == nil {
			policy := client.Policy.Clone()
			ident = Identity{ID: client.ID, Name: client.Name, IsAdmin: client.IsAdmin, Policy: &policy}
		} else {
			ident = Identity{ID: "approval:" + ap.DecidedBy, IsAdmin: true, Policy: &policies.Policy{Enabled: true, Permissions: allPermissions(policies.Allow)}}
		}
		_, _ = s.generateExport(ctx, ident, exp, req)
	}
}

func allPermissions(d policies.Decision) map[string]policies.Decision {
	m := map[string]policies.Decision{}
	for _, op := range policies.KnownPermissions {
		m[op] = d
	}
	return m
}

// generateExport materializes the export file from cached messages.
func (s *Service) generateExport(ctx context.Context, id Identity, exp Export, req ExportRequest) (Export, error) {
	// Re-authorize immediately before materializing.
	res, err := s.Authorize(ctx, id, policies.Input{Operation: "exports.create", AccountID: req.AccountID, Now: time.Now()})
	if err != nil && !id.IsAdmin {
		return s.failExport(ctx, exp.ID, err.Error())
	}
	if err != nil && id.IsAdmin {
		res = policies.Result{Decision: policies.Allow, CacheMode: "live"}
	}
	redaction := res.Redaction
	maxBytes := int64(s.Cfg.Storage.MaxExportMB) << 20
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	if res.Limits.MaxExportMB > 0 {
		lim := int64(res.Limits.MaxExportMB) << 20
		if lim < maxBytes {
			maxBytes = lim
		}
	}
	msgs := make([]exportMessage, 0)
	seenChats := map[string]bool{}
	mediaFiles := map[string][]byte{}
	for _, chatID := range req.ChatIDs {
		if seenChats[chatID] {
			continue
		}
		seenChats[chatID] = true
		// Re-check per-chat policy at generation time.
		if _, aerr := s.Authorize(ctx, id, policies.Input{
			Operation: "messages.read", AccountID: req.AccountID, ChatID: chatID, Now: time.Now(),
		}); aerr != nil && !id.IsAdmin {
			return s.failExport(ctx, exp.ID, "policy denied for chat "+chatID)
		}
		chatMsgs, err := s.loadExportMessages(ctx, req, chatID)
		if err != nil {
			return s.failExport(ctx, exp.ID, err.Error())
		}
		for i := range chatMsgs {
			chatMsgs[i].Text = policies.Redact(chatMsgs[i].Text, redaction)
			if req.IncludeMedia && len(chatMsgs[i].Attachments) > 0 {
				resShow, _ := s.Authorize(ctx, id, policies.Input{
					Operation: "attachments.download", AccountID: req.AccountID, ChatID: chatID, Now: time.Now(),
				})
				if id.IsAdmin || (resShow.Decision == policies.Allow || resShow.Decision == policies.AllowRedacted) {
					for _, att := range chatMsgs[i].Attachments {
						if att.ID == "" {
							continue
						}
						maxAttBytes := int64(s.Cfg.Storage.AttachmentLimitMB) << 20
						if resShow.Limits.MaximumAttachmentMB > 0 {
							m := int64(resShow.Limits.MaximumAttachmentMB) << 20
							if m < maxAttBytes {
								maxAttBytes = m
							}
						}
						var data []byte
						err := s.callAdapter(ctx, req.AccountID, "download_attachment", func(a adapters.Adapter) error {
							d, _, de := a.DownloadAttachment(ctx, chatID, chatMsgs[i].ID, att.ID, maxAttBytes)
							data = d
							return de
						})
						if err == nil && len(data) > 0 {
							mediaFiles[safeArchiveName(att.FileName, chatMsgs[i].ID+"-"+att.ID)] = data
						}
					}
				}
			}
		}
		msgs = append(msgs, chatMsgs...)
		if int64(len(msgs)) > 200000 {
			return s.failExport(ctx, exp.ID, "export too large")
		}
	}
	sort.SliceStable(msgs, func(i, j int) bool {
		if msgs[i].ChatID == msgs[j].ChatID {
			return msgs[i].Date < msgs[j].Date
		}
		return msgs[i].ChatID < msgs[j].ChatID
	})

	format := req.Format
	if format == "markdown" {
		format = "md"
	}
	content, err := s.renderExport(format, req, msgs, mediaFiles)
	if err != nil {
		return s.failExport(ctx, exp.ID, err.Error())
	}
	if int64(len(content)) > maxBytes {
		return s.failExport(ctx, exp.ID, "export exceeds maximum size")
	}
	dir := s.Cfg.AbsPath("exports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return s.failExport(ctx, exp.ID, "storage error")
	}
	rel := s.exportRelPath(exp.ID, req.Format)
	full := s.Cfg.AbsPath(rel)
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return s.failExport(ctx, exp.ID, "write error")
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return s.failExport(ctx, exp.ID, "write error")
	}
	now := time.Now().Unix()
	_, _ = s.Store.DB.ExecContext(ctx,
		`UPDATE exports SET status='completed', total=?, done=?, file_path=?, size_bytes=?, updated_at=? WHERE id=? AND canceled=0`,
		len(msgs), len(msgs), rel, int64(len(content)), now, exp.ID)
	updated, _ := s.GetExport(ctx, exp.ID)
	s.Audit.Record(ctx, auditEvent(id, req.AccountID, "exports.create", "allow", "completed", len(msgs), 0, "", "export="+exp.ID))
	return updated, nil
}

func (s *Service) failExport(ctx context.Context, exportID, msg string) (Export, error) {
	_, _ = s.Store.DB.ExecContext(ctx, `UPDATE exports SET status='failed', error=?, updated_at=? WHERE id=?`,
		truncate(msg, 300), time.Now().Unix(), exportID)
	e, _ := s.GetExport(ctx, exportID)
	return e, errors.New(msg)
}

func (s *Service) loadExportMessages(ctx context.Context, req ExportRequest, chatID string) ([]exportMessage, error) {
	query := `SELECT data_json FROM messages WHERE account_id=? AND chat_id=?`
	args := []any{req.AccountID, chatID}
	if !req.DateFrom.IsZero() {
		query += ` AND date_col >= ?`
		args = append(args, req.DateFrom.Unix())
	}
	if !req.DateTo.IsZero() {
		query += ` AND date_col <= ?`
		args = append(args, req.DateTo.Unix())
	}
	query += ` ORDER BY date_col ASC, message_id ASC`
	rows, err := s.Store.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []exportMessage
	needle := strings.ToLower(strings.TrimSpace(req.Query))
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m adapters.Message
		if json.Unmarshal([]byte(raw), &m) != nil {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(m.Text), needle) {
			continue
		}
		out = append(out, exportMessage{
			ChatID: chatID, ID: m.ID, Date: m.Date, SenderID: m.SenderID, Sender: m.SenderName,
			Text: m.Text, ReplyToID: m.ReplyToID, TopicID: m.TopicID, Attachments: m.Attachments,
		})
	}
	return out, rows.Err()
}

func sanitizeCSVCell(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return v
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	}
	return v
}

func safeArchiveName(name, fallback string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		}
		return '_'
	}, base)
	base = strings.Trim(base, ".")
	if base == "" || base == "_" {
		base = fallback
	}
	if len(base) > 100 {
		base = base[:100]
	}
	return base
}

func (s *Service) renderExport(format string, req ExportRequest, msgs []exportMessage, media map[string][]byte) ([]byte, error) {
	if format == "zip" {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		inner := req.Format
		if inner == "zip" {
			inner = "json"
		}
		body, err := s.renderExport(inner, ExportRequest{Format: inner}, msgs, nil)
		if err != nil {
			return nil, err
		}
		w, err := zw.Create("messages." + inner)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(body); err != nil {
			return nil, err
		}
		names := make([]string, 0, len(media))
		for name := range media {
			names = append(names, name)
		}
		sort.Strings(names)
		used := map[string]bool{}
		for _, name := range names {
			n := name
			for i := 1; used[n]; i++ {
				n = fmt.Sprintf("%d-%s", i, name)
			}
			used[n] = true
			w, err := zw.Create("media/" + n)
			if err != nil {
				return nil, err
			}
			if _, err := w.Write(media[name]); err != nil {
				return nil, err
			}
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	var buf bytes.Buffer
	switch format {
	case "json":
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(true)
		if err := enc.Encode(msgs); err != nil {
			return nil, err
		}
	case "jsonl":
		enc := json.NewEncoder(&buf)
		for _, m := range msgs {
			if err := enc.Encode(m); err != nil {
				return nil, err
			}
		}
	case "csv":
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"chat_id", "message_id", "date", "sender_id", "sender_name", "text", "attachments"})
		for _, m := range msgs {
			att := ""
			if len(m.Attachments) > 0 {
				att = fmt.Sprintf("%d attachment(s)", len(m.Attachments))
			}
			if err := w.Write([]string{
				sanitizeCSVCell(m.ChatID), sanitizeCSVCell(m.ID), fmt.Sprintf("%d", m.Date),
				sanitizeCSVCell(m.SenderID), sanitizeCSVCell(m.Sender), sanitizeCSVCell(m.Text), att,
			}); err != nil {
				return nil, err
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return nil, err
		}
	case "txt":
		for _, m := range msgs {
			fmt.Fprintf(&buf, "[%s] %s (%s): %s\n", m.ChatID, time.Unix(m.Date, 0).UTC().Format(time.RFC3339), m.Sender, m.Text)
		}
	case "md", "markdown":
		fmt.Fprintf(&buf, "# Message export\n\n")
		current := ""
		for _, m := range msgs {
			if m.ChatID != current {
				current = m.ChatID
				fmt.Fprintf(&buf, "\n## Chat %s\n\n", current)
			}
			fmt.Fprintf(&buf, "- **%s** (%s) — %s: %s\n", time.Unix(m.Date, 0).UTC().Format(time.RFC3339),
				m.Sender, m.ID, strings.ReplaceAll(m.Text, "\n", " "))
		}
	case "html":
		buf.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><title>Message export</title></head><body>")
		buf.WriteString("<h1>Message export</h1><table border=\"1\"><tr><th>Chat</th><th>Date</th><th>Sender</th><th>Text</th></tr>")
		for _, m := range msgs {
			fmt.Fprintf(&buf, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(m.ChatID), html.EscapeString(time.Unix(m.Date, 0).UTC().Format(time.RFC3339)),
				html.EscapeString(m.Sender), html.EscapeString(m.Text))
		}
		buf.WriteString("</table></body></html>")
	default:
		return nil, fmt.Errorf("unsupported export format %q", format)
	}
	return buf.Bytes(), nil
}
