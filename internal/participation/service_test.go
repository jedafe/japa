package participation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/personas"
)

func TestActionTypeToContentTypeUsesValidCarrierTypes(t *testing.T) {
	valid := map[string]bool{
		"blog_post": true, "comparison": true, "discussion": true,
		"forum_thread": true, "guide": true, "list": true, "news": true,
		"roadmap": true, "story": true, "video": true,
	}

	for _, action := range []string{"comment", "forum_answer", "forum_question", "follow", "react", "bookmark"} {
		got := actionTypeToContentType(action)
		if !valid[got] {
			t.Fatalf("action %q mapped to invalid contents.content_type %q", action, got)
		}
	}

	if got := actionTypeToContentType("comment"); got == "comment" {
		t.Fatal("comment is a reaction entity type, not a contents carrier type")
	}
	if got := actionTypeToContentType("forum_answer"); got == "forum_post" {
		t.Fatal("forum_post is not a valid contents.content_type")
	}
}

func TestTipTapDocumentWrapsGeneratedPlainText(t *testing.T) {
	doc := tipTapDocument("First paragraph\n\nSecond paragraph")
	var decoded struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(doc, &decoded); err != nil {
		t.Fatalf("invalid TipTap JSON: %v", err)
	}
	if decoded.Type != "doc" || len(decoded.Content) != 2 {
		t.Fatalf("unexpected document shape: %+v", decoded)
	}
	if decoded.Content[0].Content[0].Text != "First paragraph" || decoded.Content[1].Content[0].Text != "Second paragraph" {
		t.Fatalf("paragraph text lost: %+v", decoded)
	}
}

func TestActionCompatibleWithCandidate(t *testing.T) {
	var spaceID pgtype.UUID
	spaceID.Valid = true

	threaded := eligibleContent{HasForumThread: true, SpaceID: spaceID}
	plain := eligibleContent{SpaceID: spaceID}
	spacelessThread := eligibleContent{HasForumThread: true}

	if !actionCompatibleWithCandidate("forum_answer", threaded) {
		t.Fatal("forum_answer should accept content backed by a forum thread")
	}
	if actionCompatibleWithCandidate("forum_answer", plain) {
		t.Fatal("forum_answer must not target content without a forum thread")
	}
	if !actionCompatibleWithCandidate("forum_question", threaded) {
		t.Fatal("forum_question should accept content in a space")
	}
	if actionCompatibleWithCandidate("forum_question", spacelessThread) {
		t.Fatal("forum_question must not target spaceless content")
	}
	if !actionCompatibleWithCandidate("comment", plain) {
		t.Fatal("comment should accept ordinary published content")
	}
}

func TestPersonaActionTitleUsesFirstGeneratedQuestionLine(t *testing.T) {
	long := strings.Repeat("x", 120) + "?\nmore detail"
	got := personaActionTitle("forum_question", "ignored", long)
	if len(got) > 90 {
		t.Fatalf("forum question title was not bounded: len=%d", len(got))
	}
}

func TestFormSchemaSupportAndOptionParsing(t *testing.T) {
	fields := []formFieldSpec{{Key: "kind", Label: "Kind", FieldType: "select", Required: true}}
	if !formSchemaSupported(fields) {
		t.Fatal("schema-backed select field should be supported")
	}
	fields[0].FieldType = "reference"
	if formSchemaSupported(fields) {
		t.Fatal("required reference fields are not schema-generatable and must be skipped")
	}

	opts := parseFormOptions([]byte(`[{"value":"visa","label":"Visa"}]`))
	if len(opts) != 1 || opts[0].Value != "visa" {
		t.Fatalf("object options not parsed: %+v", opts)
	}
	opts = parseFormOptions([]byte(`["visa"]`))
	if len(opts) != 1 || opts[0].Value != "visa" {
		t.Fatalf("string options not parsed: %+v", opts)
	}
}

type stubPersonaTextGenerator struct{ text string }

func (g stubPersonaTextGenerator) GeneratePersonaText(_ context.Context, _ PersonaTextInput) (string, error) {
	return g.text, nil
}

func TestResolveActivityPolicyMergesMissingKeysAndNestedBudgets(t *testing.T) {
	policy := resolveActivityPolicy(json.RawMessage(`{"actions_per_day":3,"action_budget":{"comment":1}}`))
	if policy.ActionsPerDay != 3 {
		t.Fatalf("actions_per_day = %d, want 3", policy.ActionsPerDay)
	}
	if policy.ActionBudget["comment"] != 1 {
		t.Fatalf("comment budget = %d, want 1", policy.ActionBudget["comment"])
	}
	if policy.ActionBudget["form_submit"] != 2 {
		t.Fatalf("missing form_submit budget did not inherit default: %#v", policy.ActionBudget)
	}
	if len(policy.EligibleFormSlugs) == 0 {
		t.Fatal("missing eligible_form_slugs did not inherit defaults")
	}

	policy = resolveActivityPolicy(json.RawMessage(`{"actions_per_day":0,"avoid_own_content":false,"eligible_form_slugs":[]}`))
	if policy.ActionsPerDay != 0 {
		t.Fatal("explicit zero actions_per_day must remain authoritative")
	}
	if policy.AvoidOwnContent {
		t.Fatal("explicit false avoid_own_content must remain authoritative")
	}
	if len(policy.EligibleFormSlugs) != 0 {
		t.Fatal("explicit empty eligible_form_slugs must disable form targets")
	}
}

