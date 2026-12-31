package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
)

// aiBuildAssistantPrompt assembles the stable-prefix prompt and the grounding
// context for one incoming message using the real chat history.
func (s *Service) aiBuildAssistantPrompt(ctx context.Context, cfg ai.Config, chatSet AIChatSetting, job AIJob) (assistant.BuiltPrompt, string, string) {
	history, transcript, knownHistory := s.aiLoadAssistantHistoryFor(ctx, job.AccountID, job.ChatID, job.Message.ID, job.Message, 24, 6000)
	built, known, checked := s.aiBuildAssistantPromptWith(ctx, cfg, chatSet, job, history, transcript, knownHistory, aiPromptExtra{})
	return built, known, aiCheckedTextFrom(built, checked)
}

// aiBuildAssistantPromptWith assembles the prompt with an explicit history. It
// returns the prompt, the grounding "known" text and the list of knowledge /
// docs titles that were made available to the model. extra carries additional
// investigation findings (knowledge, docs, related chat history and an agent
// note) discovered by the agent stage.
func (s *Service) aiBuildAssistantPromptWith(ctx context.Context, cfg ai.Config, chatSet AIChatSetting, job AIJob, history []assistant.HistoryLine, transcript, knownHistory string, extra aiPromptExtra) (assistant.BuiltPrompt, string, []string) {
	group, hasGroup := s.aiGroupForChat(ctx, job.AccountID, job.ChatID)
	groupID := ""
	if hasGroup {
		groupID = group.ID
	}
	scopeRaw := chatSet.KnowledgeScope
	if strings.TrimSpace(scopeRaw) == "" && hasGroup {
		scopeRaw = group.KnowledgeScope
	}
	sc := parseAIKnowledgeScope(scopeRaw)
	mems := s.aiPromptMemories(ctx, job.AccountID, job.ChatID)
	memFacts := make([]assistant.PromptFact, 0, len(mems)+4)
	for _, m := range mems {
		memFacts = append(memFacts, assistant.PromptFact{Kind: m.Kind, Content: m.Content})
	}
	for _, f := range s.aiLoadPromptMemoryFiles(ctx, job.AccountID, job.ChatID) {
		memFacts = append(memFacts, assistant.PromptFact{Kind: "memory", Title: f.Title, Content: f.Content})
	}
	// Crawled website pages become a compact site map in trusted memories so the
	// assistant always knows the site structure and can cite guide URLs even when
	// no single page matches the query.
	var sitePages []ai.SitePage
	if sc.sitesAllowed() {
		sitePages = s.aiLoadSitePagesForGroup(ctx, groupID)
		if len(sitePages) > 0 {
			if siteMap := ai.SiteMapText(sitePages, 3500); strings.TrimSpace(siteMap) != "" {
				memFacts = append(memFacts, assistant.PromptFact{Kind: "site-map", Title: "Site map", Content: siteMap})
			}
		}
	}
	if aiSentryActiveFor(chatSet.SentryEnabled, group, hasGroup) {
		memFacts = append(memFacts, s.aiSentryPromptFacts(ctx, job.Message.Text)...)
	}
	if aiFortenlogActiveFor(chatSet.FortenLogEnabled, group, hasGroup) {
		memFacts = append(memFacts, s.aiFortenlogPromptFacts(ctx, job.Message.Text)...)
	}
	query := strings.TrimSpace(job.Message.Text)
	if query == "" {
		query = transcript
	}
	related := aiMergeRelated(s.aiLoadRelatedHistory(ctx, job.AccountID, job.ChatID, job.Message.ID, query, 8, 3000), extra.Related, history)
	baseKnowledge := s.aiLoadPromptKnowledgeItems(ctx, job.AccountID, job.ChatID, query, sc)
	knowledge := append(append([]assistant.PromptFact{}, extra.ExtraKnowledge...), baseKnowledge...)
	var baseDocs []assistant.PromptFact
	var baseDocLabels []string
	// Website pages come first: they are usually the customer-facing guides and
	// include direct links and screenshots.
	if len(sitePages) > 0 {
		for _, p := range ai.SelectSitePages(sitePages, query, 2, 1800) {
			baseDocs = append(baseDocs, assistant.PromptFact{Kind: "site", Title: p.Title + " — " + p.URL, Content: ai.SitePageExcerpt(p, 1800)})
			baseDocLabels = append(baseDocLabels, p.Title+" ("+p.URL+")")
		}
	}
	if all := s.aiLoadKnowledgeForGroup(ctx, groupID); len(all) > 0 {
		filtered := make([]ai.KnowledgeDoc, 0, len(all))
		for _, d := range all {
			if sc.docsAllowed(d.Repo) {
				filtered = append(filtered, d)
			}
		}
		if len(filtered) > 0 {
			repoDocs, repoChars := 3, 3500
			if len(baseDocs) > 0 {
				// Leave room for the site pages next to repository docs.
				repoDocs, repoChars = 2, 1800
			}
			for _, d := range ai.SelectKnowledge(filtered, query, repoDocs, repoChars) {
				baseDocs = append(baseDocs, assistant.PromptFact{Kind: "docs", Title: d.Repo + "/" + d.Path, Content: d.Content})
				label := d.Repo + "/" + d.Path
				if strings.TrimSpace(d.URL) != "" {
					label += " (" + d.URL + ")"
				}
				baseDocLabels = append(baseDocLabels, label)
			}
		}
	}
	docs := append(append([]assistant.PromptFact{}, extra.ExtraDocs...), baseDocs...)
	docChecked := append(append([]string{}, extra.ExtraChecked...), baseDocLabels...)
	sender := job.Message.SenderName
	if sender == "" {
		sender = job.Message.SenderID
	}
	if sender == "" {
		sender = "Unknown"
	}
	input := assistant.PromptInput{
		GeneralInstructions: cfg.SystemPrompt,
		ResponseRules:       cfg.ResponseRules,
		ChatInstructions:    aiCombinePrompts(group.SystemPrompt, chatSet.SystemPrompt, 8000),
		ChatRules:           aiCombinePrompts(group.ResponseRules, chatSet.ResponseRules, 8000),
		ContextNotes:        aiCombinePrompts(group.ContextNotes, chatSet.ContextNotes, 12000),
		StyleProfile:        s.aiLoadStyleProfile(ctx, job.AccountID, job.ChatID),
		Memories:            memFacts,
		Knowledge:           knowledge,
		Docs:                docs,
		RelatedHistory:      related,
		AgentNote:           strings.TrimSpace(extra.AgentNote),
		History:             history,
		CurrentSender:       sender,
		CurrentWhen:         time.Unix(job.Message.Date, 0).UTC().Format("2006-01-02 15:04 UTC"),
		CurrentMessage:      job.Message.Text,
		VisionNote:          job.VisionNote,
	}
	built := assistant.BuildPrompt(input)
	known := strings.TrimSpace(knownHistory)
	if known != "" {
		known += "\n"
	}
	for _, ln := range related {
		if t := strings.TrimSpace(ln.Text); t != "" {
			known += t + "\n"
		}
	}
	known += job.Message.Text
	if note := strings.TrimSpace(job.VisionNote); note != "" {
		known += "\n" + note
	}

	// The model may legitimately quote links, versions and numbers that come from
	// operator prompts and memories (playbooks, Sentry facts, UI map). Include that
	// trusted context in the grounding text so those values are not rejected as
	// ungrounded, while untrusted chat history is already included above.
	var trusted strings.Builder
	for _, part := range []string{
		cfg.SystemPrompt, cfg.ResponseRules,
		group.SystemPrompt, group.ResponseRules, group.ContextNotes,
		chatSet.SystemPrompt, chatSet.ResponseRules, chatSet.ContextNotes,
	} {
		if v := strings.TrimSpace(part); v != "" {
			trusted.WriteString("\n")
			trusted.WriteString(v)
		}
	}
	for _, f := range memFacts {
		if v := strings.TrimSpace(f.Content); v != "" {
			trusted.WriteString("\n")
			trusted.WriteString(v)
		}
	}
	if trusted.Len() > 0 {
		known += trusted.String()
	}

	var checked []string
	// Docs come first so escalation DMs keep the found file/link even when the
	// checked list is truncated.
	checked = append(checked, docChecked...)
	for _, f := range knowledge {
		if t := strings.TrimSpace(f.Title); t != "" {
			checked = append(checked, t)
		} else if t := strings.TrimSpace(f.Kind); t != "" {
			checked = append(checked, t)
		}
	}
	return built, known, checked
}

