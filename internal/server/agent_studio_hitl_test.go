// Package server — agent_studio_hitl_test.go tests the agent.skip_hitl
// bypass in the Studio generation pipeline (§75 HITL bypass): tool-table
// drafts publish directly instead of routing to ai_hitl_reviews.
//
// Ref: japaconnect-engineering/sections/75-ai-content-studio.md (Review Routing)
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (agent.skip_hitl)
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/arrivalchecklist"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/promoter"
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

func (s *stubStudioService) MarkJobRoutedToReview(_ context.Context, _, _, _ pgtype.UUID) error {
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
	// byUserID optionally maps a backing user id to a persona row, for
	// author-continuity resolution tests. nil means no user is persona-backed.
	byUserID map[string]gen.GetAIPersonaByUserIDRow
}

func (s *stubPersonaResolverSrv) GetAIPersonaByID(ctx context.Context, id pgtype.UUID) (gen.GetAIPersonaByIDRow, error) {
	return s.persona, nil
}

func (s *stubPersonaResolverSrv) GetAIPersonaByUserID(ctx context.Context, userID pgtype.UUID) (gen.GetAIPersonaByUserIDRow, error) {
	if s.byUserID != nil {
		if row, ok := s.byUserID[userID.String()]; ok {
			return row, nil
		}
	}
	return gen.GetAIPersonaByUserIDRow{}, fmt.Errorf("no persona for user")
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
	existingRow  gen.GetContentByIDRow
	lookupCalls  int
	createdRows  []content.CreateContentInput
	updatedRows  []content.UpdateContentInput
	createResult gen.CreateContentRow
	updateResult gen.UpdateContentRow
	statuses     []string
}

func (s *stubStudioContentService) CreateContent(ctx context.Context, input content.CreateContentInput) (gen.CreateContentRow, error) {
	s.createdRows = append(s.createdRows, input)
	return s.createResult, nil
}

func (s *stubStudioContentService) GetContent(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	return s.existingRow, nil
}

func (s *stubStudioContentService) GetContentByStudioJob(ctx context.Context, studioJobID pgtype.UUID) (gen.GetContentByStudioJobRow, error) {
	s.lookupCalls++
	if s.adoptedErr != nil {
		return gen.GetContentByStudioJobRow{}, s.adoptedErr
	}
	return s.adoptedRow, nil
}

