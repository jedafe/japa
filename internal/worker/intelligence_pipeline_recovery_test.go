package worker

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/dedup"
	"github.com/jedafe/japa/internal/intelligence/events"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
	"github.com/jedafe/japa/internal/intelligence/relevance"
	"github.com/jedafe/japa/internal/intelligence/sources"
	"github.com/jedafe/japa/internal/intelligence/stores"
)

const (
	intelPipelineTestEntityScholarship    = "scholarship"
	intelPipelineTestEntityGrants         = "grants"
	intelPipelineTestEntityJob            = "job"
	intelPipelineTestStatusReviewRequired = intelStatusReviewRequired
)

func assertIntelRecordStatusForRawDoc(t *testing.T, database *db.DB, srcID, rawDocID pgtype.UUID, want string) {
	t.Helper()

	var status string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status FROM intel_records WHERE source_id = $1 AND external_key = $2`, srcID, "raw:"+rawDocID.String()).Scan(&status); err != nil {
		t.Fatalf("load intel record status: %v", err)
	}

	if status != want {
		t.Errorf("status = %q, want %q", status, want)
	}
}

func assertIntelProjectionLink(t *testing.T, database *db.DB, recordID pgtype.UUID, wantEntity, wantDomain string) {
	t.Helper()

	var linkedEntity, linkedDomain string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT entity_type, domain_id::text FROM intel_projection_links WHERE intel_record_id = $1`, recordID).
		Scan(&linkedEntity, &linkedDomain); err != nil {
		t.Fatalf("projection link missing after successful promote: %v", err)
	}

	if linkedEntity != wantEntity || linkedDomain != wantDomain {
		t.Errorf("projection link = (%q, %q), want (%q, %q)", linkedEntity, linkedDomain, wantEntity, wantDomain)
	}
}

func assertIntelPostPublishEdge(t *testing.T, database *db.DB, recordID pgtype.UUID, wantDomain, wantEntity string) {
	t.Helper()

	var edgePayload []byte
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT payload FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPostPublish, recordID.String()).Scan(&edgePayload); err != nil {
		t.Fatalf("post-publish outbox edge missing: %v", err)
	}

	var postPayload intelPostPublishPayload
	if err := json.Unmarshal(edgePayload, &postPayload); err != nil {
		t.Fatalf("decode post-publish payload: %v", err)
	}

	if postPayload.RecordID != recordID.String() || postPayload.DomainID != wantDomain || postPayload.EntityType != wantEntity {
		t.Errorf("post-publish payload = %+v", postPayload)
	}
}

func assertRecordTaskGeneration(t *testing.T, tasks []*asynq.TaskInfo, want int64) {
	t.Helper()

	if len(tasks) != 1 {
		t.Fatalf("record tasks = %d, want exactly 1 before generation assertion", len(tasks))
	}

	var payload intelRecordPayload
	if err := json.Unmarshal(tasks[0].Payload, &payload); err != nil {
		t.Fatalf("decode record task payload: %v", err)
	}

	if payload.Generation != want {
		t.Fatalf("record task generation = %d, want %d", payload.Generation, want)
	}
}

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

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusApproved}); err != nil {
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

	if status != intelStatusApproved {
		t.Errorf("status = %q, want approved; stale gate must not clobber human review", status)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Errorf("promote tasks = %d, want 0 for terminal/reviewed record", n)
	}
}

// TestHandleIntelDedup_EnqueueFailureIsRetryable proves the dedup → publish
// gate edge survives an Asynq outage. The dedup state transition and durable
// outbox edge commit together even when the low-latency relay hint cannot be
// enqueued; once connectivity returns, the relay dispatches the edge exactly
// once and duplicate dedup deliveries converge through Asynq uniqueness.
func TestHandleIntelDedup_EnqueueFailureIsRetryable(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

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
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: intelTestUnreachableRedisAddr})
	intelAsynqClient = unreachableClient

	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelDedup with unreachable relay hint: %v", err)
	}

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 0 {
		t.Fatalf("publish gate tasks before relay drain = %d, want 0", n)
	}

	var outboxRows int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPublishGate, record.ID.String()).Scan(&outboxRows); err != nil {
		t.Fatalf("count publish-gate outbox rows: %v", err)
	}

	if outboxRows != 1 {
		t.Fatalf("publish-gate outbox rows after queue outage = %d, want 1", outboxRows)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load record status: %v", err)
	}

	if status != intelStatusDeduped {
		t.Fatalf("record status = %q, want deduped", status)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 1 {
		t.Fatalf("publish gate tasks after relay drain = %d, want 1", n)
	}

	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPublishGate, record.ID.String()).Scan(&outboxRows); err != nil {
		t.Fatalf("recount publish-gate outbox rows: %v", err)
	}

	if outboxRows != 0 {
		t.Fatalf("publish-gate outbox rows after relay drain = %d, want 0", outboxRows)
	}

	// A second dedup delivery refreshes the durable edge, but the pending
	// publish-gate task is unique while in flight, so draining it again does
	// not fan out duplicate routing work.
	if err := HandleIntelDedup(t.Context(), task); err != nil {
		t.Fatalf("duplicate recovery HandleIntelDedup: %v", err)
	}

	drainIntelPipelineOutboxAllowingDuplicates(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 1 {
		t.Fatalf("publish gate tasks after duplicate recovery = %d, want 1", n)
	}
}

// TestHandleIntelPublishGate_ExtractedRowIsStaleRestart proves the gate
// cannot overtake a same-key re-crawl that has reset the row to extracted:
// only the deduped state stamped by this lifecycle generation may enter the
// confidence routing decision.
func TestHandleIntelPublishGate_ExtractedRowIsStaleRestart(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "publish-gate-extracted-stale")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "publish-gate-extracted-stale-key",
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

	if err := HandleIntelPublishGate(t.Context(), asynq.NewTask(TypeIntelPublishGate, payload)); err != nil {
		t.Fatalf("HandleIntelPublishGate: %v", err)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load record status: %v", err)
	}

	if status != intelStatusExtracted {
		t.Errorf("status = %q, want extracted; stale gate must not route a restarted row", status)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Fatalf("promote tasks = %d, want 0 for stale extracted gate delivery", n)
	}
}

