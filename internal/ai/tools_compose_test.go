package ai

// tools_compose_test.go — content.compose / content.recompose tool contract
// (spec 2026-12-23): validation, persona resolution, honest queued-status
// reporting, and enqueue behavior.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// Argument keys repeated across table entries — constants keep the goconst
// budget clean and make refactors single-point.
const (
	argContentType = "content_type"
	argTopicPrompt = "topic_prompt"
	argContentID   = "content_id"
)

const badUUIDLiteral = "not-a-uuid"

const (
	testJobIDLiteral = "00000000-0000-0000-0000-0000000000ff"
	argJobID         = "job_id"
)

// stubStudioCompose records the create input and returns a fixed job result.
type stubStudioCompose struct {
	gotInput   *StudioComposeJobInput
	gotCreator pgtype.UUID
	result     StudioComposeJobResult
	err        error
	defaultID  pgtype.UUID
}

func (s *stubStudioCompose) CreateJob(_ context.Context, createdBy pgtype.UUID, in StudioComposeJobInput) (StudioComposeJobResult, error) {
	inCopy := in
	s.gotInput = &inCopy
	s.gotCreator = createdBy

	return s.result, s.err
}

func (s *stubStudioCompose) DefaultPersonaID(_ context.Context) (pgtype.UUID, error) {
	return s.defaultID, nil
}

func (s *stubStudioCompose) GetJob(_ context.Context, _ pgtype.UUID) (StudioComposeJobStatus, error) {
	return StudioComposeJobStatus{}, nil
}

type stubComposeEnqueuer struct {
	gotType    string
	gotPayload []byte
	err        error
}

func (s *stubComposeEnqueuer) Enqueue(taskType string, payload []byte, _ ...any) error {
	s.gotType = taskType
	s.gotPayload = payload

	return s.err
}

func validUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()

	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatalf("bad test uuid: %v", err)
	}

	return id
}

func TestContentComposeRequiresTopicAndType(t *testing.T) {
	t.Parallel()

	stub := &stubStudioCompose{}
	handler := ContentComposeHandler(&ToolDeps{StudioCompose: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argContentType: groundingTestContentType,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "topic_prompt is required") {
		t.Fatalf("expected missing topic error, got %q", res.Content)
	}

	res, err = handler(context.Background(), runToolArgs(t, map[string]any{
		argTopicPrompt: "Cost of living in Toronto",
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "content_type is required") {
		t.Fatalf("expected missing type error, got %q", res.Content)
	}

	if stub.gotInput != nil {
		t.Fatalf("CreateJob called despite validation failure")
	}
}

func TestContentComposeDefaultPersonaResolution(t *testing.T) {
	t.Parallel()

	stub := &stubStudioCompose{
		defaultID: validUUID(t, "00000000-0000-0000-0000-0000000000bb"),
		result:    StudioComposeJobResult{JobID: "job-1", Status: "queued"},
	}
	handler := ContentComposeHandler(&ToolDeps{StudioCompose: stub})

	actor := validUUID(t, "00000000-0000-0000-0000-0000000000a1")

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argTopicPrompt: "Cost of living in Toronto for students",
		argContentType: groundingTestContentType,
	}), actor)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %v, want success (%q)", res.Status, res.Content)
	}

	if stub.gotInput == nil {
		t.Fatalf("CreateJob not called")
	}

	if stub.gotInput.PersonaID != stub.defaultID {
		t.Fatalf("persona = %v, want platform default %v", stub.gotInput.PersonaID, stub.defaultID)
	}

	if stub.gotCreator != actor {
		t.Fatalf("creator = %v, want actor %v", stub.gotCreator, actor)
	}

	// The honest async contract: the result must say queued and forbid
	// claiming completion.
	if !strings.Contains(res.Content, "queued") || !strings.Contains(res.Content, "composing") {
		t.Fatalf("result missing honest async posture: %q", res.Content)
	}
}

