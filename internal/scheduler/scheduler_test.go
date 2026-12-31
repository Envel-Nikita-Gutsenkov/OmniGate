package scheduler

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"private-gateway/internal/config"
	"private-gateway/internal/storage"
)

func openStore(t *testing.T) (*storage.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := storage.Open(dir, false, "")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, dir
}

func TestFlightDoDeduplicatesConcurrentCalls(t *testing.T) {
	store, _ := openStore(t)
	m := New(config.Default().Scheduler, store)

	var calls int32
	started := make(chan struct{})
	release := make(chan struct{})

	var wg sync.WaitGroup
	results := make([]int, 4)
	errs := make([]error, 4)

	// Leader starts and blocks inside fn.
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, err := FlightDo[int](m, "same-key", func(ctx context.Context) (int, error) {
			atomic.AddInt32(&calls, 1)
			close(started)
			<-release
			return 42, nil
		})
		results[0], errs[0] = v, err
	}()

	<-started

	// Followers join the same in-flight call.
	for i := 1; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			v, err := FlightDo[int](m, "same-key", func(ctx context.Context) (int, error) {
				atomic.AddInt32(&calls, 1)
				return 99, nil
			})
			results[idx], errs[idx] = v, err
		}(i)
	}
	// Give followers time to register as waiters.
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("fn executed %d times, want 1", got)
	}
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("waiter %d error: %v", i, errs[i])
		}
		if results[i] != 42 {
			t.Fatalf("waiter %d got %d, want 42", i, results[i])
		}
	}

	// After completion, a new call with the same key executes again.
	v, err := FlightDo[int](m, "same-key", func(ctx context.Context) (int, error) {
		return 7, nil
	})
	if err != nil || v != 7 {
		t.Fatalf("subsequent call got (%d, %v), want (7, nil)", v, err)
	}

	// Errors propagate to all waiters.
	wantErr := errors.New("boom")
	_, err = FlightDo[int](m, "err-key", func(ctx context.Context) (int, error) {
		return 0, wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("error not propagated: %v", err)
	}
}

func TestCheckRate(t *testing.T) {
	store, _ := openStore(t)
	m := New(config.Default().Scheduler, store)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if err := m.CheckRate(ctx, "client:a", 3); err != nil {
			t.Fatalf("call %d unexpected error: %v", i+1, err)
		}
	}
	if err := m.CheckRate(ctx, "client:a", 3); !errors.Is(err, ErrLocalRateLimit) {
		t.Fatalf("4th call: want ErrLocalRateLimit, got %v", err)
	}
	// Separate key unaffected.
	if err := m.CheckRate(ctx, "client:b", 3); err != nil {
		t.Fatalf("separate key should be allowed: %v", err)
	}
	// Non-positive limit falls back to config (default 120), so 0 disables only if config 0.
	cfg := config.Default().Scheduler
	cfg.RequestsPerMinute = 0
	m2 := New(cfg, store)
	if err := m2.CheckRate(ctx, "k", 0); err != nil {
		t.Fatalf("zero limit with zero config should be disabled: %v", err)
	}
}

func TestCheckAccountOps(t *testing.T) {
	store, _ := openStore(t)
	cfg := config.Default().Scheduler
	cfg.AccountOpsPerMinute = 2
	m := New(cfg, store)
	ctx := context.Background()

	if err := m.CheckAccountOps(ctx, "acc1"); err != nil {
		t.Fatalf("op 1: %v", err)
	}
	if err := m.CheckAccountOps(ctx, "acc1"); err != nil {
		t.Fatalf("op 2: %v", err)
	}
	if err := m.CheckAccountOps(ctx, "acc1"); !errors.Is(err, ErrLocalRateLimit) {
		t.Fatalf("op 3: want ErrLocalRateLimit, got %v", err)
	}
	if err := m.CheckAccountOps(ctx, "acc2"); err != nil {
		t.Fatalf("other account should be independent: %v", err)
	}
}