// TestPipelineRecordHandlers_StaleGenerationNoop proves every automated
// record-scoped stage rejects a nonzero generation that no longer matches the
// row. Generation zero remains legacy-compatible; nonzero means the edge was
// created by the lifecycle and must never act after newer extraction commits.
func TestPipelineRecordHandlers_StaleGenerationNoop(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	promoter := &countingIntelPromoter{}
	oldPromoters := intelPromoters
	intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

	t.Cleanup(func() { intelPromoters = oldPromoters })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "stale-generation-noop")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "stale-generation-noop-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	stalePayload, _ := json.Marshal(intelRecordPayload{
		Version:    intelPayloadVersion,
		RecordID:   record.ID.String(),
		ChannelID:  rawDoc.ChannelID.String(),
		Generation: record.PipelineGeneration + 1,
	})

	if err := HandleIntelDedup(t.Context(), asynq.NewTask(TypeIntelDedup, stalePayload)); err != nil {
		t.Fatalf("stale HandleIntelDedup: %v", err)
	}

	if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, stalePayload)); err != nil {
		t.Fatalf("stale HandleIntelPromote: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusDeduped}); err != nil {
		t.Fatalf("mark record deduped: %v", err)
	}

	if err := HandleIntelPublishGate(t.Context(), asynq.NewTask(TypeIntelPublishGate, stalePayload)); err != nil {
		t.Fatalf("stale HandleIntelPublishGate: %v", err)
	}

	if promoter.calls != 0 {
		t.Fatalf("promoter calls = %d, want 0 for stale generations", promoter.calls)
	}

	var edgeCount int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE payload->>'record_id' = $1`, record.ID.String()).Scan(&edgeCount); err != nil {
		t.Fatalf("count stale-generation outbox edges: %v", err)
	}

	if edgeCount != 0 {
		t.Fatalf("outbox edges = %d, want 0 for stale generations", edgeCount)
	}
}

// TestHandleIntelPromote_IngestionGenerationGuard pins the crash-recovery
// boundary for ADR-076's overloaded extracted state: an unprojected extracted
// row may still be promoted by the current recovery delivery, but a delivery
// carrying an older/newer ingestion generation is a stale queue artifact and
// must not overtake the restarted upstream edges.
func TestHandleIntelPromote_IngestionGenerationGuard(t *testing.T) {
	_, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	promoter := &countingIntelPromoter{}
	oldPromoters := intelPromoters
	intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

	t.Cleanup(func() { intelPromoters = oldPromoters })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "promote-generation-guard")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "promote-generation-guard-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	stalePayload, _ := json.Marshal(intelRecordPayload{
		Version:    intelPayloadVersion,
		RecordID:   record.ID.String(),
		ChannelID:  rawDoc.ChannelID.String(),
		Generation: record.PipelineGeneration + 1,
	})

	if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, stalePayload)); err != nil {
		t.Fatalf("stale-generation HandleIntelPromote: %v", err)
	}

	if promoter.calls != 0 {
		t.Fatalf("promoter calls = %d, want 0 for stale ingestion generation", promoter.calls)
	}

	currentPayload, _ := json.Marshal(intelRecordPayload{
		Version:    intelPayloadVersion,
		RecordID:   record.ID.String(),
		ChannelID:  rawDoc.ChannelID.String(),
		Generation: record.PipelineGeneration,
	})

	if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, currentPayload)); err != nil {
		t.Fatalf("current-generation HandleIntelPromote: %v", err)
	}

	if promoter.calls != 1 {
		t.Fatalf("promoter calls for current generation = %d, want 1", promoter.calls)
	}
}

// TestHandleIntelPublishGate_EnqueueFailureIsRetryable proves the
// auto-publish gate → promote edge survives an Asynq outage through the
// transactional outbox and is dispatched by the relay exactly once.
func TestHandleIntelPublishGate_EnqueueFailureIsRetryable(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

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

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusDeduped}); err != nil {
		t.Fatalf("mark record deduped: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:    intelPayloadVersion,
		RecordID:   record.ID.String(),
		ChannelID:  rawDoc.ChannelID.String(),
		Generation: record.PipelineGeneration,
	})
	task := asynq.NewTask(TypeIntelPublishGate, payload)

	oldClient := intelAsynqClient
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: intelTestUnreachableRedisAddr})
	intelAsynqClient = unreachableClient

	if err := HandleIntelPublishGate(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelPublishGate with unreachable relay hint: %v", err)
	}

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Fatalf("promote tasks before relay drain = %d, want 0", n)
	}

	var outboxRows int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPromote, record.ID.String()).Scan(&outboxRows); err != nil {
		t.Fatalf("count promote outbox rows: %v", err)
	}

	if outboxRows != 1 {
		t.Fatalf("promote outbox rows after queue outage = %d, want 1", outboxRows)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load record status: %v", err)
	}

	if status != intelStatusAutoPublished {
		t.Fatalf("record status = %q, want auto_published", status)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 1 {
		t.Fatalf("promote tasks after relay drain = %d, want 1", n)
	}

	// The gate is a state machine edge, not a reusable recovery command: once
	// it has stamped auto_published, duplicate stale deliveries are no-ops.
	// The already-pending unique promote task remains exactly one.
	if err := HandleIntelPublishGate(t.Context(), task); err != nil {
		t.Fatalf("duplicate recovery HandleIntelPublishGate: %v", err)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 1 {
		t.Fatalf("promote tasks after duplicate recovery = %d, want 1", n)
	}
}

type countingIntelPromoter struct {
	calls    int
	domainID uuid.UUID
	action   string
}

func (p *countingIntelPromoter) Promote(context.Context, uuid.UUID) (IntelPromoteResult, error) {
	p.calls++

	domainID := p.domainID
	if domainID == uuid.Nil {
		domainID = uuid.New()
	}

	action := p.action
	if action == "" {
		action = "updated"
	}

	return IntelPromoteResult{DomainID: domainID, Action: action}, nil
}

func (p *countingIntelPromoter) Entity() string { return intelPipelineTestEntityScholarship }

// TestHandleIntelPromote_LifecycleStateGuard proves stale promote deliveries
// cannot revive human-owned or terminal negative rows, while published and
// stale rows remain valid re-promotion inputs for same-key source updates.
func TestHandleIntelPromote_LifecycleStateGuard(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		wantCalls int
	}{
		{name: "published can reproject source updates", status: intelStatusPublished, wantCalls: 1},
		{name: "stale can reproject source updates", status: intelStatusStale, wantCalls: 1},
		{name: "review remains human owned", status: intelStatusReviewRequired, wantCalls: 0},
		{name: "rejected stays terminal", status: intelStatusRejected, wantCalls: 0},
		{name: "off topic stays terminal", status: intelStatusOffTopic, wantCalls: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

			promoter := &countingIntelPromoter{}
			oldPromoters := intelPromoters
			intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

			t.Cleanup(func() { intelPromoters = oldPromoters })

			src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "promote-guard-"+tc.status)

			record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
				SourceID:          src.ID,
				RawDocumentID:     rawDoc.ID,
				EntityType:        intelPipelineTestEntityScholarship,
				ExternalKey:       "promote-guard-key-" + tc.status,
				Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
				Confidence:        []byte(`{}`),
				Evidence:          []byte(`{}`),
				ConfidenceOverall: 0.95,
				GeoSpaceIds:       []pgtype.UUID{},
			})
			if err != nil {
				t.Fatalf("create record: %v", err)
			}

			if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: tc.status}); err != nil {
				t.Fatalf("mark record %s: %v", tc.status, err)
			}

			payload, _ := json.Marshal(intelRecordPayload{
				Version:   intelPayloadVersion,
				RecordID:  record.ID.String(),
				ChannelID: rawDoc.ChannelID.String(),
			})

			if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, payload)); err != nil {
				t.Fatalf("HandleIntelPromote: %v", err)
			}

			if promoter.calls != tc.wantCalls {
				t.Errorf("promoter calls = %d, want %d for status %q", promoter.calls, tc.wantCalls, tc.status)
			}
		})
	}
}

type captureIntelEventPublisher struct {
	published []events.DomainEvent
	err       error
}

func (p *captureIntelEventPublisher) Publish(_ context.Context, evt events.DomainEvent) error {
	if p.err != nil {
		return p.err
	}

	p.published = append(p.published, evt)

	return nil
}

// TestHandleIntelPostPublish_EnqueuesDurableFanout proves the durable edge is
// the single fan-out point: domain search synchronization, generic content
// search indexing, embedding, ATProto publication, and the domain event all
// originate from intel:post_publish rather than individual promoters.
// assertIntelPostPublishSearchFanout verifies the post-publish handler wrote
// both the projection-typed and the generic content search-sync tasks.
func assertIntelPostPublishSearchFanout(t *testing.T, inspector *asynq.Inspector, entityType, domainID, contentID string) {
	t.Helper()

	searchTasks := pendingTasks(t, inspector, TypeSearchIndexSync)
	if len(searchTasks) != 2 {
		t.Fatalf("search sync tasks = %d, want projection + content fan-out", len(searchTasks))
	}

	var sawProjection, sawContent bool

	for _, info := range searchTasks {
		var searchPayload struct {
			EntityType string `json:"entity_type"`
			EntityID   string `json:"entity_id"`
			ContentID  string `json:"content_id"`
		}
		if err := json.Unmarshal(info.Payload, &searchPayload); err != nil {
			t.Fatalf("unmarshal search payload: %v", err)
		}

		if searchPayload.EntityType == entityType && searchPayload.EntityID == domainID {
			sawProjection = true
		}

		if searchPayload.EntityType == "content" && searchPayload.EntityID == contentID {
			sawContent = true
		}
	}

	if !sawProjection {
		t.Error("missing projection search synchronization")
	}

	if !sawContent {
		t.Error("missing generic content search synchronization")
	}
}

func TestHandleIntelPostPublish_EnqueuesDurableFanout(t *testing.T) {
	_, _, _, inspector := wireIntelChannelDeps(t)

	publisher := &captureIntelEventPublisher{}
	oldPublisher := intelEventPublisher
	intelEventPublisher = publisher

	t.Cleanup(func() { intelEventPublisher = oldPublisher })

	recordID := uuid.New()
	domainID := uuid.New()
	contentID := uuid.New()

	payload, err := json.Marshal(intelPostPublishPayload{
		Version:    intelPayloadVersion,
		RecordID:   recordID.String(),
		DomainID:   domainID.String(),
		EntityType: intelPipelineTestEntityScholarship,
		ContentID:  contentID.String(),
	})
	if err != nil {
		t.Fatalf("marshal post-publish payload: %v", err)
	}

	if err := HandleIntelPostPublish(t.Context(), asynq.NewTask(TypeIntelPostPublish, payload)); err != nil {
		t.Fatalf("HandleIntelPostPublish: %v", err)
	}

	if len(publisher.published) != 1 {
		t.Fatalf("published events = %d, want 1", len(publisher.published))
	}

	if got := publisher.published[0].Type; got != "scholarship.published" {
		t.Errorf("event type = %q, want scholarship.published", got)
	}

	if publisher.published[0].EntityID != domainID {
		t.Errorf("event entity id = %s, want %s", publisher.published[0].EntityID, domainID)
	}

	assertIntelPostPublishSearchFanout(t, inspector, intelPipelineTestEntityScholarship, domainID.String(), contentID.String())

	if n := len(pendingTasks(t, inspector, TypeAIGenerateContentEmbedding)); n != 1 {
		t.Errorf("embedding tasks = %d, want 1", n)
	}

	if n := len(pendingTasks(t, inspector, TypeAtprotoPublishRecord)); n != 1 {
		t.Errorf("ATProto publish tasks = %d, want 1", n)
	}
}

// TestIntelPipelineOutbox_DuplicateDeliveryKeepsDurableRow pins the relay's
// conservative uniqueness semantics: ErrDuplicateTask means another delivery
// currently holds the uniqueness lease, not that downstream processing has
// succeeded. The durable row must survive so a later sweep can recreate the
// edge if that delivery fails permanently or its lease expires without the
// business edge being replayed.
func TestIntelPipelineOutbox_DuplicateDeliveryKeepsDurableRow(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "outbox-duplicate")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      src.ID,
		RawDocumentID: rawDoc.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		ExternalKey:   "outbox-duplicate-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	dedupKey := "test-outbox-duplicate-" + record.ID.String()
	if err := intelDocStore.UpsertIntelPipelineOutbox(t.Context(), gen.UpsertIntelPipelineOutboxParams{
		DedupKey: dedupKey,
		TaskType: TypeIntelDedup,
		Payload:  payload,
	}); err != nil {
		t.Fatalf("insert pipeline outbox row: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_pipeline_outbox WHERE dedup_key = $1`, dedupKey)
	})

	if err := enqueueIntelStrictE(TypeIntelDedup, payload); err != nil {
		t.Fatalf("seed equivalent dedup delivery: %v", err)
	}

	row := mustFindDueIntelPipelineOutboxRow(t, intelDocStore, dedupKey)
	if err := intelRelayPipelineOutboxRow(t.Context(), row); err == nil {
		t.Fatal("relay treated duplicate uniqueness rejection as successful dispatch")
	}

	var attempts int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT attempts FROM intel_pipeline_outbox WHERE dedup_key = $1`, dedupKey).Scan(&attempts); err != nil {
		t.Fatalf("load duplicate-preserved outbox row: %v", err)
	}

	if attempts != 1 {
		t.Errorf("attempts = %d, want 1 after duplicate rejection", attempts)
	}
}

// TestHandleIntelPipelineOutbox_RetryPreservesRow proves relay enqueue failure
// is durable telemetry rather than data loss: the row keeps its payload, records
// the failed attempt, and is deleted only after a later successful dispatch.
func TestHandleIntelPipelineOutbox_RetryPreservesRow(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "outbox-retry")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      src.ID,
		RawDocumentID: rawDoc.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		ExternalKey:   "outbox-retry-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	dedupKey := "test-outbox-retry-" + record.ID.String()
	if err := intelDocStore.UpsertIntelPipelineOutbox(t.Context(), gen.UpsertIntelPipelineOutboxParams{
		DedupKey: dedupKey,
		TaskType: TypeIntelDedup,
		Payload:  payload,
	}); err != nil {
		t.Fatalf("insert pipeline outbox row: %v", err)
	}

	oldClient := intelAsynqClient
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: intelTestUnreachableRedisAddr})
	intelAsynqClient = unreachableClient

	err = HandleIntelPipelineOutbox(t.Context(), asynq.NewTask(TypeIntelPipelineOutbox, []byte(`{}`)))

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	if err == nil {
		t.Fatal("relay succeeded despite unreachable Asynq client")
	}

	var attempts int

	var lastError string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT attempts, COALESCE(last_error, '') FROM intel_pipeline_outbox WHERE dedup_key = $1`, dedupKey).
		Scan(&attempts, &lastError); err != nil {
		t.Fatalf("load retry-preserved outbox row: %v", err)
	}

	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}

	if lastError == "" {
		t.Error("last_error is empty after failed relay dispatch")
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 1 {
		t.Fatalf("dedup tasks after relay recovery = %d, want 1", n)
	}

	var remaining int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE dedup_key = $1`, dedupKey).Scan(&remaining); err != nil {
		t.Fatalf("count remaining outbox rows: %v", err)
	}

	if remaining != 0 {
		t.Fatalf("remaining outbox rows = %d, want 0 after successful dispatch", remaining)
	}
}

// TestHandleIntelPromote_CommitsProjectionLinkAndPostPublishEdge pins the
// post-projection lifecycle commit: the monotonic projection marker and the
// fan-out edge become durable together before the relay can dispatch them.
func TestHandleIntelPromote_CommitsProjectionLinkAndPostPublishEdge(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	domainUUID := uuid.New()
	promoter := &countingIntelPromoter{domainID: domainUUID, action: "updated"}
	oldPromoters := intelPromoters
	intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

	t.Cleanup(func() { intelPromoters = oldPromoters })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "promote-lifecycle")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "promote-lifecycle-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusAutoPublished}); err != nil {
		t.Fatalf("mark record auto_published: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  record.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelPromote(t.Context(), asynq.NewTask(TypeIntelPromote, payload)); err != nil {
		t.Fatalf("HandleIntelPromote: %v", err)
	}

	if promoter.calls != 1 {
		t.Fatalf("promoter calls = %d, want 1", promoter.calls)
	}

	assertIntelProjectionLink(t, database, record.ID, intelPipelineTestEntityScholarship, domainUUID.String())
	assertIntelPostPublishEdge(t, database, record.ID, domainUUID.String(), intelPipelineTestEntityScholarship)

	if n := len(pendingTasks(t, inspector, TypeIntelPostPublish)); n != 0 {
		t.Fatalf("post-publish tasks before relay drain = %d, want 0", n)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPostPublish)); n != 1 {
		t.Fatalf("post-publish tasks after relay drain = %d, want 1", n)
	}
}

// setupIntelRecrawlFixture installs an existing intel record and a one-record
// fake extraction pass for the same source/external key. It centralizes the
// live-database fixture shared by the machine/projected/human lifecycle tests.
func setupIntelRecrawlFixture(t *testing.T, prefix, status string, oldRaw []byte, result IntelExtractResult, projected bool) (*db.DB, *asynq.Inspector, gen.IntelRecord, *asynq.Task) {
	t.Helper()

	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)
	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOnTopic, nil
	})

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, prefix)
	externalKey := prefix + "-key"

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       externalKey,
		Extracted:         oldRaw,
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.8,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create existing record: %v", err)
	}

	if status != intelStatusExtracted {
		if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: status}); err != nil {
			t.Fatalf("set existing record status %s: %v", status, err)
		}
	}

	if projected {
		if err := intelDocStore.UpsertIntelProjectionLink(t.Context(), gen.UpsertIntelProjectionLinkParams{
			IntelRecordID: record.ID,
			EntityType:    intelPipelineTestEntityScholarship,
			DomainID:      pgtype.UUID{Bytes: uuid.New(), Valid: true},
		}); err != nil {
			t.Fatalf("upsert projection link: %v", err)
		}
	}

	result.ExternalKey = externalKey
	ext := &fakeIntelExtractor{results: []IntelExtractResult{result}}
	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	return database, inspector, record, asynq.NewTask(TypeIntelExtract, payload)
}

// TestIntelExtractRecrawl_MachineRowUpdatesAndRequeuesDedup pins the core
// same-key update semantic: a machine-owned pre-projection row receives the
// fresh extraction and re-enters the dedup edge instead of being skipped as a
// duplicate.
func TestIntelExtractRecrawl_MachineRowUpdatesAndRequeuesDedup(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Old Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Updated Scholarship"})

	database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-machine", intelStatusExtracted, oldRaw, IntelExtractResult{
		RawExtraction:     newRaw,
		ConfidenceOverall: 0.95,
	}, false)

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	var status, title string

	var generation int64
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status, extracted->'title'->>'value', pipeline_generation FROM intel_records WHERE id = $1`, record.ID).Scan(&status, &title, &generation); err != nil {
		t.Fatalf("load recrawled record: %v", err)
	}

	if generation != 2 {
		t.Errorf("pipeline generation = %d, want 2 after changed re-crawl", generation)
	}

	if status != intelStatusExtracted {
		t.Errorf("status = %q, want extracted", status)
	}

	if title != "Updated Scholarship" {
		t.Errorf("title = %q, want fresh extraction", title)
	}

	dedupTasks := pendingTasks(t, inspector, TypeIntelDedup)
	if n := len(dedupTasks); n != 1 {
		t.Errorf("dedup tasks = %d, want 1", n)
	} else {
		assertRecordTaskGeneration(t, dedupTasks, 2)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Errorf("promote tasks = %d, want 0 before projection", n)
	}
}

