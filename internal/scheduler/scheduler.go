// Package scheduler centralizes application-initiated messenger operations:
// bounded concurrency, single-flight deduplication, rate limits and persistent cooldowns.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"private-gateway/internal/config"
	"private-gateway/internal/storage"
)

var ErrLocalRateLimit = errors.New("local rate limit exceeded")
var ErrQueueFull = errors.New("request queue is full")
var ErrCooldown = errors.New("operation in cooldown")

type CooldownError struct {
	AccountID string
	Operation string
	Until     time.Time
	Reason    string
}

func (e *CooldownError) Error() string {
	return fmt.Sprintf("account %s operation %s cooling down until %s (%s)", e.AccountID, e.Operation, e.Until.Format(time.RFC3339), e.Reason)
}

type Manager struct {
	cfg   config.SchedulerConfig
	store *storage.Store

	mu       sync.Mutex
	sems     map[string]chan struct{}
	inflight map[string]*flightCall
	windows  map[string]*window
	queueLen int
}

type flightCall struct {
	done chan struct{}
	val  any
	err  error
}

type window struct {
	stamps []time.Time
}

func New(cfg config.SchedulerConfig, store *storage.Store) *Manager {
	return &Manager{
		cfg: cfg, store: store, sems: map[string]chan struct{}{},
		inflight: map[string]*flightCall{}, windows: map[string]*window{},
	}
}

// FlightDo deduplicates identical upstream requests. The dedupe key must include
// account, operation, parameters and client permission scope.
func FlightDo[T any](m *Manager, key string, fn func(ctx context.Context) (T, error)) (T, error) {
	m.mu.Lock()
	if c, ok := m.inflight[key]; ok {
		m.mu.Unlock()
		<-c.done
		if c.err != nil {
			var zero T
			return zero, c.err
		}
		return c.val.(T), nil
	}
	call := &flightCall{done: make(chan struct{})}
	m.inflight[key] = call
	m.mu.Unlock()

	// Use a background context for the shared call so one cancelled waiter does
	// not abort other authorized waiters; each waiter still honors its own ctx.
	val, err := fn(context.Background())
	m.mu.Lock()
	call.val = val
	call.err = err
	delete(m.inflight, key)
	close(call.done)
	m.mu.Unlock()
	return val, err
}

// WithAccountSlot acquires a bounded concurrency slot for an account.
func (m *Manager) WithAccountSlot(ctx context.Context, accountID string) (func(), error) {
	m.mu.Lock()
	sem, ok := m.sems[accountID]
	if !ok {
		sem = make(chan struct{}, m.cfg.HistoryConcurrency)
		m.sems[accountID] = sem
	}
	m.mu.Unlock()
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) CheckRate(ctx context.Context, key string, limitPerMinute int) error {
	if limitPerMinute <= 0 {
		limitPerMinute = m.cfg.RequestsPerMinute
	}
	if limitPerMinute <= 0 {
		return nil
	}
	now := time.Now()
	cutoff := now.Add(-time.Minute)
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.windows[key]
	if !ok {
		w = &window{}
		m.windows[key] = w
	}
	i := 0
	for ; i < len(w.stamps); i++ {
		if w.stamps[i].After(cutoff) {
			break
		}
	}
	w.stamps = w.stamps[i:]
	if len(w.stamps) >= limitPerMinute {
		return ErrLocalRateLimit
	}
	w.stamps = append(w.stamps, now)
	return nil
}

func (m *Manager) CheckAccountOps(ctx context.Context, accountID string) error {
	limit := m.cfg.AccountOpsPerMinute
	if limit <= 0 {
		return nil
	}
	return m.CheckRate(ctx, "account:"+accountID, limit)
}

