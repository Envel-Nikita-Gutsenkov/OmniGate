package core

import (
	"context"
	"strings"
	"time"
)

// AIDashboardInput are the query parameters of the Stats view.
type AIDashboardInput struct {
	Days      int
	AccountID string
	ChatID    string
	Page      int
	PageSize  int
}

// AIDashboardDay is one bucket of the daily/monthly series.
type AIDashboardDay struct {
	Day           string `json:"day"`
	Calls         int64  `json:"calls"`
	Errors        int64  `json:"errors"`
	TokensIn      int64  `json:"tokens_in"`
	TokensOut     int64  `json:"tokens_out"`
	CachedTokens  int64  `json:"cached_tokens"`
	TotalTokens   int64  `json:"total_tokens"`
	CacheHitPct   int    `json:"cache_hit_pct"`
	Requests      int64  `json:"requests"`
	Drafts        int64  `json:"drafts"`
	Approved      int64  `json:"approved"`
	Rejected      int64  `json:"rejected"`
	Sent          int64  `json:"sent"`
	AutoSent      int64  `json:"autosent"`
	PipelineError int64  `json:"pipeline_errors"`
}

// AIDashboardCards are the headline totals for the selected range.
type AIDashboardCards struct {
	Calls         int64 `json:"calls"`
	Errors        int64 `json:"errors"`
	TokensIn      int64 `json:"tokens_in"`
	TokensOut     int64 `json:"tokens_out"`
	TotalTokens   int64 `json:"total_tokens"`
	CachedTokens  int64 `json:"cached_tokens"`
	CacheHitPct   int   `json:"cache_hit_pct"`
	Requests      int64 `json:"requests"`
	Drafts        int64 `json:"drafts"`
	Pending       int64 `json:"pending"`
	Blocked       int64 `json:"blocked"`
	Rejected      int64 `json:"rejected"`
	Sent          int64 `json:"sent"`
	AutoSent      int64 `json:"autosent"`
	Approved      int64 `json:"approved"`
	PipelineError int64 `json:"pipeline_errors"`
}

// AIDashboardLimit is the monthly token budget gauge.
type AIDashboardLimit struct {
	Limit        int64  `json:"limit"`
	Used         int64  `json:"used"`
	Remaining    int64  `json:"remaining"`
	Percent      int    `json:"percent"`
	Exceeded     bool   `json:"exceeded"`
	Month        string `json:"month"`
	MonthlyIn    int64  `json:"month_tokens_in"`
	MonthlyOut   int64  `json:"month_tokens_out"`
	MonthlyCalls int64  `json:"month_calls"`
}

// AIDashboardPeriod is a plain-language counter block for one UTC window.
type AIDashboardPeriod struct {
	From     int64 `json:"from"`
	To       int64 `json:"to"`
	Requests int64 `json:"requests"`
	Drafts   int64 `json:"drafts"`
	Replies  int64 `json:"replies"`
	AutoSent int64 `json:"autosent"`
	Pending  int64 `json:"pending"`
	Approved int64 `json:"approved"`
	Rejected int64 `json:"rejected"`
	Errors   int64 `json:"errors"`
}

// AIDashboardIndicators are the database/knowledge indicators shown on the
// Overview tab.
type AIDashboardIndicators struct {
	Projects       int64 `json:"projects"`
	Chats          int64 `json:"chats"`
	KnowledgeItems int64 `json:"knowledge_items"`
	RepoDocs       int64 `json:"repo_docs"`
	MemoryFiles    int64 `json:"memory_files"`
	Profiles       int64 `json:"profiles"`
	SitePages      int64 `json:"site_pages"`
	Sites          int64 `json:"sites"`
	Repos          int64 `json:"repos"`
	TestSessions   int64 `json:"test_sessions"`
}

// AIDashboardOverview is the calm summary block of the Overview tab.
type AIDashboardOverview struct {
	Configured bool                  `json:"configured"`
	Summary    string                `json:"summary"`
	Yesterday  AIDashboardPeriod     `json:"yesterday"`
	Month      AIDashboardPeriod     `json:"month"`
	Indicators AIDashboardIndicators `json:"indicators"`
}

