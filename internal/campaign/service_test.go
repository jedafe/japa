// Package campaign — service_test.go validates service-level validation and
// planning helpers.
package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/studio"
)

func TestValidatePlan_Success(t *testing.T) {
	s := &Service{}
	plan := CampaignPlanResult{
		Items: []CampaignItemPlan{
			{PersonaID: "p1", ContentType: "blog", Title: "A", TopicPrompt: "write a"},
			{PersonaID: "p2", ContentType: "story", Title: "B", TopicPrompt: "write b"},
		},
	}
	pool := []personaSummary{{ID: "p1"}, {ID: "p2"}}
	allowed := []string{"blog", "story"}

	if err := s.validatePlan(plan, 2, pool, allowed); err != nil {
		t.Fatalf("validatePlan failed: %v", err)
	}
}

func TestValidatePlan_WrongCount(t *testing.T) {
	s := &Service{}
	plan := CampaignPlanResult{Items: []CampaignItemPlan{{PersonaID: "p1", ContentType: "blog", TopicPrompt: "x"}}}
	pool := []personaSummary{{ID: "p1"}}
	allowed := []string{"blog"}

	err := s.validatePlan(plan, 2, pool, allowed)
	if err == nil || !errors.Is(err, errpkg.ErrInvalid) {
		t.Fatalf("expected invalid error, got: %v", err)
	}
}

func TestValidatePlan_DuplicatePersona(t *testing.T) {
	s := &Service{}
	plan := CampaignPlanResult{
		Items: []CampaignItemPlan{
			{PersonaID: "p1", ContentType: "blog", TopicPrompt: "a"},
			{PersonaID: "p1", ContentType: "story", TopicPrompt: "b"},
		},
	}
	pool := []personaSummary{{ID: "p1"}}
	allowed := []string{"blog", "story"}

	err := s.validatePlan(plan, 2, pool, allowed)
	if err == nil || !errors.Is(err, errpkg.ErrDuplicate) {
		t.Fatalf("expected duplicate error, got: %v", err)
	}
}

func TestValidatePlan_UnknownPersona(t *testing.T) {
	s := &Service{}
	plan := CampaignPlanResult{
		Items: []CampaignItemPlan{
			{PersonaID: "p99", ContentType: "blog", TopicPrompt: "x"},
		},
	}
	pool := []personaSummary{{ID: "p1"}}
	allowed := []string{"blog"}

	err := s.validatePlan(plan, 1, pool, allowed)
	if err == nil || !errors.Is(err, errpkg.ErrInvalid) {
		t.Fatalf("expected invalid error, got: %v", err)
	}
}

func TestValidatePlan_DisallowedContentType(t *testing.T) {
	s := &Service{}
	plan := CampaignPlanResult{
		Items: []CampaignItemPlan{
			{PersonaID: "p1", ContentType: "review", TopicPrompt: "x"},
		},
	}
	pool := []personaSummary{{ID: "p1"}}
	allowed := []string{"blog"}

	err := s.validatePlan(plan, 1, pool, allowed)
	if err == nil || !errors.Is(err, errpkg.ErrInvalid) {
		t.Fatalf("expected invalid error, got: %v", err)
	}
}

