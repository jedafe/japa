// Package studio implements the AI Content Studio (Section 75, ADR-076).
// // Admin-facing persona-seeded content generation: an admin configures a
// persona + content type + topic brief, submits a job (or batch), and the
// system generates a draft via the AI gateway. All drafts enter the §22
// content_reviews queue. High-stakes guide categories always require human
// review; low-stakes types may auto-publish per studio.auto_publish_types.
// // Ref: japaconnect-engineering/sections/75-ai-content-studio.md
// //	japaconnect-engineering/adr/ADR-076-ai-content-studio.md
package studio

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store wraps the database pool for studio_queries.
type Store struct {
	db *db.DB
}

// NewStore creates a Store backed by the given database pool.
func NewStore(database *db.DB) *Store {
	return &Store{db: database}
}

// ErrJobNotCancellable is returned when CancelJob is called on a job that is
// not in 'queued' or 'failed' status.
var ErrJobNotCancellable = errors.New("studio: job is not in a cancellable status (only queued/failed can be cancelled)")

// Job is a studio_jobs row.
type Job struct {
	ID pgtype.UUID `json:"id"`

	BatchID        pgtype.UUID        `json:"batch_id"`
	PersonaID      pgtype.UUID        `json:"persona_id"`
	ContentType    string             `json:"content_type"`
	GuideCategory  *string            `json:"guide_category"`
	TopicPrompt    string             `json:"topic_prompt"`
	TargetSpaceID  pgtype.UUID        `json:"target_space_id"`
	TargetTags     []string           `json:"target_tags"`
	IntelRecordID  pgtype.UUID        `json:"intel_record_id"`
	AIModel        *string            `json:"ai_model"`
	VoiceID        pgtype.UUID        `json:"voice_id"`
	Status         string             `json:"status"`
	DraftContentID pgtype.UUID        `json:"draft_content_id"`
	ReviewID       pgtype.UUID        `json:"review_id"`
	GeneratedAt    pgtype.Timestamptz `json:"generated_at"`
	ReviewedAt     pgtype.Timestamptz `json:"reviewed_at"`
	PublishedAt    pgtype.Timestamptz `json:"published_at"`
	ErrorMessage   *string            `json:"error_message"`
	CreatedBy      pgtype.UUID        `json:"created_by"`
	CreatedAt      time.Time          `json:"created_at"`
}

// Batch is a studio_batches row.
type Batch struct {
	ID pgtype.UUID `json:"id"`

	Name        string      `json:"name"`
	Description *string     `json:"description"`
	CreatedBy   pgtype.UUID `json:"created_by"`
	CreatedAt   time.Time   `json:"created_at"`
}

// CreateJobInput is the input for creating a single studio job.
type CreateJobInput struct {
	PersonaID     pgtype.UUID `json:"persona_id"`
	ContentType   string      `json:"content_type"`
	GuideCategory *string     `json:"guide_category"`
	TopicPrompt   string      `json:"topic_prompt"`
	TargetSpaceID pgtype.UUID `json:"target_space_id"`
	TargetTags    []string    `json:"target_tags"`
	IntelRecordID pgtype.UUID `json:"intel_record_id"`
	AIModel       string      `json:"ai_model,omitempty"`
	VoiceID       pgtype.UUID `json:"voice_id,omitempty"`
}

// CreateBatchInput is the input for creating a batch with jobs.
type CreateBatchInput struct {
	Name        string           `json:"name"`
	Description *string          `json:"description"`
	Jobs        []CreateJobInput `json:"jobs"`
}

// JobListFilter holds the optional filters for listing jobs.
type JobListFilter struct {
	Status      *string
	PersonaID   *pgtype.UUID
	ContentType *string
	BatchID     *pgtype.UUID
	Limit       int32
	Offset      int32
}

