package users

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store provides low-level database access for user profiles and preferences.
// The Service layer wraps Store methods with business logic.
type Store struct {
	write *gen.Queries
	read  *gen.Queries
}

// NewStore creates a Store backed by the given gen.Queries instances.
func NewStore(read, write *gen.Queries) *Store {
	return &Store{read: read, write: write}
}

// getProfile returns the user profile joined with users table data.
func (s *Store) getProfile(ctx context.Context, userID pgtype.UUID) (gen.GetUserProfileRow, error) {
	row, err := s.read.GetUserProfile(ctx,

		userID,
	)
	if err != nil {
		return gen.GetUserProfileRow{}, fmt.Errorf("getting user profile: %w", err)
	}

	return row, nil
}

// SetContentCountryPreference updates the user's content_country_preference.
// An empty country clears the preference (falls back to GeoIP).
func (s *Store) SetContentCountryPreference(ctx context.Context, userID pgtype.UUID, country string) error {
	var pref *string

	if country != "" {
		c := country
		pref = &c
	}

	return s.write.SetUserContentCountryPreference(ctx, gen.SetUserContentCountryPreferenceParams{
		UserID:                   userID,
		ContentCountryPreference: pref,
	})
}

// GetContentCountryPreference returns the user's content_country_preference.
func (s *Store) GetContentCountryPreference(ctx context.Context, userID pgtype.UUID) (string, error) {
	pref, err := s.read.GetUserContentCountryPreference(ctx,

		userID,
	)
	if err != nil {
		return "", err
	}

	if pref == nil {
		return "", nil
	}

	return *pref, nil
}

// updateGeoSpace sets the user's current_geo_space_id (ADR-064a).
func (s *Store) updateGeoSpace(ctx context.Context, userID, spaceID pgtype.UUID) error {
	return s.write.UpdateUserGeoSpace(ctx, gen.UpdateUserGeoSpaceParams{
		CurrentGeoSpaceID: spaceID,
		ID:                userID,
	})
}

// getCurrentGeoSpace resolves the user's current geo space hierarchy
// (city → country) for the GET /me/location endpoint (ADR-064a).
func (s *Store) getCurrentGeoSpace(ctx context.Context, userID pgtype.UUID) (gen.GetUserCurrentGeoSpaceRow, error) {
	return s.read.GetUserCurrentGeoSpace(ctx,
		userID,
	)
}

// findCitySpace finds a city-level Space by name (case-insensitive) for
// the reverse-geocoding flow (ADR-064a).
func (s *Store) findCitySpace(ctx context.Context, cityName string) (pgtype.UUID, error) {
	space, err := s.read.FindCitySpaceByName(ctx,
		cityName,
	)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return space.ID, nil
}

// findCountrySpace finds a country-level Space by geo_code (ISO 3166-1
// alpha-2) for the reverse-geocoding fallback (ADR-064a).

// findStateSpace finds a state-level Space by name (case-insensitive) for
// the reverse-geocoding fallback (ADR-064a, BUG-006). Used when no city-
// level Space matches but a state/county name is available from Nominatim.
func (s *Store) findStateSpace(ctx context.Context, stateName string) (pgtype.UUID, error) {
	space, err := s.read.FindStateSpaceByName(ctx,
		stateName,
	)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return space.ID, nil
}

// findCountrySpace finds a country-level Space by geo_code (ISO 3166-1
// alpha-2) for the reverse-geocoding fallback (ADR-064a).
func (s *Store) findCountrySpace(ctx context.Context, countryCode string) (pgtype.UUID, error) {
	code := countryCode

	space, err := s.read.GetSpaceByGeoCode(ctx,
		&code,
	)
	if err != nil {
		return pgtype.UUID{}, err
	}

	return space.ID, nil
}

// isValidGeoSpace checks that a space exists, belongs to the platform, and is
// a geo space (level = country/state/city). Used by the POST /me/location
// handler to validate direct space_id selections (ADR-064a security check).
func (s *Store) isValidGeoSpace(ctx context.Context, spaceID pgtype.UUID) bool {
	space, err := s.read.GetSpaceByID(ctx,
		spaceID,
	)
	if err != nil {
		return false
	}

	switch space.Level {
	case "country", "state", "city":
		return true
	default:
		return false
	}
}

