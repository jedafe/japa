package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type stubAcademyStore struct {
	modules    []AcademyModule
	tracks     []AcademyTrack
	lessons    []AcademyLesson
	module     *AcademyModule
	listErr    error
	createErr  error
	updateErr  error
	deleteErr  error
	updatedPos []int32
}

func (s *stubAcademyStore) ListTracks(ctx context.Context) ([]AcademyTrack, error) {
	return s.tracks, nil
}
func (s *stubAcademyStore) CreateTrack(ctx context.Context, input AcademyCreateTrackInput) (*AcademyTrack, error) {
	return nil, nil
}
func (s *stubAcademyStore) UpdateTrack(ctx context.Context, id pgtype.UUID, input AcademyUpdateTrackInput) (*AcademyTrack, error) {
	return nil, nil
}
func (s *stubAcademyStore) ListLessons(ctx context.Context) ([]AcademyLesson, error) {
	return s.lessons, nil
}
func (s *stubAcademyStore) CreateLesson(ctx context.Context, moduleID pgtype.UUID, input AcademyCreateLessonInput) (*AcademyLesson, error) {
	return nil, nil
}
func (s *stubAcademyStore) UpdateLesson(ctx context.Context, id pgtype.UUID, input AcademyUpdateLessonInput) (*AcademyLesson, error) {
	return nil, nil
}
func (s *stubAcademyStore) ReorderLessons(ctx context.Context, entries []AcademyReorderEntry) error {
	return nil
}
func (s *stubAcademyStore) ListModules(ctx context.Context, trackID pgtype.UUID) ([]AcademyModule, error) {
	return s.modules, s.listErr
}
func (s *stubAcademyStore) ListAllModules(ctx context.Context) ([]AcademyModule, error) {
	return s.modules, s.listErr
}
func (s *stubAcademyStore) CreateModule(ctx context.Context, trackID pgtype.UUID, input AcademyCreateModuleInput) (*AcademyModule, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	return s.module, nil
}
func (s *stubAcademyStore) UpdateModule(ctx context.Context, id pgtype.UUID, input AcademyUpdateModuleInput) (*AcademyModule, error) {
	if input.SortOrder != nil {
		s.updatedPos = append(s.updatedPos, *input.SortOrder)
	}
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	return s.module, nil
}
func (s *stubAcademyStore) DeleteModule(ctx context.Context, id pgtype.UUID) error {
	return s.deleteErr
}

func TestAcademyModulesListReturnsModules(t *testing.T) {
	store := &stubAcademyStore{modules: []AcademyModule{{Title: "M1", SortOrder: 0}, {Title: "M2", SortOrder: 1}}}
	h := AcademyModulesListHandler(&ToolDeps{Academy: store})

	res, err := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["total"].(float64) != 2 {
		t.Fatalf("total %v", out["total"])
	}
}

func TestAcademyModulesCreateValidatesInput(t *testing.T) {
	h := AcademyModulesCreateHandler(&ToolDeps{Academy: &stubAcademyStore{}})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_arguments" {
		t.Fatalf("expected title validation, got %v", out["code"])
	}

	res, _ = h(context.Background(), json.RawMessage(`{"track_id":"bad","title":"x"}`), pgtype.UUID{})
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_track_id" {
		t.Fatalf("expected track id validation, got %v", out["code"])
	}
}

func TestAcademyModulesCreateSuccess(t *testing.T) {
	m := &AcademyModule{Title: "Visa Basics", Slug: "visa-basics", SortOrder: 0}
	h := AcademyModulesCreateHandler(&ToolDeps{Academy: &stubAcademyStore{module: m}})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","title":"Visa Basics"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	mod := out["module"].(map[string]any)
	if mod["title"] != "Visa Basics" {
		t.Fatalf("module %v", mod)
	}
}

func TestAcademyModulesReorderAppliesPositions(t *testing.T) {
	store := &stubAcademyStore{module: &AcademyModule{}}
	h := AcademyModulesReorderHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","module_ids":["11111111-1111-1111-1111-111111111111","22222222-2222-2222-2222-222222222222","33333333-3333-3333-3333-333333333333"]}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["reordered"].(float64) != 3 {
		t.Fatalf("reordered %v", out["reordered"])
	}
	if len(store.updatedPos) != 3 || store.updatedPos[0] != 0 || store.updatedPos[2] != 2 {
		t.Fatalf("positions %v", store.updatedPos)
	}
}

func TestAcademyModulesDeletePropagatesError(t *testing.T) {
	store := &stubAcademyStore{deleteErr: errors.New("violates foreign key")}
	h := AcademyModulesDeleteHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"module_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "module_delete_failed" {
		t.Fatalf("expected delete failure propagation, got %v", out["code"])
	}
}
