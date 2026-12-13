// Package ai — tools.go defines the tool registry for AI-powered tools.
// // The tool registry manages configuration, enablement, and usage tracking
// for AI tools available to platforms. Each tool has a name, description,
// category, optional configuration schema, and an enable/disable toggle.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jedafe/japa/internal/db/gen"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

// AITool represents a registered AI tool in the system.
type AITool struct { //nolint:revive // stuttering type name preserved for API compatibility
	ID pgtype.UUID `json:"id"`

	Name               string             `json:"name"`
	Description        string             `json:"description"`
	Category           string             `json:"category"`
	Config             json.RawMessage    `json:"config"`
	IsEnabled          bool               `json:"is_enabled"`
	RequiredPermission *string            `json:"required_permission,omitempty"`
	CreatedAt          pgtype.Timestamptz `json:"created_at"`
	UpdatedAt          pgtype.Timestamptz `json:"updated_at"`
}

// AIToolUsage tracks usage statistics for an AI tool.
type AIToolUsage struct { //nolint:revive // stuttering type name preserved for API compatibility
	ID pgtype.UUID `json:"id"`

	ToolID     pgtype.UUID        `json:"tool_id"`
	UserID     *pgtype.UUID       `json:"user_id,omitempty"`
	TokensUsed int32              `json:"tokens_used"`
	CostCents  int32              `json:"cost_cents"`
	CreatedAt  pgtype.Timestamptz `json:"created_at"`
}

func aiToolFromFields(id pgtype.UUID, name, description, category string, config json.RawMessage, isEnabled bool, requiredPermission *string, createdAt, updatedAt pgtype.Timestamptz) AITool {
	return AITool{
		ID:                 id,
		Name:               name,
		Description:        description,
		Category:           category,
		Config:             config,
		IsEnabled:          isEnabled,
		RequiredPermission: requiredPermission,
		CreatedAt:          createdAt,
		UpdatedAt:          updatedAt,
	}
}

// aiToolUserIDPtr adapts the generated pgtype nullability to the internal
// pointer shape — invalid becomes nil exactly as the pre-conversion scan.
func aiToolUserIDPtr(id pgtype.UUID) *pgtype.UUID {
	if !id.Valid {
		return nil
	}
	return &id
}

func aiToolFromModel(r gen.AiTool) AITool {
	return aiToolFromFields(r.ID, r.Name, r.Description, r.Category, r.Config, r.IsEnabled, r.RequiredPermission, r.CreatedAt, r.UpdatedAt)
}

// ToolRegistry provides CRUD operations for AI tool management.
type ToolRegistry struct {
	db *db.DB
}

// NewToolRegistry creates a ToolRegistry backed by the given database pool.
func NewToolRegistry(database *db.DB) *ToolRegistry {
	return &ToolRegistry{db: database}
}

// ListTools returns all AI tools for the given platform.
func (r *ToolRegistry) ListTools(ctx context.Context) ([]AITool, error) {
	rows, err := gen.New(r.db.Reader).ListAITools(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing ai tools: %w", err)
	}

	tools := make([]AITool, 0, len(rows))
	for _, row := range rows {
		tools = append(tools, aiToolFromModel(row))
	}

	return tools, nil
}

// GetTool returns a single AI tool by ID.
func (r *ToolRegistry) GetTool(ctx context.Context, id pgtype.UUID) (AITool, error) {
	row, err := gen.New(r.db.Reader).GetAITool(ctx, id)
	if err != nil {
		return AITool{}, fmt.Errorf("fetching ai tool %s: %w", id, err)
	}

	return aiToolFromModel(row), nil
}

// GetToolByName returns a single AI tool by name.
func (r *ToolRegistry) GetToolByName(ctx context.Context, name string) (AITool, error) {
	row, err := gen.New(r.db.Reader).GetAIToolByName(ctx, name)
	if err != nil {
		return AITool{}, fmt.Errorf("fetching ai tool %s: %w", name, err)
	}

	return aiToolFromModel(row), nil
}

// UpdateTool updates an existing AI tool's configuration, enablement, or description.
func (r *ToolRegistry) UpdateTool(ctx context.Context, id pgtype.UUID, input UpdateToolInput) (AITool, error) {
	// Fetch current values for merge.
	current, err := r.GetTool(ctx, id)
	if err != nil {
		return AITool{}, err
	}

	description := current.Description
	if input.Description != nil {
		description = *input.Description
	}

	config := current.Config
	if input.Config != nil {
		config = input.Config
	}

	isEnabled := current.IsEnabled
	if input.IsEnabled != nil {
		isEnabled = *input.IsEnabled
	}

	requiredPermission := current.RequiredPermission
	if input.RequiredPermission != nil {
		requiredPermission = input.RequiredPermission
	}

	row, err := gen.New(r.db.Writer).UpdateAITool(ctx, gen.UpdateAIToolParams{
		Description:        description,
		Config:             config,
		IsEnabled:          isEnabled,
		RequiredPermission: requiredPermission,
		ID:                 id,
	})
	if err != nil {
		return AITool{}, fmt.Errorf("updating ai tool %s: %w", id, err)
	}

	return aiToolFromModel(row), nil
}

// DeleteTool removes an AI tool by ID.
func (r *ToolRegistry) DeleteTool(ctx context.Context, id pgtype.UUID) error {
	tag, err := gen.New(r.db.Writer).DeleteAITool(ctx, id)
	if err != nil {
		return fmt.Errorf("deleting ai tool %s: %w", id, err)
	}

	if tag == 0 {
		return fmt.Errorf("ai tool %s not found", id)
	}

	return nil
}

