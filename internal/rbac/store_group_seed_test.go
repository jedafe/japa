package rbac

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

// groupSeedTestDB returns a Store backed by a real Postgres. Skipped unless
// JC_TEST_DATABASE_URL is set.
func groupSeedTestDB(t *testing.T) (*Store, *db.DB) {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set; skipping integration test")
	}

	database, err := db.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}

	t.Cleanup(func() {
		database.Writer.Close()
		database.Reader.Close()
	})

	return NewStore(database), database
}

// assertGroupMatrix verifies the new group's rows exactly reproduce the §06
// bootstrap matrix: every assigned-group field editable, every other
// non-system field view-only, no rows for unassigned system fields, and
// runtime provenance stamped on every row.
func assertGroupMatrix(t *testing.T, ctx context.Context, database *db.DB, groupID pgtype.UUID) {
	t.Helper()

	var editable, viewOnly, systemLeaks, badSource, total int
	err := database.Reader.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE cfp.can_edit),
			count(*) FILTER (WHERE NOT cfp.can_edit),
			count(*) FILTER (WHERE cf.is_system AND NOT EXISTS (
				SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = cf.group_id
			)),
			count(*) FILTER (WHERE cfp.source IS DISTINCT FROM 'runtime:group_create'),
			count(*)
		FROM custom_field_permissions cfp
		JOIN custom_fields cf ON cf.id = cfp.field_id
		WHERE cfp.user_group_id = $1`, groupID).Scan(&editable, &viewOnly, &systemLeaks, &badSource, &total)
	if err != nil {
		t.Fatalf("matrix query: %v", err)
	}

	var wantEditable, wantViewOnly int
	if err := database.Reader.QueryRow(ctx, `
		SELECT
			count(*) FILTER (WHERE EXISTS (
				SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = cf.group_id
			)),
			count(*) FILTER (WHERE cf.is_system = false AND NOT EXISTS (
				SELECT 1 FROM custom_field_group_assignments a WHERE a.group_id = cf.group_id
			))
		FROM custom_fields cf`).Scan(&wantEditable, &wantViewOnly); err != nil {
		t.Fatalf("expectation query: %v", err)
	}

	if editable != wantEditable {
		t.Errorf("editable rows: got %d, want %d (assigned-group fields)", editable, wantEditable)
	}
	if viewOnly != wantViewOnly {
		t.Errorf("view-only rows: got %d, want %d (unassigned non-system fields)", viewOnly, wantViewOnly)
	}
	if systemLeaks != 0 {
		t.Errorf("unassigned system fields must not be seeded, got %d rows", systemLeaks)
	}
	if badSource != 0 {
		t.Errorf("every seeded row must carry runtime:group_create provenance, %d rows differ", badSource)
	}
	if total != wantEditable+wantViewOnly {
		t.Errorf("total rows: got %d, want %d", total, wantEditable+wantViewOnly)
	}

	// can_view must be true on every seeded row.
	var badView int
	if err := database.Reader.QueryRow(ctx,
		`SELECT count(*) FROM custom_field_permissions WHERE user_group_id = $1 AND NOT can_view`,
		groupID).Scan(&badView); err != nil {
		t.Fatalf("view query: %v", err)
	}
	if badView != 0 {
		t.Errorf("can_view must be true on all seeded rows, %d rows differ", badView)
	}
}

// cleanupGroup removes the test group and its backing role. The backing
// role's slug derives from the group NAME ("<name> Role" → slugify), not
// from the group slug — deleting the group does not cascade to the role.
func cleanupGroup(t *testing.T, database *db.DB, name, slug string) {
	t.Helper()
	t.Cleanup(func() {
		cctx := context.WithoutCancel(t.Context())
		database.Writer.Exec(cctx,
			`DELETE FROM user_roles WHERE slug = $1`, slugify(groupBackingRoleName(name)))
		database.Writer.Exec(cctx,
			`DELETE FROM user_groups WHERE slug = $1`, slug)
	})
}

func TestCreateGroup_SeedsFieldPermissionMatrix(t *testing.T) {
	t.Parallel()

	store, database := groupSeedTestDB(t)
	ctx := t.Context()

	slug := "wop-matrix-plain"
	cleanupGroup(t, database, "Matrix Plain", slug)

	id, err := store.CreateGroup(ctx, "Matrix Plain", slug, "test group")
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}

	assertGroupMatrix(t, ctx, database, id)
}

func TestCreateGroupWithRole_SeedsFieldPermissionMatrix(t *testing.T) {
	t.Parallel()

	store, database := groupSeedTestDB(t)
	ctx := t.Context()

	slug := "wop-matrix-role"
	cleanupGroup(t, database, "Matrix Role", slug)

	id, err := store.CreateGroupWithRole(ctx, "Matrix Role", slug, "test group", []string{"wiki.review"})
	if err != nil {
		t.Fatalf("CreateGroupWithRole: %v", err)
	}

	assertGroupMatrix(t, ctx, database, id)

	// The backing role carries the requested permission node.
	var n int
	if err := database.Reader.QueryRow(ctx, `
		SELECT count(*)
		FROM role_permissions rp
		JOIN user_roles r ON r.id = rp.role_id
		JOIN permissions p ON p.id = rp.permission_id
		JOIN group_roles gr ON gr.role_id = r.id
		JOIN user_groups g ON g.id = gr.group_id
		WHERE g.id = $1 AND p.key = 'wiki.review'`, id).Scan(&n); err != nil {
		t.Fatalf("role grant query: %v", err)
	}
	if n != 1 {
		t.Errorf("backing role must carry wiki.review, got %d grants", n)
	}
}

func TestCreateGroupWithRole_InvalidPermissionSeedsNothing(t *testing.T) {
	t.Parallel()

	store, database := groupSeedTestDB(t)
	ctx := t.Context()

	slug := "wop-matrix-rollback"
	cleanupGroup(t, database, "Matrix Rollback", slug)

	if _, err := store.CreateGroupWithRole(ctx, "Matrix Rollback", slug, "test group", []string{"no.such.permission"}); err == nil {
		t.Fatal("invalid permission key must fail group creation")
	}

	var n int
	if err := database.Reader.QueryRow(ctx,
		`SELECT count(*) FROM user_groups WHERE slug = $1`, slug).Scan(&n); err != nil {
		t.Fatalf("group query: %v", err)
	}
	if n != 0 {
		t.Error("failed creation must not leave a group row behind")
	}
}
