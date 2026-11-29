// Package guideprop implements editorial scalar propagation from published
// guide content into bound tool entities, with provenance-based protection.
//
// Ref: japaconnect-engineering/conventions/guide-tool-binding.md
// (Editorial propagation post-publication). Normative rules implemented here:
//
//  1. pathway_steps never propagates after provisioning — it is never in a
//     Spec's Keys and this package has no array path at all.
//  2. Scalar schema keys propagate subject to the protection rule.
//  3. Protection is provenance-based: propagation overwrites cfv rows whose
//     source is seed/editorial/NULL and skips admin/community/wiki.
//  4. Write convergence: tool-side scalar writes mirror into schema-keyed
//     cfv rows with source='admin' via MirrorScalar in the same tx.
//
// An absent/empty editorial value is not a correction: empty values never
// propagate and never delete tool-side data. Value-equality short-circuits
// no-op writes so form echoes neither churn rows nor flip provenance.
package guideprop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Kind enumerates the scalar shapes propagation carries.
type Kind int

const (
	// KindText is a plain string scalar (the zero value).
	KindText Kind = iota
	// KindMultiline is a textarea/string-array scalar stored as jsonb.
	KindMultiline
	// KindBool is a boolean scalar stored in value_bool.
	KindBool
)

// KeyMap binds one editorial schema key to its typed entity column.
type KeyMap struct {
	Key    string // custom_fields.key within the tool's editorial group
	Column string // typed entity column (compile-time constant per tool)
	Kind   Kind
}

// Spec is one tool's propagation contract. Table and Column values are
// compile-time constants in the calling tool package — never user input.
type Spec struct {
	GroupSlug  string // custom_field_groups.slug owning the editorial keys
	EntityType string // custom_field_values.entity_type bucket
	Table      string // typed entity table
	Keys       []KeyMap
}

// protectedSources are the provenance values propagation must never
// overwrite — intentional post-publication tool-side truth.
var protectedSources = map[string]bool{
	"admin":     true,
	"community": true,
	"wiki":      true,
}

// Propagate writes editorial scalar values into the bound tool entity inside
// tx, per the protection rule. fieldValues is the guide's raw field_values
// jsonb. Returns the keys actually written. Identity keys, malformed values,
// empty values, unchanged values, and protected keys are all skipped.
func Propagate(ctx context.Context, tx pgx.Tx, spec Spec, entityID pgtype.UUID, fieldValues []byte) ([]string, error) {
	if len(fieldValues) == 0 {
		return nil, nil
	}

	var fv map[string]any
	if err := json.Unmarshal(fieldValues, &fv); err != nil {
		return nil, fmt.Errorf("guideprop: field_values parse: %w", err)
	}

	var written []string
	for _, km := range spec.Keys {
		raw, ok := fv[km.Key]
		if !ok {
			continue
		}

		val, ok := normalizeValue(raw, km.Kind)
		if !ok {
			continue // absent/empty/malformed — never a correction, never a delete
		}

		changed, err := writeScalar(ctx, tx, spec, entityID, km, val, "editorial")
		if err != nil {
			return written, err
		}
		if changed {
			written = append(written, km.Key)
		}
	}

	return written, nil
}

// MirrorScalar implements write convergence (rule 4): a tool-side scalar
// write mirrors into the schema-keyed cfv row with the caller's provenance
// in the same transaction. newValue is the normalized scalar — string for
// text columns, jsonb bytes for array columns. The mirror only flips when
// the typed value actually changed, so form echoes don't steal provenance.
func MirrorScalar(ctx context.Context, tx pgx.Tx, spec Spec, entityID pgtype.UUID, key string, newValue any, source string) error {
	km, ok := keyByName(spec, key)
	if !ok {
		return fmt.Errorf("guideprop: %q is not a propagatable key for %s", key, spec.EntityType)
	}

	var val scalarValue
	switch v := newValue.(type) {
	case string:
		val.text = &v
	case []byte:
		val.jsonb = v
	case bool:
		val.boolean = &v
	case nil:
		// Tool-side clearing is intentional truth too — mirror the clear so
		// propagation can't resurrect the old editorial value.
	default:
		return fmt.Errorf("guideprop: unsupported mirror value type %T for %q", newValue, key)
	}

	fieldID, found, err := fieldIDForKey(ctx, tx, spec.GroupSlug, km.Key)
	if err != nil || !found {
		return err // schema row missing — the mirror is best-effort, typed write already landed
	}

	return upsertMirror(ctx, tx, spec.EntityType, entityID, fieldID, val, source)
}

