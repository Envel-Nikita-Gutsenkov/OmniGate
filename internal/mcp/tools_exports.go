package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"private-gateway/internal/core"
)

func registerExportTools() {
	tools["create_export"] = toolDef{
		Name:        "create_export",
		Description: "Create a bounded, policy-checked export of cached messages. May require approval.",
		Required:    []string{"account_id", "format", "chat_ids"},
		Props: map[string]any{
			"account_id":    prop("string", "Account ID"),
			"chat_ids":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Chat IDs to export"},
			"format":        propEnum("Export format", "json", "jsonl", "csv", "txt", "markdown", "html", "zip"),
			"include_media": prop("boolean", "Include media (requires exports.include_media)"),
			"date_from":     prop("string", "RFC3339 or unix seconds"),
			"date_to":       prop("string", "RFC3339 or unix seconds"),
			"query":         prop("string", "Optional text filter"),
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			format, err := argReqStr(args, "format")
			if err != nil {
				return nil, err
			}
			chats, err := argStringList(args, "chat_ids")
			if err != nil {
				return nil, err
			}
			if len(chats) == 0 {
				return nil, fmt.Errorf("argument \"chat_ids\" must not be empty")
			}
			includeMedia, err := argBool(args, "include_media")
			if err != nil {
				return nil, err
			}
			from, err := argTime(args, "date_from")
			if err != nil {
				return nil, err
			}
			to, err := argTime(args, "date_to")
			if err != nil {
				return nil, err
			}
			query, _ := argStr(args, "query")
			exp, err := s.svc.CreateExport(ctx, id, core.ExportRequest{
				AccountID: accountID, ChatIDs: chats, Format: format,
				IncludeMedia: includeMedia, DateFrom: from, DateTo: to, Query: query,
			})
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(exp)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["get_export_status"] = toolDef{
		Name:        "get_export_status",
		Description: "Get status of an export owned by this client.",
		Required:    []string{"export_id"},
		Props:       map[string]any{"export_id": prop("string", "Export ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			exportID, err := argReqStr(args, "export_id")
			if err != nil {
				return nil, err
			}
			exp, err := s.svc.GetExport(ctx, exportID)
			if err != nil {
				return nil, err
			}
			if exp.ClientID != id.ID {
				return nil, core.ErrNotFound
			}
			raw, _ := json.Marshal(exp)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["list_exports"] = toolDef{
		Name:        "list_exports",
		Description: "List exports owned by this client.",
		Props:       map[string]any{"limit": prop("integer", "Maximum results (1-200)")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			limit, err := argInt(args, "limit", 50, 1, 200)
			if err != nil {
				return nil, err
			}
			list, err := s.svc.ListExports(ctx, id.ID, limit)
			if err != nil {
				return nil, err
			}
			if list == nil {
				list = []core.Export{}
			}
			return map[string]any{"exports": list}, nil
		},
	}
	tools["cancel_export"] = toolDef{
		Name:        "cancel_export",
		Description: "Cancel a queued or pending export owned by this client.",
		Required:    []string{"export_id"},
		Props:       map[string]any{"export_id": prop("string", "Export ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			exportID, err := argReqStr(args, "export_id")
			if err != nil {
				return nil, err
			}
			exp, err := s.svc.CancelExport(ctx, id, exportID)
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(exp)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["download_export"] = toolDef{
		Name:        "download_export",
		Description: "Download a completed export owned by this client. Capped at 16 MiB inline.",
		Required:    []string{"export_id"},
		Props:       map[string]any{"export_id": prop("string", "Export ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			exportID, err := argReqStr(args, "export_id")
			if err != nil {
				return nil, err
			}
			path, exp, err := s.svc.ExportFilePath(ctx, id, exportID)
			if err != nil {
				return nil, err
			}
			st, err := os.Stat(path)
			if err != nil {
				return nil, fmt.Errorf("export file unavailable")
			}
			if st.Size() > mcpInlineLimit {
				return nil, fmt.Errorf("export is %d bytes; inline MCP responses are limited to %d bytes", st.Size(), mcpInlineLimit)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("export file unavailable")
			}
			return map[string]any{
				"export_id": exp.ID, "file_name": exp.FileName,
				"size_bytes": len(data), "content_base64": base64.StdEncoding.EncodeToString(data),
			}, nil
		},
	}
}
