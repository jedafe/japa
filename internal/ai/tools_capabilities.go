// Package ai — tools_capabilities.go implements agent.capabilities, the
// read-only self-introspection tool for identity-sensitive publishing
// workflows (§103 capability-introspection amendment, 2026-12-14).
//
// The handler deliberately reports only the caller's own effective RBAC
// state. It never exposes API-key material, delegated scope strings, or
// another user's permissions.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

const (
	agentCapabilitiesMaxKeys = 64
	agentCapabilitiesKeyMax  = 128
)

// agentCapabilitiesDefaultKeys are the publishing-safety nodes most often
// needed by MCP publishing clients. Callers may request a different bounded
// set explicitly; agent.skip_hitl is always reported as a top-level boolean
// whether or not it appears in the map.
var agentCapabilitiesDefaultKeys = []string{
	"agent.skip_hitl",
	"agent.draft_request",
	"agent.spec_search",
	"agent.external_search",
	"agent.external_fetch",
	"intel.review.view",
	"intel.review.edit",
	"content.create",
	"content.edit_any",
	"content.publish",
	"content.regenerate",
	"custom_fields.values.set",
	"media.upload",
	"media.library.view_own",
	"media.edit_own",
	"docs.admin",
	"wiki_page.manage",
	"wiki.edit",
	"wiki.review",
	"wiki.manage",
	"academy.admin.manage",
	"roadmap.view",
	"roadmap.create",
	"roadmap.edit",
	"comparison.create",
	"comparison.dimension.manage",
	"comparison.value.manage",
	"jce.refresh.trigger",
	"campaign.create",
	"campaign.run",
	"persona.view",
	"persona.manage",
	"system.settings.view",
}

type agentCapabilitiesArgs struct {
	PermissionKeys []string `json:"permission_keys,omitempty"`
}

// AgentCapabilitiesHandler returns a ToolHandler that resolves the caller's
// own effective permissions. deps.Permission is required; when it is absent
// the tool fails closed rather than guessing about review-bypass capability.
func AgentCapabilitiesHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Permission == nil {
			return errorToolResult("capabilities_unavailable", "permission resolver is not configured"), nil
		}

		var a agentCapabilitiesArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		keys := a.PermissionKeys
		defaulted := keys == nil
		if defaulted {
			keys = agentCapabilitiesDefaultKeys
		}

		if len(keys) > agentCapabilitiesMaxKeys {
			return errorToolResult("too_many_permission_keys", fmt.Sprintf("permission_keys is limited to %d entries", agentCapabilitiesMaxKeys)), nil
		}

		seen := make(map[string]bool, len(keys))
		normalized := make([]string, 0, len(keys))

		for _, key := range keys {
			key = strings.TrimSpace(key)
			if key == "" {
				return errorToolResult("invalid_permission_key", "permission_keys entries must be non-empty"), nil
			}

			if len(key) > agentCapabilitiesKeyMax {
				return errorToolResult("invalid_permission_key", fmt.Sprintf("permission key exceeds %d characters", agentCapabilitiesKeyMax)), nil
			}

			if !seen[key] {
				seen[key] = true
				normalized = append(normalized, key)
			}
		}

		sort.Strings(normalized)

		permissions := make(map[string]bool, len(normalized))
		for _, key := range normalized {
			permissions[key] = deps.Permission.HasPermission(ctx, userID, key)
		}

		skipHITL := deps.Permission.HasPermission(ctx, userID, "agent.skip_hitl")

		return successToolResult(map[string]any{
			"user_id":         uuidString(userID),
			"agent_skip_hitl": skipHITL,
			"permissions":     permissions,
			"default_key_set": defaulted,
			"hitl_sensitive_paths": map[string]bool{
				"content_create_draft":       skipHITL,
				"studio_campaign_generation": skipHITL,
				"regenerate_from_source":     skipHITL,
				"recompose":                  skipHITL,
			},
		}), nil
	}
}
