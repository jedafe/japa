package gdpr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// Store provides low-level database access for GDPR operations.
// The Service layer wraps Store methods with business logic.
type Store struct {
	write *gen.Queries
	read  *gen.Queries
}

// NewStore creates a Store backed by the given gen.Queries instances.
func NewStore(read, write *gen.Queries) *Store {
	return &Store{read: read, write: write}
}

// ---------------------------------------------------------------------------
// Consent Records
// ---------------------------------------------------------------------------

func (s *Store) recordConsent(ctx context.Context, p gen.RecordConsentParams) (gen.ConsentRecord, error) {
	row, err := s.write.RecordConsent(ctx, p)
	if err != nil {
		return gen.ConsentRecord{}, fmt.Errorf("recording consent: %w", err)
	}

	return row, nil
}

func (s *Store) getUserConsents(ctx context.Context, userID pgtype.UUID, consentType string) ([]gen.ConsentRecord, error) {
	rows, err := s.read.GetUserConsents(ctx, gen.GetUserConsentsParams{
		UserID:      userID,
		ConsentType: consentType,
	})
	if err != nil {
		return nil, fmt.Errorf("getting user consents: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// GDPR Data Export Queries
// ---------------------------------------------------------------------------

func (s *Store) gdprExportUserContent(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserContentRow, error) {
	return s.read.GdprExportUserContent(ctx,
		userID,
	)
}

// gdprExportUserServiceListings exports the user's service_listing_meta rows
// joined to their content rows (§98 BUG-008). The base content row is already
// exported by gdprExportUserContent; this adds the structured service fields.
func (s *Store) gdprExportUserServiceListings(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserServiceListingsRow, error) {
	return s.read.GdprExportUserServiceListings(ctx,
		userID,
	)
}

func (s *Store) gdprExportUserComments(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserCommentsRow, error) {
	return s.read.GdprExportUserComments(ctx,
		userID,
	)
}

func (s *Store) gdprExportUserSpaces(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserSpacesRow, error) {
	return s.read.GdprExportUserSpaces(ctx,
		userID,
	)
}

// gdprExportOwnedSpaceParents returns parent space links for spaces owned by
// the user (BUG-004: GDPR export completeness for space_parent_spaces).
func (s *Store) gdprExportOwnedSpaceParents(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportOwnedSpaceParentsRow, error) {
	return s.read.GdprExportOwnedSpaceParents(ctx,
		userID,
	)
}

// gdprExportOwnedSpaceRules returns rules for spaces owned by the user
// (BUG-004: GDPR export completeness for space_rules).
func (s *Store) gdprExportOwnedSpaceRules(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportOwnedSpaceRulesRow, error) {
	return s.read.GdprExportOwnedSpaceRules(ctx,
		userID,
	)
}

func (s *Store) gdprExportUserPayments(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserPaymentsRow, error) {
	return s.read.GdprExportUserPayments(ctx,
		userID,
	)
}

func (s *Store) gdprExportUserNotifications(ctx context.Context, userID pgtype.UUID) ([]gen.GdprExportUserNotificationsRow, error) {
	return s.read.GdprExportUserNotifications(ctx,
		userID,
	)
}

// ---------------------------------------------------------------------------
// GDPR Data Export — Additional User-Owned Tables (AUDIT-FRESH-GDPR-002)
// Each query returns a JSON array; decodeJSONSlice normalizes the pgx-decoded
// value (raw []byte or decoded []interface{}) into []map[string]interface{}.
// ---------------------------------------------------------------------------

// decodeJSONSlice converts the value returned by the json_agg export queries
// into a slice of maps. pgx may return raw []byte or a decoded Go value
// depending on codec wiring, so both shapes are handled deterministically.
func decodeJSONSlice(v interface{}) ([]map[string]interface{}, error) {
	if v == nil {
		return []map[string]interface{}{}, nil
	}

	var raw []byte
	switch b := v.(type) {
	case []byte:
		raw = b
	case string:
		raw = []byte(b)
	default:
		j, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("normalizing export json: %w", err)
		}

		raw = j
	}

	var out []map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decoding export json slice: %w", err)
	}

	return out, nil
}

// exportJSONSlice runs one of the json_agg export queries and decodes the
// result into a slice of maps, returning an empty slice when the user has no
// rows so the export payload is always well-formed. It is generic because each
// generated query has its own params struct type.
func exportJSONSlice[P any](
	ctx context.Context,
	query func(context.Context, P) (interface{}, error),
	params P,
) ([]map[string]interface{}, error) {
	data, err := query(ctx, params)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

// exportJSONSliceNoPlatform is like exportJSONSlice but for queries that
// take only a userID (no column on the target table).
func exportJSONSliceNoPlatform(
	ctx context.Context,
	query func(context.Context, pgtype.UUID) (interface{}, error),
	userID pgtype.UUID,
) ([]map[string]interface{}, error) {
	data, err := query(ctx, userID)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserProfiles(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserProfiles, userID)
}

func (s *Store) gdprExportUserReactions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserReactions, userID)
}

