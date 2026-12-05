package content

import (
	"context"
	"testing"
)

// stubSettings implements settingsReader with a fixed key→string map.
type stubSettings struct {
	strings map[string]string
}

func (s stubSettings) GetIntOr(_ context.Context, _ string, fallback int) int { return fallback }
func (s stubSettings) GetFloatOr(_ context.Context, _ string, fallback float64) float64 {
	return fallback
}
func (s stubSettings) GetBoolOr(_ context.Context, _ string, fallback bool) bool { return fallback }
func (s stubSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := s.strings[key]; ok {
		return v
	}
	return fallback
}

func TestResolveGuideBoostCategories(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name         string
		setting      string
		hasSetting   bool
		wikiCategory string
		want         []string
	}{
		{
			name:         "defaults apply without setting",
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation"},
		},
		{
			name:         "exact slug always first for unmapped category",
			wikiCategory: "visa",
			want:         []string{"visa"},
		},
		{
			name:         "empty input yields empty non-nil slice",
			wikiCategory: "",
			want:         []string{},
		},
		{
			name:         "valid override replaces the default entry per-key",
			setting:      `{"housing": ["custom_one", "custom_two"]}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "custom_one", "custom_two"},
		},
		{
			name:         "override for one key leaves other defaults intact",
			setting:      `{"housing": ["custom_one"]}`,
			hasSetting:   true,
			wikiCategory: "jobs",
			want:         []string{"jobs", "work_career"},
		},
		{
			name:         "bare string coerces to a one-element array",
			setting:      `{"housing": "accommodation_custom"}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation_custom"},
		},
		{
			name:         "invalid entry is skipped while valid siblings apply",
			setting:      `{"housing": 42, "jobs": ["custom_jobs"]}`,
			hasSetting:   true,
			wikiCategory: "jobs",
			want:         []string{"jobs", "custom_jobs"},
		},
		{
			name:         "invalid entry falls back to the key default",
			setting:      `{"housing": 42, "jobs": ["custom_jobs"]}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation"},
		},
		{
			name:         "array with non-string member is rejected as a whole",
			setting:      `{"housing": ["fine", 42]}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation"},
		},
		{
			name:         "empty array suppresses the default aliases",
			setting:      `{"housing": []}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing"},
		},
		{
			name:         "wholly invalid JSON falls back to defaults",
			setting:      `{not json`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation"},
		},
		{
			name:         "duplicate of the exact slug is deduped",
			setting:      `{"housing": ["housing", "accommodation"]}`,
			hasSetting:   true,
			wikiCategory: "housing",
			want:         []string{"housing", "accommodation"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{}
			if tc.hasSetting {
				svc.settings = stubSettings{strings: map[string]string{
					"wiki.guide_category_map": tc.setting,
				}}
			}
			got := svc.resolveGuideBoostCategories(ctx, tc.wikiCategory)
			if got == nil {
				t.Fatal("returned nil slice — pgx would encode SQL NULL and poison the category_match scan")
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}
