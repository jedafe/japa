// Package customfields — shared form-submission validation. This is the
// canonical write validation pipeline for public HTTP submissions and
// non-HTTP producers such as persona orchestration.
// Ref: japaconnect-engineering/sections/06-custom-field-builder-form-builder.md
package customfields

import (
	"context"
	"fmt"
	neturl "net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/db/gen"
)

// ValidateFormSubmission validates the submitted field_values against the
// form's field definitions (BUG-002). It checks:
// 1. Required fields (is_required=true) are present and non-empty.
// 2. Provided field keys/labels correspond to actual fields on the form.
// 3. Values match their field types (URL, email, select options).
// 4. rich_text values are sanitized (BUG-001).
// // The field_values map is keyed by field label (matching the frontend
// contract — see apps/main feedback/+page.svelte). Field keys are also
// accepted for API callers. The map is mutated in-place: rich_text values
// are replaced with their sanitized versions.
// // Returns an error message and false when validation fails, or "" and true
// when it passes. The error return is reserved for infrastructure failures;
// schema/permission loading must fail closed rather than bypass validation.
// When the form has no field definitions (e.g. a legacy
// form with no assigned field group), validation is skipped — all values
// are accepted — to avoid breaking existing flows.
func (s *Service) ValidateFormSubmission(ctx context.Context, form gen.GetFormByIDRow, fieldValues map[string]any) (string, bool, error) {
	fields, err := s.GetFormFields(ctx, form.ID)
	if err != nil {
		// Schema loading failure is infrastructural, not a lenient legacy-form
		// case. Failing open here would let callers bypass every write rule.
		return "", false, fmt.Errorf("loading form fields for validation: %w", err)
	}

	// CF-A1: multi-step forms keep their fields on per-step groups —
	// merge them so submitted step values aren't rejected as unknown.
	// The step rows and the field→step association are kept for ADR-137
	// step-level visibility (step visible_if + jump intervals).
	var stepRows []gen.FormStep

	fieldStep := make(map[pgtype.UUID]string)
	if form.IsMultiStep {
		steps, sErr := s.ListFormSteps(ctx, form.ID)
		if sErr != nil {
			return "", false, fmt.Errorf("loading form steps for validation: %w", sErr)
		}
		stepRows = steps
		for _, st := range steps {
			sfs, sfErr := s.GetStepFields(ctx, st.ID)
			if sfErr != nil {
				return "", false, fmt.Errorf("loading step fields for validation: %w", sfErr)
			}
			for _, sf := range sfs {
				fieldStep[sf.ID] = st.ID.String()
			}
			fields = append(fields, sfs...)
		}
	}

	if len(fields) == 0 {
		return "", true, nil
	}

	// CF-S6: the write path honors the same field visibility the embed
	// renders — anonymous submitters may only write guest-visible fields,
	// authenticated non-super-admins are limited to fields their group can
	// view. Super-admins bypass; nil RBAC (tests) skips the gate.
	if s.rbac != nil {
		var visible []pgtype.UUID

		var vErr error

		user := auth.FromContext(ctx)

		switch {
		case user != nil && user.UserID.Valid && s.rbac.IsSuperAdmin(ctx, user.UserID):
			visible = nil // super-admin — all fields writable
		case user != nil && user.UserID.Valid:
			visible, vErr = s.ListVisibleFieldIDsForUser(ctx, user.UserID)
		default:
			visible, vErr = s.ListVisibleFieldIDsForGroupSlug(ctx, "guest")
		}

		if vErr != nil {
			return "", false, fmt.Errorf("validating field permissions: %w", vErr)
		}

		if visible != nil {
			allowed := make(map[pgtype.UUID]bool, len(visible))
			for _, vid := range visible {
				allowed[vid] = true
			}

			kept := fields[:0]

			for _, f := range fields {
				if allowed[f.ID] {
					kept = append(kept, f)
				}
			}

			fields = kept
		}
	}

	// Build the definition list used by the shared pure validation core.
	defs := make([]fieldDef, 0, len(fields))
	for _, f := range fields {
		defs = append(defs, fieldDef{Label: f.Label, Key: f.Key, FieldType: f.FieldType, Options: f.Options, IsRequired: f.IsRequired, Config: f.Config, StepKey: fieldStep[f.ID]})
	}

	stepDefs := make([]stepDef, 0, len(stepRows))
	for _, st := range stepRows {
		stepDefs = append(stepDefs, stepDef{ID: st.ID.String(), Config: st.Config})
	}

	msg, ok := validateFormValues(defs, stepDefs, fieldValues, s.richTextSanitizer)
	return msg, ok, nil
}

