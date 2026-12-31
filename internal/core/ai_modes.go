package core

import (
	"strings"

	"private-gateway/internal/assistant"
)

// aiValidMode reports whether mode is one of the canonical chat modes.
func aiValidMode(mode string) bool {
	switch mode {
	case aiModeLearn, aiApprovalModeWait, aiApprovalModeAuto:
		return true
	}
	return false
}

// aiEffectiveMode resolves the runtime mode for a chat setting. Empty values
// follow the legacy approval_mode field. Unknown stored values fall back to
// learn so the assistant never auto-sends on unrecognized configuration.
func aiEffectiveMode(st AIChatSetting) string {
	mode := strings.ToLower(strings.TrimSpace(st.Mode))
	if mode == "" {
		switch strings.ToLower(strings.TrimSpace(st.ApprovalMode)) {
		case aiModeLearn:
			return aiModeLearn
		case aiApprovalModeAuto:
			return aiApprovalModeAuto
		default:
			return aiApprovalModeWait
		}
	}
	if aiValidMode(mode) {
		return mode
	}
	return aiModeLearn
}

// aiChatInfoMode resolves the displayed mode for a chat info row.
func aiChatInfoMode(c AIChatInfo) string {
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(c.ApprovalMode))
	}
	if aiValidMode(mode) {
		return mode
	}
	return aiApprovalModeWait
}

// aiKnowledgeScope is the parsed knowledge_scope of a chat setting. The zero
// value with none=false, chat=false, global=false, github=false loads nothing.
type aiKnowledgeScope struct {
	chat   bool
	global bool
	github bool
	site   bool
	repos  map[string]bool
	none   bool
}

// parseAIKnowledgeScope parses a comma-separated knowledge_scope. Empty input
// defaults to chat+global+github+site. A non-empty value with no recognized
// tokens (or with the explicit "none" token) loads no knowledge at all.
func parseAIKnowledgeScope(raw string) aiKnowledgeScope {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return aiKnowledgeScope{chat: true, global: true, github: true, site: true}
	}
	var sc aiKnowledgeScope
	recognized := false
	for _, token := range strings.Split(raw, ",") {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		switch {
		case token == "chat":
			sc.chat = true
			recognized = true
		case token == "global":
			sc.global = true
			recognized = true
		case token == "github":
			sc.github = true
			recognized = true
		case token == "site" || token == "sites":
			sc.site = true
			recognized = true
		case token == "none":
			sc.none = true
			recognized = true
		case strings.HasPrefix(token, "repo:"):
			name := strings.TrimSpace(strings.TrimPrefix(token, "repo:"))
			if name == "" {
				continue
			}
			if sc.repos == nil {
				sc.repos = map[string]bool{}
			}
			sc.repos[name] = true
			recognized = true
		}
	}
	if !recognized {
		return aiKnowledgeScope{none: true}
	}
	if sc.none {
		return aiKnowledgeScope{none: true}
	}
	return sc
}

// aiDocsAllowed reports whether a repository's documentation may be retrieved
// under the given scope.
func (sc aiKnowledgeScope) docsAllowed(repo string) bool {
	if sc.none {
		return false
	}
	if sc.github {
		return true
	}
	return repo != "" && sc.repos[repo]
}

// sitesAllowed reports whether crawled website pages may be used. The GitHub
// token historically enabled all external knowledge, so existing scopes such as
// "chat,global,github" keep website access without an explicit "site" token.
func (sc aiKnowledgeScope) sitesAllowed() bool {
	if sc.none {
		return false
	}
	return sc.site || sc.github
}

// parseTriggersRaw parses stored triggers_json, reporting whether the stored
// payload was invalid so callers can fail closed instead of enabling defaults.
func parseTriggersRaw(raw string) (assistant.Triggers, bool) {
	t, err := assistant.ParseTriggers(raw)
	if err != nil {
		return assistant.Triggers{}, true
	}
	return t, false
}
