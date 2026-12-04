package ai

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// PostgreSQL integration coverage for the §103 AI privacy inventory. The
// handler unit tests use in-memory stubs; these tests exercise the real
// ownership joins, keyset cursor pagination, literal-wildcard search, and
// field-level can_view redaction against PostgreSQL. Run with:
//
//	JC_TEST_DATABASE_URL=postgresql://japa:japa@localhost:5433/japa?sslmode=disable go test ./internal/ai -run Integration -v
func privacyTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}
	d, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}
	t.Cleanup(func() { d.Writer.Close(); d.Reader.Close() })
	return d
}

type privacyFixture struct {
	userID    pgtype.UUID
	profileID pgtype.UUID
	fieldID   pgtype.UUID
	suffix    string
}

func newPrivacyFixture(t *testing.T, ctx context.Context, d *db.DB) privacyFixture {
	t.Helper()
	f := privacyFixture{suffix: fmt.Sprintf("%d", time.Now().UnixNano())}

	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO users (username, email) VALUES ($1, $2) RETURNING id`,
		"privtest_"+f.suffix, "privtest_"+f.suffix+"@test.dev").Scan(&f.userID); err != nil {
		t.Fatalf("inserting user: %v", err)
	}

	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO user_profiles (user_id, display_name) VALUES ($1, $2) RETURNING id`,
		f.userID, "privtest "+f.suffix).Scan(&f.profileID); err != nil {
		t.Fatalf("inserting profile: %v", err)
	}

	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_fields (group_id, label, key, field_type, is_required, is_system, show_in_frontend, filterable, sortable, searchable, position, config)
		 VALUES ('00000000-0000-0000-0000-000000000040', $1, $2, 'text', false, false, true, false, false, false, 999, '{}')
		 RETURNING id`,
		"privtest field "+f.suffix, "privtest_"+f.suffix).Scan(&f.fieldID); err != nil {
		t.Fatalf("inserting custom field: %v", err)
	}

	t.Cleanup(func() {
		cleanCtx := context.Background()
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM custom_field_values WHERE field_id = $1`, f.fieldID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM custom_field_permissions WHERE field_id = $1`, f.fieldID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM custom_fields WHERE id = $1`, f.fieldID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM user_group_memberships WHERE user_id = $1`, f.userID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM contents WHERE author_id = $1`, f.userID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM user_profiles WHERE user_id = $1`, f.userID)
		_, _ = d.Writer.Exec(cleanCtx, `DELETE FROM users WHERE id = $1`, f.userID)
	})

	return f
}

func insertPrivacyCFV(t *testing.T, ctx context.Context, d *db.DB, f privacyFixture, entityType string, entityID pgtype.UUID, value string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO custom_field_values (field_id, entity_type, entity_id, value_text) VALUES ($1, $2, $3, $4) RETURNING id`,
		f.fieldID, entityType, entityID, value).Scan(&id); err != nil {
		t.Fatalf("inserting cfv: %v", err)
	}
	return id
}

func insertPrivacyContent(t *testing.T, ctx context.Context, d *db.DB, f privacyFixture, title string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := d.Writer.QueryRow(ctx,
		`INSERT INTO contents (author_id, content_type, title, slug, body, body_html, field_values, status, visibility, seo_indexable)
		 VALUES ($1, 'blog_post', $2, $3, 'body', '<p>body</p>', '{}', 'published', 'public', true) RETURNING id`,
		f.userID, title, "privtest-"+f.suffix+"-"+fmt.Sprintf("%d", time.Now().UnixNano())).Scan(&id); err != nil {
		t.Fatalf("inserting content: %v", err)
	}
	return id
}

func TestIntegration_PrivacyInventory_ProfileOwnershipJoin(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	// Regression guard: user_profile CFVs attach to user_profiles.id, NOT
	// users.id. The inventory must resolve ownership through the profile row.
	insertPrivacyCFV(t, ctx, d, f, "user_profile", f.profileID, "profile-secret")

	q := gen.New(d.Writer)
	// CanViewAll isolates the ownership join from redaction semantics —
	// grant-based redaction is covered in the CanViewRedaction test.
	rows, err := q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50, CanViewAll: true,
	})
	if err != nil {
		t.Fatalf("listing inventory: %v", err)
	}
	found := false
	for _, row := range rows {
		if row.ParentEntityID == f.profileID {
			found = true
			if row.ValuePreview != "profile-secret" {
				t.Errorf("value_preview = %q, want profile-secret", row.ValuePreview)
			}
		}
	}
	if !found {
		t.Error("profile-attached CFV missing from inventory — user_profiles.id ownership join broken")
	}
}