func (s *Store) gdprExportUserBookmarks(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserBookmarks, userID)
}

// gdprExportModerationAppeals exports the user's §22 appeal records — the
// free-text reason is personal data and the ticket link completes the record.
func (s *Store) gdprExportModerationAppeals(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportModerationAppeals, userID)
}

func (s *Store) gdprExportUserBookmarkFolders(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserBookmarkFolders, userID)
}

// §64 gamification tables — badges, challenge progress, badge progress,
// and the award audit trail (recipient-scoped).
func (s *Store) gdprExportUserBadges(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserBadges, userID)
}

func (s *Store) gdprExportUserChallengeProgress(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserChallengeProgress, userID)
}

func (s *Store) gdprExportBadgeProgress(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportBadgeProgress, userID)
}

func (s *Store) gdprExportBadgeAwardEvents(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportBadgeAwardEvents, userID)
}

func (s *Store) gdprExportUserContentShares(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserContentShares, userID)
}

func (s *Store) gdprExportUserContentViews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSliceNoPlatform(ctx, s.read.GdprExportUserContentViews, userID)
}

// GdprDeleteUserContentViews deletes all user_content_views rows for the
// given user. Called during GDPR erasure (ADR-014).
func (s *Store) GdprDeleteUserContentViews(ctx context.Context, userID pgtype.UUID) error {
	return s.write.GdprDeleteUserContentViews(ctx, userID)
}

func (s *Store) gdprExportUserFollows(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserFollows, userID)
}

func (s *Store) gdprExportUserForumThreads(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserForumThreads, userID)
}

func (s *Store) gdprExportUserForumReplies(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserForumReplies, userID)
}

func (s *Store) gdprExportUserForumVotes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserForumVotes, userID)
}

// E-009: export wrappers for the remaining user-keyed vote/feedback tables
// (comment votes, docs + wiki helpful votes).
func (s *Store) gdprExportUserCommentVotes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	data, err := s.read.GdprExportUserCommentVotes(ctx, userID)
	if err != nil {
		return nil, err
	}
	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserCommentViews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	data, err := s.read.GdprExportUserCommentViews(ctx, userID)
	if err != nil {
		return nil, err
	}
	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserDocPageVotes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	data, err := s.read.GdprExportUserDocPageVotes(ctx, userID)
	if err != nil {
		return nil, err
	}
	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserWikiPageFeedback(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	data, err := s.read.GdprExportUserWikiPageFeedback(ctx, userID)
	if err != nil {
		return nil, err
	}
	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserForumBookmarks(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserForumBookmarks, userID)
}

// BUG-022: the following three export wrappers cover forum tables that were
// missing from the original GDPR export. Ref: Section 08 + GDPR erasure model.