func (s *stubStudioContentService) UpdateContent(ctx context.Context, id, editedBy pgtype.UUID, input content.UpdateContentInput, bypassEditWindow bool) (gen.UpdateContentRow, error) {
	s.updatedRows = append(s.updatedRows, input)
	return s.updateResult, nil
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

// studioComposerGateway scripts the composition turn without any provider or
// network dependency.
type studioComposerGateway struct {
	response string
	calls    int
	requests []ai.ChatWithToolsRequest
}

func (g *studioComposerGateway) ChatWithTools(_ context.Context, _ string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	g.calls++
	g.requests = append(g.requests, req)

	return ai.ChatWithToolsResponse{Content: g.response, Model: "composer-test"}, nil
}

type studioComposerImages struct {
	assets []promoter.ComposeImage
}

func (p *studioComposerImages) ComposeImages(_ context.Context, _ promoter.ComposeImageRequest) ([]promoter.ComposeImage, error) {
	return p.assets, nil
}

func highQualityStudioCompositionPayload() string {
	paragraph := "This section explains the practical decision in concrete terms, including who the pathway fits, which documents matter, what the reader should verify with the official authority, and how timing affects the application sequence. "
	body := "A strong opening paragraph gives the reader the concrete answer first: what this pathway is for, who should consider it, and which official requirement controls the next decision.\n\n" +
		"## Overview\n\n" + strings.Repeat(paragraph, 20) + "\n\n" +
		"## Application sequence\n\n" +
		"1. Confirm eligibility against the official criteria.\n2. Prepare the evidence before paying any fee.\n3. Submit the application and track every official update.\n\n" +
		"<div data-type=\"faq\">\n<details name=\"jc-faq\" data-type=\"faq-item\"><summary data-type=\"faq-question\">Can requirements change?</summary><div data-type=\"faq-answer\"><p>Yes. Verify current rules with the official authority before applying.</p></div></details>\n</div>\n"

	return "---OUTLINE---\n- Orientation and decision context\n- Requirements and evidence\n- Application sequence\n- FAQ\n---GUIDE---\n" + body + "\n---STRUCTURED-FIELDS---\n{}"
}

func testStudioComposer(t *testing.T, gateway *studioComposerGateway, imageID pgtype.UUID) *promoter.GuideComposer {
	t.Helper()

	return promoter.NewGuideComposer(
		gateway,
		time.Minute,
		promoter.WithComposerImageProvider(&studioComposerImages{assets: []promoter.ComposeImage{{
			MediaID: imageID,
			URL:     "/api/v1/media/" + imageID.String() + "/file",
			Alt:     "Students preparing relocation documents",
		}}}),
	)
}

//nolint:gocyclo // assertion-heavy end-to-end composition contract test.
func TestGenerateJob_ContentsUsesHighQualityComposer(t *testing.T) {
	t.Parallel()

	imageID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000501")
	gateway := &studioComposerGateway{response: highQualityStudioCompositionPayload()}
	job := studio.Job{
		ID:          mustUUIDSrv(t, "00000000-0000-0000-0000-000000000510"),
		PersonaID:   mustUUIDSrv(t, "00000000-0000-0000-0000-000000000520"),
		ContentType: content.TypeGuide,
		TopicPrompt: "Moving to Canada as an international student",
		Status:      "queued",
	}
	contentStub := &stubStudioContentService{adoptedErr: pgx.ErrNoRows}

	a := &studioDraftProcessorAdapter{
		studio:     &stubStudioService{job: job},
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID:      mustUUIDSrv(t, "00000000-0000-0000-0000-000000000530"),
			VoicePrompt: "Practical, reassuring, and precise.",
		}},
		composer: testStudioComposer(t, gateway, imageID),
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	if len(contentStub.createdRows) != 1 {
		t.Fatalf("created rows = %d, want 1", len(contentStub.createdRows))
	}

	created := contentStub.createdRows[0]
	if !strings.Contains(created.Body, "## Application sequence") {
		t.Fatalf("composed article body not persisted; body prefix: %.160q", created.Body)
	}

	if !strings.Contains(created.Body, `data-type="faq"`) {
		t.Fatal("FAQ block markup must survive into the draft body")
	}

	if created.MetaTitle == nil || strings.TrimSpace(*created.MetaTitle) == "" {
		t.Fatalf("meta title not propagated: %+v", created.MetaTitle)
	}

	if created.MetaDescription == nil || strings.TrimSpace(*created.MetaDescription) == "" {
		t.Fatalf("meta description not propagated: %+v", created.MetaDescription)
	}

	if created.FeaturedImageID != imageID {
		t.Fatalf("featured image = %v, want %v", created.FeaturedImageID, imageID)
	}

	if !created.AIGenerated {
		t.Fatal("studio draft must carry AI provenance columns")
	}

	if created.AIModel == nil || *created.AIModel != "composer-test" {
		t.Fatalf("ai model = %+v, want composer-test", created.AIModel)
	}

	if gateway.calls != 1 {
		t.Fatalf("composer calls = %d, want 1", gateway.calls)
	}
}

type stubStudioIntelLoader struct {
	record gen.IntelRecord
	source gen.IntelSource
}

func (s *stubStudioIntelLoader) GetIntelRecord(_ context.Context, _ pgtype.UUID) (gen.IntelRecord, error) {
	return s.record, nil
}

func (s *stubStudioIntelLoader) GetIntelSource(_ context.Context, _ pgtype.UUID) (gen.IntelSource, error) {
	return s.source, nil
}

func (s *stubStudioIntelLoader) PublishIntelRecord(_ context.Context, _ pgtype.UUID) (bool, error) {
	return true, nil
}

