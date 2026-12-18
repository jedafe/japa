package verification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/jedafe/japa/internal/worker"
)

// settingsReader is the subset of config.Settings the service needs.
type settingsReader interface {
	GetStringOr(ctx context.Context, key, fallback string) string
}

// Service implements the verification-request business logic.
type Service struct {
	store         *Store
	webhooks      WebhookEmitter
	activity      ActivityEmitter // nil = identity.verified emissions skipped
	asynq         *asynq.Client
	siteURL       string
	settings      settingsReader
	mediaResolver MediaResolver
}

// NewService creates a Service backed by the given database pools.
func NewService(database *db.DB) *Service {
	return &Service{
		store: NewStore(gen.New(database.Reader), gen.New(database.Writer)),
	}
}

// SetWebhooks injects the webhook event fan-out (Section 12). Nil-safe.
func (s *Service) SetWebhooks(w WebhookEmitter) { s.webhooks = w }

// SetActivityEmitter injects the wallet service so an approved member
// verification can emit identity.verified (gamification v2 — Verified
// Member badge). Optional — nil-safe.
func (s *Service) SetActivityEmitter(a ActivityEmitter) { s.activity = a }

// emitApprovedActivity records identity.verified for the requester —
// fire-and-forget (Rule 8). Dedupes on (key, request id) so retries are safe.
func (s *Service) emitApprovedActivity(ctx context.Context, row gen.GetVerificationRequestByIDRow) {
	if s.activity == nil || !row.RequesterUserID.Valid {
		return
	}
	event, err := s.activity.EmitActivityEvent(ctx, row.RequesterUserID, wallet.EmitActivityEventInput{
		ActivityKey: "identity.verified",
		Reference:   "verification:" + row.ID.String(),
		Payload:     map[string]interface{}{"request_id": row.ID.String()},
	})
	if err != nil {
		slog.Warn("verification: emit identity.verified failed", "error", err)
		return
	}
	if err := s.activity.EnqueueProcessActivityEvent(ctx, event.ID); err != nil {
		slog.Warn("verification: enqueue identity.verified failed", "error", err)
	}
}

// SetAsynqClient injects the Asynq client used to enqueue email:send tasks.
func (s *Service) SetAsynqClient(c *asynq.Client) { s.asynq = c }

// SetSiteURL injects the public site base URL (JC_SITE_URL) used to build
// absolute frontend links in notification emails. Never derived from the
// request Host (CWE-601).
func (s *Service) SetSiteURL(u string) { s.siteURL = strings.TrimRight(u, "/") }

// SetSettings injects the system-settings reader (verification.form_slug).
func (s *Service) SetSettings(cfg settingsReader) { s.settings = cfg }

// emitWebhook fires a verification_request.* / user.verified event
// fire-and-forget (Rule 8). Errors are logged inside the emitter, never
// returned to the caller.
func (s *Service) emitWebhook(ctx context.Context, eventType string, payload any) {
	if s.webhooks == nil {
		return
	}
	s.webhooks.EmitEvent(ctx, eventType, payload)
}

