package communitylocator

import (
	"testing"
)

func TestMapOrgType(t *testing.T) {
	cases := map[string]string{
		"union":             OrgTypeProfessionalNetwork,
		"professional_body": OrgTypeProfessionalNetwork,
		"alumni":            OrgTypeCulturalAssociation,
		"club":              OrgTypeCulturalAssociation,
		"association":       OrgTypeCulturalAssociation,
		"cooperative":       OrgTypeCulturalAssociation,
		"church":            OrgTypeOther, // OGA9-native type preserved in sync_meta; locator type lossy
		"":                  OrgTypeOther,
		"UNKNOWN":           OrgTypeOther,
	}
	for in, want := range cases {
		if got := mapOrgType(in); got != want {
			t.Errorf("mapOrgType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePositiveInt(t *testing.T) {
	if n, err := parsePositiveInt("3"); err != nil || n != 3 {
		t.Errorf("parsePositiveInt(3) = %d, %v", n, err)
	}
	if _, err := parsePositiveInt("0"); err == nil {
		t.Error("zero must reject")
	}
	if _, err := parsePositiveInt("abc"); err == nil {
		t.Error("non-numeric must reject")
	}
}

func TestParseUUID(t *testing.T) {
	if u := parseUUID(""); u.Valid {
		t.Error("empty string must be invalid")
	}
	if u := parseUUID("not-a-uuid"); u.Valid {
		t.Error("garbage must be invalid")
	}
	if u := parseUUID("550e8400-e29b-41d4-a716-446655440000"); !u.Valid {
		t.Error("valid uuid must parse")
	}
}

func TestEnvSecretResolver(t *testing.T) {
	r := EnvSecretResolver()
	if _, err := r(nil, "vault:something"); err == nil {
		t.Error("non-env refs must fail closed")
	}
	if _, err := r(nil, "env:"); err == nil {
		t.Error("empty env name must fail closed")
	}
	if _, err := r(nil, "env:OGA9_TEST_UNSET_VAR_xyz"); err == nil {
		t.Error("unset env var must fail closed")
	}
	t.Setenv("OGA9_TEST_PAIR_SECRET", "s3cret")
	got, err := r(nil, "env:OGA9_TEST_PAIR_SECRET")
	if err != nil || got != "s3cret" {
		t.Errorf("env-backed resolution failed: %q, %v", got, err)
	}
}