// UpdateToolInput is the input for updating an AI tool.
type UpdateToolInput struct {
	Description        *string         `json:"description,omitempty"`
	Config             json.RawMessage `json:"config,omitempty"`
	IsEnabled          *bool           `json:"is_enabled,omitempty"`
	RequiredPermission *string         `json:"required_permission,omitempty"`
}

// GetToolUsageStats returns aggregated usage statistics for a tool.
func (r *ToolRegistry) GetToolUsageStats(ctx context.Context, toolID pgtype.UUID, since time.Time) (ToolUsageStats, error) {
	var stats ToolUsageStats

	row, err := gen.New(r.db.Reader).GetAIToolUsageStats(ctx, gen.GetAIToolUsageStatsParams{
		ToolID: toolID,
		Since:  pgtype.Timestamptz{Time: since, Valid: true},
	})
	if err != nil {
		return ToolUsageStats{}, fmt.Errorf("fetching tool usage stats: %w", err)
	}

	stats.TotalTokens = row.TotalTokens
	stats.TotalCostCents = row.TotalCostCents
	stats.TotalCalls = row.TotalCalls
	stats.UniqueUsers = row.UniqueUsers

	return stats, nil
}

// ToolUsageStats holds aggregated usage statistics for an AI tool.
type ToolUsageStats struct {
	TotalTokens    int64 `json:"total_tokens"`
	TotalCostCents int64 `json:"total_cost_cents"`
	TotalCalls     int64 `json:"total_calls"`
	UniqueUsers    int64 `json:"unique_users"`
}

// ListToolUsage returns recent usage records for a tool.
func (r *ToolRegistry) ListToolUsage(ctx context.Context, toolID pgtype.UUID, limit, offset int32) ([]AIToolUsage, error) {
	rows, err := gen.New(r.db.Reader).ListAIToolUsage(ctx, gen.ListAIToolUsageParams{
		ToolID: toolID,
		Lim:    limit,
		Off:    offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing tool usage: %w", err)
	}

	usage := make([]AIToolUsage, 0, len(rows))
	for _, row := range rows {
		usage = append(usage, AIToolUsage{
			ID:         row.ID,
			ToolID:     row.ToolID,
			UserID:     aiToolUserIDPtr(row.UserID),
			TokensUsed: row.TokensUsed,
			CostCents:  row.CostCents,
			CreatedAt:  row.CreatedAt,
		})
	}

	return usage, nil
}

// AllToolUsageStats holds per-tool aggregated usage for the admin dashboard.
type AllToolUsageStats struct {
	ToolID       string `json:"tool_id"`
	ToolName     string `json:"tool_name"`
	Invocations  int64  `json:"invocations"`
	TokensUsed   int64  `json:"tokens_used"`
	TotalCostUSD int64  `json:"total_cost_usd"`
}

// GetAllToolUsageStats returns per-tool usage aggregated across all tools for
// a platform within the given period. Used by the admin /ai usage tab when no
// specific tool_id is selected.
func (r *ToolRegistry) GetAllToolUsageStats(ctx context.Context, since time.Time) ([]AllToolUsageStats, error) {
	rows, err := gen.New(r.db.Reader).GetAllAIToolUsageStats(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("fetching all tool usage stats: %w", err)
	}

	stats := make([]AllToolUsageStats, 0, len(rows))
	for _, row := range rows {
		stats = append(stats, AllToolUsageStats{
			ToolID:       row.ToolID,
			ToolName:     row.Name,
			Invocations:  row.Invocations,
			TokensUsed:   row.TokensUsed,
			TotalCostUSD: row.TotalCostCents / 100,
		})
	}

	return stats, nil
}

// RecordUsage records a single usage event for an AI tool.
func (r *ToolRegistry) RecordUsage(ctx context.Context, toolID pgtype.UUID, userID *pgtype.UUID, tokensUsed, costCents int32) (pgtype.UUID, error) {
	var uid pgtype.UUID
	if userID != nil {
		uid = *userID
	}

	id, err := gen.New(r.db.Writer).InsertAIToolUsageReturning(ctx, gen.InsertAIToolUsageReturningParams{
		ToolID:     toolID,
		UserID:     uid,
		TokensUsed: tokensUsed,
		CostCents:  costCents,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("recording tool usage: %w", err)
	}

	return id, nil
}

// EnsureTool registers a tool if it doesn't already exist for the platform.
// Returns the tool ID (newly created or existing).
func (r *ToolRegistry) EnsureTool(ctx context.Context, tool ToolDefinition) (pgtype.UUID, error) {
	var id pgtype.UUID

	id, err := gen.New(r.db.Writer).EnsureAITool(ctx, gen.EnsureAIToolParams{
		Name:               tool.Name,
		Description:        tool.Description,
		Category:           tool.Category,
		Config:             tool.Config,
		IsEnabled:          tool.IsEnabled,
		RequiredPermission: &tool.RequiredPermission,
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("ensuring ai tool: %w", err)
	}

	return id, nil
}

// ToolDefinition is the input for creating or ensuring a tool exists.
type ToolDefinition struct {
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	Category           string          `json:"category"`
	Config             json.RawMessage `json:"config,omitempty"`
	IsEnabled          bool            `json:"is_enabled"`
	RequiredPermission string          `json:"required_permission,omitempty"`
}
