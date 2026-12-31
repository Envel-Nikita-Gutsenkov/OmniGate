package publicapi

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
	"private-gateway/internal/oauth"
)

// --- Rate limiter invariant ------------------------------------------------

func TestRateLimiterFixedWindowInvariant(t *testing.T) {
	const (
		max    = 10
		window = time.Minute
	)
	now := time.Unix(1_700_000_000, 0)
	l := newRateLimiter(max, window)
	l.clock = func() time.Time { return now }

	accepted := 0
	for i := 0; i < 5000; i++ {
		if l.Allow("k") {
			accepted++
		}
	}
	if accepted != max {
		t.Fatalf("accepted %d in one window, want exactly %d", accepted, max)
	}
	// Still blocked at the very end of the window.
	now = now.Add(window - time.Nanosecond)
	if l.Allow("k") {
		t.Fatal("allowed a request just before window reset")
	}
	// Window resets exactly at the boundary: the next window admits max again.
	now = now.Add(time.Nanosecond)
	accepted = 0
	for i := 0; i < 5000; i++ {
		if l.Allow("k") {
			accepted++
		}
	}
	if accepted != max {
		t.Fatalf("accepted %d in the next window, want exactly %d", accepted, max)
	}
	// Independent keys do not share a bucket.
	if !l.Allow("other") {
		t.Fatal("independent key was blocked by another key's bucket")
	}
}

func TestRateLimiterBoundsForRealEndpoints(t *testing.T) {
	cases := []struct {
		name   string
		max    int
		window time.Duration
	}{
		{"/mcp", 240, time.Minute},
		{"token", 120, time.Minute},
		{"authorize GET", 60, time.Minute},
		{"authorize POST", 30, 5 * time.Minute},
		{"register per-IP", 20, 5 * time.Minute},
		{"register global", 30, time.Hour},
	}
	for _, tc := range cases {
		now := time.Unix(0, 0)
		l := newRateLimiter(tc.max, tc.window)
		l.clock = func() time.Time { return now }
		got := 0
		for i := 0; i < tc.max*10; i++ {
			if l.Allow("k") {
				got++
			}
		}
		if got != tc.max {
			t.Errorf("%s: allowed %d, want %d", tc.name, got, tc.max)
		}
	}
}

// --- Exponential-backoff guard mathematics ---------------------------------

func TestAttemptGuardBackoffSequence(t *testing.T) {
	now := time.Unix(0, 0)
	g := newAttemptGuard(5, 15*time.Second, 15*time.Minute)
	g.clock = func() time.Time { return now }

	// Failures below the threshold never lock.
	for i := 1; i <= 4; i++ {
		g.Fail("ip")
		if blocked, _ := g.Blocked("ip"); blocked {
			t.Fatalf("blocked after failure %d (threshold 5)", i)
		}
	}
	// The threshold failure locks for base.
	g.Fail("ip")
	if blocked, retry := g.Blocked("ip"); !blocked || retry != 15*time.Second {
		t.Fatalf("after threshold: blocked=%v retry=%v, want true/15s", blocked, retry)
	}
	// Each subsequent failure doubles the lock, capped at max.
	for _, want := range []time.Duration{
		30 * time.Second,
		60 * time.Second,
		120 * time.Second,
		240 * time.Second,
		480 * time.Second,
		15 * time.Minute, // cap (base<<6 would be 960s)
		15 * time.Minute, // stays capped
	} {
		// Jump exactly to the end of the current lock, then fail again.
		_, retry := g.Blocked("ip")
		now = now.Add(retry)
		if blocked, _ := g.Blocked("ip"); blocked {
			t.Fatal("still blocked at exact lock expiry")
		}
		g.Fail("ip")
		if blocked, retry := g.Blocked("ip"); !blocked || retry != want {
			t.Fatalf("next lock = %v (blocked=%v), want %v", retry, blocked, want)
		}
	}
	// A successful login clears the history.
	g.Reset("ip")
	if blocked, _ := g.Blocked("ip"); blocked {
		t.Fatal("Reset did not clear lock")
	}
}

