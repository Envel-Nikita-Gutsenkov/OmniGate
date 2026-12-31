// Package audit records privacy-safe audit events.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"private-gateway/internal/storage"
)

type Event struct {
	ID             int64  `json:"id,omitempty"`
	Timestamp      int64  `json:"timestamp"`
	ClientID       string `json:"client_id"`
	AccountID      string `json:"account_id,omitempty"`
	Operation      string `json:"operation"`
	PolicyDecision string `json:"policy_decision,omitempty"`
	Result         string `json:"result"`
	Records        int    `json:"records"`
	DurationMS     int64  `json:"duration_ms"`
	ErrorCategory  string `json:"error_category,omitempty"`
	CorrelationID  string `json:"correlation_id,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

type Logger struct {
	store *storage.Store
}

func New(store *storage.Store) *Logger { return &Logger{store: store} }

// Record writes an audit event. Callers must never put message contents,
// credentials, tokens or full request payloads in Detail.
func (l *Logger) Record(ctx context.Context, ev Event) {
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().Unix()
	}
	ev.Detail = sanitizeDetail(ev.Detail)
	_, _ = l.store.DB.ExecContext(ctx,
		`INSERT INTO audit(ts, client_id, account_id, operation, policy_decision, result, records, duration_ms, error_category, correlation_id, detail)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		ev.Timestamp, ev.ClientID, ev.AccountID, ev.Operation, ev.PolicyDecision, ev.Result,
		ev.Records, ev.DurationMS, ev.ErrorCategory, ev.CorrelationID, ev.Detail)
}

func sanitizeDetail(d string) string {
	if len(d) > 512 {
		d = d[:512]
	}
	lower := strings.ToLower(d)
	for _, bad := range []string{"password", "token", "authorization", "api_hash", "secret"} {
		if strings.Contains(lower, bad) {
			return "[redacted]"
		}
	}
	return d
}

type Filter struct {
	Limit     int
	ClientID  string
	AccountID string
	Operation string
	Result    string
	Decision  string
	Query     string
	BeforeID  int64
}

func likePattern(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return "%" + v + "%"
}

func (f Filter) where() (string, []any) {
	q := ` WHERE 1=1`
	var args []any
	if f.ClientID != "" {
		q += ` AND client_id = ?`
		args = append(args, f.ClientID)
	}
	if f.AccountID != "" {
		q += ` AND account_id = ?`
		args = append(args, f.AccountID)
	}
	if f.Operation != "" {
		q += ` AND operation = ?`
		args = append(args, f.Operation)
	}
	if f.Result != "" {
		q += ` AND result = ?`
		args = append(args, f.Result)
	}
	if f.Decision != "" {
		q += ` AND policy_decision = ?`
		args = append(args, f.Decision)
	}
	if s := strings.TrimSpace(f.Query); s != "" {
		q += ` AND LOWER(client_id || ' ' || account_id || ' ' || operation || ' ' || policy_decision || ' ' || result || ' ' || detail) LIKE ? ESCAPE '\\'`
		args = append(args, likePattern(s))
	}
	return q, args
}

func (l *Logger) List(ctx context.Context, f Filter) ([]Event, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where, args := f.where()
	q := `SELECT id, ts, client_id, account_id, operation, policy_decision, result, records, duration_ms, error_category, correlation_id, detail FROM audit` + where
	if f.BeforeID > 0 {
		q += ` AND id < ?`
		args = append(args, f.BeforeID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := l.store.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.ID, &ev.Timestamp, &ev.ClientID, &ev.AccountID, &ev.Operation,
			&ev.PolicyDecision, &ev.Result, &ev.Records, &ev.DurationMS, &ev.ErrorCategory,
			&ev.CorrelationID, &ev.Detail); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// Count matches the same filters as List, ignoring pagination and cursor.
func (l *Logger) Count(ctx context.Context, f Filter) (int64, error) {
	where, args := f.where()
	var total int64
	err := l.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`+where, args...).Scan(&total)
	return total, err
}

func (l *Logger) Counts(ctx context.Context) (total int64, failed int64, err error) {
	row := l.store.DB.QueryRowContext(ctx, `SELECT COUNT(*), SUM(CASE WHEN result='error' THEN 1 ELSE 0 END) FROM audit`)
	var failedSum sql.NullInt64
	if err = row.Scan(&total, &failedSum); err != nil {
		return
	}
	failed = failedSum.Int64
	return
}

func (l *Logger) Stats(ctx context.Context, since int64) (map[string]int64, error) {
	rows, err := l.store.DB.QueryContext(ctx,
		`SELECT operation, COUNT(*) FROM audit WHERE ts >= ? GROUP BY operation ORDER BY COUNT(*) DESC LIMIT 20`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var op string
		var n int64
		if err := rows.Scan(&op, &n); err != nil {
			return nil, err
		}
		out[op] = n
	}
	return out, rows.Err()
}

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