func TestManualRefreshThrottle(t *testing.T) {
	store, _ := openStore(t)
	m := New(config.Default().Scheduler, store)
	ctx := context.Background()

	interval := time.Hour
	allowed, remaining, err := m.AllowManualRefresh(ctx, "acc1", "chat1", interval)
	if err != nil || !allowed || remaining != 0 {
		t.Fatalf("initial refresh: allowed=%v remaining=%v err=%v", allowed, remaining, err)
	}
	if err := m.MarkRefreshed(ctx, "acc1", "chat1"); err != nil {
		t.Fatalf("MarkRefreshed: %v", err)
	}
	allowed, remaining, err = m.AllowManualRefresh(ctx, "acc1", "chat1", interval)
	if err != nil {
		t.Fatalf("AllowManualRefresh after mark: %v", err)
	}
	if allowed {
		t.Fatalf("expected refresh to be throttled")
	}
	if remaining <= 0 || remaining > interval {
		t.Fatalf("unexpected remaining duration %v", remaining)
	}
	// Different chat is independent.
	if allowed, _, err := m.AllowManualRefresh(ctx, "acc1", "chat2", interval); err != nil || !allowed {
		t.Fatalf("different chat should be allowed: allowed=%v err=%v", allowed, err)
	}
	// Non-positive interval disables throttling.
	if allowed, _, err := m.AllowManualRefresh(ctx, "acc1", "chat1", 0); err != nil || !allowed {
		t.Fatalf("zero interval should always allow: allowed=%v err=%v", allowed, err)
	}
}

func TestAllowManualRefreshPerAccount(t *testing.T) {
	store, _ := openStore(t)
	m := New(config.Default().Scheduler, store)
	ctx := context.Background()

	interval := time.Hour
	if err := m.MarkRefreshed(ctx, "acc1", "chat1"); err != nil {
		t.Fatalf("MarkRefreshed: %v", err)
	}
	if allowed, _, err := m.AllowManualRefresh(ctx, "acc1", "chat1", interval); err != nil || allowed {
		t.Fatalf("acc1/chat1 should be throttled: allowed=%v err=%v", allowed, err)
	}
	if allowed, _, err := m.AllowManualRefresh(ctx, "acc2", "chat1", interval); err != nil || !allowed {
		t.Fatalf("other account should be independent: allowed=%v err=%v", allowed, err)
	}
	// Marking a second time updates rather than errors (upsert).
	if err := m.MarkRefreshed(ctx, "acc1", "chat1"); err != nil {
		t.Fatalf("second MarkRefreshed: %v", err)
	}
}

