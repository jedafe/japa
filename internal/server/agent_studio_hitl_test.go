// Package server — agent_studio_hitl_test.go tests the agent.skip_hitl
// bypass in the Studio generation pipeline (§75 HITL bypass): tool-table
// drafts publish directly instead of routing to ai_hitl_reviews.
//
// Ref: japaconnect-engineering/sections/75-ai-content-studio.md (Review Routing)
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (agent.skip_hitl)
package server

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/arrivalchecklist"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/studio"
)

// stubStudioService implements studioProcessorService for tests.
type stubStudioService struct {
	job             studio.Job
	generatedCalls  int
	publishedCalls  int
	publishActorID  pgtype.UUID
	publishTable    string
	publishTargetID pgtype.UUID
	publishErr      error
	routedCalls     int
	refillCalls     int
}

func (s *stubStudioService) GetJob(ctx context.Context, id pgtype.UUID) (studio.Job, error) {
	return s.job, nil
}

func (s *stubStudioService) DefaultPersonaID(ctx context.Context) (pgtype.UUID, error) {
	return pgtype.UUID{}, nil
}

func (s *stubStudioService) MarkJobGenerating(ctx context.Context, jobID pgtype.UUID, taskID string, attemptID pgtype.UUID) error {
	return nil
}

func (s *stubStudioService) MarkJobGenerated(ctx context.Context, jobID, draftContentID pgtype.UUID, aiModel string, attemptID pgtype.UUID) error {
	s.generatedCalls++
	return nil
}

func (s *stubStudioService) MarkJobRoutedToReview(ctx context.Context, jobID, reviewID pgtype.UUID, attemptID pgtype.UUID) error {
	s.routedCalls++
	return nil
}

func (s *stubStudioService) MarkJobFailedIfActive(ctx context.Context, jobID pgtype.UUID, errMsg string, attemptID pgtype.UUID) (bool, error) {
	return false, nil
}

func (s *stubStudioService) MarkJobFailed(ctx context.Context, jobID pgtype.UUID, errMsg string, attemptID pgtype.UUID) error {
	return nil
}

func (s *stubStudioService) MarkJobPublished(ctx context.Context, jobID, draftContentID pgtype.UUID, aiModel string, attemptID pgtype.UUID) error {
	s.publishedCalls++
	return nil
}

func (s *stubStudioService) PublishToolTableDraft(ctx context.Context, actorID pgtype.UUID, targetTable string, targetID pgtype.UUID) error {
	if s.publishErr != nil {
		return s.publishErr
	}

	s.publishActorID = actorID
	s.publishTable = targetTable
	s.publishTargetID = targetID

	return nil
}

func (s *stubStudioService) ShouldAutoPublish(ctx context.Context, contentType, guideCategory string) bool {
	return false
}

func (s *stubStudioService) RunBatch(ctx context.Context, batchID pgtype.UUID) error {
	return nil
}

func (s *stubStudioService) ReclaimStaleGenerations(ctx context.Context) (int, error) {
	return 0, nil
}

func (s *stubStudioService) EnqueueRefillQueuedBatches(ctx context.Context) (int, error) {
	s.refillCalls++
	return 1, nil
}

func (s *stubStudioService) RetryFailed(ctx context.Context, jobID pgtype.UUID) error {
	return nil
}

func (s *stubStudioService) RetryBatchFailed(ctx context.Context, batchID pgtype.UUID) (int, error) {
	return 0, nil
}

// stubPersonaResolverSrv implements personaUserIDResolver for tests.
type stubPersonaResolverSrv struct {
	persona gen.GetAIPersonaByIDRow
}

func (s *stubPersonaResolverSrv) GetAIPersonaByID(ctx context.Context, id pgtype.UUID) (gen.GetAIPersonaByIDRow, error) {
	return s.persona, nil
}

func (s *stubPersonaResolverSrv) GetPersonaVoiceByID(ctx context.Context, id pgtype.UUID) (gen.PersonaVoice, error) {
	return gen.PersonaVoice{}, nil
}

// stubStudioContentService implements studioContentService for tests. The
// zero value means "no adoptable draft exists" — GetContentByStudioJob
// returns pgx.ErrNoRows, which is what the vast majority of generations
// see (adoption is the crash-recovery exception path).
type stubStudioContentService struct {
	adoptedRow   gen.GetContentByStudioJobRow
	adoptedErr   error
	lookupCalls  int
	createdRows  []content.CreateContentInput
	createResult gen.CreateContentRow
	statuses     []string
}

func (s *stubStudioContentService) CreateContent(ctx context.Context, input content.CreateContentInput) (gen.CreateContentRow, error) {
	s.createdRows = append(s.createdRows, input)
	return s.createResult, nil
}

func (s *stubStudioContentService) GetContent(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	return gen.GetContentByIDRow{}, nil
}

func (s *stubStudioContentService) GetContentByStudioJob(ctx context.Context, studioJobID pgtype.UUID) (gen.GetContentByStudioJobRow, error) {
	s.lookupCalls++
	if s.adoptedErr != nil {
		return gen.GetContentByStudioJobRow{}, s.adoptedErr
	}
	return s.adoptedRow, nil
}