func (s *Store) gdprExportUserForumPollVotes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	// forum_poll_votes has no column; the query takes only user_id.
	data, err := s.read.GdprExportUserForumPollVotes(ctx, userID)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserReplyViews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	// reply_views has no column; the query takes only user_id.
	data, err := s.read.GdprExportUserReplyViews(ctx, userID)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

func (s *Store) gdprExportUserForumThreadTags(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserForumThreadTags, userID)
}

// gdprExportUserContentTags exports universal tag attachments on the user's
// content (forum threads, blog posts, and every other content_type share
// content_tags — Section 08/14).
func (s *Store) gdprExportUserContentTags(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserContentTags, userID)
}

func (s *Store) gdprExportUserMedia(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserMedia, userID)
}

func (s *Store) gdprExportUserReviews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserReviews, userID)
}

func (s *Store) gdprExportUserSpaceMembers(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserSpaceMembers, userID)
}

func (s *Store) gdprExportUserSpaceModerators(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserSpaceModerators, userID)
}

func (s *Store) gdprExportUserTagModerators(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserTagModerators, userID)
}

func (s *Store) gdprExportUserConsentRecords(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserConsentRecords, userID)
}

func (s *Store) gdprExportUserWalletLedger(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserWalletLedger, userID)
}

// §128 stablecoin surfaces — wallet mirror, onchain activity mirror, and
// service escrows the member is a party to.
func (s *Store) gdprExportStablecoinWallet(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportStablecoinWallet, userID)
}

func (s *Store) gdprExportStablecoinActivity(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportStablecoinActivity, userID)
}

func (s *Store) gdprExportServiceEscrows(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportServiceEscrows, userID)
}

func (s *Store) gdprExportTipsSent(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportTipsSent, userID)
}

func (s *Store) gdprExportTipsReceived(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportTipsReceived, userID)
}

func (s *Store) gdprExportUserActivityEvents(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserActivityEvents, userID)
}

func (s *Store) gdprExportUserLessonProgress(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserLessonProgress, userID)
}

func (s *Store) gdprExportUserEnrollments(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserEnrollments, userID)
}

func (s *Store) gdprExportUserQuizAttempts(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserQuizAttempts, userID)
}

func (s *Store) gdprExportUserAcademyCertificates(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserAcademyCertificates, userID)
}

// gdprExportUserMentorshipConnections exports §102 mentorship connections
// where the user is mentor or mentee (ADR-110). Post-000824 the query reads
// service_bookings (listing_kind='mentorship') and maps the booking columns
// back onto the legacy connection vocabulary, so the exported JSON field
// keeps its pre-unification shape.
func (s *Store) gdprExportUserMentorshipConnections(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserMentorshipConnections, userID)
}

// gdprExportUserMentorProfiles exports §102 mentor_profiles rows for the
// user (ADR-110).
func (s *Store) gdprExportUserMentorProfiles(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserMentorProfiles, userID)
}

// gdprExportUserMentorSessions exports §102 mentor_sessions rows where the
// user is the mentee (ADR-110).
func (s *Store) gdprExportUserMentorSessions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserMentorSessions, userID)
}

// gdprExportUserMentorReviews exports §102 mentor_reviews rows written by
// the user (ADR-110). mentor_reviews has no column, so this uses
// the no-platform variant.
func (s *Store) gdprExportUserMentorReviews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSliceNoPlatform(ctx, s.read.GdprExportUserMentorReviews, userID)
}

func (s *Store) gdprExportUserOrganizations(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserOrganizations, userID)
}

// gdprExportAttestationCommunityUpdates exports §97 attestation_community_updates
// rows authored by the user (BUG-015).
func (s *Store) gdprExportAttestationCommunityUpdates(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAttestationCommunityUpdates, userID)
}