//nolint:gocyclo // assertion-heavy regeneration contract test.
func TestRegenerateFromSourceUsesComposerAndPreservesEditorialMetadata(t *testing.T) {
	t.Parallel()

	imageID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000601")
	contentID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000610")
	recordID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000620")
	sourceID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000630")
	personaID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000640")
	personaUserID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000650")
	editorialDescription := "Editorially curated description that must survive regeneration."

	gateway := &studioComposerGateway{response: highQualityStudioCompositionPayload()}
	contentStub := &stubStudioContentService{
		existingRow: gen.GetContentByIDRow{
			ID:              contentID,
			ContentType:     content.TypeGuide,
			Title:           "Canada study permit funds",
			Slug:            "canada-study-permit-funds",
			Body:            "thin old body",
			Status:          content.StatusDraft,
			Visibility:      "public",
			MetaDescription: &editorialDescription,
			FieldValues:     []byte(`{"_ai_provenance":{"ai_persona_id":"` + personaID.String() + `"},"editorial_note":"keep me"}`),
		},
	}
	intelStub := &stubStudioIntelLoader{
		record: gen.IntelRecord{
			ID:         recordID,
			SourceID:   sourceID,
			EntityType: schemas.EntityTypeScholarship,
			Extracted:  []byte(`{"title":{"value":"Canada study permit funds","confidence":0.95,"evidence":"Canada study permit funds"},"deadline":{"value":"2026-10-01","confidence":0.9,"evidence":"Deadline: 1 October 2026"}}`),
		},
		source: gen.IntelSource{ID: sourceID, Name: "Official immigration source"},
	}

	a := &studioDraftProcessorAdapter{
		studio:     &stubStudioService{},
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: personaUserID,
		}},
		intelStore: intelStub,
		composer:   testStudioComposer(t, gateway, imageID),
	}

	if err := a.RegenerateFromSource(t.Context(), contentID, recordID, pgtype.UUID{}); err != nil {
		t.Fatalf("RegenerateFromSource: %v", err)
	}

	if len(contentStub.updatedRows) != 1 {
		t.Fatalf("updated rows = %d, want 1", len(contentStub.updatedRows))
	}

	updated := contentStub.updatedRows[0]
	if !strings.Contains(updated.Body, "## Application sequence") {
		t.Fatalf("regenerated body is not the composed article: %.160q", updated.Body)
	}

	if updated.MetaTitle == nil || strings.TrimSpace(*updated.MetaTitle) == "" {
		t.Fatalf("empty meta title was not filled: %+v", updated.MetaTitle)
	}

	if updated.MetaDescription != nil {
		t.Fatalf("editorial meta description must be preserved by omission, got replacement %+v", updated.MetaDescription)
	}

	if updated.FeaturedImageID != imageID {
		t.Fatalf("empty featured image was not filled: got %v want %v", updated.FeaturedImageID, imageID)
	}

	if updated.IntelSourceID != sourceID || updated.IntelRecordID != recordID {
		t.Fatalf("intel provenance = source %v record %v", updated.IntelSourceID, updated.IntelRecordID)
	}

	var regenerationFields map[string]any
	if err := json.Unmarshal(updated.FieldValues, &regenerationFields); err != nil {
		t.Fatalf("regenerated field_values invalid: %v", err)
	}

	if regenerationFields["editorial_note"] != "keep me" {
		t.Fatalf("existing editorial structured field lost: %s", updated.FieldValues)
	}

	if regenerationFields["deadline"] != "2026-10-01" {
		t.Fatalf("intel extraction did not fill structured field_values: %s", updated.FieldValues)
	}

	prov, ok := regenerationFields["_ai_provenance"].(map[string]any)

	outline, outlineOK := prov["composition_outline"].(string)
	if !ok || !outlineOK || !strings.Contains(outline, "Application sequence") {
		t.Fatalf("composition outline provenance missing: %s", updated.FieldValues)
	}
}

func TestGenerateJob_ToolTableDoesNotSpendOnProseComposer(t *testing.T) {
	t.Parallel()

	imageID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000701")
	gateway := &studioComposerGateway{response: highQualityStudioCompositionPayload()}
	adminID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000799")
	job := queuedArrivalJob(t, adminID)

	a := &studioDraftProcessorAdapter{
		studio:     &stubStudioService{job: job},
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: &stubStudioContentService{adoptedErr: pgx.ErrNoRows},
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-0000000007aa"),
		}},
		arrivalSvc: &stubArrivalGenerator{guideID: "00000000-0000-0000-0000-0000000007bb"},
		composer:   testStudioComposer(t, gateway, imageID),
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	if gateway.calls != 0 {
		t.Fatalf("tool-table routing must not burn a prose composition turn first; calls = %d", gateway.calls)
	}
}