// SubmitRequest files a new verification request (POST /verification-requests).
//
// Eligibility:
//   - entity_type 'organization': org exists+active, not already verified, the
//     requester is the org owner or an owner/admin member, and no pending
//     request exists for that org.
//   - entity_type 'user': always the caller's own profile; caller not already
//     verified; no pending request exists for the caller.
//   - entity_type 'service_listing': the listing exists and is live
//     (status='published'), the requester is the listing author or an
//     owner/admin member of the owning org, the listing is not already
//     verified, and no pending request exists for that listing (001157).
//   - entity_type 'space': the space exists and is not deleted, the
//     requester is the space owner (space_members.role='owner'), the space
//     is not already verified, and no pending request exists for that space
//     (001236). Primary (platform-run) spaces are born verified — requests
//     against them fail the already-verified gate.
//
// The linked form submission must exist, belong to the requester, and still be
// status='new' (BUG-009 equivalent — a submission is consumed by exactly one
// request).
func (s *Service) SubmitRequest(ctx context.Context, requesterID pgtype.UUID, input SubmitInput) (gen.VerificationRequest, error) {
	if input.EntityType != EntityTypeOrganization && input.EntityType != EntityTypeUser && input.EntityType != EntityTypeServiceListing && input.EntityType != EntityTypeSpace {
		return gen.VerificationRequest{}, fmt.Errorf("%w: entity_type must be 'organization', 'user', 'service_listing' or 'space'", errpkg.ErrInvalid)
	}

	// requested_type is validated against the managed taxonomy for the
	// request's scope (001013) — org requests see organization types, profile
	// requests see user types.
	if input.RequestedType != nil && *input.RequestedType != "" && !s.IsValidTypeValue(ctx, input.EntityType, *input.RequestedType) {
		return gen.VerificationRequest{}, fmt.Errorf("%w: requested_type must be an active %s verification type", errpkg.ErrInvalid, input.EntityType)
	}

	var orgID pgtype.UUID
	var listingID pgtype.UUID
	var spaceID pgtype.UUID
	var org *gen.Organization

	switch input.EntityType {
	case EntityTypeOrganization:
		if input.OrganizationID == nil || *input.OrganizationID == "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization_id is required for entity_type 'organization'", errpkg.ErrInvalid)
		}
		if input.ServiceListingID != nil && *input.ServiceListingID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: service_listing_id must be omitted for entity_type 'organization'", errpkg.ErrInvalid)
		}
		if input.SpaceID != nil && *input.SpaceID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: space_id must be omitted for entity_type 'organization'", errpkg.ErrInvalid)
		}
		if err := orgID.Scan(*input.OrganizationID); err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: invalid organization_id", errpkg.ErrInvalid)
		}

		active, err := s.store.ActiveOrgExistsByID(ctx, orgID)
		if err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("checking organization: %w", err)
		}
		if !active {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization not found or inactive", errpkg.ErrNotFound)
		}

		row, err := s.store.GetOrganizationByIDOnly(ctx, orgID)
		if err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("fetching organization: %w", err)
		}
		org = &row
		if org.Verified {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization is already verified", errpkg.ErrInvalidStatusTransition)
		}

		// Requester must be the org owner or an owner/admin member.
		allowed := org.OwnerUserID == requesterID
		if !allowed {
			role, err := s.store.GetOrganizationMemberRole(ctx, orgID, requesterID)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return gen.VerificationRequest{}, fmt.Errorf("%w: only organization owners and admins may request verification", errpkg.ErrForbidden)
				}
				return gen.VerificationRequest{}, fmt.Errorf("checking membership: %w", err)
			}
			allowed = role == "owner" || role == "admin"
		}
		if !allowed {
			return gen.VerificationRequest{}, fmt.Errorf("%w: only organization owners and admins may request verification", errpkg.ErrForbidden)
		}

		if _, err := s.store.GetPendingForOrg(ctx, orgID); err == nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: a pending verification request already exists for this organization", errpkg.ErrDuplicate)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return gen.VerificationRequest{}, fmt.Errorf("checking pending requests: %w", err)
		}

	case EntityTypeUser:
		if input.OrganizationID != nil && *input.OrganizationID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization_id must be omitted for entity_type 'user'", errpkg.ErrInvalid)
		}
		if input.ServiceListingID != nil && *input.ServiceListingID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: service_listing_id must be omitted for entity_type 'user'", errpkg.ErrInvalid)
		}
		if input.SpaceID != nil && *input.SpaceID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: space_id must be omitted for entity_type 'user'", errpkg.ErrInvalid)
		}

		verified, err := s.store.GetUserVerified(ctx, requesterID)
		if err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("checking user: %w", err)
		}
		if verified {
			return gen.VerificationRequest{}, fmt.Errorf("%w: profile is already verified", errpkg.ErrInvalidStatusTransition)
		}

		if _, err := s.store.GetPendingForUser(ctx, requesterID); err == nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: you already have a pending verification request", errpkg.ErrDuplicate)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return gen.VerificationRequest{}, fmt.Errorf("checking pending requests: %w", err)
		}

	case EntityTypeServiceListing:
		if input.ServiceListingID == nil || *input.ServiceListingID == "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: service_listing_id is required for entity_type 'service_listing'", errpkg.ErrInvalid)
		}
		if input.OrganizationID != nil && *input.OrganizationID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization_id must be omitted for entity_type 'service_listing'", errpkg.ErrInvalid)
		}
		if input.SpaceID != nil && *input.SpaceID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: space_id must be omitted for entity_type 'service_listing'", errpkg.ErrInvalid)
		}
		if err := listingID.Scan(*input.ServiceListingID); err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: invalid service_listing_id", errpkg.ErrInvalid)
		}

		listing, err := s.store.GetServiceListingForVerification(ctx, listingID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return gen.VerificationRequest{}, fmt.Errorf("%w: service listing not found", errpkg.ErrNotFound)
			}
			return gen.VerificationRequest{}, fmt.Errorf("fetching service listing: %w", err)
		}
		if listing.IsVerified {
			return gen.VerificationRequest{}, fmt.Errorf("%w: listing is already verified", errpkg.ErrInvalidStatusTransition)
		}

		// Requester must be the listing author or an owner/admin member of
		// the owning org — author_id is the ownership column
		// (loadListingForEdit); created_by_user_id is not consulted because
		// an org claim can leave the original creator without control of
		// the listing.
		allowed := listing.AuthorID == requesterID
		if !allowed && listing.OrgID.Valid {
			role, err := s.store.GetOrganizationMemberRole(ctx, listing.OrgID, requesterID)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return gen.VerificationRequest{}, fmt.Errorf("%w: only the listing author or an owner/admin of the owning organization may request verification", errpkg.ErrForbidden)
				}
				return gen.VerificationRequest{}, fmt.Errorf("checking membership: %w", err)
			}
			allowed = role == "owner" || role == "admin"
		}
		if !allowed {
			return gen.VerificationRequest{}, fmt.Errorf("%w: only the listing author or an owner/admin of the owning organization may request verification", errpkg.ErrForbidden)
		}

		if _, err := s.store.GetPendingForListing(ctx, listingID); err == nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: a pending verification request already exists for this listing", errpkg.ErrDuplicate)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return gen.VerificationRequest{}, fmt.Errorf("checking pending requests: %w", err)
		}

	case EntityTypeSpace:
		if input.SpaceID == nil || *input.SpaceID == "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: space_id is required for entity_type 'space'", errpkg.ErrInvalid)
		}
		if input.OrganizationID != nil && *input.OrganizationID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: organization_id must be omitted for entity_type 'space'", errpkg.ErrInvalid)
		}
		if input.ServiceListingID != nil && *input.ServiceListingID != "" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: service_listing_id must be omitted for entity_type 'space'", errpkg.ErrInvalid)
		}
		if err := spaceID.Scan(*input.SpaceID); err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: invalid space_id", errpkg.ErrInvalid)
		}

		space, err := s.store.GetSpaceForVerification(ctx, spaceID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return gen.VerificationRequest{}, fmt.Errorf("%w: space not found", errpkg.ErrNotFound)
			}
			return gen.VerificationRequest{}, fmt.Errorf("fetching space: %w", err)
		}
		if space.Verified {
			return gen.VerificationRequest{}, fmt.Errorf("%w: space is already verified", errpkg.ErrInvalidStatusTransition)
		}

		// Requester must be the space owner (space_members.role='owner').
		owner, err := s.store.IsSpaceOwner(ctx, spaceID, requesterID)
		if err != nil {
			return gen.VerificationRequest{}, fmt.Errorf("checking space ownership: %w", err)
		}
		if !owner {
			return gen.VerificationRequest{}, fmt.Errorf("%w: only the space owner may request verification", errpkg.ErrForbidden)
		}

		if _, err := s.store.GetPendingForSpace(ctx, spaceID); err == nil {
			return gen.VerificationRequest{}, fmt.Errorf("%w: a pending verification request already exists for this space", errpkg.ErrDuplicate)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return gen.VerificationRequest{}, fmt.Errorf("checking pending requests: %w", err)
		}
	}

	// The linked submission must be fresh and owned by the requester.
	var submissionID pgtype.UUID
	if err := submissionID.Scan(input.FormSubmissionID); err != nil {
		return gen.VerificationRequest{}, fmt.Errorf("%w: invalid form_submission_id", errpkg.ErrInvalid)
	}
	submission, err := s.store.GetFormSubmissionByID(ctx, submissionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.VerificationRequest{}, fmt.Errorf("%w: form submission not found", errpkg.ErrNotFound)
		}
		return gen.VerificationRequest{}, fmt.Errorf("fetching form submission: %w", err)
	}
	if submission.Status == "pending_payment" {
		// Distinct from "consumed": the checkout hasn't settled, so the
		// frontend can keep retrying and the submitter can be told the
		// payment — not the request — is what's missing.
		return gen.VerificationRequest{}, fmt.Errorf("%w: payment for this submission has not completed", errpkg.ErrInvalidStatusTransition)
	}
	if submission.Status != "new" {
		return gen.VerificationRequest{}, fmt.Errorf("%w: form submission has already been consumed", errpkg.ErrInvalidStatusTransition)
	}
	if submission.UserID.Valid && submission.UserID != requesterID {
		return gen.VerificationRequest{}, fmt.Errorf("%w: form submission belongs to another user", errpkg.ErrForbidden)
	}

	// The submission must come from the configured verification form —
	// not from any other Form Builder form (claim-ownership, feedback, …).
	slug := "verification-request"
	if s.settings != nil {
		slug = s.settings.GetStringOr(ctx, "verification.form_slug", slug)
	}
	form, err := s.store.GetFormBySlug(ctx, slug)
	if err != nil {
		return gen.VerificationRequest{}, fmt.Errorf("resolving verification form: %w", err)
	}
	if submission.FormID != form.ID {
		return gen.VerificationRequest{}, fmt.Errorf("%w: form submission is not for the verification-request form", errpkg.ErrInvalid)
	}

	req, err := s.store.CreateVerificationRequest(ctx, gen.CreateVerificationRequestParams{
		RequesterUserID:  requesterID,
		EntityType:       input.EntityType,
		OrganizationID:   orgID,
		ServiceListingID: listingID,
		SpaceID:          spaceID,
		RequestedType:    strPtr(input.RequestedType),
		FormSubmissionID: submissionID,
	})
	if err != nil {
		// A pending-check/insert race lands on the partial unique index —
		// surface it as a conflict, not a 500.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return gen.VerificationRequest{}, fmt.Errorf("%w: a pending verification request already exists", errpkg.ErrDuplicate)
		}
		return gen.VerificationRequest{}, fmt.Errorf("creating request: %w", err)
	}
	return req, nil
}

