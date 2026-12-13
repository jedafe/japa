// Command seed creates the default admin user, profile, group memberships,
// spaces, and preferences for a fresh JapaConnect database.
//
// It is idempotent: if the admin user already exists, it prints a message
// and exits cleanly. Run it after migrations:
//
//	source .env && go run ./cmd/seed/
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/auth"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

// Seeded UUIDs — must match the values in the migration seed data.
const (
	superAdminGroupID = "00000000-0000-0000-0000-000000000010"
	membersGroupID    = "00000000-0000-0000-0000-000000000020"
	countrySpaceType  = "00000000-0000-0000-0000-000000000060"
)

// Default admin display values (non-sensitive).
const (
	adminUsername    = "admin"
	adminDisplayName = "Platform Admin"
)

// defaultSpace describes a space to create during seeding.
type defaultSpace struct {
	Name        string
	Slug        string
	Description string
}

var defaultSpaces = []defaultSpace{
	{Name: "Nigeria", Slug: "nigeria", Description: "Community for Nigerians at home and abroad"},
	{Name: "United Kingdom", Slug: "united-kingdom", Description: "Nigerians in the UK"},
	{Name: "United States", Slug: "united-states", Description: "Nigerians in the US"},
	{Name: "Canada", Slug: "canada", Description: "Nigerians in Canada"},
}

func main() {
	if err := run(); err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// Source admin credentials from environment variables (AUDIT-BE-017).
	adminEmail := os.Getenv("JC_SEED_ADMIN_EMAIL")
	adminPassword := os.Getenv("JC_SEED_ADMIN_PASSWORD")

	if adminEmail == "" {
		adminEmail = "admin@japa.to"
	}

	if adminPassword == "" {
		if cfg.IsProduction() {
			return errors.New("JC_SEED_ADMIN_PASSWORD must be set in production")
		}

		slog.Warn("JC_SEED_ADMIN_PASSWORD not set, using default dev password")

		adminPassword = "Admin123!"
	}

	ctx := context.Background()

	database, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connecting to database: %w", err)
	}

	defer database.Close()

	// ── Check if admin already exists (idempotent) ─────────────────────
	var existingID pgtype.UUID

	existingID, err = gen.New(database.Reader).SeedUserByEmail(ctx, adminEmail)

	var userID pgtype.UUID

	if err == nil {
		fmt.Println("seed: admin user already exists, skipping admin creation")

		userID = existingID
	} else {
		// ── Create admin user ──────────────────────────────────────────
		hash, err := auth.HashPassword(adminPassword)
		if err != nil {
			return fmt.Errorf("hashing password: %w", err)
		}

		userID, err = gen.New(database.Writer).SeedInsertUser(ctx, gen.SeedInsertUserParams{
			Email:        adminEmail,
			Username:     adminUsername,
			PasswordHash: &hash,
		})
		if err != nil {
			return fmt.Errorf("creating admin user: %w", err)
		}

		fmt.Printf("seed: created admin user %s (%s)\n", adminEmail, userID.String())

		// ── Create user profile ────────────────────────────────────────
		displayName := adminDisplayName

		err = gen.New(database.Writer).SeedInsertUserProfile(ctx, gen.SeedInsertUserProfileParams{
			UserID:      userID,
			DisplayName: &displayName,
		})
		if err != nil {
			return fmt.Errorf("creating admin profile: %w", err)
		}

		fmt.Println("seed: created admin profile")
	}

	// ── Add admin to system groups ─────────────────────────────────────
	for _, groupPair := range []struct {
		name string
		id   string
	}{
		{name: "super_admin", id: superAdminGroupID},
		{name: "members", id: membersGroupID},
	} {
		gid := parseUUID(groupPair.id)

		err = gen.New(database.Writer).SeedInsertGroupMembership(ctx, gen.SeedInsertGroupMembershipParams{
			UserID:  userID,
			GroupID: gid,
		})
		if err != nil {
			return fmt.Errorf("adding admin to %s group: %w", groupPair.name, err)
		}

		fmt.Printf("seed: added admin to %s group\n", groupPair.name)
	}

	// ── Create default spaces ──────────────────────────────────────────
	stID := parseUUID(countrySpaceType)

	for _, s := range defaultSpaces {
		var spaceID pgtype.UUID

		spaceID, err = gen.New(database.Writer).SeedInsertCountrySpace(ctx, gen.SeedInsertCountrySpaceParams{
			SpaceTypeID: stID,
			Name:        s.Name,
			Slug:        s.Slug,
			Description: &s.Description,
		})
		if err != nil {
			return fmt.Errorf("creating space %s: %w", s.Slug, err)
		}

		// Add admin as member of the space.
		err = gen.New(database.Writer).SeedInsertSpaceMember(ctx, gen.SeedInsertSpaceMemberParams{
			SpaceID: spaceID,
			UserID:  userID,
		})
		if err != nil {
			return fmt.Errorf("adding admin to space %s: %w", s.Slug, err)
		}

		fmt.Printf("seed: created space %q (%s)\n", s.Name, spaceID.String())
	}

	// ── Create user preferences ────────────────────────────────────────
	err = gen.New(database.Writer).SeedInsertUserPreferences(ctx, userID)
	if err != nil {
		return fmt.Errorf("creating user preferences: %w", err)
	}

	fmt.Println("seed: created user preferences")

	fmt.Println("\nseed: complete ✓")

	return nil
}

// parseUUID wraps a hardcoded UUID string into pgtype.UUID.
// Panics on bad input — these are compile-time constants that must be valid.
func parseUUID(s string) pgtype.UUID {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		panic("seed: invalid UUID constant " + s + ": " + err.Error())
	}

	return u
}