func TestGenerateJob_ToolFallbackStillComposesContentsArticle(t *testing.T) {
	t.Parallel()

	imageID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000801")
	gateway := &studioComposerGateway{response: highQualityStudioCompositionPayload()}
	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000899")
	job := queuedArrivalJob(t, userID)
	contentStub := &stubStudioContentService{adoptedErr: pgx.ErrNoRows}

	a := &studioDraftProcessorAdapter{
		studio:     &stubStudioService{job: job},
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-0000000008aa"),
		}},
		// arrivalSvc deliberately nil: routing cannot accept the job, so the
		// contents fallback must still receive the high-quality composed article.
		composer: testStudioComposer(t, gateway, imageID),
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	if gateway.calls != 1 {
		t.Fatalf("composer calls = %d, want exactly 1 for the contents fallback", gateway.calls)
	}

	if len(contentStub.createdRows) != 1 {
		t.Fatalf("created rows = %d, want 1", len(contentStub.createdRows))
	}

	if !strings.Contains(contentStub.createdRows[0].Body, "## Application sequence") {
		t.Fatalf("fallback did not persist the composed article: %.160q", contentStub.createdRows[0].Body)
	}
}

//nolint:gocyclo // assertion-heavy intel grounding/provenance contract test.
func TestGenerateJob_IntelGroundedStudioJobPassesExtractionAndProvenance(t *testing.T) {
	t.Parallel()

	imageID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000901")
	recordID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000910")
	sourceID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000920")
	gateway := &studioComposerGateway{response: highQualityStudioCompositionPayload()}
	job := studio.Job{
		ID:            mustUUIDSrv(t, "00000000-0000-0000-0000-000000000930"),
		PersonaID:     mustUUIDSrv(t, "00000000-0000-0000-0000-000000000940"),
		ContentType:   content.TypeGuide,
		TopicPrompt:   "Test scholarship application guide",
		Status:        "queued",
		IntelRecordID: recordID,
	}
	contentStub := &stubStudioContentService{adoptedErr: pgx.ErrNoRows}
	intelStub := &stubStudioIntelLoader{
		record: gen.IntelRecord{
			ID:         recordID,
			SourceID:   sourceID,
			EntityType: schemas.EntityTypeScholarship,
			Extracted:  []byte(`{"title":{"value":"Test Scholarship","confidence":0.95,"evidence":"Test Scholarship"},"deadline":{"value":"2026-10-01","confidence":0.9,"evidence":"Deadline: 1 October 2026"}}`),
		},
		source: gen.IntelSource{ID: sourceID, Name: "Official scholarship source"},
	}

	a := &studioDraftProcessorAdapter{
		studio:     &stubStudioService{job: job},
		perms:      &stubBypassChecker{granted: map[string]bool{}},
		contentSvc: contentStub,
		personaStore: &stubPersonaResolverSrv{persona: gen.GetAIPersonaByIDRow{
			UserID: mustUUIDSrv(t, "00000000-0000-0000-0000-000000000950"),
		}},
		intelStore: intelStub,
		composer:   testStudioComposer(t, gateway, imageID),
	}

	if err := a.GenerateJob(t.Context(), job.ID); err != nil {
		t.Fatalf("GenerateJob: %v", err)
	}

	if len(contentStub.createdRows) != 1 {
		t.Fatalf("created rows = %d, want 1", len(contentStub.createdRows))
	}

	created := contentStub.createdRows[0]
	if created.IntelRecordID != recordID || created.IntelSourceID != sourceID {
		t.Fatalf("created provenance = record %v source %v", created.IntelRecordID, created.IntelSourceID)
	}

	if gateway.calls != 1 || len(gateway.requests) != 1 {
		t.Fatalf("composer calls/requests = %d/%d, want 1/1", gateway.calls, len(gateway.requests))
	}

	userPrompt := ""

	for _, msg := range gateway.requests[0].Messages {
		if msg.Role == "user" {
			userPrompt = msg.Content
		}
	}

	for _, want := range []string{"ALREADY-EXTRACTED STRUCTURED DATA", "Test Scholarship", "2026-10-01", "ENTITY TYPE: scholarship"} {
		if !strings.Contains(userPrompt, want) {
			t.Fatalf("composition prompt missing intel grounding %q", want)
		}
	}

	var createdFields map[string]any
	if err := json.Unmarshal(created.FieldValues, &createdFields); err != nil {
		t.Fatalf("created field_values invalid: %v", err)
	}

	if createdFields["title"] != "Test Scholarship" || createdFields["deadline"] != "2026-10-01" {
		t.Fatalf("intel extraction not propagated into field_values: %s", created.FieldValues)
	}

	prov, ok := createdFields["_ai_provenance"].(map[string]any)

	outline, outlineOK := prov["composition_outline"].(string)
	if !ok || !outlineOK || !strings.Contains(outline, "Application sequence") {
		t.Fatalf("composition outline provenance missing: %s", created.FieldValues)
	}
}

