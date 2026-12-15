package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

type stubAgentSpacesService struct {
	types             []gen.SpaceType
	typeBySlug        map[string]gen.SpaceType
	spaces            map[string]gen.GetSpaceByIDRow
	maxSpaces         int
	count             int
	inferParent       pgtype.UUID
	inferParentIDs    []pgtype.UUID
	created           bool
	createParams      gen.CreateSpaceParams
	createCreator     pgtype.UUID
	createParentIDs   []pgtype.UUID
	autoPopulateCalls int
	searchIndexCalls  int
}

func (s *stubAgentSpacesService) FindCitySpaceByName(ctx context.Context, cityName string) (gen.FindCitySpaceByNameRow, error) {
	return gen.FindCitySpaceByNameRow{}, errors.New("not implemented")
}

func (s *stubAgentSpacesService) GetSpaceByGeoCode(ctx context.Context, countryCode string) (gen.GetSpaceByGeoCodeRow, error) {
	return gen.GetSpaceByGeoCodeRow{}, errors.New("not implemented")
}

func (s *stubAgentSpacesService) FindSpacesByKeywords(ctx context.Context, keywords []string) ([]gen.FindSpacesByKeywordsRow, error) {
	return nil, errors.New("not implemented")
}

func (s *stubAgentSpacesService) GetSpace(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	if row, ok := s.spaces[uuidString(id)]; ok {
		return row, nil
	}
	return gen.GetSpaceByIDRow{}, errors.New("not found")
}

func (s *stubAgentSpacesService) ListSpaces(ctx context.Context, viewerUserID pgtype.UUID) ([]gen.ListSpacesRow, error) {
	return nil, errors.New("not implemented")
}

func (s *stubAgentSpacesService) ListSpaceTypesFiltered(ctx context.Context, search, categoryFilter string, selectableOnly bool) ([]gen.SpaceType, error) {
	return s.types, nil
}

func (s *stubAgentSpacesService) GetSpaceType(ctx context.Context, id pgtype.UUID) (gen.SpaceType, error) {
	for _, st := range s.types {
		if st.ID == id {
			return st, nil
		}
	}
	return gen.SpaceType{}, errors.New("not found")
}

func (s *stubAgentSpacesService) GetSpaceTypeBySlug(ctx context.Context, slug string) (gen.SpaceType, error) {
	if st, ok := s.typeBySlug[slug]; ok {
		return st, nil
	}
	return gen.SpaceType{}, errors.New("not found")
}

func (s *stubAgentSpacesService) CreateSpace(ctx context.Context, params gen.CreateSpaceParams) (gen.CreateSpaceRow, error) {
	return gen.CreateSpaceRow{}, errors.New("CreateSpace must not be used by governed operator creation")
}

func (s *stubAgentSpacesService) CreateSpaceWithOwner(ctx context.Context, params gen.CreateSpaceParams, creatorUserID pgtype.UUID, parentSpaceIDs []pgtype.UUID) (gen.CreateSpaceRow, error) {
	s.created = true
	s.createParams = params
	s.createCreator = creatorUserID
	s.createParentIDs = append([]pgtype.UUID(nil), parentSpaceIDs...)
	id, _ := scanUUID("99999999-9999-9999-9999-999999999999")
	return gen.CreateSpaceRow{
		ID:             id,
		ParentID:       params.ParentID,
		SpaceTypeID:    params.SpaceTypeID,
		Name:           params.Name,
		Slug:           params.Slug,
		Description:    params.Description,
		GeoCode:        params.GeoCode,
		Level:          params.Level,
		Visibility:     params.Visibility,
		PostingPerm:    params.PostingPerm,
		ReplyingPerm:   params.ReplyingPerm,
		CommentingPerm: params.CommentingPerm,
		JoiningPerm:    params.JoiningPerm,
		Status:         params.Status,
	}, nil
}

func (s *stubAgentSpacesService) GetUserMaxSpacesCreatable(ctx context.Context, userID pgtype.UUID) (int, error) {
	return s.maxSpaces, nil
}

func (s *stubAgentSpacesService) CountSpacesByOwner(ctx context.Context, userID pgtype.UUID) (int, error) {
	return s.count, nil
}

func (s *stubAgentSpacesService) LinkSpaceToPrimarySpaces(ctx context.Context, spaceID pgtype.UUID, name, geoCode string) (pgtype.UUID, []pgtype.UUID, error) {
	return s.inferParent, append([]pgtype.UUID(nil), s.inferParentIDs...), nil
}

func (s *stubAgentSpacesService) EnqueueAutoPopulate(ctx context.Context, spaceID pgtype.UUID) {
	s.autoPopulateCalls++
}

func (s *stubAgentSpacesService) EnqueueSearchIndex(ctx context.Context, spaceID pgtype.UUID, operation string) {
	s.searchIndexCalls++
}