func TestContentComposeMissingPersonaFailsHonestly(t *testing.T) {
	t.Parallel()

	stub := &stubStudioCompose{} // no default persona configured
	handler := ContentComposeHandler(&ToolDeps{StudioCompose: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argTopicPrompt: "x",
		argContentType: groundingTestContentType,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "missing_persona") && !strings.Contains(res.Content, "persona") {
		t.Fatalf("expected persona error, got %q", res.Content)
	}

	if stub.gotInput != nil {
		t.Fatalf("CreateJob called despite missing persona")
	}
}

func TestContentComposeExplicitPersonaWins(t *testing.T) {
	t.Parallel()

	stub := &stubStudioCompose{
		defaultID: validUUID(t, "00000000-0000-0000-0000-0000000000bb"),
		result:    StudioComposeJobResult{JobID: "job-1", Status: "queued"},
	}
	handler := ContentComposeHandler(&ToolDeps{StudioCompose: stub})

	explicit := "00000000-0000-0000-0000-0000000000cc"

	_, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argTopicPrompt: "x",
		argContentType: groundingTestContentType,
		"persona_id":   explicit,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if stub.gotInput.PersonaID != validUUID(t, explicit) {
		t.Fatalf("persona = %v, want explicit %v", stub.gotInput.PersonaID, explicit)
	}
}

func TestContentComposeServiceErrorPropagates(t *testing.T) {
	t.Parallel()

	stub := &stubStudioCompose{
		defaultID: validUUID(t, "00000000-0000-0000-0000-0000000000bb"),
		err:       errors.New("studio: concurrency window full"),
	}
	handler := ContentComposeHandler(&ToolDeps{StudioCompose: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argTopicPrompt: "x",
		argContentType: groundingTestContentType,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "concurrency window full") {
		t.Fatalf("service error not surfaced: %q", res.Content)
	}
}

func TestContentRecomposeValidation(t *testing.T) {
	t.Parallel()

	enq := &stubComposeEnqueuer{}
	handler := ContentRecomposeHandler(&ToolDeps{TaskEnqueuer: enq})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "content_id is required") {
		t.Fatalf("expected missing id error, got %q", res.Content)
	}

	res, err = handler(context.Background(), runToolArgs(t, map[string]any{
		argContentID: badUUIDLiteral,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "not a valid UUID") {
		t.Fatalf("expected invalid uuid error, got %q", res.Content)
	}

	if enq.gotType != "" {
		t.Fatalf("enqueue called despite validation failure")
	}
}

func TestContentRecomposeEnqueuesCorrectly(t *testing.T) {
	t.Parallel()

	enq := &stubComposeEnqueuer{}
	handler := ContentRecomposeHandler(&ToolDeps{TaskEnqueuer: enq})

	actor := validUUID(t, "00000000-0000-0000-0000-0000000000a1")
	contentID := "00000000-0000-0000-0000-0000000000dd"

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argContentID: contentID,
		"direction":  "expand the housing section",
	}), actor)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if res.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %v, want success (%q)", res.Status, res.Content)
	}

	if enq.gotType != "content:recompose" {
		t.Fatalf("task type = %q, want content:recompose", enq.gotType)
	}

	payload := string(enq.gotPayload)
	for _, want := range []string{contentID, "expand the housing section", actor.String()} {
		if !strings.Contains(payload, want) {
			t.Fatalf("payload missing %q: %s", want, payload)
		}
	}

	// The honest async contract applies here too.
	if !strings.Contains(res.Content, "composing") {
		t.Fatalf("result missing honest async posture: %q", res.Content)
	}
}

// --- content.compose_status ---

type stubComposeStatusReader struct {
	stubStudioCompose
	job    StudioComposeJobStatus
	jobErr error
}

func (s *stubComposeStatusReader) GetJob(_ context.Context, _ pgtype.UUID) (StudioComposeJobStatus, error) {
	return s.job, s.jobErr
}

type stubPermissionChecker struct {
	allowed bool
}

func (s stubPermissionChecker) HasPermission(_ context.Context, _ pgtype.UUID, _ string) bool {
	return s.allowed
}

func TestComposeStatusRequiresJobID(t *testing.T) {
	t.Parallel()

	handler := ContentComposeStatusHandler(&ToolDeps{StudioCompose: &stubComposeStatusReader{}})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "job_id is required") {
		t.Fatalf("expected missing job error, got %q", res.Content)
	}
}

