// Package ai — tools_compose.go implements the content.compose and
// content.recompose agent tools (spec 2026-12-23, unified composition
// architecture).
//
// content.compose is the publication-grade creation path: it creates a
// Studio generation job — grounded research, article-specific outline,
// validated links, FAQ, imagery, substance floor — and returns immediately
// with the job handle. Composition is minutes-scale and asynchronous; the
// draft lands in the review queue (or publishes per the identity's posture)
// without the agent claiming synchronous completion.
//
// content.recompose is the publication-grade update path: it enqueues the
// content:recompose worker task to rewrite an existing contents row through
// freeform research-grounded composition, with manual-edit protection and
// the same HITL gates as regeneration.
package ai

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/worker"
)

// ---------------------------------------------------------------------------
// content.compose
// ---------------------------------------------------------------------------

// composeStatusQueued is the honest async posture both tools report.
const composeStatusQueued = "queued"

// Payload keys for the recompose task envelope — shared with the worker
// handler contract.
const (
	recomposePayloadContentID = "content_id"
	recomposePayloadDirection = "direction"
	recomposePayloadUserID    = "user_id"
)

type composeQueuedResult struct {
	Status  string `json:"status"`
	JobID   string `json:"job_id"`
	Message string `json:"message"`
}

type recomposeQueuedResult struct {
	Status    string `json:"status"`
	Task      string `json:"task"`
	ContentID string `json:"content_id"`
	Message   string `json:"message"`
}

type contentComposeArgs struct {
	TopicPrompt   string   `json:"topic_prompt"`
	ContentType   string   `json:"content_type"`
	GuideCategory string   `json:"guide_category,omitempty"`
	PersonaID     string   `json:"persona_id,omitempty"`
	TargetSpaceID string   `json:"target_space_id,omitempty"`
	TargetTags    []string `json:"target_tags,omitempty"`
}

// resolveComposePersona applies the precedence contract: explicit override
// wins, then the platform default. Composition requires a persona voice — a
// missing default is a configuration gap the caller must fix, not something
// to paper over persona-less.
func resolveComposePersona(ctx context.Context, svc StudioComposeService, explicit string) (pgtype.UUID, *ToolResult) {
	var personaID pgtype.UUID

	if explicit != "" {
		pid, scanErr := scanUUID(explicit)
		if scanErr != nil {
			return pgtype.UUID{}, errorToolResultWriteFree("invalid_persona_id", "persona_id is not a valid UUID")
		}

		return pid, nil
	}

	defaultID, err := svc.DefaultPersonaID(ctx)
	if err == nil && defaultID.Valid {
		personaID = defaultID
	}

	if !personaID.Valid {
		return pgtype.UUID{}, errorToolResultWriteFree("missing_persona", "no persona_id supplied and studio.default_persona_id is unset — supply persona_id (discover personas with personas.list) or configure the platform default")
	}

	return personaID, nil
}

// scanOptionalUUID validates an optional UUID argument, returning a tool
// error result when present-but-malformed.
func scanOptionalUUID(raw, code, message string) (pgtype.UUID, *ToolResult) {
	if raw == "" {
		return pgtype.UUID{}, nil
	}

	id, scanErr := scanUUID(raw)
	if scanErr != nil {
		return pgtype.UUID{}, errorToolResultWriteFree(code, message)
	}

	return id, nil
}

// ContentComposeHandler returns a ToolHandler for content.compose. The
// executor's RBAC gate checks content.create before dispatch; the studio
// service enforces its own validation (topic, type, concurrency window)
// and enqueues generation through the composition engine.
func ContentComposeHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.StudioCompose == nil {
			return errorToolResultWriteFree("composition_not_configured", "composition service is not configured"), nil
		}

		var a contentComposeArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.TopicPrompt == "" {
			return errorToolResultWriteFree("missing_topic", "topic_prompt is required — the subject and editorial angle for the composition"), nil
		}

		if a.ContentType == "" {
			return errorToolResultWriteFree("missing_content_type", "content_type is required — discover valid types with content.types.list"), nil
		}

		personaID, personaErr := resolveComposePersona(ctx, deps.StudioCompose, a.PersonaID)
		if personaErr != nil {
			return personaErr, nil
		}

		targetSpaceID, spaceErr := scanOptionalUUID(a.TargetSpaceID, "invalid_target_space_id", "target_space_id is not a valid UUID")
		if spaceErr != nil {
			return spaceErr, nil
		}

		var guideCategory *string

		if a.GuideCategory != "" {
			gc := a.GuideCategory
			guideCategory = &gc
		}

		job, err := deps.StudioCompose.CreateJob(ctx, userID, StudioComposeJobInput{
			PersonaID:     personaID,
			ContentType:   a.ContentType,
			GuideCategory: guideCategory,
			TopicPrompt:   a.TopicPrompt,
			TargetSpaceID: targetSpaceID,
			TargetTags:    a.TargetTags,
		})
		if err != nil {
			return errorToolResult("compose_failed", err.Error()), nil
		}

		return successToolResult(composeQueuedResult{
			Status:  composeStatusQueued,
			JobID:   job.JobID,
			Message: "Composition queued — grounded research, article-specific outline, and the full quality contract run in the background (minutes-scale). The draft lands in the review queue or publishes per platform posture. Do not tell the user the article is already written — report it as composing.",
		}), nil
	}
}

// ---------------------------------------------------------------------------
// content.recompose
// ---------------------------------------------------------------------------

type contentRecomposeArgs struct {
	ContentID string `json:"content_id"`
	Direction string `json:"direction,omitempty"`
}

// ContentRecomposeHandler returns a ToolHandler for content.recompose. The
// executor's RBAC gate requires full agent.write (the tool is excluded from
// every lane, mirroring content.regenerate_from_source). The worker applies
// manual-edit protection and HITL gates identical to regeneration.
func ContentRecomposeHandler(deps *ToolDeps) ToolHandler {
	return func(_ context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.TaskEnqueuer == nil {
			return errorToolResult("task_enqueuer_unavailable", "task enqueuer is not configured"), nil
		}

		var a contentRecomposeArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.ContentID == "" {
			return errorToolResultWriteFree("missing_content_id", "content_id is required"), nil
		}

		if _, toolErr := scanOptionalUUID(a.ContentID, "invalid_content_id", "content_id is not a valid UUID"); toolErr != nil {
			return toolErr, nil
		}

		payloadMap := map[string]string{
			recomposePayloadContentID: a.ContentID,
		}

		if a.Direction != "" {
			payloadMap[recomposePayloadDirection] = a.Direction
		}

		// Carry the actor so the worker can honor agent.skip_hitl — holders
		// take the in-place update path instead of the draft-and-review
		// detour, exactly as with regeneration.
		if userID.Valid {
			payloadMap[recomposePayloadUserID] = userID.String()
		}

		payload, _ := json.Marshal(payloadMap)
		if err := deps.TaskEnqueuer.Enqueue(worker.TypeContentRecompose, payload); err != nil {
			return errorToolResult("enqueue_failed", fmt.Sprintf("failed to enqueue recomposition: %v", err)), nil
		}

		return successToolResult(recomposeQueuedResult{
			Status:    composeStatusQueued,
			Task:      worker.TypeContentRecompose,
			ContentID: a.ContentID,
			Message:   "Recomposition queued — the article will be rewritten with fresh research-grounded composition in the background (minutes-scale). If the content is published and review is required, the rewrite lands as a new draft for review rather than overwriting the live article. Do not tell the user the update is already applied — report it as composing.",
		}), nil
	}
}