// validateFormValues is the pure canonical form-value validation core shared
// by the HTTP endpoint and non-HTTP producers. RBAC visibility filtering and
// schema loading happen before this point; this function owns the ADR-137
// visible-path projection, required/unknown/type checks, choice canonicalization,
// and rich_text sanitization. fieldValues is mutated to the canonical snapshot.
func validateFormValues(defs []fieldDef, stepDefs []stepDef, fieldValues map[string]any, sanitizer RichTextSanitizer) (string, bool) {
	byLabel := make(map[string]fieldDef, len(defs))
	byKey := make(map[string]fieldDef, len(defs))
	for _, fd := range defs {
		byLabel[fd.Label] = fd
		byKey[fd.Key] = fd
	}

	// Answer-driven visibility (ADR-137): drop submitted values for fields
	// hidden by their own visible_if or by a hidden containing step (step
	// visible_if / jump interval), and exclude them from the required check.
	// The fieldValues map is mutated in place (same convention as the select
	// normalization + rich_text sanitization below) so callers store the
	// canonical visible-path snapshot.
	canon := canonicalAnswers(defs, fieldValues)
	hidden := hiddenFieldKeys(defs, stepDefs, canon)

	for rawKey := range fieldValues {
		f, ok := byLabel[rawKey]
		if !ok {
			f, ok = byKey[rawKey]
		}

		if ok && hidden[f.Key] {
			delete(fieldValues, rawKey)
		}
	}

	// 1. Check required fields are present and non-empty. Structural
	// 'group' fields store no value — requiring one would be unsatisfiable.
	for _, f := range defs {
		if !f.IsRequired || f.FieldType == FieldTypeGroup || hidden[f.Key] {
			continue
		}

		val, exists := lookupFieldValue(fieldValues, f.Label, f.Key)
		if !exists || isEmptyValue(val) {
			return fmt.Sprintf("Field %q is required", f.Label), false
		}
	}

	// 2. Check each provided value corresponds to a known field, and validate
	// the value against the field type. Canonical select matching is
	// value-only here too: a submitted label is normalized to its option
	// value in-place so storage converges on values (CF3).
	for rawKey, rawVal := range fieldValues {
		f, ok := byLabel[rawKey]
		if !ok {
			f, ok = byKey[rawKey]
		}

		if !ok {
			return fmt.Sprintf("Unknown field %q — this field is not defined on the form", rawKey), false
		}

		if f.FieldType == FieldTypeSelect {
			if s, isStr := rawVal.(string); isStr && s != "" {
				rawVal = NormalizeChoiceValue(f.Options, s)
				fieldValues[rawKey] = rawVal
			}
		}

		if f.FieldType == FieldTypeMultiselect {
			switch v := rawVal.(type) {
			case string:
				if v != "" {
					rawVal = NormalizeChoiceValue(f.Options, v)
					fieldValues[rawKey] = rawVal
				}
			case []any:
				norm := make([]any, len(v))

				for i, item := range v {
					if s, isStr := item.(string); isStr {
						norm[i] = NormalizeChoiceValue(f.Options, s)
					} else {
						norm[i] = item
					}
				}

				fieldValues[rawKey] = norm
				rawVal = norm
			case []string:
				norm := make([]string, len(v))
				for i, item := range v {
					norm[i] = NormalizeChoiceValue(f.Options, item)
				}

				fieldValues[rawKey] = norm
				rawVal = norm
			}
		}

		// BUG-001: sanitize rich_text HTML before storage. Mutate the map
		// in-place so the sanitized value is what gets persisted.
		if f.FieldType == FieldTypeRichText {
			if strVal, isStr := rawVal.(string); isStr && strVal != "" && sanitizer != nil {
				fieldValues[rawKey] = sanitizer(strVal)
			}
		}

		if msg, ok := validateSubmissionFieldValue(f, rawVal); !ok {
			return msg, false
		}
	}

	return "", true
}

// validateSubmissionFieldValue validates a single field value against its field type
// (BUG-005). Returns an error message and false when validation fails.
// rich_text sanitization (BUG-001) is handled by the caller before this
// function is invoked.
func validateSubmissionFieldValue(f fieldDef, raw any) (string, bool) {
	strVal, _ := raw.(string)

	switch f.FieldType {
	case FieldTypeURL:
		if strVal == "" {
			return "", true
		}

		u, err := neturl.Parse(strVal)
		if err != nil || u.Scheme == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Sprintf("Field %q must be a valid http or https URL", f.Label), false
		}

	case FieldTypeEmail:
		if strVal == "" {
			return "", true
		}

		if !strings.Contains(strVal, "@") || !strings.Contains(strVal, ".") {
			return fmt.Sprintf("Field %q must be a valid email address", f.Label), false
		}

	case FieldTypePhone:
		if strVal == "" {
			return "", true
		}
		// Basic phone validation: digits, spaces, +, -, ( ).
		cleaned := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+", "").Replace(strVal)
		if len(cleaned) < 7 || len(cleaned) > 15 {
			return fmt.Sprintf("Field %q must be a valid phone number (7-15 digits)", f.Label), false
		}

		for _, r := range cleaned {
			if r < '0' || r > '9' {
				return fmt.Sprintf("Field %q must be a valid phone number", f.Label), false
			}
		}

	case FieldTypeSelect:
		if strVal == "" {
			return "", true
		}

		if !valueInOptions(f.Options, NormalizeChoiceValue(f.Options, strVal)) {
			return fmt.Sprintf("Field %q value is not one of the allowed options", f.Label), false
		}

	case FieldTypeMultiselect:
		if strVal == "" {
			return "", true
		}
		// Multiselect can be a string (single) or an array.
		switch v := raw.(type) {
		case string:
			if !valueInOptions(f.Options, NormalizeChoiceValue(f.Options, v)) {
				return fmt.Sprintf("Field %q value is not one of the allowed options", f.Label), false
			}
		case []any:
			for _, item := range v {
				s, _ := item.(string)
				if !valueInOptions(f.Options, NormalizeChoiceValue(f.Options, s)) {
					return fmt.Sprintf("Field %q value %q is not one of the allowed options", f.Label, s), false
				}
			}
		case []string:
			for _, item := range v {
				if !valueInOptions(f.Options, NormalizeChoiceValue(f.Options, item)) {
					return fmt.Sprintf("Field %q value %q is not one of the allowed options", f.Label, item), false
				}
			}
		}
	}

	return "", true
}
