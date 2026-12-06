// Package search — scholarship_searcher.go implements the scholarships
// searcher port using the scholarships index. When wired into the
// scholarships service, finder ?q= queries use the search engine (typo
// tolerance, ranking) instead of PostgreSQL ILIKE (§73, ADR-112).
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// ScholarshipSearchAdapter searches the scholarships index and returns
// matching projection IDs for subsequent PostgreSQL enrichment.
type ScholarshipSearchAdapter struct {
	engine Engine
}

// NewScholarshipSearchAdapter creates a ScholarshipSearchAdapter from a
// search engine. Pass nil to create a no-op adapter (errors, so callers
// fall back to SQL search).
func NewScholarshipSearchAdapter(engine Engine) *ScholarshipSearchAdapter {
	return &ScholarshipSearchAdapter{engine: engine}
}

// SearchScholarshipIDs searches the scholarships index for projections
// matching the query text and returns the matching scholarship IDs in
// engine-ranked order.
func (a *ScholarshipSearchAdapter) SearchScholarshipIDs(ctx context.Context, query string, limit int) ([]pgtype.UUID, error) {
	if a.engine == nil {
		return nil, errors.New("search engine not configured")
	}

	if query == "" {
		return []pgtype.UUID{}, nil
	}

	if limit <= 0 {
		limit = 100
	}

	resp, err := a.engine.Search(ctx, IndexScholarships, Query{
		IndexUID: IndexScholarships,
		Text:     query,
		Limit:    limit,
	})
	if err != nil {
		return nil, fmt.Errorf("scholarship search: %w", err)
	}

	ids := make([]pgtype.UUID, 0, len(resp.Hits))

	for _, hit := range resp.Hits {
		rawID, ok := hit["id"]
		if !ok {
			continue
		}

		var idStr string
		if err := json.Unmarshal(rawID, &idStr); err != nil {
			continue
		}

		id, err := uuid.Parse(idStr)
		if err != nil {
			continue
		}

		ids = append(ids, pgtype.UUID{Bytes: id, Valid: true})
	}

	return ids, nil
}
