package content

// Ref: internal/comments/tool_guides.go — tool stub guides derive
// seo_indexable from the §43 guide substance gate instead of relying on a
// manual editorial flip.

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
		{"plain guide untouched (nil)", TypeGuide, []byte(`{"provider":"x"}`), StatusPublished, VisibilityPublic, substantial, true, false},
		{"no field values untouched (nil)", TypeGuide, nil, StatusPublished, VisibilityPublic, substantial, true, false},
		{"non-guide untouched (nil)", "blog_post", stubFields, StatusPublished, VisibilityPublic, substantial, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := s.stubGuideSeoIndexable(context.Background(), tc.contentType, tc.fields, tc.status, tc.visibility, tc.body)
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