func (s *stubStudioContentService) UpdateContent(ctx context.Context, id, editedBy pgtype.UUID, input content.UpdateContentInput, bypassEditWindow bool) (gen.UpdateContentRow, error) {
	return gen.UpdateContentRow{}, nil
}

func (s *stubStudioContentService) UpdateContentStatus(ctx context.Context, id pgtype.UUID, status string) (gen.UpdateContentStatusRow, error) {
	s.statuses = append(s.statuses, status)
	return gen.UpdateContentStatusRow{}, nil
}

func (s *stubStudioContentService) ListContentRevisions(ctx context.Context, contentID pgtype.UUID) ([]gen.ContentRevision, error) {
	return nil, nil
}

// stubArrivalGenerator implements arrivalDraftGenerator for tests.
type stubArrivalGenerator struct {
	guideID string
}

func (s *stubArrivalGenerator) GenerateGuide(ctx context.Context, req arrivalchecklist.GenerateGuideRequest) (arrivalchecklist.GenerateGuideResponse, error) {
	return arrivalchecklist.GenerateGuideResponse{GuideID: s.guideID}, nil
}

// stubBypassChecker implements hitlBypassChecker for tests.
type stubBypassChecker struct {
	granted map[string]bool
}

func (s *stubBypassChecker) HasPermission(ctx context.Context, userID pgtype.UUID, permKey string) bool {
	return s.granted[permKey]
}

func mustUUIDSrv(t *testing.T, s string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatalf("bad test uuid %q: %v", s, err)
	}

	return id
}

func queuedArrivalJob(t *testing.T, createdBy pgtype.UUID) studio.Job {
	t.Helper()

	return studio.Job{
		ID:          mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010"),
		PersonaID:   mustUUIDSrv(t, "00000000-0000-0000-0000-000000000020"),
		ContentType: "arrival_checklist",
		TopicPrompt: "Nigeria student arrival checklist",
		Status:      "queued",
		CreatedBy:   createdBy,
	}
}

func TestGenerateJob_ToolTable_SkipHITL_PublishesDirectly(t *testing.T) {
	t.Parallel()

	adminID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000099")
	draftID := "00000000-0000-0000-0000-0000000000aa"

	studioStub := &stubStudioService{job: queuedArrivalJob(t, adminID)}
	perms := &stubBypassChecker{granted: map[string]bool{"agent.skip_hitl": true}}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      perms,
		contentSvc: &stubStudioContentService{adoptedErr: pgx.ErrNoRows},
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000bb"),
		}},
		arrivalSvc: &stubArrivalGenerator{guideID: draftID},
	}

	if err := a.GenerateJob(t.Context(), mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010")); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	// The tool-table row publishes directly — no review detour.
	if studioStub.publishTable != "arrival_checklist_guides" {
		t.Errorf("publish target_table = %q, want arrival_checklist_guides", studioStub.publishTable)
	}

	if !studioStub.publishTargetID.Valid || studioStub.publishTargetID.String() != draftID {
		t.Errorf("publish target_id = %v, want %s", studioStub.publishTargetID, draftID)
	}

	if studioStub.publishActorID != adminID {
		t.Errorf("publish actor = %v, want job creator %v", studioStub.publishActorID, adminID)
	}

	if studioStub.publishedCalls != 1 {
		t.Errorf("MarkJobPublished calls = %d, want 1", studioStub.publishedCalls)
	}

	// No review routing for the bypassed job.
	if studioStub.generatedCalls != 0 || studioStub.routedCalls != 0 {
		t.Errorf("expected no review routing, got generated=%d routed=%d", studioStub.generatedCalls, studioStub.routedCalls)
	}
}

func TestGenerateJob_ToolTable_RegularUser_RoutesToHITL(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000077")

	studioStub := &stubStudioService{job: queuedArrivalJob(t, userID)}
	perms := &stubBypassChecker{granted: map[string]bool{}}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      perms,
		contentSvc: &stubStudioContentService{adoptedErr: pgx.ErrNoRows},
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000bb"),
		}},
		arrivalSvc: &stubArrivalGenerator{guideID: "00000000-0000-0000-0000-0000000000aa"},
	}

	if err := a.GenerateJob(t.Context(), mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010")); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	// Regular users route to the review queue — generated is marked, no
	// direct publish happens. (aiStore is nil in this harness so the
	// review row itself is skipped after MarkJobGenerated.)
	if studioStub.generatedCalls != 1 {
		t.Errorf("MarkJobGenerated calls = %d, want 1", studioStub.generatedCalls)
	}

	if studioStub.publishedCalls != 0 || studioStub.publishTable != "" {
		t.Error("expected no direct publish for a user without agent.skip_hitl")
	}
}

