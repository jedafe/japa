package toollink

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/tools"
)

// StubBinder emits the landing-only tool_links entry for tool stub guides
// — the auto-minted guides backing /tools/{slug} discussions (see
// internal/comments/tool_guides.go). Where the per-tool binders resolve a
// category's editorial guides to live entities, a stub guide's only
// binding is the tool page itself: no entity projection, no pre-fill —
// just the CTA into the tool, shaped as the convention's filtered-landing
// form (entity_id and field_values omitted).
//
// Detection is the field_values.tool_slug key stamped at mint; the binder
// returns nil for every other guide, so ordering inside the Fanout is
// irrelevant.
type StubBinder struct {
	// Enabled reports whether a feature flag is globally on — the same
	// gate the tool page itself applies. nil means always-on.
	Enabled func(ctx context.Context, flagKey string) bool
}

// GuideToolLinks implements Binder. The tool stem follows the binding
// convention: the feature-flag stem ("arrival_checklist" for
// "arrival_checklist.enabled") — the frontend CTA resolves its i18n copy
// from the same stem and falls back generically when no keys exist.
func (b *StubBinder) GuideToolLinks(ctx context.Context, _ pgtype.UUID, guideCategory string, fieldValues []byte) ([]Link, error) {
	// A categorized guide belongs to its category binder — editors
	// fleshing a stub into a real attestation/eca/… guide must not end
	// up with duplicate CTAs (entity deep link + bare landing).
	if guideCategory != "" {
		return nil, nil
	}
	if len(fieldValues) == 0 {
		return nil, nil
	}
	var fv map[string]any
	if err := json.Unmarshal(fieldValues, &fv); err != nil {
		return nil, nil
	}
	slug, _ := fv["tool_slug"].(string)
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, nil
	}
	page, ok := tools.Lookup(slug)
	if !ok {
		return nil, nil
	}
	if page.Flag != "" && b.Enabled != nil && !b.Enabled(ctx, page.Flag) {
		return nil, nil
	}

	stem := strings.TrimSuffix(page.Flag, ".enabled")
	if stem == "" {
		stem = page.Slug
	}
	return []Link{{
		Tool:       stem,
		EntityType: "tool",
		ToolPath:   "/tools/" + page.Slug,
	}}, nil
}