// gdprExportUserCalendarEntries exports §86 calendar_entries submitted by
// the user (BUG-025).
func (s *Store) gdprExportUserCalendarEntries(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserCalendarEntries, userID)
}

// gdprExportUserCalendarSaves exports §86 calendar_saves for the user (BUG-025).
func (s *Store) gdprExportUserCalendarSaves(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserCalendarSaves, userID)
}

// gdprExportUserCalendarSubscriptions exports §86 calendar_subscriptions for
// the user (BUG-025).
func (s *Store) gdprExportUserCalendarSubscriptions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserCalendarSubscriptions, userID)
}

// softDeleteAttestationCommunityUpdatesByUser soft-deletes §97
// attestation_community_updates authored by the user during GDPR erasure
// (BUG-015).
func (s *Store) softDeleteAttestationCommunityUpdatesByUser(ctx context.Context, userID pgtype.UUID) error {
	return s.write.SoftDeleteAttestationCommunityUpdatesByUser(ctx, userID)
}

// softDeleteCredentialCommunityNotesByUser soft-deletes §94
// credential_community_notes authored by the user during GDPR erasure.
// Sets deleted_at = now() to preserve the note text while removing the
// user's PII association.
func (s *Store) softDeleteCredentialCommunityNotesByUser(ctx context.Context, userID pgtype.UUID) error {
	return s.write.SoftDeleteCredentialCommunityNotesByUser(ctx, userID)
}

func (s *Store) gdprExportUserApiKeys(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserApiKeys, userID)
}

func (s *Store) gdprExportUserPreferences(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserPreferences, userID)
}

func (s *Store) gdprExportUserMutes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserMutes, userID)
}

func (s *Store) gdprExportUserSpaceMutes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserSpaceMutes, userID)
}

func (s *Store) gdprExportUserTicketComments(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	// ticket_comments has no column; the generated query takes only user_id.
	data, err := s.read.GdprExportUserTicketComments(ctx, userID)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

// Comparison GDPR export helpers (BUG-004). These export the linked
// comparison_items/dimensions/values for content authored by the user.
func (s *Store) gdprExportUserComparisonItems(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserComparisonItems, userID)
}

func (s *Store) gdprExportUserComparisonDimensions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserComparisonDimensions, userID)
}

func (s *Store) gdprExportUserComparisonValues(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserComparisonValues, userID)
}

func (s *Store) gdprExportUserComparisonDataIngestionJobs(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserComparisonDataIngestionJobs, userID)
}

func (s *Store) gdprExportUserComparisonDataSources(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserComparisonDataSources, userID)
}

func (s *Store) deleteComparisonDataIngestionJobsByUser(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteComparisonDataIngestionJobsByUser(ctx, userID); err != nil {
		return fmt.Errorf("deleting comparison data ingestion jobs: %w", err)
	}

	return nil
}

func (s *Store) deleteComparisonDataSourcesByUser(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteComparisonDataSourcesByUser(ctx, userID); err != nil {
		return fmt.Errorf("deleting comparison data sources: %w", err)
	}

	return nil
}

// Japa Academy GDPR export helpers (ADR-063 / audit C2).
func (s *Store) gdprExportInstructorProfiles(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportInstructorProfiles, userID)
}

func (s *Store) gdprExportRevenueSplits(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportRevenueSplits, userID)
}

func (s *Store) gdprExportInstructorPayouts(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportInstructorPayouts, userID)
}

// gdprExportCustomFieldValues exports custom_field_values for the user's
// profile entity (BUG-020). The query takes only userID (no ID)
// because custom_field_values is polymorphic on (entity_type, entity_id)
// and the user's ID is the entity_id.
func (s *Store) gdprExportCustomFieldValues(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportCustomFieldValues, userID)
}

// gdprExportPushTokens exports push_tokens for the user (BUG-014).
// Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md.
func (s *Store) gdprExportPushTokens(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportPushTokens, userID)
}

