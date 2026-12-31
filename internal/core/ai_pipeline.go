package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

const aiProviderTimeout = 45 * time.Minute

// aiVerifyPolicyFromConfig maps the configurable verification switches onto the
// assistant reply verification policy.
func aiVerifyPolicyFromConfig(cfg ai.Config) assistant.VerifyPolicy {
	return assistant.VerifyPolicy{
		Enabled:        cfg.VerifyReply,
		SystemErrors:   cfg.VerifySystemErrors,
		Hallucinations: cfg.VerifyHallucinations,
		Unsafe:         cfg.VerifyUnsafe,
		Leaks:          cfg.VerifyLeaks,
		Structure:      cfg.VerifyStructure,
	}
}

// aiCompleteDecision performs the decision provider call with bounded retries,
// JSON mode and per-call usage recording. Only provider attempts configure the
// usage rows so analytics reflect real provider traffic.
func (s *Service) aiCompleteDecision(ctx context.Context, cfg ai.Config, session, accountID, chatID string, msgs []ai.Message) (string, ai.Usage, int, error) {
	return s.aiCompleteDecisionWith(ctx, cfg, session, accountID, chatID, "decision", true, msgs)
}

// aiCompleteDecisionWith is the shared provider call used by the live pipeline
// (kind=decision) and the dry-run simulator (kind=simulate, events disabled).
func (s *Service) aiCompleteDecisionWith(ctx context.Context, cfg ai.Config, session, accountID, chatID, kind string, emitEvents bool, msgs []ai.Message) (string, ai.Usage, int, error) {
	return s.aiCompleteJSONWith(ctx, cfg, session, accountID, chatID, kind, msgs, ai.CompletionOptions{JSONMode: true}, emitEvents)
}

// ErrAITokenLimitExceeded is returned when the configured monthly token budget
// is already spent. No provider call is made in that case.
var ErrAITokenLimitExceeded = errors.New("monthly AI token limit exceeded")

// aiMonthStart returns the UTC Unix timestamp of the first second of t's month.
func aiMonthStart(t time.Time) int64 {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
}

