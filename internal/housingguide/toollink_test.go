package housingguide

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestGuideToolLinks_ForeignCategoryReturnsNil(t *testing.T) {
	s := &Service{}
	links, err := s.GuideToolLinks(context.Background(), pgtype.UUID{}, "attestation", nil)
	if err != nil || links != nil {
		t.Fatalf("foreign category: links=%v err=%v", links, err)
	}
}
