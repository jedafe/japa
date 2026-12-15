package personas

// service_trim_test.go — regression coverage for operator-input trimming in
// ProvisionPersonas. Untrimmed whitespace previously survived validation and
// persisted into display names/taglines; padded slugs failed the username
// pattern for a reason the operator could not see.

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func trimTestUUID() pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, Valid: true}
}

func TestProvisionPersonasTrimsWhitespaceOnlyNameToRequiredError(t *testing.T) {
	t.Parallel()

	// Nil store/settings are safe here: validation fails before any DB
	// access, and the audit write is nil-store tolerant.
	s := &Service{}

	inputs := []PersonaInput{{
		Name: "   ",
		Slug: "valid-slug",
	}}
	_, err := s.ProvisionPersonas(t.Context(), trimTestUUID(), inputs)
	if err == nil {
		t.Fatal("expected validation error for whitespace-only name")
	}
	if !strings.Contains(err.Error(), "name and slug are required") {
		t.Fatalf("expected required-field error after trim canonicalization, got: %v", err)
	}
}

func TestProvisionPersonasTrimsWhitespaceOnlySlugToRequiredError(t *testing.T) {
	t.Parallel()

	s := &Service{}

	inputs := []PersonaInput{{
		Name: "Valid Name",
		Slug: "\t ",
	}}
	_, err := s.ProvisionPersonas(t.Context(), trimTestUUID(), inputs)
	if err == nil {
		t.Fatal("expected validation error for whitespace-only slug")
	}
	if !strings.Contains(err.Error(), "name and slug are required") {
		t.Fatalf("expected required-field error after trim canonicalization, got: %v", err)
	}
}

func TestProvisionPersonasCanonicalizesPaddedInputsInPlace(t *testing.T) {
	t.Parallel()

	s := &Service{}

	// Input 0 carries padded-but-valid values; input 1 fails validation on an
	// unknown disclosure mode. The batch fails fast — but only after input 0
	// was canonicalized in place, proving the values that flow into the
	// provisioning transaction are the trimmed forms.
	inputs := []PersonaInput{
		{
			Name:     "  Ada Lovelace  ",
			Slug:     " ada-lovelace ",
			Tagline:  "  writes about immigration  ",
			TypeID:   " contributor ",
			GeoSpace: " some-space ",
		},
		{
			Name:           "Bad",
			Slug:           "bad-slug",
			DisclosureMode: "not-a-mode",
		},
	}
	_, err := s.ProvisionPersonas(t.Context(), trimTestUUID(), inputs)
	if err == nil {
		t.Fatal("expected validation error for input 1")
	}

	first := inputs[0]
	if first.Name != "Ada Lovelace" {
		t.Fatalf("name = %q, want trimmed", first.Name)
	}
	if first.Slug != "ada-lovelace" {
		t.Fatalf("slug = %q, want trimmed", first.Slug)
	}
	if first.Tagline != "writes about immigration" {
		t.Fatalf("tagline = %q, want trimmed", first.Tagline)
	}
	if first.TypeID != "contributor" {
		t.Fatalf("type_id = %q, want trimmed", first.TypeID)
	}
	if first.GeoSpace != "some-space" {
		t.Fatalf("geo_space = %q, want trimmed", first.GeoSpace)
	}
}