// setGeoCustomField upserts a geo-related custom field value (origin_country
// or destination_country) on the user's profile (ADR-064a). It resolves the
// custom field ID by key, fetches the user_profiles.id, and upserts the value.
// An empty value clears the field by setting value_text to NULL.
func (s *Store) setGeoCustomField(ctx context.Context, userID pgtype.UUID, fieldKey, value string) error {
	field, err := s.read.GetCustomFieldByKey(ctx,
		fieldKey,
	)
	if err != nil {
		return fmt.Errorf("looking up custom field %q: %w", fieldKey, err)
	}

	profileID, err := s.read.GetUserProfileID(ctx,
		userID,
	)
	if err != nil {
		return fmt.Errorf("getting user profile id: %w", err)
	}

	var valueText *string

	if value != "" {
		v := value
		valueText = &v
	}

	_, err = s.write.UpsertCustomFieldValue(ctx, gen.UpsertCustomFieldValueParams{
		FieldID:    field.ID,
		EntityType: "user_profile",
		EntityID:   profileID,
		ValueText:  valueText,
		Source:     "community",
	})
	if err != nil {
		return fmt.Errorf("upserting custom field value for %q: %w", fieldKey, err)
	}

	return nil
}

// getGeoCustomField reads a geo-related custom field value (origin_country
// or destination_country) from the user's profile (ADR-064a). Returns an
// empty string when the field has no value set (no row / NULL value_text).
func (s *Store) getGeoCustomField(ctx context.Context, userID pgtype.UUID, fieldKey string) (string, error) {
	field, err := s.read.GetCustomFieldByKey(ctx,
		fieldKey,
	)
	if err != nil {
		return "", fmt.Errorf("looking up custom field %q: %w", fieldKey, err)
	}

	profileID, err := s.read.GetUserProfileID(ctx,
		userID,
	)
	if err != nil {
		return "", fmt.Errorf("getting user profile id: %w", err)
	}

	val, err := s.read.GetCustomFieldValue(ctx, gen.GetCustomFieldValueParams{
		FieldID:    field.ID,
		EntityType: "user_profile",
		EntityID:   profileID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil // no value set yet
		}

		return "", fmt.Errorf("getting custom field value for %q: %w", fieldKey, err)
	}

	if val.ValueText != nil {
		return *val.ValueText, nil
	}

	return "", nil
}

// getUserByUsername returns the user profile joined with users table data, looked up by username.
func (s *Store) getUserByUsername(ctx context.Context, username string) (gen.GetUserByUsernameRow, error) {
	row, err := s.read.GetUserByUsername(ctx,

		username,
	)
	if err != nil {
		return gen.GetUserByUsernameRow{}, fmt.Errorf("getting user by username: %w", err)
	}

	return row, nil
}

// getPublicProfileByUsername returns the lean, PII-safe public profile row
// (with following_count) for an active user, looked up by username.
func (s *Store) getPublicProfileByUsername(ctx context.Context, username string) (gen.GetPublicProfileByUsernameRow, error) {
	row, err := s.read.GetPublicProfileByUsername(ctx,

		username,
	)
	if err != nil {
		return gen.GetPublicProfileByUsernameRow{}, fmt.Errorf("getting public profile by username: %w", err)
	}

	return row, nil
}

// getProfileForUpdateTx row-locks the user_profiles row for the
// read-merge-upsert pattern in UpdateProfile (BUG-002). The FOR UPDATE
// lock is held until the transaction commits or rolls back.
func (s *Store) getProfileForUpdateTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID) (gen.GetUserProfileForUpdateRow, error) {
	row, err := q.GetUserProfileForUpdate(ctx,

		userID,
	)
	if err != nil {
		return gen.GetUserProfileForUpdateRow{}, fmt.Errorf("getting user profile for update: %w", err)
	}

	return row, nil
}