func TestGenerateJob_EnqueuesRefillForBatch(t *testing.T) {
	t.Parallel()

	adminID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000099")
	batchID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000bb")
	job := queuedArrivalJob(t, adminID)
	job.BatchID = batchID

	studioStub := &stubStudioService{job: job}
	perms := &stubBypassChecker{granted: map[string]bool{"agent.skip_hitl": true}}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      perms,
		contentSvc: &stubStudioContentService{adoptedErr: pgx.ErrNoRows},
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000bb"),
		}},
		arrivalSvc: &stubArrivalGenerator{guideID: "00000000-0000-0000-0000-0000000000aa"},
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	// The refill chain (ADR-076 amendment): completing a job must re-enqueue
	// run_batch for its batch so the next queued job is pulled into the
	// freed concurrency slot — otherwise batches larger than
	// studio.max_concurrent_jobs stall permanently.
	if studioStub.refillCalls != 1 {
		t.Fatalf("refill enqueues = %d, want exactly 1", studioStub.refillCalls)
	}
}

// TestGenerateJob_AdoptsPriorDraft pins the ADR-076 final-hardening adoption
// path: when a prior attempt crashed after committing the contents row but
// before marking the job, the retried execution adopts the draft — no
// regeneration, no second contents row — and resumes at post-processing.
func TestGenerateJob_AdoptsPriorDraft(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000077")
	draftID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000dd")

	job := studio.Job{
		ID:          mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010"),
		PersonaID:   mustUUIDSrv(t, "00000000-0000-0000-0000-000000000020"),
		ContentType: "discussion",
		TopicPrompt: "adoption test topic",
		Status:      "queued",
		CreatedBy:   userID,
	}

	studioStub := &stubStudioService{job: job}
	contentStub := &stubStudioContentService{
		adoptedRow: gen.GetContentByStudioJobRow{
			ID:          draftID,
			Status:      "draft",
			ContentType: "discussion",
		},
	}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
		// personaStore deliberately unset: the adoption path returns before
		// persona resolution — a nil dereference here would prove the
		// pipeline is doing work the design says it must skip.
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	// No new contents row was created — the whole point of adoption.
	if len(contentStub.createdRows) != 0 {
		t.Fatalf("CreateContent calls = %d, want 0 — adoption must not regenerate", len(contentStub.createdRows))
	}

	// The job advanced to draft_ready carrying the adopted draft.
	if studioStub.generatedCalls != 1 {
		t.Errorf("MarkJobGenerated calls = %d, want 1", studioStub.generatedCalls)
	}

	// Nothing published directly — regular user, no auto-publish.
	if studioStub.publishedCalls != 0 {
		t.Errorf("MarkJobPublished calls = %d, want 0", studioStub.publishedCalls)
	}
}

// TestGenerateJob_AdoptsPublishedDraftCoversCrashWindow pins the narrow
// crash window between publishing the row and marking the job: the adopted
// row is already 'published', so the job closes as published WITHOUT
// re-running UpdateContentStatus — re-publishing would double-fire the
// publish side effects (thread mint, federation, notifications).
func TestGenerateJob_AdoptsPublishedDraftCoversCrashWindow(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000077")
	draftID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000dd")

	job := studio.Job{
		ID:          mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010"),
		PersonaID:   mustUUIDSrv(t, "00000000-0000-0000-0000-000000000020"),
		ContentType: "discussion",
		TopicPrompt: "adoption test topic",
		Status:      "queued",
		CreatedBy:   userID,
	}

	studioStub := &stubStudioService{job: job}
	contentStub := &stubStudioContentService{
		adoptedRow: gen.GetContentByStudioJobRow{
			ID:          draftID,
			Status:      "published",
			ContentType: "discussion",
		},
	}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	if studioStub.publishedCalls != 1 {
		t.Errorf("MarkJobPublished calls = %d, want 1", studioStub.publishedCalls)
	}

	// The row was never re-published — side effects fire exactly once.
	for _, st := range contentStub.statuses {
		if st == "published" {
			t.Error("UpdateContentStatus(published) re-ran on an already-published adopted draft")
		}
	}

	if len(contentStub.createdRows) != 0 {
		t.Fatalf("CreateContent calls = %d, want 0", len(contentStub.createdRows))
	}
}

// TestGenerateJob_AdoptionLookupFailureIsFatal pins fail-closed semantics:
// when the adoption lookup itself errors (not ErrNoRows), the task fails
// and retries rather than risk regenerating over an existing draft.
func TestGenerateJob_AdoptionLookupFailureIsFatal(t *testing.T) {
	t.Parallel()

	job := studio.Job{
		ID:          mustUUIDSrv(t, "00000000-0000-0000-0000-000000000010"),
		PersonaID:   mustUUIDSrv(t, "00000000-0000-0000-0000-000000000020"),
		ContentType: "discussion",
		TopicPrompt: "adoption test topic",
		Status:      "queued",
	}

	studioStub := &stubStudioService{job: job}
	contentStub := &stubStudioContentService{adoptedErr: errors.New("connection reset")}

	a := &studioDraftProcessorAdapter{
		studio:     studioStub,
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
	}

	if err := a.GenerateJob(t.Context(), job.ID); err == nil {
		t.Fatal("expected adoption lookup failure to fail the task")
	}
}
