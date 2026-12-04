package credentialchecker

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/guideprop"
)

// propagationSpec is the credential checker's editorial propagation
// contract (guide-tool-binding.md). pathway_steps never propagates after
// provisioning (rule 1); profession/issuing/destination are natural-key
// identity; pathway_id is the link mirror. cost_estimate (editorial key)
// propagates into the cost_estimate_usd typed column.
var propagationSpec = guideprop.Spec{
	GroupSlug:  "guide_credential_fields",
	EntityType: "credential_pathway",
	Table:      "credential_pathways",
	Keys: []guideprop.KeyMap{
		{Key: "regulatory_body", Column: "regulatory_body"},
		{Key: "pathway_type", Column: "pathway_type"},
		{Key: "timeline_estimate", Column: "timeline_estimate"},
		{Key: "cost_estimate", Column: "cost_estimate_usd"},
		{Key: "official_application_url", Column: "official_application_url"},
	},
}

// PropagateEditorial applies editorial scalar values from a republished
// guide into the linked pathway, honoring provenance protection.
func (s *Store) PropagateEditorial(ctx context.Context, pathwayID pgtype.UUID, fieldValues []byte) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("credentialchecker: propagate editorial: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := guideprop.Propagate(ctx, tx, propagationSpec, pathwayID, fieldValues); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("credentialchecker: propagate editorial: commit: %w", err)
	}

	return nil
}