// upsertProfileTx upserts the user profile inside the caller's transaction.
// Every parameter is the merged request/current value — NULL clears the
// field (matching UpdateProfile's read-merge-upsert semantics).
func (s *Store) upsertProfileTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, displayName, avatarURL, coverURL, bio, timezone, websiteURL, education, profession, maritalStatus, gender *string, interests []string, dateOfBirth pgtype.Date, avatarMediaID, headerMediaID pgtype.UUID) error {
	if err := q.UpsertUserProfile(ctx, gen.UpsertUserProfileParams{
		UserID:        userID,
		DisplayName:   displayName,
		AvatarUrl:     avatarURL,
		AvatarMediaID: avatarMediaID,
		HeaderMediaID: headerMediaID,
		CoverUrl:      coverURL,
		Bio:           bio,
		Timezone:      timezone,
		WebsiteUrl:    websiteURL,
		Education:     education,
		Profession:    profession,
		MaritalStatus: maritalStatus,
		Gender:        gender,
		Interests:     interests,
		DateOfBirth:   dateOfBirth,
	}); err != nil {
		return fmt.Errorf("upserting user profile: %w", err)
	}

	return nil
}

// setGeoCustomFieldTx is the transaction-scoped variant of setGeoCustomField.
func (s *Store) setGeoCustomFieldTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, fieldKey, value string) error {
	field, err := q.GetCustomFieldByKey(ctx,
		fieldKey,
	)
	if err != nil {
		return fmt.Errorf("looking up custom field %q: %w", fieldKey, err)
	}

	profileID, err := q.GetUserProfileID(ctx,
		userID,
	)
	if err != nil {
		return fmt.Errorf("getting user profile id: %w", err)
	}

	var valueText *string

	if value != "" {
		v := value
		valueText = &v
	}

	if _, err := q.UpsertCustomFieldValue(ctx, gen.UpsertCustomFieldValueParams{
		FieldID:    field.ID,
		EntityType: "user_profile",
		EntityID:   profileID,
		ValueText:  valueText,
		Source:     "community",
	}); err != nil {
		return fmt.Errorf("upserting custom field value for %q: %w", fieldKey, err)
	}

	return nil
}

// getPreferences returns user preferences.
func (s *Store) getPreferences(ctx context.Context, userID pgtype.UUID) (gen.UserPreference, error) {
	pref, err := s.read.GetUserPreferences(ctx,

		userID,
	)
	if err != nil {
		return gen.UserPreference{}, fmt.Errorf("getting user preferences: %w", err)
	}

	return gen.UserPreference{
		ID:       pref.ID,
		UserID:   pref.UserID,
		DarkMode: pref.DarkMode,
		Language: pref.Language,
	}, nil
}

// upsertPreferences inserts or updates user preferences.
func (s *Store) upsertPreferences(ctx context.Context, userID pgtype.UUID, darkMode, language string) error {
	if err := s.write.UpsertUserPreferences(ctx, gen.UpsertUserPreferencesParams{
		UserID:   userID,
		DarkMode: darkMode,
		Language: language,
	}); err != nil {
		return fmt.Errorf("upserting user preferences: %w", err)
	}

	return nil
}

// getPreferencesForUpdateTx row-locks the user_preferences row for the
// read-merge-upsert pattern in UpdatePreferences (BUG-003). The FOR UPDATE
// lock is held until the transaction commits or rolls back.
func (s *Store) getPreferencesForUpdateTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID) (gen.UserPreference, error) {
	pref, err := q.GetUserPreferencesForUpdate(ctx,

		userID,
	)
	if err != nil {
		return gen.UserPreference{}, fmt.Errorf("getting user preferences for update: %w", err)
	}

	return gen.UserPreference{
		ID:       pref.ID,
		UserID:   pref.UserID,
		DarkMode: pref.DarkMode,
		Language: pref.Language,
	}, nil
}

// upsertPreferencesTx is the transaction-scoped variant of upsertPreferences.
func (s *Store) upsertPreferencesTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, darkMode, language string) error {
	if err := q.UpsertUserPreferences(ctx, gen.UpsertUserPreferencesParams{
		UserID:   userID,
		DarkMode: darkMode,
		Language: language,
	}); err != nil {
		return fmt.Errorf("upserting user preferences: %w", err)
	}

	return nil
}

