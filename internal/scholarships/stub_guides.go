// Package scholarships — stub_guides.go implements the guide-stub
// invariant (spec §73): every scholarship projection carries a linked
// editorial contents wrapper. Rows without one — legacy ingestion rows
// predating the invariant — receive a draft stub built from their
// structured fields so a human or AI editor can enrich and publish it in
// Studio instead of starting from a blank page.
package scholarships

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// stubBody builds the draft wrapper body from the projection's structured
// fields — the same shape the ingestion promoter writes, sourced from the
// canonical row rather than the extraction.
func stubBody(row gen.ListScholarshipsWithoutGuideRow) string {
	var b strings.Builder

	if row.Title != "" {
		b.WriteString(row.Title)
		b.WriteString("\n\n")
	}

	if row.Description != nil && *row.Description != "" {
		b.WriteString(*row.Description)
		b.WriteString("\n\n")
	}

	writeStubField(&b, "Country", row.Country)

	if row.University != nil {
		writeStubField(&b, "Host institution", *row.University)
	}

	if row.DegreeLevel != nil {
		writeStubField(&b, "Level", *row.DegreeLevel)
	}

	if row.Deadline.Valid {
		writeStubField(&b, "Deadline", row.Deadline.Time.Format("2006-01-02"))
	}

	if len(row.EligibleCountries) > 0 {
		writeStubField(&b, "Eligible countries", strings.Join(row.EligibleCountries, ", "))
	}

	if row.ApplicationUrl != nil && *row.ApplicationUrl != "" {
		b.WriteString("Apply at: ")
		b.WriteString(*row.ApplicationUrl)
		b.WriteString("\n")
	}

	return strings.TrimSpace(b.String())
}

func writeStubField(b *strings.Builder, label, value string) {
	if value == "" {
		return
	}

	b.WriteString(label)
	b.WriteString(": ")
	b.WriteString(value)
	b.WriteString("\n")
}

// SetStubAuthorID wires the system/persona user credited as the author of
// backfilled stub guides — the same fallback the ingestion promoter uses.
func (s *Service) SetStubAuthorID(id pgtype.UUID) { s.stubAuthorID = id }

// BackfillGuideStubs creates draft editorial wrappers for projection rows
// that lack one, in batches. Returns the number of stubs created. Idempotent:
// rows are claimed with guide_id IS NULL guards, so re-runs are no-ops once
// every projection is linked.
func (s *Service) BackfillGuideStubs(ctx context.Context, batchSize int32) (int, error) {
	if batchSize <= 0 {
		batchSize = 50
	}

	rows, err := s.store.queries.ListScholarshipsWithoutGuide(ctx, batchSize)
	if err != nil {
		return 0, fmt.Errorf("scholarships: list guideless rows: %w", err)
	}

	created := 0

	for _, row := range rows {
		if err := s.createGuideStub(ctx, row); err != nil {
			return created, fmt.Errorf("scholarships: backfill stub for %s: %w", row.ID.String(), err)
		}

		created++
	}

	return created, nil
}

// createGuideStub inserts the draft contents row and links it to the
// projection atomically. The draft fails every public-visibility gate
// (status != 'published'), so finder/detail/sitemap behavior is unchanged
// until an editor publishes.
func (s *Service) createGuideStub(ctx context.Context, row gen.ListScholarshipsWithoutGuideRow) error {
	body := stubBody(row)

	slugBase := content.Slugify(row.Title)
	if slugBase == "" || slugBase == "untitled" {
		slugBase = row.Slug
	}

	hash := content.ComputeContentHash(body)
	guideCategory := "scholarship"
	canonicalURL := row.SourceUrl

	return db.WithTx(ctx, s.store.pool.Writer, func(q *gen.Queries) error {
		slug, err := ensureUniqueContentSlug(ctx, q, slugBase)
		if err != nil {
			return err
		}

		contentRow, err := q.CreateContent(ctx, gen.CreateContentParams{
			AuthorID:        s.stubAuthorID,
			ContentType:     "guide",
			Title:           row.Title,
			Slug:            slug,
			Body:            body,
			BodyHtml:        "<p>" + body + "</p>",
			FieldValues:     []byte("{}"),
			ContentHash:     &hash,
			GeoSpaceID:      row.CountrySpaceID,
			CanonicalUrl:    &canonicalURL,
			Status:          "draft",
			Visibility:      "public",
			SeoIndexable:    false,
			ReadTimeMinutes: content.ComputeReadTime(body),
			GuideCategory:   &guideCategory,
			AiGenerated:     true,
			AiGeneratedAt:   pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
			IntelRecordID:   row.IntelRecordID,
		})
		if err != nil {
			return fmt.Errorf("create stub content: %w", err)
		}

		if err := q.SetScholarshipGuideID(ctx, gen.SetScholarshipGuideIDParams{
			ID:      row.ID,
			GuideID: contentRow.ID,
		}); err != nil {
			return fmt.Errorf("link stub guide: %w", err)
		}

		return nil
	})
}

// ensureUniqueContentSlug deduplicates a contents slug with numeric suffixes,
// mirroring the ingestion promoter's loop.
func ensureUniqueContentSlug(ctx context.Context, q *gen.Queries, base string) (string, error) {
	if base == "" {
		return "", fmt.Errorf("scholarships: cannot mint slug from empty base")
	}

	for i := 0; i < 100; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i+1)
		}

		exists, err := q.ContentSlugExists(ctx, candidate)
		if err != nil {
			return "", fmt.Errorf("check slug %q: %w", candidate, err)
		}

		if !exists {
			return candidate, nil
		}
	}

	return "", fmt.Errorf("scholarships: no unique slug after 100 attempts for %q", base)
}