// aiMonthlyTokensUsed sums input and output tokens recorded in the current UTC
// month. Cached tokens are already part of the input count and are not added
// again.
func (s *Service) aiMonthlyTokensUsed(ctx context.Context) (int64, error) {
	var used int64
	err := s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(tokens_in + tokens_out), 0) FROM ai_usage WHERE ts >= ?`,
		aiMonthStart(time.Now())).Scan(&used)
	return used, err
}

// AIMonthlyTokensUsed exposes the current UTC month usage for handlers/UI.
func (s *Service) AIMonthlyTokensUsed(ctx context.Context) (int64, error) {
	return s.aiMonthlyTokensUsed(ctx)
}

// aiCompleteJSONWith is the generic provider call used for JSON responses:
// decision, extraction (analyze) and vision descriptions. It walks the primary
// provider, then the configured provider chain (or the legacy fallback), and
// applies bounded retries, per-attempt timeout from cfg and usage recording.
func (s *Service) aiCompleteJSONWith(ctx context.Context, cfg ai.Config, session, accountID, chatID, kind string, msgs []ai.Message, opts ai.CompletionOptions, emitEvents bool) (string, ai.Usage, int, error) {
	attempts := 0
	type candidate struct {
		cfg       ai.Config
		isChain   bool
		isPrimary bool
	}
	candidates := []candidate{{cfg: cfg, isPrimary: true}}
	if len(opts.Images) == 0 {
		if len(cfg.Chain) > 0 {
			for _, cc := range cfg.ChainConfigs() {
				candidates = append(candidates, candidate{cfg: cc, isChain: true})
			}
		} else if fcfg, ok := cfg.FallbackConfig(); ok {
			candidates = append(candidates, candidate{cfg: fcfg})
		}
	}
	var lastErr error
	var lastUsage ai.Usage
	for i, cand := range candidates {
		if i > 0 {
			if ctx.Err() != nil {
				return "", lastUsage, attempts, lastErr
			}
			if emitEvents {
				kind := "provider_fallback"
				if cand.isChain {
					kind = "provider_chain"
				}
				s.aiEvent(ctx, accountID, chatID, kind, "warn",
					fmt.Sprintf("primary=%s/%s fallback=%s/%s", cfg.Provider, cfg.Model, cand.cfg.Provider, cand.cfg.Model))
			}
		}
		text, usage, err := s.aiCompleteWithConfig(ctx, cand.cfg, session, accountID, chatID, kind, msgs, opts, emitEvents, &attempts)
		lastUsage = usage
		if err == nil {
			return text, usage, attempts, nil
		}
		lastErr = err
		if errors.Is(err, ErrAITokenLimitExceeded) {
			return "", usage, attempts, err
		}
	}
	return "", lastUsage, attempts, lastErr
}

// aiCompleteWithConfig performs the bounded retry loop for one provider config.
// attempts is shared with the caller so fallback attempts are counted too.
func (s *Service) aiCompleteWithConfig(ctx context.Context, cfg ai.Config, session, accountID, chatID, kind string, msgs []ai.Message, opts ai.CompletionOptions, emitEvents bool, attempts *int) (string, ai.Usage, error) {
	client := ai.NewClient(cfg)
	const maxAttempts = 3
	var lastErr error
	var usage ai.Usage
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if cfg.MonthlyTokenLimit > 0 {
			used, uerr := s.aiMonthlyTokensUsed(ctx)
			if uerr == nil && used >= cfg.MonthlyTokenLimit {
				limitErr := fmt.Errorf("%w: used %d of %d tokens in %s", ErrAITokenLimitExceeded, used, cfg.MonthlyTokenLimit, time.Now().UTC().Format("2006-01"))
				if emitEvents {
					s.aiEvent(ctx, accountID, chatID, "token_limit", "warn", limitErr.Error())
				}
				return "", usage, limitErr
			}
		}
		*attempts = *attempts + 1
		rctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.TimeoutSec)*time.Second)
		start := time.Now()
		res, err := client.CompleteDetailed(rctx, session, msgs, opts)
		cancel()
		latency := int(time.Since(start).Milliseconds())
		detail := fmt.Sprintf("attempt=%d status=ok", attempt)
		if err != nil {
			detail = fmt.Sprintf("attempt=%d status=error %s", attempt, truncateAIText(sanitizeAIText(err.Error(), cfg.APIKey), 160))
		}
		s.aiRecordUsage(ctx, accountID, chatID, kind, cfg.Provider, cfg.Model, res.Usage, latency, detail)
		if err == nil {
			return res.Text, res.Usage, nil
		}
		lastErr = err
		usage = res.Usage
		if attempt == maxAttempts || !aiRetryableError(err) || ctx.Err() != nil {
			break
		}
		wait := time.Duration(attempt) * time.Second
		if emitEvents {
			s.aiEvent(ctx, "", "", "provider_retry", "warn", fmt.Sprintf("attempt=%d error=%s", attempt, truncateAIText(sanitizeAIText(err.Error(), cfg.APIKey), 160)))
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return "", usage, ctx.Err()
		}
	}
	return "", usage, lastErr
}

func (s *Service) aiRecordUsage(ctx context.Context, accountID, chatID, kind, provider, model string, u ai.Usage, latencyMs int, detail string) {
	detail = truncateAIText(sanitizeAIText(detail, ""), 240)
	_, _ = s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_usage(ts, account_id, chat_id, kind, provider, model, tokens_in, tokens_out, cached_tokens, latency_ms, detail)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		time.Now().Unix(), accountID, chatID, kind, provider, model, u.PromptTokens, u.CompletionTokens, u.CachedTokens, latencyMs, detail)
}

func (s *Service) aiLoadStyleProfile(ctx context.Context, accountID, chatID string) string {
	var parts []string
	seen := map[string]bool{}
	load := func(acc, scope, cid string) {
		var summary, rulesRaw string
		if err := s.Store.DB.QueryRowContext(ctx,
			`SELECT summary, rules_json FROM ai_style_profiles WHERE account_id=? AND chat_id=? AND scope=? LIMIT 1`,
			acc, cid, scope).Scan(&summary, &rulesRaw); err != nil {
			return
		}
		if text := strings.TrimSpace(summary); text != "" && !seen[text] {
			seen[text] = true
			parts = append(parts, text)
		}
		var rules []string
		if json.Unmarshal([]byte(rulesRaw), &rules) == nil {
			for _, r := range rules {
				if r = strings.TrimSpace(r); r != "" && !aiIsGreetingStyleRule(r) && !seen[r] {
					seen[r] = true
					parts = append(parts, "- "+r)
				}
			}
		}
	}
	_, refs := s.aiSharedContext(ctx, accountID, chatID)
	for _, ref := range refs {
		if strings.TrimSpace(ref.ChatID) != "" {
			load(ref.AccountID, "chat", ref.ChatID)
		}
	}
	load(accountID, "global", "")
	return strings.Join(parts, "\n")
}
