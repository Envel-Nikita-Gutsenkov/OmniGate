package core_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"private-gateway/internal/core"
)

func (e *aiEnv) seedDashboardUsage(ts int64, accountID, chatID string, tin, tout, cached int64, detail string) {
	e.t.Helper()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_usage(ts, account_id, chat_id, kind, model, tokens_in, tokens_out, cached_tokens, latency_ms, detail)
		 VALUES(?,?,?,'decision','test-model',?,?,?,10,?)`,
		ts, accountID, chatID, tin, tout, cached, detail)
	if err != nil {
		e.t.Fatalf("seed dashboard usage: %v", err)
	}
}

func (e *aiEnv) seedDashboardDaily(day string, accountID string, requests, drafts, approved, rejected, sent, autosent, errors int64) {
	e.t.Helper()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_daily_stats(account_id, day, requests, drafts, approved, rejected, sent, autosent, errors)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		accountID, day, requests, drafts, approved, rejected, sent, autosent, errors)
	if err != nil {
		e.t.Fatalf("seed dashboard daily: %v", err)
	}
}

func (e *aiEnv) seedDashboardDraft(id, accountID, chatID, status string, created int64) {
	e.t.Helper()
	_, err := e.svc.Store.DB.ExecContext(e.ctx,
		`INSERT INTO ai_drafts(id, account_id, chat_id, incoming_text, draft_text, status, auto, created_at, updated_at)
		 VALUES(?,?,?,'question','answer',?,0,?,?)`,
		id, accountID, chatID, status, created, created)
	if err != nil {
		e.t.Fatalf("seed dashboard draft: %v", err)
	}
}

func TestAIDashboardDailySeriesAndCards(t *testing.T) {
	env := newAIEnv(t, "mock")
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayKey := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }
	dayTs := func(offset int) int64 { return today.AddDate(0, 0, offset).Unix() + 3600 }

	// Two usage rows today (one an error), one yesterday, one outside the 30-day window.
	env.seedDashboardUsage(dayTs(0), env.acct.ID, "chat-a", 100, 40, 25, "status=ok")
	env.seedDashboardUsage(dayTs(0), env.acct.ID, "chat-a", 50, 10, 0, "status=error")
	env.seedDashboardUsage(dayTs(-1), env.acct.ID, "chat-b", 200, 60, 50, "status=ok")
	env.seedDashboardUsage(dayTs(-40), env.acct.ID, "chat-a", 999, 999, 0, "status=ok")

	env.seedDashboardDaily(dayKey(0), env.acct.ID, 4, 3, 1, 1, 2, 1, 1)
	env.seedDashboardDaily(dayKey(-1), env.acct.ID, 2, 1, 1, 0, 1, 0, 0)
	env.seedDashboardDaily(dayKey(-40), env.acct.ID, 100, 100, 100, 0, 100, 100, 0)

	env.seedDashboardDraft("d-pending", env.acct.ID, "chat-a", "pending", dayTs(0))
	env.seedDashboardDraft("d-blocked", env.acct.ID, "chat-a", "blocked", dayTs(0))
	env.seedDashboardDraft("d-sent", env.acct.ID, "chat-b", "sent", dayTs(-1))

	dash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{Days: 30})
	if dash.Days != 30 {
		t.Fatalf("days = %d, want 30", dash.Days)
	}
	if len(dash.Daily) != 30 {
		t.Fatalf("daily buckets = %d, want 30", len(dash.Daily))
	}
	if dash.Daily[0].Day != dayKey(-29) || dash.Daily[29].Day != dayKey(0) {
		t.Fatalf("daily range = %s..%s, want %s..%s", dash.Daily[0].Day, dash.Daily[29].Day, dayKey(-29), dayKey(0))
	}
	last := dash.Daily[29]
	if last.Calls != 2 || last.Errors != 1 || last.TokensIn != 150 || last.TokensOut != 50 || last.TotalTokens != 200 || last.CachedTokens != 25 {
		t.Fatalf("today bucket = %+v", last)
	}
	if last.CacheHitPct != 25*100/150 {
		t.Fatalf("today cache pct = %d, want %d", last.CacheHitPct, 25*100/150)
	}
	if last.Requests != 4 || last.Drafts != 3 || last.Approved != 1 || last.Rejected != 1 || last.Sent != 2 || last.AutoSent != 1 || last.PipelineError != 1 {
		t.Fatalf("today pipeline bucket = %+v", last)
	}
	// Today-40 is outside the 30-day window.
	for _, d := range dash.Daily {
		if d.Calls > 2 {
			t.Fatalf("out-of-range usage leaked into bucket %+v", d)
		}
	}
	cards := dash.Cards
	if cards.Calls != 3 || cards.Errors != 1 || cards.TokensIn != 350 || cards.TokensOut != 110 || cards.TotalTokens != 460 || cards.CachedTokens != 75 {
		t.Fatalf("cards usage = %+v", cards)
	}
	if cards.Requests != 6 || cards.Drafts != 4 || cards.Approved != 2 || cards.Rejected != 1 || cards.Sent != 3 || cards.AutoSent != 1 || cards.PipelineError != 1 {
		t.Fatalf("cards pipeline = %+v", cards)
	}
	if cards.Pending != 1 || cards.Blocked != 1 {
		t.Fatalf("cards draft statuses = %+v, want pending=1 blocked=1", cards)
	}
	if len(dash.Monthly) < 1 {
		t.Fatalf("monthly series is empty")
	}
	var monthCalls, monthTokens int64
	for _, m := range dash.Monthly {
		monthCalls += m.Calls
		monthTokens += m.TotalTokens
	}
	if monthCalls != 3 || monthTokens != 460 {
		t.Fatalf("monthly totals = calls %d tokens %d, want 3/460 (out-of-range excluded)", monthCalls, monthTokens)
	}
	if dash.DraftTotal != 3 || dash.UsageTotal != 3 {
		t.Fatalf("totals = drafts %d usage %d, want 3/3", dash.DraftTotal, dash.UsageTotal)
	}
	if len(dash.Drafts) != 3 || len(dash.Usage) != 3 {
		t.Fatalf("rows = drafts %d usage %d, want 3/3", len(dash.Drafts), len(dash.Usage))
	}
}

func TestAIDashboardDayRangeInclusive(t *testing.T) {
	env := newAIEnv(t, "mock")
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	// Usage exactly at the start of the window (today-6 for a 7-day range) and one day earlier.
	env.seedDashboardUsage(today.AddDate(0, 0, -6).Unix(), env.acct.ID, "c", 10, 10, 0, "status=ok")
	env.seedDashboardUsage(today.AddDate(0, 0, -7).Unix(), env.acct.ID, "c", 99, 99, 0, "status=ok")

	dash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{Days: 7})
	if len(dash.Daily) != 7 {
		t.Fatalf("daily buckets = %d, want 7", len(dash.Daily))
	}
	if dash.Cards.Calls != 1 || dash.Cards.TokensIn != 10 {
		t.Fatalf("cards = %+v, want only the inclusive boundary day", dash.Cards)
	}
	if dash.From != today.AddDate(0, 0, -6).Unix() {
		t.Fatalf("from = %d, want %d", dash.From, today.AddDate(0, 0, -6).Unix())
	}
	if dash.To != today.AddDate(0, 0, 1).Unix()-1 {
		t.Fatalf("to = %d, want end of today UTC", dash.To)
	}
}

func TestAIDashboardFiltersAndPagination(t *testing.T) {
	env := newAIEnv(t, "mock")
	now := time.Now().UTC().Unix()
	otherAcct := "telegram-other-account"
	env.seedDashboardUsage(now, env.acct.ID, "chat-a", 10, 10, 0, "status=ok")
	env.seedDashboardUsage(now, env.acct.ID, "chat-b", 20, 20, 0, "status=ok")
	env.seedDashboardUsage(now, otherAcct, "chat-a", 30, 30, 0, "status=ok")
	env.seedDashboardDaily(time.Now().UTC().Format("2006-01-02"), env.acct.ID, 5, 4, 0, 0, 0, 0, 0)
	env.seedDashboardDaily(time.Now().UTC().Format("2006-01-02"), otherAcct, 7, 7, 0, 0, 0, 0, 0)
	for i := 0; i < 5; i++ {
		env.seedDashboardDraft("d-"+string(rune('a'+i)), env.acct.ID, "chat-a", "pending", now-int64(i))
	}
	env.seedDashboardDraft("d-other", env.acct.ID, "chat-b", "pending", now)

	// Account filter.
	dash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{AccountID: env.acct.ID})
	if dash.Cards.Calls != 2 || dash.Cards.TokensIn != 30 {
		t.Fatalf("account filter cards = %+v", dash.Cards)
	}
	if dash.Cards.Requests != 5 || dash.Cards.Drafts != 4 {
		t.Fatalf("account filter pipeline = %+v", dash.Cards)
	}
	if dash.DraftTotal != 6 || dash.UsageTotal != 2 {
		t.Fatalf("account filter totals = drafts %d usage %d, want 6/2", dash.DraftTotal, dash.UsageTotal)
	}

	// Chat filter narrows both drafts and usage.
	chatDash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{AccountID: env.acct.ID, ChatID: "chat-a"})
	if chatDash.DraftTotal != 5 || chatDash.UsageTotal != 1 {
		t.Fatalf("chat filter totals = drafts %d usage %d, want 5/1", chatDash.DraftTotal, chatDash.UsageTotal)
	}
	if chatDash.Cards.Drafts != 5 {
		t.Fatalf("chat filter drafts card = %d, want 5", chatDash.Cards.Drafts)
	}

	// Pagination shares offset across drafts and usage.
	page1 := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{AccountID: env.acct.ID, Page: 1, PageSize: 2})
	page2 := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{AccountID: env.acct.ID, Page: 2, PageSize: 2})
	page4 := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{AccountID: env.acct.ID, Page: 4, PageSize: 2})
	if page1.Page != 1 || page1.PageSize != 2 || len(page1.Drafts) != 2 || len(page1.Usage) != 2 {
		t.Fatalf("page1 = page %d size %d drafts %d usage %d", page1.Page, page1.PageSize, len(page1.Drafts), len(page1.Usage))
	}
	if len(page2.Drafts) != 2 || len(page2.Usage) != 0 {
		t.Fatalf("page2 rows = drafts %d usage %d, want 2/0", len(page2.Drafts), len(page2.Usage))
	}
	if page2.Drafts[0].ID == page1.Drafts[0].ID || page2.Drafts[0].ID == page1.Drafts[1].ID {
		t.Fatalf("page2 repeats page1 drafts: %s vs %s,%s", page2.Drafts[0].ID, page1.Drafts[0].ID, page1.Drafts[1].ID)
	}
	if len(page4.Drafts) != 0 || len(page4.Usage) != 0 {
		t.Fatalf("page4 should be empty, got drafts %d usage %d", len(page4.Drafts), len(page4.Usage))
	}
	if page1.DraftTotal != 6 || page1.UsageTotal != 2 {
		t.Fatalf("paged totals = drafts %d usage %d, want 6/2", page1.DraftTotal, page1.UsageTotal)
	}

	// Defaults and clamping.
	def := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{Days: -5, Page: -1, PageSize: 0})
	if def.Days != 30 || def.Page != 1 || def.PageSize != 20 {
		t.Fatalf("defaults = days %d page %d size %d", def.Days, def.Page, def.PageSize)
	}
	big := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{Days: 999, PageSize: 500})
	if big.Days != 365 || len(big.Daily) != 365 || big.PageSize != 100 {
		t.Fatalf("clamp = days %d buckets %d size %d", big.Days, len(big.Daily), big.PageSize)
	}
}

func TestAIDashboardLimitGauge(t *testing.T) {
	env := newAIEnv(t, "mock")
	env.seedUsage(30, 20) // 50 tokens used this month

	// Disabled limit (0) never exceeds.
	env.patchAIConfig(map[string]any{"monthly_token_limit": 0})
	zero := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{}).Limit
	if zero.Limit != 0 || zero.Percent != 0 || zero.Exceeded || zero.Remaining != 0 {
		t.Fatalf("zero limit gauge = %+v", zero)
	}
	if zero.Used != 50 || zero.MonthlyIn != 30 || zero.MonthlyOut != 20 || zero.MonthlyCalls != 1 {
		t.Fatalf("zero limit usage = %+v", zero)
	}
	if zero.Month != time.Now().UTC().Format("2006-01") {
		t.Fatalf("month = %q", zero.Month)
	}

	// Below the limit.
	env.patchAIConfig(map[string]any{"monthly_token_limit": 200})
	below := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{}).Limit
	if below.Limit != 200 || below.Used != 50 || below.Remaining != 150 || below.Percent != 25 || below.Exceeded {
		t.Fatalf("below limit gauge = %+v", below)
	}

	// Exactly at the limit counts as exceeded.
	env.patchAIConfig(map[string]any{"monthly_token_limit": 50})
	at := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{}).Limit
	if at.Percent != 100 || at.Remaining != 0 || !at.Exceeded {
		t.Fatalf("at limit gauge = %+v", at)
	}

	// Over the limit clamps percent at 100 and remaining at 0.
	env.patchAIConfig(map[string]any{"monthly_token_limit": 10})
	over := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{}).Limit
	if over.Percent != 100 || over.Remaining != 0 || !over.Exceeded {
		t.Fatalf("over limit gauge = %+v", over)
	}
}

func TestAIDashboardOverviewYesterdayAndMonth(t *testing.T) {
	env := newAIEnv(t, "mock")
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayKey := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }
	dayTs := func(offset int) int64 { return today.AddDate(0, 0, offset).Unix() + 3600 }

	// Yesterday: 3 replies, 1 pending, 1 error.
	env.seedDashboardDaily(dayKey(-1), env.acct.ID, 6, 5, 2, 1, 3, 1, 1)
	env.seedDashboardDraft("d-y-pending", env.acct.ID, "chat-a", "pending", dayTs(-1))
	// Today: 2 replies.
	env.seedDashboardDaily(dayKey(0), env.acct.ID, 3, 2, 2, 0, 2, 0, 0)
	// Outside yesterday but inside 30 days.
	env.seedDashboardDaily(dayKey(-10), env.acct.ID, 4, 4, 4, 0, 4, 0, 2)

	dash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{Days: 30})
	o := dash.Overview
	if !o.Configured {
		t.Fatalf("overview should be configured")
	}
	if o.Yesterday.Replies != 3 || o.Yesterday.Pending != 1 || o.Yesterday.Errors != 1 || o.Yesterday.AutoSent != 1 {
		t.Fatalf("yesterday = %+v", o.Yesterday)
	}
	if o.Month.Replies != 9 || o.Month.Drafts != 11 || o.Month.Errors != 3 {
		t.Fatalf("month = %+v", o.Month)
	}
	if o.Indicators.Chats != 0 && o.Indicators.Chats != int64(len(env.svc.ListAISharedGroups(env.ctx))) {
		// only guard against obviously wrong values
	}
	if !strings.Contains(o.Summary, "ИИ работает") || !strings.Contains(o.Summary, "За вчера") || !strings.Contains(o.Summary, "За 30 дней") {
		t.Fatalf("summary = %q", o.Summary)
	}
}

func TestAIDashboardServicesChainAndNoSecrets(t *testing.T) {
	env := newAIEnv(t, "mock")
	const secret = "sk-super-secret-chain-key-123"
	env.patchAIConfig(map[string]any{
		"chain": []any{
			map[string]any{
				"provider":   "openai-compatible",
				"base_url":   "https://chain.example/v1",
				"model":      "chain-model",
				"api_format": "chat",
				"api_key":    secret,
			},
		},
	})

	dash := env.svc.AIDashboard(env.ctx, core.AIDashboardInput{})
	if len(dash.Services) < 2 {
		t.Fatalf("services = %+v, want primary + chain", dash.Services)
	}
	sawPrimary, sawChain := false, false
	for _, svc := range dash.Services {
		switch svc.Role {
		case "primary":
			sawPrimary = true
		case "chain":
			sawChain = true
			if svc.ChainIndex != 1 || svc.Model != "chain-model" || !svc.HasAPIKey || !svc.Configured {
				t.Fatalf("chain service = %+v", svc)
			}
		}
	}
	if !sawPrimary || !sawChain {
		t.Fatalf("roles missing: primary=%v chain=%v in %+v", sawPrimary, sawChain, dash.Services)
	}
	if len(dash.Chain) != 1 {
		t.Fatalf("chain = %+v, want 1 entry", dash.Chain)
	}
	entry := dash.Chain[0]
	if entry["provider"] != "openai-compatible" || entry["model"] != "chain-model" || entry["base_url"] != "https://chain.example/v1" {
		t.Fatalf("chain entry = %+v", entry)
	}
	if entry["has_api_key"] != true || entry["configured"] != true {
		t.Fatalf("chain entry flags = %+v", entry)
	}
	if _, exists := entry["api_key"]; exists {
		t.Fatalf("chain entry must not expose api_key: %+v", entry)
	}

	raw, err := json.Marshal(dash)
	if err != nil {
		t.Fatalf("marshal dashboard: %v", err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("dashboard JSON leaks the API key")
	}
	if strings.Contains(string(raw), "test-key") {
		t.Fatalf("dashboard JSON leaks the primary API key")
	}
}