func strPtr(t *string) *string {
	if t != nil && *t != "" {
		return t
	}
	return nil
}

// GetPendingForOrgScoped returns the org's pending verification request for
// org owner/admin members (GET /organizations/{id}/verification-request) —
// the pre-check the /verification-request form needs so a member never pays
// a submission fee for a request that would 409 on another admin's pending
// filing. Not-found when no pending request exists.
func (s *Service) GetPendingForOrgScoped(ctx context.Context, orgID, requesterID pgtype.UUID) (pgtype.UUID, error) {
	org, err := s.store.GetOrganizationByIDOnly(ctx, orgID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fmt.Errorf("%w: organization not found", errpkg.ErrNotFound)
		}
		return pgtype.UUID{}, fmt.Errorf("fetching organization: %w", err)
	}
	allowed := org.OwnerUserID == requesterID
	if !allowed {
		role, err := s.store.GetOrganizationMemberRole(ctx, orgID, requesterID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return pgtype.UUID{}, fmt.Errorf("%w: only organization owners and admins may view org verification requests", errpkg.ErrForbidden)
			}
			return pgtype.UUID{}, fmt.Errorf("checking membership: %w", err)
		}
		allowed = role == "owner" || role == "admin"
	}
	if !allowed {
		return pgtype.UUID{}, fmt.Errorf("%w: only organization owners and admins may view org verification requests", errpkg.ErrForbidden)
	}
	req, err := s.store.GetPendingForOrg(ctx, orgID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fmt.Errorf("%w: no pending verification request for this organization", errpkg.ErrNotFound)
		}
		return pgtype.UUID{}, fmt.Errorf("fetching pending request: %w", err)
	}
	return req, nil
}