// scalarValue is the normalized union one scalar write carries — exactly
// one slot is meaningful per Kind.
type scalarValue struct {
	text    *string
	jsonb   []byte
	boolean *bool
}

// writeScalar performs the protection check, the typed column write, and
// the provenance mirror for one key. Reports whether the value changed.
func writeScalar(ctx context.Context, tx pgx.Tx, spec Spec, entityID pgtype.UUID, km KeyMap, val scalarValue, source string) (bool, error) {
	fieldID, found, err := fieldIDForKey(ctx, tx, spec.GroupSlug, km.Key)
	if err != nil {
		return false, fmt.Errorf("guideprop: field id for %q: %w", km.Key, err)
	}

	// Protection check — a missing schema row means the key can't carry
	// provenance, so it can't be protected either; propagation proceeds.
	if found {
		var existing *string
		err := tx.QueryRow(ctx,
			"SELECT source FROM custom_field_values WHERE field_id = $1 AND entity_type = $2 AND entity_id = $3",
			fieldID, spec.EntityType, entityID,
		).Scan(&existing)
		if err != nil && err != pgx.ErrNoRows {
			return false, fmt.Errorf("guideprop: provenance check for %q: %w", km.Key, err)
		}
		if existing != nil && protectedSources[*existing] {
			return false, nil
		}
	}

	// Value-equality short-circuit: compare against the current typed value.
	changed, err := writeTypedColumn(ctx, tx, spec, entityID, km, val)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}

	if found {
		if err := upsertMirror(ctx, tx, spec.EntityType, entityID, fieldID, val, source); err != nil {
			return false, err
		}
	}

	return true, nil
}

// writeTypedColumn writes the typed entity column only when the value
// actually differs — reads the current value in the same tx and reports
// whether a write happened. Empty/absent never reaches here for
// propagation; tool-side clears come through MirrorScalar instead.
func writeTypedColumn(ctx context.Context, tx pgx.Tx, spec Spec, entityID pgtype.UUID, km KeyMap, val scalarValue) (bool, error) {
	// Table/column are compile-time constants from the tool's Spec — the
	// interpolation is not injectable.
	readQ := fmt.Sprintf("SELECT %s FROM %s WHERE id = $1 FOR UPDATE", km.Column, spec.Table)
	writeQ := fmt.Sprintf("UPDATE %s SET %s = $2, updated_at = now() WHERE id = $1", spec.Table, km.Column)

	switch km.Kind {
	case KindMultiline:
		var current []byte
		if err := tx.QueryRow(ctx, readQ, entityID).Scan(&current); err != nil {
			return false, fmt.Errorf("guideprop: read %s.%s: %w", spec.Table, km.Column, err)
		}
		if jsonEqual(current, val.jsonb) {
			return false, nil
		}
		if _, err := tx.Exec(ctx, writeQ, entityID, val.jsonb); err != nil {
			return false, fmt.Errorf("guideprop: write %s.%s: %w", spec.Table, km.Column, err)
		}
		return true, nil

	case KindBool:
		var current *bool
		if err := tx.QueryRow(ctx, readQ, entityID).Scan(&current); err != nil {
			return false, fmt.Errorf("guideprop: read %s.%s: %w", spec.Table, km.Column, err)
		}
		if current != nil && val.boolean != nil && *current == *val.boolean {
			return false, nil
		}
		if _, err := tx.Exec(ctx, writeQ, entityID, val.boolean); err != nil {
			return false, fmt.Errorf("guideprop: write %s.%s: %w", spec.Table, km.Column, err)
		}
		return true, nil

	default:
		var current *string
		if err := tx.QueryRow(ctx, readQ, entityID).Scan(&current); err != nil {
			return false, fmt.Errorf("guideprop: read %s.%s: %w", spec.Table, km.Column, err)
		}
		if val.text == nil && current == nil {
			return false, nil
		}
		if val.text != nil && current != nil && *val.text == *current {
			return false, nil
		}
		if _, err := tx.Exec(ctx, writeQ, entityID, val.text); err != nil {
			return false, fmt.Errorf("guideprop: write %s.%s: %w", spec.Table, km.Column, err)
		}
		return true, nil
	}
}

