package spaces

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// TestSpaceSlugTakenError verifies the canonical duplicate error wraps
// errpkg.ErrDuplicate — REST maps that sentinel to 409 already_exists and the
// agent lane maps it to the space_slug_taken tool code.
func TestSpaceSlugTakenError(t *testing.T) {
	t.Parallel()

	err := spaceSlugTakenError("canada-pr")
	if !errors.Is(err, errpkg.ErrDuplicate) {
		t.Fatalf("error does not wrap ErrDuplicate: %v", err)
	}
}

// TestMapSpaceInsertUniqueViolation verifies the raced unique-violation path:
// a 23505 surfacing from the insert (the advisory pre-check can never be
// authoritative across concurrent writers) maps to the same clean duplicate
// error, while unrelated failures keep their original shape.
func TestMapSpaceInsertUniqueViolation(t *testing.T) {
	t.Parallel()

	unique := &pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint \"idx_spaces_slug_global\""}
	mapped := mapSpaceInsertUniqueViolation(fmt.Errorf("insert: %w", unique), "canada-pr")
	if !errors.Is(mapped, errpkg.ErrDuplicate) {
		t.Fatalf("23505 not mapped to ErrDuplicate: %v", mapped)
	}

	other := mapSpaceInsertUniqueViolation(fmt.Errorf("insert: %w", &pgconn.PgError{Code: "23502"}), "canada-pr")
	if errors.Is(other, errpkg.ErrDuplicate) {
		t.Fatalf("non-23505 error must not map to duplicate: %v", other)
	}

	plain := mapSpaceInsertUniqueViolation(errors.New("connection reset"), "canada-pr")
	if errors.Is(plain, errpkg.ErrDuplicate) {
		t.Fatalf("plain error must not map to duplicate: %v", plain)
	}
}