// BUG-022: GDPR export wrappers for DM tables. Each query returns a JSON
// array; decodeJSONSlice normalizes the pgx-decoded value.
// Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md

func (s *Store) gdprExportUserDMConversations(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserDMConversations, userID)
}

func (s *Store) gdprExportUserDMMessages(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserDMMessages, userID)
}

func (s *Store) gdprExportUserDMRequests(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserDMRequests, userID)
}

func (s *Store) gdprExportUserDMSettings(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportUserDMSettings, userID)
}

// gdprExportUserBlocks exports user_blocks where the user is blocker or
// blocked. The user_blocks table gained a column in migration
// 000293 (BUG-006), but the export query takes only user_id because user
// IDs are globally unique UUIDs and the export is user-scoped, not
// platform-scoped.
func (s *Store) gdprExportUserBlocks(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	data, err := s.read.GdprExportUserBlocks(ctx, userID)
	if err != nil {
		return nil, err
	}

	return decodeJSONSlice(data)
}

func (s *Store) hasConsent(ctx context.Context, userID pgtype.UUID, consentType string) (bool, error) {
	granted, err := s.read.HasConsent(ctx, gen.HasConsentParams{
		UserID:      userID,
		ConsentType: consentType,
	})
	if err != nil {
		return false, fmt.Errorf("checking consent: %w", err)
	}

	return granted, nil
}

func (s *Store) revokeConsent(ctx context.Context, p gen.RevokeConsentParams) error {
	if err := s.write.RevokeConsent(ctx, p); err != nil {
		return fmt.Errorf("revoking consent: %w", err)
	}

	return nil
}

func (s *Store) listConsentsByPlatform(ctx context.Context, consentType string, limit, offset int32) ([]gen.ListConsentsRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	rows, err := s.read.ListConsents(ctx, gen.ListConsentsParams{
		ConsentType: consentType,
		Q:           "",
		PageLimit:   limit,
		PageOffset:  offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing consents by platform: %w", err)
	}

	return rows, nil
}

func (s *Store) listConsentsByPlatformFiltered(ctx context.Context, consentType, q string, limit, offset int32) ([]gen.ListConsentsRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	rows, err := s.read.ListConsents(ctx, gen.ListConsentsParams{
		ConsentType: consentType,
		Q:           q,
		PageLimit:   limit,
		PageOffset:  offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing consents by platform: %w", err)
	}

	return rows, nil
}

func (s *Store) deleteConsent(ctx context.Context, id pgtype.UUID) (gen.ConsentRecord, error) {
	row, err := s.write.DeleteConsent(ctx, id)
	if err != nil {
		return gen.ConsentRecord{}, fmt.Errorf("deleting consent: %w", err)
	}

	return row, nil
}

// qPtr returns a pointer to s. An empty string yields a pointer to "" so the
// generated SQL filter `@q::text = ”` matches and the list returns all rows
// when no search term is supplied.
func qPtr(s string) *string {
	return &s
}

// ---------------------------------------------------------------------------
// GDPR Data Export — AI subsystem (BUG-012)
// Each query returns a JSON array; decodeJSONSlice normalizes the pgx-decoded
// value into []map[string]interface{}.
// ---------------------------------------------------------------------------

func (s *Store) gdprExportAIUsageLog(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIUsageLog, userID)
}

func (s *Store) gdprExportAIAgentSessions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIAgentSessions, userID)
}

func (s *Store) gdprExportAIAgentToolCalls(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIAgentToolCalls, userID)
}

func (s *Store) gdprExportAIHITLReviews(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIHITLReviews, userID)
}

// ---------------------------------------------------------------------------
// Data Export Requests
// ---------------------------------------------------------------------------

func (s *Store) createDataExportRequest(ctx context.Context, userID pgtype.UUID) (gen.DataExportRequest, error) {
	row, err := s.write.CreateDataExportRequest(ctx, userID)
	if err != nil {
		return gen.DataExportRequest{}, fmt.Errorf("creating data export request: %w", err)
	}

	return row, nil
}