// listUsers returns a paginated list of users for a platform, optionally filtered by search, status, and group.
// sortKey/sortDir drive a whitelisted CASE ordering in the SQL — unknown
// keys fall through to the created_at DESC default.
func (s *Store) listUsers(ctx context.Context, search, status, groupSlug, sortKey, sortDir string, limit, offset int32) ([]gen.ListUsersRow, error) {
	rows, err := s.read.ListUsers(ctx, gen.ListUsersParams{
		Search:     search,
		Status:     status,
		GroupSlug:  groupSlug,
		SortKey:    sortKey,
		SortDir:    sortDir,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}

	return rows, nil
}

// listPublicUsers returns a paginated, PII-safe list of active, search-indexable
// users for the public directory at GET /users. Filters by username or display_name
// and optionally by profile_type. Ref: japaconnect-engineering/sections/02-authentication-sessions.md
//
//	japaconnect-engineering/sections/19-privacy-gdpr.md (search_indexable opt-out)
func (s *Store) listPublicUsers(ctx context.Context, search, profileType, sortKey string, limit, offset int32, viewerID pgtype.UUID) ([]gen.ListPublicUsersRow, error) {
	rows, err := s.read.ListPublicUsers(ctx, gen.ListPublicUsersParams{
		ViewerID:    viewerID,
		Search:      search,
		ProfileType: profileType,
		SortKey:     sortKey,
		PageLimit:   limit,
		PageOffset:  offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing public users: %w", err)
	}

	return rows, nil
}

// countPublicUsers returns the total count of active, search-indexable users
// matching the search term and profile_type filter, for pagination of the
// public directory.
func (s *Store) countPublicUsers(ctx context.Context, search, profileType string, viewerID pgtype.UUID) (int32, error) {
	count, err := s.read.CountPublicUsers(ctx, gen.CountPublicUsersParams{
		ViewerID:    viewerID,
		Search:      search,
		ProfileType: profileType,
	})
	if err != nil {
		return 0, fmt.Errorf("counting public users: %w", err)
	}

	return count, nil
}

// countUsers returns the total count of users for a platform, optionally filtered by search, status, and group.
func (s *Store) countUsers(ctx context.Context, search, status, groupSlug string) (int32, error) {
	count, err := s.read.CountUsers(ctx, gen.CountUsersParams{
		Search:    search,
		Status:    status,
		GroupSlug: groupSlug,
	})
	if err != nil {
		return 0, fmt.Errorf("counting users: %w", err)
	}

	return count, nil
}

func (s *Store) getUserPasswordHash(ctx context.Context, userID pgtype.UUID) (gen.GetUserPasswordHashRow, error) {
	return s.read.GetUserPasswordHash(ctx,
		userID,
	)
}

func (s *Store) updateUserPassword(ctx context.Context, userID pgtype.UUID, passwordHash *string) error {
	return s.write.UpdateUserPassword(ctx, gen.UpdateUserPasswordParams{
		ID: userID,

		PasswordHash: passwordHash,
	})
}

// insertPasswordHistory records a password hash in the password_history table
// so it can be checked against future password changes (auth.password.history_count).
func (s *Store) insertPasswordHistory(ctx context.Context, userID pgtype.UUID, passwordHash string) error {
	return s.write.InsertPasswordHistory(ctx, gen.InsertPasswordHistoryParams{
		UserID:       userID,
		PasswordHash: passwordHash,
	})
}

// GetRecentPasswordHashes returns the most recent N password hashes for a user,
// ordered by creation time descending. Used to prevent password reuse.
// Implements auth.PasswordHistoryReader so ChangePassword can reuse the auth
// package's CheckPasswordHistory helper.
func (s *Store) GetRecentPasswordHashes(ctx context.Context, userID pgtype.UUID, limit int) ([]string, error) {
	if limit < 0 {
		limit = 0
	} else if limit > math.MaxInt32 {
		limit = math.MaxInt32
	}

	return s.read.GetRecentPasswordHashes(ctx, gen.GetRecentPasswordHashesParams{
		UserID:    userID,
		HashLimit: int32(limit), // #nosec G115 -- bounded by the MaxInt32 check above
	})
}

// revokeAllRefreshTokens revokes all non-revoked refresh tokens for a user,
// forcing re-authentication on all devices. Used after password change/reset.
func (s *Store) revokeAllRefreshTokens(ctx context.Context, userID pgtype.UUID) error {
	return s.write.RevokeAllUserRefreshTokens(ctx,

		userID,
	)
}

func (s *Store) getUserPrivacySettings(ctx context.Context, userID pgtype.UUID) (gen.GetUserPrivacySettingsRow, error) {
	return s.read.GetUserPrivacySettings(ctx,

		userID,
	)
}

func (s *Store) upsertUserPrivacySettings(ctx context.Context, userID pgtype.UUID, dmPrivacy, profileVisibility string, searchIndexable, showOnlineStatus, showActivity, showPointsPublicly bool) error {
	return s.write.UpsertUserPrivacySettings(ctx, gen.UpsertUserPrivacySettingsParams{
		UserID:             userID,
		DmPrivacy:          dmPrivacy,
		ProfileVisibility:  profileVisibility,
		SearchIndexable:    searchIndexable,
		ShowOnlineStatus:   showOnlineStatus,
		ShowActivity:       showActivity,
		ShowPointsPublicly: showPointsPublicly,
	})
}

// getUserPrivacySettingsForUpdateTx row-locks the user_privacy_settings row
// for the read-merge-upsert pattern in UpdatePrivacySettings (BUG-004). The
// FOR UPDATE lock is held until the transaction commits or rolls back.
func (s *Store) getUserPrivacySettingsForUpdateTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID) (gen.GetUserPrivacySettingsForUpdateRow, error) {
	return q.GetUserPrivacySettingsForUpdate(ctx,

		userID,
	)
}

// upsertUserPrivacySettingsTx is the transaction-scoped variant of
// upsertUserPrivacySettings.
func (s *Store) upsertUserPrivacySettingsTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, dmPrivacy, profileVisibility string, searchIndexable, showOnlineStatus, showActivity, showPointsPublicly bool) error {
	return q.UpsertUserPrivacySettings(ctx, gen.UpsertUserPrivacySettingsParams{
		UserID:             userID,
		DmPrivacy:          dmPrivacy,
		ProfileVisibility:  profileVisibility,
		SearchIndexable:    searchIndexable,
		ShowOnlineStatus:   showOnlineStatus,
		ShowActivity:       showActivity,
		ShowPointsPublicly: showPointsPublicly,
	})
}