// TestAttemptBudgetBound verifies the closed-form upper bound on how many
// password guesses a single IP can make in a time interval T. With threshold
// f, base lock b and cap m, an attacker that retries as soon as each lock
// expires spends:
//
//	initial f guesses
//	then waits b, 2b, 4b, ... until the lock reaches m, after which every
//	guess costs exactly m.
//
// The number of post-threshold guesses that are not yet capped is at most
// ceil(log2(m/b)) + 1, and the remaining time allows at most floor(T/m)
// capped guesses. Therefore:
//
//	N(T) <= f + ceil(log2(m/b)) + 1 + floor(T/m)
//
// The simulation below must obey this bound, and must also be far below the
// unthrottled guess rate.
func TestAttemptBudgetBound(t *testing.T) {
	const (
		threshold = 5
		base      = 15 * time.Second
		maxLock   = 15 * time.Minute
	)
	simulate := func(T time.Duration) int {
		now := time.Unix(0, 0)
		g := newAttemptGuard(threshold, base, maxLock)
		g.clock = func() time.Time { return now }
		deadline := now.Add(T)
		guesses := 0
		for now.Before(deadline) {
			if blocked, retry := g.Blocked("ip"); blocked {
				now = now.Add(retry)
				if !now.Before(deadline) {
					break
				}
			}
			g.Fail("ip")
			guesses++
		}
		return guesses
	}

	for _, T := range []time.Duration{time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour} {
		got := simulate(T)
		bound := threshold + int(math.Ceil(math.Log2(float64(maxLock/base)))) + 1 + int(T/maxLock)
		if got > bound {
			t.Errorf("T=%v: %d guesses exceeds analytic bound %d", T, got, bound)
		}
		if got > threshold+int(T/base)+10 {
			t.Errorf("T=%v: %d guesses exceeds loose sanity bound", T, got)
		}
		if T == time.Hour && got != 13 {
			t.Errorf("T=1h: got %d guesses, want 13", got)
		}
		if T == 24*time.Hour {
			// Max-lock regime dominates: bound here is 5+6+1+96 = 108.
			if got > 108 {
				t.Errorf("T=24h: %d guesses > 108", got)
			}
		}
	}

	// A legitimate user waiting out the locks is unaffected: after maxLock
	// with no attempts, the next failure only advances backoff by one step
	// (30s for the sixth failure), still bounded by maxLock; and a successful
	// login clears the counter entirely.
	now := time.Unix(0, 0)
	g := newAttemptGuard(threshold, base, maxLock)
	g.clock = func() time.Time { return now }
	for i := 0; i < threshold; i++ {
		g.Fail("ip")
	}
	now = now.Add(maxLock + time.Second)
	if blocked, _ := g.Blocked("ip"); blocked {
		t.Fatal("locked longer than maxLock")
	}
	g.Fail("ip")
	if blocked, retry := g.Blocked("ip"); !blocked || retry != 30*time.Second {
		t.Fatalf("post-expiry failure: blocked=%v retry=%v, want 30s", blocked, retry)
	}
	g.Reset("ip")
	if blocked, _ := g.Blocked("ip"); blocked {
		t.Fatal("Reset did not clear lock after backoff")
	}
}

func TestAttemptGuardTableIsBounded(t *testing.T) {
	g := newAttemptGuard(5, time.Second, time.Minute)
	now := time.Unix(0, 0)
	g.clock = func() time.Time { return now }
	g.maxKeys = 64
	for i := 0; i < 1000; i++ {
		g.Fail(fmt.Sprintf("ip-%d", i))
		now = now.Add(time.Millisecond)
	}
	g.mu.Lock()
	n := len(g.entries)
	g.mu.Unlock()
	if n > g.maxKeys {
		t.Fatalf("entries = %d, want <= %d", n, g.maxKeys)
	}
}

