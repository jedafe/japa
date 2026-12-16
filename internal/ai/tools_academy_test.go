package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type stubAcademyStore struct {
	modules           []AcademyModule
	tracks            []AcademyTrack
	lessons           []AcademyLesson
	module            *AcademyModule
	listErr           error
	createErr         error
	updateErr         error
	deleteErr         error
	updatedPos        []int32
	updateTrackInput  *AcademyUpdateTrackInput
	createLessonInput *AcademyCreateLessonInput
	updateLessonInput *AcademyUpdateLessonInput
}

func (s *stubAcademyStore) ListTracks(ctx context.Context) ([]AcademyTrack, error) {
	return s.tracks, nil
}
func (s *stubAcademyStore) CreateTrack(ctx context.Context, input AcademyCreateTrackInput) (*AcademyTrack, error) {
	return nil, nil
}
func (s *stubAcademyStore) UpdateTrack(ctx context.Context, id pgtype.UUID, input AcademyUpdateTrackInput) (*AcademyTrack, error) {
	s.updateTrackInput = &input
	return &AcademyTrack{ID: id}, nil
}
func (s *stubAcademyStore) ListLessons(ctx context.Context) ([]AcademyLesson, error) {
	return s.lessons, nil
}
func (s *stubAcademyStore) CreateLesson(ctx context.Context, moduleID pgtype.UUID, input AcademyCreateLessonInput) (*AcademyLesson, error) {
	s.createLessonInput = &input
	return &AcademyLesson{ModuleID: moduleID, Title: input.Title, Slug: input.Slug, LessonType: input.LessonType}, nil
}
func (s *stubAcademyStore) UpdateLesson(ctx context.Context, id pgtype.UUID, input AcademyUpdateLessonInput) (*AcademyLesson, error) {
	s.updateLessonInput = &input
	return &AcademyLesson{ID: id}, nil
}
func (s *stubAcademyStore) ReorderLessons(ctx context.Context, entries []AcademyReorderEntry) error {
	for _, e := range entries {
		s.updatedPos = append(s.updatedPos, e.SortOrder)
	}

	return nil
}

func (s *stubAcademyStore) ReorderModules(ctx context.Context, entries []AcademyReorderEntry) error {
	for _, e := range entries {
		s.updatedPos = append(s.updatedPos, e.SortOrder)
	}

	return nil
}
func (s *stubAcademyStore) ListModules(ctx context.Context, trackID pgtype.UUID) ([]AcademyModule, error) {
	// Filter by parent track — the real service scopes modules per track,
	// and the visibility chain rule depends on that scoping being honest.
	out := make([]AcademyModule, 0, len(s.modules))
	for _, m := range s.modules {
		if m.TrackID == trackID {
			out = append(out, m)
		}
	}

	return out, s.listErr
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
	trackID, _ := scanUUID("11111111-1111-1111-1111-111111111111")
	store := &stubAcademyStore{modules: []AcademyModule{{TrackID: trackID, Title: "M1", SortOrder: 0}, {TrackID: trackID, Title: "M2", SortOrder: 1}}}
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

func TestAcademyTracksUpdatePreservesOmittedScalars(t *testing.T) {
	store := &stubAcademyStore{}
	h := AcademyTracksUpdateHandler(&ToolDeps{Academy: store})

	res, err := h(context.Background(), json.RawMessage(`{"track_id":"11111111-1111-1111-1111-111111111111","is_published":false,"sort_order":0}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if code, ok := out["code"]; ok {
		t.Fatalf("update failed: %v", code)
	}

	in := store.updateTrackInput
	if in == nil {
		t.Fatal("update input was not captured")
	}
	if in.Title != nil || in.Difficulty != nil || in.Description != nil {
		t.Fatalf("omitted fields must stay nil, got title=%v difficulty=%v description=%v", in.Title, in.Difficulty, in.Description)
	}
	if in.IsPublished == nil || *in.IsPublished != false {
		t.Fatalf("explicit false is_published must be preserved as present, got %v", in.IsPublished)
	}
	if in.SortOrder == nil || *in.SortOrder != 0 {
		t.Fatalf("explicit zero sort_order must be preserved as present, got %v", in.SortOrder)
	}
}

func TestAcademyLessonsCreateDefaultsAndValidatesLessonType(t *testing.T) {
	store := &stubAcademyStore{}
	h := AcademyLessonsCreateHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"module_id":"11111111-1111-1111-1111-111111111111","title":"Lesson","slug":"lesson"}`), pgtype.UUID{})
	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if code, ok := out["code"]; ok {
		t.Fatalf("create failed: %v", code)
	}
	if store.createLessonInput == nil || store.createLessonInput.LessonType != "article" {
		t.Fatalf("omitted lesson_type must default to article, got %+v", store.createLessonInput)
	}

	res, _ = h(context.Background(), json.RawMessage(`{"module_id":"11111111-1111-1111-1111-111111111111","title":"Lesson","slug":"lesson","lesson_type":"text"}`), pgtype.UUID{})
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_lesson_type" {
		t.Fatalf("text must be rejected as a legacy invalid type, got %v", out["code"])
	}
}

