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

// campaignListArgs is the argument shape for content.campaign.list.
type campaignListArgs struct {
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

// ContentCampaignListHandler returns the paginated campaign read handler used
// by lane-scoped external executors for discovery and resumption.
func ContentCampaignListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResult("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.Limit <= 0 {
			a.Limit = 50
		}
		if a.Limit > 100 {
			a.Limit = 100
		}
		if a.Offset < 0 {
			return errorToolResult("invalid_arguments", "offset must be non-negative"), nil
		}

		result, err := deps.Campaign.ListCampaigns(ctx, userID, a.Status, a.Limit, a.Offset)
		if err != nil {
			return campaignErrorToolResult("campaign_list_failed", err), nil
		}

		return successToolResult(result), nil
	}
}

// campaignGetArgs is the argument shape for content.campaign.get.
type campaignGetArgs struct {
	CampaignID string `json:"campaign_id"`
}

// ContentCampaignGetHandler returns one campaign plus item attachment handles,
// target/review linkage, status, and errors. This is the canonical external
// verification read.
func ContentCampaignGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResult("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignGetArgs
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

		result, err := deps.Campaign.GetCampaign(ctx, userID, campaignID)
		if err != nil {
			return campaignErrorToolResult("campaign_get_failed", err), nil
		}

		return successToolResult(result), nil
	}
}

// campaignExternalCreateArgs is the host-planned import shape for
// content.campaign.create_external.
type campaignExternalCreateArgs struct {
	Name             string                      `json:"name,omitempty"`
	Prompt           string                      `json:"prompt"`
	ContentType      string                      `json:"content_type,omitempty"`
	TargetSpaceID    string                      `json:"target_space_id,omitempty"`
	TargetTags       []string                    `json:"target_tags,omitempty"`
	ExternalExecutor string                      `json:"external_executor,omitempty"`
	Items            []CampaignExternalItemInput `json:"items"`
}

// ContentCampaignCreateExternalHandler imports a complete host-produced
// campaign plan atomically. It performs no server-side planning or inference;
// the returned item ids are the handles used by attach_external.
func ContentCampaignCreateExternalHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResultWriteFree("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignExternalCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if a.Prompt == "" {
			return errorToolResultWriteFree("missing_prompt", "prompt is required"), nil
		}
		if len(a.Items) == 0 {
			return errorToolResultWriteFree("invalid_count", "items must contain at least one planned item"), nil
		}
		if len(a.Items) > 100 {
			return errorToolResultWriteFree("invalid_count", "items cannot exceed the hard campaign cap of 100"), nil
		}

		result, err := deps.Campaign.CreateExternalCampaign(ctx, userID, CampaignExternalCreateInput{
			Name:             a.Name,
			Prompt:           a.Prompt,
			ContentType:      a.ContentType,
			TargetSpaceID:    a.TargetSpaceID,
			TargetTags:       a.TargetTags,
			ExternalExecutor: a.ExternalExecutor,
			Items:            a.Items,
		})
		if err != nil {
			return campaignErrorToolResultWriteFree("campaign_create_external_failed", err), nil
		}

		return successToolResult(result), nil
	}
}