// --- End-to-end consent login lockout --------------------------------------

func TestConsentBruteForceLockout(t *testing.T) {
	s, svc := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	boundCl, _, err := svc.CreateClient(ctx, core.Identity{ID: "admin", IsAdmin: true}, core.ClientInput{Name: "bound-chat"})
	if err != nil {
		t.Fatalf("CreateClient(bound): %v", err)
	}
	cl, _, err := s.oauth.CreateClient(ctx, oauth.ClientInput{
		Name: "ChatGPT", RedirectURIs: []string{"https://chatgpt.com/cb"}, Public: true,
	}, "manual")
	if err != nil {
		t.Fatalf("CreateClient(ext): %v", err)
	}

	now := time.Unix(1_700_000_000, 0)
	s.consentIPGuard = newAttemptGuard(2, 10*time.Second, time.Minute)
	s.consentIPGuard.clock = func() time.Time { return now }
	s.consentGlobalGuard = newAttemptGuard(100, 10*time.Second, time.Minute)
	s.consentGlobalGuard.clock = func() time.Time { return now }

	q := url.Values{
		"client_id":             {cl.ID},
		"redirect_uri":          {"https://chatgpt.com/cb"},
		"response_type":         {"code"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	getForm := func() (string, *http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "https://mcp.example.test/oauth/authorize?"+q.Encode(), nil)
		req.Host = "mcp.example.test"
		req.RemoteAddr = "203.0.113.10:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("authorize GET = %d", w.Code)
		}
		var ck *http.Cookie
		for _, c := range w.Result().Cookies() {
			if c.Name == consentCSRFCookie {
				ck = c
			}
		}
		body := w.Body.String()
		const marker = `name="csrf_token" value="`
		i := strings.Index(body, marker)
		if i < 0 {
			t.Fatal("csrf token missing")
		}
		tok := body[i+len(marker):]
		if j := strings.Index(tok, `"`); j >= 0 {
			tok = tok[:j]
		}
		return tok, ck
	}
	post := func() *httptest.ResponseRecorder {
		tok, ck := getForm()
		form := url.Values{
			"client_id":             {cl.ID},
			"redirect_uri":          {"https://chatgpt.com/cb"},
			"response_type":         {"code"},
			"code_challenge":        {strings.Repeat("a", 43)},
			"code_challenge_method": {"S256"},
			"bound_client_id":       {boundCl.ID},
			"csrf_token":            {tok},
			"username":              {"admin"},
			"password":              {"wrong-password"},
		}
		req := httptest.NewRequest(http.MethodPost, "https://mcp.example.test/oauth/authorize", strings.NewReader(form.Encode()))
		req.Host = "mcp.example.test"
		req.RemoteAddr = "203.0.113.10:1234"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if ck != nil {
			req.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// First failure: 401, no lock yet.
	if w := post(); w.Code != http.StatusUnauthorized {
		t.Fatalf("failure 1 status = %d, want 401", w.Code)
	}
	// Second failure reaches the threshold and locks the IP.
	if w := post(); w.Code != http.StatusUnauthorized {
		t.Fatalf("failure 2 status = %d, want 401", w.Code)
	}
	// Third attempt is rejected with 429 and Retry-After before any password
	// verification happens.
	w := post()
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("locked attempt status = %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After on locked consent login")
	}
	// Different source IP is unaffected (no global lock yet).
	if blocked, _ := s.consentGlobalGuard.Blocked("global"); blocked {
		t.Fatal("global guard locked by only two failures")
	}
	// After the lock expires a new attempt is accepted again (401 on bad password).
	now = now.Add(time.Minute + time.Second)
	if w := post(); w.Code != http.StatusUnauthorized {
		t.Fatalf("post-expiry status = %d, want 401", w.Code)
	}
}
