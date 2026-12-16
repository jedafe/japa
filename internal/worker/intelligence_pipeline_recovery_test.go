package worker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/dedup"
)

const (
	intelPipelineTestEntityScholarship    = "scholarship"
	intelPipelineTestStatusReviewRequired = "review_required"
	intelPipelineTestStatusPublished      = "published"
)

// TestHandleIntelDedup_CrossSourceConflictAnnotatesAssistedDiagnostics proves
// that a System One-assisted row which passed its typed assessment still shows
// the correct review state when the ordinary dedup lane later detects a
// cross-source conflict. The conflict is new review pressure: the persisted
// diagnostic envelope must not continue to say requires_review=false while the
// row itself is parked in review_required. Re-running dedup must be a no-op,
// not a duplicate machine audit entry.
//
//nolint:gocyclo // live-database integration test keeps the diagnostic assertions explicit.
func TestHandleIntelDedup_CrossSourceConflictAnnotatesAssistedDiagnostics(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	oldDedupService := intelDedupService
	intelDedupService = dedup.NewService(intelDocStore)

	t.Cleanup(func() { intelDedupService = oldDedupService })

	otherSrc, otherRawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "dedup-assist-cross-other")
	if _, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      otherSrc.ID,
		RawDocumentID: otherRawDoc.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		ExternalKey:   "dedup-assist-cross-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	}); err != nil {
		t.Fatalf("create other-source record: %v", err)
	}

	candidateSrc, candidateRawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "dedup-assist-cross-candidate")

	candidate, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      candidateSrc.ID,
		RawDocumentID: candidateRawDoc.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		ExternalKey:   "dedup-assist-cross-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":false,"review_reasons":[]}`),
		Evidence:      []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
		GeoSpaceIds:   []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create candidate record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  candidate.ID.String(),
		ChannelID: candidateRawDoc.ChannelID.String(),
	})
	task := asynq.NewTask(TypeIntelDedup, payload)

	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelDedup: %v", err)
	}

	var (
		status     string
		confidence []byte
	)
	if err := database.Writer.QueryRow(t.Context(), `SELECT status, confidence FROM intel_records WHERE id = $1`, candidate.ID).Scan(&status, &confidence); err != nil {
		t.Fatalf("load candidate: %v", err)
	}

	if status != intelPipelineTestStatusReviewRequired {
		t.Errorf("candidate status = %q, want review_required", status)
	}

	var diagnostic map[string]any
	if err := json.Unmarshal(confidence, &diagnostic); err != nil {
		t.Fatalf("candidate confidence is invalid JSON: %v", err)
	}

	if diagnostic["cross_source_conflict"] != true {
		t.Errorf("cross_source_conflict = %#v, want true", diagnostic["cross_source_conflict"])
	}

	if diagnostic["requires_review"] != true {
		t.Errorf("requires_review = %#v, want true when conflict parks the row", diagnostic["requires_review"])
	}

	reasons, ok := diagnostic["review_reasons"].([]any)
	if !ok {
		t.Fatalf("review_reasons = %#v, want array", diagnostic["review_reasons"])
	}

	foundReason := false

	for _, reason := range reasons {
		if reason == "cross_source_conflict" {
			foundReason = true
		}
	}

	if !foundReason {
		t.Errorf("review_reasons = %#v, missing cross_source_conflict", reasons)
	}

	// A duplicate/stale dedup delivery after the successful routing commit must
	// not write a second conflict audit row.
	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("duplicate HandleIntelDedup: %v", err)
	}

	var conflictLogs int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log WHERE intel_record_id = $1 AND action = 'conflict_detected'`, candidate.ID).Scan(&conflictLogs); err != nil {
		t.Fatalf("count conflict logs: %v", err)
	}

	if conflictLogs != 1 {
		t.Errorf("conflict logs = %d, want exactly 1", conflictLogs)
	}
}

// TestHandleIntelPublishGate_DoesNotClobberHumanDecision proves that a stale
// automated gate delivery cannot pull an approved record back into review.
func TestHandleIntelPublishGate_DoesNotClobberHumanDecision(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "publish-gate-stale")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "publish-gate-stale-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.60,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: "approved"}); err != nil {
		t.Fatalf("mark record approved: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelPublishGate(t.Context(), asynq.NewTask(TypeIntelPublishGate, payload)); err != nil {
		t.Fatalf("HandleIntelPublishGate: %v", err)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load record status: %v", err)
	}

	if status != "approved" {
		t.Errorf("status = %q, want approved; stale gate must not clobber human review", status)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Errorf("promote tasks = %d, want 0 for terminal/reviewed record", n)
	}
}