// campaignExternalAttachArgs is the outcome attachment shape for
// content.campaign.attach_external.
type campaignExternalAttachArgs struct {
	CampaignItemID string `json:"campaign_item_id"`
	Status         string `json:"status"`
	TargetTable    string `json:"target_table,omitempty"`
	ContentID      string `json:"content_id,omitempty"`
	ReviewID       string `json:"review_id,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
	Retry          bool   `json:"retry,omitempty"`
}

// ContentCampaignAttachExternalHandler attaches one externally produced
// outcome to one campaign item. It records outcomes only — the target content
// write, publication state, and review decision belong to their own tools and
// human gates.
func ContentCampaignAttachExternalHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Campaign == nil {
			return errorToolResultWriteFree("campaign_not_configured", "campaign service is not configured"), nil
		}

		var a campaignExternalAttachArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if a.CampaignItemID == "" {
			return errorToolResultWriteFree("missing_campaign_item_id", "campaign_item_id is required"), nil
		}
		if a.Status == "" {
			return errorToolResultWriteFree("missing_status", "status is required"), nil
		}

		result, err := deps.Campaign.AttachExternalCampaignItem(ctx, userID, CampaignExternalAttachInput{
			CampaignItemID: a.CampaignItemID,
			Status:         a.Status,
			TargetTable:    a.TargetTable,
			ContentID:      a.ContentID,
			ReviewID:       a.ReviewID,
			ErrorMessage:   a.ErrorMessage,
			Retry:          a.Retry,
		})
		if err != nil {
			return campaignErrorToolResultWriteFree("campaign_attach_external_failed", err), nil
		}

		return successToolResult(result), nil
	}
}

// Machine-distinguishable campaign error sentinels in the ai package. The
// wiring adapter maps internal/campaign's domain sentinels onto these so the
// ai package does not import the campaign service package (campaign's planner
// already depends on ai, and importing it here would create a cycle).
var (
	ErrCampaignInvalidExecutionMode = errors.New("invalid_execution_mode")
	ErrCampaignDuplicatePersona     = errors.New("duplicate_persona")
	ErrCampaignInvalidPersona       = errors.New("invalid_persona")
	ErrCampaignInvalidTargetSpace   = errors.New("invalid_target_space")
	ErrCampaignInvalidTargetTable   = errors.New("invalid_target_table")
	ErrCampaignReviewMismatch       = errors.New("campaign_review_mismatch")
	ErrCampaignTargetMismatch       = errors.New("campaign_target_mismatch")
	ErrCampaignInvalidContentType   = errors.New("invalid_content_type")
	ErrCampaignPersonaPoolTooSmall  = errors.New("persona_pool_too_small")
)

// campaignErrorToolResultWriteFree is the write-free variant for the external
// execution handlers: create_external validates fully before a single atomic
// store composition, and attach_external validates before one guarded update
// (its completion check is warn-only), so every error they surface means the
// logical write never happened.
func campaignErrorToolResultWriteFree(fallbackCode string, err error) *ToolResult {
	res := campaignErrorToolResult(fallbackCode, err)
	res.ReleaseOperationKey = true
	return res
}

// campaignErrorToolResult maps the campaign service's sentinel errors onto
// stable machine-readable tool codes. The full service message is preserved so
// agents can self-correct without another round trip.
func campaignErrorToolResult(fallbackCode string, err error) *ToolResult {
	switch {
	case errors.Is(err, errpkg.ErrFeatureDisabled):
		return errorToolResult("campaign_disabled", err.Error())
	case errors.Is(err, errpkg.ErrInvalidStatusTransition):
		return errorToolResult("invalid_status_transition", err.Error())
	case errors.Is(err, errpkg.ErrNotFound):
		return errorToolResult("campaign_not_found", err.Error())
	case errors.Is(err, errpkg.ErrRequired):
		return errorToolResult("invalid_arguments", err.Error())
	}

	msg := err.Error()
	mappings := []struct {
		err  error
		code string
	}{
		{ErrCampaignInvalidExecutionMode, "invalid_execution_mode"},
		{ErrCampaignDuplicatePersona, "duplicate_persona"},
		{ErrCampaignInvalidPersona, "invalid_persona"},
		{ErrCampaignInvalidTargetSpace, "invalid_target_space"},
		{ErrCampaignInvalidTargetTable, "invalid_target_table"},
		{ErrCampaignReviewMismatch, "campaign_review_mismatch"},
		{ErrCampaignTargetMismatch, "campaign_target_mismatch"},
		{ErrCampaignInvalidContentType, "invalid_content_type"},
		{ErrCampaignPersonaPoolTooSmall, "persona_pool_too_small"},
	}
	for _, mapping := range mappings {
		if errors.Is(err, mapping.err) {
			return errorToolResult(mapping.code, msg)
		}
	}

	if errors.Is(err, errpkg.ErrInvalid) {
		return errorToolResult("invalid_arguments", msg)
	}

	return errorToolResult(fallbackCode, msg)
}