// SetCooldown persists a flood-wait cooldown.
func (m *Manager) SetCooldown(ctx context.Context, accountID, operation string, until time.Time, reason string) error {
	if until.Before(time.Now()) {
		return nil
	}
	if !m.cfg.PersistCooldowns {
		return nil
	}
	_, err := m.store.DB.ExecContext(ctx,
		`INSERT INTO cooldowns(account_id, operation, until, reason) VALUES(?,?,?,?)
		 ON CONFLICT(account_id, operation) DO UPDATE SET until=excluded.until, reason=excluded.reason`,
		accountID, operation, until.Unix(), reason)
	return err
}

// Cooldown returns an active cooldown if any. The operation "all" matches any op.
func (m *Manager) Cooldown(ctx context.Context, accountID, operation string) (*CooldownError, error) {
	if !m.cfg.PersistCooldowns {
		return nil, nil
	}
	now := time.Now().Unix()
	var cd CooldownError
	var until, reason string
	row := m.store.DB.QueryRowContext(ctx,
		`SELECT account_id, operation, until, reason FROM cooldowns
		 WHERE account_id = ? AND (operation = ? OR operation = 'all') AND until > ? ORDER BY until DESC LIMIT 1`,
		accountID, operation, now)
	var untilUnix int64
	if err := row.Scan(&cd.AccountID, &cd.Operation, &untilUnix, &reason); err != nil {
		return nil, nil
	}
	cd.Until = time.Unix(untilUnix, 0)
	cd.Reason = reason
	_ = until
	return &cd, nil
}

// RecordRateLimit persists a messenger-reported flood wait and returns it.
func (m *Manager) RecordRateLimit(ctx context.Context, accountID, operation string, wait time.Duration, reason string) time.Time {
	if wait <= 0 {
		wait = 30 * time.Second
	}
	until := time.Now().Add(wait)
	_ = m.SetCooldown(ctx, accountID, operation, until, reason)
	_ = m.SetCooldown(ctx, accountID, "all", until, reason)
	return until
}

// AllowManualRefresh enforces the minimum interval between manual history refreshes.
// It returns allowed=false with remaining time when still within the interval.
func (m *Manager) AllowManualRefresh(ctx context.Context, accountID, chatID string, interval time.Duration) (bool, time.Duration, error) {
	if interval <= 0 {
		return true, 0, nil
	}
	now := time.Now()
	var last int64
	err := m.store.DB.QueryRowContext(ctx,
		`SELECT last_refresh FROM refresh_state WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&last)
	if err != nil && err.Error() != "sql: no rows in result set" {
		return false, 0, err
	}
	if last > 0 {
		elapsed := now.Sub(time.Unix(last, 0))
		if elapsed < interval {
			return false, interval - elapsed, nil
		}
	}
	return true, 0, nil
}

func (m *Manager) MarkRefreshed(ctx context.Context, accountID, chatID string) error {
	_, err := m.store.DB.ExecContext(ctx,
		`INSERT INTO refresh_state(account_id, chat_id, last_refresh) VALUES(?,?,?)
		 ON CONFLICT(account_id, chat_id) DO UPDATE SET last_refresh=excluded.last_refresh`,
		accountID, chatID, time.Now().Unix())
	return err
}

type CooldownInfo struct {
	AccountID string `json:"account_id"`
	Operation string `json:"operation"`
	Until     int64  `json:"until"`
	Reason    string `json:"reason"`
}

func (m *Manager) ActiveCooldowns(ctx context.Context) ([]CooldownInfo, error) {
	rows, err := m.store.DB.QueryContext(ctx,
		`SELECT account_id, operation, until, reason FROM cooldowns WHERE until > ? ORDER BY until DESC`, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CooldownInfo
	for rows.Next() {
		var c CooldownInfo
		if err := rows.Scan(&c.AccountID, &c.Operation, &c.Until, &c.Reason); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Manager) Cleanup(ctx context.Context) {
	_, _ = m.store.DB.ExecContext(ctx, `DELETE FROM cooldowns WHERE until < ?`, time.Now().Unix()-3600)
}
