// Package japastage implements the Japa Stage Progress Profiles (§87,
// ADR-095).
// // Each user_profile row carries a japa_stage column tracking where the
// member is in their Japan relocation journey (considering → settled), an
// optional destination space, a visibility toggle, and a jsonb history of
// stage transitions. The package provides profile reads, stage updates,
// visibility toggles, and a public directory filtered by stage.
// // Ref: japaconnect-engineering/sections/87-japa-stage-progress-profiles.md
// //	japaconnect-engineering/adr/ADR-095-japa-stage-progress-profiles.md
package japastage

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"

	"github.com/jedafe/japa/internal/db"
)

// Store is the data-access layer for the japa_stage columns on user_profiles.
// It uses direct pgx queries because the japa_stage fields are new columns
// without sqlc-generated queries yet. No business logic here.
type Store struct {
	pool *db.DB
}

// NewStore creates a japa stage store backed by the given database.
func NewStore(database *db.DB) *Store {
	return &Store{pool: database}
}

// ProfileRow is the joined result of user_profiles + users + spaces,
// returned by get-by-user and get-by-username queries.
type ProfileRow struct {
	UserID pgtype.UUID

	Username          *string
	DisplayName       *string
	AvatarURL         *string
	JapaStage         *string
	JapaIntent        *string
	JapaStageDestID   pgtype.UUID
	JapaStageDestName *string
	JapaStageDestCode *string
	JapaStagePublic   bool
	JapaStageHistory  []byte // raw jsonb
	JapaStageUpdated  pgtype.Timestamptz
	Verified          bool
	VerificationType  *string
}

// DirectoryRow is the trimmed shape returned by ListByStage (public directory).
// The avatar media bucket/path fields come from LEFT JOINs on
// user_profiles.avatar_media_id — when present the service re-signs a
// display-sized derivative instead of emitting the stored 640px URL.
type DirectoryRow struct {
	UserID            pgtype.UUID
	Username          *string
	DisplayName       *string
	AvatarURL         *string
	JapaStage         *string
	JapaIntent        *string
	JapaStageDestID   pgtype.UUID
	JapaStageDestName *string
	JapaStageDestCode *string
	JapaStageUpdated  pgtype.Timestamptz
	Bio               *string
	Profession        *string
	Interests         []string
	Verified          bool
	VerificationType  *string
	CoverURL          *string
	LastActiveAt      pgtype.Timestamptz
	AvatarMediaBucket *string
	AvatarMediaPath   *string
}

// GetUserProfile fetches the user_profiles row (with japa_stage columns)
// for a given user_id, joining users + spaces for display fields.
func profileUsernamePtr(v string) *string {
	return &v
}

func profileRowFromGen(row gen.GetJapaStageUserProfileRow) ProfileRow {
	return ProfileRow{
		UserID:            row.UserID,
		Username:          profileUsernamePtr(row.Username),
		DisplayName:       row.DisplayName,
		AvatarURL:         row.AvatarUrl,
		JapaStage:         row.JapaStage,
		JapaIntent:        row.JapaIntent,
		JapaStageDestID:   row.JapaStageDestSpaceID,
		JapaStageDestName: row.DestSpaceName,
		JapaStageDestCode: row.DestSpaceCode,
		JapaStagePublic:   row.JapaStageIsPublic,
		JapaStageHistory:  row.JapaStageHistory,
		JapaStageUpdated:  row.JapaStageUpdatedAt,
		Verified:          row.Verified,
		VerificationType:  row.VerificationType,
	}
}

func (s *Store) GetUserProfile(ctx context.Context, userID pgtype.UUID) (ProfileRow, error) {
	row, err := gen.New(s.pool.Reader).GetJapaStageUserProfile(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfileRow{}, pgx.ErrNoRows
		}

		return ProfileRow{}, fmt.Errorf("japastage: get user profile: %w", err)
	}

	return profileRowFromGen(row), nil
}