func (s *Service) aiMentionNames(ctx context.Context, accountID string) []string {
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT COALESCE(username,''), COALESCE(first_name,''), COALESCE(last_name,'') FROM secretary_connections WHERE account_id=?`, accountID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	seen := map[string]bool{}
	var names []string
	for rows.Next() {
		var username, first, last string
		if rows.Scan(&username, &first, &last) != nil {
			continue
		}
		for _, v := range []string{username, first, last} {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			key := strings.ToLower(strings.TrimPrefix(v, "@"))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			names = append(names, v)
		}
	}
	return names
}

func (s *Service) aiSentDraftStats(ctx context.Context, accountID, chatID string, now time.Time) (time.Time, int) {
	var last int64
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(sent_at),0) FROM ai_drafts WHERE account_id=? AND chat_id=? AND status='sent' AND sent_at > 0`,
		accountID, chatID).Scan(&last)
	var count int
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM ai_drafts WHERE account_id=? AND chat_id=? AND status='sent' AND sent_at >= ?`,
		accountID, chatID, now.Add(-time.Hour).Unix()).Scan(&count)
	var lastAt time.Time
	if last > 0 {
		lastAt = time.Unix(last, 0)
	}
	return lastAt, count
}

func (s *Service) aiTriggerInput(ctx context.Context, job AIJob) assistant.TriggerInput {
	now := time.Now()
	names := s.aiMentionNames(ctx, job.AccountID)
	last, count := s.aiSentDraftStats(ctx, job.AccountID, job.ChatID, now)
	return assistant.TriggerInput{
		Text:            job.Message.Text,
		Mentioned:       assistant.Mentioned(job.Message.Text, names),
		IsReply:         strings.TrimSpace(job.Message.ReplyToID) != "",
		Now:             now,
		LastReplyAt:     last,
		RepliesLastHour: count,
	}
}

func aiWaitDelay(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *Service) aiDraftTitle(ctx context.Context, job AIJob) string {
	title := job.Message.ChatID
	if title == "" {
		title = job.ChatID
	}
	if evTitle, ok := s.aiChatTitle(ctx, job.AccountID, job.ChatID); ok && evTitle != "" {
		title = evTitle
	}
	return title
}

// aiInsertDraft writes a draft row with the full decision metadata.
func (s *Service) aiInsertDraft(ctx context.Context, d AIDraft) error {
	evidenceJSON := []byte("[]")
	if len(d.Evidence) > 0 {
		if b, err := json.Marshal(d.Evidence); err == nil {
			evidenceJSON = b
		}
	}
	autoInt, dryInt := 0, 0
	if d.Auto {
		autoInt = 1
	}
	if d.DryRun {
		dryInt = 1
	}
	verifyChecksJSON := []byte("[]")
	if len(d.VerifyChecks) > 0 {
		if b, err := json.Marshal(d.VerifyChecks); err == nil {
			verifyChecksJSON = b
		}
	}
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_drafts(id, account_id, chat_id, chat_title, connection_id, connection_kind, incoming_message_id,
			 incoming_text, incoming_sender, draft_text, model, auto, status, error, owner_message_id, created_at, updated_at, decided_at, sent_at,
			 decision, reason, confidence, evidence_json, tokens_in, tokens_out, latency_ms, dry_run,
			 verify_status, verify_reason, verify_checks_json, vision_note)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		d.ID, d.AccountID, d.ChatID, d.ChatTitle, d.ConnectionID, d.ConnectionKind, d.IncomingMessageID,
		truncateAIText(d.IncomingText, 2000), d.IncomingSender, d.DraftText, d.Model, autoInt, d.Status, d.Error,
		d.OwnerMessageID, d.CreatedAt, d.UpdatedAt, d.DecidedAt, d.SentAt,
		d.Decision, d.Reason, d.Confidence, string(evidenceJSON), d.TokensIn, d.TokensOut, d.LatencyMs, dryInt,
		d.VerifyStatus, d.VerifyReason, string(verifyChecksJSON), truncateAIText(d.VisionNote, 2000))
	return err
}

func (s *Service) aiDraftBase(job AIJob, cfg ai.Config, modelUsed string) AIDraft {
	now := time.Now().Unix()
	return AIDraft{
		ID:                "aid-" + randomTokenHex(8),
		AccountID:         job.AccountID,
		ChatID:            job.ChatID,
		ChatTitle:         s.aiDraftTitle(context.Background(), job),
		ConnectionID:      job.ConnectionID,
		ConnectionKind:    job.ConnectionKind,
		IncomingMessageID: job.Message.ID,
		IncomingText:      job.Message.Text,
		IncomingSender:    job.Message.SenderName,
		Model:             modelUsed,
		VisionNote:        truncateAIText(job.VisionNote, 2000),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
}
