package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store provides database access for AI HITL review operations.
// Uses raw SQL instead of sqlc because the ai_hitl_reviews table is simple
// enough that generated code would add indirection without value.
type Store struct {
	write *pgxpool.Pool
	read  *pgxpool.Pool
}

// NewStore creates a Store backed by the given connection pools.
func NewStore(read, write *pgxpool.Pool) *Store {
	return &Store{read: read, write: write}
}

// ---------------------------------------------------------------------------
// HITL Review CRUD
// ---------------------------------------------------------------------------

// HITLReview represents a human-in-the-loop review record.
type HITLReview struct {
	ID pgtype.UUID `json:"id"`

	ContentID     pgtype.UUID `json:"content_id"`
	ContentType   string      `json:"content_type"`
	AIOutput      []byte      `json:"ai_output"`      // JSONB
	HumanFeedback []byte      `json:"human_feedback"` // JSONB, nullable
	Status        string      `json:"status"`
	ReviewerID    pgtype.UUID `json:"reviewer_id"`      // nullable
	Reason        string      `json:"reason,omitempty"` // nullable
	// Source identifies the origin of the review. Defaults to 'manual'
	// (migration 000395). 'agent_draft_request' marks drafts created by the
	// AI agent via the content.create_draft tool or the
	// agent:create_draft_request Asynq task; 'agent_tool' marks reviews
	// created by the executor for tools with requires_hitl=true.
	Source     string     `json:"source,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	// TargetTable identifies which table the reviewed record lives in.
	// Defaults to 'contents' for backward compatibility. When the review
	// targets a tool table draft (housing_guides, visa_routes, etc.), this
	// is set to the tool table name and ContentID holds the record's UUID.
	// Added by migration 000477 (ADR-076 Amendment 1, Approach B).
	TargetTable string `json:"target_table,omitempty"`
}

// HITL source constants (migration 000395 CHECK constraint).
const (
	HITLSourceManual            = "manual"
	HITLSourceAgentDraftRequest = "agent_draft_request"
	HITLSourceAgentTool         = "agent_tool"
	// HITLSourceStudio marks drafts created by the AI Content Studio (§75,
	// ADR-076) so the admin panel can show them in the "Studio" tab. The
	// value is permitted by the source CHECK constraint (migration 000420).
	HITLSourceStudio = "studio"
)

func hitlReviewFromFields(id, contentID pgtype.UUID, contentType string, aiOutput []byte, status, source, targetTable string, createdAt pgtype.Timestamptz) HITLReview {
	return HITLReview{
		ID:          id,
		ContentID:   contentID,
		ContentType: contentType,
		AIOutput:    aiOutput,
		Status:      status,
		Source:      source,
		TargetTable: targetTable,
		CreatedAt:   createdAt.Time,
	}
}

func hitlReviewFromCreateRow(r gen.CreateHITLReviewRow) HITLReview {
	return hitlReviewFromFields(r.ID, r.ContentID, r.ContentType, r.AiOutput, r.Status, r.Source, r.TargetTable, r.CreatedAt)
}

func hitlReviewFromListRow(r gen.ListPendingHITLReviewsRow) HITLReview {
	return hitlReviewFromFields(r.ID, r.ContentID, r.ContentType, r.AiOutput, r.Status, r.Source, r.TargetTable, r.CreatedAt)
}

func hitlReviewFromGetRow(r gen.GetHITLReviewRow) HITLReview {
	return hitlReviewFromFields(r.ID, r.ContentID, r.ContentType, r.AiOutput, r.Status, r.Source, r.TargetTable, r.CreatedAt)
}

// CreateHITLReview inserts a new HITL review record and returns it.
// The Source field defaults to 'manual' when empty (the column's NOT NULL
// DEFAULT 'manual' handles this at the DB layer, but we set it explicitly
// so the returned struct is consistent).
func (s *Store) CreateHITLReview(ctx context.Context, review HITLReview) (HITLReview, error) {
	source := review.Source
	if source == "" {
		source = HITLSourceManual
	}

	targetTable := review.TargetTable
	if targetTable == "" {
		targetTable = "contents"
	}

	row, err := gen.New(s.write).CreateHITLReview(ctx, gen.CreateHITLReviewParams{
		ContentID:   review.ContentID,
		ContentType: review.ContentType,
		AiOutput:    review.AIOutput,
		Status:      review.Status,
		Source:      source,
		TargetTable: targetTable,
	})
	if err != nil {
		return HITLReview{}, fmt.Errorf("creating HITL review: %w", err)
	}

	return hitlReviewFromCreateRow(row), nil
}

// ApproveHITLReview sets the review status to 'approved' with the reviewer identity.
// The filter prevents cross-platform approve/reject (Section 09 platform scoping).
func (s *Store) ApproveHITLReview(ctx context.Context, reviewID, reviewerID pgtype.UUID) error {
	tag, err := gen.New(s.write).ApproveHITLReview(ctx, gen.ApproveHITLReviewParams{
		ReviewerID: reviewerID,
		ID:         reviewID,
	})
	if err != nil {
		return fmt.Errorf("approving HITL review: %w", err)
	}

	if tag == 0 {
		return errors.New("not_found: review not found or already processed")
	}

	return nil
}

// RejectHITLReview sets the review status to 'rejected' with a reason.
// The filter prevents cross-platform approve/reject (Section 09 platform scoping).
func (s *Store) RejectHITLReview(ctx context.Context, reviewID, reviewerID pgtype.UUID, reason string) error {
	tag, err := gen.New(s.write).RejectHITLReview(ctx, gen.RejectHITLReviewParams{
		ReviewerID: reviewerID,
		Reason:     &reason,
		ID:         reviewID,
	})
	if err != nil {
		return fmt.Errorf("rejecting HITL review: %w", err)
	}

	if tag == 0 {
		return errors.New("not_found: review not found or already processed")
	}

	return nil
}

// ListPendingHITLReviews returns pending reviews for a platform with offset
// pagination. When sourceFilter is non-empty, only reviews with that source
// are returned (e.g. "studio" for the Studio tab, §75 Review Routing).
func (s *Store) ListPendingHITLReviews(ctx context.Context, sourceFilter string, limit, offset int32) ([]HITLReview, error) {
	if limit <= 0 {
		limit = 20
	}

	rows, err := gen.New(s.read).ListPendingHITLReviews(ctx, gen.ListPendingHITLReviewsParams{
		SourceFilter: sourceFilter,
		Lim:          limit,
		Off:          offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing pending HITL reviews: %w", err)
	}

	var reviews []HITLReview
	for _, row := range rows {
		reviews = append(reviews, hitlReviewFromListRow(row))
	}

	return reviews, nil
}

// GetHITLReview returns a single HITL review by platform + review ID. Used by
// the Studio review hook to discover target_table for tool-table drafts.
func (s *Store) GetHITLReview(ctx context.Context, reviewID pgtype.UUID) (HITLReview, error) {
	row, err := gen.New(s.read).GetHITLReview(ctx, reviewID)
	if err != nil {
		return HITLReview{}, fmt.Errorf("getting HITL review: %w", err)
	}

	return hitlReviewFromGetRow(row), nil
}

// CountPendingHITLReviews returns the total count of pending reviews for a
// platform (used for pagination metadata in the admin HITL queue). When
// sourceFilter is non-empty, only reviews with that source are counted.
func (s *Store) CountPendingHITLReviews(ctx context.Context, sourceFilter string) (int64, error) {
	total, err := gen.New(s.read).CountPendingHITLReviews(ctx, sourceFilter)
	if err != nil {
		return 0, fmt.Errorf("counting pending HITL reviews: %w", err)
	}

	return total, nil
}

// AIUsageSummary — ---------------------------------------------------------------------------
// AI Usage Log (Section 20 — admin AI usage monitoring)
// ---------------------------------------------------------------------------
// Matches the Section 20 contract: { total_cost_usd, tokens_used, by_task_type }.
// //nolint:revive // exported: stutter naming is intentional.
type AIUsageSummary struct {
	TotalCostUSD float64             `json:"total_cost_usd"`
	TokensUsed   int64               `json:"tokens_used"`
	ByTaskType   []AIUsageByTaskType `json:"by_task_type"`
	ByProvider   []AIUsageByProvider `json:"by_provider,omitempty"`
}

// AIUsageByTaskType is the per-task-type cost/token breakdown.
// //nolint:revive // exported: stutter naming is intentional.
type AIUsageByTaskType struct {
	TaskType     string  `json:"task_type"`
	TokensUsed   int64   `json:"tokens_used"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Calls        int64   `json:"calls"`
}