// AIDashboard is the payload of GET /api/ai/dashboard.
type AIDashboard struct {
	Days       int                 `json:"days"`
	AccountID  string              `json:"account_id,omitempty"`
	ChatID     string              `json:"chat_id,omitempty"`
	From       int64               `json:"from"`
	To         int64               `json:"to"`
	Cards      AIDashboardCards    `json:"cards"`
	Daily      []AIDashboardDay    `json:"daily"`
	Monthly    []AIDashboardDay    `json:"monthly"`
	Limit      AIDashboardLimit    `json:"limit"`
	Services   []AIServiceInfo     `json:"services"`
	Chain      []map[string]any    `json:"chain"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"page_size"`
	Drafts     []AIDraft           `json:"drafts"`
	DraftTotal int                 `json:"draft_total"`
	Usage      []AIUsageRow        `json:"usage"`
	UsageTotal int                 `json:"usage_total"`
	Overview   AIDashboardOverview `json:"overview"`
}

// clampDashboardInput normalizes the query parameters.
func clampDashboardInput(in AIDashboardInput) AIDashboardInput {
	if in.Days <= 0 {
		in.Days = 30
	}
	if in.Days > 365 {
		in.Days = 365
	}
	if in.Page <= 0 {
		in.Page = 1
	}
	if in.PageSize <= 0 {
		in.PageSize = 20
	}
	if in.PageSize > 100 {
		in.PageSize = 100
	}
	in.AccountID = strings.TrimSpace(in.AccountID)
	in.ChatID = strings.TrimSpace(in.ChatID)
	return in
}

