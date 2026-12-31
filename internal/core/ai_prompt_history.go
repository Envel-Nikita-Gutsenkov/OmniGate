package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"private-gateway/internal/adapters"
	"private-gateway/internal/assistant"
)

// aiKnowledgeCandidate is one active knowledge row considered for retrieval.
// rankTier orders tied candidates: chat-scoped rows come before global ones.
type aiKnowledgeCandidate struct {
	kind    string
	title   string
	content string
	tier    int
}

// aiScoreKnowledge ranks candidate knowledge items against a query using simple
// language-agnostic word overlap with prefix matching. It is deterministic and
// never calls a network service. Irrelevant items are kept as a fallback only
// when nothing matches so a chat with one fact still has grounding.
func aiScoreKnowledge(items []aiKnowledgeCandidate, query string, maxItems, maxChars int) []assistant.PromptFact {
	if len(items) == 0 || maxItems <= 0 || maxChars <= 0 {
		return nil
	}
	qwords := aiQueryWords(query)
	type scored struct {
		idx   int
		score int
	}
	list := make([]scored, 0, len(items))
	matched := 0
	for i, it := range items {
		score := 0
		if len(qwords) > 0 {
			titleWords := aiWordSet(it.title)
			contentWords := aiWordSet(it.content)
			for _, qw := range qwords {
				if aiWordHit(qw, titleWords) {
					score += 3
				}
				if aiWordHit(qw, contentWords) {
					score++
				}
			}
		}
		if score > 0 {
			matched++
		}
		list = append(list, scored{idx: i, score: score})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := items[list[i].idx], items[list[j].idx]
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		return list[i].idx < list[j].idx
	})
	out := make([]assistant.PromptFact, 0, maxItems)
	total := 0
	for _, s := range list {
		if matched > 0 && s.score == 0 {
			continue
		}
		if len(out) >= maxItems || total >= maxChars {
			break
		}
		it := items[s.idx]
		remain := maxChars - total
		content := it.content
		if len(content) > 1200 {
			content = content[:1200]
		}
		if len(content) > remain {
			if remain <= 80 {
				break
			}
			content = content[:remain]
		}
		total += len(content)
		out = append(out, assistant.PromptFact{Kind: it.kind, Title: it.title, Content: content})
	}
	return out
}

func aiQueryWords(query string) []string {
	raw := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 'а' && r <= 'я' || r == 'ё')
	})
	seen := map[string]bool{}
	var out []string
	for _, w := range raw {
		if len([]rune(w)) < 3 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

func aiWordSet(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 'а' && r <= 'я' || r == 'ё')
	})
}

func aiWordHit(q string, words []string) bool {
	qr := []rune(q)
	for _, w := range words {
		if w == q {
			return true
		}
		wr := []rune(w)
		if len(qr) >= 4 && len(wr) >= 4 {
			pref := 4
			if len(qr) < pref {
				pref = len(qr)
			}
			if len(wr) < pref {
				pref = len(wr)
			}
			if string(qr[:pref]) == string(wr[:pref]) {
				return true
			}
		}
	}
	return false
}

// aiLoadPromptKnowledgeItems retrieves active knowledge for a chat under the
// configured scope, ranked against the current query and bounded by budget.
func (s *Service) aiLoadPromptKnowledgeItems(ctx context.Context, accountID, chatID, query string, sc aiKnowledgeScope) []assistant.PromptFact {
	if sc.none {
		return nil
	}
	var items []aiKnowledgeCandidate
	load := func(tier int, query string, args ...any) {
		rows, err := s.Store.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var kind, title, content string
			if rows.Scan(&kind, &title, &content) != nil {
				continue
			}
			content = strings.TrimSpace(content)
			if content == "" {
				continue
			}
			if len(content) > 6000 {
				content = content[:6000]
			}
			kind = strings.TrimSpace(kind)
			if kind == "" {
				kind = "fact"
			}
			items = append(items, aiKnowledgeCandidate{kind: kind, title: strings.TrimSpace(title), content: content, tier: tier})
		}
	}
	if sc.chat && strings.TrimSpace(chatID) != "" {
		_, refs := s.aiSharedContext(ctx, accountID, chatID)
		for _, ref := range refs {
			if ref.AccountID == "" || ref.ChatID == "" {
				continue
			}
			load(0, `SELECT kind, title, content FROM ai_knowledge_items
			 WHERE active=1 AND account_id=? AND chat_id=? ORDER BY created_at ASC, id ASC LIMIT 100`, ref.AccountID, ref.ChatID)
		}
	}
	if sc.global {
		load(1, `SELECT kind, title, content FROM ai_knowledge_items
			 WHERE active=1 AND account_id=? AND chat_id='' ORDER BY created_at ASC, id ASC LIMIT 100`, accountID)
	}
	return aiScoreKnowledge(items, query, 8, 2600)
}

