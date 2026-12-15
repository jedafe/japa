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
	runResult      CampaignRunResult
	runErr         error
	lastRunID      pgtype.UUID
	runCalled      bool
	listResult     CampaignListResult
	listErr        error
	lastListStatus string
	lastListLimit  int
	lastListOffset int
	detailResult   CampaignDetailResult
	detailErr      error
	lastDetailID   pgtype.UUID
	externalResult CampaignExternalCreateResult
	externalErr    error
	externalInput  CampaignExternalCreateInput
	externalCalled bool
	attachResult   CampaignExternalAttachResult
	attachErr      error
	attachInput    CampaignExternalAttachInput
	attachCalled   bool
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

func (s *stubCampaignService) ListCampaigns(ctx context.Context, userID pgtype.UUID, status string, limit, offset int) (CampaignListResult, error) {
	s.lastListStatus = status
	s.lastListLimit = limit
	s.lastListOffset = offset
	return s.listResult, s.listErr
}

func (s *stubCampaignService) GetCampaign(ctx context.Context, userID, campaignID pgtype.UUID) (CampaignDetailResult, error) {
	s.lastDetailID = campaignID
	return s.detailResult, s.detailErr
}

func (s *stubCampaignService) CreateExternalCampaign(ctx context.Context, userID pgtype.UUID, in CampaignExternalCreateInput) (CampaignExternalCreateResult, error) {
	s.externalCalled = true
	s.externalInput = in
	return s.externalResult, s.externalErr
}

func (s *stubCampaignService) AttachExternalCampaignItem(ctx context.Context, userID pgtype.UUID, in CampaignExternalAttachInput) (CampaignExternalAttachResult, error) {
	s.attachCalled = true
	s.attachInput = in
	return s.attachResult, s.attachErr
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

func TestContentCampaignListHandlerClampsLimitAndPassesFilters(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{listResult: CampaignListResult{Total: 3}}
	handler := ContentCampaignListHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		"status": "generating",
		"limit":  500,
		"offset": 10,
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("expected success, got %s: %s", res.Status, res.Content)
	}
	if stub.lastListStatus != "generating" || stub.lastListLimit != 100 || stub.lastListOffset != 10 {
		t.Fatalf("unexpected service pagination/filter: %+v", stub)
	}
}

func TestContentCampaignGetHandlerInvalidUUID(t *testing.T) {
	t.Parallel()

	handler := ContentCampaignGetHandler(&ToolDeps{Campaign: &stubCampaignService{}})
	res, err := handler(context.Background(), runToolArgs(t, map[string]string{"campaign_id": "bad"}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "invalid_campaign_id" {
		t.Fatalf("expected invalid_campaign_id, got %q", got)
	}
}

func TestContentCampaignCreateExternalHandlerSuccess(t *testing.T) {
	t.Parallel()

	itemID := "00000000-0000-0000-0000-000000000123"
	stub := &stubCampaignService{externalResult: CampaignExternalCreateResult{
		CampaignID:     "00000000-0000-0000-0000-000000000456",
		Status:         "generating",
		ExecutionMode:  "external",
		RequestedCount: 1,
		Items:          []CampaignItemDetail{{ID: itemID, Status: "planned"}},
	}}
	handler := ContentCampaignCreateExternalHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		"prompt":            "write one guide",
		"external_executor": "japa-publisher/test",
		"items": []map[string]any{{
			"persona_id":   "00000000-0000-0000-0000-000000000777",
			"content_type": "blog_post",
			"topic_prompt": "grounded angle",
		}},
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess || !strings.Contains(res.Content, itemID) {
		t.Fatalf("expected successful import carrying item id, got %s: %s", res.Status, res.Content)
	}
	if !stub.externalCalled || len(stub.externalInput.Items) != 1 {
		t.Fatalf("service did not receive the external plan: %+v", stub.externalInput)
	}
}

func TestContentCampaignCreateExternalHandlerMapsDuplicatePersona(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{externalErr: ErrCampaignDuplicatePersona}
	handler := ContentCampaignCreateExternalHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		"prompt": "x",
		"items": []map[string]any{{
			"persona_id": "00000000-0000-0000-0000-000000000777", "content_type": "blog_post", "topic_prompt": "x",
		}},
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "duplicate_persona" {
		t.Fatalf("expected duplicate_persona, got %q", got)
	}
}

func TestContentCampaignAttachExternalHandlerSuccess(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{attachResult: CampaignExternalAttachResult{Item: CampaignItemDetail{
		ID: "00000000-0000-0000-0000-000000000123", Status: "in_review", TargetTable: "contents",
	}}}
	handler := ContentCampaignAttachExternalHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{
		"campaign_item_id": "00000000-0000-0000-0000-000000000123",
		"status":           "in_review",
		"content_id":       "00000000-0000-0000-0000-000000000456",
		"review_id":        "00000000-0000-0000-0000-000000000789",
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("expected success, got %s: %s", res.Status, res.Content)
	}
	if !stub.attachCalled || stub.attachInput.Status != "in_review" || stub.attachInput.ReviewID == "" {
		t.Fatalf("service did not receive attachment payload: %+v", stub.attachInput)
	}
}

func TestContentCampaignAttachExternalHandlerMapsReviewMismatch(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{attachErr: ErrCampaignReviewMismatch}
	handler := ContentCampaignAttachExternalHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{
		"campaign_item_id": "00000000-0000-0000-0000-000000000123",
		"status":           "in_review",
		"content_id":       "00000000-0000-0000-0000-000000000456",
		"review_id":        "00000000-0000-0000-0000-000000000789",
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "campaign_review_mismatch" {
		t.Fatalf("expected campaign_review_mismatch, got %q", got)
	}
}

func TestContentCampaignAttachExternalHandlerMapsInvalidTargetTable(t *testing.T) {
	t.Parallel()

	stub := &stubCampaignService{attachErr: ErrCampaignInvalidTargetTable}
	handler := ContentCampaignAttachExternalHandler(&ToolDeps{Campaign: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]string{
		"campaign_item_id": "00000000-0000-0000-0000-000000000123",
		"status":           "draft_ready",
		"target_table":     "Bad Table",
		"content_id":       "00000000-0000-0000-0000-000000000456",
	}), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got := toolErrorCode(t, res); got != "invalid_target_table" {
		t.Fatalf("expected invalid_target_table, got %q", got)
	}
}
