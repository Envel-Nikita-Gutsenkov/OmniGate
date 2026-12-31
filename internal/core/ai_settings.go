package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"private-gateway/internal/adapters"
	"private-gateway/internal/ai"
	"private-gateway/internal/assistant"
	"strings"
	"time"
)

// AIModuleConfig loads and validates the AI module settings stored by the
// module manager. The API key is decrypted in memory only and never exposed.
func (s *Service) AIModuleConfig(ctx context.Context) (ai.Config, error) {
	raw, err := s.GetSetting(aiConfigKey)
	if err != nil {
		return ai.DefaultConfig(), err
	}
	cfgMap := map[string]any{}
	if raw != "" {
		if plain, derr := s.Store.Decrypt(raw); derr == nil && plain != "" {
			_ = json.Unmarshal([]byte(plain), &cfgMap)
		}
	}
	return ai.ParseConfig(cfgMap)
}

// AIModuleState reports master switch, runtime enable flag and effective config.
func (s *Service) AIModuleState(ctx context.Context) (ai.Config, bool, bool, error) {
	cfg, err := s.AIModuleConfig(ctx)
	if err != nil {
		return cfg, s.Cfg.Modules.AI.Enabled, false, err
	}
	flag, _ := s.GetSetting(aiEnabledKey)
	enabled := flag == "1"
	return cfg, s.Cfg.Modules.AI.Enabled, enabled, nil
}

// AIActive reports whether the module is allowed to generate replies right now.
func (s *Service) AIActive(ctx context.Context) bool {
	cfg, master, enabled, err := s.AIModuleState(ctx)
	return err == nil && master && enabled && cfg.APIKey != "" && cfg.Model != ""
}

func (s *Service) aiDefaultChatSetting(accountID, chatID string) AIChatSetting {
	return AIChatSetting{
		AccountID: accountID, ChatID: chatID, Enabled: true,
		Mode: aiApprovalModeWait, ApprovalMode: aiApprovalModeWait,
		Tags: []string{}, SentryEnabled: true, FortenLogEnabled: true,
	}
}

// aiDefaultChatSettingFor applies the account-aware default: VK community
// replies are sent without an approval step, every other adapter keeps the
// conservative approval-mode default.
func (s *Service) aiDefaultChatSettingFor(ctx context.Context, accountID, chatID string) AIChatSetting {
	st := s.aiDefaultChatSetting(accountID, chatID)
	if acc, err := s.GetAccount(ctx, accountID); err == nil && acc.Messenger == "vk" {
		st.Mode = aiApprovalModeAuto
		st.ApprovalMode = aiApprovalModeAuto
	}
	return st
}

func scanAIChatSetting(row interface{ Scan(...any) error }) (AIChatSetting, error) {
	var st AIChatSetting
	var enabled, alwaysStore, sentryEnabled, fortenlogEnabled int
	var triggersRaw, tagsRaw string
	err := row.Scan(&st.AccountID, &st.ChatID, &enabled, &st.ApprovalMode, &st.SystemPrompt,
		&st.ResponseRules, &st.ContextNotes, &st.ModelOverride, &st.UpdatedAt,
		&st.Mode, &triggersRaw, &st.KnowledgeScope, &alwaysStore, &tagsRaw, &sentryEnabled, &fortenlogEnabled)
	if err != nil {
		return st, err
	}
	st.Enabled = enabled == 1
	st.AlwaysStore = alwaysStore == 1
	st.Tags = parseAITagsJSON(tagsRaw)
	st.SentryEnabled = sentryEnabled == 1
	st.FortenLogEnabled = fortenlogEnabled == 1
	st.HasSetting = true
	st.Mode = strings.ToLower(strings.TrimSpace(st.Mode))
	if st.Mode == "" {
		st.Mode = strings.ToLower(strings.TrimSpace(st.ApprovalMode))
	}
	st.Triggers, st.triggersInvalid = parseTriggersRaw(triggersRaw)
	return st, nil
}

// GetAIChatSetting returns the per-chat AI settings, applying defaults.
func (s *Service) GetAIChatSetting(ctx context.Context, accountID, chatID string) (AIChatSetting, error) {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if accountID == "" || chatID == "" {
		return AIChatSetting{}, fmt.Errorf("%w: account_id and chat_id are required", ErrInvalidInput)
	}
	st, err := scanAIChatSetting(s.Store.DB.QueryRowContext(ctx,
		`SELECT account_id, chat_id, enabled, approval_mode, system_prompt, response_rules, context_notes, model_override, updated_at, mode, triggers_json, knowledge_scope, always_store, tags_json, sentry_enabled, fortenlog_enabled
		 FROM ai_chat_settings WHERE account_id=? AND chat_id=?`, accountID, chatID))
	if err == sql.ErrNoRows {
		return s.aiDefaultChatSettingFor(ctx, accountID, chatID), nil
	}
	if err != nil {
		return AIChatSetting{}, err
	}
	return st, nil
}

