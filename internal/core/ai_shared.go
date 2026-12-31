package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

// AISharedChat is one chat linked into a shared memory group.
type AISharedChat struct {
	AccountID string `json:"account_id"`
	ChatID    string `json:"chat_id"`
	GroupID   string `json:"group_id"`
	Title     string `json:"title,omitempty"`
	Source    string `json:"source,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// AISharedGroup links several chats (e.g. Telegram and VK support) so they
// share learned knowledge, memories, style profiles and memory files, plus
// unified prompts, knowledge scope, GitHub docs and Sentry access.
type AISharedGroup struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Description      string         `json:"description,omitempty"`
	Chats            []AISharedChat `json:"chats"`
	SystemPrompt     string         `json:"system_prompt"`
	ResponseRules    string         `json:"response_rules"`
	ContextNotes     string         `json:"context_notes"`
	KnowledgeScope   string         `json:"knowledge_scope"`
	SentryEnabled    bool           `json:"sentry_enabled"`
	FortenLogEnabled bool           `json:"fortenlog_enabled"`
	Tags             []string       `json:"tags"`
	AutoLink         bool           `json:"auto_link"`
	AutoCreated      bool           `json:"auto_created,omitempty"`
	CreatedAt        int64          `json:"created_at"`
	UpdatedAt        int64          `json:"updated_at"`
}

// AIMemoryFile is a manually authored (or seeded) training/memory file. Active
// files are injected into the assistant prompt as trusted notes.
type aiSharedRef struct {
	AccountID string
	ChatID    string
}

// ListAISharedGroups returns shared memory groups with their linked chats.
func (s *Service) ListAISharedGroups(ctx context.Context) []AISharedGroup {
	out := []AISharedGroup{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT `+aiSharedGroupCols+` FROM ai_shared_groups ORDER BY updated_at DESC LIMIT 200`)
	if err != nil {
		return out
	}
	defer rows.Close()
	idx := map[string]int{}
	for rows.Next() {
		g, err := scanAISharedGroup(rows)
		if err != nil {
			continue
		}
		g.Chats = []AISharedChat{}
		idx[g.ID] = len(out)
		out = append(out, g)
	}
	crows, err := s.Store.DB.QueryContext(ctx,
		`SELECT account_id, chat_id, group_id, title, source, created_at, updated_at FROM ai_shared_chats ORDER BY created_at ASC`)
	if err == nil {
		defer crows.Close()
		for crows.Next() {
			var c AISharedChat
			if crows.Scan(&c.AccountID, &c.ChatID, &c.GroupID, &c.Title, &c.Source, &c.CreatedAt, &c.UpdatedAt) != nil {
				continue
			}
			if i, ok := idx[c.GroupID]; ok {
				out[i].Chats = append(out[i].Chats, c)
			}
		}
	}
	return out
}

// LinkAISharedChat adds a chat to a shared memory group. An empty groupID
// creates a new group. Linking an already linked chat moves it to the group.
func (s *Service) LinkAISharedChat(ctx context.Context, accountID, chatID, title, groupID string) (AISharedGroup, error) {
	return s.linkAISharedChat(ctx, accountID, chatID, title, groupID, "manual")
}

