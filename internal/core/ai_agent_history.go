package core

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/assistant"
)

func (s *Service) aiLoadRelatedHistory(ctx context.Context, accountID, chatID, excludeID, query string, maxItems, maxChars int) []assistant.HistoryLine {
	accountID = strings.TrimSpace(accountID)
	chatID = strings.TrimSpace(chatID)
	if accountID == "" || chatID == "" || maxItems <= 0 || maxChars <= 0 {
		return nil
	}
	qwords := aiQueryWords(aiAgentQueryTerms(query))
	if len(qwords) == 0 {
		return nil
	}
	_, refs := s.aiSharedContext(ctx, accountID, chatID)
	if len(refs) > 6 {
		refs = refs[:6]
	}
	type scoredLine struct {
		line  assistant.HistoryLine
		score int
		date  int64
	}
	var scored []scoredLine
	seen := map[string]bool{}
	for _, ref := range refs {
		if ref.AccountID == "" || ref.ChatID == "" {
			continue
		}
		messenger := ""
		if acc, err := s.GetAccount(ctx, ref.AccountID); err == nil {
			messenger = acc.Messenger
		}
		selfRef := ref.AccountID == accountID && ref.ChatID == chatID
		rows, err := s.Store.DB.QueryContext(ctx,
			`SELECT message_id, data_json FROM messages WHERE account_id=? AND chat_id=? ORDER BY date_col DESC, message_id DESC LIMIT 400`,
			ref.AccountID, ref.ChatID)
		if err != nil {
			continue
		}
		var msgs []adapters.Message
		for rows.Next() {
			var mid, raw string
			if rows.Scan(&mid, &raw) != nil {
				continue
			}
			if selfRef && excludeID != "" && mid == excludeID {
				continue
			}
			var m adapters.Message
			if json.Unmarshal([]byte(raw), &m) != nil {
				continue
			}
			if selfRef && excludeID != "" && m.ID == excludeID {
				continue
			}
			msgs = append(msgs, m)
		}
		rows.Close()
		for _, m := range msgs {
			text := strings.TrimSpace(m.Text)
			if text == "" {
				continue
			}
			norm := aiNormalizeForMatch(text)
			if aiMentionsRemoteTool(norm) {
				continue
			}
			words := aiWordSet(norm)
			score := 0
			for _, qw := range qwords {
				if aiWordHit(qw, words) {
					score++
				}
			}
			if score <= 0 {
				continue
			}
			probe := aiNormBlock(text)
			if probe == "" || seen[probe] {
				continue
			}
			seen[probe] = true
			who := m.SenderName
			if who == "" {
				who = m.SenderID
			}
			if m.IsOutgoing {
				who = "Owner"
			}
			if who == "" {
				who = "Unknown"
			}
			if label := aiMessengerLabel(messenger); label != "" {
				who += " [" + label + "]"
			}
			when := time.Unix(m.Date, 0).UTC().Format("2006-01-02 15:04")
			line := assistant.HistoryLine{When: when, Who: who, Text: truncateAIText(text, 500)}
			scored = append(scored, scoredLine{line: line, score: score, date: m.Date})
		}
	}
	if len(scored) == 0 {
		return nil
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].date > scored[j].date
	})
	lines := make([]assistant.HistoryLine, 0, maxItems)
	total := 0
	for _, sl := range scored {
		if len(lines) >= maxItems {
			break
		}
		cost := len(sl.line.When) + len(sl.line.Who) + len(sl.line.Text) + 8
		if total+cost > maxChars && len(lines) > 0 {
			break
		}
		lines = append(lines, sl.line)
		total += cost
	}
	if len(lines) == 0 {
		return nil
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].When < lines[j].When })
	return lines
}

// aiMergeRelated combines base related history with investigation findings,
// excluding lines already present in the local conversation and duplicates.
func aiMergeRelated(base, extra, local []assistant.HistoryLine) []assistant.HistoryLine {
	if len(base) == 0 && len(extra) == 0 {
		return nil
	}
	localProbes := map[string]bool{}
	for _, ln := range local {
		if p := aiProbe(ln.Who + ": " + ln.Text); p != "" {
			localProbes[p] = true
		}
		if p := aiProbe(ln.Text); p != "" {
			localProbes[p] = true
		}
	}
	seen := map[string]bool{}
	out := make([]assistant.HistoryLine, 0, len(base)+len(extra))
	appendLine := func(ln assistant.HistoryLine) {
		text := strings.TrimSpace(ln.Text)
		if text == "" {
			return
		}
		if aiMentionsRemoteTool(aiNormalizeForMatch(text)) {
			return
		}
		if p := aiProbe(ln.Who + ": " + ln.Text); p != "" {
			if localProbes[p] || seen[p] {
				return
			}
			seen[p] = true
		}
		if p := aiProbe(ln.Text); p != "" {
			if localProbes[p] || seen[p] {
				return
			}
			seen[p] = true
		}
		out = append(out, ln)
	}
	for _, ln := range base {
		appendLine(ln)
	}
	for _, ln := range extra {
		appendLine(ln)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func aiScopeLabel(sc aiKnowledgeScope) string {
	if sc.none {
		return "none"
	}
	var parts []string
	if sc.chat {
		parts = append(parts, "chat")
	}
	if sc.global {
		parts = append(parts, "global")
	}
	if sc.github {
		parts = append(parts, "github")
	}
	if sc.site {
		parts = append(parts, "site")
	}
	if len(sc.repos) > 0 {
		names := make([]string, 0, len(sc.repos))
		for r := range sc.repos {
			names = append(names, "repo:"+r)
		}
		sort.Strings(names)
		parts = append(parts, strings.Join(names, "+"))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}

// aiRunAgentTools runs the investigation tools in parallel and returns one
// result per tool in a fixed order. Each tool is bounded by its own timeout and
// a panic is converted into an error result so the stage never crashes.