func TestAcademyLessonsUpdatePreservesOmittedScalars(t *testing.T) {
	store := &stubAcademyStore{}
	h := AcademyLessonsUpdateHandler(&ToolDeps{Academy: store})

	res, err := h(context.Background(), json.RawMessage(`{"lesson_id":"11111111-1111-1111-1111-111111111111","is_published":false,"sort_order":0}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if code, ok := out["code"]; ok {
		t.Fatalf("update failed: %v", code)
	}

	in := store.updateLessonInput
	if in == nil {
		t.Fatal("update input was not captured")
	}
	if in.Title != nil || in.LessonType != nil || in.Content != nil {
		t.Fatalf("omitted fields must stay nil, got title=%v lesson_type=%v content=%v", in.Title, in.LessonType, in.Content)
	}
	if in.IsPublished == nil || *in.IsPublished != false {
		t.Fatalf("explicit false is_published must be preserved as present, got %v", in.IsPublished)
	}
	if in.SortOrder == nil || *in.SortOrder != 0 {
		t.Fatalf("explicit zero sort_order must be preserved as present, got %v", in.SortOrder)
	}
	if in.MediaID.Valid {
		t.Fatal("omitted media_id must remain the invalid preserve sentinel")
	}
}

func TestAcademyLessonsUpdateMediaIDTriState(t *testing.T) {
	for _, tc := range []struct {
		name      string
		payload   string
		wantValid bool
		wantZero  bool
		wantCode  string
	}{
		{name: "omitted preserves", payload: ``, wantValid: false},
		{name: "empty detaches", payload: `,"media_id":""`, wantValid: true, wantZero: true},
		{name: "uuid replaces", payload: `,"media_id":"22222222-2222-2222-2222-222222222222"`, wantValid: true},
		{name: "invalid rejected", payload: `,"media_id":"not-a-uuid"`, wantCode: "invalid_media_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &stubAcademyStore{}
			h := AcademyLessonsUpdateHandler(&ToolDeps{Academy: store})
			payload := `{"lesson_id":"11111111-1111-1111-1111-111111111111"` + tc.payload + `}`

			res, _ := h(context.Background(), json.RawMessage(payload), pgtype.UUID{})
			var out map[string]any
			json.Unmarshal([]byte(res.Content), &out)
			if tc.wantCode != "" {
				if out["code"] != tc.wantCode {
					t.Fatalf("code = %v, want %v", out["code"], tc.wantCode)
				}
				return
			}
			if code, ok := out["code"]; ok {
				t.Fatalf("update failed: %v", code)
			}

			in := store.updateLessonInput
			if in == nil {
				t.Fatal("update input was not captured")
			}
			if in.MediaID.Valid != tc.wantValid {
				t.Fatalf("media valid = %v, want %v", in.MediaID.Valid, tc.wantValid)
			}
			if tc.wantZero && in.MediaID.String() != "00000000-0000-0000-0000-000000000000" {
				t.Fatalf("detach sentinel = %s, want zero UUID", in.MediaID.String())
			}
		})
	}
}

func TestAcademySlugify(t *testing.T) {
	cases := map[string]string{
		"Visa Basics":        "visa-basics",
		"  Spaced   Out  ":   "spaced-out",
		"Café au lait!":      "caf-au-lait",
		"already-slugged":    "already-slugged",
		"Numbers 101 inside": "numbers-101-inside",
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

// ---------------------------------------------------------------------------
// Cross-surface read enforcement (2026-12-10)
// ---------------------------------------------------------------------------

func TestAcademyTracksListHandler_NonStaffPublishedOnly(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Academy: &stubAcademyStore{
		tracks: []AcademyTrack{
			{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000a1"), Title: "Live track", IsPublished: true},
			{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000a2"), Title: "Draft track", IsPublished: false},
		},
	}}

	tr, err := AcademyTracksListHandler(deps)(t.Context(), json.RawMessage(`{}`), mustUUID(t, "00000000-0000-0000-0000-0000000000aa"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	tracks, _ := m["tracks"].([]any)
	if len(tracks) != 1 {
		t.Fatalf("non-staff must see only the published track, got %v", tracks)
	}
}

func TestAcademyTracksListHandler_StaffSeesDrafts(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{
		Academy: &stubAcademyStore{
			tracks: []AcademyTrack{
				{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000a1"), Title: "Live track", IsPublished: true},
				{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000a2"), Title: "Draft track", IsPublished: false},
			},
		},
		Permission: staticPermChecker{allowed: map[string]bool{"academy.admin.manage": true}},
	}

	tr, err := AcademyTracksListHandler(deps)(t.Context(), json.RawMessage(`{}`), mustUUID(t, "00000000-0000-0000-0000-0000000000aa"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	tracks, _ := m["tracks"].([]any)
	if len(tracks) != 2 {
		t.Fatalf("academy.admin.manage staff must see drafts, got %d tracks", len(tracks))
	}
}

func TestAcademyLessonsListHandler_ChainRule(t *testing.T) {
	t.Parallel()

	trackLive := mustUUID(t, "00000000-0000-0000-0000-0000000000a1")
	trackDraft := mustUUID(t, "00000000-0000-0000-0000-0000000000a2")
	modLive := mustUUID(t, "00000000-0000-0000-0000-0000000000b1")
	modDraft := mustUUID(t, "00000000-0000-0000-0000-0000000000b2")

	deps := &ToolDeps{Academy: &stubAcademyStore{
		tracks: []AcademyTrack{
			{ID: trackLive, Title: "Live", IsPublished: true},
			{ID: trackDraft, Title: "Draft", IsPublished: false},
		},
		modules: []AcademyModule{
			{ID: modLive, TrackID: trackLive, Title: "M1"},
			{ID: modDraft, TrackID: trackDraft, Title: "M2"},
		},
		lessons: []AcademyLesson{
			{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000c1"), ModuleID: modLive, Title: "published in live track", IsPublished: true},
			{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000c2"), ModuleID: modLive, Title: "draft in live track", IsPublished: false},
			{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000c3"), ModuleID: modDraft, Title: "published in draft track", IsPublished: true},
		},
	}}

	tr, err := AcademyLessonsListHandler(deps)(t.Context(), json.RawMessage(`{}`), mustUUID(t, "00000000-0000-0000-0000-0000000000aa"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	lessons, _ := m["lessons"].([]any)
	// Only the published lesson inside the published track is public:
	// draft lessons are invisible, and publication of the parent track is
	// required regardless of the lesson's own flag.
	if len(lessons) != 1 {
		t.Fatalf("chain rule must leave exactly one public lesson, got %v", lessons)
	}
	if lessons[0].(map[string]any)["title"] != "published in live track" {
		t.Fatalf("wrong lesson visible: %v", lessons[0])
	}
}
