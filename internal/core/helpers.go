package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/audit"
	"private-gateway/internal/auth"
	"private-gateway/internal/policies"
)

func randomTokenHex(n int) string {
	b, err := auth.RandomBytes(n)
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func authHash(token string) string { return auth.HashToken(token) }

func auditEvent(id Identity, accountID, op, decision, result string, records int, dur time.Duration, category, detail string) audit.Event {
	return audit.Event{
		ClientID: id.ID, AccountID: accountID, Operation: op, PolicyDecision: decision,
		Result: result, Records: records, DurationMS: dur.Milliseconds(),
		ErrorCategory: category, Detail: detail,
	}
}

func payloadHash(payload json.RawMessage) string {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func canonicalPayload(v any) (json.RawMessage, string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, "", err
	}
	return raw, payloadHash(raw), nil
}

// counters are process-lifetime metrics exposed by diagnostics.
type metrics struct {
	cacheHits      atomic.Int64
	cacheMisses    atomic.Int64
	upstreamCalls  atomic.Int64
	denied         atomic.Int64
	approvalNeeded atomic.Int64
	rateLimits     atomic.Int64
	deduped        atomic.Int64
}

// callUpstream enforces persisted cooldowns and converts messenger rate limits
// into persisted cooldowns so flood waits are never hammered.
func (s *Service) callUpstream(ctx context.Context, accountID, operation string, fn func() error) error {
	if cd, err := s.Sched.Cooldown(ctx, accountID, operation); err == nil && cd != nil {
		return cd
	}
	if err := s.Sched.CheckAccountOps(ctx, accountID); err != nil {
		return err
	}
	s.metrics.upstreamCalls.Add(1)
	err := fn()
	if err == nil {
		return nil
	}
	var rl *adapters.RateLimitError
	if errors.As(err, &rl) {
		s.metrics.rateLimits.Add(1)
		s.Sched.RecordRateLimit(ctx, accountID, operation, rl.RetryAfter, rl.Reason)
	}
	return err
}

// callAdapter runs an adapter operation on an authenticated, enabled account.
func (s *Service) callAdapter(ctx context.Context, accountID, operation string, fn func(a adapters.Adapter) error) error {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return err
	}
	if a.AuthState() != adapters.AuthReady {
		return adapters.ErrNotAuthenticated
	}
	return s.callUpstream(ctx, accountID, operation, func() error { return fn(a) })
}

func (s *Service) auditError(ctx context.Context, id Identity, accountID, op, decision, category string, start time.Time) {
	s.Audit.Record(ctx, auditEvent(id, accountID, op, decision, "error", 0, time.Since(start), category, ""))
}

func (s *Service) authorizeOrAudit(ctx context.Context, id Identity, in policies.Input, start time.Time) (policies.Result, error) {
	res, err := s.Authorize(ctx, id, in)
	if err != nil {
		s.metrics.denied.Add(1)
		dec := "deny"
		if res.Decision != "" {
			dec = string(res.Decision)
		}
		s.auditError(ctx, id, in.AccountID, in.Operation, dec, "policy_denied", start)
		return res, err
	}
	return res, nil
}

func effectiveCacheMode(cfgMode string, policyMode string) string {
	rank := map[string]int{"offline": 5, "cache_only": 4, "manual_refresh": 3, "cache_first": 2, "live": 1}
	a, b := cfgMode, policyMode
	if b == "" {
		return a
	}
	if rank[b] >= rank[a] {
		return b
	}
	return a
}

func (s *Service) adapterFor(ctx context.Context, accountID string) (adapters.Adapter, error) {
	a, err := s.GetAdapter(accountID)
	if err != nil {
		return nil, fmt.Errorf("adapter unavailable: %w", err)
	}
	if a.AuthState() != adapters.AuthReady {
		return nil, adapters.ErrNotAuthenticated
	}
	return a, nil
}

func (s *Service) accountExists(ctx context.Context, accountID string) error {
	_, err := s.GetAccount(ctx, accountID)
	return err
}
