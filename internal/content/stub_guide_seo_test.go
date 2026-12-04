package content

// §43: seo_indexable derives from the substance gate for prose types.

import (
	"context"
	"strings"
	"testing"
)

func TestStubGuideSeoIndexable(t *testing.T) {
	t.Parallel()
	s := &Service{} // nil settings → the 500-word default gate
	stubFields := []byte(`{"tool_slug":"visa-routes"}`)
	thin := "Compare visa routes for your destination."
	substantial := strings.Join(make([]string, 501), "word ")

	cases := []struct {
		name                     string
		contentType              string
		fields                   []byte
		status, visibility, body string
		wantNil                  bool
		want                     bool
	}{
		{"thin published stub stays noindex", TypeGuide, stubFields, StatusPublished, VisibilityPublic, thin, false, false},
		{"substantial published stub promotes", TypeGuide, stubFields, StatusPublished, VisibilityPublic, substantial, false, true},
		{"substantial draft stays noindex", TypeGuide, stubFields, StatusDraft, VisibilityPublic, substantial, false, false},
		{"substantial private stays noindex", TypeGuide, stubFields, StatusPublished, "private", substantial, false, false},
		{"plain guide derives same as stub", TypeGuide, []byte(`{"provider":"x"}`), StatusPublished, VisibilityPublic, substantial, false, true},
		{"discussion never derives (nil)", "discussion", stubFields, StatusPublished, VisibilityPublic, substantial, true, false},
		{"comparison never derives here (nil)", TypeComparison, stubFields, StatusPublished, VisibilityPublic, substantial, true, false},
		{"blog derives at its own gate (300)", "blog_post", stubFields, StatusPublished, VisibilityPublic, substantial, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := s.deriveSeoIndexable(context.Background(), tc.contentType, tc.status, tc.visibility, tc.body)
			if tc.wantNil {
				if got != nil {
					t.Errorf("got %v, want nil (editorial flag preserved)", *got)
				}
				return
			}
			if got == nil {
				t.Fatalf("got nil, want %v", tc.want)
			}
			if *got != tc.want {
				t.Errorf("got %v, want %v", *got, tc.want)
			}
		})
	}
}