// GetPendingForSpaceScoped returns the space's pending verification request
// for the space owner (GET /spaces/{id}/verification-request) — the pre-check
// the /verification-request form needs so an owner never pays a submission
// fee for a request that would 409 on a duplicate pending filing. Not-found
// when no pending request exists.
func (s *Service) GetPendingForSpaceScoped(ctx context.Context, spaceID, requesterID pgtype.UUID) (pgtype.UUID, error) {
	if _, err := s.store.GetSpaceForVerification(ctx, spaceID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fmt.Errorf("%w: space not found", errpkg.ErrNotFound)
		}
		return pgtype.UUID{}, fmt.Errorf("fetching space: %w", err)
	}
	owner, err := s.store.IsSpaceOwner(ctx, spaceID, requesterID)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("checking space ownership: %w", err)
	}
	if !owner {
		return pgtype.UUID{}, fmt.Errorf("%w: only the space owner may view space verification requests", errpkg.ErrForbidden)
	}
	req, err := s.store.GetPendingForSpace(ctx, spaceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fmt.Errorf("%w: no pending verification request for this space", errpkg.ErrNotFound)
		}
		return pgtype.UUID{}, fmt.Errorf("fetching pending request: %w", err)
	}
	return req, nil
}

// ListMyRequests returns the requester's own requests (GET /me/verification-requests).
func (s *Service) ListMyRequests(ctx context.Context, requesterID pgtype.UUID) ([]gen.ListVerificationRequestsByRequesterRow, error) {
	return s.store.ListByRequester(ctx, requesterID)
}