// TestIntelExtractRecrawl_ProjectedRowGoesStraightToPromote proves the
// projection link disambiguates post-projection status='extracted': even an
// unchanged re-crawl routes to promote so the promoter can verify freshness,
// while a changed re-crawl both updates the extraction and reprojects.
func TestIntelExtractRecrawl_ProjectedRowGoesStraightToPromote(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Projected Scholarship"})
	changedRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Projected Scholarship Updated"})

	for _, tc := range []struct {
		name        string
		raw         []byte
		wantChanged bool
	}{
		{name: "unchanged verifies projection freshness", raw: oldRaw, wantChanged: false},
		{name: "changed updates and reprojects", raw: changedRaw, wantChanged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-projected-"+tc.name, intelStatusExtracted, oldRaw, IntelExtractResult{
				RawExtraction:     tc.raw,
				ConfidenceOverall: 0.95,
			}, true)

			if err := HandleIntelExtract(t.Context(), task); err != nil {
				t.Fatalf("HandleIntelExtract: %v", err)
			}

			drainIntelPipelineOutbox(t)

			var sameExtraction bool

			var status, title string

			var generation int64
			if err := database.Writer.QueryRow(t.Context(),
				`SELECT extracted = $2::jsonb, status, extracted->'title'->>'value', pipeline_generation FROM intel_records WHERE id = $1`, record.ID, oldRaw).
				Scan(&sameExtraction, &status, &title, &generation); err != nil {
				t.Fatalf("load projected recrawl record: %v", err)
			}

			wantGeneration := int64(1)
			if tc.wantChanged {
				wantGeneration = 2
			}

			if generation != wantGeneration {
				t.Errorf("pipeline generation = %d, want %d", generation, wantGeneration)
			}

			if sameExtraction == tc.wantChanged {
				t.Errorf("extraction changed mismatch: same=%v wantChanged=%v title=%q", sameExtraction, tc.wantChanged, title)
			}

			if status != intelStatusExtracted {
				t.Errorf("status = %q, want extracted", status)
			}

			promoteTasks := pendingTasks(t, inspector, TypeIntelPromote)
			if n := len(promoteTasks); n != 1 {
				t.Errorf("promote tasks = %d, want 1", n)
			} else {
				assertRecordTaskGeneration(t, promoteTasks, wantGeneration)
			}

			if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
				t.Errorf("dedup tasks = %d, want 0 after projection", n)
			}
		})
	}
}

