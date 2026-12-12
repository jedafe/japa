// Package ai — tools_campaign.go implements the content.campaign.create and
// content.campaign.run agent tools (Section 104, AI Content Campaigns).
//
// The create handler validates the brief and count, then delegates to the
// Campaign service dependency. The executor's RBAC gate checks
// campaign.create before dispatch; the service additionally enforces
// persona.manage when auto-provisioning personas. The run handler dispatches
// a planned campaign into the Studio pipeline; the executor's RBAC gate
// checks campaign.run.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// campaignCreateArgs is the LLM-produced argument shape for
// content.campaign.create.
type campaignCreateArgs struct {
	Prompt                string   `json:"prompt"`
	ContentType           string   `json:"content_type,omitempty"`
	Count                 int      `json:"count"`
	PersonaIDs            []string `json:"persona_ids,omitempty"`
	AutoProvisionPersonas *bool    `json:"auto_provision_personas,omitempty"`
	AutoAssign            *bool    `json:"auto_assign,omitempty"`
	TargetSpaceID         string   `json:"target_space_id,omitempty"`
	TargetTags            []string `json:"target_tags,omitempty"`
	RunImmediately        *bool    `json:"run_immediately,omitempty"`
}

// ContentCampaignCreateHandler returns a ToolHandler that creates and plans
// (and optionally runs) a multi-persona content campaign.
func ContentCampaignCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResult("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.Prompt == "" {
			return errorToolResult("missing_prompt", "prompt is required"), nil
		}

		if a.Count <= 0 {
			return errorToolResult("invalid_count", "count must be greater than 0"), nil
		}

		autoProvision := true
		if a.AutoProvisionPersonas != nil {
			autoProvision = *a.AutoProvisionPersonas
		}

		autoAssign := true
		if a.AutoAssign != nil {
			autoAssign = *a.AutoAssign
		}

		runImmediately := false
		if a.RunImmediately != nil {
			runImmediately = *a.RunImmediately
		}

		in := CampaignCreateInput{
			Prompt:                a.Prompt,
			ContentType:           a.ContentType,
			Count:                 a.Count,
			PersonaIDs:            a.PersonaIDs,
			AutoProvisionPersonas: &autoProvision,
			AutoAssign:            &autoAssign,
			TargetSpaceID:         a.TargetSpaceID,
			TargetTags:            a.TargetTags,
			RunImmediately:        &runImmediately,
		}

		result, err := deps.Campaign.CreateCampaign(ctx, userID, in)
		if err != nil {
			return errorToolResult("campaign_create_failed", err.Error()), nil
		}

		return successToolResult(result), nil
	}
}

// campaignRunArgs is the LLM-produced argument shape for content.campaign.run.
type campaignRunArgs struct {
	CampaignID string `json:"campaign_id"`
}

// ContentCampaignRunHandler returns a ToolHandler that runs a planned
// campaign: the service atomically transitions it to 'generating', creates
// the Studio batch and per-item jobs, and returns the dispatch summary
// (§104, 2026-12-12 amendment). A repeated run errors with
// invalid_status_transition because the campaign is no longer planned —
// exact retries must carry the original client_operation_id so the executor
// replays the first response instead.
func ContentCampaignRunHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResult("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignRunArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.CampaignID == "" {
			return errorToolResult("missing_campaign_id", "campaign_id is required"), nil
		}

		var campaignID pgtype.UUID
		if err := campaignID.Scan(a.CampaignID); err != nil {
			return errorToolResult("invalid_campaign_id", "campaign_id must be a UUID"), nil
		}

		result, err := deps.Campaign.RunCampaign(ctx, userID, campaignID)
		if err != nil {
			if errors.Is(err, errpkg.ErrInvalidStatusTransition) {
				return errorToolResult("invalid_status_transition", err.Error()), nil
			}

			if errors.Is(err, errpkg.ErrFeatureDisabled) {
				return errorToolResult("campaign_disabled", err.Error()), nil
			}

			return errorToolResult("campaign_run_failed", err.Error()), nil
		}

		return successToolResult(result), nil
	}
}