// GetRequest returns a single request, scoped to the requester — a requester
// can only read their own submissions.
func (s *Service) GetRequest(ctx context.Context, id, requesterID pgtype.UUID) (gen.GetVerificationRequestByIDRow, error) {
	row, err := s.store.GetVerificationRequestByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return row, fmt.Errorf("%w: verification request not found", errpkg.ErrNotFound)
		}
		return row, fmt.Errorf("fetching request: %w", err)
	}
	if row.RequesterUserID != requesterID {
		return row, fmt.Errorf("%w: verification request not found", errpkg.ErrNotFound)
	}
	return row, nil
}

// WithdrawRequest marks a pending request withdrawn. Only the requester may
// withdraw; reviewed requests are terminal.
func (s *Service) WithdrawRequest(ctx context.Context, id, requesterID pgtype.UUID) error {
	n, err := s.store.Withdraw(ctx, id, requesterID)
	if err != nil {
		return fmt.Errorf("withdrawing request: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("%w: no pending verification request found for withdrawal", errpkg.ErrNotFound)
	}
	return nil
}

// AdminList returns the review queue with total count for pagination.
// sort is a whitelisted column key (requester|entity_type|status|created_at)
// paired with sortDir (asc|desc); unknown keys fall back to newest-first.
// search (?q=) matches requester username/email and organization name.
func (s *Service) AdminList(ctx context.Context, status, entityType, search, sort, sortDir string, page, pageSize int32) ([]gen.ListVerificationRequestsRow, int64, error) {
	if pageSize <= 0 || pageSize > MaxPageSize {
		pageSize = DefaultPageSize
	}
	if page <= 0 {
		page = 1
	}
	if status != "" && status != StatusPending && status != StatusApproved && status != StatusRejected && status != StatusWithdrawn {
		return nil, 0, fmt.Errorf("%w: status must be one of pending|approved|rejected|withdrawn", errpkg.ErrInvalid)
	}
	if entityType != "" && entityType != EntityTypeOrganization && entityType != EntityTypeUser && entityType != EntityTypeServiceListing && entityType != EntityTypeSpace {
		return nil, 0, fmt.Errorf("%w: entity_type must be organization|user|service_listing|space", errpkg.ErrInvalid)
	}
	if sortDir != "" && sortDir != "asc" && sortDir != "desc" {
		sortDir = ""
	}
	return s.store.List(ctx, status, entityType, search, sort, sortDir, pageSize, (page-1)*pageSize)
}

// ReviewRequest approves or rejects a pending request (admin, two-step — the
// badge grant is a separate POST /admin/{entity}/{id}/verify call). On a
// successful review the requester is notified by email (fire-and-forget,
// Rule 8) and a verification_request.* webhook event is emitted.
func (s *Service) ReviewRequest(ctx context.Context, id, reviewerID pgtype.UUID, input ReviewInput) error {
	if input.Status != StatusApproved && input.Status != StatusRejected {
		return fmt.Errorf("%w: status must be 'approved' or 'rejected'", errpkg.ErrInvalid)
	}

	// Fetch first — needed for the notification payload and to distinguish
	// "not found" from "not pending" for the execrows path.
	row, err := s.store.GetVerificationRequestByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: verification request not found", errpkg.ErrNotFound)
		}
		return fmt.Errorf("fetching request for review: %w", err)
	}
	if row.Status != StatusPending {
		return fmt.Errorf("%w: only pending requests can be reviewed", errpkg.ErrInvalidStatusTransition)
	}

	n, err := s.store.Review(ctx, gen.ReviewVerificationRequestParams{
		ID:             id,
		Status:         input.Status,
		ReviewedBy:     reviewerID,
		ResolutionNote: notePtr(input.ResolutionNote),
	})
	if err != nil {
		return fmt.Errorf("reviewing request: %w", err)
	}
	if n == 0 {
		// Lost a status race between fetch and update.
		return fmt.Errorf("%w: only pending requests can be reviewed", errpkg.ErrInvalidStatusTransition)
	}

	s.emitWebhook(ctx, "verification_request."+input.Status, map[string]any{
		"request_id":  id,
		"entity_type": row.EntityType,
		"entity_id":   entityID(row),
		"status":      input.Status,
	})

	// Gamification v2 — an approved member request earns identity.verified
	// (Verified Member badge). Org/listing requests don't award member badges.
	if input.Status == StatusApproved && row.EntityType == EntityTypeUser {
		s.emitApprovedActivity(ctx, row)
	}

	s.enqueueReviewEmail(ctx, row, input)

	return nil
}

