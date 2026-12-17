package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/follows"
	"github.com/jedafe/japa/internal/intelligence/sources"
	"github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/reports"
	"github.com/jedafe/japa/internal/worker"
)

func authedReviewRequest(method, target, paramName, recordID, body string, userID pgtype.UUID) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(paramName, recordID)

	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	r = r.WithContext(context.WithValue(r.Context(), auth.UserContextKey, &auth.AuthenticatedUser{UserID: userID}))

	return r
}

func createReviewRecord(t *testing.T, store *stores.Store, sourceID, rawDocumentID pgtype.UUID, suffix, key string) gen.IntelRecord {
	t.Helper()

	rec, err := store.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:          sourceID,
		RawDocumentID:     rawDocumentID,
		EntityType:        "scholarship",
		ExternalKey:       "review-" + key + "-" + suffix,
		Extracted:         json.RawMessage(`{"title":"Review moderation scholarship","deadline":"2027-01-01"}`),
		Confidence:        json.RawMessage(`{"title":0.9}`),
		Evidence:          json.RawMessage(`{}`),
		ConfidenceOverall: 0.9,
		GeoSpaceIds:       []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create intel record: %v", err)
	}

	if moved, err := store.TransitionIntelRecordStatus(t.Context(), rec.ID, "extracted", "review_required"); err != nil || !moved {
		t.Fatalf("move record to review_required: moved=%v err=%v", moved, err)
	}

	return rec
}

func countPendingType(t *testing.T, inspector *asynq.Inspector, taskType string) int {
	t.Helper()

	tasks, err := inspector.ListPendingTasks("default", asynq.PageSize(20))
	if err != nil {
		t.Fatalf("list pending asynq tasks: %v", err)
	}

	count := 0
	for _, task := range tasks {
		if task.Type == taskType {
			count++
		}
	}

	return count
}

func countRecordOutboxType(t *testing.T, database *db.DB, recordID pgtype.UUID, taskType string) int {
	t.Helper()

	var count int
	if err := database.Writer.QueryRow(t.Context(), `
		SELECT count(*) FROM intel_pipeline_outbox
		WHERE task_type = $1 AND payload->>'record_id' = $2`, taskType, recordID.String()).Scan(&count); err != nil {
		t.Fatalf("count record outbox tasks: %v", err)
	}

	return count
}