func (s *Store) getDataExportRequest(ctx context.Context, id pgtype.UUID) (gen.DataExportRequest, error) {
	row, err := s.read.GetDataExportRequest(ctx, id)
	if err != nil {
		return gen.DataExportRequest{}, fmt.Errorf("getting data export request: %w", err)
	}

	return row, nil
}

// getLatestDataExportRequestByUser returns the caller's most recent export
// request, or (zero value, nil) if they have never requested one — "no
// pending export" is a valid state, not an error.
func (s *Store) getLatestDataExportRequestByUser(ctx context.Context, userID pgtype.UUID) (gen.DataExportRequest, bool, error) {
	row, err := s.read.GetLatestDataExportRequestByUser(ctx,
		userID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return gen.DataExportRequest{}, false, nil
	}

	if err != nil {
		return gen.DataExportRequest{}, false, fmt.Errorf("getting latest data export request: %w", err)
	}

	return row, true, nil
}

func (s *Store) updateDataExportRequestStatus(ctx context.Context, p gen.UpdateDataExportRequestStatusParams) (gen.DataExportRequest, error) {
	row, err := s.write.UpdateDataExportRequestStatus(ctx, p)
	if err != nil {
		return gen.DataExportRequest{}, fmt.Errorf("updating data export request status: %w", err)
	}

	return row, nil
}

func (s *Store) listPendingDataExportRequests(ctx context.Context, limit int32) ([]gen.DataExportRequest, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}

	rows, err := s.read.ListPendingDataExportRequests(ctx,

		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("listing pending data export requests: %w", err)
	}

	return rows, nil
}

// ---------------------------------------------------------------------------
// Account Deletion Requests
// ---------------------------------------------------------------------------

func (s *Store) createAccountDeletionRequest(ctx context.Context, p gen.CreateAccountDeletionRequestParams) (gen.AccountDeletionRequest, error) {
	row, err := s.write.CreateAccountDeletionRequest(ctx, p)
	if err != nil {
		return gen.AccountDeletionRequest{}, fmt.Errorf("creating account deletion request: %w", err)
	}

	return row, nil
}

func (s *Store) getAccountDeletionRequest(ctx context.Context, id pgtype.UUID) (gen.AccountDeletionRequest, error) {
	row, err := s.read.GetAccountDeletionRequest(ctx, id)
	if err != nil {
		return gen.AccountDeletionRequest{}, fmt.Errorf("getting account deletion request: %w", err)
	}

	return row, nil
}

func (s *Store) updateAccountDeletionRequestStatus(ctx context.Context, p gen.UpdateAccountDeletionRequestStatusParams) (gen.AccountDeletionRequest, error) {
	row, err := s.write.UpdateAccountDeletionRequestStatus(ctx, p)
	if err != nil {
		return gen.AccountDeletionRequest{}, fmt.Errorf("updating account deletion request status: %w", err)
	}

	return row, nil
}

// updateAccountDeletionRequestProgress checkpoints the erasure flow step
// (AUDIT-FRESH-GDPR-003) so a retried job resumes from the last success.
func (s *Store) updateAccountDeletionRequestProgress(ctx context.Context, id pgtype.UUID, step int32) error {
	if err := s.write.UpdateAccountDeletionRequestProgress(ctx, gen.UpdateAccountDeletionRequestProgressParams{
		ID: id, ProgressStep: step,
	}); err != nil {
		return fmt.Errorf("checkpointing deletion progress to step %d: %w", step, err)
	}

	return nil
}

func (s *Store) listPendingDeletionRequests(ctx context.Context, limit int32) ([]gen.ListPendingDeletionRequestsRow, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}

	rows, err := s.read.ListPendingDeletionRequests(ctx,

		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("listing pending deletion requests: %w", err)
	}

	return rows, nil
}