func (s *Service) linkAISharedChat(ctx context.Context, accountID, chatID, title, groupID, source string) (AISharedGroup, error) {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	title, groupID = strings.TrimSpace(title), strings.TrimSpace(groupID)
	source = strings.TrimSpace(source)
	if source == "" {
		source = "manual"
	}
	if accountID == "" || chatID == "" {
		return AISharedGroup{}, fmt.Errorf("%w: account_id and chat_id are required", ErrInvalidInput)
	}
	if len(title) > 200 {
		title = title[:200]
	}
	now := time.Now().Unix()
	if groupID == "" {
		groupID = "aisg-" + randomTokenHex(6)
		name := title
		if name == "" {
			name = "Shared memory"
		}
		if _, err := s.Store.DB.ExecContext(ctx,
			`INSERT INTO ai_shared_groups(id, name, created_at, updated_at) VALUES(?,?,?,?)`,
			groupID, name, now, now); err != nil {
			return AISharedGroup{}, err
		}
	} else {
		var exists int
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT 1 FROM ai_shared_groups WHERE id=?`, groupID).Scan(&exists); err == sql.ErrNoRows {
			return AISharedGroup{}, ErrNotFound
		} else if err != nil {
			return AISharedGroup{}, err
		}
	}
	var oldGroup string
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT group_id FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&oldGroup)
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_shared_chats(account_id, chat_id, group_id, title, source, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(account_id, chat_id) DO UPDATE SET group_id=excluded.group_id, title=excluded.title, source=excluded.source, updated_at=excluded.updated_at`,
		accountID, chatID, groupID, title, source, now, now)
	if err != nil {
		return AISharedGroup{}, err
	}
	_, _ = s.Store.DB.ExecContext(ctx, `UPDATE ai_shared_groups SET updated_at=? WHERE id=?`, now, groupID)
	if oldGroup != "" && oldGroup != groupID {
		s.aiDeleteSharedGroupIfEmpty(ctx, oldGroup)
	}
	return s.aiSharedGroup(ctx, groupID)
}

func (s *Service) aiDeleteSharedGroupIfEmpty(ctx context.Context, groupID string) {
	if groupID == "" {
		return
	}
	var n int
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_shared_chats WHERE group_id=?`, groupID).Scan(&n); err != nil || n > 0 {
		return
	}
	var autoCreated int
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT auto_created FROM ai_shared_groups WHERE id=?`, groupID).Scan(&autoCreated); err == nil && autoCreated == 0 {
		// Manually created groups keep their settings even when no chats are linked.
		return
	}
	_, _ = s.Store.DB.ExecContext(ctx, `DELETE FROM ai_shared_groups WHERE id=?`, groupID)
	_, _ = s.Store.DB.ExecContext(ctx, `DELETE FROM ai_memory_files WHERE scope='group' AND group_id=?`, groupID)
}

const aiSharedGroupCols = `id, name, description, system_prompt, response_rules, context_notes, knowledge_scope, sentry_enabled, fortenlog_enabled, tags_json, auto_link, auto_created, created_at, updated_at`

func scanAISharedGroup(row interface{ Scan(...any) error }) (AISharedGroup, error) {
	var g AISharedGroup
	var sentry, fortenlog, autoLink, autoCreated int
	var tagsRaw string
	if err := row.Scan(&g.ID, &g.Name, &g.Description, &g.SystemPrompt, &g.ResponseRules, &g.ContextNotes, &g.KnowledgeScope,
		&sentry, &fortenlog, &tagsRaw, &autoLink, &autoCreated, &g.CreatedAt, &g.UpdatedAt); err != nil {
		return g, err
	}
	g.SentryEnabled = sentry == 1
	g.FortenLogEnabled = fortenlog == 1
	g.Tags = parseAITagsJSON(tagsRaw)
	g.AutoLink = autoLink == 1
	g.AutoCreated = autoCreated == 1
	return g, nil
}

