package coupons

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestPaginate(t *testing.T) {
	tests := []struct {
		name     string
		page     int32
		pageSize int32
		wantLim  int32
		wantOff  int32
	}{
		{"defaults", 0, 0, DefaultPageSize, 0},
		{"page 1", 1, 10, 10, 0},
		{"page 2", 2, 10, 10, 10},
		{"page 3 size 20", 3, 20, 20, 40},
		{"max page size", 1, MaxPageSize + 50, DefaultPageSize, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotLim, gotOff := paginate(tt.page, tt.pageSize)
			if gotLim != tt.wantLim || gotOff != tt.wantOff {
				t.Errorf("paginate(%d, %d) = (%d, %d), want (%d, %d)",
					tt.page, tt.pageSize, gotLim, gotOff, tt.wantLim, tt.wantOff)
			}
		})
	}
}

func TestDerefStr(t *testing.T) {
	if derefStr(nil) != "" {
		t.Error("derefStr(nil) should return empty string")
	}

	s := "hello"
	if derefStr(&s) != "hello" {
		t.Errorf("derefStr(&%q) = %q, want %q", s, derefStr(&s), s)
	}
}

func TestToNullableUUID(t *testing.T) {
	u := toNullableUUID(nil)
	if u.Valid {
		t.Error("toNullableUUID(nil) should return invalid UUID")
	}

	id := pgtype.UUID{Bytes: [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, Valid: true}
	u2 := toNullableUUID(&id)

	if !u2.Valid || u2 != id {
		t.Error("toNullableUUID should copy UUID value")
	}
}

func TestToNullableNumeric(t *testing.T) {
	n := toNullableNumeric(nil)
	if n.Valid {
		t.Error("toNullableNumeric(nil) should return invalid numeric")
	}
}

func TestToTimestamptz(t *testing.T) {
	ts := toTimestamptz(nil)
	if ts.Valid {
		t.Error("toTimestamptz(nil) should return invalid timestamp")
	}

	now := time.Now()
	tp := pgtype.Timestamptz{Time: now, Valid: true}

	ts2 := toTimestamptz(&tp)
	if !ts2.Valid || !ts2.Time.Equal(now) {
		t.Error("toTimestamptz should copy timestamp value")
	}
}

func TestPtrNumeric(t *testing.T) {
	n := pgtype.Numeric{Valid: false}
	if ptrNumeric(n) != nil {
		t.Error("ptrNumeric with invalid numeric should return nil")
	}
}

func TestPtrUUID(t *testing.T) {
	u := pgtype.UUID{Valid: false}
	if ptrUUID(u) != nil {
		t.Error("ptrUUID with invalid UUID should return nil")
	}
}

func TestPtrTimestamptz(t *testing.T) {
	ts := pgtype.Timestamptz{Valid: false}
	if ptrTimestamptz(ts) != nil {
		t.Error("ptrTimestamptz with invalid timestamp should return nil")
	}
}

func TestErrors(t *testing.T) {
	if ErrCouponNotFound.Error() != "coupon not found" {
		t.Error("wrong error message for ErrCouponNotFound")
	}

	if ErrProviderNotFound.Error() != "affiliate provider not found" {
		t.Error("wrong error message for ErrProviderNotFound")
	}

	if ErrProviderHasCoupons.Error() != "cannot delete provider with existing coupons" {
		t.Error("wrong error message for ErrProviderHasCoupons")
	}
}

func TestConstants(t *testing.T) {
	if CouponStatusActive != "active" {
		t.Error("wrong CouponStatusActive value")
	}

	if CouponStatusExpired != "expired" {
		t.Error("wrong CouponStatusExpired value")
	}

	if CouponStatusSuspended != "suspended" {
		t.Error("wrong CouponStatusSuspended value")
	}

	if CouponTypeExternal != "external" {
		t.Error("wrong CouponTypeExternal value")
	}

	if CouponTypeInternal != "internal" {
		t.Error("wrong CouponTypeInternal value")
	}
}

func TestValidateCouponDetails(t *testing.T) {
	oversize := json.RawMessage(`{"s":"` + string(make([]byte, 40*1024)) + `"}`)

	cases := []struct {
		name    string
		raw     json.RawMessage
		wantErr bool
	}{
		{"nil ok", nil, false},
		{"empty ok", json.RawMessage(""), false},
		{"object ok", json.RawMessage(`{"summary":"hi","faq":[{"q":"a","a":"b"}]}`), false},
		{"array rejected", json.RawMessage(`[1,2]`), true},
		{"scalar rejected", json.RawMessage(`"x"`), true},
		{"invalid json", json.RawMessage(`{bad`), true},
		{"oversize rejected", oversize, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCouponDetails(tc.raw)
			if tc.wantErr && err == nil {
				t.Error("expected error")
			}

			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestPendingConstant(t *testing.T) {
	if CouponStatusPending != "pending" {
		t.Error("wrong CouponStatusPending value")
	}
}

func TestValidateOutboundURL(t *testing.T) {
	str := func(s string) *string { return &s }

	cases := []struct {
		name    string
		u       *string
		wantErr bool
	}{
		{"nil ok", nil, false},
		{"empty ok", str(""), false},
		{"blank ok", str("   "), false},
		{"https ok", str("https://example.com/deal?x=1"), false},
		{"http ok", str("http://example.com"), false},
		{"javascript rejected", str("javascript:alert(1)"), true},
		{"data rejected", str("data:text/html,<script>x</script>"), true},
		{"file rejected", str("file:///etc/passwd"), true},
		{"hostless https rejected", str("https:///path"), true},
		{"schemeless rejected", str("example.com"), true},
		{"protocol-relative rejected", str("//example.com"), true},
		{"relative rejected", str("/local/path"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOutboundURL("test_url", tc.u)
			if tc.wantErr && err == nil {
				t.Error("expected error")
			}

			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if tc.wantErr && err != nil && !errors.Is(err, ErrInvalidURL) {
				t.Errorf("expected ErrInvalidURL, got %v", err)
			}
		})
	}
}

func TestValidateCouponWriteURLs(t *testing.T) {
	bad := "javascript:alert(1)"

	input := CreateCouponInput{Title: "x", Status: string(CouponStatusActive), ReferralURL: &bad}
	if err := validateCouponWrite(input); !errors.Is(err, ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL, got %v", err)
	}

	input.ReferralURL = nil
	input.TermsURL = &bad

	if err := validateCouponWrite(input); !errors.Is(err, ErrInvalidURL) {
		t.Errorf("expected ErrInvalidURL, got %v", err)
	}
}

func TestNormalizeCouponInputExpiresAtPrecedence(t *testing.T) {
	canonical := pgtype.Timestamptz{Time: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), Valid: true}
	legacy := pgtype.Timestamptz{Time: time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC), Valid: true}

	input := CreateCouponInput{ValidUntil: &legacy}
	normalizeCouponInput(&input)
	if input.ExpiresAt == nil || !input.ExpiresAt.Time.Equal(legacy.Time) {
		t.Fatal("legacy valid_until should fold into expires_at")
	}

	input = CreateCouponInput{ExpiresAt: &canonical, ValidUntil: &legacy}
	normalizeCouponInput(&input)
	if input.ExpiresAt == nil || !input.ExpiresAt.Time.Equal(canonical.Time) {
		t.Fatal("explicit expires_at must win when both spellings are present")
	}
}