func (s *Store) anonymizeUser(ctx context.Context, userID pgtype.UUID) error {
	// §50 former-username amendment: drop the user's redirect rows (and any
	// stale row carrying their current handle) BEFORE AnonymizeUser rewrites
	// the username — otherwise a former handle could keep resolving to the
	// anonymized account.
	if err := s.write.DeleteUsernameRedirectsForUser(ctx, userID); err != nil {
		return fmt.Errorf("clearing username redirects: %w", err)
	}
	if err := s.write.DeleteSlugHistoryForUser(ctx, userID); err != nil {
		return fmt.Errorf("clearing slug redirect history: %w", err)
	}

	if err := s.write.AnonymizeUser(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing user: %w", err)
	}

	return nil
}

// anonymizeUserProfile clears PII columns in user_profiles (display_name, bio,
// timezone, business info, content_country_preference, preferred_currency,
// avatar/cover URLs) during the GDPR retention window (ADR-014 / ADR-057).
// Called immediately after anonymizeUser so the profile is scrubbed before
// the hard-delete phase.
func (s *Store) anonymizeUserProfile(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.AnonymizeUserProfile(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing user profile: %w", err)
	}

	return nil
}

// anonymizeAffiliateLinkEvents scrubs ip_hash/user_agent_hash PII from
// affiliate_link_events owned by the deleted user's affiliate links (Section
// 56, ADR-014). Best-effort: callers log a warning on failure but do not
// abort the erasure.
func (s *Store) anonymizeAffiliateLinkEvents(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.AnonymizeAffiliateLinkEvents(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing affiliate link events: %w", err)
	}

	return nil
}

// anonymizeAffiliateProviderClicks scrubs author linkage and pseudonymous
// tracking hashes from product-provider click rows during the GDPR retention
// window. Rows survive only as aggregate product/provider analytics.
func (s *Store) anonymizeAffiliateProviderClicks(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.AnonymizeAffiliateProviderClicks(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing affiliate provider clicks: %w", err)
	}
	return nil
}

// anonymizeCouponEvents scrubs user_id PII from coupon_events recorded by the
// deleted user during the GDPR retention window (Section 55, ADR-014). The
// events are retained for aggregate click/copy analytics; only the user
// association is cleared. Best-effort: callers log a warning on failure but do
// not abort the erasure.
func (s *Store) anonymizeCouponEvents(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.AnonymizeCouponEvents(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing coupon events: %w", err)
	}

	return nil
}

// anonymizeModerationAppeals scrubs the free-text reason (possible PII) from
// the erased user's appeals; rows are kept so moderation records stay intact.
func (s *Store) anonymizeModerationAppeals(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.AnonymizeModerationAppeals(ctx, userID); err != nil {
		return fmt.Errorf("anonymizing moderation appeals: %w", err)
	}

	return nil
}

func (s *Store) deleteUserTokens(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserTokens(ctx, userID); err != nil {
		return fmt.Errorf("deleting user tokens: %w", err)
	}

	return nil
}

// Auth PII scrub methods (AUDIT-AUTH-008). These delete auth-related PII
// tables during the GDPR anonymization phase. Ref: sections/02-authentication-sessions.md.

func (s *Store) deleteUserTOTPCredentials(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserTOTPCredentials(ctx, userID); err != nil {
		return fmt.Errorf("deleting user TOTP credentials: %w", err)
	}

	return nil
}

func (s *Store) deleteUserOAuthAccounts(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserOAuthAccounts(ctx, userID); err != nil {
		return fmt.Errorf("deleting user OAuth accounts: %w", err)
	}

	return nil
}

func (s *Store) deleteUserPasswordResetTokens(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserPasswordResetTokens(ctx, userID); err != nil {
		return fmt.Errorf("deleting user password reset tokens: %w", err)
	}

	return nil
}