func (s *Service) aiLoadAssistantHistory(ctx context.Context, accountID, chatID, excludeID string, limit, maxChars int) ([]assistant.HistoryLine, string, string) {
	return s.aiLoadAssistantHistoryFor(ctx, accountID, chatID, excludeID, adapters.Message{}, limit, maxChars)
}

// aiLoadAssistantHistoryFor loads recent chat history and makes sure recent
// messages from the current sender survive even in a busy shared support chat.
type aiAttachmentContext struct {
	VisionNote string
	Reply      string
}

// aiLoadAttachmentContext maps incoming message IDs to what the assistant
// already knows about their attachments: the persisted vision description, or
// for older drafts the assistant reply that reviewed the image. Keeping this
// lets later turns remember the attachment without downloading it again.
func (s *Service) aiLoadAttachmentContext(ctx context.Context, accountID, chatID string) map[string]aiAttachmentContext {
	out := map[string]aiAttachmentContext{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT incoming_message_id, vision_note, status, draft_text FROM ai_drafts
		 WHERE account_id=? AND chat_id=? AND incoming_message_id<>'' ORDER BY created_at DESC LIMIT 200`,
		accountID, chatID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var mid, note, status, reply string
		if rows.Scan(&mid, &note, &status, &reply) != nil {
			continue
		}
		if _, seen := out[mid]; seen {
			continue
		}
		if n := strings.TrimSpace(note); n != "" {
			out[mid] = aiAttachmentContext{VisionNote: n}
			continue
		}
		if status == "sent" && strings.TrimSpace(reply) != "" {
			out[mid] = aiAttachmentContext{Reply: truncateAIText(strings.TrimSpace(reply), 600)}
		}
	}
	return out
}

// aiHistoryMessageText turns a message with attachments into a text line the
// model can see. Previously attachment-only messages were skipped entirely, so
// the assistant forgot that the customer had already sent a screenshot.
func aiHistoryMessageText(m adapters.Message, contexts map[string]aiAttachmentContext) string {
	text := strings.TrimSpace(m.Text)
	if len(m.Attachments) == 0 {
		return text
	}
	parts := make([]string, 0, len(m.Attachments))
	for _, att := range m.Attachments {
		label := strings.ToLower(strings.TrimSpace(att.Type))
		if aiAttachmentIsImage(att) {
			label = "photo"
		}
		if label == "" {
			label = "attachment"
		}
		if name := strings.TrimSpace(att.FileName); name != "" {
			label += " (" + name + ")"
		}
		parts = append(parts, label)
	}
	var b strings.Builder
	b.WriteString("[Attachment: ")
	b.WriteString(strings.Join(parts, ", "))
	b.WriteString("]")
	if ctx := contexts[m.ID]; ctx.VisionNote != "" {
		b.WriteString(" Image description: ")
		b.WriteString(ctx.VisionNote)
	} else if ctx.Reply != "" {
		b.WriteString(" Earlier assistant reply about this image: ")
		b.WriteString(ctx.Reply)
	}
	if text != "" {
		b.WriteString("\n")
		b.WriteString(text)
	}
	return b.String()
}

func (s *Service) aiLoadAssistantHistoryFor(ctx context.Context, accountID, chatID, excludeID string, current adapters.Message, limit, maxChars int) ([]assistant.HistoryLine, string, string) {
	if limit <= 0 {
		limit = 24
	}
	scanLimit := limit * 6
	if scanLimit < 120 {
		scanLimit = 120
	}
	if scanLimit > 400 {
		scanLimit = 400
	}
	attachmentContexts := s.aiLoadAttachmentContext(ctx, accountID, chatID)
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT message_id, data_json FROM messages WHERE account_id=? AND chat_id=? ORDER BY date_col DESC, message_id DESC LIMIT ?`,
		accountID, chatID, scanLimit)
	if err != nil {
		return nil, "", ""
	}
	defer rows.Close()
	var all []adapters.Message
	for rows.Next() {
		var mid, raw string
		if rows.Scan(&mid, &raw) != nil {
			continue
		}
		if excludeID != "" && mid == excludeID {
			continue
		}
		var m adapters.Message
		if json.Unmarshal([]byte(raw), &m) != nil {
			continue
		}
		if strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
			continue
		}
		if excludeID != "" && m.ID == excludeID {
			continue
		}
		m.Text = aiHistoryMessageText(m, attachmentContexts)
		all = append(all, m)
	}
	all = append(all, s.aiLoadSentDraftMessages(ctx, accountID, chatID, all)...)
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Date != all[j].Date {
			return all[i].Date > all[j].Date
		}
		return all[i].ID > all[j].ID
	})
	included := make([]bool, len(all))
	recent := 0
	for i := range all {
		if recent >= limit {
			break
		}
		included[i] = true
		recent++
	}
	if aiHasSender(current) {
		sameSender := 0
		for i, m := range all {
			if included[i] || !aiSameSender(m, current) {
				continue
			}
			included[i] = true
			sameSender++
			if sameSender >= 8 {
				break
			}
		}
	}
	// Keep recent support-side turns too, so a brief customer follow-up still
	// sees the question it answers in a busy shared support chat.
	supportTurns := 0
	for i, m := range all {
		if included[i] || !aiIsSupportHistoryMessage(m) {
			continue
		}
		included[i] = true
		supportTurns++
		if supportTurns >= 8 {
			break
		}
	}
	msgs := make([]adapters.Message, 0, limit+8)
	for i, m := range all {
		if included[i] {
			msgs = append(msgs, m)
		}
	}
	// Rows are newest first: take as many newest lines as fit, then restore
	// chronological order for the prompt.
	rev := make([]assistant.HistoryLine, 0, len(msgs))
	total := 0
	for _, m := range msgs {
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
		text := truncateAIText(m.Text, 2000)
		if strings.TrimSpace(text) == "" {
			continue
		}
		when := time.Unix(m.Date, 0).UTC().Format("01-02 15:04")
		entryLen := len(when) + len(who) + len(text) + 8
		if total+entryLen > maxChars && len(rev) > 0 {
			break
		}
		rev = append(rev, assistant.HistoryLine{When: when, Who: who, Text: text})
		total += entryLen
	}
	lines := make([]assistant.HistoryLine, len(rev))
	for i := range rev {
		lines[len(rev)-1-i] = rev[i]
	}
	var transcript, known strings.Builder
	for _, ln := range lines {
		entry := fmt.Sprintf("[%s] %s: %s", ln.When, ln.Who, truncateAIText(ln.Text, 800))
		if transcript.Len() > 0 {
			transcript.WriteString("\n")
		}
		transcript.WriteString(entry)
		if known.Len() > 0 {
			known.WriteString("\n")
		}
		known.WriteString(ln.Text)
	}
	return lines, transcript.String(), known.String()
}