func notePtr(note string) *string {
	if note == "" {
		return nil
	}
	return &note
}

func entityID(row gen.GetVerificationRequestByIDRow) any {
	switch row.EntityType {
	case EntityTypeOrganization:
		return row.OrganizationID
	case EntityTypeServiceListing:
		return row.ServiceListingID
	case EntityTypeSpace:
		return row.SpaceID
	}
	return row.RequesterUserID
}

// enqueueReviewEmail notifies the requester of the review outcome via an
// email:send task. Fire-and-forget (Rule 8) — the review is already persisted.
func (s *Service) enqueueReviewEmail(ctx context.Context, row gen.GetVerificationRequestByIDRow, input ReviewInput) {
	if s.asynq == nil {
		return
	}

	email, err := s.store.GetUserEmail(ctx, row.RequesterUserID)
	if err != nil || email == "" {
		slog.Warn("verification: fetch requester email for review notify",
			"requester_user_id", row.RequesterUserID.String(), "error", err)
		return
	}

	subject := "Your verification request was " + input.Status
	link := "/verification-request"
	if s.siteURL != "" {
		link = s.siteURL + link
	}
	body := fmt.Sprintf(
		"Your verification request has been %s by our review team.\n\n"+
			"You can track the outcome here:\n%s\n",
		input.Status, link,
	)
	if input.ResolutionNote != "" {
		body += "\nNote from the reviewer: " + input.ResolutionNote + "\n"
	}

	supportURL := ""
	if s.siteURL != "" {
		supportURL = s.siteURL + "/contact"
	}
	userName := ""
	if u, uerr := s.store.read.GetUserByID(ctx, row.RequesterUserID); uerr == nil {
		userName = u.Username
	}

	// ADR-055: template_slug routes through the DB-template chain so admins
	// can customize the review-outcome email; subject/body remain the
	// caller-body fallback when the template row is missing/inactive.
	payload, err := json.Marshal(map[string]any{
		"to":            email,
		"subject":       subject,
		"body":          body,
		"type":          "verification_review",
		"template_slug": "verification_review",
		"template_data": map[string]any{
			"user_name":   userName,
			"status":      input.Status,
			"note":        input.ResolutionNote,
			"action_url":  link,
			"support_url": supportURL,
		},
	})
	if err != nil {
		slog.Error("verification: marshal review email payload", "error", err)
		return
	}

	task := asynq.NewTask(worker.TypeEmailSend, payload)
	if _, err := s.asynq.Enqueue(task, worker.TaskOpts(worker.TypeEmailSend)...); err != nil {
		slog.Error("verification: enqueue review email", "to", email, "error", err)
	}
}

// ReopenRequest flips a rejected request back to pending — the §22 appeal
// overturn path registered by the server.
func (s *Service) ReopenRequest(ctx context.Context, id pgtype.UUID) error {
	return s.store.Reopen(ctx, id)
}
