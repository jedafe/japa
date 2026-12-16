package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

type stubAgentSpacesService struct {
	types             []gen.SpaceType
	typeBySlug        map[string]gen.SpaceType
	spaces            map[string]gen.GetSpaceByIDRow
	parents           []gen.GetParentSpacesBySpaceIDRow
	children          []gen.GetChildSpacesByParentIDRow
	isMember          bool
	isOwner           bool
	inferParent       pgtype.UUID
	inferParentIDs    []pgtype.UUID
	created           bool
	createParams      gen.CreateSpaceParams
	createCreator     pgtype.UUID
	createParentIDs   []pgtype.UUID
	autoPopulateCalls int
	searchIndexCalls  int
	ragIndexCalls     int
	ragVisibility     string
	ragText           string
	strongReads       int
	createErr         error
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

func (s *stubAgentSpacesService) GetSpaceStrong(ctx context.Context, id pgtype.UUID) (gen.GetSpaceByIDRow, error) {
	s.strongReads++
	return s.GetSpace(ctx, id)
}

func (s *stubAgentSpacesService) GetParentSpaces(ctx context.Context, spaceID pgtype.UUID) ([]gen.GetParentSpacesBySpaceIDRow, error) {
	return append([]gen.GetParentSpacesBySpaceIDRow(nil), s.parents...), nil
}

func (s *stubAgentSpacesService) GetChildSpaces(ctx context.Context, spaceID pgtype.UUID) ([]gen.GetChildSpacesByParentIDRow, error) {
	return append([]gen.GetChildSpacesByParentIDRow(nil), s.children...), nil
}

func (s *stubAgentSpacesService) IsMember(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	return s.isMember, nil
}

func (s *stubAgentSpacesService) IsOwner(ctx context.Context, spaceID, userID pgtype.UUID) (bool, error) {
	return s.isOwner, nil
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

func (s *stubAgentSpacesService) CreateSpaceWithOwner(ctx context.Context, params gen.CreateSpaceParams, creatorUserID pgtype.UUID, parentSpaceIDs []pgtype.UUID, enforceQuota bool) (gen.CreateSpaceRow, error) {
	s.created = true
	s.createParams = params
	s.createCreator = creatorUserID
	s.createParentIDs = append([]pgtype.UUID(nil), parentSpaceIDs...)
	if s.createErr != nil {
		return gen.CreateSpaceRow{}, s.createErr
	}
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

func (s *stubAgentSpacesService) LinkSpaceToPrimarySpaces(ctx context.Context, spaceID pgtype.UUID, name, geoCode string) (pgtype.UUID, []pgtype.UUID, error) {
	return s.inferParent, append([]pgtype.UUID(nil), s.inferParentIDs...), nil
}

func (s *stubAgentSpacesService) EnqueueAutoPopulate(ctx context.Context, spaceID pgtype.UUID) {
	s.autoPopulateCalls++
}

func (s *stubAgentSpacesService) EnqueueSearchIndex(ctx context.Context, spaceID pgtype.UUID, operation string) {
	s.searchIndexCalls++
}

func (s *stubAgentSpacesService) IndexSpaceRAG(ctx context.Context, spaceID pgtype.UUID, visibility, name, description string, keywords []string) {
	s.ragIndexCalls++
	s.ragVisibility = visibility
	s.ragText = name + "|" + description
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

func TestSpacesReadHandlerIncludesHierarchyAndOwnershipReadback(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	spaceID := mustUUID(t, "99999999-9999-9999-9999-999999999999")
	parentID := mustUUID(t, "22222222-2222-2222-2222-222222222222")
	childID := mustUUID(t, "33333333-3333-3333-3333-333333333333")
	svc := &stubAgentSpacesService{
		spaces: map[string]gen.GetSpaceByIDRow{
			uuidString(spaceID): {ID: spaceID, Name: "Canada Nigerians", Slug: "canada-nigerians", Level: "custom", Status: "active"},
		},
		parents: []gen.GetParentSpacesBySpaceIDRow{
			{ID: parentID, Name: "Canada", Slug: "canada", Level: "country", Status: "active"},
		},
		children: []gen.GetChildSpacesByParentIDRow{
			{ID: childID, Name: "Toronto Nigerians", Slug: "toronto-nigerians", Level: "custom", Status: "active"},
		},
		isMember: true,
		isOwner:  true,
	}
	deps := &ToolDeps{Spaces: svc}

	tr, err := SpacesReadHandler(deps)(t.Context(), json.RawMessage(`{"space_id":"99999999-9999-9999-9999-999999999999"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	m := parseToolResult(t, tr)
	space := m["space"].(map[string]any)
	if space["caller_is_member"] != true || space["caller_is_owner"] != true {
		t.Fatalf("membership readback = %v/%v, want true/true", space["caller_is_member"], space["caller_is_owner"])
	}
	parentIDs := space["parent_space_ids"].([]any)
	if len(parentIDs) != 1 || parentIDs[0] != uuidString(parentID) {
		t.Fatalf("parent ids = %#v, want %s", parentIDs, uuidString(parentID))
	}
	childIDs := space["child_space_ids"].([]any)
	if len(childIDs) != 1 || childIDs[0] != uuidString(childID) {
		t.Fatalf("child ids = %#v, want %s", childIDs, uuidString(childID))
	}
	if space["parent_space_count"] != float64(1) || space["child_space_count"] != float64(1) {
		t.Fatalf("hierarchy counts = %v/%v, want 1/1", space["parent_space_count"], space["child_space_count"])
	}
	if space["parent_spaces_truncated"] != false || space["child_spaces_truncated"] != false {
		t.Fatalf("single-row hierarchy unexpectedly truncated")
	}
}

func TestSpacesReadHandlerCapsLargeHierarchyReadback(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	spaceID := mustUUID(t, "99999999-9999-9999-9999-999999999999")
	children := make([]gen.GetChildSpacesByParentIDRow, 0, agentSpaceHierarchySummaryLimit+1)
	for i := 0; i < agentSpaceHierarchySummaryLimit+1; i++ {
		id := mustUUID(t, fmt.Sprintf("33333333-3333-3333-3333-%012d", i+1))
		children = append(children, gen.GetChildSpacesByParentIDRow{ID: id, Name: "Child", Slug: "child", Level: "custom", Status: "active"})
	}
	svc := &stubAgentSpacesService{
		spaces: map[string]gen.GetSpaceByIDRow{
			uuidString(spaceID): {ID: spaceID, Name: "Hub", Slug: "hub", Level: "custom", Status: "active"},
		},
		children: children,
	}
	tr, err := SpacesReadHandler(&ToolDeps{Spaces: svc})(t.Context(), json.RawMessage(`{"space_id":"99999999-9999-9999-9999-999999999999"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	space := parseToolResult(t, tr)["space"].(map[string]any)
	if got := len(space["child_space_ids"].([]any)); got != agentSpaceHierarchySummaryLimit {
		t.Fatalf("child id len = %d, want cap %d", got, agentSpaceHierarchySummaryLimit)
	}
	if space["child_space_count"] != float64(agentSpaceHierarchySummaryLimit+1) || space["child_spaces_truncated"] != true {
		t.Fatalf("child count/truncated = %v/%v", space["child_space_count"], space["child_spaces_truncated"])
	}
}

func TestSpacesCreateRejectsMalformedAxesBeforeParentResolution(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		args string
		code string
	}{
		{"status", `{"name":"Status Circle","slug":"status-circle","level":"custom","space_type_slug":"community","status":"draft"}`, "invalid_status"},
		{"visibility", `{"name":"Visibility Circle","slug":"visibility-circle","level":"custom","space_type_slug":"community","visibility":"everyone"}`, "invalid_visibility"},
		{"posting", `{"name":"Posting Circle","slug":"posting-circle","level":"custom","space_type_slug":"community","posting_perm":"public"}`, "invalid_permission_axis"},
		{"joining", `{"name":"Joining Circle","slug":"joining-circle","level":"custom","space_type_slug":"community","joining_perm":"members"}`, "invalid_joining_perm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc := &stubAgentSpacesService{}
			deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
			tr, err := SpacesCreateHandler(deps)(t.Context(), json.RawMessage(tc.args), pgtype.UUID{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			m := parseToolResult(t, tr)
			if m["code"] != tc.code {
				t.Fatalf("code = %v, want %s", m["code"], tc.code)
			}
		})
	}
}

func TestSpacesCreateHandlerUsesOwnerPathAndParent(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	parentID := mustUUID(t, "22222222-2222-2222-2222-222222222222")
	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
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

	// F1 regression: wiki_content must persist SQL NULL exactly like the REST
	// route. A jsonb 'null' literal is not equivalent — it pollutes RAG
	// embedding text and nil-map panics the wikidata stamp merge in
	// wiki:populate_facts.
	if len(svc.createParams.WikiContent) != 0 {
		t.Fatalf("wiki_content = %q, want empty (SQL NULL)", string(svc.createParams.WikiContent))
	}

	// F2 regression: the creation must fire the same RAG embedding side
	// effect as POST /api/v1/spaces so lane-created spaces join the
	// rag.search corpus (§69/ADR-069 BUG-001).
	if svc.ragIndexCalls != 1 {
		t.Fatalf("rag index calls = %d, want 1", svc.ragIndexCalls)
	}
	if svc.ragVisibility != "public" {
		t.Fatalf("rag visibility = %q, want public", svc.ragVisibility)
	}
	if svc.ragText != "Canada PR Support|" {
		t.Fatalf("rag text seed = %q, want name with empty description", svc.ragText)
	}

	// F3 regression: explicit parent validation is a writer-bound strong read
	// — the parent may have been created moments earlier in a chained
	// provisioning flow, and a replica-lagged read falsely rejects it.
	if svc.strongReads != 1 {
		t.Fatalf("strong parent reads = %d, want 1", svc.strongReads)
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

func TestSpacesCreateHandlerMapsQuotaExceeded(t *testing.T) {
	t.Parallel()

	// Quota enforcement is transactional inside the real service (the
	// per-creator advisory lock plus in-transaction grant/count reads close
	// the check-then-insert race, §103). The lane's responsibility is the
	// machine-readable mapping: errpkg.ErrQuotaExceeded must surface as the
	// quota_exceeded tool code, not a raw creation failure.
	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	parentID := mustUUID(t, "22222222-2222-2222-2222-222222222222")
	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
		spaces: map[string]gen.GetSpaceByIDRow{
			uuidString(parentID): {ID: parentID, Name: "Canada", Level: "country", Status: "active"},
		},
		createErr: fmt.Errorf("%w: maximum number of creatable spaces reached", errpkg.ErrQuotaExceeded),
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
	args := json.RawMessage(`{
		"name":"Canada PR Support",
		"slug":"test-space",
		"level":"custom",
		"space_type_slug":"community",
		"parent_space_ids":["` + uuidString(parentID) + `"]
	}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "quota_exceeded" {
		t.Fatalf("code = %v, want quota_exceeded", m["code"])
	}
}

func TestSpacesCreateHandlerMapsDuplicateSlug(t *testing.T) {
	t.Parallel()

	// A taken slug surfaces as the distinct machine-readable space_slug_taken
	// code — not a raw SQLSTATE dump inside space_create_failed — so the host
	// can re-plan with a different slug. The service wraps errpkg.ErrDuplicate
	// for both the advisory pre-check and a raced 23505 (mirroring the
	// personas taken-username pattern).
	userID := mustUUID(t, "11111111-1111-1111-1111-111111111111")
	parentID := mustUUID(t, "22222222-2222-2222-2222-222222222222")
	typeRow := testSpaceType(t, "community")
	svc := &stubAgentSpacesService{
		typeBySlug: map[string]gen.SpaceType{"community": typeRow},
		spaces: map[string]gen.GetSpaceByIDRow{
			uuidString(parentID): {ID: parentID, Name: "Canada", Level: "country", Status: "active"},
		},
		createErr: fmt.Errorf("space slug %q is already taken: %w", "test-space", errpkg.ErrDuplicate),
	}
	deps := &ToolDeps{Spaces: svc, Permission: &stubAgentPermissionChecker{perms: map[string]bool{}}}
	args := json.RawMessage(`{
		"name":"Canada PR Support",
		"slug":"test-space",
		"level":"custom",
		"space_type_slug":"community",
		"parent_space_ids":["` + uuidString(parentID) + `"]
	}`)
	tr, err := SpacesCreateHandler(deps)(t.Context(), args, userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "space_slug_taken" {
		t.Fatalf("code = %v, want space_slug_taken", m["code"])
	}
}