// CreateJob inserts a single studio_jobs row.
func (s *Store) CreateJob(ctx context.Context, createdBy, batchID pgtype.UUID, in CreateJobInput) (Job, error) {
	row, err := gen.New(s.db.Writer).CreateStudioJob(ctx, jobParams(createdBy, batchID, in))
	if err != nil {
		return Job{}, err
	}

	return jobFromModel(row), nil
}

// CreateBatch inserts a studio_batches row and returns it.
func (s *Store) CreateBatch(ctx context.Context, createdBy pgtype.UUID, name string, description *string) (Batch, error) {
	row, err := gen.New(s.db.Writer).CreateStudioBatch(ctx, gen.CreateStudioBatchParams{
		Name:        name,
		Description: description,
		CreatedBy:   createdBy,
	})
	if err != nil {
		return Batch{}, err
	}

	return batchFromGen(row), nil
}

func batchFromGen(row gen.StudioBatch) Batch {
	return Batch{
		ID:          row.ID,
		Name:        row.Name,
		Description: row.Description,
		CreatedBy:   row.CreatedBy,
		CreatedAt:   row.CreatedAt.Time,
	}
}

func jobFromModel(row gen.StudioJob) Job {
	return Job{
		ID:             row.ID,
		BatchID:        row.BatchID,
		PersonaID:      row.PersonaID,
		ContentType:    row.ContentType,
		GuideCategory:  row.GuideCategory,
		TopicPrompt:    row.TopicPrompt,
		TargetSpaceID:  row.TargetSpaceID,
		TargetTags:     row.TargetTags,
		IntelRecordID:  row.IntelRecordID,
		AIModel:        row.AiModel,
		VoiceID:        row.VoiceID,
		Status:         row.Status,
		DraftContentID: row.DraftContentID,
		ReviewID:       row.ReviewID,
		GeneratedAt:    row.GeneratedAt,
		ReviewedAt:     row.ReviewedAt,
		PublishedAt:    row.PublishedAt,
		ErrorMessage:   row.ErrorMessage,
		CreatedBy:      row.CreatedBy,
		CreatedAt:      row.CreatedAt.Time,
	}
}

func jobParams(createdBy, batchID pgtype.UUID, in CreateJobInput) gen.CreateStudioJobParams {
	// AIModel is a plain string in the input DTO — the pointer param preserves
	// the legacy insert semantics exactly (empty string stays an empty string,
	// never NULL).
	return gen.CreateStudioJobParams{
		BatchID:       batchID,
		PersonaID:     in.PersonaID,
		ContentType:   in.ContentType,
		GuideCategory: in.GuideCategory,
		TopicPrompt:   in.TopicPrompt,
		TargetSpaceID: in.TargetSpaceID,
		TargetTags:    in.TargetTags,
		IntelRecordID: in.IntelRecordID,
		AiModel:       &in.AIModel,
		VoiceID:       in.VoiceID,
		CreatedBy:     createdBy,
	}
}

// CreateBatchWithJobs inserts the batch and every job in a single
// transaction (§104 Concurrency amendment, 2026-12-12): either the batch and
// all jobs commit together or nothing does. The pre-transactional per-job
// leniency (skip-and-continue) let partial batches commit, which made
// positional job-to-item linking in the campaign layer point at the wrong
// studio jobs.
func (s *Store) CreateBatchWithJobs(ctx context.Context, createdBy pgtype.UUID, name string, description *string, jobInputs []CreateJobInput) (Batch, []Job, error) {
	type result struct {
		batch Batch
		jobs  []Job
	}

	res, err := db.WithTxResult(ctx, s.db.Writer, func(q *gen.Queries) (result, error) {
		batchRow, err := q.CreateStudioBatch(ctx, gen.CreateStudioBatchParams{
			Name:        name,
			Description: description,
			CreatedBy:   createdBy,
		})
		if err != nil {
			return result{}, err
		}

		jobs := make([]Job, 0, len(jobInputs))

		for _, jin := range jobInputs {
			jobRow, err := q.CreateStudioJob(ctx, jobParams(createdBy, batchRow.ID, jin))
			if err != nil {
				return result{}, err
			}

			jobs = append(jobs, jobFromModel(jobRow))
		}

		return result{batch: batchFromGen(batchRow), jobs: jobs}, nil
	})
	if err != nil {
		return Batch{}, nil, err
	}

	return res.batch, res.jobs, nil
}

