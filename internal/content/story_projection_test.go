package content

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestStoryPublicationProjectionTreatsJourneyTargetAsDestination(t *testing.T) {
	target := "Finland"
	merged, _, resolvedTarget, err := storyPublicationProjection(TypeStory, []byte(`{}`), nil, &target)
	if err != nil {
		t.Fatalf("storyPublicationProjection returned error: %v", err)
	}
	if resolvedTarget == nil || *resolvedTarget != "FI" {
		t.Fatalf("resolved target = %v, want FI", resolvedTarget)
	}
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatalf("merged field values invalid: %v", err)
	}
	if values["destination_country"] != "FI" {
		t.Fatalf("destination_country = %v, want FI", values["destination_country"])
	}
}

func TestMergeStoryJourneyFieldValuesResolvesConflictsToJourneyColumns(t *testing.T) {
	source, target := "NG", "CA"
	merged := mergeStoryJourneyFieldValues([]byte(`{"origin_country":"GB","destination_country":"FI","profession":"Engineer"}`), &source, &target)
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatalf("merged field values invalid: %v", err)
	}
	if values["origin_country"] != "NG" || values["destination_country"] != "CA" {
		t.Fatalf("canonical countries = %v/%v, want NG/CA", values["origin_country"], values["destination_country"])
	}
	if values["profession"] != "Engineer" {
		t.Fatalf("unrelated field lost: %v", values["profession"])
	}
}

func TestStoryPublicationProjectionRequiresResolvableDestination(t *testing.T) {
	invalid := "not-a-country"
	for _, tc := range []struct {
		name        string
		fieldValues []byte
		target      *string
	}{
		{name: "absent", fieldValues: []byte(`{}`)},
		{name: "invalid", fieldValues: []byte(`{}`), target: &invalid},
		{name: "invalid field", fieldValues: []byte(`{"destination_country":"not-a-country"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, err := storyPublicationProjection(TypeStory, tc.fieldValues, nil, tc.target)
			if !errors.Is(err, ErrMissingRequiredFields) {
				t.Fatalf("error = %v, want ErrMissingRequiredFields", err)
			}
		})
	}
}

func TestStoryPublicationProjectionRejectsInvalidRelocationYears(t *testing.T) {
	target := "FI"
	current := time.Now().Year()
	cases := map[string][]byte{
		"fractional":  []byte(`{"relocation_year":2024.5}`),
		"too early":   []byte(`{"relocation_year":1899}`),
		"future":      []byte(`{"relocation_year":` + strconv.Itoa(current+1) + `}`),
		"non numeric": []byte(`{"relocation_year":"next year"}`),
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, _, err := storyPublicationProjection(TypeStory, fields, nil, &target)
			if !errors.Is(err, ErrInvalidStoryMetadata) {
				t.Fatalf("error = %v, want ErrInvalidStoryMetadata", err)
			}
		})
	}
}

func TestStoryPublicationProjectionAcceptsBoundaryRelocationYears(t *testing.T) {
	target := "FI"
	current := time.Now().Year()
	for _, year := range []int{1900, current} {
		fields := []byte(`{"relocation_year":` + strconv.Itoa(year) + `}`)
		if _, _, _, err := storyPublicationProjection(TypeStory, fields, nil, &target); err != nil {
			t.Fatalf("year %d returned error: %v", year, err)
		}
	}
}

func TestEffectiveStoryJourneyForUpdateStructuredFieldCanReplaceStoredColumn(t *testing.T) {
	storedTarget := "FI"
	inputFields := []byte(`{"destination_country":"CA"}`)
	effectiveFields := inputFields

	_, target := effectiveStoryJourneyForUpdate(inputFields, effectiveFields, nil, nil, nil, &storedTarget)
	if target == nil || *target != "CA" {
		t.Fatalf("target = %v, want CA", target)
	}
}

func TestEffectiveStoryJourneyForUpdateExplicitColumnWinsOverStructuredField(t *testing.T) {
	explicitTarget := "FI"
	inputFields := []byte(`{"destination_country":"CA"}`)

	_, target := effectiveStoryJourneyForUpdate(inputFields, inputFields, nil, &explicitTarget, nil, nil)
	if target == nil || *target != "FI" {
		t.Fatalf("target = %v, want FI", target)
	}
}

func TestEffectiveStoryJourneyForUpdateStoredColumnWinsOverStoredField(t *testing.T) {
	storedTarget := "FI"
	storedFields := []byte(`{"destination_country":"CA"}`)

	_, target := effectiveStoryJourneyForUpdate(nil, storedFields, nil, nil, nil, &storedTarget)
	if target == nil || *target != "FI" {
		t.Fatalf("target = %v, want FI", target)
	}
}

func TestEffectiveStoryJourneyForUpdateExplicitEmptyClears(t *testing.T) {
	storedSource := "NG"
	storedFields := []byte(`{"origin_country":"NG","destination_country":"FI"}`)
	empty := ""

	source, _ := effectiveStoryJourneyForUpdate(nil, storedFields, &empty, nil, &storedSource, nil)
	if source == nil || *source != "" {
		t.Fatalf("explicit empty source = %v, want non-nil empty (clear signal)", source)
	}

	merged := mergeStoryJourneyFieldValues(storedFields, source, nil)
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatalf("merged field values invalid: %v", err)
	}
	if _, ok := values["origin_country"]; ok {
		t.Fatalf("origin_country survived explicit clear: %#v", values)
	}
	if values["destination_country"] != "FI" {
		t.Fatalf("destination_country lost during origin clear: %#v", values)
	}
}

func TestMergeStoryJourneyFieldValuesDeletesOnExplicitEmptyTarget(t *testing.T) {
	empty := ""
	merged := mergeStoryJourneyFieldValues([]byte(`{"destination_country":"FI","profession":"Engineer"}`), nil, &empty)
	var values map[string]any
	if err := json.Unmarshal(merged, &values); err != nil {
		t.Fatalf("merged field values invalid: %v", err)
	}
	if _, ok := values["destination_country"]; ok {
		t.Fatalf("destination_country survived explicit clear: %#v", values)
	}
	if values["profession"] != "Engineer" {
		t.Fatalf("unrelated field lost: %#v", values)
	}
}

func TestStoryPublicationProjectionRejectsExplicitlyClearedDestination(t *testing.T) {
	empty := ""
	if _, _, _, err := storyPublicationProjection(TypeStory, []byte(`{}`), nil, &empty); !errors.Is(err, ErrMissingRequiredFields) {
		t.Fatalf("error = %v, want ErrMissingRequiredFields", err)
	}
}