func (s *Service) aiSharedGroup(ctx context.Context, groupID string) (AISharedGroup, error) {
	g, err := scanAISharedGroup(s.Store.DB.QueryRowContext(ctx,
		`SELECT `+aiSharedGroupCols+` FROM ai_shared_groups WHERE id=?`, groupID))
	if err == sql.ErrNoRows {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.Chats = []AISharedChat{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT account_id, chat_id, group_id, title, source, created_at, updated_at FROM ai_shared_chats WHERE group_id=? ORDER BY created_at ASC`, groupID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var c AISharedChat
			if rows.Scan(&c.AccountID, &c.ChatID, &c.GroupID, &c.Title, &c.Source, &c.CreatedAt, &c.UpdatedAt) == nil {
				g.Chats = append(g.Chats, c)
			}
		}
	}
	return g, nil
}

// aiGroupForChat returns the shared group the chat is linked to, if any.
func (s *Service) aiGroupForChat(ctx context.Context, accountID, chatID string) (AISharedGroup, bool) {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if accountID == "" || chatID == "" {
		return AISharedGroup{}, false
	}
	var groupID string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT group_id FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&groupID); err != nil || groupID == "" {
		return AISharedGroup{}, false
	}
	g, err := s.aiSharedGroup(ctx, groupID)
	if err != nil {
		return AISharedGroup{}, false
	}
	return g, true
}

// UnlinkAISharedChat removes a chat from its shared memory group.
func (s *Service) UnlinkAISharedChat(ctx context.Context, accountID, chatID string) error {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	var groupID string
	_ = s.Store.DB.QueryRowContext(ctx,
		`SELECT group_id FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, accountID, chatID).Scan(&groupID)
	res, err := s.Store.DB.ExecContext(ctx,
		`DELETE FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, accountID, chatID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.aiDeleteSharedGroupIfEmpty(ctx, groupID)
	return nil
}

// aiSharedContext returns the chat's shared group id (empty when not linked)
// and every peer chat that shares memory with it (including the chat itself).
func (s *Service) aiSharedContext(ctx context.Context, accountID, chatID string) (string, []aiSharedRef) {
	self := aiSharedRef{AccountID: strings.TrimSpace(accountID), ChatID: strings.TrimSpace(chatID)}
	if self.AccountID == "" || self.ChatID == "" {
		return "", []aiSharedRef{self}
	}
	var groupID string
	if err := s.Store.DB.QueryRowContext(ctx,
		`SELECT group_id FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, self.AccountID, self.ChatID).Scan(&groupID); err != nil || groupID == "" {
		return "", []aiSharedRef{self}
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT account_id, chat_id FROM ai_shared_chats WHERE group_id=?`, groupID)
	if err != nil {
		return groupID, []aiSharedRef{self}
	}
	defer rows.Close()
	seen := map[string]bool{}
	refs := []aiSharedRef{}
	for rows.Next() {
		var r aiSharedRef
		if rows.Scan(&r.AccountID, &r.ChatID) != nil {
			continue
		}
		key := r.AccountID + "|" + r.ChatID
		if seen[key] {
			continue
		}
		seen[key] = true
		refs = append(refs, r)
	}
	if !seen[self.AccountID+"|"+self.ChatID] {
		refs = append(refs, self)
	}
	return groupID, refs
}

func aiSentryActiveFor(chatSentry bool, group AISharedGroup, linked bool) bool {
	if !chatSentry {
		return false
	}
	if linked {
		return group.SentryEnabled
	}
	return true
}

func (s *Service) aiSentryEnabledForChat(ctx context.Context, accountID, chatID string, chatSentry bool) bool {
	if !chatSentry {
		return false
	}
	if group, ok := s.aiGroupForChat(ctx, accountID, chatID); ok {
		return group.SentryEnabled
	}
	return true
}

func aiFortenlogActiveFor(chatFortenlog bool, group AISharedGroup, linked bool) bool {
	if !chatFortenlog {
		return false
	}
	if linked {
		return group.FortenLogEnabled
	}
	return true
}

func (s *Service) aiFortenlogEnabledForChat(ctx context.Context, accountID, chatID string, chatFortenlog bool) bool {
	if !chatFortenlog {
		return false
	}
	if group, ok := s.aiGroupForChat(ctx, accountID, chatID); ok {
		return group.FortenLogEnabled
	}
	return true
}

// aiSharedPeerLabel returns a deterministic sort key for peer chats.
func aiSharedPeerLabel(r aiSharedRef) string {
	return r.AccountID + "|" + r.ChatID
}

const (
	aiMaxTags      = 20
	aiMaxTagLength = 40
)

// normalizeAITags lower-cases, canonicalizes and deduplicates user tags. Tags
// may be passed comma-separated in a single element. Empty or punctuation-only
// entries are dropped.
func normalizeAITags(items []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range items {
		for _, part := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ';' }) {
			part = strings.ToLower(strings.TrimSpace(part))
			part = strings.TrimLeft(part, "#")
			if part == "" {
				continue
			}
			var b strings.Builder
			lastDash := false
			for _, r := range part {
				switch {
				case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.':
					b.WriteRune(r)
					lastDash = false
				case r == '-' || unicode.IsSpace(r):
					if !lastDash && b.Len() > 0 {
						b.WriteRune('-')
						lastDash = true
					}
				}
			}
			tag := strings.Trim(b.String(), "-")
			if runeLen(tag) > aiMaxTagLength {
				tag = string([]rune(tag)[:aiMaxTagLength])
				tag = strings.Trim(tag, "-")
			}
			if tag == "" || seen[tag] {
				continue
			}
			seen[tag] = true
			out = append(out, tag)
			if len(out) >= aiMaxTags {
				return out
			}
		}
	}
	return out
}

func runeLen(s string) int { return len([]rune(s)) }

func parseAITagsJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return []string{}
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	return normalizeAITags(items)
}

func encodeAITagsJSON(tags []string) string {
	if tags == nil {
		tags = []string{}
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func aiTagsIntersect(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	set := make(map[string]bool, len(b))
	for _, t := range b {
		set[t] = true
	}
	var out []string
	for _, t := range a {
		if set[t] {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}

// CreateAISharedGroup creates an empty shared group (contacts can be linked
// afterwards or auto-linked by matching tags).
func (s *Service) CreateAISharedGroup(ctx context.Context, in AISharedGroup) (AISharedGroup, error) {
	name := truncateAIText(strings.TrimSpace(in.Name), 200)
	if name == "" {
		name = "Shared memory"
	}
	if err := validateAISharedGroupFields(&in); err != nil {
		return AISharedGroup{}, err
	}
	now := time.Now().Unix()
	id := "aisg-" + randomTokenHex(6)
	sentry, fortenlog, autoLink := 0, 0, 0
	if in.SentryEnabled {
		sentry = 1
	}
	if in.FortenLogEnabled {
		fortenlog = 1
	}
	if in.AutoLink {
		autoLink = 1
	}
	if _, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_shared_groups(id, name, description, system_prompt, response_rules, context_notes, knowledge_scope, sentry_enabled, fortenlog_enabled, tags_json, auto_link, auto_created, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,0,?,?)`,
		id, name, in.Description, in.SystemPrompt, in.ResponseRules, in.ContextNotes, in.KnowledgeScope,
		sentry, fortenlog, encodeAITagsJSON(in.Tags), autoLink, now, now); err != nil {
		return AISharedGroup{}, err
	}
	s.aiAutoLinkByTags(ctx)
	return s.aiSharedGroup(ctx, id)
}

// UpdateAISharedGroup saves the unified group prompt/scope/Sentry/tag settings.
func (s *Service) UpdateAISharedGroup(ctx context.Context, id string, in AISharedGroup) (AISharedGroup, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AISharedGroup{}, fmt.Errorf("%w: id is required", ErrInvalidInput)
	}
	cur, err := s.aiSharedGroup(ctx, id)
	if err != nil {
		return AISharedGroup{}, err
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = cur.Name
	}
	in.Name = truncateAIText(strings.TrimSpace(in.Name), 200)
	in.Description = truncateAIText(strings.TrimSpace(in.Description), 1000)
	if err := validateAISharedGroupFields(&in); err != nil {
		return AISharedGroup{}, err
	}
	sentry, fortenlog, autoLink := 0, 0, 0
	if in.SentryEnabled {
		sentry = 1
	}
	if in.FortenLogEnabled {
		fortenlog = 1
	}
	if in.AutoLink {
		autoLink = 1
	}
	_, err = s.Store.DB.ExecContext(ctx,
		`UPDATE ai_shared_groups SET name=?, description=?, system_prompt=?, response_rules=?, context_notes=?, knowledge_scope=?, sentry_enabled=?, fortenlog_enabled=?, tags_json=?, auto_link=?, updated_at=? WHERE id=?`,
		in.Name, in.Description, in.SystemPrompt, in.ResponseRules, in.ContextNotes, in.KnowledgeScope,
		sentry, fortenlog, encodeAITagsJSON(in.Tags), autoLink, time.Now().Unix(), id)
	if err != nil {
		return AISharedGroup{}, err
	}
	s.aiAutoLinkByTags(ctx)
	return s.aiSharedGroup(ctx, id)
}