// ListQueuedJobsForDispatch returns a batch's queued jobs oldest-first —
// the drain order for run_batch dispatch (ADR-076 FIFO amendment).
func (s *Store) ListQueuedJobsForDispatch(ctx context.Context, batchID pgtype.UUID, limit int32) ([]gen.StudioJob, error) {
	return gen.New(s.db.Reader).ListQueuedStudioJobsForDispatch(ctx, gen.ListQueuedStudioJobsForDispatchParams{
		BatchID: batchID,
		Lim:     limit,
	})
}

// ReclaimStaleGeneratingJobs resets generating jobs older than staleMinutes
// back to queued with ownership stamps cleared (ADR-076 final hardening).
// Returns the affected batch ids (one row per reclaimed job) so the caller
// can re-trigger the fan-out per batch.
func (s *Store) ReclaimStaleGeneratingJobs(ctx context.Context, staleMinutes int) ([]pgtype.UUID, error) {
	return gen.New(s.db.Writer).ReclaimStaleGeneratingStudioJobs(ctx, int32(staleMinutes))
}

// ListBatchesWithQueuedJobs returns the ids of all batches that still have
// queued jobs — the refill-chain scan set (ADR-076 refill amendment).
func (s *Store) ListBatchesWithQueuedJobs(ctx context.Context) ([]pgtype.UUID, error) {
	return gen.New(s.db.Reader).ListStudioBatchesWithQueuedJobs(ctx)
}

// GetJob fetches a single job by ID within a platform.
func (s *Store) GetJob(ctx context.Context, id pgtype.UUID) (Job, error) {
	row, err := gen.New(s.db.Reader).GetStudioJob(ctx, id)
	if err != nil {
		return Job{}, err
	}

	return jobFromModel(row), nil
}

// ListJobs lists jobs with optional filters.
func (s *Store) ListJobs(ctx context.Context, f JobListFilter) ([]Job, int64, error) {
	filter := filterParams(f)

	rows, err := gen.New(s.db.Reader).ListStudioJobs(ctx, gen.ListStudioJobsParams{
		Status:      filter.Status,
		PersonaID:   filter.PersonaID,
		ContentType: filter.ContentType,
		BatchID:     filter.BatchID,
		Lim:         jobListLimit(f),
		Off:         f.Offset,
	})
	if err != nil {
		return nil, 0, err
	}

	jobs := make([]Job, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, jobFromModel(row))
	}

	total, err := gen.New(s.db.Reader).CountStudioJobs(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	return jobs, total, nil
}

func filterParams(f JobListFilter) gen.CountStudioJobsParams {
	params := gen.CountStudioJobsParams{
		Status:      f.Status,
		ContentType: f.ContentType,
	}
	if f.PersonaID != nil {
		params.PersonaID = *f.PersonaID
	}
	if f.BatchID != nil {
		params.BatchID = *f.BatchID
	}

	return params
}

// jobListLimit preserves the pre-sqlc semantics exactly: a non-positive
// limit meant no LIMIT clause at all, and LIMIT NULL is unlimited in
// PostgreSQL.
func jobListLimit(f JobListFilter) *int32 {
	if f.Limit <= 0 {
		return nil
	}

	lim := f.Limit

	return &lim
}

// CancelJobIfCancellable transitions a queued or failed job to 'failed' —
// cancellation is a state transition, not a row delete (ADR-076 amendment):
// the row always survives so campaign FK references never break, and the
// generation CAS can never claim it. Returns ErrJobNotCancellable when the
// job is in a status that cannot be cancelled (e.g. generating, published,
// in_review).
func (s *Store) CancelJobIfCancellable(ctx context.Context, id pgtype.UUID) error {
	affected, err := gen.New(s.db.Writer).CancelStudioJobIfCancellable(ctx, id)
	if err != nil {
		return err
	}

	if affected == 0 {
		return ErrJobNotCancellable
	}

	return nil
}

