// Package repeater implements the stable step-identity contract for
// community-patched JSONB repeater arrays
// (japaconnect-engineering/conventions/guide-tool-binding.md — "Stable
// step identity"). Shared by the tools whose pathway_steps repeaters are
// patched by community contributions (attestation, ECA).
package repeater

import (
	"encoding/json"

	"github.com/google/uuid"
)

// EnsureIDs returns the array with a stable step_id assigned to every
// object element that lacks one. Ids are never rewritten — an element
// that already carries any unique step_id keeps it. The one exception is
// a within-array duplicate: a repeated id cannot locate a step
// unambiguously (a community update would silently patch the first
// match), so the later occurrence is re-minted — the earliest occurrence
// keeps the id, preserving every patch target that existed before the
// duplication was written. Non-object elements pass through unchanged;
// they cannot carry identity and patch application already rejects them.
// The second return reports whether any element changed, so callers can
// skip no-op writes.
//
// Input that is not a JSON array is returned unchanged with changed=false —
// the caller's own validation decides whether the shape is acceptable.
func EnsureIDs(raw []byte) ([]byte, bool) {
	if len(raw) == 0 {
		return raw, false
	}

	var arr []any
	if err := json.Unmarshal(raw, &arr); err != nil {
		return raw, false
	}
	if arr == nil {
		// Valid JSON but not an array (object, scalar, null).
		return raw, false
	}

	changed := false
	seen := make(map[string]bool, len(arr))
	for i, elem := range arr {
		obj, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		if id, exists := obj["step_id"]; exists {
			if s, isStr := id.(string); isStr && s != "" && !seen[s] {
				seen[s] = true
				continue
			}
		}
		obj["step_id"] = uuid.NewString()
		seen[obj["step_id"].(string)] = true
		arr[i] = obj
		changed = true
	}

	if !changed {
		return raw, false
	}

	out, err := json.Marshal(arr)
	if err != nil {
		return raw, false
	}

	return out, true
}

// IndexOfID resolves a step_id to its current array position, or -1 when
// no object element carries it. Resolution happens at patch-apply time
// against the effective steps, so an admin reorder between submission and
// approval cannot redirect the patch to the wrong step.
func IndexOfID(raw []byte, stepID string) int {
	if len(raw) == 0 || stepID == "" {
		return -1
	}

	var arr []any
	if err := json.Unmarshal(raw, &arr); err != nil {
		return -1
	}

	for i, elem := range arr {
		obj, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := obj["step_id"].(string); id == stepID {
			return i
		}
	}

	return -1
}