func TestIntegration_PrivacyInventory_DirectUserAndContentOwnership(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	insertPrivacyCFV(t, ctx, d, f, "user", f.userID, "direct-user-value")
	contentID := insertPrivacyContent(t, ctx, d, f, "privtest content "+f.suffix)
	insertPrivacyCFV(t, ctx, d, f, "content", contentID, "content-value")

	q := gen.New(d.Writer)
	rows, err := q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("listing inventory: %v", err)
	}
	var foundUser, foundContent bool
	for _, row := range rows {
		if row.ParentEntityType == "user" && row.ParentEntityID == f.userID {
			foundUser = true
		}
		if row.ParentEntityType == "content" && row.ParentEntityID == contentID {
			foundContent = true
		}
	}
	if !foundUser {
		t.Error("direct user-attached CFV missing")
	}
	if !foundContent {
		t.Error("content-attached CFV missing")
	}
}

func TestIntegration_PrivacyInventory_SoftDeletedContentExcluded(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	contentID := insertPrivacyContent(t, ctx, d, f, "privtest doomed "+f.suffix)
	cfvID := insertPrivacyCFV(t, ctx, d, f, "content", contentID, "doomed-value")

	if _, err := d.Writer.Exec(ctx, `UPDATE contents SET deleted_at = now() WHERE id = $1`, contentID); err != nil {
		t.Fatalf("soft deleting: %v", err)
	}

	q := gen.New(d.Writer)

	// Inventory must not list rows attached to deleted content.
	rows, err := q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("listing inventory: %v", err)
	}
	for _, row := range rows {
		if row.ID == cfvID {
			t.Error("CFV attached to soft-deleted content still listed in inventory")
		}
	}

	// Ownership resolution must not resolve an owner through deleted content —
	// otherwise a user could toggle a row they cannot see in the inventory.
	entity, err := q.GetCustomFieldValueEntity(ctx, cfvID)
	if err != nil {
		t.Fatalf("resolving entity: %v", err)
	}
	if entity.OwnerUserID.Valid {
		t.Errorf("owner resolved through soft-deleted content: %v", entity.OwnerUserID)
	}
}

func TestIntegration_PrivacyInventory_KeysetCursorPagination(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	// Stagger created_at so keyset ordering is deterministic.
	ids := make([]pgtype.UUID, 0, 3)
	for i, title := range []string{"page-a", "page-b", "page-c"} {
		id := insertPrivacyContent(t, ctx, d, f, title+" "+f.suffix)
		if _, err := d.Writer.Exec(ctx,
			`UPDATE contents SET created_at = now() - ($1 || ' minutes')::interval WHERE id = $2`,
			fmt.Sprintf("%d", i), id); err != nil {
			t.Fatalf("backdating: %v", err)
		}
		ids = append(ids, id)
	}

	q := gen.New(d.Writer)
	page1, err := q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 1,
	})
	if err != nil || len(page1) != 1 {
		t.Fatalf("page1 rows=%d err=%v", len(page1), err)
	}
	if page1[0].ID != ids[0] {
		t.Fatalf("page1 = %v, want newest row %v", page1[0].ID, ids[0])
	}

	// Keyset: rows strictly before the last (created_at, id) pair.
	page2, err := q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 1,
		CursorCreatedAt: page1[0].CreatedAt, CursorID: page1[0].ID,
	})
	if err != nil || len(page2) != 1 {
		t.Fatalf("page2 rows=%d err=%v", len(page2), err)
	}
	if page2[0].ID == page1[0].ID {
		t.Error("cursor page repeated the first row — keyset predicate broken")
	}
	if page2[0].ID != ids[1] {
		t.Errorf("page2 = %v, want %v", page2[0].ID, ids[1])
	}

	page3, err := q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 1,
		CursorCreatedAt: page2[0].CreatedAt, CursorID: page2[0].ID,
	})
	if err != nil || len(page3) != 1 {
		t.Fatalf("page3 rows=%d err=%v", len(page3), err)
	}
	if page3[0].ID != ids[2] {
		t.Errorf("page3 = %v, want %v", page3[0].ID, ids[2])
	}

	page4, err := q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 1,
		CursorCreatedAt: page3[0].CreatedAt, CursorID: page3[0].ID,
	})
	if err != nil {
		t.Fatalf("page4 err=%v", err)
	}
	if len(page4) != 0 {
		t.Errorf("page4 rows=%d, want 0 after exhaustion", len(page4))
	}
}