func TestGenerateAndValidateFormValues(t *testing.T) {
	svc := &Service{generator: stubPersonaTextGenerator{text: "I can help with onboarding logistics."}}
	persona := personasDetailForFormTest()
	form := eligibleForm{Fields: []formFieldSpec{
		{Key: "why_join", Label: "Why do you want to join?", FieldType: "textarea", Required: true},
		{Key: "attendance", Label: "Will you attend?", FieldType: "select", Required: true, Options: []formOption{{Value: "attending", Label: "Attending"}}},
		{Key: "guests", Label: "Guests", FieldType: "number"},
	}}

	values, preview, err := svc.generateFormValues(context.Background(), persona, form)
	if err != nil {
		t.Fatalf("generateFormValues: %v", err)
	}
	if preview == "" || values["why_join"] == "" || values["attendance"] != "attending" || values["guests"] != 1 {
		t.Fatalf("unexpected generated values: %#v", values)
	}
	if visible := visibleFormValues(form.Fields, values); len(visible) != len(values) {
		t.Fatalf("generated visible projection dropped values unexpectedly: %#v", visible)
	}
}

func TestGenerateFormValuesMultiselectUsesJSONShape(t *testing.T) {
	svc := &Service{generator: stubPersonaTextGenerator{text: "x"}}
	form := eligibleForm{Fields: []formFieldSpec{
		{Key: "needs", Label: "Needs", FieldType: "multiselect", Required: true, Options: []formOption{{Value: "housing", Label: "Housing"}}},
	}}
	values, _, err := svc.generateFormValues(context.Background(), personasDetailForFormTest(), form)
	if err != nil {
		t.Fatalf("generateFormValues: %v", err)
	}
	if _, ok := values["needs"].([]any); !ok {
		t.Fatalf("generated multiselect uses %T, want []any so formlogic contains evaluates", values["needs"])
	}
}

func personasDetailForFormTest() personas.PersonaDetail {
	return personas.PersonaDetail{ID: "12345678-1234-1234-1234-123456789abc", BackingUsername: "test-persona", ProfileName: "Test Persona"}
}

func TestCarrierIsPublishedContent(t *testing.T) {
	for _, action := range []string{"blog_post", "discussion", "guide", "forum_thread", "forum_question"} {
		if !carrierIsPublishedContent(action) {
			t.Fatalf("%s carrier must be preserved as publishable content", action)
		}
	}
	for _, action := range []string{"comment", "forum_answer", "follow", "react", "bookmark", "form_submit"} {
		if carrierIsPublishedContent(action) {
			t.Fatalf("%s carrier is only a review envelope", action)
		}
	}
}

func TestVisibleFormValuesDropsHiddenRequiredFields(t *testing.T) {
	fields := []formFieldSpec{
		{Key: "attending", FieldType: "select", Options: []formOption{{Value: "yes"}, {Value: "no"}}},
		{Key: "details", FieldType: "textarea", Required: true, Config: []byte(`{"visible_if":{"all":[{"field":"attending","op":"eq","value":"yes"}]}}`)},
	}
	visible := visibleFormValues(fields, map[string]any{"attending": "no", "details": "hidden stale answer"})
	if len(visible) != 1 || visible["attending"] != "no" {
		t.Fatalf("hidden field was not dropped: %#v", visible)
	}
}

func TestIsHighStakesContentSlugNormalization(t *testing.T) {
	// The gate keys are slug forms; space-separated or display-case phrasing
	// must canonicalize to the same key rather than slip past the gate.
	cases := []struct {
		tags []string
		want bool
	}{
		{[]string{"immigration-advice"}, true},
		{[]string{"Immigration Advice"}, true},
		{[]string{"immigration advice"}, true},
		{[]string{"IMMIGRATION-ADVICE"}, true},
		{[]string{"  Financial Advice  "}, true},
		{[]string{"travel"}, false},
		{[]string{"visa"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := IsHighStakesContent("", c.tags); got != c.want {
			t.Errorf("IsHighStakesContent(%v) = %v, want %v", c.tags, got, c.want)
		}
	}
}