// AIUsageByProvider is the per-provider cost/token breakdown.
// //nolint:revive // exported: stutter naming is intentional.
type AIUsageByProvider struct {
	Provider     string  `json:"provider"`
	TokensUsed   int64   `json:"tokens_used"`
	TotalCostUSD float64 `json:"total_cost_usd"`
	Calls        int64   `json:"calls"`
}

// GetAIUsageSummary returns aggregated AI usage for a platform within the given
// period. periodDays <= 0 defaults to 30. An optional provider filter limits
// the summary to a single provider (empty string = all providers).
func (s *Store) GetAIUsageSummary(ctx context.Context, periodDays int, provider string) (AIUsageSummary, error) {
	if periodDays <= 0 {
		periodDays = 30
	}

	since := time.Now().AddDate(0, 0, -periodDays)

	q := gen.New(s.read)
	var summary AIUsageSummary

	totals, err := q.GetAIUsageTotals(ctx, gen.GetAIUsageTotalsParams{
		Since:    pgtype.Timestamptz{Time: since, Valid: true},
		Provider: provider,
	})
	if err != nil {
		return AIUsageSummary{}, fmt.Errorf("querying ai usage totals: %w", err)
	}
	summary.TokensUsed = totals.TokensUsed
	summary.TotalCostUSD = totals.TotalCostUsd

	// Per-task-type breakdown (always across all providers for the period).
	ttRows, err := q.GetAIUsageByTaskType(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return AIUsageSummary{}, fmt.Errorf("querying ai usage by task type: %w", err)
	}
	for _, r := range ttRows {
		summary.ByTaskType = append(summary.ByTaskType, AIUsageByTaskType{
			TaskType:     r.TaskType,
			TokensUsed:   r.TokensUsed,
			TotalCostUSD: r.TotalCostUsd,
			Calls:        r.Calls,
		})
	}

	// Per-provider breakdown.
	pRows, err := q.GetAIUsageByProvider(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return AIUsageSummary{}, fmt.Errorf("querying ai usage by provider: %w", err)
	}
	for _, r := range pRows {
		summary.ByProvider = append(summary.ByProvider, AIUsageByProvider{
			Provider:     r.Provider,
			TokensUsed:   r.TokensUsed,
			TotalCostUSD: r.TotalCostUsd,
			Calls:        r.Calls,
		})
	}

	return summary, nil
}

