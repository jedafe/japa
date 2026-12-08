package ai

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

func TestPublishingPreflightNoMatchesRecommendsCreate(t *testing.T) {
	deps := &ToolDeps{Content: &stubContentService{}}
	h := PublishingPreflightHandler(deps)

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
	h := PublishingPreflightHandler(deps)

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
	h := PublishingPreflightHandler(deps)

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
	h := PublishingPreflightHandler(deps)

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
	deps := &ToolDeps{Content: &stubContentService{content: gen.GetContentByIDRow{
		Title: "X", ContentType: "article", Status: "draft", Visibility: "public", Body: "body",
	}}}
	h := PublishingVerifyHandler(deps)

	res, _ := h(context.Background(), json.RawMessage(`{"content_id":"11111111-1111-1111-1111-111111111111"}`), pgtype.UUID{})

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