// TestIntelExtractRecrawl_HumanAndTerminalRowsNotOverwritten proves same-key
// source updates cannot silently rewrite rows owned by editorial review or
// already closed negatively. They are neither merged nor requeued by the
// machine lane.
func TestIntelExtractRecrawl_HumanAndTerminalRowsNotOverwritten(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Human-owned Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Machine-overwrite Attempt"})

	for _, status := range []string{intelStatusReviewRequired, intelStatusApproved, intelStatusRejected, intelStatusOffTopic} {
		t.Run(status, func(t *testing.T) {
			database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-protected-"+status, status, oldRaw, IntelExtractResult{
				RawExtraction:     newRaw,
				ConfidenceOverall: 0.99,
			}, false)

			if err := HandleIntelExtract(t.Context(), task); err != nil {
				t.Fatalf("HandleIntelExtract: %v", err)
			}

			drainIntelPipelineOutbox(t)

			var sameExtraction bool

			var gotStatus string
			if err := database.Writer.QueryRow(t.Context(),
				`SELECT extracted = $2::jsonb, status FROM intel_records WHERE id = $1`, record.ID, oldRaw).
				Scan(&sameExtraction, &gotStatus); err != nil {
				t.Fatalf("load protected record: %v", err)
			}

			if !sameExtraction {
				t.Errorf("protected row extraction was overwritten for status %q", status)
			}

			if gotStatus != status {
				t.Errorf("status = %q, want %q", gotStatus, status)
			}

			var edgeCount int
			if err := database.Writer.QueryRow(t.Context(),
				`SELECT count(*) FROM intel_pipeline_outbox WHERE payload->>'record_id' = $1`, record.ID.String()).Scan(&edgeCount); err != nil {
				t.Fatalf("count protected-row outbox edges: %v", err)
			}

			if edgeCount != 0 {
				t.Errorf("outbox edges = %d, want 0 for protected row", edgeCount)
			}

			if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
				t.Errorf("dedup tasks = %d, want 0", n)
			}

			if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
				t.Errorf("promote tasks = %d, want 0", n)
			}
		})
	}
}