func (s *Store) listUserSessions(ctx context.Context, userID pgtype.UUID) ([]gen.ListUserSessionsRow, error) {
	return s.read.ListUserSessions(ctx,

		userID,
	)
}

// getSessionIDByHash resolves the refresh_tokens.id for the current session
// from the jc_refresh cookie hash. Returns pgtype.UUID{} (zero) when the
// token is not found so the caller can degrade gracefully.
func (s *Store) getSessionIDByHash(ctx context.Context, userID pgtype.UUID, tokenHash string) (pgtype.UUID, error) {
	return s.read.GetSessionIDByHash(ctx, gen.GetSessionIDByHashParams{
		UserID:    userID,
		TokenHash: tokenHash,
	})
}

func (s *Store) listUserActivity(ctx context.Context, userID pgtype.UUID, limit int32) ([]gen.ListUserActivityRow, error) {
	return s.read.ListUserActivity(ctx, gen.ListUserActivityParams{
		AuthorID: userID,
		Limit:    limit,
	})
}

func (s *Store) countUserActivity(ctx context.Context, userID pgtype.UUID) (int32, error) {
	return s.read.CountUserActivity(ctx,

		userID,
	)
}

func (s *Store) revokeUserSession(ctx context.Context, sessionID, userID pgtype.UUID) error {
	return s.write.RevokeUserSession(ctx, gen.RevokeUserSessionParams{
		ID: sessionID,

		UserID: userID,
	})
}

func (s *Store) revokeAllUserSessions(ctx context.Context, userID, keepCurrentID pgtype.UUID) error {
	return s.write.RevokeAllUserSessions(ctx, gen.RevokeAllUserSessionsParams{
		UserID: userID,
		ID:     keepCurrentID,
	})
}

func (s *Store) listOAuthAccounts(ctx context.Context, userID pgtype.UUID) ([]gen.ListOAuthAccountsRow, error) {
	return s.read.ListOAuthAccounts(ctx,

		userID,
	)
}

func (s *Store) disconnectOAuthAccount(ctx context.Context, userID pgtype.UUID, provider string) error {
	return s.write.DisconnectOAuthAccount(ctx, gen.DisconnectOAuthAccountParams{
		UserID:   userID,
		Provider: provider,
	})
}

func (s *Store) userHasPassword(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.read.UserHasPassword(ctx,
		userID,
	)
}

