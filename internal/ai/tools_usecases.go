// Package ai — tools_usecases.go implements dedicated per-use-case
// create/update/delete/assign-geo handlers for each tool table in the
// JapaConnect agent tool catalog (Section 103, Phase 10).
//
// Each handler is registered under <tool_type>.<action>, e.g.
// "visa_routes.create" or "housing_guides.update". The payload is forwarded
// to the ToolsRegistryService, which adapts the generic map[string]any
// arguments to the typed inputs of the per-tool service.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Tools app tools)
// Ref: docs/superpowers/specs/2026-08-24-dedicated-ai-tool-crud.md
package ai

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
)

// writeFreeToolOps enumerates the per-use-case tool operations verified
// write-free at both the service and store layers: every error path either
// precedes the atomic mutation or is the mutation's own rollback, with no
// post-commit error-returned work (no error-returned reloads, no sequential
// post-commit mutations). The visa_route, calendar_entry, mutual_aid,
// planning_group, tax guide/treaty, arrival_checklist and credential_pathway
// lanes were hardened for exactly this: their writes and response reloads
// now commit in one transaction (and the planning_group owner auto-join
// folded into the create tx), so a reload failure rolls back instead of
// erroring a committed write. The same hardening covers scam_report (the
// agent provenance stamp now commits with the content update), scholarship
// delete (companion-guide soft-delete folds into the delete tx), remittance
// rate update (provider enrichment reads inside the tx) and readiness
// assessment update (invariant fields read moved ahead of the write);
// crs_ruleset update was verified already transactional. attestation_guide
// update/delete are not agent-wired (disabled in 000788) — nothing to
// verify. Ops absent from this set keep legacy caching as the conservative
// default.
var writeFreeToolOps = map[string]map[string]bool{
	"appointment_alert":         {"create": true, "update": true, "delete": true, "assign_geo": true},
	"embassy":                   {"create": true, "update": true},
	"calendar_entry":            {"create": true, "update": true, "delete": true},
	"community_organisation":    {"create": true, "delete": true},
	"credential_profession":     {"create": true, "update": true, "delete": true, "assign_geo": true},
	"crs_draw":                  {"create": true, "update": true, "delete": true},
	"crs_ruleset":               {"create": true, "update": true, "delete": true},
	"cv_formatter":              {"create": true, "update": true, "delete": true, "assign_geo": true},
	"digest_edition":            {"create": true, "update": true, "delete": true},
	"eca_guide":                 {"create": true, "update": true, "delete": true, "assign_geo": true},
	"eca_provider":              {"create": true, "update": true, "delete": true},
	"language_test":             {"create": true, "update": true, "delete": true},
	"language_test_requirement": {"create": true, "update": true, "delete": true, "assign_geo": true},
	"mutual_aid":                {"create": true, "update": true, "delete": true},
	"planning_group":            {"create": true, "update": true, "delete": true},
	"pof_requirement":           {"create": true, "update": true, "delete": true},
	"processing_time":           {"create": true, "update": true, "delete": true},
	"readiness_assessment":      {"create": true, "update": true, "delete": true},
	"remittance_provider":       {"create": true, "update": true, "delete": true, "assign_geo": true},
	"remittance_rate":           {"create": true, "update": true, "delete": true},
	"scam_report":               {"create": true, "update": true},
	"scholarship":               {"create": true, "update": true, "delete": true},
	"sop_field":                 {"create": true, "update": true, "delete": true},
	"sop_sample":                {"create": true, "update": true, "delete": true},
	"sop_template":              {"create": true, "update": true, "delete": true},
	"tax_obligation_guide":      {"create": true, "update": true, "delete": true},
	"tax_treaty_pair":           {"create": true, "update": true, "delete": true},
	"travel_provider":           {"create": true, "update": true, "delete": true, "assign_geo": true},
	"visa_route":                {"create": true, "update": true},
	"housing_guide":             {"create": true, "update": true},
	"attestation_guide":         {"create": true},
	"visa_timeline":             {"create": true, "delete": true},
	"arrival_checklist":         {"create": true, "update": true, "delete": true},
	"credential_pathway":        {"create": true, "update": true, "delete": true},
}

// useCaseErrResult renders the write-tool error for a lane operation,
// marking it write-free when the (toolType, op) pair is verified to carry
// no committed state on failure — the executor then releases the operation
// key so a same-key retry re-executes after remediation.
func useCaseErrResult(toolType, op, code, message string) *ToolResult {
	if writeFreeToolOps[toolType][op] {
		return errorToolResultWriteFree(code, message)
	}

	return errorToolResult(code, message)
}