// TestIntelExtractRecrawl_AssistedReviewParksUpdatedRow proves assist review
// pressure applies to machine-owned re-crawls too: the fresh data is kept for
// the reviewer, the row is parked atomically with a machine audit entry, and
// a duplicate extraction retry cannot double-write that audit entry.
func TestIntelExtractRecrawl_AssistedReviewParksUpdatedRow(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Old Assisted Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Contradicted Assisted Scholarship"})

	database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-assisted", intelStatusExtracted, oldRaw, IntelExtractResult{
		RawExtraction:     newRaw,
		ConfidenceOverall: 0.9,
		Confidence:        []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":true,"review_reasons":["support_contradicted:title"]}`),
		Evidence:          []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
		RequiresReview:    true,
		ReviewReason:      "support_contradicted:title",
	}, false)

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("first HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	var status, title string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status, extracted->'title'->>'value' FROM intel_records WHERE id = $1`, record.ID).Scan(&status, &title); err != nil {
		t.Fatalf("load assisted recrawl record: %v", err)
	}

	if status != intelStatusReviewRequired {
		t.Errorf("status = %q, want review_required", status)
	}

	if title != "Contradicted Assisted Scholarship" {
		t.Errorf("title = %q, want fresh extraction preserved for reviewer", title)
	}

	var auditCount int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log WHERE intel_record_id = $1 AND action = 'route_to_review'`, record.ID).Scan(&auditCount); err != nil {
		t.Fatalf("count review audit entries: %v", err)
	}

	if auditCount != 1 {
		t.Fatalf("route_to_review audit entries = %d, want 1", auditCount)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Errorf("dedup tasks = %d, want 0 while review owns the row", n)
	}

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("duplicate HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log WHERE intel_record_id = $1 AND action = 'route_to_review'`, record.ID).Scan(&auditCount); err != nil {
		t.Fatalf("recount review audit entries: %v", err)
	}

	if auditCount != 1 {
		t.Fatalf("route_to_review audit entries after duplicate retry = %d, want 1", auditCount)
	}
}

// TestIntelExtractRecrawl_HistoricalReviewPressure distinguishes a fresh
// passing assessment from an unassessed overwrite. A row carrying old
// review-required diagnostics may resume automation only when the new payload
// was actually assessed and passed; an unassessed payload must not silently
// erase that review pressure.
func TestIntelExtractRecrawl_HistoricalReviewPressure(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Old Assisted Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Updated Assisted Scholarship"})
	historicalConfidence := []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":true,"review_reasons":["support_uncertain:title"]}`)
	passingConfidence := []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":false,"review_reasons":[]}`)

	cases := []struct {
		name          string
		newConfidence []byte
		wantStatus    string
		wantDedup     int
		wantAudit     int
	}{
		{name: "fresh passing assessment clears machine pressure", newConfidence: passingConfidence, wantStatus: intelStatusExtracted, wantDedup: 1, wantAudit: 0},
		{name: "unassessed payload preserves review pressure", newConfidence: []byte(`{}`), wantStatus: intelStatusReviewRequired, wantDedup: 0, wantAudit: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-assessment-"+tc.name, intelStatusExtracted, oldRaw, IntelExtractResult{
				RawExtraction:     newRaw,
				ConfidenceOverall: 0.95,
				Confidence:        tc.newConfidence,
				Evidence:          []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
			}, false)

			if _, err := database.Writer.Exec(t.Context(),
				`UPDATE intel_records SET confidence = $2 WHERE id = $1`, record.ID, historicalConfidence); err != nil {
				t.Fatalf("install historical diagnostic envelope: %v", err)
			}

			if err := HandleIntelExtract(t.Context(), task); err != nil {
				t.Fatalf("HandleIntelExtract: %v", err)
			}

			drainIntelPipelineOutbox(t)

			var status string
			if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
				t.Fatalf("load record status: %v", err)
			}

			if status != tc.wantStatus {
				t.Errorf("status = %q, want %q", status, tc.wantStatus)
			}

			if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != tc.wantDedup {
				t.Errorf("dedup tasks = %d, want %d", n, tc.wantDedup)
			}

			var auditCount int
			if err := database.Writer.QueryRow(t.Context(),
				`SELECT count(*) FROM intel_review_log WHERE intel_record_id = $1 AND action = 'route_to_review'`, record.ID).Scan(&auditCount); err != nil {
				t.Fatalf("count route_to_review audit entries: %v", err)
			}

			if auditCount != tc.wantAudit {
				t.Errorf("route_to_review audit entries = %d, want %d", auditCount, tc.wantAudit)
			}
		})
	}
}