func TestCleanupRemovesOldCooldowns(t *testing.T) {
	store, _ := openStore(t)
	m := New(config.Default().Scheduler, store)
	ctx := context.Background()
	now := time.Now()

	// Older than the 1-hour grace window: must be deleted.
	if _, err := store.DB.Exec(`INSERT INTO cooldowns(account_id, operation, until, reason) VALUES('old','send',?, 'old')`, now.Add(-2*time.Hour).Unix()); err != nil {
		t.Fatalf("insert old cooldown: %v", err)
	}
	// Recently expired (within grace) and active rows must remain.
	if _, err := store.DB.Exec(`INSERT INTO cooldowns(account_id, operation, until, reason) VALUES('grace','send',?, 'grace')`, now.Add(-10*time.Minute).Unix()); err != nil {
		t.Fatalf("insert grace cooldown: %v", err)
	}
	if err := m.SetCooldown(ctx, "active", "send", now.Add(time.Hour), "active"); err != nil {
		t.Fatalf("SetCooldown: %v", err)
	}

	m.Cleanup(ctx)

	var count int
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM cooldowns WHERE account_id='old'`).Scan(&count); err != nil {
		t.Fatalf("count old: %v", err)
	}
	if count != 0 {
		t.Fatalf("old cooldown not cleaned up")
	}
	for _, acct := range []string{"grace", "active"} {
		if err := store.DB.QueryRow(`SELECT COUNT(*) FROM cooldowns WHERE account_id=?`, acct).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", acct, err)
		}
		if count != 1 {
			t.Fatalf("cooldown %s should be retained, count=%d", acct, count)
		}
	}
	if cd, err := m.Cooldown(ctx, "active", "send"); err != nil || cd == nil {
		t.Fatalf("active cooldown lost after cleanup: cd=%+v err=%v", cd, err)
	}
}

func TestWithAccountSlotBoundedConcurrency(t *testing.T) {
	store, _ := openStore(t)
	cfg := config.Default().Scheduler
	cfg.HistoryConcurrency = 1
	m := New(cfg, store)
	ctx := context.Background()

	release, err := m.WithAccountSlot(ctx, "acc1")
	if err != nil {
		t.Fatalf("first slot: %v", err)
	}

	// A second acquisition for the same account should block until canceled.
	ctx2, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := m.WithAccountSlot(ctx2, "acc1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second slot: want deadline exceeded, got %v", err)
	}

	// Different account has its own slot.
	ctx3, cancel3 := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel3()
	releaseOther, err := m.WithAccountSlot(ctx3, "acc2")
	if err != nil {
		t.Fatalf("other account slot: %v", err)
	}
	releaseOther()

	release()
	// Slot is reusable after release.
	ctx4, cancel4 := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel4()
	releaseAgain, err := m.WithAccountSlot(ctx4, "acc1")
	if err != nil {
		t.Fatalf("slot after release: %v", err)
	}
	releaseAgain()
}

func TestCooldownPersistence(t *testing.T) {
	store, dir := openStore(t)
	cfg := config.Default().Scheduler
	if !cfg.PersistCooldowns {
		t.Fatalf("expected default PersistCooldowns=true")
	}
	m := New(cfg, store)
	ctx := context.Background()

	until := time.Now().Add(time.Hour)
	if err := m.SetCooldown(ctx, "acc1", "send", until, "flood wait"); err != nil {
		t.Fatalf("SetCooldown: %v", err)
	}
	cd, err := m.Cooldown(ctx, "acc1", "send")
	if err != nil {
		t.Fatalf("Cooldown: %v", err)
	}
	if cd == nil {
		t.Fatalf("expected active cooldown")
	}
	if cd.AccountID != "acc1" || cd.Operation != "send" || cd.Reason != "flood wait" {
		t.Fatalf("unexpected cooldown: %+v", cd)
	}
	// Different operation matches via "all" only; here only "send" is set.
	if other, err := m.Cooldown(ctx, "acc1", "read"); err != nil || other != nil {
		t.Fatalf("unrelated op should have no cooldown: %+v err=%v", other, err)
	}

	// RecordRateLimit sets both the operation and "all".
	rlUntil := m.RecordRateLimit(ctx, "acc2", "history", time.Hour, "rate limited")
	if rlUntil.Before(time.Now()) {
		t.Fatalf("RecordRateLimit returned past time")
	}
	if cd, err := m.Cooldown(ctx, "acc2", "read"); err != nil || cd == nil {
		t.Fatalf("'all' cooldown should match any op: cd=%+v err=%v", cd, err)
	}

	infos, err := m.ActiveCooldowns(ctx)
	if err != nil {
		t.Fatalf("ActiveCooldowns: %v", err)
	}
	if len(infos) < 3 {
		t.Fatalf("expected at least 3 active cooldown rows, got %d", len(infos))
	}

	// Expired cooldown is not returned, and past SetCooldown is a no-op.
	if cd, err := m.Cooldown(ctx, "acc1", "expired"); err != nil || cd != nil {
		t.Fatalf("unexpected cooldown: %+v err=%v", cd, err)
	}
	if err := m.SetCooldown(ctx, "acc1", "past", time.Now().Add(-time.Hour), "past"); err != nil {
		t.Fatalf("past SetCooldown: %v", err)
	}
	if cd, _ := m.Cooldown(ctx, "acc1", "past"); cd != nil {
		t.Fatalf("past cooldown should not be active")
	}

	// Persistence across store close/reopen in the same data dir.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened, err := storage.Open(dir, false, "")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	m2 := New(cfg, reopened)
	cd2, err := m2.Cooldown(ctx, "acc1", "send")
	if err != nil || cd2 == nil {
		t.Fatalf("cooldown not persisted across reopen: cd=%+v err=%v", cd2, err)
	}
	if cd2.Reason != "flood wait" {
		t.Fatalf("persisted reason mismatch: %q", cd2.Reason)
	}

	// PersistCooldowns=false disables reads/writes.
	cfg.PersistCooldowns = false
	m3 := New(cfg, reopened)
	if err := m3.SetCooldown(ctx, "accX", "send", time.Now().Add(time.Hour), "r"); err != nil {
		t.Fatalf("disabled SetCooldown error: %v", err)
	}
	if cd, _ := m3.Cooldown(ctx, "accX", "send"); cd != nil {
		t.Fatalf("disabled cooldowns should return nil")
	}
}