func validateAISharedGroupFields(in *AISharedGroup) error {
	in.SystemPrompt = strings.TrimSpace(in.SystemPrompt)
	in.ResponseRules = strings.TrimSpace(in.ResponseRules)
	in.ContextNotes = strings.TrimSpace(in.ContextNotes)
	in.KnowledgeScope = strings.ToLower(strings.TrimSpace(in.KnowledgeScope))
	in.Tags = normalizeAITags(in.Tags)
	in.Description = strings.TrimSpace(in.Description)
	if len(in.SystemPrompt) > 8000 || len(in.ResponseRules) > 8000 || len(in.ContextNotes) > 12000 {
		return fmt.Errorf("%w: group prompts are too long", ErrInvalidInput)
	}
	if len(in.KnowledgeScope) > 1000 {
		return fmt.Errorf("%w: knowledge_scope is too long", ErrInvalidInput)
	}
	if len(in.Description) > 1000 {
		return fmt.Errorf("%w: description is too long", ErrInvalidInput)
	}
	return nil
}

// AutoLinkAISharedChatsByTags re-evaluates tag-driven automatic links.
func (s *Service) AutoLinkAISharedChatsByTags(ctx context.Context) []AISharedGroup {
	s.aiAutoLinkByTags(ctx)
	return s.ListAISharedGroups(ctx)
}