func (s *Store) deleteUserEmailVerifications(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserEmailVerifications(ctx, userID); err != nil {
		return fmt.Errorf("deleting user email verifications: %w", err)
	}

	return nil
}

func (s *Store) deleteUserPasswordHistory(ctx context.Context, userID pgtype.UUID) error {
	if err := s.write.DeleteUserPasswordHistory(ctx, userID); err != nil {
		return fmt.Errorf("deleting user password history: %w", err)
	}

	return nil
}

// The hard-delete mutations (ReassignContentAuthor, NullifyPaymentUserRefs,
// NullifyTicketSubmitter, HardDeleteUser) run via db.WithTx in the service so
// they share one transaction — see Service.hardDeleteUser.

// ---------------------------------------------------------------------------
// Audit Logs
// ---------------------------------------------------------------------------

func (s *Store) createAuditLog(ctx context.Context, p gen.CreateAuditLogParams) (gen.AuditLog, error) {
	row, err := s.write.CreateAuditLog(ctx, p)
	if err != nil {
		return gen.AuditLog{}, fmt.Errorf("creating audit log: %w", err)
	}

	return row, nil
}

func (s *Store) listAuditLogs(ctx context.Context, p gen.ListAuditLogsParams) ([]gen.AuditLog, error) {
	if p.PageLimit <= 0 || p.PageLimit > MaxPageSize {
		p.PageLimit = DefaultPageSize
	}

	rows, err := s.read.ListAuditLogs(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("listing audit logs: %w", err)
	}

	return rows, nil
}

// BUG-013: GDPR export wrappers for referral tables (§60).
// Ref: japaconnect-engineering/sections/19-gdpr-ndpr-compliance.md

func (s *Store) gdprExportReferralCodes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportReferralCodes, userID)
}

func (s *Store) gdprExportReferralsAsReferrer(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportReferralsAsReferrer, userID)
}

func (s *Store) gdprExportReferralsAsReferee(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportReferralsAsReferee, userID)
}

// ---------------------------------------------------------------------------
// GDPR Data Export — converted inline projections (§§74–113 tails + ADR-130)
// All return the json_agg document decoded by the shared helpers above.
// ---------------------------------------------------------------------------

func (s *Store) gdprExportRoadmapVotes(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportRoadmapVotes, userID)
}

func (s *Store) gdprExportRoadmapSubmissions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportRoadmapSubmissions, userID)
}

func (s *Store) gdprExportMutualAidPosts(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportMutualAidPosts, userID)
}

func (s *Store) gdprExportLanguageScoreStories(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportLanguageScoreStories, userID)
}

func (s *Store) gdprExportScamReports(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportScamReports, userID)
}

func (s *Store) gdprExportScamAlertSubscriptions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportScamAlertSubscriptions, userID)
}

func (s *Store) gdprExportCommunityOrganisations(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportCommunityOrganisations, userID)
}

func (s *Store) gdprExportCVFormatSessions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportCVFormatSessions, userID)
}

func (s *Store) gdprExportSopDrafts(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportSopDrafts, userID)
}

func (s *Store) gdprExportCRSScoreHistory(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportCRSScoreHistory, userID)
}

func (s *Store) gdprExportRemittanceRateAlerts(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportRemittanceRateAlerts, userID)
}

func (s *Store) gdprExportWikiPages(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportWikiPages, userID)
}

func (s *Store) gdprExportWikiRevisions(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportWikiRevisions, userID)
}

func (s *Store) gdprExportAIConversations(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIConversations, userID)
}

func (s *Store) gdprExportAIMessages(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIMessages, userID)
}

func (s *Store) gdprExportAIProjects(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportAIProjects, userID)
}

func (s *Store) gdprExportOAuthGrants(ctx context.Context, userID pgtype.UUID) ([]map[string]interface{}, error) {
	return exportJSONSlice(ctx, s.read.GdprExportOAuthGrants, userID)
}