// AIDashboard builds the Stats view payload for the selected range, optional
// account/chat filter and pagination. Secrets are never included.
func (s *Service) AIDashboard(ctx context.Context, in AIDashboardInput) AIDashboard {
	in = clampDashboardInput(in)
	now := time.Now().UTC()
	// Inclusive day range: from = start of (today - days + 1) in UTC.
	endDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	startDay := endDay.AddDate(0, 0, -(in.Days - 1))
	from := startDay.Unix()
	to := endDay.AddDate(0, 0, 1).Unix() - 1
	out := AIDashboard{
		Days: in.Days, AccountID: in.AccountID, ChatID: in.ChatID,
		From: from, To: to,
		Daily: []AIDashboardDay{}, Monthly: []AIDashboardDay{},
		Services: []AIServiceInfo{}, Chain: []map[string]any{},
		Drafts: []AIDraft{}, Usage: []AIUsageRow{},
		Page: in.Page, PageSize: in.PageSize,
	}

	// Usage filter builder (ts column named ts).
	usageWhere := `ts >= ? AND ts <= ?`
	usageArgs := []any{from, to}
	if in.AccountID != "" {
		usageWhere += ` AND account_id = ?`
		usageArgs = append(usageArgs, in.AccountID)
	}
	if in.ChatID != "" {
		usageWhere += ` AND chat_id = ?`
		usageArgs = append(usageArgs, in.ChatID)
	}

	// Daily buckets seeded with every day in range so charts have no gaps.
	dayIdx := map[string]int{}
	dayList := make([]AIDashboardDay, 0, in.Days)
	for d := startDay; !d.After(endDay); d = d.AddDate(0, 0, 1) {
		key := d.Format("2006-01-02")
		dayIdx[key] = len(dayList)
		dayList = append(dayList, AIDashboardDay{Day: key})
	}

	// Daily pipeline stats (account filter only; chat is not stored there, so a
	// chat filter skips the pipeline series entirely instead of showing
	// account-wide numbers under a chat label).
	if in.ChatID == "" {
		where := `day >= ? AND day <= ?`
		args := []any{startDay.Format("2006-01-02"), endDay.Format("2006-01-02")}
		if in.AccountID != "" {
			where += ` AND account_id = ?`
			args = append(args, in.AccountID)
		}
		if rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT day, COALESCE(SUM(requests),0), COALESCE(SUM(drafts),0), COALESCE(SUM(approved),0),
			        COALESCE(SUM(rejected),0), COALESCE(SUM(sent),0), COALESCE(SUM(autosent),0), COALESCE(SUM(errors),0)
			 FROM ai_daily_stats WHERE `+where+` GROUP BY day ORDER BY day`, args...); err == nil {
			for rows.Next() {
				var d AIDashboardDay
				if rows.Scan(&d.Day, &d.Requests, &d.Drafts, &d.Approved, &d.Rejected, &d.Sent, &d.AutoSent, &d.PipelineError) == nil {
					if i, ok := dayIdx[d.Day]; ok {
						dayList[i].Requests = d.Requests
						dayList[i].Drafts = d.Drafts
						dayList[i].Approved = d.Approved
						dayList[i].Rejected = d.Rejected
						dayList[i].Sent = d.Sent
						dayList[i].AutoSent = d.AutoSent
						dayList[i].PipelineError = d.PipelineError
					}
				}
			}
			rows.Close()
		}
	}

	// Daily usage stats grouped by UTC day.
	if rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT strftime('%Y-%m-%d', ts, 'unixepoch') AS day, COUNT(*),
		        COALESCE(SUM(tokens_in),0), COALESCE(SUM(tokens_out),0), COALESCE(SUM(cached_tokens),0),
		        COALESCE(SUM(CASE WHEN detail LIKE '%status=error%' THEN 1 ELSE 0 END),0)
		 FROM ai_usage WHERE `+usageWhere+` GROUP BY day ORDER BY day`,
		usageArgs...); err == nil {
		for rows.Next() {
			var day string
			var calls, tin, tout, cached, errs int64
			if rows.Scan(&day, &calls, &tin, &tout, &cached, &errs) == nil {
				if i, ok := dayIdx[day]; ok {
					dayList[i].Calls = calls
					dayList[i].TokensIn = tin
					dayList[i].TokensOut = tout
					dayList[i].CachedTokens = cached
					dayList[i].Errors = errs
					dayList[i].TotalTokens = tin + tout
					dayList[i].CacheHitPct = aiCacheHitPct(cached, tin)
				}
			}
		}
		rows.Close()
	}
	out.Daily = dayList

	// Monthly buckets aggregated from daily series.
	monthIdx := map[string]int{}
	monthly := []AIDashboardDay{}
	for _, d := range dayList {
		key := d.Day
		if len(key) >= 7 {
			key = key[:7]
		}
		i, ok := monthIdx[key]
		if !ok {
			i = len(monthly)
			monthIdx[key] = i
			monthly = append(monthly, AIDashboardDay{Day: key})
		}
		m := &monthly[i]
		m.Calls += d.Calls
		m.Errors += d.Errors
		m.TokensIn += d.TokensIn
		m.TokensOut += d.TokensOut
		m.CachedTokens += d.CachedTokens
		m.Requests += d.Requests
		m.Drafts += d.Drafts
		m.Approved += d.Approved
		m.Rejected += d.Rejected
		m.Sent += d.Sent
		m.AutoSent += d.AutoSent
		m.PipelineError += d.PipelineError
	}
	for i := range monthly {
		monthly[i].TotalTokens = monthly[i].TokensIn + monthly[i].TokensOut
		monthly[i].CacheHitPct = aiCacheHitPct(monthly[i].CachedTokens, monthly[i].TokensIn)
	}
	out.Monthly = monthly

	// Range cards from usage + daily series.
	for _, d := range dayList {
		out.Cards.Calls += d.Calls
		out.Cards.Errors += d.Errors
		out.Cards.TokensIn += d.TokensIn
		out.Cards.TokensOut += d.TokensOut
		out.Cards.CachedTokens += d.CachedTokens
		out.Cards.Requests += d.Requests
		out.Cards.Drafts += d.Drafts
		out.Cards.Approved += d.Approved
		out.Cards.Rejected += d.Rejected
		out.Cards.Sent += d.Sent
		out.Cards.AutoSent += d.AutoSent
		out.Cards.PipelineError += d.PipelineError
	}
	out.Cards.TotalTokens = out.Cards.TokensIn + out.Cards.TokensOut
	out.Cards.CacheHitPct = aiCacheHitPct(out.Cards.CachedTokens, out.Cards.TokensIn)

	// Daily stats cannot be filtered by chat, so under a chat filter the
	// pipeline cards come from the draft table only: clear the account-wide
	// daily aggregates first to avoid double counting.
	if in.ChatID != "" {
		out.Cards.Requests = 0
		out.Cards.Drafts = 0
		out.Cards.Approved = 0
		out.Cards.Rejected = 0
		out.Cards.Sent = 0
		out.Cards.AutoSent = 0
		out.Cards.PipelineError = 0
	}

	// Draft status counts filtered by range/account/chat.
	draftWhere := `created_at >= ? AND created_at <= ?`
	draftArgs := []any{from, to}
	if in.AccountID != "" {
		draftWhere += ` AND account_id = ?`
		draftArgs = append(draftArgs, in.AccountID)
	}
	if in.ChatID != "" {
		draftWhere += ` AND chat_id = ?`
		draftArgs = append(draftArgs, in.ChatID)
	}
	if rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT status, COUNT(*) FROM ai_drafts WHERE `+draftWhere+` GROUP BY status`, draftArgs...); err == nil {
		for rows.Next() {
			var st string
			var n int64
			if rows.Scan(&st, &n) == nil {
				switch st {
				case "pending":
					out.Cards.Pending += n
				case "blocked":
					out.Cards.Blocked += n
				}
				if in.ChatID != "" {
					// Daily stats cannot be filtered by chat, so derive the
					// draft totals directly from the draft table in that case.
					out.Cards.Drafts += n
					switch st {
					case "sent":
						out.Cards.Approved += n
						out.Cards.Sent += n
					case "rejected":
						out.Cards.Rejected += n
					}
				}
			}
		}
		rows.Close()
	}

	// Paginated drafts table.
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_drafts WHERE `+draftWhere, draftArgs...).Scan(&out.DraftTotal); err != nil {
		out.DraftTotal = 0
	}
	offset := (in.Page - 1) * in.PageSize
	drows, derr := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiDraftCols+` FROM ai_drafts WHERE `+draftWhere+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, draftArgs...), in.PageSize, offset)...)
	if derr == nil {
		for drows.Next() {
			if d, err := scanAIDraft(drows); err == nil {
				out.Drafts = append(out.Drafts, d)
			}
		}
		drows.Close()
	}

	// Paginated usage table.
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_usage WHERE `+usageWhere, usageArgs...).Scan(&out.UsageTotal); err != nil {
		out.UsageTotal = 0
	}
	urows, uerr := s.Store.DB.QueryContext(ctx,
		`SELECT ts, account_id, chat_id, kind, model, tokens_in, tokens_out, cached_tokens, latency_ms
		 FROM ai_usage WHERE `+usageWhere+` ORDER BY ts DESC, id DESC LIMIT ? OFFSET ?`,
		append(append([]any{}, usageArgs...), in.PageSize, offset)...)
	if uerr == nil {
		for urows.Next() {
			var r AIUsageRow
			if urows.Scan(&r.Ts, &r.AccountID, &r.ChatID, &r.Kind, &r.Model, &r.TokensIn, &r.TokensOut, &r.CachedTokens, &r.LatencyMs) == nil {
				out.Usage = append(out.Usage, r)
			}
		}
		urows.Close()
	}

	// Monthly limit gauge, chain and service status.
	cfg, master, enabled, _ := s.AIModuleState(ctx)
	usage := s.aiUsageStats(ctx)
	out.Services = s.aiServiceInfos(ctx, cfg, master, enabled, usage)
	out.Chain = cfg.PublicChain()
	if out.Chain == nil {
		out.Chain = []map[string]any{}
	}
	used, _ := s.aiMonthlyTokensUsed(ctx)
	limit := cfg.MonthlyTokenLimit
	lim := AIDashboardLimit{Limit: limit, Used: used, Month: now.Format("2006-01")}
	lim.MonthlyIn = usage.Month.TokensIn
	lim.MonthlyOut = usage.Month.TokensOut
	lim.MonthlyCalls = usage.Month.Calls
	if limit > 0 {
		if used >= limit {
			lim.Exceeded = true
			lim.Remaining = 0
			lim.Percent = 100
		} else {
			lim.Remaining = limit - used
			lim.Percent = int(used * 100 / limit)
		}
	}
	out.Limit = lim

	// Overview block: yesterday/30-day counters, DB indicators and a plain
	// Russian summary. Uses the already-loaded module state.
	configured := master && enabled && cfg.APIKey != "" && cfg.Model != ""
	overview := AIDashboardOverview{
		Configured: configured,
		Yesterday:  s.aiDashboardPeriod(ctx, endDay.AddDate(0, 0, -1), endDay.AddDate(0, 0, -1), in.AccountID, in.ChatID),
		Month:      s.aiDashboardPeriod(ctx, endDay.AddDate(0, 0, -29), endDay, in.AccountID, in.ChatID),
		Indicators: s.aiDashboardIndicators(ctx),
	}
	overview.Summary = aiDashboardSummary(overview)
	out.Overview = overview
	return out
}

// aiDashboardPeriod collects counters for the UTC days [startDay, endDay].
func (s *Service) aiDashboardPeriod(ctx context.Context, startDay, endDay time.Time, accountID, chatID string) AIDashboardPeriod {
	period := AIDashboardPeriod{
		From: startDay.Unix(),
		To:   endDay.AddDate(0, 0, 1).Unix() - 1,
	}
	if strings.TrimSpace(chatID) != "" {
		where := `created_at >= ? AND created_at <= ?`
		args := []any{period.From, period.To}
		if accountID != "" {
			where += ` AND account_id = ?`
			args = append(args, accountID)
		}
		where += ` AND chat_id = ?`
		args = append(args, chatID)
		if rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT status, auto, COUNT(*) FROM ai_drafts WHERE `+where+` GROUP BY status, auto`, args...); err == nil {
			for rows.Next() {
				var st string
				var auto int
				var n int64
				if rows.Scan(&st, &auto, &n) != nil {
					continue
				}
				period.Drafts += n
				switch st {
				case "pending":
					period.Pending += n
				case "sent":
					period.Replies += n
					period.Approved += n
					if auto == 1 {
						period.AutoSent += n
					}
				case "rejected":
					period.Rejected += n
				case "error":
					period.Errors += n
				}
			}
			rows.Close()
		}
		return period
	}
	where := `day >= ? AND day <= ?`
	args := []any{startDay.Format("2006-01-02"), endDay.Format("2006-01-02")}
	if accountID != "" {
		where += ` AND account_id = ?`
		args = append(args, accountID)
	}
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(requests),0), COALESCE(SUM(drafts),0), COALESCE(SUM(approved),0),
		        COALESCE(SUM(rejected),0), COALESCE(SUM(sent),0), COALESCE(SUM(autosent),0), COALESCE(SUM(errors),0)
		 FROM ai_daily_stats WHERE `+where, args...).Scan(
		&period.Requests, &period.Drafts, &period.Approved, &period.Rejected, &period.Replies, &period.AutoSent, &period.Errors); err != nil {
		period.Requests, period.Drafts, period.Approved, period.Rejected, period.Replies, period.AutoSent, period.Errors = 0, 0, 0, 0, 0, 0, 0
	}
	dwhere := `created_at >= ? AND created_at <= ? AND status = 'pending'`
	dargs := []any{period.From, period.To}
	if accountID != "" {
		dwhere += ` AND account_id = ?`
		dargs = append(dargs, accountID)
	}
	_ = s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_drafts WHERE `+dwhere, dargs...).Scan(&period.Pending)
	return period
}