func (s *Store) listUserContent(ctx context.Context, userID pgtype.UUID, status, contentType, q, sort string, limit, offset int32) ([]gen.ListUserContentRow, error) {
	return s.read.ListUserContent(ctx, gen.ListUserContentParams{
		AuthorID:    userID,
		Status:      status,
		ContentType: contentType,
		Q:           q,
		Sort:        sort,
		PageLimit:   limit,
		PageOffset:  offset,
	})
}

// getUserDraft returns the caller's own draft content by ID, scoped to the
// platform and author and restricted to status='draft'. Returns pgx.ErrNoRows
// when the content does not exist, is not a draft, or belongs to another
// user/platform — the handler maps that to 404.
func (s *Store) getUserDraft(ctx context.Context, userID, contentID pgtype.UUID) (gen.GetUserDraftRow, error) {
	return s.read.GetUserDraft(ctx, gen.GetUserDraftParams{
		ID: contentID,

		AuthorID: userID,
	})
}

// getUserContent returns the caller's own content by ID, scoped to the
// platform and author with no status filter (covers published, scheduled, and
// draft). Used by GET /me/content/{id} so the /create composer can restore
// any of the caller's own content for editing. Returns pgx.ErrNoRows when
// the content is missing or owned by another user/platform → 404.
func (s *Store) getUserContent(ctx context.Context, userID, contentID pgtype.UUID) (gen.GetUserContentRow, error) {
	return s.read.GetUserContent(ctx, gen.GetUserContentParams{
		ID: contentID,

		AuthorID: userID,
	})
}

// getContentByIDForEditor returns any content by ID within the platform (no
// author filter). Used by GET /me/content/{id} as a fallback when the caller
// is a super-admin or holds the RBAC `content.edit_any` permission but is not
// the content owner. Returns pgx.ErrNoRows when the content is missing or
// belongs to a different platform → 404.
func (s *Store) getContentByIDForEditor(ctx context.Context, contentID pgtype.UUID) (gen.GetContentByIDForEditorRow, error) {
	return s.read.GetContentByIDForEditor(ctx,
		contentID,
	)
}

func (s *Store) listUserBookmarks(ctx context.Context, userID, folderID pgtype.UUID, entityTypes []string, limit, offset int32) ([]gen.ListUserBookmarksRow, error) {
	return s.read.ListUserBookmarks(ctx, gen.ListUserBookmarksParams{
		UserID: userID,

		FolderID:    folderID,
		EntityTypes: entityTypes,
		PageLimit:   limit,
		PageOffset:  offset,
	})
}

func (s *Store) deactivateUser(ctx context.Context, userID pgtype.UUID) error {
	return s.write.DeactivateUser(ctx,

		userID,
	)
}

// SoftDeleteUser marks a user as deleted (soft delete) without removing the row.
func (s *Store) SoftDeleteUser(ctx context.Context, userID pgtype.UUID) error {
	return s.write.SoftDeleteUser(ctx,

		userID,
	)
}

// activeUserExistsByID reports whether an ACTIVE user with this id exists in
// the platform. Used by the public profile gate.
func (s *Store) activeUserExistsByID(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.read.ActiveUserExistsByID(ctx,

		userID,
	)
}

// getUserContentAnalytics returns per-content analytics for the user.
func (s *Store) getUserContentAnalytics(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.GetUserContentAnalyticsRow, error) {
	return s.read.GetUserContentAnalytics(ctx, gen.GetUserContentAnalyticsParams{
		AuthorID: userID,
		Limit:    limit,
		Offset:   offset,
	})
}

// getUserTopContentByPeriod returns the user's top content ranked by views
// within a date range. Falls back to all-time view_count for tie-breaking.
// Ref: japaconnect-engineering/sections/40-platform-analytics-site-reports.md.
func (s *Store) getUserTopContentByPeriod(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) ([]gen.GetUserTopContentByPeriodRow, error) {
	return s.read.GetUserTopContentByPeriod(ctx, gen.GetUserTopContentByPeriodParams{
		AuthorID: userID, Column2: from, Column3: to,
	})
}

// getUserContentByPeriod returns a paginated, period-scored list of the user's
// content items. NULL date bounds fall back to all-time ranking.
func (s *Store) getUserContentByPeriod(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz, limit, offset int32) ([]gen.GetUserContentByPeriodRow, error) {
	return s.read.GetUserContentByPeriod(ctx, gen.GetUserContentByPeriodParams{
		AuthorID: userID, Column2: from, Column3: to, Limit: limit,
		Offset: offset,
	})
}