func TestComposeStatusOwnershipEnforced(t *testing.T) {
	t.Parallel()

	creator := validUUID(t, "00000000-0000-0000-0000-0000000000ee")
	stranger := validUUID(t, "00000000-0000-0000-0000-0000000000a1")

	stub := &stubComposeStatusReader{job: StudioComposeJobStatus{
		JobID:     testJobIDLiteral,
		Status:    studioJobGenerating,
		CreatedBy: creator,
	}}
	handler := ContentComposeStatusHandler(&ToolDeps{StudioCompose: stub})

	// Stranger without studio.view is refused.
	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argJobID: testJobIDLiteral,
	}), stranger)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	// The refusal must be indistinguishable from a missing job — a distinct
	// unauthorized error would let any caller probe which job IDs exist.
	if !strings.Contains(res.Content, "job_not_found") {
		t.Fatalf("expected unified job_not_found refusal, got %q", res.Content)
	}

	if strings.Contains(res.Content, "unauthorized") || strings.Contains(res.Content, "you can only read") {
		t.Fatalf("ownership failure must not be distinguishable from a missing job, got %q", res.Content)
	}

	// Full parity extends to executor-visible semantics: the key-release
	// flag must match the genuine not-found path, or reuse behavior after
	// probing would itself reveal existence.
	if !res.ReleaseOperationKey {
		t.Fatal("ownership refusal must release the operation key exactly as a genuine not-found does")
	}

	// The creator reads their own job.
	res, err = handler(context.Background(), runToolArgs(t, map[string]any{
		argJobID: testJobIDLiteral,
	}), creator)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "Still composing") {
		t.Fatalf("creator should read status, got %q", res.Content)
	}
}

func TestComposeStatusMissingJobMatchesOwnershipRefusal(t *testing.T) {
	t.Parallel()

	// The oracle contract, pinned at both ends: a genuinely missing job and
	// an ownership refusal must produce byte-identical content and identical
	// executor-visible key-release semantics.
	stub := &stubComposeStatusReader{jobErr: errors.New("no rows")}
	handler := ContentComposeStatusHandler(&ToolDeps{StudioCompose: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argJobID: testJobIDLiteral,
	}), validUUID(t, "00000000-0000-0000-0000-0000000000a1"))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "job_not_found") {
		t.Fatalf("missing job should report job_not_found, got %q", res.Content)
	}

	if !res.ReleaseOperationKey {
		t.Fatal("missing-job refusal must release the operation key — mutation-free validation failure")
	}
}

func TestComposeStatusStudioViewOverride(t *testing.T) {
	t.Parallel()

	creator := validUUID(t, "00000000-0000-0000-0000-0000000000ee")
	operator := validUUID(t, "00000000-0000-0000-0000-0000000000a2")

	stub := &stubComposeStatusReader{job: StudioComposeJobStatus{
		JobID:          testJobIDLiteral,
		Status:         studioJobInReview,
		CreatedBy:      creator,
		DraftContentID: "00000000-0000-0000-0000-0000000000dd",
	}}
	deps := &ToolDeps{StudioCompose: stub, Permission: stubPermissionChecker{allowed: true}}
	handler := ContentComposeStatusHandler(deps)

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argJobID: testJobIDLiteral,
	}), operator)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, studioJobInReview) || !strings.Contains(res.Content, "review queue") {
		t.Fatalf("operator with studio.view should read full status, got %q", res.Content)
	}
}

func TestComposeStatusFailedJobCarriesGuidance(t *testing.T) {
	t.Parallel()

	creator := validUUID(t, "00000000-0000-0000-0000-0000000000a1")
	stub := &stubComposeStatusReader{job: StudioComposeJobStatus{
		JobID:        testJobIDLiteral,
		Status:       studioJobFailed,
		CreatedBy:    creator,
		ErrorMessage: "compose: provider timeout",
	}}
	handler := ContentComposeStatusHandler(&ToolDeps{StudioCompose: stub})

	res, err := handler(context.Background(), runToolArgs(t, map[string]any{
		argJobID: testJobIDLiteral,
	}), creator)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	if !strings.Contains(res.Content, "provider timeout") || !strings.Contains(res.Content, "never") && !strings.Contains(res.Content, "report the failure") {
		t.Fatalf("failed job should carry error + honest guidance, got %q", res.Content)
	}
}
