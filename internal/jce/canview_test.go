package jce

// Regression coverage for the members-visibility mirror divergence:
// canViewJCEComparison mirrors canAccessJCEComparison in
// internal/comparison/jce_handlers.go — a members published detailed
// comparison is visible to any authenticated user, not just the owner.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/comparison"
	"github.com/jedafe/japa/internal/db/gen"
)

func cmpFixture(status, visibility, depth string, authorID pgtype.UUID) comparison.JCEComparison {
	var cmp comparison.JCEComparison
	cmp.Content.Status = status
	cmp.Content.Visibility = visibility
	cmp.Content.AuthorID = authorID
	cmp.Metadata = gen.ComparisonContentMetadatum{Depth: depth}
	return cmp
}

func uuidFromGoogle(id uuid.UUID) pgtype.UUID {
	var out pgtype.UUID
	out.Bytes = id
	out.Valid = true
	return out
}

func TestCanViewJCEComparison_MembersAudience(t *testing.T) {
	svc := &Service{}
	ctx := context.Background()

	owner := uuidFromGoogle(uuid.New())
	viewer := uuidFromGoogle(uuid.New())

	cases := []struct {
		name                       string
		status, visibility, depth  string
		viewer                     pgtype.UUID
		want                       bool
	}{
		{"members detailed non-owner member", "published", "members", "detailed", viewer, true},
		{"members detailed owner", "published", "members", "detailed", owner, true},
		{"members detailed anonymous", "published", "members", "detailed", pgtype.UUID{}, false},
		{"public detailed member", "published", "public", "detailed", viewer, true},
		{"private detailed non-owner", "published", "private", "detailed", viewer, false},
		{"private detailed owner", "published", "private", "detailed", owner, true},
		{"members quick non-owner", "published", "members", "quick", viewer, false},
		{"members draft non-owner", "draft", "members", "detailed", viewer, false},
	}

	for _, tc := range cases {
		cmp := cmpFixture(tc.status, tc.visibility, tc.depth, owner)
		if got := svc.canViewJCEComparison(ctx, cmp, tc.viewer); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