// getUserFollowerGrowth returns daily follower growth for the user.
func (s *Store) getUserFollowerGrowth(ctx context.Context, userID pgtype.UUID, startDate, endDate *pgtype.Date) ([]gen.GetUserFollowerGrowthRow, error) {
	return s.read.GetUserFollowerGrowth(ctx, gen.GetUserFollowerGrowthParams{
		EntityID: userID, Column2: derefDate(startDate), Column3: derefDate(endDate),
	})
}

func derefDate(d *pgtype.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}

	return *d
}

// ---------------------------------------------------------------------------
// Account management (Section 50: PATCH /me/account)
// Ref: japaconnect-engineering/sections/50-user-dashboard-settings.md
// ---------------------------------------------------------------------------

// getUserAccountForUpdate row-locks the user and returns the fields needed
// to validate an account update (username cooldown, email uniqueness).
func (s *Store) getUserAccountForUpdate(ctx context.Context, userID pgtype.UUID) (gen.GetUserAccountForUpdateRow, error) {
	return s.write.GetUserAccountForUpdate(ctx,
		userID,
	)
}

// getUserAccountForUpdateTx is the transaction-scoped variant of
// getUserAccountForUpdate. The FOR UPDATE row lock is held until the
// transaction commits or rolls back, preventing concurrent account edits
// from racing on uniqueness checks (BUG-001).
func (s *Store) getUserAccountForUpdateTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID) (gen.GetUserAccountForUpdateRow, error) {
	return q.GetUserAccountForUpdate(ctx,
		userID,
	)
}

// updateUsername updates the username and stamps username_changed_at.
func (s *Store) updateUsername(ctx context.Context, userID pgtype.UUID, username string) error {
	return s.write.UpdateUserUsername(ctx, gen.UpdateUserUsernameParams{
		ID: userID,

		Username: username,
	})
}

// updateUsernameTx is the transaction-scoped variant of updateUsername.
func (s *Store) updateUsernameTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, username string) error {
	return q.UpdateUserUsername(ctx, gen.UpdateUserUsernameParams{
		ID: userID,

		Username: username,
	})
}

// updateEmail updates the email and resets email_verified_at to NULL.
func (s *Store) updateEmail(ctx context.Context, userID pgtype.UUID, email string) error {
	return s.write.UpdateUserEmail(ctx, gen.UpdateUserEmailParams{
		ID: userID,

		Email: email,
	})
}

// updateEmailTx is the transaction-scoped variant of updateEmail.
func (s *Store) updateEmailTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, email string) error {
	return q.UpdateUserEmail(ctx, gen.UpdateUserEmailParams{
		ID: userID,

		Email: email,
	})
}

// emailExistsForPlatform returns the count of other users in the platform with
// the given email (0 = available).
func (s *Store) emailExistsForPlatform(ctx context.Context, userID pgtype.UUID, email string) (int32, error) {
	return s.write.EmailExists(ctx, gen.EmailExistsParams{
		Email: email,
		ID:    userID,
	})
}

// emailExistsForPlatformTx is the transaction-scoped variant of
// emailExistsForPlatform.
func (s *Store) emailExistsForPlatformTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, email string) (int32, error) {
	return q.EmailExists(ctx, gen.EmailExistsParams{
		Email: email,
		ID:    userID,
	})
}

// usernameExistsForPlatform returns the count of other users in the platform with
// the given username (0 = available).
func (s *Store) usernameExistsForPlatform(ctx context.Context, userID pgtype.UUID, username string) (int32, error) {
	return s.write.UsernameExists(ctx, gen.UsernameExistsParams{
		Username: username,
		ID:       userID,
	})
}

// usernameExistsForPlatformTx is the transaction-scoped variant of
// usernameExistsForPlatform.
func (s *Store) usernameExistsForPlatformTx(ctx context.Context, q *gen.Queries, userID pgtype.UUID, username string) (int32, error) {
	return q.UsernameExists(ctx, gen.UsernameExistsParams{
		Username: username,
		ID:       userID,
	})
}

// ---------------------------------------------------------------------------
// Analytics counts (Section 40: BUG-012 — SQL COUNT instead of row iteration)
// ---------------------------------------------------------------------------