func TestStudioExtractionValueSafeRejectsDangerousURLSchemes(t *testing.T) {
	t.Parallel()

	for _, value := range []any{"javascript:alert(1)", "data:text/html,x", "notaurl"} {
		if studioExtractionValueSafe("article_url", value) {
			t.Fatalf("dangerous article_url value accepted: %v", value)
		}
	}

	if !studioExtractionValueSafe("article_url", "https://example.org/story") {
		t.Fatal("valid https article_url rejected")
	}

	if !studioExtractionValueSafe("summary", "plain prose is not URL-constrained") {
		t.Fatal("non-url field incorrectly constrained")
	}
}

// TestResolveRegenerationPersona_ChainOrder pins the composition-spec
// amendment resolution chain: provenance first, then author-persona
// continuity, then the designated default, then a descriptive error.
// Regression coverage for AI-008 — production recomposes hard-failed "no
// persona available" for every pre-persona-system content because only the
// (broken) setting fallback existed.
func TestResolveRegenerationPersona_ChainOrder(t *testing.T) {
	provenanceID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000a1")
	authorPersonaID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000a2")
	authorUserID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000b1")
	personaUserID := mustUUIDSrv(t, "00000000-0000-0000-0000-0000000000bb")

	mkAdapter := func(store *stubPersonaResolverSrv) *studioDraftProcessorAdapter {
		return &studioDraftProcessorAdapter{
			personaStore: store,
			contentSvc:   &stubStudioContentService{},
		}
	}

	personaRow := gen.GetAIPersonaByIDRow{UserID: personaUserID}

	t.Run("provenance wins when present", func(t *testing.T) {
		a := mkAdapter(&stubPersonaResolverSrv{persona: personaRow})
		existing := gen.GetContentByIDRow{
			AuthorID:    authorUserID,
			FieldValues: []byte(`{"_ai_provenance":{"ai_persona_id":"` + provenanceID.String() + `"}}`),
		}
		_, id, err := a.resolveRegenerationPersona(t.Context(), existing)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id.String() != provenanceID.String() {
			t.Fatalf("want provenance persona %s, got %s", provenanceID, id)
		}
	})

	t.Run("author-persona fallback when no provenance", func(t *testing.T) {
		store := &stubPersonaResolverSrv{
			persona: personaRow,
			byUserID: map[string]gen.GetAIPersonaByUserIDRow{
				authorUserID.String(): {ID: authorPersonaID},
			},
		}
		a := mkAdapter(store)
		existing := gen.GetContentByIDRow{AuthorID: authorUserID}
		_, id, err := a.resolveRegenerationPersona(t.Context(), existing)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id.String() != authorPersonaID.String() {
			t.Fatalf("want author persona %s, got %s", authorPersonaID, id)
		}
	})

	t.Run("descriptive error when nothing resolves", func(t *testing.T) {
		a := mkAdapter(&stubPersonaResolverSrv{persona: personaRow})
		existing := gen.GetContentByIDRow{AuthorID: authorUserID}
		_, _, err := a.resolveRegenerationPersona(t.Context(), existing)
		if err == nil {
			t.Fatal("want error when no persona resolves")
		}
		if !strings.Contains(err.Error(), "provenance") || !strings.Contains(err.Error(), "default_persona_id") {
			t.Fatalf("error should guide remediation, got: %v", err)
		}
	})
}
