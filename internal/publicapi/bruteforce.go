package publicapi

import (
	"math"
	"sort"
	"strconv"
	"sync"
	"time"
)

// attemptGuard is a failure-driven, per-key lockout guard with exponential
// backoff. It protects the external consent login from online guessing:
//
//   - the first threshold-1 failures are rejected normally;
//   - the threshold-th failure locks the key for base;
//   - each further failure doubles the lock duration up to max;
//   - a successful login clears the key.
//
// The clock is injectable so the security properties can be verified with
// deterministic tests (see security_math_test.go).
type attemptGuard struct {
	mu        sync.Mutex
	entries   map[string]*attemptEntry
	threshold int
	base      time.Duration
	max       time.Duration
	clock     func() time.Time
	maxKeys   int
}

type attemptEntry struct {
	failures int
	last     time.Time
	locked   time.Time
}

const defaultMaxGuardKeys = 4096

func newAttemptGuard(threshold int, base, max time.Duration) *attemptGuard {
	if threshold < 1 {
		threshold = 1
	}
	if base <= 0 {
		base = time.Second
	}
	if max < base {
		max = base
	}
	return &attemptGuard{
		entries:   map[string]*attemptEntry{},
		threshold: threshold,
		base:      base,
		max:       max,
		clock:     time.Now,
		maxKeys:   defaultMaxGuardKeys,
	}
}

func (g *attemptGuard) now() time.Time { return g.clock() }

// Blocked reports whether key is currently locked and for how long.
func (g *attemptGuard) Blocked(key string) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	e, ok := g.entries[key]
	if !ok {
		return false, 0
	}
	if now.Before(e.locked) {
		return true, e.locked.Sub(now)
	}
	return false, 0
}

// Fail records a failed attempt for key and applies exponential backoff once
// the failure count reaches threshold.
func (g *attemptGuard) Fail(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	e, ok := g.entries[key]
	if !ok {
		if len(g.entries) >= g.maxKeys {
			g.pruneLocked(now)
		}
		e = &attemptEntry{}
		g.entries[key] = e
	}
	e.failures++
	e.last = now
	if e.failures >= g.threshold {
		shift := e.failures - g.threshold
		if shift > 20 {
			shift = 20
		}
		lock := g.base << uint(shift)
		if lock <= 0 || lock > g.max {
			lock = g.max
		}
		e.locked = now.Add(lock)
	}
}

// retryAfterSeconds formats a retry delay for the Retry-After header.
func retryAfterSeconds(d time.Duration) string {
	s := int(math.Ceil(d.Seconds()))
	if s < 1 {
		s = 1
	}
	return strconv.Itoa(s)
}

// Reset clears the failure history for key after a successful login.
func (g *attemptGuard) Reset(key string) {
	g.mu.Lock()
	delete(g.entries, key)
	g.mu.Unlock()
}

// pruneLocked drops entries that are not locked and have not failed recently.
// Caller must hold g.mu.
func (g *attemptGuard) pruneLocked(now time.Time) {
	for k, e := range g.entries {
		if now.Before(e.locked) {
			continue
		}
		if now.Sub(e.last) > g.max {
			delete(g.entries, k)
		}
	}
	// Still full (for example a distributed flood of fresh keys): hard-cap
	// the table by evicting the oldest entries. Memory is strictly bounded
	// to maxKeys; an attacker has to fill the whole table before the oldest
	// lockout can ever be displaced.
	if len(g.entries) < g.maxKeys {
		return
	}
	keys := make([]string, 0, len(g.entries))
	for k := range g.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return g.entries[keys[i]].last.Before(g.entries[keys[j]].last)
	})
	need := len(g.entries) - g.maxKeys + 1
	for i := 0; i < need && i < len(keys); i++ {
		delete(g.entries, keys[i])
	}
}