func TestIntegration_PrivacyInventory_LiteralWildcardSearch(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	// Titles engineered so naive ILIKE wildcard semantics would false-positive.
	insertPrivacyContent(t, ctx, d, f, "100% coverage "+f.suffix)
	insertPrivacyContent(t, ctx, d, f, "100x coverage "+f.suffix)

	q := gen.New(d.Writer)

	// "100%" must match only the literal-percent title, not "100x".
	percent := "100%"
	rows, err := q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 50, Q: &percent,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(rows) != 1 {
		t.Errorf("q=100%% matched %d rows, want exactly 1 (percent must be literal)", len(rows))
	}

	// "100" without wildcard chars matches both — substring semantics intact.
	plain := "100"
	rows, err = q.ListAIPrivacyContentForUser(ctx, gen.ListAIPrivacyContentForUserParams{
		UserID: f.userID, PageLimit: 50, Q: &plain,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("q=100 matched %d rows, want 2", len(rows))
	}
}

func TestIntegration_PrivacyInventory_CanViewRedaction(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	insertPrivacyCFV(t, ctx, d, f, "user_profile", f.profileID, "hidden-value")

	q := gen.New(d.Writer)

	// Baseline: no permission rows for this field — the strict grant model
	// means can_view is false and the preview must be redacted.
	rows, err := q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	var baseline *gen.ListAIPrivacyCustomFieldValuesForUserRow
	for i := range rows {
		if rows[i].FieldKey == "privtest_"+f.suffix {
			baseline = &rows[i]
		}
	}
	if baseline == nil {
		t.Fatal("fixture CFV missing")
	}
	if baseline.ValuePreview != "" {
		t.Errorf("value_preview = %q, want redacted empty without can_view grant", baseline.ValuePreview)
	}
	if baseline.CanView != nil && *baseline.CanView {
		t.Error("can_view true without any grant")
	}

	// Grant can_view through a group membership — preview becomes visible.
	var groupID pgtype.UUID
	if err := d.Writer.QueryRow(ctx, `INSERT INTO user_groups (slug, name) VALUES ($1, $2) RETURNING id`,
		"privtest-grp-"+f.suffix, "privtest group "+f.suffix).Scan(&groupID); err != nil {
		t.Fatalf("inserting group: %v", err)
	}
	t.Cleanup(func() {
		_, _ = d.Writer.Exec(context.Background(), `DELETE FROM user_groups WHERE id = $1`, groupID)
	})
	if _, err := d.Writer.Exec(ctx, `INSERT INTO user_group_memberships (user_id, group_id) VALUES ($1, $2)`, f.userID, groupID); err != nil {
		t.Fatalf("membership: %v", err)
	}
	if _, err := d.Writer.Exec(ctx, `INSERT INTO custom_field_permissions (field_id, user_group_id, can_view, can_edit) VALUES ($1, $2, true, false)`, f.fieldID, groupID); err != nil {
		t.Fatalf("permission: %v", err)
	}

	rows, err = q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	for i := range rows {
		if rows[i].FieldKey == "privtest_"+f.suffix {
			if rows[i].ValuePreview != "hidden-value" {
				t.Errorf("value_preview = %q, want visible after grant", rows[i].ValuePreview)
			}
			if rows[i].CanView == nil || !*rows[i].CanView {
				t.Error("can_view false despite grant")
			}
		}
	}

	// Super-admin bypass: can_view_all=true exposes previews regardless.
	rows, err = q.ListAIPrivacyCustomFieldValuesForUser(ctx, gen.ListAIPrivacyCustomFieldValuesForUserParams{
		UserID: f.userID, PageLimit: 50, CanViewAll: true,
	})
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	for i := range rows {
		if rows[i].FieldKey == "privtest_"+f.suffix && rows[i].ValuePreview != "hidden-value" {
			t.Errorf("can_view_all preview = %q, want unredacted", rows[i].ValuePreview)
		}
	}
}

func TestIntegration_AdminPrivacyInventory_CrossUser(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	contentID := insertPrivacyContent(t, ctx, d, f, "privtest admin-visible "+f.suffix)
	insertPrivacyCFV(t, ctx, d, f, "user_profile", f.profileID, "admin-visible-value")

	q := gen.New(d.Writer)

	// Admin inventory is platform-wide: rows appear without ownership scoping
	// and carry owner identity.
	needle := "admin-visible"
	contentRows, err := q.AdminListAIPrivacyContent(ctx, gen.AdminListAIPrivacyContentParams{
		Q: &needle, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("admin content list: %v", err)
	}
	found := false
	for _, row := range contentRows {
		if row.ID == contentID {
			found = true
			if row.OwnerUserID != f.userID {
				t.Errorf("owner_user_id = %v, want %v", row.OwnerUserID, f.userID)
			}
			if row.OwnerUsername == "" {
				t.Error("owner_username empty")
			}
		}
	}
	if !found {
		t.Error("admin content inventory missing fixture row")
	}

	cfvNeedle := "privtest_" + f.suffix
	cfvRows, err := q.AdminListAIPrivacyCustomFieldValues(ctx, gen.AdminListAIPrivacyCustomFieldValuesParams{
		Q: &cfvNeedle, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("admin cfv list: %v", err)
	}
	found = false
	for _, row := range cfvRows {
		if row.ValuePreview == "admin-visible-value" {
			found = true
			if row.OwnerUserID != f.userID {
				t.Errorf("cfv owner_user_id = %v, want %v", row.OwnerUserID, f.userID)
			}
		}
	}
	if !found {
		t.Error("admin cfv inventory missing fixture row (or owner resolution broken)")
	}

	// Users inventory surfaces the profile-level flag state.
	userRows, err := q.AdminListAIPrivacyUsers(ctx, gen.AdminListAIPrivacyUsersParams{
		Q: &needle, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("admin user list: %v", err)
	}
	_ = userRows // username doesn't contain the needle; just exercise the query

	uname := "privtest_" + f.suffix
	userRows, err = q.AdminListAIPrivacyUsers(ctx, gen.AdminListAIPrivacyUsersParams{
		Q: &uname, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("admin user list: %v", err)
	}
	if len(userRows) != 1 || userRows[0].ID != f.userID {
		t.Errorf("user inventory rows = %+v, want fixture user", userRows)
	}
}

// Regression: the admin CFV count query must mirror the list query's search
// predicates exactly. An earlier version omitted parent_title, so totals
// under-counted rows matched only by parent title — drifting the admin UI's
// pagination math. This searches by the parent content title (a string that
// matches no label/key/username) and asserts list rows == count total.
func TestIntegration_AdminCFVCountMatchesListByParentTitle(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	// Parent title unique to this fixture so it cannot match other rows.
	parentTitle := "privtest-parent-" + f.suffix
	contentID := insertPrivacyContent(t, ctx, d, f, parentTitle)
	insertPrivacyCFV(t, ctx, d, f, "content", contentID, "count-drift-probe")

	q := gen.New(d.Writer)

	rows, err := q.AdminListAIPrivacyCustomFieldValues(ctx, gen.AdminListAIPrivacyCustomFieldValuesParams{
		Q: &parentTitle, PageLimit: 50,
	})
	if err != nil {
		t.Fatalf("admin cfv list: %v", err)
	}
	total, err := q.AdminCountAIPrivacyCustomFieldValues(ctx, gen.AdminCountAIPrivacyCustomFieldValuesParams{
		Q: &parentTitle,
	})
	if err != nil {
		t.Fatalf("admin cfv count: %v", err)
	}
	if int64(len(rows)) != total {
		t.Errorf("count/list divergence for parent-title search: list=%d count=%d", len(rows), total)
	}
	if len(rows) == 0 {
		t.Error("parent-title search returned no rows — predicate missing entirely")
	}
}

// Regression: CFVs attached to soft-deleted content resolve a NULL owner in
// both list and count — searching by the author's username must not match
// them through divergent owner resolution.
func TestIntegration_AdminCFVCountConsistencySoftDeletedParent(t *testing.T) {
	d := privacyTestDB(t)
	ctx := context.Background()
	f := newPrivacyFixture(t, ctx, d)

	contentID := insertPrivacyContent(t, ctx, d, f, "privtest-doomed-"+f.suffix)
	insertPrivacyCFV(t, ctx, d, f, "content", contentID, "orphaned-value")
	if _, err := d.Writer.Exec(ctx, `UPDATE contents SET deleted_at = now() WHERE id = $1`, contentID); err != nil {
		t.Fatalf("soft-deleting content: %v", err)
	}

	q := gen.New(d.Writer)
	username := "privtest_" + f.suffix

	rows, err := q.AdminListAIPrivacyCustomFieldValues(ctx, gen.AdminListAIPrivacyCustomFieldValuesParams{
		Q: &username, PageLimit: 100,
	})
	if err != nil {
		t.Fatalf("admin cfv list: %v", err)
	}
	total, err := q.AdminCountAIPrivacyCustomFieldValues(ctx, gen.AdminCountAIPrivacyCustomFieldValuesParams{
		Q: &username,
	})
	if err != nil {
		t.Fatalf("admin cfv count: %v", err)
	}
	if int64(len(rows)) != total {
		t.Errorf("count/list divergence for username search: list=%d count=%d", len(rows), total)
	}
	// The orphaned CFV (soft-deleted parent) must resolve owner NULL in the list.
	for _, row := range rows {
		if row.ValuePreview == "orphaned-value" && row.OwnerUserID.Valid {
			t.Error("orphaned CFV resolved a non-null owner — soft-delete guard missing")
		}
	}
}
