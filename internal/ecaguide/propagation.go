package ecaguide

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/guideprop"
)

// propagationSpec is the ECA tool's editorial propagation contract
// (guide-tool-binding.md). pathway_steps is deliberately absent — it
// never propagates after provisioning (rule 1). Identity keys (provider,
// destination_country, purpose, guide_id) are natural-key/ownership
// fields, not propagatable scalars.
var propagationSpec = guideprop.Spec{
	GroupSlug:  "guide_eca_fields",
	EntityType: "eca_guide",
	Table:      "eca_guides",
	Keys: []guideprop.KeyMap{
		{Key: "fee_estimate", Column: "fee_estimate"},
		{Key: "currency", Column: "currency"},
		{Key: "timeline_estimate", Column: "timeline_estimate"},
		{Key: "documents_required", Column: "documents_required", Kind: guideprop.KindMultiline},
		{Key: "accepted_for", Column: "accepted_for", Kind: guideprop.KindMultiline},
		{Key: "official_url", Column: "official_url"},
	},
}

// PropagateEditorial applies editorial scalar values from a republished
// guide into the linked entity, honoring provenance protection. Best-effort
// by contract of the publish hook — atomic per entity (one tx), errors
// surface to the hook caller which logs them.
func (s *Store) PropagateEditorial(ctx context.Context, guideID pgtype.UUID, fieldValues []byte) error {
	tx, err := s.pool.Writer.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ecaguide: propagate editorial: begin tx: %w", err)
	}

	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := guideprop.Propagate(ctx, tx, propagationSpec, guideID, fieldValues); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ecaguide: propagate editorial: commit: %w", err)
	}

	return nil
}
