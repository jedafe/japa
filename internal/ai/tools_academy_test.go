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
	trackID, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	m1, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	m2, _ := scanUUID("22222222-2222-2222-2222-222222222222")
	m3, _ := scanUUID("33333333-3333-3333-3333-333333333333")
	store := &stubAcademyStore{
		module:  &AcademyModule{},
		modules: []AcademyModule{{ID: m1, TrackID: trackID}, {ID: m2, TrackID: trackID}, {ID: m3, TrackID: trackID}},
	}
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

func TestAcademyModulesDeleteRefusesNonEmpty(t *testing.T) {
	moduleID, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	store := &stubAcademyStore{
		lessons: []AcademyLesson{{ModuleID: moduleID, Title: "L1"}},
	}
	h := AcademyModulesDeleteHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"module_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "module_not_empty" {
		t.Fatalf("expected module_not_empty refusal, got %v", out["code"])
	}
	if store.deleteErr == nil && out["deleted"] == true {
		t.Fatal("delete must not execute while lessons remain")
	}
}

func TestAcademyModulesDeleteEmptyProceeds(t *testing.T) {
	store := &stubAcademyStore{}
	h := AcademyModulesDeleteHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"module_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["deleted"] != true {
		t.Fatalf("empty module must delete, got %v", out)
	}
}

func TestAcademyModulesCreateDerivesSlug(t *testing.T) {
	store := &stubAcademyStore{module: &AcademyModule{Title: "Visa Basics", Slug: "visa-basics"}}
	h := AcademyModulesCreateHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","title":"Visa Basics"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["module"] == nil {
		t.Fatalf("create failed: %v", out)
	}
}

func TestAcademySlugify(t *testing.T) {
	cases := map[string]string{
		"Visa Basics":          "visa-basics",
		"  Spaced   Out  ":     "spaced-out",
		"Café au lait!":        "caf-au-lait",
		"already-slugged":      "already-slugged",
		"Numbers 101 inside":   "numbers-101-inside",
	}
	for in, want := range cases {
		if got := academySlugify(in); got != want {
			t.Errorf("academySlugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAcademyModulesReorderRejectsForeignModule(t *testing.T) {
	trackID, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	inTrack, _ := scanUUID("22222222-2222-2222-2222-222222222222")
	store := &stubAcademyStore{
		modules: []AcademyModule{{ID: inTrack, TrackID: trackID}},
		module:  &AcademyModule{},
	}
	h := AcademyModulesReorderHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","module_ids":["22222222-2222-2222-2222-222222222222","33333333-3333-3333-3333-333333333333"]}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "module_not_in_track" {
		t.Fatalf("expected module_not_in_track, got %v", out["code"])
	}
	if len(store.updatedPos) != 0 {
		t.Fatalf("no positions must be written when validation fails: %v", store.updatedPos)
	}
}

func TestAcademyModulesReorderValidatesBeforeWriting(t *testing.T) {
	// ordering guarantee: validation happens for ALL modules before ANY
	// position update — a mid-list foreign module must leave zero writes.
	trackID, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	inTrack, _ := scanUUID("22222222-2222-2222-2222-222222222222")
	store := &stubAcademyStore{
		modules: []AcademyModule{{ID: inTrack, TrackID: trackID}},
		module:  &AcademyModule{},
	}
	h := AcademyModulesReorderHandler(&ToolDeps{Academy: store})

	// foreign module in position 1 — without pre-validation, position 0
	// would already be written before the failure
	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","module_ids":["22222222-2222-2222-2222-222222222222","33333333-3333-3333-3333-333333333333"]}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if len(store.updatedPos) != 0 {
		t.Fatalf("validation must complete before any write: %v positions written", store.updatedPos)
	}
}

func TestAcademyModulesCreateRejectsUnderivableSlug(t *testing.T) {
	store := &stubAcademyStore{module: &AcademyModule{}}
	h := AcademyModulesCreateHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","title":"!!!"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_arguments" {
		t.Fatalf("punctuation-only title must fail validation, got %v", out)
	}
}
