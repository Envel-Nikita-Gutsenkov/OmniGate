package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"private-gateway/internal/audit"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
	"time"
)

func registerAccessTools() {
	tools["get_effective_permissions"] = toolDef{
		Name:        "get_effective_permissions",
		Description: "Describe the permissions, chat scopes and limits currently enforced for this client.",
		Props:       map[string]any{},
		Handler: func(ctx context.Context, s *Server, id core.Identity, _ map[string]any) (map[string]any, error) {
			if id.Policy == nil {
				return map[string]any{"enabled": false}, nil
			}
			raw, _ := json.Marshal(id.Policy)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["request_access"] = toolDef{
		Name:        "request_access",
		Description: "Explain whether requested permissions would be allowed. This never changes policy; an administrator must grant access in the web interface.",
		Required:    []string{"account_id", "chat_id", "permissions"},
		Props: map[string]any{
			"account_id":  prop("string", "Account ID"),
			"chat_id":     prop("string", "Chat ID"),
			"permissions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Requested permission names"},
			"reason":      prop("string", "Short explanation for the administrator (no message contents)"),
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
			perms, err := argStringList(args, "permissions")
			if err != nil {
				return nil, err
			}
			if len(perms) == 0 {
				return nil, fmt.Errorf("argument \"permissions\" must not be empty")
			}
			reason, _ := argStr(args, "reason")
			if len(reason) > 200 {
				reason = reason[:200]
			}
			known := map[string]bool{}
			for _, p := range policies.KnownPermissions {
				known[p] = true
			}
			outcomes := map[string]any{}
			for _, perm := range perms {
				if !known[perm] {
					outcomes[perm] = map[string]any{"error": "unknown permission"}
					continue
				}
				res := policies.Evaluate(id.Policy, policies.Input{
					Operation: perm, AccountID: accountID, ChatID: chatID, Now: time.Now(),
				})
				outcomes[perm] = map[string]any{
					"decision": res.Decision, "reasons": res.Reasons,
					"policy_version": res.PolicyVersion,
				}
			}
			s.svc.Audit.Record(ctx, audit.Event{
				ClientID: id.ID, AccountID: accountID, Operation: "access.request",
				PolicyDecision: "evaluated", Result: "recorded", Records: len(perms),
				Detail: "chat=" + chatID + " reason=" + reason,
			})
			return map[string]any{
				"account_id": accountID, "chat_id": chatID, "outcomes": outcomes,
				"note": "request_access is advisory only; it does not modify policy. An administrator must grant access in the web interface.",
			}, nil
		},
	}
	tools["get_approval_status"] = toolDef{
		Name:        "get_approval_status",
		Description: "Check the status of an approval request created by this client. Cannot approve or revoke.",
		Required:    []string{"approval_id"},
		Props:       map[string]any{"approval_id": prop("string", "Approval ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			approvalID, err := argReqStr(args, "approval_id")
			if err != nil {
				return nil, err
			}
			ap, err := s.svc.GetApproval(ctx, approvalID)
			if err != nil || ap == nil {
				return nil, core.ErrNotFound
			}
			if ap.ClientID != id.ID {
				return nil, core.ErrNotFound
			}
			return map[string]any{
				"id": ap.ID, "status": ap.Status, "operation": ap.Operation,
				"account_id": ap.AccountID, "chat_id": ap.ChatID,
				"expires_at": ap.ExpiresAt, "created_at": ap.CreatedAt,
				"decided_at": ap.DecidedAt, "used_at": ap.UsedAt,
				"single_use": true,
			}, nil
		},
	}
}
