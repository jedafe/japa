package participation

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