func (s *Service) aiDashboardIndicators(ctx context.Context) AIDashboardIndicators {
	var ind AIDashboardIndicators
	count := func(query string) int64 {
		var n int64
		_ = s.Store.DB.QueryRowContext(ctx, query).Scan(&n)
		return n
	}
	ind.Projects = count(`SELECT COUNT(*) FROM ai_shared_groups`)
	ind.Chats = count(`SELECT COUNT(*) FROM ai_shared_chats`)
	ind.KnowledgeItems = count(`SELECT COUNT(*) FROM ai_knowledge_items`)
	ind.RepoDocs = count(`SELECT COUNT(*) FROM ai_knowledge`)
	ind.MemoryFiles = count(`SELECT COUNT(*) FROM ai_memory_files`)
	ind.Profiles = count(`SELECT COUNT(*) FROM ai_style_profiles`)
	ind.SitePages = count(`SELECT COUNT(*) FROM ai_site_pages`)
	ind.Sites = count(`SELECT COUNT(*) FROM ai_sites`)
	ind.Repos = count(`SELECT COUNT(*) FROM ai_repos`)
	ind.TestSessions = count(`SELECT COUNT(*) FROM ai_test_sessions`)
	return ind
}

func aiDashboardSummary(o AIDashboardOverview) string {
	ind := o.Indicators
	if !o.Configured {
		return "ИИ выключен или не настроен: проверьте провайдера и модель в «Настройках ИИ». " +
			"Проектов: " + aiItoa(ind.Projects) + ", чатов: " + aiItoa(ind.Chats) + "."
	}
	return "ИИ работает. Проектов: " + aiItoa(ind.Projects) + ", чатов: " + aiItoa(ind.Chats) +
		". За вчера: ответов — " + aiItoa(o.Yesterday.Replies) + ", ждут подтверждения — " + aiItoa(o.Yesterday.Pending) +
		", ошибок — " + aiItoa(o.Yesterday.Errors) + ". За 30 дней: ответов — " + aiItoa(o.Month.Replies) +
		". База знаний: " + aiItoa(ind.KnowledgeItems) + " записей, документов GitHub: " + aiItoa(ind.RepoDocs) +
		", файлов памяти: " + aiItoa(ind.MemoryFiles) + "."
}

func aiItoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
