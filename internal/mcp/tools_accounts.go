package mcp

import (
	"context"
	"encoding/json"
	"private-gateway/internal/core"
	"private-gateway/internal/policies"
	"time"
)

func registerAccountTools() {
	tools["list_accounts"] = toolDef{
		Name:        "list_accounts",
		Description: "List messenger accounts the client may access. Returns metadata only, never credentials.",
		Props:       map[string]any{},
		Handler: func(ctx context.Context, s *Server, id core.Identity, _ map[string]any) (map[string]any, error) {
			accounts, err := s.svc.ListAccounts(ctx)
			if err != nil {
				return nil, err
			}
			out := []map[string]any{}
			for _, a := range accounts {
				res := policies.Evaluate(id.Policy, policies.Input{Operation: "account.info", AccountID: a.ID, Now: time.Now()})
				if res.Decision == policies.Deny {
					continue
				}
				out = append(out, map[string]any{
					"id": a.ID, "messenger": a.Messenger, "name": a.Name,
					"enabled": a.Enabled, "locked": a.Locked,
					"status": a.Status, "auth_state": a.AuthState,
				})
			}
			return map[string]any{"accounts": out}, nil
		},
	}
	tools["get_account_info"] = toolDef{
		Name:        "get_account_info",
		Description: "Get authorized account profile information.",
		Required:    []string{"account_id"},
		Props:       map[string]any{"account_id": prop("string", "Account ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			info, err := s.svc.GetAccountInfo(ctx, id, accountID)
			if err != nil {
				return nil, err
			}
			raw, _ := json.Marshal(info)
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			return out, nil
		},
	}
	tools["get_account_status"] = toolDef{
		Name:        "get_account_status",
		Description: "Get connection and authentication status of an account.",
		Required:    []string{"account_id"},
		Props:       map[string]any{"account_id": prop("string", "Account ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			if err := requireAllowedAccount(ctx, s.svc, id, accountID); err != nil {
				return nil, err
			}
			acc, err := s.svc.GetAccount(ctx, accountID)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"id": acc.ID, "messenger": acc.Messenger, "name": acc.Name,
				"enabled": acc.Enabled, "locked": acc.Locked,
				"status": acc.Status, "auth_state": acc.AuthState,
			}, nil
		},
	}
	tools["get_capabilities"] = toolDef{
		Name:        "get_capabilities",
		Description: "Get supported and unsupported capabilities for an account.",
		Required:    []string{"account_id"},
		Props:       map[string]any{"account_id": prop("string", "Account ID")},
		Handler: func(ctx context.Context, s *Server, id core.Identity, args map[string]any) (map[string]any, error) {
			accountID, err := argReqStr(args, "account_id")
			if err != nil {
				return nil, err
			}
			if err := requireAllowedAccount(ctx, s.svc, id, accountID); err != nil {
				return nil, err
			}
			caps, err := s.svc.AccountCapabilities(ctx, accountID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"capabilities": caps}, nil
		},
	}
	tools["get_profile"] = toolDef{
		Name:        "get_profile",
		Title:       "Get OmniGate profile",
		Description: "Return the authenticated OmniGate client identity, effective policy bounds and accessible messenger accounts. Use this to discover which account_id values can be queried. Never returns credentials or message content.",
		Props:       map[string]any{},
		Annotations: map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
		Meta:        map[string]any{"openai/profile": true},
		OutputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"client_id":   map[string]any{"type": "string"},
				"client_name": map[string]any{"type": "string"},
				"accounts":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
				"limits":      map[string]any{"type": "object"},
				"permissions": map[string]any{"type": "object"},
			},
		},
		Handler: func(ctx context.Context, s *Server, id core.Identity, _ map[string]any) (map[string]any, error) {
			accounts, err := s.svc.ListAccounts(ctx)
			if err != nil {
				return nil, err
			}
			outAccounts := []map[string]any{}
			for _, a := range accounts {
				res := policies.Evaluate(id.Policy, policies.Input{Operation: "account.info", AccountID: a.ID, Now: s.now()})
				if res.Decision == policies.Deny {
					continue
				}
				outAccounts = append(outAccounts, map[string]any{
					"id": a.ID, "messenger": a.Messenger, "name": a.Name,
					"enabled": a.Enabled, "status": a.Status, "auth_state": a.AuthState,
				})
			}
			profile := map[string]any{
				"client_id": id.ID, "client_name": id.Name,
				"accounts": outAccounts, "permissions": map[string]any{},
				"limits": map[string]any{}, "read_only": true,
			}
			if id.Policy != nil {
				profile["permissions"] = id.Policy.Permissions
				profile["limits"] = id.Policy.Limits
				profile["policy_version"] = id.Policy.Version
				profile["cache_mode"] = id.Policy.CacheMode
			}
			return profile, nil
		},
	}
}