// SaveAIChatSetting validates and upserts per-chat AI settings.
func (s *Service) SaveAIChatSetting(ctx context.Context, in AIChatSetting) (AIChatSetting, error) {
	in.AccountID = strings.TrimSpace(in.AccountID)
	in.ChatID = strings.TrimSpace(in.ChatID)
	if in.AccountID == "" || in.ChatID == "" {
		return AIChatSetting{}, fmt.Errorf("%w: account_id and chat_id are required", ErrInvalidInput)
	}
	if _, err := s.GetAccount(ctx, in.AccountID); err != nil {
		return AIChatSetting{}, err
	}
	in.Mode = strings.ToLower(strings.TrimSpace(in.Mode))
	in.ApprovalMode = strings.ToLower(strings.TrimSpace(in.ApprovalMode))
	if in.Mode != "" {
		if !aiValidMode(in.Mode) {
			return AIChatSetting{}, fmt.Errorf("%w: mode must be learn, approval or auto", ErrInvalidInput)
		}
		in.ApprovalMode = in.Mode
	} else {
		if in.ApprovalMode == "" {
			in.ApprovalMode = aiApprovalModeWait
		}
		if !aiValidMode(in.ApprovalMode) {
			return AIChatSetting{}, fmt.Errorf("%w: approval_mode must be approval or auto", ErrInvalidInput)
		}
		in.Mode = in.ApprovalMode
	}
	if err := in.Triggers.NormalizeAndValidate(); err != nil {
		return AIChatSetting{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	triggersJSON := in.Triggers.Encode()
	if len(triggersJSON) > assistant.MaxTriggersJSONBytes {
		return AIChatSetting{}, fmt.Errorf("%w: triggers are too large", ErrInvalidInput)
	}
	in.KnowledgeScope = strings.ToLower(strings.TrimSpace(in.KnowledgeScope))
	if len(in.KnowledgeScope) > 1000 {
		return AIChatSetting{}, fmt.Errorf("%w: knowledge_scope is too long", ErrInvalidInput)
	}
	in.SystemPrompt = strings.TrimSpace(in.SystemPrompt)
	in.ResponseRules = strings.TrimSpace(in.ResponseRules)
	in.ContextNotes = strings.TrimSpace(in.ContextNotes)
	in.ModelOverride = strings.TrimSpace(in.ModelOverride)
	if len(in.SystemPrompt) > 8000 || len(in.ResponseRules) > 8000 || len(in.ContextNotes) > 12000 {
		return AIChatSetting{}, fmt.Errorf("%w: per-chat prompts are too long", ErrInvalidInput)
	}
	if len(in.ModelOverride) > 200 {
		return AIChatSetting{}, fmt.Errorf("%w: model_override is too long", ErrInvalidInput)
	}
	in.Tags = normalizeAITags(in.Tags)
	tagsJSON := encodeAITagsJSON(in.Tags)
	now := time.Now().Unix()
	enabled := 0
	if in.Enabled {
		enabled = 1
	}
	alwaysStore := 0
	if in.AlwaysStore {
		alwaysStore = 1
	}
	sentryEnabled := 0
	if in.SentryEnabled {
		sentryEnabled = 1
	}
	fortenlogEnabled := 0
	if in.FortenLogEnabled {
		fortenlogEnabled = 1
	}
	_, err := s.Store.DB.ExecContext(ctx,
		`INSERT INTO ai_chat_settings(account_id, chat_id, enabled, approval_mode, system_prompt, response_rules, context_notes, model_override, updated_at, mode, triggers_json, knowledge_scope, always_store, tags_json, sentry_enabled, fortenlog_enabled)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(account_id, chat_id) DO UPDATE SET enabled=excluded.enabled, approval_mode=excluded.approval_mode,
		 system_prompt=excluded.system_prompt, response_rules=excluded.response_rules, context_notes=excluded.context_notes,
		 model_override=excluded.model_override, updated_at=excluded.updated_at, mode=excluded.mode,
		 triggers_json=excluded.triggers_json, knowledge_scope=excluded.knowledge_scope, always_store=excluded.always_store,
		 tags_json=excluded.tags_json, sentry_enabled=excluded.sentry_enabled, fortenlog_enabled=excluded.fortenlog_enabled`,
		in.AccountID, in.ChatID, enabled, in.ApprovalMode, in.SystemPrompt, in.ResponseRules, in.ContextNotes, in.ModelOverride, now,
		in.Mode, triggersJSON, in.KnowledgeScope, alwaysStore, tagsJSON, sentryEnabled, fortenlogEnabled)
	if err != nil {
		return AIChatSetting{}, err
	}
	s.aiAutoLinkByTags(ctx)
	in.UpdatedAt = now
	in.HasSetting = true
	in.triggersInvalid = false
	return in, nil
}

// ListAIChats returns cached chats joined with their AI settings plus settings
// rows that reference chats which are not currently in the cache.
func (s *Service) ListAIChats(ctx context.Context, accountID string) []AIChatInfo {
	out := []AIChatInfo{}
	seen := map[string]bool{}
	accounts := map[string]string{}
	messengers := map[string]string{}
	if accs, err := s.ListAccounts(ctx); err == nil {
		for _, a := range accs {
			accounts[a.ID] = a.Name
			messengers[a.ID] = a.Messenger
		}
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT c.account_id, c.chat_id, c.data_json, COALESCE(st.enabled,1), COALESCE(st.approval_mode,'approval'), COALESCE(st.updated_at,0), CASE WHEN st.chat_id IS NULL THEN 0 ELSE 1 END, COALESCE(st.mode, st.approval_mode, 'approval'), COALESCE(st.triggers_json,'{}'), COALESCE(st.knowledge_scope,''), COALESCE(st.always_store,0), COALESCE(st.tags_json,'[]'), COALESCE(st.sentry_enabled,1), COALESCE(st.fortenlog_enabled,1)
		 FROM chats c LEFT JOIN ai_chat_settings st ON c.account_id=st.account_id AND c.chat_id=st.chat_id
		 ORDER BY c.updated_at DESC LIMIT 400`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var info AIChatInfo
			var raw, triggersRaw, tagsRaw string
			var enabled, hasSetting, alwaysStore, sentryEnabled, fortenlogEnabled int
			if err := rows.Scan(&info.AccountID, &info.ChatID, &raw, &enabled, &info.ApprovalMode, &info.UpdatedAt, &hasSetting, &info.Mode, &triggersRaw, &info.KnowledgeScope, &alwaysStore, &tagsRaw, &sentryEnabled, &fortenlogEnabled); err != nil {
				continue
			}
			if accountID != "" && info.AccountID != accountID {
				continue
			}
			var chat adapters.Chat
			if json.Unmarshal([]byte(raw), &chat) == nil {
				info.Title, info.Type, info.ConnectionID = chat.Title, chat.Type, chat.BusinessConnectionID
			}
			info.Enabled = enabled == 1
			info.HasSetting = hasSetting == 1
			info.AlwaysStore = alwaysStore == 1
			info.Tags = parseAITagsJSON(tagsRaw)
			info.SentryEnabled = sentryEnabled == 1
			info.FortenLogEnabled = fortenlogEnabled == 1
			if hasSetting == 0 && messengers[info.AccountID] == "vk" {
				info.Mode, info.ApprovalMode = aiApprovalModeAuto, aiApprovalModeAuto
			}
			info.Mode = strings.ToLower(strings.TrimSpace(info.Mode))
			if info.Mode == "" {
				info.Mode = strings.ToLower(strings.TrimSpace(info.ApprovalMode))
			}
			info.Triggers, info.triggersInvalid = parseTriggersRaw(triggersRaw)
			info.AccountName = accounts[info.AccountID]
			key := info.AccountID + "|" + info.ChatID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, info)
		}
	}
	srows, err := s.Store.DB.QueryContext(ctx,
		`SELECT account_id, chat_id, enabled, approval_mode, updated_at, mode, triggers_json, knowledge_scope, always_store, tags_json, sentry_enabled, fortenlog_enabled FROM ai_chat_settings ORDER BY updated_at DESC LIMIT 200`)
	if err == nil {
		defer srows.Close()
		for srows.Next() {
			var info AIChatInfo
			var triggersRaw, tagsRaw string
			var enabled, alwaysStore, sentryEnabled, fortenlogEnabled int
			if err := srows.Scan(&info.AccountID, &info.ChatID, &enabled, &info.ApprovalMode, &info.UpdatedAt, &info.Mode, &triggersRaw, &info.KnowledgeScope, &alwaysStore, &tagsRaw, &sentryEnabled, &fortenlogEnabled); err != nil {
				continue
			}
			if accountID != "" && info.AccountID != accountID {
				continue
			}
			key := info.AccountID + "|" + info.ChatID
			if seen[key] {
				continue
			}
			seen[key] = true
			info.Enabled = enabled == 1
			info.AlwaysStore = alwaysStore == 1
			info.Tags = parseAITagsJSON(tagsRaw)
			info.SentryEnabled = sentryEnabled == 1
			info.FortenLogEnabled = fortenlogEnabled == 1
			info.HasSetting = true
			info.Mode = strings.ToLower(strings.TrimSpace(info.Mode))
			if info.Mode == "" {
				info.Mode = strings.ToLower(strings.TrimSpace(info.ApprovalMode))
			}
			info.Triggers, info.triggersInvalid = parseTriggersRaw(triggersRaw)
			info.AccountName = accounts[info.AccountID]
			out = append(out, info)
		}
	}
	return out
}