// useCaseUpdateArgs is the LLM-produced argument shape for .update,
// .delete, and .assign_geo handlers.
type useCaseUpdateArgs struct {
	ToolID  string         `json:"tool_id"`
	Payload map[string]any `json:"payload"`
}

// UseCaseCreateHandler returns a ToolHandler that creates a new record in
// the named tool table.
func UseCaseCreateHandler(deps *ToolDeps, toolType string) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.ToolsRegistry == nil {
			return errorToolResultWriteFree("tools_unavailable", "tools registry service is not configured"), nil
		}

		payload, err := payloadFromArgs(args)
		if err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		record, err := deps.ToolsRegistry.CreateTool(ctx, userID, toolType, payload)
		if err != nil {
			return useCaseErrResult(toolType, "create", "create_failed", fmt.Sprintf("failed to create %s: %v", toolType, err)), nil
		}

		return successToolResult(map[string]any{
			"tool_type": toolType,
			"record":    record,
		}), nil
	}
}

// UseCaseUpdateHandler returns a ToolHandler that updates an existing record
// in the named tool table.
func UseCaseUpdateHandler(deps *ToolDeps, toolType string) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.ToolsRegistry == nil {
			return errorToolResultWriteFree("tools_unavailable", "tools registry service is not configured"), nil
		}

		var a useCaseUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.ToolID == "" {
			return errorToolResultWriteFree("missing_tool_id", "tool_id is required"), nil
		}

		record, err := deps.ToolsRegistry.UpdateTool(ctx, userID, toolType, a.ToolID, a.Payload)
		if err != nil {
			return useCaseErrResult(toolType, "update", "update_failed", fmt.Sprintf("failed to update %s: %v", toolType, err)), nil
		}

		return successToolResult(map[string]any{
			"tool_type": toolType,
			"tool_id":   a.ToolID,
			"record":    record,
		}), nil
	}
}

// UseCaseDeleteHandler returns a ToolHandler that soft-deletes an existing
// record from the named tool table.
func UseCaseDeleteHandler(deps *ToolDeps, toolType string) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.ToolsRegistry == nil {
			return errorToolResultWriteFree("tools_unavailable", "tools registry service is not configured"), nil
		}

		var a useCaseUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.ToolID == "" {
			return errorToolResultWriteFree("missing_tool_id", "tool_id is required"), nil
		}

		if err := deps.ToolsRegistry.DeleteTool(ctx, userID, toolType, a.ToolID); err != nil {
			return useCaseErrResult(toolType, "delete", "delete_failed", fmt.Sprintf("failed to delete %s: %v", toolType, err)), nil
		}

		return successToolResult(map[string]any{
			"tool_type": toolType,
			"tool_id":   a.ToolID,
			"deleted":   true,
		}), nil
	}
}

// UseCaseAssignGeoHandler returns a ToolHandler that updates the geo-scoping
// fields of an existing record in the named tool table.
func UseCaseAssignGeoHandler(deps *ToolDeps, toolType string) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.ToolsRegistry == nil {
			return errorToolResultWriteFree("tools_unavailable", "tools registry service is not configured"), nil
		}

		var a useCaseUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.ToolID == "" {
			return errorToolResultWriteFree("missing_tool_id", "tool_id is required"), nil
		}

		record, err := deps.ToolsRegistry.AssignGeo(ctx, userID, toolType, a.ToolID, a.Payload)
		if err != nil {
			return useCaseErrResult(toolType, "assign_geo", "assign_geo_failed", fmt.Sprintf("failed to assign geo for %s: %v", toolType, err)), nil
		}

		return successToolResult(map[string]any{
			"tool_type": toolType,
			"tool_id":   a.ToolID,
			"record":    record,
		}), nil
	}
}

// payloadFromArgs accepts either a top-level map of fields or an object with
// a "payload" key, returning the map that should be passed to the service.
func payloadFromArgs(args json.RawMessage) (map[string]any, error) {
	var top map[string]any
	if err := json.Unmarshal(args, &top); err != nil {
		return nil, err
	}

	if payload, ok := top["payload"]; ok {
		if m, ok := payload.(map[string]any); ok {
			return m, nil
		}
	}

	return top, nil
}