// MarkJobFailedIfActive transitions a job to 'failed' only while it is in an
// active generation state ('queued' or 'generating'). A late failure from a
// redelivered or duplicate generation task must not regress a job that
// already produced a draft ('draft_ready'), entered review ('in_review'), or
// completed ('published'/'rejected') — those states own live contents and
// HITL review rows that must remain actionable. A no-op (0 rows) is not an
// error: the job already progressed past the point where the failure matters.
func (s *Store) MarkJobFailedIfActive(ctx context.Context, id pgtype.UUID, errMsg string, attemptID pgtype.UUID) (bool, error) {
	rows, err := gen.New(s.db.Writer).MarkStudioJobFailedIfActive(ctx, gen.MarkStudioJobFailedIfActiveParams{
		ErrorMessage: &errMsg,
		ID:           id,
		AttemptID:    attemptID,
	})
	if err != nil {
		return false, err
	}

	return rows > 0, nil
}

// UpdateJobStatus updates the status and optional error message.
func (s *Store) UpdateJobStatus(ctx context.Context, id pgtype.UUID, status string, errMsg *string) error {
	return gen.New(s.db.Writer).UpdateStudioJobStatus(ctx, gen.UpdateStudioJobStatusParams{
		Status:       status,
		ErrorMessage: errMsg,
		ID:           id,
	})
}

// ErrJobFenceBounced is returned by the fenced terminal writes when the
// executing attempt no longer owns the job — it was reclaimed as stale or
// superseded, so this execution is a zombie and must stop. Distinct from a
// database error: the write did not fail, it was correctly refused.
var ErrJobFenceBounced = errors.New("studio: job no longer owned by this execution")

// ErrJobAlreadyGenerating is returned by MarkJobGeneratingCAS when the job is
// no longer in 'queued' status — another task already picked it up. This is
// the compare-and-swap guard that prevents duplicate draft generation when two
// content:generate_draft tasks for the same job_id are processed concurrently
// (ADR-076 §1 job idempotency).
var ErrJobAlreadyGenerating = errors.New("studio: job already picked up by another worker")

// MarkJobGeneratingCAS atomically transitions a job from 'queued' to
// 'generating' using a compare-and-swap UPDATE. Returns ErrJobAlreadyGenerating
// if 0 rows were affected (the job was no longer 'queued' — another worker
// already claimed it). This prevents the race condition where two concurrent
// content:generate_draft tasks both pass the status guard in GenerateJob and
// both proceed to generate duplicate drafts.
func (s *Store) MarkJobGeneratingCAS(ctx context.Context, id pgtype.UUID, taskID string, attemptID pgtype.UUID) error {
	affected, err := gen.New(s.db.Writer).MarkStudioJobGeneratingCAS(ctx, gen.MarkStudioJobGeneratingCASParams{
		TaskID:    &taskID,
		AttemptID: attemptID,
		ID:        id,
	})
	if err != nil {
		return err
	}

	if affected == 0 {
		return ErrJobAlreadyGenerating
	}

	return nil
}