// upsertMirror writes the schema-keyed cfv provenance mirror. Text scalars
// land in value_text, arrays in value_json, clears null every slot.
func upsertMirror(ctx context.Context, tx pgx.Tx, entityType string, entityID, fieldID pgtype.UUID, val scalarValue, source string) error {
	q := `INSERT INTO custom_field_values (
    field_id, entity_type, entity_id, value_text, value_bool, value_json, source, created_at, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, now(), now())
ON CONFLICT (field_id, entity_type, entity_id) DO UPDATE
SET value_text = EXCLUDED.value_text,
    value_number = NULL,
    value_bool = EXCLUDED.value_bool,
    value_date = NULL,
    value_json = EXCLUDED.value_json,
    source = EXCLUDED.source,
    updated_at = now()`

	if _, err := tx.Exec(ctx, q, fieldID, entityType, entityID, val.text, val.boolean, val.jsonb, source); err != nil {
		return fmt.Errorf("guideprop: cfv mirror: %w", err)
	}
	return nil
}

// fieldIDForKey resolves the custom_fields row for (group slug, key).
func fieldIDForKey(ctx context.Context, tx pgx.Tx, groupSlug, key string) (pgtype.UUID, bool, error) {
	var id pgtype.UUID
	err := tx.QueryRow(ctx,
		`SELECT f.id FROM custom_fields f
         JOIN custom_field_groups g ON g.id = f.group_id
         WHERE g.slug = $1 AND f.key = $2`,
		groupSlug, key,
	).Scan(&id)
	if err == pgx.ErrNoRows {
		return id, false, nil
	}
	if err != nil {
		return id, false, err
	}
	return id, true, nil
}

// normalizeValue coerces a raw editorial value into the scalar shape the
// typed column expects. ok=false means absent/empty/malformed — skip.
func normalizeValue(raw any, kind Kind) (scalarValue, bool) {
	switch kind {
	case KindMultiline:
		arr := stringList(raw)
		if len(arr) == 0 {
			return scalarValue{}, false
		}
		b, err := json.Marshal(arr)
		if err != nil {
			return scalarValue{}, false
		}
		return scalarValue{jsonb: b}, true

	case KindBool:
		b, isBool := raw.(bool)
		if !isBool {
			return scalarValue{}, false
		}
		return scalarValue{boolean: &b}, true

	default:
		s, isStr := raw.(string)
		if !isStr {
			return scalarValue{}, false
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return scalarValue{}, false
		}
		return scalarValue{text: &s}, true
	}
}

// stringList converts one-per-line textarea strings or JSON string arrays
// into a clean string slice (same semantics as the provisioning parsers).
func stringList(raw any) []string {
	var arr []string
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					arr = append(arr, s)
				}
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") {
			var parsed []string
			if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
				for _, s := range parsed {
					if s = strings.TrimSpace(s); s != "" {
						arr = append(arr, s)
					}
				}
				return arr
			}
		}
		for _, line := range strings.Split(v, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				arr = append(arr, s)
			}
		}
	}
	return arr
}

// jsonEqual compares two jsonb byte slices for semantic equality of the
// string-array shape these columns carry. Byte equality after compaction
// is sufficient because both sides are produced by the same marshaler.
func jsonEqual(a, b []byte) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return false
	}
	ba, _ := json.Marshal(va)
	bb, _ := json.Marshal(vb)
	return string(ba) == string(bb)
}

// keyByName finds the KeyMap for a schema key.
func keyByName(spec Spec, key string) (KeyMap, bool) {
	for _, km := range spec.Keys {
		if km.Key == key {
			return km, true
		}
	}
	return KeyMap{}, false
}
