package federation

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestEnableFederationFailsClosedWithoutAPIBase(t *testing.T) {
	svc := &Service{cfg: Config{}}
	var userID pgtype.UUID
	if err := userID.Scan("00000000-0000-0000-0000-000000000001"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnableFederation(context.Background(), userID); !errors.Is(err, ErrMisconfigured) {
		t.Fatalf("EnableFederation without APIBase: got %v, want ErrMisconfigured", err)
	}
}
