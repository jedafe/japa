package story

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestValidRelocationYear(t *testing.T) {
	current := int16(time.Now().Year())
	for _, year := range []int16{1900, 2000, current} {
		if !validRelocationYear(year) {
			t.Fatalf("validRelocationYear(%d) = false, want true", year)
		}
	}
	for _, year := range []int16{1899, -1, current + 1} {
		if validRelocationYear(year) {
			t.Fatalf("validRelocationYear(%d) = true, want false", year)
		}
	}
}

func TestSubmitFieldValuesMirrorsStoryMetadata(t *testing.T) {
	source, target := "NG", "FI"
	input := SubmitStoryInput{
		RelocationYear:     2024,
		VisaCategory:       "Work Visa",
		Profession:         "Software Engineer",
		BiggestChallenge:   "Housing",
		MostUsefulResource: "Community — https://example.com/community",
		BestAdvice:         "Start early",
	}

	var got map[string]any
	if err := json.Unmarshal(submitFieldValues(input, &source, &target), &got); err != nil {
		t.Fatalf("submitFieldValues produced invalid JSON: %v", err)
	}
	if got["origin_country"] != "NG" || got["destination_country"] != "FI" {
		t.Fatalf("country fields = %v/%v, want NG/FI", got["origin_country"], got["destination_country"])
	}
	if got["relocation_year"] != float64(2024) {
		t.Fatalf("relocation_year = %v, want 2024", got["relocation_year"])
	}
	resources, ok := got["most_useful_resource"].([]any)
	if !ok || len(resources) != 1 {
		t.Fatalf("most_useful_resource = %#v, want one repeater item", got["most_useful_resource"])
	}
	item, ok := resources[0].(map[string]any)
	if !ok || item["name"] != "Community" || item["link"] != "https://example.com/community" {
		t.Fatalf("resource item = %#v, want split name/link", resources[0])
	}
}

func TestEditFieldValuesMergesAndClears(t *testing.T) {
	empty := ""
	year := int16(2022)
	dest := "destination-space-id"
	input := EditStoryInput{
		OriginSpaceID:      &empty,
		DestinationSpaceID: &dest,
		RelocationYear:     &year,
		VisaCategory:       &empty,
	}
	existing := []byte(`{"origin_country":"NG","destination_country":"FI","visa_category":"Work Visa","profession":"Engineer"}`)

	var got map[string]any
	if err := json.Unmarshal(editFieldValues(existing, input, "", "CA", true), &got); err != nil {
		t.Fatalf("editFieldValues produced invalid JSON: %v", err)
	}
	if _, ok := got["origin_country"]; ok {
		t.Fatalf("origin_country was not cleared: %#v", got)
	}
	if got["destination_country"] != "CA" {
		t.Fatalf("destination_country = %v, want CA", got["destination_country"])
	}
	if _, ok := got["visa_category"]; ok {
		t.Fatalf("visa_category was not cleared: %#v", got)
	}
	if got["profession"] != "Engineer" {
		t.Fatalf("profession = %v, want preserved Engineer", got["profession"])
	}
}

func TestStoryResourceItemsPlainURLAndText(t *testing.T) {
	items := storyResourceItems("https://example.com; Plain text")
	if len(items) != 2 || items[0]["link"] != "https://example.com" || items[1]["name"] != "Plain text" {
		t.Fatalf("storyResourceItems split = %#v", items)
	}
	if strings.TrimSpace(items[0]["name"]) != "" {
		t.Fatalf("URL item unexpectedly has name %#v", items[0])
	}
}