// RecordAIUsage inserts a single ai_usage_log row. Called after every AI
// gateway dispatch so admin usage monitoring stays current.
func (s *Store) RecordAIUsage(ctx context.Context, userID pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64) error {
	err := gen.New(s.write).InsertAIUsageLog(ctx, gen.InsertAIUsageLogParams{
		UserID:           userID,
		Provider:         provider,
		Model:            model,
		TaskType:         taskType,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      totalTokens,
		CostUsd:          costUSD,
		RequestRef:       &requestRef,
	})
	if err != nil {
		return fmt.Errorf("recording ai usage: %w", err)
	}

	return nil
}

// RecordAIUsageMeta is the meta-carrying RecordAIUsage variant: per-image
// generation rows (and future non-token modalities) record their
// parameters — size/quality/count — in ai_usage_log.meta so spend audit
// can reconstruct what was bought (spec 2026-12-31 §6.2). Token rows keep
// using RecordAIUsage; the columns stay zero for image rows by design.
func (s *Store) RecordAIUsageMeta(ctx context.Context, userID pgtype.UUID, provider, model, taskType, requestRef string, promptTokens, completionTokens, totalTokens int32, costUSD float64, meta json.RawMessage) error {
	err := gen.New(s.write).InsertAIUsageLog(ctx, gen.InsertAIUsageLogParams{
		UserID:           userID,
		Provider:         provider,
		Model:            model,
		TaskType:         taskType,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      totalTokens,
		CostUsd:          costUSD,
		RequestRef:       &requestRef,
		Meta:             meta,
	})
	if err != nil {
		return fmt.Errorf("recording ai usage: %w", err)
	}

	return nil
}

// RecordToolUsage inserts a single ai_tool_usage row. Called after every
// successful tool execution so admin tool-usage stats stay current (§20).
// tokensUsed and costCents are 0 for internal tools that don't make LLM
// calls — the row records that the tool was invoked.
func (s *Store) RecordToolUsage(ctx context.Context, toolID pgtype.UUID, userID *pgtype.UUID, tokensUsed, costCents int32) error {
	var uid pgtype.UUID
	if userID != nil {
		uid = *userID
	}

	err := gen.New(s.write).InsertAIToolUsage(ctx, gen.InsertAIToolUsageParams{
		ToolID:     toolID,
		UserID:     uid,
		TokensUsed: tokensUsed,
		CostCents:  costCents,
	})
	if err != nil {
		return fmt.Errorf("recording ai tool usage: %w", err)
	}

	return nil
}

// UserExists reports whether the given user id exists.
// Used by the admin AI-context handlers to validate user access to Honcho memory.
func (s *Store) UserExists(ctx context.Context, userID string) (bool, error) {
	var uid pgtype.UUID
	if err := uid.Scan(userID); err != nil {
		return false, fmt.Errorf("invalid user id %q: %w", userID, err)
	}

	exists, err := gen.New(s.read).UserExistsByID(ctx, uid)
	if err != nil {
		return false, fmt.Errorf("checking user existence: %w", err)
	}

	return exists, nil
}
