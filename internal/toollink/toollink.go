// Package toollink defines the guide↔tool reverse-binding contract
// (japaconnect-engineering/conventions/guide-tool-binding.md). It is a
// leaf package — it imports nothing internal — so both the content
// package (which emits the payload) and tool packages (which implement
// binders) can reference it without import cycles, mirroring the
// GuidePublishHook inversion.
//
// The forward direction (editorial publish → tool provisioning) is
// content.GuidePublishHook; this package is the reverse direction:
// content read → which tool entities does this guide bind to, and what
// are their effective values.
package toollink

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

// Link is one entry of the tool_links array emitted next to guide
// content detail responses. Field semantics are normative — see
// conventions/guide-tool-binding.md:
//
//   - EntityID is empty when no published entity resolves (the link
//     then represents the pre-filtered tool landing).
//   - ToolPath is always present — deep link or filtered landing.
//   - FieldValues is the entity's effective (CFV-overlaid) projection
//     overlay keyed to the editorial schema; omitted for tools without
//     a value-projection dimension or when no entity resolved.
//   - IdentityKeys are editorial keys that stay editorially
//     authoritative — consumers re-pin them after overlaying.
type Link struct {
	Tool         string         `json:"tool"`
	EntityType   string         `json:"entity_type"`
	EntityID     string         `json:"entity_id,omitempty"`
	ToolPath     string         `json:"tool_path"`
	FieldValues  map[string]any `json:"field_values,omitempty"`
	IdentityKeys []string       `json:"identity_keys,omitempty"`
}

// Binder resolves the tool-surface bindings for one editorial guide.
// Implemented once per tool package; wired as a fan-out in server.go.
// Implementations must:
//
//   - return nil, nil for guide categories they do not own;
//   - return nil, nil when the tool's feature flag is off;
//   - never expose non-published entities;
//   - degrade to a landing Link (no error) when resolution data is
//     incomplete — a broken editorial field must not break the guide read.
type Binder interface {
	GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]Link, error)
}

// Fanout aggregates the per-tool binders behind a single Binder so the
// content service stays unaware of individual tools. Categories are
// exclusive per guide, so at most one member binder produces entries —
// but the fan-out concatenates defensively rather than assuming.
type Fanout struct {
	Binders []Binder
}

func (f Fanout) GuideToolLinks(ctx context.Context, contentID pgtype.UUID, guideCategory string, fieldValues []byte) ([]Link, error) {
	var out []Link
	for _, b := range f.Binders {
		if b == nil {
			continue
		}
		links, err := b.GuideToolLinks(ctx, contentID, guideCategory, fieldValues)
		if err != nil {
			return nil, err
		}
		out = append(out, links...)
	}
	return out, nil
}