// countUserContent returns total/draft/published content counts for the user.
func (s *Store) countUserContent(ctx context.Context, userID pgtype.UUID) (gen.CountUserContentRow, error) {
	return s.read.CountUserContent(ctx,

		userID,
	)
}

// countUserContentCreatedInPeriod returns content created by the user within a
// date range, broken down by status.
// Ref: japaconnect-engineering/sections/40-platform-analytics-site-reports.md.
func (s *Store) countUserContentCreatedInPeriod(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) (gen.CountUserContentCreatedInPeriodRow, error) {
	return s.read.CountUserContentCreatedInPeriod(ctx, gen.CountUserContentCreatedInPeriodParams{
		AuthorID: userID, Column2: from, Column3: to,
	})
}

// countUserBookmarks returns the total bookmark count for the user.
func (s *Store) countUserBookmarks(ctx context.Context, userID pgtype.UUID) (int32, error) {
	return s.read.CountUserBookmarks(ctx,
		userID,
	)
}

// countUserFollowStats returns the follower and following counts for the user.
// Ref: japaconnect-engineering/sections/31-follow-system.md (denormalized counts).
func (s *Store) countUserFollowStats(ctx context.Context, userID pgtype.UUID) (gen.CountUserFollowStatsRow, error) {
	return s.read.CountUserFollowStats(ctx,
		userID,
	)
}

// countUserFollowersGained returns the number of new user-entity follows for
// the user within the supplied date range.
func (s *Store) countUserFollowersGained(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) (int64, error) {
	return s.read.CountUserFollowersGained(ctx, gen.CountUserFollowersGainedParams{
		EntityID: userID, Column2: from, Column3: to,
	})
}

// getUserDailyImpressions returns daily unique content views for the user's own
// content within the supplied date range.
func (s *Store) getUserDailyImpressions(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) ([]gen.GetUserDailyImpressionsRow, error) {
	return s.read.GetUserDailyImpressions(ctx, gen.GetUserDailyImpressionsParams{
		AuthorID: userID, Column2: from, Column3: to,
	})
}

// getUserReadersByCountry returns the top countries reading the user's content.
func (s *Store) getUserReadersByCountry(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) ([]gen.GetUserReadersByCountryRow, error) {
	return s.read.GetUserReadersByCountry(ctx, gen.GetUserReadersByCountryParams{
		AuthorID: userID, Column2: from, Column3: to,
	})
}

// getUserPeriodEngagement returns total views, reactions and comments on the
// user's content within the supplied date range.
func (s *Store) getUserPeriodEngagement(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) (gen.GetUserPeriodEngagementRow, error) {
	return s.read.GetUserPeriodEngagement(ctx, gen.GetUserPeriodEngagementParams{
		AuthorID: userID, Column2: from, Column3: to,
	})
}

// countUserPointsEarned returns the total positive points earned by the user
// within the supplied date range.
func (s *Store) countUserPointsEarned(ctx context.Context, userID pgtype.UUID, from, to pgtype.Timestamptz) (int64, error) {
	return s.read.CountUserPointsEarned(ctx, gen.CountUserPointsEarnedParams{
		UserID: userID, Column2: from, Column3: to,
	})
}

// VerifyUser grants the §07 profile verification badge and returns the
// effective (post-COALESCE) verification_type for the webhook payload.
// changed is false when the UPDATE matched 0 rows — a concurrent or
// repeated grant with no effective change (atomic-idempotent WHERE).
// Ref: sections/07-organization-profiles-claim-ownership.md (Verification Requests)
func (s *Store) VerifyUser(ctx context.Context, id pgtype.UUID, vtype *string) (*string, bool, error) {
	v, err := s.write.VerifyUser(ctx, gen.VerifyUserParams{ID: id, VerificationType: vtype})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// UnverifyUser revokes the profile verification badge and clears its type.
// Returns the affected row count — 0 means the account was already
// unverified (atomic-idempotent WHERE).
func (s *Store) UnverifyUser(ctx context.Context, id pgtype.UUID) (int64, error) {
	return s.write.UnverifyUser(ctx, id)
}

// VerificationTypeExists checks the managed verification_types taxonomy
// (migration 001013) for an active (scope, value) pair.
func (s *Store) VerificationTypeExists(ctx context.Context, scope, value string) (bool, error) {
	return s.read.VerificationTypeExists(ctx, gen.VerificationTypeExistsParams{Scope: scope, Value: value})
}
