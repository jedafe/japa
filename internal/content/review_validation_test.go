package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestCanonicalizeReviewFieldValuesNormalizesProductID(t *testing.T) {
	t.Parallel()

	const canonical = "123e4567-e89b-42d3-a456-426614174000"
	input := json.RawMessage(fmt.Sprintf(`{"product_id":"  %s  ","rating":5}`, "123E4567-E89B-42D3-A456-426614174000"))
	out := canonicalizeReviewFieldValues(input)

	var fv map[string]any
	if err := json.Unmarshal(out, &fv); err != nil {
		t.Fatalf("canonicalized field_values did not remain valid JSON: %v", err)
	}
	if got := fv["product_id"]; got != canonical {
		t.Fatalf("product_id = %v, want %q", got, canonical)
	}
	if got := fv["rating"]; got != float64(5) {
		t.Fatalf("rating changed to %v", got)
	}
}

func TestCanonicalizeReviewFieldValuesLeavesMalformedRowsUntouched(t *testing.T) {
	t.Parallel()

	input := json.RawMessage(`{"product_id":"not-a-product","rating":5}`)
	if got := canonicalizeReviewFieldValues(input); string(got) != string(input) {
		t.Fatalf("malformed product_id was rewritten: %s", got)
	}
}

func TestIsDuplicateReviewViolationMatchesOnlyReviewConstraint(t *testing.T) {
	t.Parallel()

	reviewErr := &pgconn.PgError{Code: "23505", ConstraintName: "idx_contents_review_author_product_unique"}
	if !isDuplicateReviewViolation(fmt.Errorf("wrapped: %w", reviewErr)) {
		t.Fatal("review unique constraint was not recognized")
	}
	otherErr := &pgconn.PgError{Code: "23505", ConstraintName: "idx_contents_slug_lower"}
	if isDuplicateReviewViolation(otherErr) {
		t.Fatal("unrelated unique constraint was misclassified as duplicate review")
	}
	if isDuplicateReviewViolation(errors.New("plain error")) {
		t.Fatal("non-postgres error was misclassified as duplicate review")
	}
}

func TestDBReviewUniquePerAuthorProduct(t *testing.T) {
	d := cmpSeoTestDB(t)
	ctx := context.Background()
	svc := NewService(d)
	author := cmpSeoTestUser(t, ctx, d)
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())
	productID := "123e4567-e89b-42d3-a456-426614174000"
	fields := json.RawMessage(fmt.Sprintf(`{"product_id":%q,"rating":5,"providers":[]}`, productID))

	first, err := svc.CreateContent(ctx, CreateContentInput{
		AuthorID: author, ContentType: TypeReview, Title: "review uniqueness " + uniq,
		Body: "first body " + uniq, FieldValues: fields, Status: StatusDraft, Visibility: VisibilityPublic,
	})
	if err != nil {
		t.Fatalf("CreateContent first review: %v", err)
	}
	t.Cleanup(func() {
		d.Writer.Exec(context.Background(), `DELETE FROM contents WHERE id = $1`, first.ID)
	})

	_, err = svc.CreateContent(ctx, CreateContentInput{
		AuthorID: author, ContentType: TypeReview, Title: "review uniqueness duplicate " + uniq,
		Body: "second body " + uniq, FieldValues: fields, Status: StatusDraft, Visibility: VisibilityPublic,
	})
	if !errors.Is(err, ErrDuplicateReview) {
		t.Fatalf("duplicate review error = %v, want ErrDuplicateReview", err)
	}

	if _, err := svc.UpdateContent(ctx, first.ID, author, UpdateContentInput{
		Title: "review uniqueness edited " + uniq, Body: "edited body " + uniq,
		FieldValues: fields, Status: StatusDraft, Visibility: VisibilityPublic,
	}, true); err != nil {
		t.Fatalf("editing the existing review in place: %v", err)
	}
}

func TestReviewValidationErrorMapsToBadRequest(t *testing.T) {
	t.Parallel()

	rr := httptest.NewRecorder()
	handleServiceError(rr, invalidReview("invalid_review_product"))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
	if !strings.Contains(rr.Body.String(), "invalid_review_product") {
		t.Fatalf("response does not contain validation code: %s", rr.Body.String())
	}
}
