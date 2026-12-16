package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type stubToolsRegistry struct {
	err error
}

func (s *stubToolsRegistry) ListTools(ctx context.Context) ([]ToolCatalogEntry, error) {
	return nil, nil
}

func (s *stubToolsRegistry) ReadTool(ctx context.Context, toolType, id string) (map[string]any, error) {
	return nil, nil
}

func (s *stubToolsRegistry) ToolTypes() []string { return nil }

func (s *stubToolsRegistry) WritableToolOps() map[string]map[string]bool { return nil }

func (s *stubToolsRegistry) CreateTool(ctx context.Context, userID pgtype.UUID, toolType string, payload map[string]any) (map[string]any, error) {
	return nil, s.err
}

func (s *stubToolsRegistry) UpdateTool(ctx context.Context, userID pgtype.UUID, toolType, id string, payload map[string]any) (map[string]any, error) {
	return nil, s.err
}

func (s *stubToolsRegistry) DeleteTool(ctx context.Context, userID pgtype.UUID, toolType, id string) error {
	return s.err
}

func (s *stubToolsRegistry) AssignGeo(ctx context.Context, userID pgtype.UUID, toolType, id string, payload map[string]any) (map[string]any, error) {
	return nil, s.err
}

func TestUseCaseCreate_WriteFreeOpReleasesKey(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{ToolsRegistry: &stubToolsRegistry{err: errors.New("slug conflict")}}
	handler := UseCaseCreateHandler(deps, "appointment_alert")

	tr, _ := handler(t.Context(), json.RawMessage(`{"slug":"x"}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}

	if !tr.ReleaseOperationKey {
		t.Error("appointment_alert create is verified write-free — the key must release for re-execution")
	}
}

func TestUseCaseCreate_UnverifiedOpStaysCached(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{ToolsRegistry: &stubToolsRegistry{err: errors.New("duplicate")}}
	handler := UseCaseCreateHandler(deps, "unverified_lane")

	tr, _ := handler(t.Context(), json.RawMessage(`{"title":"x"}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}

	if tr.ReleaseOperationKey {
		t.Error("a lane absent from the verified write-free set must stay cached — replay is the conservative default")
	}
}

func TestUseCaseUpdate_AtomicityFollowsPerTypeVerdict(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{ToolsRegistry: &stubToolsRegistry{err: errors.New("boom")}}
	args := json.RawMessage(`{"tool_id":"11111111-1111-1111-1111-111111111111","payload":{}}`)

	writeFree := UseCaseUpdateHandler(deps, "crs_draw")
	tr, _ := writeFree(t.Context(), args, pgtype.UUID{})
	if !tr.ReleaseOperationKey {
		t.Error("crs_draw update is verified write-free — the key must release")
	}

	cached := UseCaseUpdateHandler(deps, "unverified_lane")
	tr, _ = cached(t.Context(), args, pgtype.UUID{})
	if tr.ReleaseOperationKey {
		t.Error("a lane absent from the verified write-free set must stay cached — replay is the conservative default")
	}

	verified := UseCaseUpdateHandler(deps, "visa_route")
	tr, _ = verified(t.Context(), args, pgtype.UUID{})
	if !tr.ReleaseOperationKey {
		t.Error("visa_route update is write-free — write and reload commit in one transaction")
	}
}

func TestUseCase_ValidationErrorsAlwaysWriteFree(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{ToolsRegistry: &stubToolsRegistry{err: errors.New("boom")}}

	// Even for an unverified lane, malformed arguments never reach the
	// mutation — the failure is trivially write-free.
	handler := UseCaseUpdateHandler(deps, "mutual_aid")
	tr, _ := handler(t.Context(), json.RawMessage(`{"payload":{}}`), pgtype.UUID{})
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}

	if !tr.ReleaseOperationKey {
		t.Error("missing tool_id precedes any write — the key must release even for unverified lanes")
	}
}
