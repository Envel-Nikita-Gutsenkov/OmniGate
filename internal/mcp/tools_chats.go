package mcp

import (
	"context"
	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
)

func registerChatTools() {
	chatFilterProps := func(extra map[string]any) map[string]any {
		m := map[string]any{
			"kind":             propEnum("Filter by chat kind", "any", "private", "group", "channel", "saved", "secret"),
			"unread_only":      prop("boolean", "Only chats with unread messages"),
			"pinned_only":      prop("boolean", "Only pinned chats"),
			"exclude_archived": prop("boolean", "Skip archived chats"),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tools["list_chats"] = toolDef{
		Name:        "list_chats",
		Description: "List cached chats for an account. Supports kind (private/group/channel), unread, pinned and archived filters. Upstream listing occurs only when refresh=true and policy permits.",
		Required:    []string{"account_id"},
		Props: chatFilterProps(map[string]any{
			"account_id": prop("string", "Account ID"),
			"query":      prop("string", "Optional chat title/username filter"),
			"limit":      prop("integer", "Maximum chats (1-100)"),
			"offset":     prop("integer", "Offset for pagination"),
			"refresh":    prop("boolean", "Request an explicit bounded refresh"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			limit, err := argInt(args, "limit", s.cfg.Synchronization.InitialChatLimit, 1, 100)
			if err != nil {
				return nil, err
			}
			offset, err := argInt(args, "offset", 0, 0, 100000)
			if err != nil {
				return nil, err
			}
			refresh, err := argBool(args, "refresh")
			if err != nil {
				return nil, err
			}
			f, err := chatFilterFromArgs(args)
			if err != nil {
				return nil, err
			}
			page, err := s.svc.ListChatsFiltered(ctx, id, accountID, limit, offset, refresh, f)
			if err != nil {
				return nil, err
			}
			return chatsResult(page), nil
		},
	}
	tools["get_chat"] = toolDef{
		Name:        "get_chat",
		Description: "Get metadata for one cached chat.",
		Required:    []string{"account_id", "chat_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
			"refresh":    prop("boolean", "Request an explicit refresh"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			chatID, err := argReqStr(args, "chat_id")
			if err != nil {
				return nil, err
			}
			refresh, err := argBool(args, "refresh")
			if err != nil {
				return nil, err
			}
			chat, freshness, err := s.svc.GetChat(ctx, id, accountID, chatID, refresh)
			if err != nil {
				return nil, err
			}
			out := chatMap(chat)
			out["freshness"] = freshness
			return out, nil
		},
	}
	tools["search_chats"] = toolDef{
		Name:        "search_chats",
		Description: "Search cached chat titles and usernames, optionally filtered by kind, unread or pinned state.",
		Required:    []string{"account_id", "query"},
		Props: chatFilterProps(map[string]any{
			"account_id": prop("string", "Account ID"),
			"query":      prop("string", "Search text"),
			"limit":      prop("integer", "Maximum results (1-50)"),
			"refresh":    prop("boolean", "Allow a bounded refresh if cache is empty"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			query, err := argReqStr(args, "query")
			if err != nil {
				return nil, err
			}
			limit, err := argInt(args, "limit", 20, 1, 50)
			if err != nil {
				return nil, err
			}
			refresh, err := argBool(args, "refresh")
			if err != nil {
				return nil, err
			}
			f, err := chatFilterFromArgs(args)
			if err != nil {
				return nil, err
			}
			page, err := s.svc.SearchChatsFiltered(ctx, id, accountID, query, limit, refresh, f)
			if err != nil {
				return nil, err
			}
			return chatsResult(page), nil
		},
	}
	tools["get_chat_members"] = toolDef{
		Name:        "get_chat_members",
		Description: "List members of a chat when the messenger supports it.",
		Required:    []string{"account_id", "chat_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
			"limit":      prop("integer", "Maximum members (1-200)"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			chatID, err := argReqStr(args, "chat_id")
			if err != nil {
				return nil, err
			}
			limit, err := argInt(args, "limit", 50, 1, 200)
			if err != nil {
				return nil, err
			}
			members, err := s.svc.GetMembers(ctx, id, accountID, chatID, limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"members": members}, nil
		},
	}
	tools["get_contacts"] = toolDef{
		Name:        "get_contacts",
		Description: "List cached contacts for an account when policy permits contacts.list.",
		Required:    []string{"account_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"limit":      prop("integer", "Maximum contacts (1-500)"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			limit, err := argInt(args, "limit", 100, 1, 500)
			if err != nil {
				return nil, err
			}
			contacts, err := s.svc.GetContacts(ctx, id, accountID, limit)
			if err != nil {
				return nil, err
			}
			if contacts == nil {
				contacts = []adapters.Contact{}
			}
			return map[string]any{"contacts": contacts, "count": len(contacts)}, nil
		},
	}
	tools["mark_chat_read"] = toolDef{
		Name:        "mark_chat_read",
		Description: "Mark a chat as read. Requires chats.mark_read permission and may require approval.",
		Required:    []string{"account_id", "chat_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			chatID, err := argReqStr(args, "chat_id")
			if err != nil {
				return nil, err
			}
			if err := s.svc.MarkRead(ctx, id, accountID, chatID); err != nil {
				return nil, err
			}
			return map[string]any{"account_id": accountID, "chat_id": chatID, "marked_read": true}, nil
		},
	}
	tools["get_unread_counts"] = toolDef{
		Name:        "get_unread_counts",
		Description: "Get unread message counts per authorized chat.",
		Required:    []string{"account_id"},
		Props:       map[string]any{"account_id": prop("string", "Account ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			counts, err := s.svc.UnreadCounts(ctx, id, accountID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"counts": counts}, nil
		},
	}
	tools["list_topics"] = toolDef{
		Name:        "list_topics",
		Description: "List forum topics for a chat when available.",
		Required:    []string{"account_id", "chat_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			chatID, err := argReqStr(args, "chat_id")
			if err != nil {
				return nil, err
			}
			topics, err := s.svc.ListTopics(ctx, id, accountID, chatID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"topics": topics}, nil
		},
	}
}
