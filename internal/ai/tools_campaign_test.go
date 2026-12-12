// Package ai — tools_campaign_test.go tests the content.campaign.run agent
// tool handler (§104, 2026-12-12 amendment).
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// stubCampaignService implements CampaignService for handler tests.
type stubCampaignService struct {
	runResult CampaignRunResult
	runErr    error
	lastRunID pgtype.UUID
	runCalled bool
}

func (s *stubCampaignService) CreateCampaign(ctx context.Context, userID pgtype.UUID, in CampaignCreateInput) (CampaignCreateResult, error) {
	return CampaignCreateResult{}, errors.New("not implemented in stub")
}

func (s *stubCampaignService) RunCampaign(ctx context.Context, userID, campaignID pgtype.UUID) (CampaignRunResult, error) {
	s.runCalled = true
	s.lastRunID = campaignID

	if s.runErr != nil {
		return CampaignRunResult{}, s.runErr
	}

	return s.runResult, nil
}

func mustScanUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		t.Fatalf("scan uuid: %v", err)
	}

	return id
}

func runToolArgs(t *testing.T, v any) json.RawMessage {
	t.Helper()

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	return b
}

func toolErrorCode(t *testing.T, res *ToolResult) string {
	t.Helper()

	var payload map[string]string
	if err := json.Unmarshal([]byte(res.Content), &payload); err != nil {
		t.Fatalf("error result must be JSON, got %q", res.Content)
	}

	return payload["code"]
}

func TestContentCampaignRunHandler_Success(t *testing.T) {
	t.Parallel()

	campaignID := mustScanUUID(t, "00000000-0000-0000-0000-0000000000aa")
	batchID := "00000000-0000-0000-0000-0000000000bb"
	stub := &stubCampaignService{
		runResult: CampaignRunResult{
			CampaignID: campaignID.String(),
			Status:     "generating",
			BatchID:    batchID,
			JobCount:   7,
		},
	}
	deps := &ToolDeps{Campaign: stub}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": campaignID.String()}), mustScanUUID(t, "00000000-0000-0000-0000-000000000099"))
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("expected success, got %s: %s", res.Status, res.Content)
	}
	if !stub.runCalled || stub.lastRunID != campaignID {
		t.Fatal("service must be called with the parsed campaign UUID")
	}
	if !strings.Contains(res.Content, batchID) || !strings.Contains(res.Content, `"job_count":7`) {
		t.Fatalf("result must carry the dispatch summary, got %s", res.Content)
	}
}

func TestContentCampaignRunHandler_MissingID(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Campaign: &stubCampaignService{}}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "missing_campaign_id" {
		t.Fatalf("expected missing_campaign_id, got %q", got)
	}
}

func TestContentCampaignRunHandler_InvalidUUID(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Campaign: &stubCampaignService{}}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": "not-a-uuid"}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "invalid_campaign_id" {
		t.Fatalf("expected invalid_campaign_id, got %q", got)
	}
}

func TestContentCampaignRunHandler_StatusConflictMapping(t *testing.T) {
	t.Parallel()

	// The service reports a repeated/concurrent run with the shared status
	// sentinel — the agent-facing code must match the REST taxonomy.
	stub := &stubCampaignService{
		runErr: fmt.Errorf("campaign: %w: campaign must be planned to run (current: generating)", errpkg.ErrInvalidStatusTransition),
	}
	deps := &ToolDeps{Campaign: stub}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": "00000000-0000-0000-0000-0000000000aa"}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "invalid_status_transition" {
		t.Fatalf("expected invalid_status_transition, got %q", got)
	}
}

func TestContentCampaignRunHandler_GenericFailure(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{runErr: errors.New("studio unavailable")}
	deps := &ToolDeps{Campaign: stub}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": "00000000-0000-0000-0000-0000000000aa"}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "campaign_run_failed" {
		t.Fatalf("expected campaign_run_failed, got %q", got)
	}
}

func TestContentCampaignRunHandler_NilDeps(t *testing.T) {
	t.Parallel()

	handler := ContentCampaignRunHandler(nil)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": "00000000-0000-0000-0000-0000000000aa"}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler returned go error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "campaign_not_configured" {
		t.Fatalf("expected campaign_not_configured, got %q", got)
	}
}

func TestContentCampaignRunHandler_FeatureDisabled(t *testing.T) {
	t.Parallel()

	campaignID := mustScanUUID(t, "880e8400-e29b-41d4-a716-446655440000")
	stub := &stubCampaignService{
		runErr: fmt.Errorf("campaign: %w", errpkg.ErrFeatureDisabled),
	}
	deps := &ToolDeps{Campaign: stub}
	handler := ContentCampaignRunHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{
		"campaign_id": campaignID.String(),
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if code := toolErrorCode(t, res); code != "campaign_disabled" {
		t.Fatalf("expected campaign_disabled machine code, got %q", code)
	}
}
