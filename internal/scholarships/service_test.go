// Package scholarships implements the Scholarship Finder surface
// (Section 73, ADR-073).
//
// Ref: japaconnect-engineering/sections/73-scholarship-finder.md
//
//	japaconnect-engineering/adr/ADR-073-scholarship-finder.md
package scholarships

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
)

func mustStr(s string) string { return s }

func TestParseDeadlineValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want bool
	}{
		{"2025-03-01", true},
		{"2025-03-01T10:00:00Z", true},
		{"2025-03-01 10:00:00", false},
		{"", false},
		{"not-a-date", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()

			_, ok := parseDeadlineValue(tt.in)
			if ok != tt.want {
				t.Errorf("parseDeadlineValue(%q) ok = %v, want %v", tt.in, ok, tt.want)
			}
		})
	}
}

func TestWithinReminderWindow(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC)
	row := func(deadline string, remindDays int32) gen.FindScholarshipsNeedingRemindersRow {
		return gen.FindScholarshipsNeedingRemindersRow{
			DeadlineValue:    deadline,
			RemindBeforeDays: remindDays,
		}
	}

	tests := []struct {
		name string
		row  gen.FindScholarshipsNeedingRemindersRow
		want bool
	}{
		{"within window", row(mustStr("2025-03-15"), 14), true},
		{"deadline today", row(mustStr("2025-03-10"), 14), true},
		{"deadline at window edge", row(mustStr("2025-03-24"), 14), true},
		{"beyond window", row(mustStr("2025-04-10"), 14), false},
		{"already past", row(mustStr("2025-03-01"), 14), false},
		{"empty deadline", row(mustStr(""), 14), false},
		{"unparseable deadline", row(mustStr("someday"), 14), false},
		{"zero remind window", row(mustStr("2025-03-11"), 0), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := withinReminderWindow(tt.row, now); got != tt.want {
				t.Errorf("withinReminderWindow(%v) = %v, want %v", tt.row, got, tt.want)
			}
		})
	}
}

func TestProjectScholarshipFieldsNumberBool(t *testing.T) {
	t.Parallel()
	// Regression: award_amount_usd (number) and is_renewable (boolean) must be
	// projected from the stringified field_values map (ADR-073 finder output).
	r := &ScholarshipResult{
		FieldValues: map[string]string{
			"provider_institution": "MIT",
			"award_amount_usd":     "25000",
			"is_renewable":         "true",
			"application_deadline": "2025-03-01",
			"level_of_study":       "Masters",
		},
	}
	projectScholarshipFields(r)

	if r.Institution != "MIT" {
		t.Errorf("Institution = %q, want MIT", r.Institution)
	}

	if r.LevelOfStudy != "Masters" {
		t.Errorf("LevelOfStudy = %q, want Masters", r.LevelOfStudy)
	}

	if r.AwardAmountUSD == nil || *r.AwardAmountUSD != 25000 {
		t.Errorf("AwardAmountUSD = %v, want 25000", r.AwardAmountUSD)
	}

	if r.IsRenewable == nil || !*r.IsRenewable {
		t.Errorf("IsRenewable = %v, want true", r.IsRenewable)
	}

	if r.ApplicationDeadline != "2025-03-01" {
		t.Errorf("ApplicationDeadline = %q, want 2025-03-01", r.ApplicationDeadline)
	}
}

func TestErrGuideNotFound(t *testing.T) {
	t.Parallel()

	if ErrGuideNotFound == nil {
		t.Fatal("ErrGuideNotFound should be non-nil")
	}

	_ = pgtype.UUID{}
}

func TestBuildFindScholarshipsParams_RelevanceSortUsesEngineOrder(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 9, 3, 12, 0, 0, 0, time.UTC)

	ids := []pgtype.UUID{{Bytes: [16]byte{1}, Valid: true}, {Bytes: [16]byte{2}, Valid: true}}
	params, err := buildFindScholarshipsParams(ScholarshipFilters{Sort: "relevance", MatchIDs: ids}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if params.Sort != "relevance" {
		t.Fatalf("expected relevance sort token for engine-ordered relevance, got %q", params.Sort)
	}
}

func TestBuildFindScholarshipsParams_QueryDefaultsToRelevance(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 9, 3, 12, 0, 0, 0, time.UTC)

	ids := []pgtype.UUID{{Bytes: [16]byte{1}, Valid: true}}
	params, err := buildFindScholarshipsParams(ScholarshipFilters{Q: "grant", MatchIDs: ids}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if params.Sort != "relevance" {
		t.Fatalf("expected implicit relevance ordering when engine ids are present, got %q", params.Sort)
	}
}

func TestBuildFindScholarshipsParams_RelevanceFallsBackWithoutEngine(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 9, 3, 12, 0, 0, 0, time.UTC)

	// Explicit relevance without an engine round-trip (MatchIDs nil — the
	// ILIKE fallback path) carries no ranking signal and degrades to newest.
	params, err := buildFindScholarshipsParams(ScholarshipFilters{Sort: "relevance", Q: "grant"}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if params.Sort != "created_desc" {
		t.Fatalf("expected created_desc fallback ordering, got %q", params.Sort)
	}
}

func TestBuildFindScholarshipsParams_ExpiredDefault(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 9, 3, 12, 0, 0, 0, time.UTC)

	params, err := buildFindScholarshipsParams(ScholarshipFilters{}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !params.ExpiryFloor.Valid {
		t.Fatal("expected the expiry floor arm to be armed for the default filter set")
	}

	if got := params.ExpiryFloor.Time.Format("2006-01-02"); got != "2025-09-03" {
		t.Fatalf("expected cutoff date '2025-09-03', got %q", got)
	}
}

func TestBuildFindScholarshipsParams_IncludeExpiredDisarmsFloor(t *testing.T) {
	t.Parallel()

	params, err := buildFindScholarshipsParams(ScholarshipFilters{IncludeExpired: true}, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if params.ExpiryFloor.Valid {
		t.Fatal("expected no expiry floor when expired scholarships are included")
	}
}

func TestBuildFindScholarshipsParams_InvalidDeadlineFromErrors(t *testing.T) {
	t.Parallel()

	if _, err := buildFindScholarshipsParams(ScholarshipFilters{DeadlineFrom: "not-a-date"}, time.Now()); err == nil {
		t.Fatal("expected invalid deadline_from to error, matching the retired SQL-cast failure")
	}
}

func TestBuildFindScholarshipsParams_DeadlineFromFilter(t *testing.T) {
	t.Parallel()

	now := time.Date(2025, 9, 3, 12, 0, 0, 0, time.UTC)

	params, err := buildFindScholarshipsParams(ScholarshipFilters{DeadlineFrom: "2025-10-01"}, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !params.DeadlineFrom.Valid {
		t.Fatal("expected deadline_from arm to be armed")
	}

	if got := params.DeadlineFrom.Time.Format("2006-01-02"); got != "2025-10-01" {
		t.Fatalf("expected deadline_from '2025-10-01', got %q", got)
	}

	if params.ExpiryFloor.Valid {
		t.Fatal("expected no default expiry floor when deadline_from is explicit")
	}
}