// TestIntelApplyExistingRecrawl_StaleProjectionRepublishes proves freshness
// re-crawls are not swallowed by the terminal-state guard: a stale row is a
// freshness-decayed projection state, so even an identical payload verifies
// back to published and resumes idempotent promotion.
func TestIntelApplyExistingRecrawl_StaleProjectionRepublishes(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "stale-projection-recrawl")
	extracted := []byte(`{"title":{"value":"Stale Scholarship","confidence":0.9,"evidence":"Stale Scholarship"}}`)

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "stale-projection-recrawl-key",
		Extracted:         extracted,
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusStale}); err != nil {
		t.Fatalf("mark record stale: %v", err)
	}

	domainID, err := scanUUID("00000000-0000-0000-0000-000000000005")
	if err != nil {
		t.Fatalf("scan domain id: %v", err)
	}

	if err := intelDocStore.UpsertIntelProjectionLink(t.Context(), gen.UpsertIntelProjectionLinkParams{
		IntelRecordID: record.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		DomainID:      domainID,
	}); err != nil {
		t.Fatalf("upsert projection link: %v", err)
	}

	route, err := intelApplyExistingRecrawl(t.Context(), record, gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       record.ExternalKey,
		Extracted:         extracted,
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	}, intelStatusExtracted, TypeIntelDedup, rawDoc.ChannelID.String(), false, "")
	if err != nil {
		t.Fatalf("intelApplyExistingRecrawl: %v", err)
	}

	if route.Skip {
		t.Fatalf("stale projection re-crawl skipped: %s", route.SkipReason)
	}

	if route.TargetStatus != intelStatusPublished {
		t.Fatalf("target status = %q, want published", route.TargetStatus)
	}

	if route.EdgeTaskType != TypeIntelPromote {
		t.Fatalf("edge = %q, want promote", route.EdgeTaskType)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load recrawled record: %v", err)
	}

	if status != intelStatusPublished {
		t.Fatalf("status = %q, want published", status)
	}

	var edgeCount int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPromote, record.ID.String()).Scan(&edgeCount); err != nil {
		t.Fatalf("count promote outbox rows: %v", err)
	}

	if edgeCount != 1 {
		t.Fatalf("promote outbox edges = %d, want 1", edgeCount)
	}
}

// TestHandleIntelRefreshFreshness_LinkedProjectionUsesChannelRecrawl proves
// the projection-aware freshness sweep picks linked extracted rows and
// re-fetches their originating channel rather than falling back to the
// source-level legacy crawl.
func TestHandleIntelRefreshFreshness_LinkedProjectionUsesChannelRecrawl(t *testing.T) {
	_, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "freshness-channel-recrawl")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "freshness-channel-recrawl-key",
		Extracted:         []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	domainID, err := scanUUID("00000000-0000-0000-0000-000000000004")
	if err != nil {
		t.Fatalf("scan domain id: %v", err)
	}

	if err := intelDocStore.UpsertIntelProjectionLink(t.Context(), gen.UpsertIntelProjectionLinkParams{
		IntelRecordID: record.ID,
		EntityType:    intelPipelineTestEntityScholarship,
		DomainID:      domainID,
	}); err != nil {
		t.Fatalf("upsert projection link: %v", err)
	}

	if err := intelDocStore.UpdateIntelRecordFreshness(t.Context(), gen.UpdateIntelRecordFreshnessParams{ID: record.ID, FreshnessScore: 20}); err != nil {
		t.Fatalf("lower record freshness: %v", err)
	}

	if err := HandleIntelRefreshFreshness(t.Context(), asynq.NewTask(TypeIntelRefreshFreshness, []byte(`{}`))); err != nil {
		t.Fatalf("HandleIntelRefreshFreshness: %v", err)
	}

	foundChannel := false

	for _, info := range pendingTasks(t, inspector, TypeIntelFetchChannel) {
		var payload intelChannelPayload
		if err := json.Unmarshal(info.Payload, &payload); err != nil {
			t.Fatalf("decode fetch-channel payload: %v", err)
		}

		if payload.ChannelID == rawDoc.ChannelID.String() {
			foundChannel = true
		}
	}

	if !foundChannel {
		t.Fatalf("freshness sweep did not enqueue fetch_channel for linked projection channel %s", rawDoc.ChannelID.String())
	}

	for _, info := range pendingTasks(t, inspector, TypeIntelFetchSource) {
		var payload intelSourcePayload
		if err := json.Unmarshal(info.Payload, &payload); err != nil {
			t.Fatalf("decode fetch-source payload: %v", err)
		}

		if payload.SourceID == src.ID.String() {
			t.Fatalf("freshness sweep used legacy fetch_source for channel-stamped source %s", src.ID.String())
		}
	}
}

// TestIntelCreateReviewStubLifecycle proves extraction failure stubs enter the
// human queue atomically and that the duplicate path repairs only the exact
// stranded empty-stub shape — never an externally repaired non-empty row.
func TestIntelCreateReviewStubLifecycle(t *testing.T) {
	t.Run("initial insert is review required", func(t *testing.T) {
		database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)
		src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "review-stub-insert")

		if err := intelCreateReviewStub(t.Context(), src.ID, rawDoc.ID, intelPipelineTestEntityScholarship, "test_failure", "detail"); err != nil {
			t.Fatalf("intelCreateReviewStub: %v", err)
		}

		var status string
		if err := database.Writer.QueryRow(t.Context(),
			`SELECT status FROM intel_records WHERE source_id = $1 AND external_key = $2`, src.ID, "raw:"+rawDoc.ID.String()).Scan(&status); err != nil {
			t.Fatalf("load review stub: %v", err)
		}

		if status != intelStatusReviewRequired {
			t.Errorf("status = %q, want review_required", status)
		}
	})

	t.Run("existing extraction row lifecycle", func(t *testing.T) {
		tests := []struct {
			name       string
			extracted  []byte
			seedErr    string
			callErr    string
			wantStatus string
		}{
			{
				name:       "stranded empty stub is recovered",
				extracted:  []byte(`{}`),
				seedErr:    "seed stranded stub",
				callErr:    "intelCreateReviewStub recovery",
				wantStatus: intelStatusReviewRequired,
			},
			{
				name:       "externally repaired extraction is not forced back",
				extracted:  []byte(`{"title":{"value":"Externally repaired","confidence":0.9,"evidence":"Externally repaired"}}`),
				seedErr:    "seed repaired extraction",
				callErr:    "intelCreateReviewStub duplicate",
				wantStatus: intelStatusExtracted,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)
				src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "review-stub-"+tc.name)

				if _, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
					SourceID:      src.ID,
					RawDocumentID: rawDoc.ID,
					EntityType:    intelPipelineTestEntityScholarship,
					ExternalKey:   "raw:" + rawDoc.ID.String(),
					Extracted:     tc.extracted,
					Confidence:    []byte(`{}`),
					Evidence:      []byte(`{}`),
					GeoSpaceIds:   []pgtype.UUID{},
				}); err != nil {
					t.Fatalf("%s: %v", tc.seedErr, err)
				}

				if err := intelCreateReviewStub(t.Context(), src.ID, rawDoc.ID, intelPipelineTestEntityScholarship, "test_failure", "detail"); err != nil {
					t.Fatalf("%s: %v", tc.callErr, err)
				}

				assertIntelRecordStatusForRawDoc(t, database, src.ID, rawDoc.ID, tc.wantStatus)
			})
		}
	})
}

