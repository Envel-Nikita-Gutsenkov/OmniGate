package mcp

import (
	"context"
	"private-gateway/internal/core"
	"time"
)

func registerMessageTools() {
	messageProps := func(extra map[string]any) map[string]any {
		m := map[string]any{
			"account_id":       prop("string", "Account ID"),
			"chat_id":          prop("string", "Chat ID. Omit to query across all chats the client may read (cache only, no refresh)."),
			"limit":            prop("integer", "Maximum messages (1-500)"),
			"before_id":        prop("string", "Return messages older than this message ID (requires chat_id)"),
			"query":            prop("string", "Optional message text filter"),
			"date_from":        prop("string", "RFC3339 timestamp or unix seconds"),
			"date_to":          prop("string", "RFC3339 timestamp or unix seconds"),
			"period":           prop("string", "Relative range: today, yesterday, last_24h, last_7_days, last_30_days, last_90_days or compact Nh/Nd/Nw. Do not combine with date_from/date_to/hours/days."),
			"hours":            prop("integer", "Look back this many hours (1-8760)"),
			"days":             prop("integer", "Look back this many days (1-3650)"),
			"chat_kind":        propEnum("Restrict to chat kind when querying across chats", "any", "private", "group", "channel", "saved", "secret"),
			"chat_query":       prop("string", "Restrict to chats whose title or username contains this text"),
			"exclude_archived": prop("boolean", "Skip archived chats when querying across chats"),
			"unread_only":      prop("boolean", "Only include chats with unread messages when querying across chats"),
			"pinned_only":      prop("boolean", "Only include pinned chats when querying across chats"),
			"refresh":          prop("boolean", "Request a bounded history refresh (requires chat_id)"),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	messageResultWithRange := func(page core.MessagePage, accountWide bool, used bool, from, to time.Time) map[string]any {
		out := messagesResult(page)
		if used {
			out["range_from"] = from.Format(time.RFC3339)
			out["range_to"] = to.Format(time.RFC3339)
		}
		if accountWide {
			out["scope"] = "account"
		}
		return out
	}
	getMessages := func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
		accountID, err := argReqStr(args, "account_id")
		if err != nil {
			return nil, err
		}
		q, cf, relFrom, relTo, used, err := messageQueryFromArgs(args, s.now())
		if err != nil {
			return nil, err
		}
		var page core.MessagePage
		if q.ChatID == "" {
			page, err = s.svc.GetMessagesAcrossChats(ctx, id, accountID, q, cf)
		} else {
			page, err = s.svc.GetMessages(ctx, id, accountID, q)
		}
		if err != nil {
			return nil, err
		}
		from, to, showRange := relFrom, relTo, used
		if !showRange {
			from, to = q.DateFrom, q.DateTo
			showRange = !q.DateFrom.IsZero() || !q.DateTo.IsZero()
		}
		return messageResultWithRange(page, q.ChatID == "", showRange, from, to), nil
	}
	tools["get_messages"] = toolDef{
		Name:        "get_messages",
		Description: "Get cached messages for one chat, or across all authorized chats when chat_id is omitted. Supports relative periods (e.g. last day/week) and chat kind/search filters. Freshness and source are always reported.",
		Required:    []string{"account_id"},
		Props:       messageProps(nil),
		Handler:     getMessages,
	}
	tools["get_recent_messages"] = toolDef{
		Name:        "get_recent_messages",
		Description: "Get the most recent cached messages for a chat, or across all authorized chats when chat_id is omitted.",
		Required:    []string{"account_id"},
		Props:       messageProps(nil),
		Handler:     getMessages,
	}
	tools["get_messages_by_date"] = toolDef{
		Name:        "get_messages_by_date",
		Description: "Get cached messages within a date range or relative period, for one chat or across all authorized chats.",
		Required:    []string{"account_id"},
		Props:       messageProps(nil),
		Handler:     getMessages,
	}
	tools["get_pinned_messages"] = toolDef{
		Name:        "get_pinned_messages",
		Description: "Get pinned messages from cache for a chat or across all authorized chats.",
		Required:    []string{"account_id"},
		Props: messageProps(map[string]any{
			"pinned": prop("boolean", "Ignored; pinned is always enabled for this tool"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			cp := make(map[string]any, len(args)+1)
			for k, v := range args {
				cp[k] = v
			}
			cp["pinned"] = true
			return getMessages(ctx, s, id, cp)
		},
	}
	tools["get_message"] = toolDef{
		Name:        "get_message",
		Description: "Get a single cached message by ID.",
		Required:    []string{"account_id", "chat_id", "message_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
			"message_id": prop("string", "Message ID"),
			"refresh":    prop("boolean", "Request a bounded refresh"),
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
			messageID, err := argReqStr(args, "message_id")
			if err != nil {
				return nil, err
			}
			refresh, err := argBool(args, "refresh")
			if err != nil {
				return nil, err
			}
			msg, freshness, err := s.svc.GetMessage(ctx, id, accountID, chatID, messageID, refresh)
			if err != nil {
				return nil, err
			}
			out := messageMap(msg)
			out["freshness"] = freshness
			return out, nil
		},
	}
	tools["search_messages"] = toolDef{
		Name:        "search_messages",
		Description: "Search cached messages by text in one chat, or across all authorized chats when chat_id is omitted. Supports relative periods and chat kind/search filters.",
		Required:    []string{"account_id", "query"},
		Props: messageProps(map[string]any{
			"query": prop("string", "Search text (required)"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			q, cf, relFrom, relTo, used, err := messageQueryFromArgs(args, s.now())
			if err != nil {
				return nil, err
			}
			var page core.MessagePage
			if q.ChatID == "" {
				page, err = s.svc.SearchMessagesAcrossChats(ctx, id, accountID, q, cf)
			} else {
				page, err = s.svc.SearchMessages(ctx, id, accountID, q)
			}
			if err != nil {
				return nil, err
			}
			from, to, showRange := relFrom, relTo, used
			if !showRange {
				from, to = q.DateFrom, q.DateTo
				showRange = !q.DateFrom.IsZero() || !q.DateTo.IsZero()
			}
			return messageResultWithRange(page, q.ChatID == "", showRange, from, to), nil
		},
	}
	tools["get_message_thread"] = toolDef{
		Name:        "get_message_thread",
		Description: "Get messages belonging to a reply thread.",
		Required:    []string{"account_id", "chat_id", "message_id"},
		Props: map[string]any{
			"account_id": prop("string", "Account ID"),
			"chat_id":    prop("string", "Chat ID"),
			"message_id": prop("string", "Root message ID"),
			"limit":      prop("integer", "Maximum messages (1-200)"),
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
			messageID, err := argReqStr(args, "message_id")
			if err != nil {
				return nil, err
			}
			limit, err := argInt(args, "limit", 50, 1, 200)
			if err != nil {
				return nil, err
			}
			msgs, freshness, err := s.svc.GetThread(ctx, id, accountID, chatID, messageID, limit)
			if err != nil {
				return nil, err
			}
			out := make([]map[string]any, 0, len(msgs))
			for _, m := range msgs {
				out = append(out, messageMap(m))
			}
			return map[string]any{"messages": out, "freshness": freshness}, nil
		},
	}
}
