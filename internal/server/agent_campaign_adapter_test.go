package server

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/campaign"
	errpkg "github.com/jedafe/japa/internal/errors"
)

func TestTranslateCampaignToolErrorPinsStableToolErrorMappings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		err    error
		target error
	}{
		{"feature disabled", campaign.ErrDisabled, errpkg.ErrFeatureDisabled},
		{"invalid execution mode", campaign.ErrInvalidExecutionMode, ai.ErrCampaignInvalidExecutionMode},
		{"duplicate persona", campaign.ErrDuplicatePersona, ai.ErrCampaignDuplicatePersona},
		{"invalid persona", campaign.ErrInvalidPersona, ai.ErrCampaignInvalidPersona},
		{"invalid target space", campaign.ErrInvalidTargetSpace, ai.ErrCampaignInvalidTargetSpace},
		{"invalid target table", campaign.ErrInvalidTargetTable, ai.ErrCampaignInvalidTargetTable},
		{"review mismatch", campaign.ErrCampaignReviewMismatch, ai.ErrCampaignReviewMismatch},
		{"target mismatch", campaign.ErrCampaignTargetMismatch, ai.ErrCampaignTargetMismatch},
		{"invalid content type", campaign.ErrInvalidContentType, ai.ErrCampaignInvalidContentType},
		{"persona pool too small", campaign.ErrPersonaPoolTooSmall, ai.ErrCampaignPersonaPoolTooSmall},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("adapter boundary: %w", tc.err)
			got := translateCampaignToolError(wrapped)
			if !errors.Is(got, tc.target) {
				t.Fatalf("translateCampaignToolError(%v) must expose %v, got %v", tc.err, tc.target, got)
			}
			if !errors.Is(got, tc.err) {
				t.Fatalf("translateCampaignToolError(%v) must preserve the domain sentinel, got %v", tc.err, got)
			}
		})
	}
}

func TestTranslateCampaignToolErrorPassesThroughUnmappedErrors(t *testing.T) {
	t.Parallel()

	err := errors.New("database unavailable")
	if got := translateCampaignToolError(err); !errors.Is(got, err) {
		t.Fatalf("unmapped errors must pass through unchanged, got %v", got)
	}
}
