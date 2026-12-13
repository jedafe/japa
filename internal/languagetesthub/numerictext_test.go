package languagetesthub

import (
	"math/big"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestNumericTextCanonical(t *testing.T) {
	cases := []struct {
		intv int64
		exp  int32
		want string
	}{
		{850, -2, "8.50"},
		{5, -2, "0.05"},
		{800, -2, "8.00"},
		{0, -2, "0.00"},
		{999, -2, "9.99"},
		{1000, -1, "100.0"},
		{0, 0, "0"},
		{123456, -3, "123.456"},
		{-850, -2, "-8.50"},
		{42, 2, "4200"},
	}
	for _, c := range cases {
		n := pgtype.Numeric{Int: big.NewInt(c.intv), Exp: c.exp, Valid: true}
		got := numericText(n)
		if got == nil || *got != c.want {
			t.Errorf("int=%d exp=%d: got %v want %q", c.intv, c.exp, got, c.want)
		}
	}
	if numericText(pgtype.Numeric{}) != nil {
		t.Error("invalid numeric must map to nil")
	}
}