// aiAutoLinkByTags links chats to groups when their normalized tags match and
// the group has auto_link enabled. If two or more chats share a tag that has no
// group yet, a group for that tag is created automatically. Manual links are
// never changed; stale tag-sourced links are removed.
type aiTagGroupRef struct {
	id          string
	tags        []string
	autoLink    bool
	autoCreated bool
}

func (s *Service) aiAutoLinkByTags(ctx context.Context) {
	type tagChat struct {
		accountID, chatID string
		tags              []string
	}
	chats := []tagChat{}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT account_id, chat_id, tags_json FROM ai_chat_settings WHERE tags_json IS NOT NULL AND tags_json <> '' AND tags_json <> '[]'`)
	if err == nil {
		for rows.Next() {
			var c tagChat
			var raw string
			if rows.Scan(&c.accountID, &c.chatID, &raw) != nil {
				continue
			}
			c.tags = parseAITagsJSON(raw)
			if len(c.tags) > 0 {
				chats = append(chats, c)
			}
		}
		_ = rows.Close()
	}
	groups := []aiTagGroupRef{}
	grows, err := s.Store.DB.QueryContext(ctx,
		`SELECT id, tags_json, auto_link, auto_created FROM ai_shared_groups ORDER BY id ASC`)
	if err == nil {
		for grows.Next() {
			var g aiTagGroupRef
			var tagsRaw string
			var autoLink, autoCreated int
			if grows.Scan(&g.id, &tagsRaw, &autoLink, &autoCreated) != nil {
				continue
			}
			g.tags = parseAITagsJSON(tagsRaw)
			g.autoLink = autoLink == 1
			g.autoCreated = autoCreated == 1
			groups = append(groups, g)
		}
		_ = grows.Close()
	}
	// Create a tag group when at least two chats share a tag and no group owns it.
	now := time.Now().Unix()
	tagCount := map[string]int{}
	for _, c := range chats {
		for _, t := range c.tags {
			tagCount[t]++
		}
	}
	tagsSorted := make([]string, 0, len(tagCount))
	for t := range tagCount {
		tagsSorted = append(tagsSorted, t)
	}
	sort.Strings(tagsSorted)
	for _, tag := range tagsSorted {
		if tagCount[tag] < 2 {
			continue
		}
		owned := false
		for _, g := range groups {
			if aiTagsIntersect([]string{tag}, g.tags) != nil {
				owned = true
				break
			}
		}
		if owned {
			continue
		}
		id := "aisg-" + randomTokenHex(6)
		if _, err := s.Store.DB.ExecContext(ctx,
			`INSERT INTO ai_shared_groups(id, name, sentry_enabled, fortenlog_enabled, tags_json, auto_link, auto_created, created_at, updated_at)
			 VALUES(?,?,1,1,?,1,1,?,?)`,
			id, truncateAIText("#"+tag, 200), encodeAITagsJSON([]string{tag}), now, now); err != nil {
			continue
		}
		groups = append(groups, aiTagGroupRef{id: id, tags: []string{tag}, autoLink: true, autoCreated: true})
	}

	type existingLink struct{ groupID, source string }
	links := map[string]existingLink{}
	lrows, err := s.Store.DB.QueryContext(ctx, `SELECT account_id, chat_id, group_id, source FROM ai_shared_chats`)
	if err == nil {
		for lrows.Next() {
			var a, c, g, src string
			if lrows.Scan(&a, &c, &g, &src) == nil {
				links[a+"|"+c] = existingLink{groupID: g, source: src}
			}
		}
		_ = lrows.Close()
	}
	titles := map[string]string{}
	if trows, err := s.Store.DB.QueryContext(ctx, `SELECT account_id, chat_id, data_json FROM chats`); err == nil {
		for trows.Next() {
			var a, c, raw string
			if trows.Scan(&a, &c, &raw) != nil {
				continue
			}
			var meta struct {
				Title string `json:"title"`
			}
			if json.Unmarshal([]byte(raw), &meta) == nil {
				titles[a+"|"+c] = meta.Title
			}
		}
		_ = trows.Close()
	}
	chatTags := map[string][]string{}
	for _, c := range chats {
		chatTags[c.accountID+"|"+c.chatID] = c.tags
	}
	// Evaluate every linked chat as well, so stale tag links are cleared.
	for key := range links {
		if _, ok := chatTags[key]; !ok {
			chatTags[key] = nil
		}
	}
	for key, tags := range chatTags {
		parts := strings.SplitN(key, "|", 2)
		if len(parts) != 2 {
			continue
		}
		a, c := parts[0], parts[1]
		link, linked := links[key]
		if linked && !strings.HasPrefix(link.source, "tag:") {
			continue
		}
		bestID, bestTag, bestScore := "", "", 0
		for _, g := range groups {
			if !g.autoLink {
				continue
			}
			matched := aiTagsIntersect(tags, g.tags)
			if len(matched) == 0 {
				continue
			}
			if len(matched) > bestScore || (len(matched) == bestScore && (bestID == "" || g.id < bestID)) {
				bestID, bestTag, bestScore = g.id, matched[0], len(matched)
			}
		}
		if bestID != "" {
			if linked && link.groupID == bestID && link.source == "tag:"+bestTag {
				continue
			}
			_, _ = s.linkAISharedChatWithTitle(ctx, a, c, titles[key], bestID, "tag:"+bestTag)
			continue
		}
		if linked {
			_, _ = s.Store.DB.ExecContext(ctx, `DELETE FROM ai_shared_chats WHERE account_id=? AND chat_id=?`, a, c)
			s.aiDeleteSharedGroupIfEmpty(ctx, link.groupID)
		}
	}
}

func (s *Service) linkAISharedChatWithTitle(ctx context.Context, accountID, chatID, title, groupID, source string) (AISharedGroup, error) {
	return s.linkAISharedChat(ctx, accountID, chatID, title, groupID, source)
}

// aiCombinePrompts joins the shared group instruction text with the chat's own
// text within the given per-field limit.
func aiCombinePrompts(group, chat string, limit int) string {
	g := strings.TrimSpace(group)
	c := strings.TrimSpace(chat)
	out := ""
	switch {
	case g == "" && c == "":
		return ""
	case g == "":
		out = c
	case c == "":
		out = g
	default:
		out = g + "\n\n" + c
	}
	if limit > 0 {
		out = truncateAIText(out, limit)
	}
	return out
}

func sortSharedRefs(refs []aiSharedRef) {
	sort.SliceStable(refs, func(i, j int) bool {
		return aiSharedPeerLabel(refs[i]) < aiSharedPeerLabel(refs[j])
	})
}