func TestValidateCount(t *testing.T) {
	s := &Service{}
	ctx := t.Context()

	tests := []struct {
		count   int
		wantErr bool
	}{
		{count: 1, wantErr: false},
		{count: 0, wantErr: true},
		{count: 101, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("count=%d", tt.count), func(t *testing.T) {
			err := s.validateCount(ctx, tt.count)
			if tt.wantErr && err == nil {
				t.Fatalf("expected error for count %d", tt.count)
			}

			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCampaignFromGen(t *testing.T) {
	var id pgtype.UUID
	_ = id.Scan("550e8400-e29b-41d4-a716-446655440000")

	c := gen.ContentCampaign{
		ID: id,

		Name:                  "Test",
		Prompt:                "prompt",
		Status:                CampaignStatusPlanned,
		RequestedCount:        2,
		AutoProvisionPersonas: true,
		AutoAssign:            true,
	}

	camp := campaignFromGen(c)
	if camp.ID != id.String() {
		t.Fatalf("unexpected ID: %s", camp.ID)
	}

	if camp.RequestedCount != 2 {
		t.Fatalf("unexpected requested count: %d", camp.RequestedCount)
	}
}

func TestCampaignFromGen_ProvisionedPersonas(t *testing.T) {
	var id pgtype.UUID
	_ = id.Scan("550e8400-e29b-41d4-a716-446655440000")

	plan := CampaignPlanResult{
		NewPersonas: []PersonaSpec{{Name: "P1"}, {Name: "P2"}},
		Items:       []CampaignItemPlan{{PersonaID: id.String(), ContentType: "blog"}},
	}
	planJSON, _ := json.Marshal(plan)

	c := gen.ContentCampaign{
		ID: id,

		Name:           "Test",
		Prompt:         "prompt",
		Status:         CampaignStatusPlanned,
		RequestedCount: 1,
		PlanJson:       planJSON,
	}

	camp := campaignFromGen(c)
	if camp.ProvisionedPersonas != 2 {
		t.Fatalf("expected 2 provisioned personas, got %d", camp.ProvisionedPersonas)
	}
}

func TestCountNewPersonas(t *testing.T) {
	if got := countNewPersonas(nil); got != 0 {
		t.Fatalf("expected 0 for nil plan_json, got %d", got)
	}

	if got := countNewPersonas([]byte(`{"error":"boom"}`)); got != 0 {
		t.Fatalf("expected 0 for error plan_json, got %d", got)
	}

	planJSON, _ := json.Marshal(CampaignPlanResult{NewPersonas: []PersonaSpec{{Name: "A"}, {Name: "B"}, {Name: "C"}}})
	if got := countNewPersonas(planJSON); got != 3 {
		t.Fatalf("expected 3 provisioned personas, got %d", got)
	}
}

func TestCampaignNameFromPrompt(t *testing.T) {
	if got := campaignNameFromPrompt("short"); got != "short" {
		t.Fatalf("expected unchanged short prompt, got %q", got)
	}

	longASCII := strings.Repeat("a", 120)
	if got := campaignNameFromPrompt(longASCII); got != strings.Repeat("a", 80) {
		t.Fatalf("expected 80 ascii runes, got %d", len(got))
	}

	longEmoji := strings.Repeat("🎉", 120)
	if got := campaignNameFromPrompt(longEmoji); len([]rune(got)) != 80 {
		t.Fatalf("expected 80 emoji runes, got %d", len([]rune(got)))
	}
}

func TestValidateTargetSpace(t *testing.T) {
	validSpace := pgtype.UUID{Bytes: [16]byte{0x55, 0x0e, 0x84, 0x00, 0xe2, 0x9b, 0x41, 0xd4, 0xa7, 0x16, 0x44, 0x66, 0x55, 0x44, 0x00, 0x00}, Valid: true}
	archivedSpace := pgtype.UUID{Bytes: [16]byte{0x66, 0x0e, 0x84, 0x00, 0xe2, 0x9b, 0x41, 0xd4, 0xa7, 0x16, 0x44, 0x66, 0x55, 0x44, 0x00, 0x00}, Valid: true}
	store := &fakeSpaceStore{
		exists:   map[string]bool{validSpace.String(): true, archivedSpace.String(): true},
		statuses: map[string]string{archivedSpace.String(): "archived"},
	}
	s := &Service{store: store}

	if err := s.validateTargetSpace(t.Context(), validSpace.String()); err != nil {
		t.Fatalf("expected valid space, got: %v", err)
	}

	if err := s.validateTargetSpace(t.Context(), "not-a-uuid"); err == nil {
		t.Fatalf("expected error for invalid UUID")
	}

	if err := s.validateTargetSpace(t.Context(), "11111111-1111-1111-1111-111111111111"); err == nil {
		t.Fatalf("expected error for missing space")
	}

	// Non-active spaces are offline for ordinary members (§47 BUG-006), so a
	// campaign targeting one produces invisible content — the validation
	// boundary must reject it as a planning error.
	if err := s.validateTargetSpace(t.Context(), archivedSpace.String()); err == nil {
		t.Fatalf("expected error for archived target space")
	} else if !strings.Contains(err.Error(), "not active") {
		t.Fatalf("expected not-active error, got: %v", err)
	}
}

func TestValidatePlanTargetSpaces(t *testing.T) {
	validSpace := pgtype.UUID{Bytes: [16]byte{0x55, 0x0e, 0x84, 0x00, 0xe2, 0x9b, 0x41, 0xd4, 0xa7, 0x16, 0x44, 0x66, 0x55, 0x44, 0x00, 0x00}, Valid: true}
	store := &fakeSpaceStore{exists: map[string]bool{validSpace.String(): true}}
	s := &Service{store: store}

	campaign := gen.ContentCampaign{
		TargetSpaceID: pgtype.UUID{Valid: true, Bytes: validSpace.Bytes},
	}
	items := []CampaignItemPlan{{TargetSpaceID: validSpace.String()}}

	if err := s.validatePlanTargetSpaces(t.Context(), campaign, items); err != nil {
		t.Fatalf("expected valid target spaces, got: %v", err)
	}

	items = []CampaignItemPlan{{TargetSpaceID: "not-a-uuid"}}
	if err := s.validatePlanTargetSpaces(t.Context(), gen.ContentCampaign{}, items); err == nil {
		t.Fatalf("expected error for invalid item target space")
	}

	items = []CampaignItemPlan{{TargetSpaceID: "11111111-1111-1111-1111-111111111111"}}
	if err := s.validatePlanTargetSpaces(t.Context(), gen.ContentCampaign{}, items); err == nil {
		t.Fatalf("expected error for missing item target space")
	}
}

func TestCampaignItemFromGen(t *testing.T) {
	var id pgtype.UUID
	_ = id.Scan("550e8400-e29b-41d4-a716-446655440000")

	i := gen.ContentCampaignItem{
		ID:          id,
		CampaignID:  id,
		PersonaID:   id,
		ContentType: "blog",
		TopicPrompt: "write",
		Status:      ItemStatusPlanned,
	}

	item := campaignItemFromGen(i, map[string]string{id.String(): "Persona A"})
	if item.PersonaName != "Persona A" {
		t.Fatalf("unexpected persona name: %s", item.PersonaName)
	}
}

// fakeSpaceStore is a test double that only implements SpaceStatus.
type fakeSpaceStore struct {
	storer
	exists   map[string]bool
	statuses map[string]string
}

func (f *fakeSpaceStore) SpaceStatus(ctx context.Context, id pgtype.UUID) (string, bool, error) {
	if !f.exists[id.String()] {
		return "", false, nil
	}
	if s, ok := f.statuses[id.String()]; ok {
		return s, true, nil
	}
	return "active", true, nil
}

// fakeReviewSyncStore is a test double that supports the review lifecycle hooks.
type fakeReviewSyncStore struct {
	storer
	item       gen.ContentCampaignItem
	lastStatus string
}

func (f *fakeReviewSyncStore) GetCampaignItemByReviewID(ctx context.Context, reviewID pgtype.UUID) (gen.ContentCampaignItem, error) {
	if f.item.ReviewID == reviewID {
		return f.item, nil
	}

	return gen.ContentCampaignItem{}, pgx.ErrNoRows
}

func (f *fakeReviewSyncStore) UpdateCampaignItem(ctx context.Context, params gen.UpdateContentCampaignItemParams) (gen.ContentCampaignItem, error) {
	f.lastStatus = params.Status
	f.item.Status = params.Status

	return f.item, nil
}

func (f *fakeReviewSyncStore) UpdateCampaignItemFromReview(ctx context.Context, params gen.UpdateContentCampaignItemFromReviewParams) (gen.ContentCampaignItem, error) {
	if f.item.Status != ItemStatusInReview {
		return gen.ContentCampaignItem{}, pgx.ErrNoRows
	}

	f.lastStatus = params.NewStatus
	f.item.Status = params.NewStatus

	return f.item, nil
}

func (f *fakeReviewSyncStore) GetCampaign(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return gen.ContentCampaign{ID: id, Status: CampaignStatusGenerating}, nil
}

func (f *fakeReviewSyncStore) GetCampaignStrong(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return f.GetCampaign(ctx, id)
}

func (f *fakeReviewSyncStore) ListCampaignItemsByCampaign(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return []gen.ContentCampaignItem{f.item}, nil
}

func (f *fakeReviewSyncStore) ListCampaignItemsByCampaignStrong(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return f.ListCampaignItemsByCampaign(ctx, campaignID)
}

// TransitionCampaignStatus mirrors the conditional-update semantics for the
// completion path: the transition only lands when the campaign is still in
// the expected status.
func (f *fakeReviewSyncStore) TransitionCampaignStatus(ctx context.Context, id pgtype.UUID, expectedStatus, newStatus string) (gen.ContentCampaign, error) {
	return gen.ContentCampaign{ID: id, Status: newStatus}, nil
}

func (f *fakeReviewSyncStore) UpdateCampaignStatus(ctx context.Context, id pgtype.UUID, status string, planJSON []byte) (gen.ContentCampaign, error) {
	return gen.ContentCampaign{ID: id, Status: status}, nil
}

func TestOnStudioReviewApproved(t *testing.T) {
	var id, reviewID pgtype.UUID
	_ = id.Scan("550e8400-e29b-41d4-a716-446655440000")
	_ = reviewID.Scan("660e8400-e29b-41d4-a716-446655440000")

	store := &fakeReviewSyncStore{
		item: gen.ContentCampaignItem{
			ID:         id,
			CampaignID: id,

			ReviewID: reviewID,
			Status:   ItemStatusInReview,
		},
	}
	s := &Service{store: store}

	if err := s.OnStudioReviewApproved(t.Context(), reviewID, id); err != nil {
		t.Fatalf("OnStudioReviewApproved failed: %v", err)
	}

	if store.lastStatus != ItemStatusPublished {
		t.Fatalf("expected item status %q, got %q", ItemStatusPublished, store.lastStatus)
	}
}

func TestOnStudioReviewRejected(t *testing.T) {
	var id, reviewID pgtype.UUID
	_ = id.Scan("550e8400-e29b-41d4-a716-446655440000")
	_ = reviewID.Scan("660e8400-e29b-41d4-a716-446655440000")

	store := &fakeReviewSyncStore{
		item: gen.ContentCampaignItem{
			ID:         id,
			CampaignID: id,

			ReviewID: reviewID,
			Status:   ItemStatusInReview,
		},
	}
	s := &Service{store: store}

	if err := s.OnStudioReviewRejected(t.Context(), reviewID, id); err != nil {
		t.Fatalf("OnStudioReviewRejected failed: %v", err)
	}

	if store.lastStatus != ItemStatusRejected {
		t.Fatalf("expected item status %q, got %q", ItemStatusRejected, store.lastStatus)
	}
}

// --- §104 amendments (2026-12-12): pinned content_type validation + atomic
// run transition ---

// fakeStudioContentTypes is a test double exposing only ListContentTypes.
type fakeStudioContentTypes struct {
	studioService
	types []string
}

func (f *fakeStudioContentTypes) ListContentTypes(ctx context.Context) studio.ContentTypeResponse {
	infos := make([]studio.ContentTypeInfo, 0, len(f.types))
	for _, tp := range f.types {
		infos = append(infos, studio.ContentTypeInfo{Type: tp})
	}

	return studio.ContentTypeResponse{Types: infos}
}

func TestValidateContentType(t *testing.T) {
	s := &Service{studio: &fakeStudioContentTypes{types: []string{"blog_post", "guide", "story", "discussion"}}}

	if err := s.validateContentType(t.Context(), ""); err != nil {
		t.Fatalf("empty type means mixed — must pass, got %v", err)
	}

	if err := s.validateContentType(t.Context(), "blog_post"); err != nil {
		t.Fatalf("valid studio type must pass, got %v", err)
	}

	err := s.validateContentType(t.Context(), "blog")
	if err == nil {
		t.Fatal("unknown type must fail")
	}
	if !errors.Is(err, ErrInvalidContentType) {
		t.Fatalf("expected ErrInvalidContentType, got %v", err)
	}
	if !errors.Is(err, errpkg.ErrInvalid) {
		t.Fatalf("expected errpkg.ErrInvalid in chain for 400 mapping, got %v", err)
	}
	// The message must list valid types so API/agent callers can self-correct.
	if !strings.Contains(err.Error(), "blog_post") {
		t.Fatalf("error must name valid types, got %v", err)
	}

	// A nil studio dependency skips validation rather than panicking —
	// misconfiguration surfaces at generation time, not here.
	bare := &Service{}
	if err := bare.validateContentType(t.Context(), "anything"); err != nil {
		t.Fatalf("nil studio must skip validation, got %v", err)
	}
}

// fakeRunStore is a stateful test double for RunCampaign transition semantics.
type fakeRunStore struct {
	storer
	status          string
	executionMode   string
	items           []gen.ContentCampaignItem
	transitionCalls []string
	updatedItems    int
	linkedItems     int
	linkErr         error
}

func (f *fakeRunStore) GetCampaign(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return gen.ContentCampaign{ID: id, Status: f.status, Name: "test campaign", ExecutionMode: f.executionMode}, nil
}

func (f *fakeRunStore) GetCampaignStrong(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return f.GetCampaign(ctx, id)
}

// TransitionCampaignStatus mirrors the SQL semantics: the update only lands
// when the stored status matches expectedStatus; otherwise pgx.ErrNoRows.
func (f *fakeRunStore) TransitionCampaignStatus(ctx context.Context, id pgtype.UUID, expectedStatus, newStatus string) (gen.ContentCampaign, error) {
	f.transitionCalls = append(f.transitionCalls, expectedStatus+"->"+newStatus)
	if f.status != expectedStatus {
		return gen.ContentCampaign{}, pgx.ErrNoRows
	}

	f.status = newStatus

	return gen.ContentCampaign{ID: id, Status: newStatus}, nil
}

func (f *fakeRunStore) ListCampaignItemsByCampaign(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return f.items, nil
}

func (f *fakeRunStore) ListCampaignItemsByCampaignStrong(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return f.ListCampaignItemsByCampaign(ctx, campaignID)
}

func (f *fakeRunStore) UpdateCampaignItem(ctx context.Context, params gen.UpdateContentCampaignItemParams) (gen.ContentCampaignItem, error) {
	f.updatedItems++
	return gen.ContentCampaignItem{ID: params.ID, Status: params.Status}, nil
}

func (f *fakeRunStore) LinkCampaignItemsToStudioJobs(ctx context.Context, links []ItemJobLink) error {
	if f.linkErr != nil {
		return f.linkErr
	}

	f.linkedItems += len(links)

	return nil
}

// fakeRunStudio implements the batch-creation surface with a failure toggle.
type fakeRunStudio struct {
	studioService
	batchID     pgtype.UUID
	createErr   error
	createCall  int
	cancelCalls int
}

func (f *fakeRunStudio) CancelJob(ctx context.Context, id pgtype.UUID) error {
	f.cancelCalls++
	return nil
}

func (f *fakeRunStudio) CreateBatch(ctx context.Context, createdBy pgtype.UUID, in studio.CreateBatchInput) (studio.Batch, []studio.Job, error) {
	f.createCall++
	if f.createErr != nil {
		return studio.Batch{}, nil, f.createErr
	}

	jobs := make([]studio.Job, 0, len(in.Jobs))
	for range in.Jobs {
		var jid pgtype.UUID
		_ = jid.Scan("770e8400-e29b-41d4-a716-446655440099")
		jobs = append(jobs, studio.Job{ID: jid})
	}

	return studio.Batch{ID: f.batchID}, jobs, nil
}

func runTestService(store storer, st studioService) *Service {
	return &Service{store: store, studio: st}
}

func runTestIDs() (campaignID, itemID, batchID, userID pgtype.UUID) {
	_ = campaignID.Scan("110e8400-e29b-41d4-a716-446655440001")
	_ = itemID.Scan("110e8400-e29b-41d4-a716-446655440002")
	_ = batchID.Scan("110e8400-e29b-41d4-a716-446655440003")
	_ = userID.Scan("110e8400-e29b-41d4-a716-446655440004")
	return
}

func TestRunCampaignHappyPath(t *testing.T) {
	campaignID, itemID, batchID, userID := runTestIDs()

	store := &fakeRunStore{
		status: CampaignStatusPlanned,
		items: []gen.ContentCampaignItem{
			{ID: itemID, CampaignID: campaignID, ContentType: "blog_post", TopicPrompt: "write about visas", Status: ItemStatusPlanned},
		},
	}
	st := &fakeRunStudio{batchID: batchID}
	s := runTestService(store, st)

	batch, jobs, err := s.RunCampaign(t.Context(), userID, campaignID)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if batch.ID != batchID {
		t.Fatalf("unexpected batch id %v", batch.ID)
	}
	if len(jobs) != 1 {
		t.Fatalf("expected 1 job, got %d", len(jobs))
	}
	if store.status != CampaignStatusGenerating {
		t.Fatalf("campaign must end generating, got %s", store.status)
	}
	if store.linkedItems != 1 {
		t.Fatalf("expected 1 linked item, got %d", store.linkedItems)
	}
	if len(store.transitionCalls) != 1 || store.transitionCalls[0] != "planned->generating" {
		t.Fatalf("exactly one forward transition expected, got %v", store.transitionCalls)
	}
}

func TestRunCampaignConcurrentRunRejected(t *testing.T) {
	campaignID, _, batchID, userID := runTestIDs()

	// Campaign already generating — the atomic transition matches zero rows,
	// which is exactly what a concurrent first-run winner causes.
	store := &fakeRunStore{status: CampaignStatusGenerating}
	st := &fakeRunStudio{batchID: batchID}
	s := runTestService(store, st)

	_, _, err := s.RunCampaign(t.Context(), userID, campaignID)
	if err == nil {
		t.Fatal("run on a non-planned campaign must fail")
	}
	if !errors.Is(err, errpkg.ErrInvalidStatusTransition) {
		t.Fatalf("expected ErrInvalidStatusTransition, got %v", err)
	}
	if st.createCall != 0 {
		t.Fatal("no batch may be created when the transition is lost")
	}
}

func TestRunCampaignBatchFailureRevertsToPlanned(t *testing.T) {
	campaignID, itemID, batchID, userID := runTestIDs()

	store := &fakeRunStore{
		status: CampaignStatusPlanned,
		items: []gen.ContentCampaignItem{
			{ID: itemID, CampaignID: campaignID, ContentType: "blog_post", TopicPrompt: "x", Status: ItemStatusPlanned},
		},
	}
	st := &fakeRunStudio{batchID: batchID, createErr: errors.New("studio unavailable")}
	s := runTestService(store, st)

	_, _, err := s.RunCampaign(t.Context(), userID, campaignID)
	if err == nil {
		t.Fatal("batch failure must surface")
	}
	if store.status != CampaignStatusPlanned {
		t.Fatalf("failed run must revert to planned for retryability, got %s", store.status)
	}
	if len(store.transitionCalls) != 2 ||
		store.transitionCalls[0] != "planned->generating" ||
		store.transitionCalls[1] != "generating->planned" {
		t.Fatalf("expected flip then revert, got %v", store.transitionCalls)
	}
}

func TestCreateCampaignRejectsUnknownContentType(t *testing.T) {
	store := &fakeRunStore{}
	s := NewService(store, nil, nil, &fakeStudioContentTypes{types: []string{"blog_post"}}, nil, nil)
	s.checker = enabledFeatureChecker{}

	err := func() error {
		_, _, err := s.CreateCampaign(t.Context(), pgtype.UUID{}, CreateCampaignInput{
			Prompt:      "write things",
			Count:       1,
			ContentType: "blog",
		})
		return err
	}()
	if err == nil || !errors.Is(err, ErrInvalidContentType) {
		t.Fatalf("pinned unknown type must fail at creation with ErrInvalidContentType, got %v", err)
	}
}

// enabledFeatureChecker implements FeatureChecker with every flag on.
type enabledFeatureChecker struct{}

func (enabledFeatureChecker) IsEnabled(ctx context.Context, key string) bool { return true }

// disabledFeatureChecker implements FeatureChecker with every flag off.
type disabledFeatureChecker struct{}

func (disabledFeatureChecker) IsEnabled(ctx context.Context, key string) bool { return false }

func TestRunCampaignFeatureDisabled(t *testing.T) {
	store := &fakeRunStore{
		status: CampaignStatusPlanned,
		items: []gen.ContentCampaignItem{
			{ID: pgtype.UUID{}, CampaignID: pgtype.UUID{}, ContentType: "blog_post", TopicPrompt: "x", Status: ItemStatusPlanned},
		},
	}
	st := &fakeRunStudio{batchID: pgtype.UUID{}}
	s := runTestService(store, st)
	s.checker = disabledFeatureChecker{}

	_, _, err := s.RunCampaign(t.Context(), pgtype.UUID{}, pgtype.UUID{})
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled feature must fail with ErrDisabled, got %v", err)
	}
	if len(store.transitionCalls) != 0 {
		t.Fatalf("disabled run must not touch the status machine, got %v", store.transitionCalls)
	}
	if st.createCall != 0 {
		t.Fatalf("disabled run must not create batches, got %d calls", st.createCall)
	}
}

func TestRunCampaignLinkFailureCompensates(t *testing.T) {
	campaignID := pgtype.UUID{}
	userID := pgtype.UUID{}
	batchID := pgtype.UUID{}
	itemID := pgtype.UUID{}
	_ = itemID.Scan("660e8400-e29b-41d4-a716-446655440001")

	store := &fakeRunStore{
		status:  CampaignStatusPlanned,
		linkErr: errors.New("db connection lost"),
		items: []gen.ContentCampaignItem{
			{ID: itemID, CampaignID: campaignID, ContentType: "blog_post", TopicPrompt: "x", Status: ItemStatusPlanned},
		},
	}
	st := &fakeRunStudio{batchID: batchID}
	s := runTestService(store, st)

	_, _, err := s.RunCampaign(t.Context(), userID, campaignID)
	if err == nil {
		t.Fatal("linking failure must surface — the silent per-item swallow previously wedged campaigns")
	}

	// Compensation: every created job cancelled so a retry cannot duplicate
	// generation, then the campaign reverts to planned.
	if st.cancelCalls == 0 {
		t.Fatal("linking failure must cancel the orphaned batch jobs")
	}
	if store.status != CampaignStatusPlanned {
		t.Fatalf("campaign must revert to planned, got %s", store.status)
	}
	if len(store.transitionCalls) != 2 ||
		store.transitionCalls[0] != "planned->generating" ||
		store.transitionCalls[1] != "generating->planned" {
		t.Fatalf("expected flip then revert, got %v", store.transitionCalls)
	}
	if store.linkedItems != 0 {
		t.Fatalf("no items may be linked on failure, got %d", store.linkedItems)
	}
}

// --- External campaign execution (specs/2026-12-15) ---

type fakeExternalStore struct {
	storer
	spaces          map[string]bool
	activePersonas  []gen.ListContentCampaignActivePersonasByIDsRow
	createdInput    CreateExternalCampaignInput
	createdPlan     CampaignPlanResult
	createRows      CampaignRows
	item            gen.ContentCampaignItem
	campaign        gen.ContentCampaign
	hitl            gen.GetHITLReviewRow
	persona         gen.GetAIPersonaByIDRow
	contents        gen.GetCampaignContentsTargetRow
	updateParams    gen.UpdateContentCampaignItemExternalParams
	updateCalls     int
	transitionCalls []string
}

func (f *fakeExternalStore) SpaceStatus(ctx context.Context, id pgtype.UUID) (string, bool, error) {
	if !f.spaces[id.String()] {
		return "", false, nil
	}
	return "active", true, nil
}

func (f *fakeExternalStore) ListActivePersonasByIDs(ctx context.Context, ids []pgtype.UUID) ([]gen.ListContentCampaignActivePersonasByIDsRow, error) {
	return f.activePersonas, nil
}

func (f *fakeExternalStore) CreateExternalCampaign(ctx context.Context, userID pgtype.UUID, in CreateExternalCampaignInput, plan CampaignPlanResult) (CampaignRows, error) {
	f.createdInput = in
	f.createdPlan = plan
	if f.createRows.Campaign.ID.Valid {
		return f.createRows, nil
	}

	campaignID := campaignTestUUID(1)
	campaign := gen.ContentCampaign{
		ID:             campaignID,
		Name:           in.Name,
		Prompt:         in.Prompt,
		Status:         CampaignStatusGenerating,
		RequestedCount: int32(len(in.Items)), // #nosec G115 — service caps at 100
		ExecutionMode:  ExecutionModeExternal,
	}
	items := make([]gen.ContentCampaignItem, 0, len(in.Items))
	for i, item := range in.Items {
		var personaID pgtype.UUID
		_ = personaID.Scan(item.PersonaID)
		items = append(items, gen.ContentCampaignItem{
			ID:          campaignTestUUID(byte(20 + i)),
			CampaignID:  campaignID,
			SortOrder:   int32(i), // #nosec G115 — bounded by campaign cap
			PersonaID:   personaID,
			ContentType: item.ContentType,
			TopicPrompt: item.TopicPrompt,
			Status:      ItemStatusPlanned,
		})
	}

	return CampaignRows{Campaign: campaign, Items: items}, nil
}

func (f *fakeExternalStore) GetCampaignItem(ctx context.Context, id pgtype.UUID) (gen.ContentCampaignItem, error) {
	if f.item.ID == id {
		return f.item, nil
	}
	return gen.ContentCampaignItem{}, pgx.ErrNoRows
}

func (f *fakeExternalStore) GetCampaign(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return f.campaign, nil
}

func (f *fakeExternalStore) GetCampaignStrong(ctx context.Context, id pgtype.UUID) (gen.ContentCampaign, error) {
	return f.GetCampaign(ctx, id)
}

func (f *fakeExternalStore) GetHITLReview(ctx context.Context, reviewID pgtype.UUID) (gen.GetHITLReviewRow, error) {
	if f.hitl.ID == reviewID {
		return f.hitl, nil
	}
	return gen.GetHITLReviewRow{}, pgx.ErrNoRows
}

func (f *fakeExternalStore) GetAIPersona(ctx context.Context, personaID pgtype.UUID) (gen.GetAIPersonaByIDRow, error) {
	return f.persona, nil
}

func (f *fakeExternalStore) GetContentsTarget(ctx context.Context, contentID pgtype.UUID) (gen.GetCampaignContentsTargetRow, error) {
	if f.contents.ID == contentID {
		return f.contents, nil
	}
	return gen.GetCampaignContentsTargetRow{}, pgx.ErrNoRows
}

func (f *fakeExternalStore) UpdateCampaignItemExternal(ctx context.Context, params gen.UpdateContentCampaignItemExternalParams) (gen.ContentCampaignItem, error) {
	f.updateCalls++
	f.updateParams = params
	if f.item.Status != params.ExpectedStatus {
		return gen.ContentCampaignItem{}, pgx.ErrNoRows
	}
	f.item.Status = params.NewStatus
	f.item.TargetTable = params.TargetTable
	f.item.ContentID = params.ContentID
	f.item.ReviewID = params.ReviewID
	f.item.ErrorMessage = params.ErrorMessage
	return f.item, nil
}

func (f *fakeExternalStore) ListCampaignItemsByCampaign(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return []gen.ContentCampaignItem{f.item}, nil
}

func (f *fakeExternalStore) ListCampaignItemsByCampaignStrong(ctx context.Context, campaignID pgtype.UUID) ([]gen.ContentCampaignItem, error) {
	return f.ListCampaignItemsByCampaign(ctx, campaignID)
}

func (f *fakeExternalStore) TransitionCampaignStatus(ctx context.Context, id pgtype.UUID, expectedStatus, newStatus string) (gen.ContentCampaign, error) {
	f.transitionCalls = append(f.transitionCalls, expectedStatus+"->"+newStatus)
	if f.campaign.Status != expectedStatus {
		return gen.ContentCampaign{}, pgx.ErrNoRows
	}
	f.campaign.Status = newStatus
	return f.campaign, nil
}

func campaignTestUUID(n byte) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{n, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, n}, Valid: true}
}

func externalTestService(store storer) *Service {
	s := &Service{store: store, studio: &fakeStudioContentTypes{types: []string{"blog_post", "wiki_page"}}}
	s.checker = enabledFeatureChecker{}
	return s
}

func TestCreateExternalCampaignSuccess(t *testing.T) {
	spaceID := campaignTestUUID(8)
	personaA := campaignTestUUID(9)
	personaB := campaignTestUUID(10)
	store := &fakeExternalStore{
		spaces: map[string]bool{spaceID.String(): true},
		activePersonas: []gen.ListContentCampaignActivePersonasByIDsRow{
			{ID: personaA, ProfileName: "Persona A"},
			{ID: personaB, ProfileName: "Persona B"},
		},
	}
	s := externalTestService(store)

	camp, items, err := s.CreateExternalCampaign(t.Context(), campaignTestUUID(99), CreateExternalCampaignInput{
		Name:             "External campaign",
		Prompt:           "write two grounded pieces",
		ContentType:      "blog_post",
		TargetSpaceID:    spaceID.String(),
		ExternalExecutor: "japa-publisher/test",
		Items: []CampaignItemPlan{
			{PersonaID: personaA.String(), ContentType: "blog_post", Title: "One", TopicPrompt: "first angle"},
			{PersonaID: personaB.String(), ContentType: "blog_post", Title: "Two", TopicPrompt: "second angle"},
		},
	})
	if err != nil {
		t.Fatalf("CreateExternalCampaign failed: %v", err)
	}
	if camp.ExecutionMode != ExecutionModeExternal || camp.Status != CampaignStatusGenerating {
		t.Fatalf("unexpected campaign state mode=%s status=%s", camp.ExecutionMode, camp.Status)
	}
	if len(items) != 2 || items[0].Status != ItemStatusPlanned {
		t.Fatalf("expected two planned items, got %+v", items)
	}
	if len(store.createdPlan.Items) != 2 {
		t.Fatalf("host plan was not preserved: %+v", store.createdPlan)
	}
}

func TestCreateExternalCampaignRejectsWhitespaceOnlyOptionalFields(t *testing.T) {
	persona := campaignTestUUID(9)
	store := &fakeExternalStore{}
	s := externalTestService(store)

	_, _, err := s.CreateExternalCampaign(t.Context(), campaignTestUUID(99), CreateExternalCampaignInput{
		Prompt: "whitespace validation",
		Items: []CampaignItemPlan{
			{PersonaID: persona.String(), ContentType: "blog_post", Title: "   ", TopicPrompt: "one"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "whitespace-only") {
		t.Fatalf("expected whitespace title validation, got %v", err)
	}

	_, _, err = s.CreateExternalCampaign(t.Context(), campaignTestUUID(99), CreateExternalCampaignInput{
		Prompt:        "whitespace validation",
		TargetSpaceID: "   ",
		Items: []CampaignItemPlan{
			{PersonaID: persona.String(), ContentType: "blog_post", TopicPrompt: "one"},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "target_space_id cannot be whitespace-only") {
		t.Fatalf("expected whitespace target space validation, got %v", err)
	}
}

func TestCreateExternalCampaignRejectsDuplicatePersona(t *testing.T) {
	persona := campaignTestUUID(9)
	store := &fakeExternalStore{}
	s := externalTestService(store)

	_, _, err := s.CreateExternalCampaign(t.Context(), campaignTestUUID(99), CreateExternalCampaignInput{
		Prompt: "duplicate persona plan",
		Items: []CampaignItemPlan{
			{PersonaID: persona.String(), ContentType: "blog_post", TopicPrompt: "one"},
			{PersonaID: persona.String(), ContentType: "blog_post", TopicPrompt: "two"},
		},
	})
	if !errors.Is(err, ErrDuplicatePersona) {
		t.Fatalf("expected ErrDuplicatePersona, got %v", err)
	}
}

func externalAttachFixture() (*fakeExternalStore, AttachExternalItemInput) {
	campaignID := campaignTestUUID(1)
	itemID := campaignTestUUID(2)
	personaID := campaignTestUUID(3)
	personaUserID := campaignTestUUID(4)
	contentID := campaignTestUUID(5)
	reviewID := campaignTestUUID(6)

	store := &fakeExternalStore{
		campaign: gen.ContentCampaign{ID: campaignID, Status: CampaignStatusGenerating, ExecutionMode: ExecutionModeExternal},
		item: gen.ContentCampaignItem{
			ID:          itemID,
			CampaignID:  campaignID,
			PersonaID:   personaID,
			ContentType: "blog_post",
			Status:      ItemStatusPlanned,
		},
		hitl: gen.GetHITLReviewRow{
			ID:          reviewID,
			ContentID:   contentID,
			ContentType: "blog_post",
			Status:      "pending",
			TargetTable: "contents",
		},
		persona:  gen.GetAIPersonaByIDRow{ID: personaID, UserID: personaUserID},
		contents: gen.GetCampaignContentsTargetRow{ID: contentID, Status: "draft", ContentType: "blog_post", AuthorID: personaUserID},
	}
	input := AttachExternalItemInput{
		CampaignItemID: itemID.String(),
		Status:         ItemStatusInReview,
		TargetTable:    "contents",
		ContentID:      contentID.String(),
		ReviewID:       reviewID.String(),
	}

	return store, input
}

func TestAttachExternalItemInReviewSuccess(t *testing.T) {
	store, input := externalAttachFixture()
	s := externalTestService(store)

	item, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if err != nil {
		t.Fatalf("AttachExternalItem failed: %v", err)
	}
	if item.Status != ItemStatusInReview || item.ReviewID != input.ReviewID || item.TargetTable != "contents" {
		t.Fatalf("unexpected attached item: %+v", item)
	}
	if store.updateCalls != 1 {
		t.Fatalf("expected one conditional update, got %d", store.updateCalls)
	}
	if len(store.transitionCalls) != 1 || store.transitionCalls[0] != "generating->completed" {
		t.Fatalf("terminal item must run guarded campaign completion, got %v", store.transitionCalls)
	}
}

func TestAttachExternalItemReviewMismatch(t *testing.T) {
	store, input := externalAttachFixture()
	store.hitl.ContentID = campaignTestUUID(42)
	s := externalTestService(store)

	_, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if !errors.Is(err, ErrCampaignReviewMismatch) {
		t.Fatalf("expected ErrCampaignReviewMismatch, got %v", err)
	}
	if store.updateCalls != 0 {
		t.Fatal("mismatched review must not update the item")
	}
}

func TestAttachExternalItemRejectsStudioCampaign(t *testing.T) {
	store, input := externalAttachFixture()
	store.campaign.ExecutionMode = ExecutionModeStudio
	s := externalTestService(store)

	_, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if !errors.Is(err, ErrInvalidExecutionMode) {
		t.Fatalf("expected ErrInvalidExecutionMode, got %v", err)
	}
	if store.updateCalls != 0 {
		t.Fatal("studio campaign must not accept external attachment")
	}
}

func TestAttachExternalItemSuccessTerminalProtection(t *testing.T) {
	store, input := externalAttachFixture()
	store.item.Status = ItemStatusPublished
	targetTable := input.TargetTable
	store.item.TargetTable = &targetTable
	_ = store.item.ContentID.Scan(input.ContentID)
	_ = store.item.ReviewID.Scan(input.ReviewID)
	input.Status = ItemStatusDraftReady
	input.ReviewID = ""
	s := externalTestService(store)

	_, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if !errors.Is(err, errpkg.ErrInvalidStatusTransition) {
		t.Fatalf("expected invalid status transition, got %v", err)
	}
	if store.updateCalls != 0 {
		t.Fatal("success-terminal item must not be overwritten")
	}
}

func TestAttachExternalItemFailedRequiresRetryForReplacement(t *testing.T) {
	store, input := externalAttachFixture()
	failure := "first failure"
	store.item.Status = ItemStatusFailed
	store.item.ErrorMessage = &failure
	s := externalTestService(store)

	input = AttachExternalItemInput{
		CampaignItemID: store.item.ID.String(),
		Status:         ItemStatusFailed,
		ErrorMessage:   "replacement failure",
	}
	_, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if !errors.Is(err, errpkg.ErrInvalidStatusTransition) {
		t.Fatalf("expected retry boundary error, got %v", err)
	}

	input.Retry = true
	item, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if err != nil {
		t.Fatalf("retry:true replacement failed: %v", err)
	}
	if item.Status != ItemStatusFailed || item.ErrorMessage != "replacement failure" {
		t.Fatalf("unexpected retry outcome: %+v", item)
	}
}

func TestRunCampaignRejectsExternalExecutionMode(t *testing.T) {
	campaignID, _, batchID, userID := runTestIDs()
	store := &fakeRunStore{status: CampaignStatusGenerating, executionMode: ExecutionModeExternal}
	st := &fakeRunStudio{batchID: batchID}
	s := runTestService(store, st)

	_, _, err := s.RunCampaign(t.Context(), userID, campaignID)
	if !errors.Is(err, ErrInvalidExecutionMode) {
		t.Fatalf("expected ErrInvalidExecutionMode, got %v", err)
	}
	if st.createCall != 0 {
		t.Fatal("external campaign must never create a Studio batch")
	}
	if len(store.transitionCalls) != 0 {
		t.Fatalf("external campaign must not enter the Studio transition path, got %v", store.transitionCalls)
	}
}

func TestRetryItemRejectsExternalExecutionMode(t *testing.T) {
	campaignID, itemID, _, userID := runTestIDs()
	// RetryItem reads the item through GetCampaignItem; use the external fake
	// for this focused path.
	ext := &fakeExternalStore{
		campaign: gen.ContentCampaign{ID: campaignID, Status: CampaignStatusGenerating, ExecutionMode: ExecutionModeExternal},
		item:     gen.ContentCampaignItem{ID: itemID, CampaignID: campaignID, Status: ItemStatusFailed},
	}
	s := externalTestService(ext)

	err := s.RetryItem(t.Context(), userID, itemID)
	if !errors.Is(err, ErrInvalidExecutionMode) {
		t.Fatalf("expected ErrInvalidExecutionMode, got %v", err)
	}
}

func TestAttachExternalDraftReadyCompletesCampaign(t *testing.T) {
	store, input := externalAttachFixture()
	input.Status = ItemStatusDraftReady
	input.ReviewID = ""
	s := externalTestService(store)

	_, err := s.AttachExternalItem(t.Context(), campaignTestUUID(99), input)
	if err != nil {
		t.Fatalf("draft_ready attachment failed: %v", err)
	}
	if len(store.transitionCalls) != 1 || store.transitionCalls[0] != "generating->completed" {
		t.Fatalf("draft_ready is generation-terminal and must complete the campaign, got %v", store.transitionCalls)
	}
}