// TestIntelCommitProjectionLifecycle_RecrawlGenerationRecovery serializes
// the projection-marker commit against ingestion. It simulates the race where
// a promote delivery read generation 1, a re-crawl then committed generation
// 2 and restarted upstream edges, and only afterwards the promoter lifecycle
// commit creates the projection link. The commit must close the gap by writing
// a fresh generation-2 promote edge in the same transaction as the marker.
// The intermediate generation-1 projection must not fan out before that
// recovery pass applies the current payload.
func TestIntelCommitProjectionLifecycle_RecrawlGenerationRecovery(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "projection-generation-recovery")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "projection-generation-recovery-key",
		Extracted:         []byte(`{"title":{"value":"Old Scholarship","confidence":0.9,"evidence":"Old Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	updatedExtraction := []byte(`{"title":{"value":"Fresh Scholarship","confidence":0.9,"evidence":"Fresh Scholarship"}}`)
	if err := intelDocStore.UpdateIntelRecordRecrawl(t.Context(), gen.UpdateIntelRecordRecrawlParams{
		ID:                record.ID,
		RawDocumentID:     rawDoc.ID,
		Extracted:         updatedExtraction,
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		Status:            intelStatusExtracted,
	}); err != nil {
		t.Fatalf("increment ingestion generation: %v", err)
	}

	domainUUID := uuid.New()

	needsPostPublish, err := intelCommitProjectionLifecycle(t.Context(), record.ID, record.ID.String(), record, IntelPromoteResult{
		DomainID: domainUUID,
		Action:   "updated",
	}, rawDoc.ChannelID.String(), "")
	if err != nil {
		t.Fatalf("intelCommitProjectionLifecycle: %v", err)
	}

	if needsPostPublish {
		t.Fatal("needsPostPublish = true, want false for a projection written from a stale ingestion generation")
	}

	var generation int64
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT coalesce((payload->>'generation')::bigint, 0) FROM intel_pipeline_outbox
		WHERE task_type = $1 AND payload->>'record_id' = $2`, TypeIntelPromote, record.ID.String()).Scan(&generation); err != nil {
		t.Fatalf("load recovery promote edge generation: %v", err)
	}

	if generation != 2 {
		t.Fatalf("recovery promote edge generation = %d, want 2", generation)
	}

	var postPublishEdges int
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT count(*) FROM intel_pipeline_outbox
		WHERE task_type = $1 AND payload->>'record_id' = $2`, TypeIntelPostPublish, record.ID.String()).Scan(&postPublishEdges); err != nil {
		t.Fatalf("count post-publish edges: %v", err)
	}

	if postPublishEdges != 0 {
		t.Fatalf("post-publish edges = %d, want 0 for a stale-generation projection", postPublishEdges)
	}
}

// TestIntelCommitProjectionLifecycle_HumanOwnedProjectionSuppressesFanout
// covers the race where a promote delivery starts while the row is promotable
// but machine/human review routing wins before the projection lifecycle
// commits. The link records the factual projection, yet the row must not leak
// into public fan-out or write a machine recovery edge while human-owned.
func TestIntelCommitProjectionLifecycle_HumanOwnedProjectionSuppressesFanout(t *testing.T) {
	database, srcStore, intelDocStore, _ := wireIntelChannelDeps(t)

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "projection-human-owned")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "projection-human-owned-key",
		Extracted:         []byte(`{"title":{"value":"Human Owned Scholarship","confidence":0.9,"evidence":"Human Owned Scholarship"}}`),
		Confidence:        []byte(`{}`),
		Evidence:          []byte(`{}`),
		ConfidenceOverall: 0.95,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create record: %v", err)
	}

	recordSnapshot := record

	if err := intelDocStore.UpdateIntelRecordStatus(t.Context(), gen.UpdateIntelRecordStatusParams{ID: record.ID, Status: intelStatusReviewRequired}); err != nil {
		t.Fatalf("move record to human review: %v", err)
	}

	domainUUID := uuid.New()

	needsPostPublish, err := intelCommitProjectionLifecycle(t.Context(), record.ID, record.ID.String(), recordSnapshot, IntelPromoteResult{
		DomainID: domainUUID,
		Action:   "created",
	}, rawDoc.ChannelID.String(), "")
	if err != nil {
		t.Fatalf("intelCommitProjectionLifecycle: %v", err)
	}

	if needsPostPublish {
		t.Fatal("needsPostPublish = true, want false for a human-owned record")
	}

	if _, err := intelDocStore.GetIntelProjectionLink(t.Context(), record.ID); err != nil {
		t.Fatalf("projection link must still record the factual projection: %v", err)
	}

	var edgeCount int
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT count(*) FROM intel_pipeline_outbox
		WHERE payload->>'record_id' = $1`, record.ID.String()).Scan(&edgeCount); err != nil {
		t.Fatalf("count lifecycle outbox edges: %v", err)
	}

	if edgeCount != 0 {
		t.Fatalf("lifecycle outbox edges = %d, want 0 while the row is human-owned", edgeCount)
	}
}

// TestHandleIntelPromote_VerifiedMissingLinkStillRecoversFanout covers the
// crash window that motivated the projection marker: the first delivery can
// commit the domain projection and then die before lifecycle metadata commits.
// The retry promoter correctly reports verified (no field diff), but the
// missing link proves recovery is incomplete, so the post-publish edge must
// still be written. Once the link exists, later verified deliveries do not
// duplicate that fan-out.
func TestHandleIntelPromote_VerifiedMissingLinkStillRecoversFanout(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	domainUUID := uuid.New()
	promoter := &countingIntelPromoter{domainID: domainUUID, action: "verified"}
	oldPromoters := intelPromoters
	intelPromoters = map[string]IntelPromoterPort{intelPipelineTestEntityScholarship: promoter}

	t.Cleanup(func() { intelPromoters = oldPromoters })

	src, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "promote-verified-recovery")

	record, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          src.ID,
		RawDocumentID:     rawDoc.ID,
		EntityType:        intelPipelineTestEntityScholarship,
		ExternalKey:       "promote-verified-recovery-key",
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
	task := asynq.NewTask(TypeIntelPromote, payload)

	if err := HandleIntelPromote(t.Context(), task); err != nil {
		t.Fatalf("first HandleIntelPromote: %v", err)
	}

	var outboxRows int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelPostPublish, record.ID.String()).Scan(&outboxRows); err != nil {
		t.Fatalf("count recovery post-publish edges: %v", err)
	}

	if outboxRows != 1 {
		t.Fatalf("post-publish outbox rows after missing-link verified promote = %d, want 1", outboxRows)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPostPublish)); n != 1 {
		t.Fatalf("post-publish tasks after recovery drain = %d, want 1", n)
	}

	if err := HandleIntelPromote(t.Context(), task); err != nil {
		t.Fatalf("second HandleIntelPromote: %v", err)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPostPublish)); n != 1 {
		t.Fatalf("post-publish tasks after fixed-point verified promote = %d, want still 1", n)
	}
}

// TestIntelExtractRecrawl_OffTopicTransitionsUnprojectedMachineRow pins the
// relevance boundary: an unprojected machine row can move into the terminal
// off_topic state on re-crawl, while the human/projected ownership rules still
// sit outside the classifier.
func TestIntelExtractRecrawl_OffTopicTransitionsUnprojectedMachineRow(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Canada Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Celebrity Gossip"})

	database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-offtopic-machine", intelStatusExtracted, oldRaw, IntelExtractResult{
		RawExtraction:     newRaw,
		ConfidenceOverall: 0.95,
	}, false)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOffTopic, nil
	})

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	var status string

	var extracted []byte
	if err := database.Writer.QueryRow(t.Context(), `SELECT status, extracted FROM intel_records WHERE id = $1`, record.ID).Scan(&status, &extracted); err != nil {
		t.Fatalf("load off-topic recrawl row: %v", err)
	}

	if status != intelStatusOffTopic {
		t.Errorf("status = %q, want off_topic", status)
	}

	if !pipeline.JSONEqual(extracted, newRaw) {
		t.Errorf("extracted = %s, want latest off-topic payload %s", extracted, newRaw)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Fatalf("dedup tasks = %d, want 0 for terminal off-topic row", n)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 0 {
		t.Fatalf("promote tasks = %d, want 0 for unprojected off-topic row", n)
	}
}

