// Package campaign implements AI Content Campaigns (Section 104).
// // types.go defines the service-level DTOs and status constants used by the
// store, planner, service, and handlers.
package campaign

import (
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// Campaign status constants.
const (
	CampaignStatusPlanning   = "planning"
	CampaignStatusPlanned    = "planned"
	CampaignStatusGenerating = "generating"
	CampaignStatusCompleted  = "completed"
	CampaignStatusFailed     = "failed"
	CampaignStatusCancelled  = "cancelled"
)

// Campaign execution mode constants.
const (
	ExecutionModeStudio   = "studio"
	ExecutionModeExternal = "external"
)

// Campaign item status constants.
const (
	ItemStatusPlanned    = "planned"
	ItemStatusQueued     = "queued"
	ItemStatusGenerating = "generating"
	ItemStatusDraftReady = "draft_ready"
	ItemStatusInReview   = "in_review"
	ItemStatusApproved   = "approved"
	ItemStatusPublished  = "published"
	ItemStatusRejected   = "rejected"
	ItemStatusFailed     = "failed"
)

// CreateCampaignInput is the service-layer payload for creating a campaign.
// IDs are strings for the API; the service converts them to pgtype.UUID.
type CreateCampaignInput struct {
	Prompt                string
	Name                  string
	ContentType           string
	Count                 int
	PersonaPool           []string
	AutoProvisionPersonas bool
	AutoAssign            bool
	TargetSpaceID         string
	TargetTags            []string
	RunImmediately        bool
}

// CreateExternalCampaignInput is the service-layer payload for importing a
// complete host-produced campaign plan. The server validates and persists it
// but performs no planning or inference (specs/2026-12-15-external-content-campaigns.md).
type CreateExternalCampaignInput struct {
	Prompt           string
	Name             string
	ContentType      string
	TargetSpaceID    string
	TargetTags       []string
	ExternalExecutor string
	Items            []CampaignItemPlan
}

// AttachExternalItemInput is the service-layer payload for attaching one
// externally produced outcome to one external campaign item.
type AttachExternalItemInput struct {
	CampaignItemID string
	Status         string
	TargetTable    string
	ContentID      string
	ReviewID       string
	ErrorMessage   string
	Retry          bool
}

// CampaignListFilter holds optional filters and pagination for ListCampaigns.
// //nolint:revive // exported: stutter naming is intentional.
type CampaignListFilter struct {
	Status string
	Limit  int32
	Offset int32
}

// Campaign is the API-facing content_campaigns row.
type Campaign struct {
	ID string `json:"id"`

	Name                  string   `json:"name"`
	Prompt                string   `json:"prompt"`
	Status                string   `json:"status"`
	ContentType           string   `json:"content_type,omitempty"`
	RequestedCount        int      `json:"requested_count"`
	PersonaPool           []string `json:"persona_pool,omitempty"`
	AutoProvisionPersonas bool     `json:"auto_provision_personas"`
	AutoAssign            bool     `json:"auto_assign"`
	TargetSpaceID         string   `json:"target_space_id,omitempty"`
	TargetTags            []string `json:"target_tags,omitempty"`
	PlanJSON              []byte   `json:"-"`
	ExecutionMode         string   `json:"execution_mode"`
	ExternalExecutor      string   `json:"external_executor,omitempty"`
	ProvisionedPersonas   int      `json:"provisioned_personas"`
	CreatedBy             string   `json:"created_by"`
	CreatedAt             string   `json:"created_at"`
	UpdatedAt             string   `json:"updated_at"`
}

// CampaignItem is the API-facing content_campaign_item row.
// //nolint:revive // exported: stutter naming is intentional.
type CampaignItem struct {
	ID            string   `json:"id"`
	CampaignID    string   `json:"campaign_id"`
	SortOrder     int      `json:"sort_order"`
	PersonaID     string   `json:"persona_id"`
	PersonaName   string   `json:"persona_name,omitempty"`
	ContentType   string   `json:"content_type"`
	TopicPrompt   string   `json:"topic_prompt"`
	Title         string   `json:"title,omitempty"`
	TargetSpaceID string   `json:"target_space_id,omitempty"`
	TargetTags    []string `json:"target_tags,omitempty"`
	Status        string   `json:"status"`
	StudioJobID   string   `json:"studio_job_id,omitempty"`
	TargetTable   string   `json:"target_table,omitempty"`
	ContentID     string   `json:"content_id,omitempty"`
	ReviewID      string   `json:"review_id,omitempty"`
	ErrorMessage  string   `json:"error_message,omitempty"`
	CreatedAt     string   `json:"created_at"`
}

// CampaignItemPlan is a single item in the AI-generated content plan.
// //nolint:revive // exported: stutter naming is intentional.
type CampaignItemPlan struct {
	PersonaID     string   `json:"persona_id"`
	ContentType   string   `json:"content_type"`
	Title         string   `json:"title"`
	TopicPrompt   string   `json:"topic_prompt"`
	TargetSpaceID string   `json:"target_space_id,omitempty"`
	TargetTags    []string `json:"target_tags,omitempty"`
}

// PersonaSpec is a proposed new AI persona generated by the planner.
// ActivityPolicy is optional; the persona provisioning layer applies defaults
// when it is empty.
type PersonaSpec struct {
	Name           string         `json:"name"`
	Slug           string         `json:"slug"`
	Tagline        string         `json:"tagline,omitempty"`
	VoicePrompt    string         `json:"voice_prompt"`
	ActivityPolicy map[string]any `json:"activity_policy,omitempty"`
}

// CampaignPlanResult is the output of Planner.PlanContent.
// NewPersonas is populated by PlanPersonas and included here for the response
// envelope; PlanContent itself only returns Items.
// //nolint:revive // exported: stutter naming is intentional.
type CampaignPlanResult struct {
	NewPersonas      []PersonaSpec      `json:"new_personas,omitempty"`
	Items            []CampaignItemPlan `json:"items"`
	ExternalExecutor string             `json:"external_executor,omitempty"`
}

// campaignFromGen converts a generated ContentCampaign row to the API DTO.
func campaignFromGen(c gen.ContentCampaign) Campaign {
	camp := Campaign{
		ID: c.ID.String(),

		Name:                  c.Name,
		Prompt:                c.Prompt,
		Status:                c.Status,
		RequestedCount:        int(c.RequestedCount),
		AutoProvisionPersonas: c.AutoProvisionPersonas,
		AutoAssign:            c.AutoAssign,
		TargetTags:            c.TargetTags,
		PlanJSON:              c.PlanJson,
		ExecutionMode:         c.ExecutionMode,
		ProvisionedPersonas:   countNewPersonas(c.PlanJson),
		CreatedBy:             c.CreatedBy.String(),
		CreatedAt:             formatTimestamp(c.CreatedAt),
		UpdatedAt:             formatTimestamp(c.UpdatedAt),
	}
	if c.ContentType != nil {
		camp.ContentType = *c.ContentType
	}

	if c.PersonaPool != nil {
		camp.PersonaPool = make([]string, 0, len(c.PersonaPool))

		for _, p := range c.PersonaPool {
			if p.Valid {
				camp.PersonaPool = append(camp.PersonaPool, p.String())
			}
		}
	}

	if c.TargetSpaceID.Valid {
		camp.TargetSpaceID = c.TargetSpaceID.String()
	}

	if c.ExternalExecutor != nil {
		camp.ExternalExecutor = *c.ExternalExecutor
	}

	return camp
}

// countNewPersonas extracts the number of auto-provisioned personas from the
// stored plan_json. Errors are silently ignored so a malformed plan_json does
// not break list/get responses.
func countNewPersonas(planJSON []byte) int {
	if len(planJSON) == 0 {
		return 0
	}

	var plan CampaignPlanResult
	if err := json.Unmarshal(planJSON, &plan); err != nil {
		return 0
	}

	return len(plan.NewPersonas)
}

// campaignItemFromGen converts a generated ContentCampaignItem row to the API DTO.
func campaignItemFromGen(i gen.ContentCampaignItem, personaNames map[string]string) CampaignItem {
	item := CampaignItem{
		ID:          i.ID.String(),
		CampaignID:  i.CampaignID.String(),
		SortOrder:   int(i.SortOrder),
		PersonaID:   i.PersonaID.String(),
		ContentType: i.ContentType,
		TopicPrompt: i.TopicPrompt,
		TargetTags:  i.TargetTags,
		Status:      i.Status,
		CreatedAt:   formatTimestamp(i.CreatedAt),
	}
	if name, ok := personaNames[i.PersonaID.String()]; ok {
		item.PersonaName = name
	}

	if i.Title != nil {
		item.Title = *i.Title
	}

	if i.TargetSpaceID.Valid {
		item.TargetSpaceID = i.TargetSpaceID.String()
	}

	if i.StudioJobID.Valid {
		item.StudioJobID = i.StudioJobID.String()
	}

	if i.TargetTable != nil {
		item.TargetTable = *i.TargetTable
	}

	if i.ContentID.Valid {
		item.ContentID = i.ContentID.String()
	}

	if i.ReviewID.Valid {
		item.ReviewID = i.ReviewID.String()
	}

	if i.ErrorMessage != nil {
		item.ErrorMessage = *i.ErrorMessage
	}

	return item
}

func formatTimestamp(ts pgtype.Timestamptz) string {
	if !ts.Valid {
		return ""
	}

	return ts.Time.UTC().Format(time.RFC3339)
}
