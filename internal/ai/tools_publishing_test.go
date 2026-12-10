package ai

import (
	"fmt"
	"strings"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

func TestPublishingPreflightNoMatchesRecommendsCreate(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := PublishingPreflightHandler(deps, nil)

	res, err := h(context.Background(), json.RawMessage(`{"title":"Unique title xyz"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}

	var out map[string]any
	if json.Unmarshal([]byte(res.Content), &out) != nil {
		t.Fatal("result not json")
	}
	if out["dedupe_recommendation"] != "create_new" {
		t.Fatalf("dedupe %v", out["dedupe_recommendation"])
	}
	if out["recommended_path"] != "content.create" {
		t.Fatalf("path %v", out["recommended_path"])
	}
	if out["high_stakes"] != false {
		t.Fatal("expected non-high-stakes")
	}
}

func TestPublishingPreflightHighStakesRoutesToDraft(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := PublishingPreflightHandler(deps, nil)

	res, _ := h(context.Background(), json.RawMessage(`{"title":"Visa guide","guide_category":"visa","tags":["immigration-advice"]}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["high_stakes"] != true {
		t.Fatal("expected high-stakes detection mirroring the write path")
	}
	if out["recommended_path"] != "content.create_draft" {
		t.Fatalf("path %v", out["recommended_path"])
	}
	if out["requires_hitl"] != true {
		t.Fatal("requires_hitl must mirror high-stakes outcome")
	}
}

func TestPublishingPreflightMatchesTriggerReview(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{
		searchResults: []gen.ListContentsRow{{Title: "Visa guide", Status: "published", ContentType: "guide"}},
	}}
	h := PublishingPreflightHandler(deps, nil)

	res, _ := h(context.Background(), json.RawMessage(`{"title":"Visa guide"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["dedupe_recommendation"] != "review_matches" {
		t.Fatalf("dedupe %v", out["dedupe_recommendation"])
	}
	if out["match_count"].(float64) != 1 {
		t.Fatalf("match_count %v", out["match_count"])
	}
}

func TestPublishingPreflightRequiresTitle(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := PublishingPreflightHandler(deps, nil)

	res, _ := h(context.Background(), json.RawMessage(`{}`), pgtype.UUID{})
	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_arguments" {
		t.Fatalf("expected invalid_arguments, got %v", out["code"])
	}
}

func TestPublishingVerifyNotFound(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{getContentErr: errors.New("no rows")}}
	h := PublishingVerifyHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != false || out["live"] != false {
		t.Fatalf("expected not-found non-live, got %v", out)
	}
}

func TestPublishingVerifyLivePublished(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{content: gen.GetContentByIDRow{
		Title: "X", Slug: "x", ContentType: "article", Status: "published", Visibility: "public", Body: "body",
	}}}
	h := PublishingVerifyHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["live"] != true {
		t.Fatalf("expected live, problems %v", out["problems"])
	}
	if n := len(out["problems"].([]any)); n != 0 {
		t.Fatalf("expected no problems, got %v", out["problems"])
	}
}

func TestPublishingVerifyDraftReportsProblems(t *testing.T) {
	// The caller is the author — drafts are only visible to their author
	// and the moderation tier, which is exactly who verification is for.
	authorID, _ := scanUUID("22222222-2222-2222-2222-222222222222")
	deps := &ToolDeps{Content: &stubContentService{content: gen.GetContentByIDRow{
		Title: "X", ContentType: "article", Status: "draft", Visibility: "public", Body: "body",
		AuthorID: authorID,
	}}}
	h := PublishingVerifyHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111"}`), authorID)

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["live"] != false {
		t.Fatal("draft must not be live")
	}
	problems := out["problems"].([]any)
	found := false
	for _, p := range problems {
		if p == "status_not_published" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected status_not_published in %v", problems)
	}
}

func TestPublishingVerifyAcademyTrack(t *testing.T) {
	trackID, _ := scanUUID("01010101-0101-0101-0101-010101010101")
	moduleID, _ := scanUUID("02020202-0202-0202-0202-020202020202")
	lessonID, _ := scanUUID("03030303-0303-0303-0303-030303030303")
	content := "lesson body"
	store := &stubAcademyStore{
		tracks:  []AcademyTrack{{ID: trackID, Title: "T", Slug: "t", IsPublished: true}},
		modules: []AcademyModule{{ID: moduleID, TrackID: trackID, Title: "M"}},
		lessons: []AcademyLesson{{ID: lessonID, ModuleID: moduleID, Title: "L", IsPublished: true, Content: &content}},
	}
	h := PublishingVerifyHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"academy_track","entity_id":"01010101-0101-0101-0101-010101010101"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != true || out["live"] != true {
		t.Fatalf("expected live track, got %v", out)
	}
	if out["module_count"].(float64) != 1 || out["published_lessons"].(float64) != 1 {
		t.Fatalf("counts wrong: %v", out)
	}
}

func TestPublishingVerifyAcademyTrackUnpublished(t *testing.T) {
	trackID, _ := scanUUID("01010101-0101-0101-0101-010101010101")
	store := &stubAcademyStore{
		tracks: []AcademyTrack{{ID: trackID, Title: "T", IsPublished: false}},
	}
	// Draft verification is the editorial workflow: the caller holds the
	// academy staff node, so the full problem report is visible.
	h := PublishingVerifyHandler(&ToolDeps{
		Academy:    store,
		Permission: staticPermChecker{allowed: map[string]bool{"academy.admin.manage": true}},
	})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"academy_track","entity_id":"01010101-0101-0101-0101-010101010101"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["live"] != false {
		t.Fatal("unpublished track must not be live")
	}
	problems := out["problems"].([]any)
	var hasUnpub, hasNoModules bool
	for _, p := range problems {
		if p == "track_not_published" {
			hasUnpub = true
		}
		if p == "no_modules" {
			hasNoModules = true
		}
	}
	if !hasUnpub || !hasNoModules {
		t.Fatalf("problems %v", problems)
	}
}

func TestPublishingVerifyAcademyLesson(t *testing.T) {
	moduleID, _ := scanUUID("02020202-0202-0202-0202-020202020202")
	lessonID, _ := scanUUID("09090909-0909-0909-0909-090909090909")
	store := &stubAcademyStore{
		lessons: []AcademyLesson{{ID: lessonID, ModuleID: moduleID, Title: "L", IsPublished: false}},
	}
	// Staff view: draft lessons verify with their full problem report.
	h := PublishingVerifyHandler(&ToolDeps{
		Academy:    store,
		Permission: staticPermChecker{allowed: map[string]bool{"academy.admin.manage": true}},
	})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"academy_lesson","entity_id":"09090909-0909-0909-0909-090909090909"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["live"] != false {
		t.Fatal("unpublished contentless lesson must not be live")
	}
	problems := fmt.Sprint(out["problems"])
	if !strings.Contains(problems, "lesson_not_published") || !strings.Contains(problems, "content_missing") {
		t.Fatalf("problems %v", problems)
	}
}

func TestPublishingVerifyAcademyTrackUnpublishedInvisibleToNonStaff(t *testing.T) {
	trackID, _ := scanUUID("01010101-0101-0101-0101-010101010101")
	store := &stubAcademyStore{
		tracks: []AcademyTrack{{ID: trackID, Title: "T", IsPublished: false}},
	}
	h := PublishingVerifyHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"academy_track","entity_id":"01010101-0101-0101-0101-010101010101"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	// Cross-surface read enforcement: unpublished curriculum verifies as
	// absent for non-staff — no metadata leak through the problems array.
	if out["exists"] != false {
		t.Fatalf("unpublished track must verify as absent for non-staff, got %v", out)
	}
}

func TestPublishingVerifyAcademyLessonChainRule(t *testing.T) {
	trackID, _ := scanUUID("01010101-0101-0101-0101-010101010101")
	moduleID, _ := scanUUID("02020202-0202-0202-0202-020202020202")
	lessonID, _ := scanUUID("09090909-0909-0909-0909-090909090909")
	content := "body"
	store := &stubAcademyStore{
		// Published lesson inside an UNPUBLISHED track — invisible to
		// non-staff even though the lesson itself is published.
		tracks:  []AcademyTrack{{ID: trackID, Title: "T", IsPublished: false}},
		modules: []AcademyModule{{ID: moduleID, TrackID: trackID, Title: "M"}},
		lessons: []AcademyLesson{{ID: lessonID, ModuleID: moduleID, Title: "L", IsPublished: true, Content: &content}},
	}
	h := PublishingVerifyHandler(&ToolDeps{Academy: store})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"academy_lesson","entity_id":"09090909-0909-0909-0909-090909090909"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != false {
		t.Fatalf("lesson in unpublished track must verify as absent for non-staff, got %v", out)
	}
}

func TestPublishingVerifyDocsPageAudienceGate(t *testing.T) {
	pageID := "04040404-0404-0404-0404-040404040404"
	docs := &stubDocsService{page: &DocsPage{
		ID: pageID, Title: "Admin playbook", Audience: "admin", ReviewStatus: "published",
		Content: json.RawMessage(`{"type":"doc"}`),
	}}
	h := PublishingVerifyHandler(&ToolDeps{Docs: docs})

	// Published but admin-audience: invisible to ordinary members.
	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"docs_page","entity_id":"`+pageID+`"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != false {
		t.Fatalf("admin-audience page must verify as absent for non-staff, got %v", out)
	}
}

func TestPublishingVerifyWikiPage(t *testing.T) {
	wiki := &stubWikiService{detail: &WikiPageDetail{
		ID: "p1", SpaceSlug: "canada", Slug: "visa-guide", Title: "Visa guide",
		IsActive: true, CurrentContent: json.RawMessage(`{"type":"doc"}`),
	}}
	h := PublishingVerifyHandler(&ToolDeps{Wiki: wiki})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"wiki_page","space_slug":"canada","page_slug":"visa-guide"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != true || out["live"] != true {
		t.Fatalf("expected live wiki page, got %v", out)
	}

	wiki.detail.IsActive = false
	res, _ = h(context.Background(), json.RawMessage(`{"entity_type":"wiki_page","space_slug":"canada","page_slug":"visa-guide"}`), pgtype.UUID{})
	json.Unmarshal([]byte(res.Content), &out)
	if out["live"] != false {
		t.Fatal("inactive page must not be live")
	}
}

func TestPublishingVerifyWikiRequiresSlugs(t *testing.T) {
	h := PublishingVerifyHandler(&ToolDeps{Wiki: &stubWikiService{}})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"wiki_page"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_arguments" {
		t.Fatalf("expected slug validation, got %v", out["code"])
	}
}

func TestPublishingVerifyUnknownEntityType(t *testing.T) {
	h := PublishingVerifyHandler(&ToolDeps{})

	res, _ := h(context.Background(), json.RawMessage(`{"entity_type":"unknown"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_entity_type" {
		t.Fatalf("expected invalid_entity_type, got %v", out["code"])
	}
}


func TestContentCreateRejectsInvalidVisibility(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := ContentCreateHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"title":"x","body":"y","content_type":"article","visibility":"unlisted"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_visibility" {
		t.Fatalf("expected invalid_visibility, got %v", out["code"])
	}
}

func TestContentUpdateRejectsInvalidVisibility(t *testing.T) {
	deps := &ToolDeps{
		Content: &stubContentService{},
		ContentUpdater: func(ctx context.Context, contentID, editedBy pgtype.UUID, input ContentUpdateInput) (ContentUpdateRow, error) {
			return ContentUpdateRow{}, nil
		},
	}
	h := ContentUpdateHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111","visibility":"unlisted"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["code"] != "invalid_visibility" {
		t.Fatalf("expected invalid_visibility, got %v", out["code"])
	}
}

func TestContentCreateAcceptsValidVisibility(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := ContentCreateHandler(deps)

	// members + private must pass validation — the call may fail later for
	// missing wiring but never with invalid_visibility.
	for _, vis := range []string{"members", "private", "public"} {
		res, _ := h(context.Background(), json.RawMessage(`{"title":"x","body":"y","content_type":"article","visibility":"`+vis+`"}`), pgtype.UUID{})

		var out map[string]any
		json.Unmarshal([]byte(res.Content), &out)
		if out["code"] == "invalid_visibility" {
			t.Fatalf("visibility %q must be accepted", vis)
		}
	}
}

func TestPublishingPreflightCatalogHITLTruth(t *testing.T) {
	// The catalog seeds requires_hitl=true on both content write paths —
	// preflight must report the write's real HITL outcome even for
	// non-high-stakes content.
	lookup := func(name string) (ToolConfig, bool) {
		return ToolConfig{RequiresHITL: true}, true
	}
	deps := &ToolDeps{Content: &stubContentService{}}
	h := PublishingPreflightHandler(deps, lookup)

	res, _ := h(context.Background(), json.RawMessage(`{"title":"ordinary post"}`), pgtype.UUID{})

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["requires_hitl"] != true {
		t.Fatal("catalog requires_hitl=true must dominate the heuristic")
	}
	if out["high_stakes"] != false {
		t.Fatal("ordinary post must not be high-stakes")
	}
}

func TestPublishingVerifyInvisibleToStrangers(t *testing.T) {
	authorID, _ := scanUUID("22222222-2222-2222-2222-222222222222")
	stranger, _ := scanUUID("33333333-3333-3333-3333-333333333333")
	deps := &ToolDeps{Content: &stubContentService{content: gen.GetContentByIDRow{
		Title: "X", Status: "draft", Visibility: "private", Body: "body",
		AuthorID: authorID,
	}}}
	h := PublishingVerifyHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111"}`), stranger)

	var out map[string]any
	json.Unmarshal([]byte(res.Content), &out)
	if out["exists"] != false {
		t.Fatalf("stranger must see exists=false for private drafts, got %v", out)
	}
	problems := out["problems"].([]any)
	if len(problems) != 1 || problems[0] != "content_not_found" {
		t.Fatalf("must report only content_not_found, got %v", problems)
	}
}