// TestIntelExtractRecrawl_OffTopicDoesNotUnpublishProjection documents the
// deliberate no-demote boundary: relevance can close pre-projection machine
// rows, but it does not unpublish or strand a row that already has projection
// output. The latest payload re-enters promote so downstream merge rules stay
// authoritative.
func TestIntelExtractRecrawl_OffTopicDoesNotUnpublishProjection(t *testing.T) {
	oldRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Canada Scholarship"})
	newRaw := marshalCuratedExtraction(t, map[string]any{intelExtractionKeyTitle: "Celebrity Gossip"})

	database, inspector, record, task := setupIntelRecrawlFixture(t, "recrawl-offtopic-projected", intelStatusExtracted, oldRaw, IntelExtractResult{
		RawExtraction:     newRaw,
		ConfidenceOverall: 0.95,
	}, true)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOffTopic, nil
	})

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, record.ID).Scan(&status); err != nil {
		t.Fatalf("load projected off-topic recrawl row: %v", err)
	}

	if status != intelStatusExtracted {
		t.Errorf("status = %q, want projected machine state preserved", status)
	}

	drainIntelPipelineOutbox(t)

	if n := len(pendingTasks(t, inspector, TypeIntelPromote)); n != 1 {
		t.Fatalf("promote tasks = %d, want 1 for projected re-crawl", n)
	}
}

func mustUpsertIntelPipelineOutbox(t *testing.T, store *stores.Store, dedupKey, taskType string, payload []byte) {
	t.Helper()

	if err := store.UpsertIntelPipelineOutbox(t.Context(), gen.UpsertIntelPipelineOutboxParams{
		DedupKey: dedupKey,
		TaskType: taskType,
		Payload:  payload,
	}); err != nil {
		t.Fatalf("upsert outbox generation %s: %v", dedupKey, err)
	}
}

func mustFindDueIntelPipelineOutboxRow(t *testing.T, store *stores.Store, dedupKey string) gen.IntelPipelineOutbox {
	t.Helper()

	rows, err := store.ListDueIntelPipelineOutbox(t.Context(), 10)
	if err != nil {
		t.Fatalf("list due outbox rows: %v", err)
	}

	for _, row := range rows {
		if row.DedupKey == dedupKey {
			return row
		}
	}

	t.Fatalf("outbox row %q not found", dedupKey)

	return gen.IntelPipelineOutbox{}
}

func mustDeleteIntelPipelineOutbox(t *testing.T, store *stores.Store, rowID pgtype.UUID, payload []byte, label string) {
	t.Helper()

	if err := store.DeleteIntelPipelineOutbox(t.Context(), gen.DeleteIntelPipelineOutboxParams{
		ID:      rowID,
		Payload: payload,
	}); err != nil {
		t.Fatalf("conditional delete %s generation: %v", label, err)
	}
}

func assertIntelPipelineOutboxGeneration(t *testing.T, database *db.DB, dedupKey string, wantPayload []byte) {
	t.Helper()

	var count int

	var surviving []byte
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*)::int, coalesce((SELECT payload::text FROM intel_pipeline_outbox WHERE dedup_key = $1), '') FROM intel_pipeline_outbox WHERE dedup_key = $1`,
		dedupKey).Scan(&count, &surviving); err != nil {
		t.Fatalf("count surviving generation: %v", err)
	}

	if count != 1 {
		t.Fatalf("rows after stale conditional delete = %d, want 1", count)
	}

	if !pipeline.JSONEqual(surviving, wantPayload) {
		t.Fatalf("surviving payload = %s, want newer generation %s", surviving, wantPayload)
	}
}

func assertIntelPipelineOutboxRowCount(t *testing.T, database *db.DB, dedupKey string, want int) {
	t.Helper()

	var count int
	if err := database.Writer.QueryRow(t.Context(), `SELECT count(*)::int FROM intel_pipeline_outbox WHERE dedup_key = $1`, dedupKey).Scan(&count); err != nil {
		t.Fatalf("count rows after correct conditional delete: %v", err)
	}

	if count != want {
		t.Fatalf("rows after correct conditional delete = %d, want %d", count, want)
	}
}

// TestIntelPipelineOutboxConditionalDeletePreservesNewerGeneration directly
// pins the relay race guard: once a producer upserts a newer payload for the
// same logical edge, the relay that read the older generation must not delete
// it after enqueueing the older delivery.
func TestIntelPipelineOutboxConditionalDeletePreservesNewerGeneration(t *testing.T) {
	database, _, intelDocStore, _ := wireIntelChannelDeps(t)

	oldPayload := []byte(`{"version":"v1","record_id":"11111111-1111-4111-8111-111111111111"}`)
	newPayload := []byte(`{"version":"v1","record_id":"22222222-2222-4222-8222-222222222222"}`)
	dedupKey := "record:intel:dedup:conditional-delete-test"

	mustUpsertIntelPipelineOutbox(t, intelDocStore, dedupKey, TypeIntelDedup, oldPayload)
	relayRow := mustFindDueIntelPipelineOutboxRow(t, intelDocStore, dedupKey)
	mustUpsertIntelPipelineOutbox(t, intelDocStore, dedupKey, TypeIntelDedup, newPayload)

	mustDeleteIntelPipelineOutbox(t, intelDocStore, relayRow.ID, relayRow.Payload, "old")
	assertIntelPipelineOutboxGeneration(t, database, dedupKey, newPayload)

	mustDeleteIntelPipelineOutbox(t, intelDocStore, relayRow.ID, newPayload, "new")
	assertIntelPipelineOutboxRowCount(t, database, dedupKey, 0)
}

func TestIntelPostPublishSearchEntityTypeMatrix(t *testing.T) {
	t.Parallel()

	want := map[string]string{ //nolint:gosec // G101: entity-type names, not credentials
		intelPipelineTestEntityScholarship: intelPipelineTestEntityScholarship,
		"wiki_page":                        "wiki_page",
		intelEntityVisa:                    "visa_route",
		"university_course":                "course",
		"university":                       "space",
		"credential_pathway":               "credential_pathway",
		"housing":                          "housing_guide",
		"language_test_requirement":        "language_test_requirement",
	}
	for entityType, searchType := range want {
		if got := intelPostPublishSearchEntityType(entityType); got != searchType {
			t.Errorf("intelPostPublishSearchEntityType(%q) = %q, want %q", entityType, got, searchType)
		}
	}

	for _, entityType := range []string{intelPipelineTestEntityJob, "cost_of_living", "tax", "community_org", intelEntityRemittance, intelEntityNews, intelExtractionEntityArticle, "event", "dataset", "travel_routes", intelPipelineTestEntityGrants, "admission", "banking", "work_career", "health_insurance", "culture_lifestyle", "internship", "import_export", "unknown"} {
		if got := intelPostPublishSearchEntityType(entityType); got != "" {
			t.Errorf("intelPostPublishSearchEntityType(%q) = %q, want unsupported", entityType, got)
		}
	}
}
