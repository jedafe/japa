package planninggroups

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
)

func TestPlanningGroupInsertPathsWork(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("no test database")
	}
	ctx := context.Background()
	pool, err := db.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	s := NewStore(pool)

	// fixture: user + space + group
	var userID, spaceID, groupID pgtype.UUID
	if err := pool.Writer.QueryRow(ctx, `
		INSERT INTO users (email, username, password_hash) VALUES ('pgverify@test.dev', 'pgverify', 'x')
		ON CONFLICT (email) DO UPDATE SET username = EXCLUDED.username RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("user fixture: %v", err)
	}
	defer func() { _, _ = pool.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID) }()

	_, _ = pool.Writer.Exec(ctx, `DELETE FROM spaces WHERE slug = 'pgverify-space'`)
	if err := pool.Writer.QueryRow(ctx, `
		INSERT INTO spaces (space_type_id, name, slug, creator_user_id, level)
		SELECT st.id, 'pgverify-space', 'pgverify-space', $1, 'country' FROM space_types st WHERE st.slug = 'country' LIMIT 1
		RETURNING id`, userID).Scan(&spaceID); err != nil {
		t.Fatalf("space fixture: %v", err)
	}
	defer func() { _, _ = pool.Writer.Exec(ctx, `DELETE FROM spaces WHERE id = $1`, spaceID) }()

	if err := pool.Writer.QueryRow(ctx, `
		INSERT INTO planning_groups (name, owner_id, destination_space_id) VALUES ('pgverify-group', $1, $2) RETURNING id`, userID, spaceID).Scan(&groupID); err != nil {
		t.Fatalf("group fixture: %v", err)
	}
	defer func() { _, _ = pool.Writer.Exec(ctx, `DELETE FROM planning_groups WHERE id = $1`, groupID) }()

	// JoinGroup — previously always errored (4 exprs / 3 cols)
	if err := s.JoinGroup(ctx, groupID, userID, pgtype.Date{}); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}

	isMember, err := s.IsMember(ctx, groupID, userID)
	if err != nil || !isMember {
		t.Fatalf("IsMember after join: %v %v", isMember, err)
	}

	// CreateMilestone — previously always errored
	ms, err := s.CreateMilestone(ctx, groupID, userID, "pgverify milestone")
	if err != nil {
		t.Fatalf("CreateMilestone: %v", err)
	}
	if ms.Title != "pgverify milestone" {
		t.Fatalf("milestone title mismatch: %q", ms.Title)
	}

	// CreateCheckin — previously always errored
	ci, err := s.CreateCheckin(ctx, groupID, userID, "week one")
	if err != nil {
		t.Fatalf("CreateCheckin: %v", err)
	}
	if ci.Note != "week one" {
		t.Fatalf("checkin note mismatch: %q", ci.Note)
	}

	// duplicate checkin same week → ErrAlreadyCheckedIn
	if _, err := s.CreateCheckin(ctx, groupID, userID, "again"); err != ErrAlreadyCheckedIn {
		t.Fatalf("expected ErrAlreadyCheckedIn, got %v", err)
	}

	// ExtendExpiry — previously always errored ($3 with 2 args)
	expiry := pgtype.Timestamptz{Valid: true}
	expiry.Scan("2027-01-01T00:00:00Z")
	if err := s.ExtendExpiry(ctx, groupID, expiry); err != nil {
		t.Fatalf("ExtendExpiry: %v", err)
	}

	// InviteMember — previously always errored (3 exprs / 2 cols)
	var user2 pgtype.UUID
	if err := pool.Writer.QueryRow(ctx, `
		INSERT INTO users (email, username, password_hash) VALUES ('pgverify2@test.dev', 'pgverify2', 'x')
		ON CONFLICT (email) DO UPDATE SET username = EXCLUDED.username RETURNING id`).Scan(&user2); err != nil {
		t.Fatalf("user2 fixture: %v", err)
	}
	defer func() { _, _ = pool.Writer.Exec(ctx, `DELETE FROM users WHERE id = $1`, user2) }()

	if err := s.InviteMember(ctx, groupID, user2); err != nil {
		t.Fatalf("InviteMember: %v", err)
	}

	count, err := s.GetMemberCount(ctx, groupID)
	if err != nil || count != 2 {
		t.Fatalf("member count: %d %v", count, err)
	}
}