func (s *stubAgentSpacesService) UpdateSpace(ctx context.Context, params gen.UpdateSpaceParams) (gen.UpdateSpaceRow, error) {
	return gen.UpdateSpaceRow{}, errors.New("not implemented")
}

type stubAgentPermissionChecker struct {
	perms map[string]bool
}

func (p *stubAgentPermissionChecker) HasPermission(ctx context.Context, userID pgtype.UUID, permKey string) bool {
	return p.perms[permKey]
}

func testSpaceType(t *testing.T, slug string) gen.SpaceType {
	t.Helper()
	id, err := scanUUID("44444444-4444-4444-4444-444444444444")
	if err != nil {
		t.Fatal(err)
	}
	category := "community"
	return gen.SpaceType{ID: id, Name: "Community", Slug: slug, Category: &category}
}

func TestSpacesTypesListHandlerSuccess(t *testing.T) {
	t.Parallel()

	st := testSpaceType(t, "community")
	deps := &ToolDeps{Spaces: &stubAgentSpacesService{types: []gen.SpaceType{st}}}
	tr, err := SpacesTypesListHandler(deps)(t.Context(), json.RawMessage(`{"selectable_only":true}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success", tr.Status)
	}
	m := parseToolResult(t, tr)
	if m["total"] != float64(1) {
		t.Fatalf("total = %v, want 1", m["total"])
	}
	types := m["types"].([]any)
	first := types[0].(map[string]any)
	if first["slug"] != "community" || first["category"] != "community" {
		t.Fatalf("unexpected first type: %#v", first)
	}
}

func TestSpacesCreateHandlerUsesOwnerPathAndParent(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	parentID := mustUUID(t, "22222222-2222-2222-2222-222222222222")
	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
		maxSpaces:  5,
		spaces: map[string]gen.GetSpaceByIDRow{
			uuidString(parentID): {ID: parentID, Name: "Canada", Level: "country", Status: "active"},
		},
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}

	args := json.RawMessage(`{
		"name":"Canada PR Support",
		"slug":"canada-pr-support",
		"level":"custom",
		"space_type_slug":"community",
		"parent_space_ids":["` + uuidString(parentID) + `"]
	}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, result = %v", tr.Status, parseToolResult(t, tr))
	}
	if !svc.created {
		t.Fatal("CreateSpaceWithOwner was not called")
	}
	if svc.createCreator != userID {
		t.Fatalf("creator = %v, want %v", svc.createCreator, userID)
	}
	if len(svc.createParentIDs) != 1 || svc.createParentIDs[0] != parentID {
		t.Fatalf("parent ids = %#v, want parent", svc.createParentIDs)
	}
	if svc.createParams.SpaceTypeID != typeRow.ID {
		t.Fatalf("space type id = %v, want %v", svc.createParams.SpaceTypeID, typeRow.ID)
	}
	if svc.createParams.Status != "active" || svc.createParams.Visibility != "public" || svc.createParams.PostingPerm != "members" || svc.createParams.ReplyingPerm != "open" || svc.createParams.CommentingPerm != "open" {
		t.Fatalf("unexpected creation params: %#v", svc.createParams)
	}
	if svc.searchIndexCalls != 1 {
		t.Fatalf("search index calls = %d, want 1", svc.searchIndexCalls)
	}
	if svc.autoPopulateCalls != 0 {
		t.Fatalf("auto-populate calls = %d, want 0 for ordinary custom space", svc.autoPopulateCalls)
	}

	m := parseToolResult(t, tr)
	if m["space_type_slug"] != "community" || m["owner_user_id"] != uuidString(userID) {
		t.Fatalf("unexpected result: %#v", m)
	}
}

func TestSpacesCreateHandlerRejectsMissingPrimaryParent(t *testing.T) {
	t.Parallel()

	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
		maxSpaces:  5,
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
	args := json.RawMessage(`{"name":"Remote Workers","slug":"remote-workers","level":"custom","space_type_slug":"community"}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "missing_primary_parent" {
		t.Fatalf("code = %v, want missing_primary_parent", m["code"])
	}
	if svc.created {
		t.Fatal("space was created despite missing parent")
	}
}

func TestSpacesCreateHandlerRejectsPrimaryLevelWithoutAdmin(t *testing.T) {
	t.Parallel()

	typeRow := testSpaceType(t, "country")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"country": typeRow},
		maxSpaces:  -1,
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
	args := json.RawMessage(`{"name":"Atlantis","slug":"atlantis","level":"country","space_type_slug":"country"}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "unauthorized_primary_level" {
		t.Fatalf("code = %v, want unauthorized_primary_level", m["code"])
	}
}

func TestSpacesCreateHandlerRejectsZeroQuota(t *testing.T) {
	t.Parallel()

	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
		maxSpaces:  0,
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
	args := json.RawMessage(`{"name":"Test","slug":"test-space","level":"custom","space_type_slug":"community"}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "quota_exceeded" {
		t.Fatalf("code = %v, want quota_exceeded", m["code"])
	}
}