func (s *Service) aiLoadSentDraftMessages(ctx context.Context, accountID, chatID string, existing []adapters.Message) []adapters.Message {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, draft_text, COALESCE(sent_at, decided_at) FROM ai_drafts
		 WHERE account_id=? AND chat_id=? AND status='sent' AND draft_text<>'' AND COALESCE(sent_at, decided_at) > 0
		 ORDER BY COALESCE(sent_at, decided_at) DESC LIMIT 40`, accountID, chatID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []adapters.Message
	for rows.Next() {
		var id, text string
		var ts int64
		if rows.Scan(&id, &text, &ts) != nil || strings.TrimSpace(text) == "" {
			continue
		}
		if aiDraftAlreadyInMessages(id, text, ts, existing) {
			continue
		}
		out = append(out, adapters.Message{
			ID:         "draft:" + id,
			AccountID:  accountID,
			ChatID:     chatID,
			SenderID:   "ai-assistant",
			SenderName: "Assistant",
			Text:       text,
			Date:       ts,
		})
	}
	return out
}

func aiDraftAlreadyInMessages(id, text string, ts int64, existing []adapters.Message) bool {
	want := aiNormalizeSelfText(text)
	for _, m := range existing {
		if id != "" && (m.ID == id || m.ID == "draft:"+id) {
			return true
		}
		if aiNormalizeSelfText(m.Text) != want {
			continue
		}
		d := m.Date - ts
		if d < 0 {
			d = -d
		}
		if d <= 180 {
			return true
		}
	}
	return false
}

func aiHasSender(m adapters.Message) bool {
	return strings.TrimSpace(m.SenderID) != "" || strings.TrimSpace(m.SenderName) != ""
}

func aiIsSupportHistoryMessage(m adapters.Message) bool {
	return m.IsOutgoing || strings.EqualFold(strings.TrimSpace(m.SenderName), "Assistant") || strings.TrimSpace(m.SenderID) == "ai-assistant"
}

func aiSameSender(a, b adapters.Message) bool {
	aid, bid := strings.TrimSpace(a.SenderID), strings.TrimSpace(b.SenderID)
	if aid != "" && bid != "" && aid == bid {
		return true
	}
	an, bn := strings.ToLower(strings.TrimSpace(a.SenderName)), strings.ToLower(strings.TrimSpace(b.SenderName))
	return an != "" && an == bn
}