// UpdateJobGenerated sets the draft_content_id and status to 'draft_ready'
// after the AI gateway has produced the draft content (ADR-076 §2 step 7).
// The job remains in 'draft_ready' until it is routed to the review queue
// (UpdateJobRoutedToReview) or auto-published (UpdateJobPublished).
// Sets ai_generated_at (ADR-088) alongside generated_at.
// UpdateJobGenerated transitions generating -> draft_ready, fenced on the
// executing attempt. A zero-row outcome means the fence bounced — this
// execution no longer owns the job (reclaimed or superseded) — surfaced as
// ErrJobFenceBounced so the caller stops without treating it as corruption.
func (s *Store) UpdateJobGenerated(ctx context.Context, id, draftContentID pgtype.UUID, aiModel string, attemptID pgtype.UUID) error {
	rows, err := gen.New(s.db.Writer).UpdateStudioJobGenerated(ctx, gen.UpdateStudioJobGeneratedParams{
		DraftContentID: draftContentID,
		AiModel:        aiModel,
		ID:             id,
		AttemptID:      attemptID,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return ErrJobFenceBounced
	}

	return nil
}

// UpdateJobRoutedToReview sets the review_id and status to 'in_review' after
// the draft has been routed to the content_reviews HITL queue (ADR-076 §2
// step 8). Called after UpdateJobGenerated once the review row exists.
func (s *Store) UpdateJobRoutedToReview(ctx context.Context, id, reviewID pgtype.UUID, attemptID pgtype.UUID) error {
	rows, err := gen.New(s.db.Writer).UpdateStudioJobRoutedToReview(ctx, gen.UpdateStudioJobRoutedToReviewParams{
		ReviewID:  reviewID,
		ID:        id,
		AttemptID: attemptID,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return ErrJobFenceBounced
	}

	return nil
}

// UpdateJobPublished sets the draft_content_id, status, and timestamps for a
// job whose draft was auto-published (studio.auto_publish_types, §75). No
// review_id is written because auto-published types skip the HITL queue.
// Sets ai_generated_at (ADR-088) alongside generated_at.
func (s *Store) UpdateJobPublished(ctx context.Context, id, draftContentID pgtype.UUID, aiModel string, attemptID pgtype.UUID) error {
	rows, err := gen.New(s.db.Writer).UpdateStudioJobPublished(ctx, gen.UpdateStudioJobPublishedParams{
		DraftContentID: draftContentID,
		AiModel:        aiModel,
		ID:             id,
		AttemptID:      attemptID,
	})
	if err != nil {
		return err
	}

	if rows == 0 {
		return ErrJobFenceBounced
	}

	return nil
}

// ListBatches lists batches for a platform.
func (s *Store) ListBatches(ctx context.Context, limit, offset int32) ([]Batch, int64, error) {
	rows, err := gen.New(s.db.Reader).ListStudioBatches(ctx, gen.ListStudioBatchesParams{
		Lim: limit,
		Off: offset,
	})
	if err != nil {
		return nil, 0, err
	}

	batches := make([]Batch, 0, len(rows))
	for _, row := range rows {
		batches = append(batches, batchFromGen(row))
	}

	total, err := gen.New(s.db.Reader).CountStudioBatches(ctx)
	if err != nil {
		return nil, 0, err
	}

	return batches, total, nil
}

// GetBatch fetches a single batch by ID within a platform.
func (s *Store) GetBatch(ctx context.Context, id pgtype.UUID) (Batch, error) {
	row, err := gen.New(s.db.Reader).GetStudioBatch(ctx, id)
	if err != nil {
		return Batch{}, err
	}

	return batchFromGen(row), nil
}

// BatchStats holds progress stats for a batch.
type BatchStats struct {
	Total      int `json:"total"`
	Queued     int `json:"queued"`
	Generating int `json:"generating"`
	DraftReady int `json:"draft_ready"`
	InReview   int `json:"in_review"`
	Approved   int `json:"approved"`
	Published  int `json:"published"`
	Rejected   int `json:"rejected"`
	Failed     int `json:"failed"`
}

// GetBatchStats returns progress stats for a batch.
func (s *Store) GetBatchStats(ctx context.Context, batchID pgtype.UUID) (BatchStats, error) {
	var st BatchStats

	rows, err := gen.New(s.db.Reader).GetStudioBatchStatusCounts(ctx, batchID)
	if err != nil {
		return st, err
	}

	for _, row := range rows {
		count := int(row.Count)
		st.Total += count

		switch row.Status {
		case "queued":
			st.Queued = count
		case "generating":
			st.Generating = count
		case "draft_ready":
			st.DraftReady = count
		case "in_review":
			st.InReview = count
		case "approved":
			st.Approved = count
		case "published":
			st.Published = count
		case "rejected":
			st.Rejected = count
		case "failed":
			st.Failed = count
		}
	}

	return st, nil
}

// ListFailedJobs returns all failed jobs for a batch.
func (s *Store) ListFailedJobs(ctx context.Context, batchID pgtype.UUID) ([]Job, error) {
	rows, err := gen.New(s.db.Reader).ListFailedStudioJobs(ctx, batchID)
	if err != nil {
		return nil, err
	}

	jobs := make([]Job, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, jobFromModel(row))
	}

	return jobs, nil
}

// StudioStats holds aggregate stats for the studio dashboard. The status
// breakdown fields (Queued/Generating/...) mirror the statuses the admin
// frontend renders on the Stats tab; TotalJobs is the overall count and
// PublishRate / AvgReviewH are the aggregate quality metrics.
// //nolint:revive // exported: stutter naming is intentional.
type StudioStats struct {
	TotalJobs   int64   `json:"total_jobs"`
	Queued      int64   `json:"queued"`
	Generating  int64   `json:"generating"`
	DraftReady  int64   `json:"draft_ready"`
	InReview    int64   `json:"in_review"`
	Published   int64   `json:"published"`
	Rejected    int64   `json:"rejected"`
	Failed      int64   `json:"failed"`
	PublishRate float64 `json:"publish_rate"`
	AvgReviewH  float64 `json:"avg_review_hours"`
}

// GetStats returns aggregate studio stats for a platform.
func (s *Store) GetStats(ctx context.Context) (StudioStats, error) {
	row, err := gen.New(s.db.Reader).GetStudioJobStats(ctx)
	if err != nil {
		return StudioStats{}, err
	}

	return StudioStats{
		TotalJobs:   row.TotalJobs,
		Queued:      row.Queued,
		Generating:  row.Generating,
		DraftReady:  row.DraftReady,
		InReview:    row.InReview,
		Published:   row.Published,
		Rejected:    row.Rejected,
		Failed:      row.Failed,
		PublishRate: row.PublishRate,
		AvgReviewH:  row.AvgReviewHours,
	}, nil
}

// CountActiveJobs returns the number of jobs in 'queued' or 'generating' status
// for a platform. Used to enforce studio.max_concurrent_jobs (ADR-076, §75).
func (s *Store) CountActiveJobs(ctx context.Context) (int, error) {
	count, err := gen.New(s.db.Reader).CountActiveStudioJobs(ctx)

	return int(count), err
}

// GetJobByReviewID fetches the studio job linked to a content_reviews row
// by its review_id. Used by the moderation hook to transition studio_jobs
// status when a source='studio' HITL review is approved/rejected (§75,
// ADR-076 §3).
func (s *Store) GetJobByReviewID(ctx context.Context, reviewID pgtype.UUID) (Job, error) {
	row, err := gen.New(s.db.Reader).GetStudioJobByReviewID(ctx, reviewID)
	if err != nil {
		return Job{}, err
	}

	return jobFromModel(row), nil
}

// UpdateJobReviewed sets the status and reviewed_at timestamp for a job and
// stamps hitl_reviewed_by/hitl_reviewed_at with the acting reviewer (the
// ADR-088 columns exist for exactly this audit trail). Used by the
// moderation hook to transition a job to 'published' (approve) or
// 'rejected' (reject) after HITL review (§75, ADR-076 §3).
func (s *Store) UpdateJobReviewed(ctx context.Context, id pgtype.UUID, status string, reviewerID pgtype.UUID) error {
	return gen.New(s.db.Writer).UpdateStudioJobReviewed(ctx, gen.UpdateStudioJobReviewedParams{
		Status:         status,
		HitlReviewedBy: reviewerID,
		ID:             id,
	})
}
