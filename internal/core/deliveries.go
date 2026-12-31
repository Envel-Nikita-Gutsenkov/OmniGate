package core

import (
	"context"
	"encoding/json"
	"strings"
)

// DeliveryItem is one entry of the unified outgoing/approval feed. It flattens
// AI reply drafts, policy approvals and outbox operations into a common shape so
// the feed can be filtered, searched and paginated in SQLite instead of loading
// every table into the browser.
type DeliveryItem struct {
	Kind         string          `json:"kind"`
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	AccountID    string          `json:"account_id"`
	ChatID       string          `json:"chat_id"`
	ChatTitle    string          `json:"chat_title,omitempty"`
	Operation    string          `json:"operation,omitempty"`
	ClientID     string          `json:"client_id,omitempty"`
	Sender       string          `json:"sender,omitempty"`
	IncomingText string          `json:"incoming_text,omitempty"`
	DraftText    string          `json:"draft_text,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	Auto         bool            `json:"auto,omitempty"`
	Error        string          `json:"error,omitempty"`
	CreatedAt    int64           `json:"created_at"`
	SentAt       int64           `json:"sent_at,omitempty"`
	UsedAt       int64           `json:"used_at,omitempty"`
}

// DeliveryPage is a paginated delivery feed result with per-tab counters.
type DeliveryPage struct {
	Items  []DeliveryItem `json:"items"`
	Total  int            `json:"total"`
	Counts map[string]int `json:"counts"`
}

type DeliveryFilter struct {
	Tab    string
	Query  string
	Limit  int
	Offset int
}

const deliveryCTE = `
WITH items AS (
	SELECT 'ai' AS kind, id, account_id, chat_id, chat_title, '' AS operation, status,
	       '' AS client_id, incoming_sender AS sender, incoming_text, draft_text, '' AS payload_json,
	       auto, error, created_at, sent_at, 0 AS used_at
	FROM ai_drafts
	UNION ALL
	SELECT 'outbox', id, account_id, chat_id, '', operation, status, client_id, '', '', '',
	       payload_json, 0, error, created_at,
	       CASE WHEN status='sent' THEN updated_at ELSE 0 END, 0
	FROM outbox
	UNION ALL
	SELECT 'approval', id, account_id, chat_id, '', operation, status, client_id, '', '', '',
	       payload_json, 0, '', created_at, 0, used_at
	FROM approvals
)`

const (
	deliveryNeedsSQL  = `((kind='ai' AND status='pending') OR (kind='approval' AND status='pending'))`
	deliveryQueueSQL  = `(kind='outbox' AND status IN ('queued','pending_approval','draft','sending'))`
	deliverySentSQL   = `((kind='ai' AND status='sent') OR (kind='outbox' AND status='sent'))`
	deliveryErrorsSQL = `((kind='outbox' AND status IN ('failed','blocked','unknown')) OR (kind='ai' AND status IN ('failed','blocked','escalated')) OR (kind='approval' AND status='rejected'))`
)

func deliveryTabSQL(tab string) string {
	switch strings.TrimSpace(tab) {
	case "needs":
		return deliveryNeedsSQL
	case "queue":
		return deliveryQueueSQL
	case "sent":
		return deliverySentSQL
	case "errors":
		return deliveryErrorsSQL
	default:
		return "1=1"
	}
}

func deliveryLikePattern(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return "%" + v + "%"
}

func (s *Service) ListDeliveries(ctx context.Context, f DeliveryFilter) (DeliveryPage, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	search := strings.TrimSpace(f.Query)

	where := ` WHERE 1=1`
	args := []any{}
	if search != "" {
		where += ` AND LOWER(COALESCE(chat_title,'')||' '||chat_id||' '||account_id||' '||COALESCE(sender,'')||' '||COALESCE(incoming_text,'')||' '||COALESCE(draft_text,'')||' '||COALESCE(operation,'')||' '||COALESCE(payload_json,'')||' '||id) LIKE ? ESCAPE '\'`
		args = append(args, deliveryLikePattern(search))
	}

	page := DeliveryPage{Items: []DeliveryItem{}, Counts: map[string]int{}}
	countSQL := deliveryCTE + `
SELECT
  COALESCE(SUM(CASE WHEN ` + deliveryNeedsSQL + ` THEN 1 ELSE 0 END), 0),
  COALESCE(SUM(CASE WHEN ` + deliveryQueueSQL + ` THEN 1 ELSE 0 END), 0),
  COALESCE(SUM(CASE WHEN ` + deliverySentSQL + ` THEN 1 ELSE 0 END), 0),
  COALESCE(SUM(CASE WHEN ` + deliveryErrorsSQL + ` THEN 1 ELSE 0 END), 0),
  COUNT(*)
FROM items` + where
	var needs, queue, sent, errors, total int
	if err := s.Store.DB.QueryRowContext(ctx, countSQL, args...).Scan(&needs, &queue, &sent, &errors, &total); err != nil {
		return page, err
	}
	page.Counts = map[string]int{
		"needs": needs, "queue": queue, "sent": sent, "errors": errors, "all": total,
	}

	listSQL := deliveryCTE + `
SELECT kind, id, account_id, chat_id, chat_title, operation, status, client_id,
       sender, incoming_text, draft_text, payload_json, auto, error, created_at, sent_at, used_at
FROM items` + where + `
  AND ` + deliveryTabSQL(f.Tab) + `
ORDER BY COALESCE(NULLIF(sent_at,0), created_at) DESC, created_at DESC, id DESC
LIMIT ? OFFSET ?`
	tabArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.Store.DB.QueryContext(ctx, listSQL, tabArgs...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var it DeliveryItem
		var auto int
		var payload string
		if err := rows.Scan(&it.Kind, &it.ID, &it.AccountID, &it.ChatID, &it.ChatTitle,
			&it.Operation, &it.Status, &it.ClientID, &it.Sender, &it.IncomingText,
			&it.DraftText, &payload, &auto, &it.Error, &it.CreatedAt, &it.SentAt,
			&it.UsedAt); err != nil {
			return page, err
		}
		it.Auto = auto == 1
		if p := strings.TrimSpace(payload); p != "" && p != "null" {
			it.Payload = json.RawMessage(p)
		}
		page.Items = append(page.Items, it)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	switch strings.TrimSpace(f.Tab) {
	case "needs":
		page.Total = needs
	case "queue":
		page.Total = queue
	case "sent":
		page.Total = sent
	case "errors":
		page.Total = errors
	default:
		page.Total = total
	}
	return page, nil
}