// TestReviewModerationMutations_LiveDB exercises the previously unverified
// review-mutation chain end to end: edit merges extraction and writes a review
// log, approve atomically transitions + writes the durable promote edge,
// duplicate approve is a conflict, approved records can be re-queued for
// promotion, reject uses
// the same guarded transition without queueing promotion, and terminal records
// are not editable.
func TestReviewModerationMutations_LiveDB(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}
	ctx := t.Context()

	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	intelStore := stores.NewStore(database)
	sourceSvc := sources.NewService(sources.NewStore(database))
	client, inspector := newTestAsynqClient(t)
	h := &Handlers{intelStores: intelStore, asynqClient: client}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userID pgtype.UUID
	if err := database.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"reviewmod_"+suffix, "reviewmod_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("insert reviewer user: %v", err)
	}

	source, err := sourceSvc.Create(ctx, gen.CreateIntelSourceParams{
		Name:               "Review Moderation Test Source " + suffix,
		Domain:             "review-moderation-" + suffix + ".example.test",
		SourceUrl:          "https://review-moderation-" + suffix + ".example.test/feed",
		Category:           "scholarship",
		SourceType:         "static",
		TrustLevel:         3,
		CrawlMethod:        "rss",
		CrawlFrequency:     "daily",
		CrawlFrequencyMins: 1440,
		RobotsPolicy:       []byte("{}"),
		ProviderConfig:     []byte("{}"),
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("create review test source: %v", err)
	}
	sourceID := source.ID
	rawDoc, err := intelStore.CreateIntelRawDocument(ctx, gen.CreateIntelRawDocumentParams{
		SourceID:    sourceID,
		Url:         "https://example.test/review-moderation-" + suffix,
		HttpStatus:  200,
		HttpHeaders: json.RawMessage(`{}`),
		Body:        []byte("<html>review moderation fixture</html>"),
		ContentHash: "review-moderation-" + suffix,
	})
	if err != nil {
		t.Fatalf("create raw document: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_pipeline_outbox WHERE payload->>'record_id' IN (SELECT id::text FROM intel_records WHERE source_id = $1)`, sourceID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_sources WHERE id = $1`, sourceID)
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	})

	approveRec := createReviewRecord(t, intelStore, sourceID, rawDoc.ID, suffix, "approve")
	rejectRec := createReviewRecord(t, intelStore, sourceID, rawDoc.ID, suffix, "reject")

	// Edit merges into intel_records.extracted and writes the review audit row.
	editBody := `{"fields":{"title":"Reviewer corrected title"},"note":"corrected title"}`
	rr := httptest.NewRecorder()
	h.HandleReviewEdit(rr, authedReviewRequest(http.MethodPatch, "/", "record_id", approveRec.ID.String(), editBody, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("edit status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}

	edited, err := intelStore.GetIntelRecord(ctx, approveRec.ID)
	if err != nil {
		t.Fatalf("reload edited record: %v", err)
	}
	var extracted map[string]any
	if err := json.Unmarshal(edited.Extracted, &extracted); err != nil {
		t.Fatalf("unmarshal edited extraction: %v", err)
	}
	if extracted["title"] != "Reviewer corrected title" {
		t.Fatalf("edited extracted title = %v, want reviewer correction", extracted["title"])
	}

	if edited.PipelineGeneration != approveRec.PipelineGeneration+1 {
		t.Fatalf("pipeline generation after semantic review edit = %d, want %d", edited.PipelineGeneration, approveRec.PipelineGeneration+1)
	}

	logs, err := intelStore.ListIntelReviewLog(ctx, approveRec.ID)
	if err != nil || len(logs) != 1 || logs[0].Action != "edit" {
		t.Fatalf("edit review logs len/action incorrect: len=%d err=%v", len(logs), err)
	}

	// Approve transitions atomically and commits the durable promotion edge.
	// The direct intel:promote task appears only after the worker's outbox
	// relay drains that row; the immediate low-latency hint is the relay task.
	rr = httptest.NewRecorder()
	h.HandleReviewApprove(rr, authedReviewRequest(http.MethodPost, "/", "record_id", approveRec.ID.String(), `{}`, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("approve status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}

	if got := countRecordOutboxType(t, database, approveRec.ID, TaskIntelPromote); got != 1 {
		t.Fatalf("promote outbox rows after approve = %d, want 1", got)
	}

	if got := countPendingType(t, inspector, TaskIntelPromote); got != 0 {
		t.Fatalf("pending promote tasks after approve = %d, want 0 before relay drain", got)
	}

	if got := countPendingType(t, inspector, worker.TypeIntelPipelineOutbox); got != 1 {
		t.Fatalf("pending outbox relay tasks after approve = %d, want 1", got)
	}

	approved, err := intelStore.GetIntelRecord(ctx, approveRec.ID)
	if err != nil {
		t.Fatalf("reload approved record: %v", err)
	}
	if approved.Status != "approved" {
		t.Fatalf("approved record status = %q, want approved", approved.Status)
	}

	// A duplicate/raced approve is a conflict, not a silent overwrite.
	rr = httptest.NewRecorder()
	h.HandleReviewApprove(rr, authedReviewRequest(http.MethodPost, "/", "record_id", approveRec.ID.String(), `{}`, userID))
	assertErrorCode(t, rr, http.StatusConflict, "invalid_record_state")

	// Approved-but-unpublished records can explicitly requeue promotion. The
	// operator retry uses the same generationed payload the eventual relay
	// delivery carries; while that delivery is pending, asynq uniqueness folds
	// a repeated operator retry instead of double-promoting the record.
	rr = httptest.NewRecorder()
	h.HandleRequeuePromote(rr, authedReviewRequest(http.MethodPost, "/", "id", approveRec.ID.String(), `{}`, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("requeue promote status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	h.HandleRequeuePromote(rr, authedReviewRequest(http.MethodPost, "/", "id", approveRec.ID.String(), `{}`, userID))

	if rr.Code != http.StatusOK {
		t.Fatalf("duplicate requeue promote status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}

	if got := countPendingType(t, inspector, TaskIntelPromote); got != 1 {
		t.Fatalf("pending promote tasks after requeue = %d, want 1 (duplicate folded by asynq uniqueness)", got)
	}

	// Reject transitions a separate review record and does not enqueue promote.
	rr = httptest.NewRecorder()
	h.HandleReviewReject(rr, authedReviewRequest(http.MethodPost, "/", "record_id", rejectRec.ID.String(), `{"note":"not relevant"}`, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("reject status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}

	if got := countPendingType(t, inspector, TaskIntelPromote); got != 1 {
		t.Fatalf("pending promote tasks after reject = %d, want unchanged 1", got)
	}

	rejected, err := intelStore.GetIntelRecord(ctx, rejectRec.ID)
	if err != nil {
		t.Fatalf("reload rejected record: %v", err)
	}
	if rejected.Status != "rejected" {
		t.Fatalf("rejected record status = %q, want rejected", rejected.Status)
	}

	logs, err = intelStore.ListIntelReviewLog(ctx, rejectRec.ID)
	if err != nil || len(logs) != 1 || logs[0].Action != "reject" {
		t.Fatalf("reject review logs len/action incorrect: len=%d err=%v", len(logs), err)
	}

	// A duplicate/raced rejection conflicts without writing a second audit row.
	rr = httptest.NewRecorder()
	h.HandleReviewReject(rr, authedReviewRequest(http.MethodPost, "/", "record_id", rejectRec.ID.String(), `{}`, userID))
	assertErrorCode(t, rr, http.StatusConflict, "invalid_record_state")

	logs, err = intelStore.ListIntelReviewLog(ctx, rejectRec.ID)
	if err != nil || len(logs) != 1 {
		t.Fatalf("reject review logs after duplicate len incorrect: len=%d err=%v", len(logs), err)
	}

	// Terminal records cannot be edited.
	rr = httptest.NewRecorder()
	h.HandleReviewEdit(rr, authedReviewRequest(http.MethodPatch, "/", "record_id", rejectRec.ID.String(), editBody, userID))
	assertErrorCode(t, rr, http.StatusConflict, "invalid_record_state")
}

// TestProposedSourceModeration_LiveDB exercises the user-proposal moderation
// chain: proposed rows are listed with origin/user metadata, approve activates
// the source and applies a narrow trust-level update, re-approve is no longer
// a proposed-row mutation, and reject disables while retaining the row for
// auditability.
func TestProposedSourceModeration_LiveDB(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}
	ctx := t.Context()

	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	sourceSvc := sources.NewService(sources.NewStore(database))
	h := &Handlers{intelSources: sourceSvc}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userID pgtype.UUID
	if err := database.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"propmod_"+suffix, "propmod_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("insert moderator user: %v", err)
	}

	approveProposal, err := sourceSvc.Propose(ctx, userID, sources.ProposeInput{
		Name:       "Approve moderation " + suffix,
		Domain:     "approve-" + suffix + ".example.test",
		SourceURL:  "https://approve-" + suffix + ".example.test/",
		Categories: []string{"news"},
		SourceKind: string(sources.SourceKindPublisher),
	})
	if err != nil {
		t.Fatalf("create approve proposal: %v", err)
	}
	rejectProposal, err := sourceSvc.Propose(ctx, userID, sources.ProposeInput{
		Name:       "Reject moderation " + suffix,
		Domain:     "reject-" + suffix + ".example.test",
		SourceURL:  "https://reject-" + suffix + ".example.test/",
		Categories: []string{"news"},
		SourceKind: string(sources.SourceKindPublisher),
	})
	if err != nil {
		t.Fatalf("create reject proposal: %v", err)
	}

	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_sources WHERE id = ANY($1::uuid[])`, []pgtype.UUID{approveProposal.ID, rejectProposal.ID})
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	})

	// The moderation list exposes user-origin proposals with proposer metadata.
	rr := httptest.NewRecorder()
	h.HandleListProposedSources(rr, authedReviewRequest(http.MethodGet, "/?origin=user&q="+suffix, "id", approveProposal.ID.String(), "", userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("list proposed status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	var listEnv struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&listEnv); err != nil {
		t.Fatalf("decode proposed list: %v", err)
	}
	if len(listEnv.Data) != 2 || listEnv.Data[0]["proposed_origin"] != "user" {
		t.Fatalf("proposed list = len %d first %#v, want two user proposals", len(listEnv.Data), listEnv.Data[0])
	}

	// Approve activates and applies the review-time trust override.
	rr = httptest.NewRecorder()
	h.HandleApproveProposedSource(rr, authedReviewRequest(http.MethodPost, "/", "id", approveProposal.ID.String(), `{"trust_level":2}`, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("approve proposed status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	approved, err := sourceSvc.Get(ctx, approveProposal.ID)
	if err != nil {
		t.Fatalf("reload approved source: %v", err)
	}
	if approved.Status != "active" || !approved.Enabled || approved.TrustLevel != 2 || !approved.ApprovedBy.Valid {
		t.Fatalf("approved source state = status %q enabled %v trust %d approver %v", approved.Status, approved.Enabled, approved.TrustLevel, approved.ApprovedBy)
	}

	// Once activated, the row is no longer in the proposed-state mutation path.
	rr = httptest.NewRecorder()
	h.HandleApproveProposedSource(rr, authedReviewRequest(http.MethodPost, "/", "id", approveProposal.ID.String(), `{}`, userID))
	assertErrorCode(t, rr, http.StatusNotFound, "not_found")

	// Reject disables the second row while retaining its audit provenance.
	rr = httptest.NewRecorder()
	h.HandleRejectProposedSource(rr, authedReviewRequest(http.MethodPost, "/", "id", rejectProposal.ID.String(), `{}`, userID))
	if rr.Code != http.StatusOK {
		t.Fatalf("reject proposed status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	rejected, err := sourceSvc.Get(ctx, rejectProposal.ID)
	if err != nil {
		t.Fatalf("reload rejected source: %v", err)
	}
	if rejected.Status != "rejected" || rejected.Enabled || !rejected.RejectedBy.Valid {
		t.Fatalf("rejected source state = status %q enabled %v rejecter %v", rejected.Status, rejected.Enabled, rejected.RejectedBy)
	}
}

// TestPublicSourceFollowBlockReport_LiveDB exercises the remaining public
// source mutations end to end: idempotent follow/unfollow, idempotent
// block/unblock, report creation + duplicate-report conflict, and the admin
// notification enqueue. It also proves the new public-visibility filter makes
// platform-internal system sources unavailable to these public mutation
// routes while genuine sources remain mutable.
func TestPublicSourceFollowBlockReport_LiveDB(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}
	ctx := t.Context()

	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	sourceSvc := sources.NewService(sources.NewStore(database))
	intelStore := stores.NewStore(database)
	client, inspector := newTestAsynqClient(t)
	h := &Handlers{
		intelStores:  intelStore,
		intelSources: sourceSvc,
		followsSvc:   follows.NewService(database),
		reportSvc:    reports.NewService(database, nil, nil),
		asynqClient:  client,
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var userID pgtype.UUID
	if err := database.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"sourcemut_"+suffix, "sourcemut_"+suffix+"@test.dev").Scan(&userID); err != nil {
		t.Fatalf("insert mutation user: %v", err)
	}

	slug := "source-mutations-" + suffix
	src, err := sourceSvc.Create(ctx, gen.CreateIntelSourceParams{
		Name:               "Source mutations " + suffix,
		Slug:               &slug,
		Domain:             slug + ".example.test",
		SourceUrl:          "https://" + slug + ".example.test/",
		Category:           "news",
		SourceType:         "web",
		TrustLevel:         3,
		CrawlMethod:        "rss",
		CrawlFrequency:     "daily",
		CrawlFrequencyMins: 1440,
		RobotsPolicy:       []byte("{}"),
		ProviderConfig:     []byte("{}"),
		Enabled:            true,
		Status:             "active",
	})
	if err != nil {
		t.Fatalf("create mutation source: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM content_reports WHERE reporter_user_id = $1`, userID)
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM intel_sources WHERE id = $1`, src.ID)
		_, _ = database.Writer.Exec(cleanupCtx, `DELETE FROM users WHERE id = $1`, userID)
	})

	request := func(method, path, body string) *http.Request {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("slug", slug)
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
		r = r.WithContext(context.WithValue(r.Context(), auth.UserContextKey, &auth.AuthenticatedUser{UserID: userID}))
		return r
	}

	// Follow is idempotent and maintains the source follower count.
	for i := 0; i < 2; i++ {
		rr := httptest.NewRecorder()
		h.HandleToggleSourceFollow(rr, request(http.MethodPost, "/", ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("follow %d status = %d, want 200 (body=%s)", i, rr.Code, rr.Body.String())
		}
	}
	reloaded, err := sourceSvc.Get(ctx, src.ID)
	if err != nil || reloaded.FollowerCount != 1 {
		t.Fatalf("follower count after repeated follow = %d err=%v, want 1", reloaded.FollowerCount, err)
	}

	rr := httptest.NewRecorder()
	h.HandleToggleSourceFollow(rr, request(http.MethodDelete, "/", ""))
	if rr.Code != http.StatusOK {
		t.Fatalf("unfollow status = %d, want 200 (body=%s)", rr.Code, rr.Body.String())
	}
	reloaded, err = sourceSvc.Get(ctx, src.ID)
	if err != nil || reloaded.FollowerCount != 0 {
		t.Fatalf("follower count after unfollow = %d err=%v, want 0", reloaded.FollowerCount, err)
	}

	// POST blocks idempotently; DELETE unblocks idempotently.
	for i := 0; i < 2; i++ {
		rr = httptest.NewRecorder()
		h.HandleToggleSourceBlock(rr, request(http.MethodPost, "/", ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("block %d status = %d, want 200 (body=%s)", i, rr.Code, rr.Body.String())
		}
	}
	blocked, err := sourceSvc.IsSourceBlocked(ctx, userID, src.ID)
	if err != nil || !blocked {
		t.Fatalf("blocked after repeated POST = %v err=%v, want true", blocked, err)
	}

	for i := 0; i < 2; i++ {
		rr = httptest.NewRecorder()
		h.HandleToggleSourceBlock(rr, request(http.MethodDelete, "/", ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("unblock %d status = %d, want 200 (body=%s)", i, rr.Code, rr.Body.String())
		}
	}
	blocked, err = sourceSvc.IsSourceBlocked(ctx, userID, src.ID)
	if err != nil || blocked {
		t.Fatalf("blocked after repeated DELETE = %v err=%v, want false", blocked, err)
	}

	// Report accepts a valid reason and repeat reports map to 409, not 500.
	reportBody := `{"reason":"spam","notes":"source mutation regression","evidence_urls":["https://example.test/evidence"]}`
	rr = httptest.NewRecorder()
	h.HandleReportSource(rr, request(http.MethodPost, "/", reportBody))
	if rr.Code != http.StatusCreated {
		t.Fatalf("report status = %d, want 201 (body=%s)", rr.Code, rr.Body.String())
	}
	if got := countPendingType(t, inspector, TaskReportNotifyAdmin); got != 1 {
		t.Fatalf("pending report admin notifications = %d, want 1", got)
	}

	rr = httptest.NewRecorder()
	h.HandleReportSource(rr, request(http.MethodPost, "/", reportBody))
	assertErrorCode(t, rr, http.StatusConflict, "already_reported")

	// Internal system rows are deliberately invisible to public source
	// mutations. The shared oneshot aggregate may not exist in every test DB,
	// so create an isolated system row for this assertion.
	systemSlug := "system-mutation-hidden-" + suffix
	systemSrc, err := sourceSvc.Create(ctx, gen.CreateIntelSourceParams{
		Name:               "System mutation hidden " + suffix,
		Slug:               &systemSlug,
		Domain:             systemSlug + ".example.test",
		SourceUrl:          "https://" + systemSlug + ".example.test/",
		Category:           "announcement",
		SourceType:         "system",
		TrustLevel:         5,
		CrawlMethod:        "manual",
		CrawlFrequency:     "manual",
		CrawlFrequencyMins: 0,
		RobotsPolicy:       []byte("{}"),
		ProviderConfig:     []byte("{}"),
		Enabled:            true,
		Status:             "active",
	})
	if err != nil {
		t.Fatalf("create hidden system source: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Writer.Exec(context.Background(), `DELETE FROM intel_sources WHERE id = $1`, systemSrc.ID)
	})

	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("slug", systemSlug)
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	r = r.WithContext(context.WithValue(r.Context(), auth.UserContextKey, &auth.AuthenticatedUser{UserID: userID}))
	rr = httptest.NewRecorder()
	h.HandleToggleSourceFollow(rr, r)
	assertErrorCode(t, rr, http.StatusNotFound, "source_not_found")
}