// TestHandleIntelDedup_EnqueueFailureIsRetryable proves the dedup → publish
// gate edge is not fire-and-forget. An Asynq outage must fail the dedup task so
// asynq retries it; after connectivity returns, the same task enqueues the next
// edge exactly once.
func TestHandleIntelDedup_EnqueueFailureIsRetryable(t *testing.T) {
	_, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	oldDedupService := intelDedupService
	intelDedupService = dedup.NewService(intelDocStore)

	t.Cleanup(func() { intelDedupService = oldDedupService })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "dedup-enqueue-failure")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "dedup-enqueue-failure-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})
	task := asynq.NewTask(TypeIntelDedup, payload)

	oldClient := intelAsynqClient
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: "127.0.0.1:1"})
	intelAsynqClient = unreachableClient

	firstErr := HandleIntelDedup(t.Context(), task)

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	if firstErr == nil {
		t.Fatal("HandleIntelDedup succeeded despite unreachable Asynq client")
	}

	if !strings.Contains(firstErr.Error(), "enqueue publish gate") {
		t.Fatalf("first error = %v, want publish-gate enqueue failure", firstErr)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 0 {
		t.Fatalf("publish gate tasks after failed enqueue = %d, want 0", n)
	}

	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("retry HandleIntelDedup: %v", err)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 1 {
		t.Fatalf("publish gate tasks after retry = %d, want 1", n)
	}

	// A second recovery pass is convergent: the pending publish-gate edge is
	// unique while in flight, so duplicate extraction/dedup retries do not fan
	// out duplicate routing work.
	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("duplicate recovery HandleIntelDedup: %v", err)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 1 {
		t.Fatalf("publish gate tasks after duplicate recovery = %d, want 1", n)
	}
}

// TestHandleIntelPublishGate_EnqueueFailureIsRetryable proves the auto-publish
// gate → promote edge is retryable rather than silently lost.
func TestHandleIntelPublishGate_EnqueueFailureIsRetryable(t *testing.T) {
	_, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	oldSettings := appSettings
	appSettings = fakeSettingsReader{}

	t.Cleanup(func() { appSettings = oldSettings })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "gate-enqueue-failure")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "gate-enqueue-failure-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})
	task := asynq.NewTask(TypeIntelPublishGate, payload)

	oldClient := intelAsynqClient
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: "127.0.0.1:1"})
	intelAsynqClient = unreachableClient

	firstErr := HandleIntelPublishGate(t.Context(), task)

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	if firstErr == nil {
		t.Fatal("HandleIntelPublishGate succeeded despite unreachable Asynq client")
	}

	if !strings.Contains(firstErr.Error(), "enqueue promote") {
		t.Fatalf("first error = %v, want promote enqueue failure", firstErr)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Fatalf("promote tasks after failed enqueue = %d, want 0", n)
	}

	if err := HandleIntelPublishGate(t.Context(), task); err != nil {
		t.Fatalf("retry HandleIntelPublishGate: %v", err)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 1 {
		t.Fatalf("promote tasks after retry = %d, want 1", n)
	}

	if err := HandleIntelPublishGate(t.Context(), task); err != nil {
		t.Fatalf("duplicate recovery HandleIntelPublishGate: %v", err)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 1 {
		t.Fatalf("promote tasks after duplicate recovery = %d, want 1", n)
	}
}

type countingIntelPromoter struct {
	calls int
}

func (p *countingIntelPromoter) Promote(context.Context, uuid.UUID) (IntelPromoteResult, error) {
	p.calls++

	return IntelPromoteResult{DomainID: uuid.New(), Action: "updated"}, nil
}

func (p *countingIntelPromoter) Entity() string { return intelPipelineTestEntityScholarship }

// TestHandleIntelPromote_SkipsTerminalRecord proves stale promote deliveries
// cannot reprocess a row that already reached a terminal/publication state.
func TestHandleIntelPromote_SkipsTerminalRecord(t *testing.T) {
	_, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	promoter := &countingIntelPromoter{}
	oldPromoters := intelPromoters
	intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

	t.Cleanup(func() { intelPromoters = oldPromoters })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "promote-terminal")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "promote-terminal-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelPipelineTestStatusPublished}); err != nil {
		t.Fatalf("mark record published: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, payload)); err != nil {
		t.Fatalf("HandleIntelPromote: %v", err)
	}

	if promoter.calls != 0 {
		t.Errorf("promoter calls = %d, want 0 for terminal record", promoter.calls)
	}
}