// GetProfileByUsername fetches the japa_stage profile by username (for the
// public view). Joins users + spaces.
func (s *Store) GetProfileByUsername(ctx context.Context, username string) (ProfileRow, error) {
	row, err := gen.New(s.pool.Reader).GetJapaStageProfileByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProfileRow{}, pgx.ErrNoRows
		}

		return ProfileRow{}, fmt.Errorf("japastage: get profile by username: %w", err)
	}

	return ProfileRow{
		UserID:            row.UserID,
		Username:          profileUsernamePtr(row.Username),
		DisplayName:       row.DisplayName,
		AvatarURL:         row.AvatarUrl,
		JapaStage:         row.JapaStage,
		JapaIntent:        row.JapaIntent,
		JapaStageDestID:   row.JapaStageDestSpaceID,
		JapaStageDestName: row.DestSpaceName,
		JapaStageDestCode: row.DestSpaceCode,
		JapaStagePublic:   row.JapaStageIsPublic,
		JapaStageHistory:  row.JapaStageHistory,
		JapaStageUpdated:  row.JapaStageUpdatedAt,
		Verified:          row.Verified,
		VerificationType:  row.VerificationType,
	}, nil
}

// UpdateStage upserts japa_stage, japa_intent, japa_stage_dest_space_id,
// japa_stage_is_public (when isPublic is non-nil), and
// japa_stage_updated_at, and appends a transition record to the
// japa_stage_history jsonb array. destSpaceID may be NULL to clear it.
// // stage is a pointer: nil leaves japa_stage unchanged, a non-nil empty
// string clears it to NULL (used when switching to a non-relocation intent
// per ADR-122), and a non-empty value sets it. intent follows the same
// contract: nil leaves japa_intent unchanged, a non-empty value sets it.
// // The upsert (INSERT ... ON CONFLICT DO UPDATE) ensures a user without an
// existing user_profiles row — e.g. a newly registered member who has not
// yet visited profile settings — can still set their japa stage. CreateUser
// (auth.sql) only inserts into `users`; no trigger auto-creates the profile
// row, so a plain UPDATE would affect 0 rows and 404.
// // The history record uses the spec keys (§87:
// `japa_stage_history: [{intent, stage, dest_space_id, set_at}]`); each entry
// records the effective intent+stage pair after the update so the log stays
// self-describing (ADR-122). The destination is stored as a `spaces` row
// (country-level space per ADR-053) because no `geo_countries` table exists.
func (s *Store) UpdateStage(ctx context.Context, userID pgtype.UUID, stage, intent *string, destSpaceID pgtype.UUID, isPublic *bool) error {
	cmd, err := gen.New(s.pool.Writer).UpsertJapaStage(ctx, gen.UpsertJapaStageParams{
		UserID:      userID,
		Stage:       stage,
		Intent:      intent,
		DestSpaceID: destSpaceID,
		IsPublic:    isPublic,
	})
	if err != nil {
		return fmt.Errorf("japastage: update stage: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// UpsertJourneyClass sets japa_intent and/or japa_stage without touching
// the destination or visibility fields — and without a read: the ADR-122
// intent×stage rule is resolved atomically inside the upsert so
// concurrent writers can't produce a rejected row or a stale cleared
// stage (ADR-128). The contract:
//
//   - a submitted stage wins when it is valid for the effective intent
//     (submitted intent, else stored, else relocation class);
//   - a stored stage is kept only while it remains valid for the
//     effective intent — an incompatible stage on class switch clears;
//   - otherwise japa_stage becomes NULL.
//
// The history entry records the effective post-write pair so the log
// stays self-describing.
func (s *Store) UpsertJourneyClass(ctx context.Context, userID pgtype.UUID, intent, stage, source string) error {
	cmd, err := gen.New(s.pool.Writer).UpsertJapaJourneyClass(ctx, gen.UpsertJapaJourneyClassParams{
		UserID: userID,
		Intent: intent,
		Stage:  stage,
		Source: source,
	})
	if err != nil {
		return fmt.Errorf("japastage: upsert journey class: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// SetPublic updates the japa_stage_is_public visibility toggle.
func (s *Store) SetPublic(ctx context.Context, userID pgtype.UUID, isPublic bool) error {
	cmd, err := gen.New(s.pool.Writer).SetJapaStagePublic(ctx, gen.SetJapaStagePublicParams{
		IsPublic: isPublic,
		UserID:   userID,
	})
	if err != nil {
		return fmt.Errorf("japastage: set public: %w", err)
	}

	if cmd == 0 {
		return pgx.ErrNoRows
	}

	return nil
}

// DirectorySort orders the public member directory (§87 discovery hub).
// "recent" is the default — most recently active members first.
type DirectorySort string

const (
	DirectorySortRecent       DirectorySort = "recent"
	DirectorySortStageUpdated DirectorySort = "stage_updated"
	DirectorySortName         DirectorySort = "name"
)

// ValidDirectorySort reports whether s is a recognized sort value.
func ValidDirectorySort(s string) bool {
	switch DirectorySort(s) {
	case DirectorySortRecent, DirectorySortStageUpdated, DirectorySortName:
		return true
	}
	return false
}

// validDirectoryGenders is the directory-filterable subset of the
// user_profiles gender vocabulary (the values the profile settings UI
// writes). The column is free text, so the filter list stays whitelisted
// rather than reflecting arbitrary stored values.
var validDirectoryGenders = []string{"male", "female", "non_binary", "other"}

// ValidDirectoryGender reports whether s is a recognized gender filter.
func ValidDirectoryGender(s string) bool {
	for _, v := range validDirectoryGenders {
		if v == s {
			return true
		}
	}
	return false
}

// JoinDirectoryGenders returns the valid gender filters as a
// comma-separated string, useful for error messages.
func JoinDirectoryGenders() string {
	return strings.Join(validDirectoryGenders, ", ")
}

// likeEscape escapes %, _ and \ so a user-supplied search term cannot inject
// LIKE wildcards (paired with ESCAPE '\' in the query).
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// ListByStage returns a paginated directory of public japa stage profiles.
// stage, when non-empty, filters to that stage. intent, when non-empty,
// filters to that journey class (ADR-122) — including stage-less members
// for non-relocation intents. When both are empty, all public profiles with
// a set japa_stage are returned. destSpaceID, when valid, further filters
// by destination (geo-aware ?dest= filter, §87). q is a substring match over
// username, display_name, profession and interests (§87 discovery hub).
// sort selects the ORDER BY (recent|stage_updated|name; empty = recent).
func (s *Store) ListByStage(ctx context.Context, stage, intent, q, sort string, destSpaceID pgtype.UUID, gender string, limit, offset int32) ([]DirectoryRow, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	// §19/§50: the directory is anonymous — members/followers profiles are
	// excluded regardless of japa_stage_is_public (that flag governs the
	// stage payload; profile_visibility governs profile presence). The
	// whitelisted sort keys compile into the CASE-ordering arms in the
	// catalog query; unknown sorts fall through to "recent".
	sortKey := "recent"
	if ValidDirectorySort(sort) {
		sortKey = sort
	}

	needle := ""
	if term := strings.TrimSpace(q); term != "" {
		needle = "%" + likeEscape(term) + "%"
	}

	rows, err := gen.New(s.pool.Reader).ListJapaStageDirectory(ctx, gen.ListJapaStageDirectoryParams{
		Stage:       stage,
		Intent:      intent,
		DestSpaceID: destSpaceID,
		Gender:      gender,
		Needle:      needle,
		SortKey:     sortKey,
		LimitRows:   limit,
		OffsetRows:  offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("japastage: list by stage: %w", err)
	}

	out := make([]DirectoryRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, DirectoryRow{
			UserID:            row.UserID,
			Username:          profileUsernamePtr(row.Username),
			DisplayName:       row.DisplayName,
			AvatarURL:         row.AvatarUrl,
			JapaStage:         row.JapaStage,
			JapaIntent:        row.JapaIntent,
			JapaStageDestID:   row.JapaStageDestSpaceID,
			JapaStageDestName: row.DestSpaceName,
			JapaStageDestCode: row.DestSpaceCode,
			JapaStageUpdated:  row.JapaStageUpdatedAt,
			Bio:               row.Bio,
			Profession:        row.Profession,
			Interests:         row.Interests,
			Verified:          row.Verified,
			VerificationType:  row.VerificationType,
			CoverURL:          row.CoverUrl,
			LastActiveAt:      row.LastActiveAt,
			AvatarMediaBucket: row.AvatarMediaBucket,
			AvatarMediaPath:   row.AvatarMediaPath,
		})
	}

	// The count query joins users so the q predicate (u.username) resolves
	// identically to the list query — kept as a separate round trip rather
	// than a windowed count to preserve the original locking/perf shape.
	total, err := gen.New(s.pool.Reader).CountJapaStageDirectory(ctx, gen.CountJapaStageDirectoryParams{
		Stage:       stage,
		Intent:      intent,
		DestSpaceID: destSpaceID,
		Gender:      gender,
		Needle:      needle,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("japastage: count by stage: %w", err)
	}

	return out, total, nil
}

// StageCountRow is one stage→count bucket for the discovery hub stats.
type StageCountRow struct {
	Stage string
	Count int64
}

// DestinationStatRow is one top-destination bucket for the stats endpoint.
type DestinationStatRow struct {
	SpaceID pgtype.UUID
	Name    *string
	GeoCode *string
	Count   int64
}

// StageCounts aggregates public staged profiles per stage (§87 discovery
// hub). intent, when non-empty, scopes the buckets to that journey class.
// Also returns the total count of staged public profiles.
func (s *Store) StageCounts(ctx context.Context, intent string) ([]StageCountRow, int64, error) {
	rows, err := gen.New(s.pool.Reader).JapaStageCounts(ctx, intent)
	if err != nil {
		return nil, 0, fmt.Errorf("japastage: stage counts: %w", err)
	}

	out := []StageCountRow{}
	var total int64
	for _, row := range rows {
		r := StageCountRow{}
		if row.JapaStage != nil {
			r.Stage = *row.JapaStage
		}
		r.Count = row.Count
		total += r.Count
		out = append(out, r)
	}

	return out, total, nil
}

// TopDestinations returns the destination spaces with the most staged
// public members, ordered by member count (§87 discovery hub).
func (s *Store) TopDestinations(ctx context.Context, limit int32) ([]DestinationStatRow, error) {
	rows, err := gen.New(s.pool.Reader).JapaStageTopDestinations(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("japastage: top destinations: %w", err)
	}

	out := make([]DestinationStatRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, DestinationStatRow{
			SpaceID: row.ID,
			Name:    profileUsernamePtr(row.Name),
			GeoCode: row.GeoCode,
			Count:   row.Members,
		})
	}

	return out, nil
}

// ValidStage reports whether stage is one of the allowed japa_stage values
// enforced by the user_profiles CHECK constraint.
func ValidStage(stage string) bool {
	for _, s := range validStages {
		if s == stage {
			return true
		}
	}

	return false
}

// validStages is the canonical nine-stage vocabulary (ADR-122 amendment):
// a shared five-stage visa arc plus two class-scoped terminal pairs.
// Ordering is canonical progression order — the filtered per-class subsets
// preserve it.
var validStages = []string{
	"considering",
	"planning",
	"preparing",
	"applied",
	"approved",
	"relocated",
	"settled",
	"traveled",
	"returned",
}

// relocationStages and tripStages are the class-scoped stage sets enforced
// by user_profiles_intent_stage_chk (ADR-122). The shared arc is identical;
// only the terminal pair differs per journey class.
var relocationStages = []string{
	"considering", "planning", "preparing", "applied", "approved",
	"relocated", "settled",
}

var tripStages = []string{
	"considering", "planning", "preparing", "applied", "approved",
	"traveled", "returned",
}

// StagesForIntent returns the stage values applicable to a journey class,
// in progression order. An empty or unrecognized intent resolves to the
// relocation class — NULL intent is the legacy undeclared state and every
// pre-ADR-122 stage was relocation-class.
func StagesForIntent(intent string) []string {
	if intent == "visit" || intent == "business" {
		return tripStages
	}

	return relocationStages
}

// ValidStageForIntent reports whether stage is within the intent's
// applicable set — the service-layer mirror of user_profiles_intent_stage_chk.
func ValidStageForIntent(stage, intent string) bool {
	for _, s := range StagesForIntent(intent) {
		if s == stage {
			return true
		}
	}

	return false
}

// JoinStages returns the valid stages as a comma-separated string, useful
// for error messages.
func JoinStages() string {
	return strings.Join(validStages, ", ")
}

// ValidIntent reports whether intent is one of the allowed japa_intent
// values enforced by the user_profiles CHECK constraint (ADR-122).
func ValidIntent(intent string) bool {
	for _, v := range validIntents {
		if v == intent {
			return true
		}
	}

	return false
}

var validIntents = []string{
	"relocation",
	"study",
	"work",
	"family",
	"visit",
	"business",
}

// IsRelocationIntent reports whether the intent belongs to the relocation
// journey class — the class whose terminal stages are relocated/settled
// (ADR-122 composite CHECK user_profiles_intent_stage_chk).
func IsRelocationIntent(intent string) bool {
	switch intent {
	case "relocation", "study", "work", "family":
		return true
	}

	return false
}

// JoinIntents returns the valid intents as a comma-separated string, useful
// for error messages.
func JoinIntents() string {
	return strings.Join(validIntents, ", ")
}
