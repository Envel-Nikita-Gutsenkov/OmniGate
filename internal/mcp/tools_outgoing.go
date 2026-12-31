package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"private-gateway/internal/adapters"
	"private-gateway/internal/core"
)

func registerOutgoingTools() {
	outgoingProps := func(extra map[string]any) map[string]any {
		m := map[string]any{
			"account_id":      prop("string", "Account ID"),
			"chat_id":         prop("string", "Destination chat ID"),
			"text":            prop("string", "Message text"),
			"format":          prop("string", "Optional formatting hint"),
			"idempotency_key": prop("string", "Optional deduplication key"),
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	submit := func(ctx context.Context, s *Server, id core.Identity, req core.OutgoingRequest) (map[string]any, error) {
		res, err := s.svc.SubmitOutgoing(ctx, id, req)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(res)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out, nil
	}
	tools["create_draft"] = toolDef{
		Name:        "create_draft",
		Description: "Create an outgoing draft without sending. Operation defaults to messages.send.",
		Required:    []string{"account_id", "chat_id"},
		Props: outgoingProps(map[string]any{
			"operation": propEnum("Outgoing operation", "messages.send", "messages.reply", "messages.edit_own",
				"messages.delete_own", "messages.forward", "messages.react", "attachments.send", "messages.schedule"),
			"message_id":      prop("string", "Target message ID for edit/delete/reaction"),
			"reply_to_id":     prop("string", "Reply target message ID"),
			"emoji":           prop("string", "Reaction emoji"),
			"from_chat_id":    prop("string", "Source chat for forwarding"),
			"topic_id":        prop("string", "Forum topic ID"),
			"scheduled_at":    prop("integer", "Unix seconds for scheduled messages"),
			"attachment_name": prop("string", "Attachment file name"),
			"attachment_mime": prop("string", "Attachment MIME type"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			item, err := s.svc.CreateDraft(ctx, id, req)
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(item)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["update_draft"] = toolDef{
		Name:        "update_draft",
		Description: "Replace the payload of an existing draft owned by this client.",
		Required:    []string{"outbox_id"},
		Props: outgoingProps(map[string]any{
			"outbox_id": prop("string", "Draft outbox item ID"),
			"operation": propEnum("Outgoing operation", "messages.send", "messages.reply", "messages.edit_own",
				"messages.delete_own", "messages.forward", "messages.react", "attachments.send", "messages.schedule"),
			"message_id":      prop("string", "Target message ID"),
			"reply_to_id":     prop("string", "Reply target message ID"),
			"emoji":           prop("string", "Reaction emoji"),
			"from_chat_id":    prop("string", "Source chat for forwarding"),
			"topic_id":        prop("string", "Forum topic ID"),
			"scheduled_at":    prop("integer", "Unix seconds"),
			"attachment_name": prop("string", "Attachment file name"),
			"attachment_mime": prop("string", "Attachment MIME type"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			outboxID, err := argReqStr(args, "outbox_id")
			if err != nil {
				return nil, err
			}
			existing, err := s.svc.GetOutboxItem(ctx, outboxID)
			if err != nil {
				return nil, err
			}
			if existing.ClientID != id.ID {
				return nil, fmt.Errorf("draft not found")
			}
			req := core.OutgoingRequest{}
			if len(existing.Payload) > 0 {
				_ = json.Unmarshal(existing.Payload, &req)
			}
			req.Operation = existing.Operation
			if op, err := argStr(args, "operation"); err != nil {
				return nil, err
			} else if op != "" {
				req.Operation = op
			}
			apply := func(key string, dst *string) error {
				v, err := argStr(args, key)
				if err != nil {
					return err
				}
				if _, ok := args[key]; ok {
					*dst = v
				}
				return nil
			}
			for _, pair := range []struct {
				key string
				dst *string
			}{
				{"account_id", &req.AccountID}, {"chat_id", &req.ChatID}, {"message_id", &req.MessageID},
				{"text", &req.Text}, {"format", &req.Format}, {"reply_to_id", &req.ReplyToID},
				{"emoji", &req.Emoji}, {"from_chat_id", &req.FromChatID}, {"topic_id", &req.TopicID},
				{"attachment_name", &req.AttachmentName}, {"attachment_mime", &req.AttachmentMime},
				{"idempotency_key", &req.IdempotencyKey},
			} {
				if err := apply(pair.key, pair.dst); err != nil {
					return nil, err
				}
			}
			if _, ok := args["scheduled_at"]; ok {
				v, err := argInt64(args, "scheduled_at")
				if err != nil {
					return nil, err
				}
				req.ScheduledAt = v
			}
			item, err := s.svc.UpdateDraft(ctx, id, outboxID, req)
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(item)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["send_message"] = toolDef{
		Name:        "send_message",
		Description: "Submit a message for sending. Policy may require explicit human approval before delivery.",
		Required:    []string{"account_id", "chat_id", "text"},
		Props: outgoingProps(map[string]any{
			"reply_to_id": prop("string", "Optional reply target"),
			"topic_id":    prop("string", "Forum topic ID"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.send"
			return submit(ctx, s, id, req)
		},
	}
	tools["reply_to_message"] = toolDef{
		Name:        "reply_to_message",
		Description: "Reply to a specific message. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "message_id", "text"},
		Props: outgoingProps(map[string]any{
			"message_id":  prop("string", "Message ID to reply to"),
			"reply_to_id": prop("string", "Optional explicit reply target"),
			"topic_id":    prop("string", "Forum topic ID"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.reply"
			if req.ReplyToID == "" {
				req.ReplyToID = req.MessageID
			}
			return submit(ctx, s, id, req)
		},
	}
	tools["edit_message"] = toolDef{
		Name:        "edit_message",
		Description: "Edit an own message. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "message_id", "text"},
		Props: outgoingProps(map[string]any{
			"message_id": prop("string", "Message ID to edit"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.edit_own"
			return submit(ctx, s, id, req)
		},
	}
	tools["delete_message"] = toolDef{
		Name:        "delete_message",
		Description: "Delete an own message. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "message_id"},
		Props: outgoingProps(map[string]any{
			"message_id": prop("string", "Message ID to delete"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.delete_own"
			return submit(ctx, s, id, req)
		},
	}
	tools["forward_message"] = toolDef{
		Name:        "forward_message",
		Description: "Forward a message to another chat. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "from_chat_id", "message_id"},
		Props: outgoingProps(map[string]any{
			"message_id":   prop("string", "Message ID to forward"),
			"from_chat_id": prop("string", "Source chat ID"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.forward"
			return submit(ctx, s, id, req)
		},
	}
	tools["add_reaction"] = toolDef{
		Name:        "add_reaction",
		Description: "Add a reaction to a message. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "message_id", "emoji"},
		Props: outgoingProps(map[string]any{
			"message_id": prop("string", "Message ID"),
			"emoji":      prop("string", "Reaction emoji"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.react"
			return submit(ctx, s, id, req)
		},
	}
	tools["remove_reaction"] = toolDef{
		Name:        "remove_reaction",
		Description: "Remove a reaction. Not supported by the transactional outbox in this build.",
		Required:    []string{"account_id", "chat_id", "message_id"},
		Props: outgoingProps(map[string]any{
			"message_id": prop("string", "Message ID"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			return nil, fmt.Errorf("remove_reaction is not supported by this build; no upstream operation was performed")
		},
	}
	tools["schedule_message"] = toolDef{
		Name:        "schedule_message",
		Description: "Schedule a message for later delivery. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "text", "scheduled_at"},
		Props: outgoingProps(map[string]any{
			"reply_to_id":  prop("string", "Optional reply target"),
			"scheduled_at": prop("integer", "Unix seconds when to send"),
			"topic_id":     prop("string", "Forum topic ID"),
		}),
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			req, err := outgoingFromArgs(args)
			if err != nil {
				return nil, err
			}
			req.Operation = "messages.schedule"
			if req.ScheduledAt == 0 {
				return nil, fmt.Errorf("argument \"scheduled_at\" is required")
			}
			return submit(ctx, s, id, req)
		},
	}
	attachmentProps := map[string]any{
		"account_id": prop("string", "Account ID"),
		"chat_id":    prop("string", "Chat ID"),
		"message_id": prop("string", "Message ID"),
		"refresh":    prop("boolean", "Request bounded refresh"),
	}
	tools["list_attachments"] = toolDef{
		Name:        "list_attachments",
		Description: "List attachments metadata for a message.",
		Required:    []string{"account_id", "chat_id", "message_id"},
		Props:       attachmentProps,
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
			msg, _, err := s.svc.GetMessage(ctx, id, accountID, chatID, messageID, refresh)
			if err != nil {
				return nil, err
			}
			list := msg.Attachments
			if list == nil {
				list = []adapters.Attachment{}
			}
			return map[string]any{"attachments": list}, nil
		},
	}
	tools["get_attachment_info"] = toolDef{
		Name:        "get_attachment_info",
		Description: "Get metadata for one attachment of a message.",
		Required:    []string{"account_id", "chat_id", "message_id", "attachment_id"},
		Props: map[string]any{
			"account_id":    prop("string", "Account ID"),
			"chat_id":       prop("string", "Chat ID"),
			"message_id":    prop("string", "Message ID"),
			"attachment_id": prop("string", "Attachment ID"),
			"refresh":       prop("boolean", "Request bounded refresh"),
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
			attachmentID, err := argReqStr(args, "attachment_id")
			if err != nil {
				return nil, err
			}
			refresh, err := argBool(args, "refresh")
			if err != nil {
				return nil, err
			}
			msg, _, err := s.svc.GetMessage(ctx, id, accountID, chatID, messageID, refresh)
			if err != nil {
				return nil, err
			}
			for _, a := range msg.Attachments {
				if a.ID == attachmentID {
					return map[string]any{"attachment": a}, nil
				}
			}
			return nil, core.ErrNotFound
		},
	}
	tools["download_attachment"] = toolDef{
		Name:        "download_attachment",
		Description: "Download an attachment. Disabled in cache-only mode by policy; capped at 16 MiB inline.",
		Required:    []string{"account_id", "chat_id", "message_id", "attachment_id"},
		Props: map[string]any{
			"account_id":    prop("string", "Account ID"),
			"chat_id":       prop("string", "Chat ID"),
			"message_id":    prop("string", "Message ID"),
			"attachment_id": prop("string", "Attachment ID"),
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
			attachmentID, err := argReqStr(args, "attachment_id")
			if err != nil {
				return nil, err
			}
			data, att, err := s.svc.DownloadAttachment(ctx, id, accountID, chatID, messageID, attachmentID)
			if err != nil {
				return nil, err
			}
			if len(data) > mcpInlineLimit {
				return nil, fmt.Errorf("attachment is %d bytes; inline MCP responses are limited to %d bytes", len(data), mcpInlineLimit)
			}
			return map[string]any{
				"attachment": att, "size_bytes": len(data),
				"content_base64": base64.StdEncoding.EncodeToString(data),
			}, nil
		},
	}
	tools["send_attachment"] = toolDef{
		Name:        "send_attachment",
		Description: "Submit an attachment for sending. Requires approval by default.",
		Required:    []string{"account_id", "chat_id", "attachment_name", "content_base64"},
		Props: map[string]any{
			"account_id":      prop("string", "Account ID"),
			"chat_id":         prop("string", "Destination chat ID"),
			"attachment_name": prop("string", "File name"),
			"attachment_mime": prop("string", "MIME type"),
			"content_base64":  prop("string", "Base64 encoded file content"),
			"text":            prop("string", "Optional caption"),
			"idempotency_key": prop("string", "Optional deduplication key"),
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
			name, err := argReqStr(args, "attachment_name")
			if err != nil {
				return nil, err
			}
			encoded, err := argReqStr(args, "content_base64")
			if err != nil {
				return nil, err
			}
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return nil, fmt.Errorf("content_base64 is not valid base64")
			}
			if len(data) == 0 {
				return nil, fmt.Errorf("attachment content is empty")
			}
			if limit := int64(s.cfg.Storage.AttachmentLimitMB) << 20; limit > 0 && int64(len(data)) > limit {
				return nil, fmt.Errorf("attachment exceeds configured limit")
			}
			mime, _ := argStr(args, "attachment_mime")
			text, _ := argStr(args, "text")
			idem, _ := argStr(args, "idempotency_key")
			req := core.OutgoingRequest{
				Operation: "attachments.send", AccountID: accountID, ChatID: chatID,
				Text: text, AttachmentName: name, AttachmentMime: mime,
				AttachmentData: data, IdempotencyKey: idem,
			}
			return submit(ctx, s, id, req)
		},
	}
}
