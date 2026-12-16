package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/atproto"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/content/visibility"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/literals"
	"github.com/jedafe/japa/internal/seo"
	"github.com/jedafe/japa/internal/seoderive"
	"github.com/jedafe/japa/internal/visitor"
	"github.com/jedafe/japa/internal/wallet"
	"github.com/jedafe/japa/internal/worker"
	"github.com/pgvector/pgvector-go"
)

// ---------------------------------------------------------------------------
// Contents — CRUD
// ---------------------------------------------------------------------------

// CreateContentInput holds the parameters for creating a new content row.
// The Service layer derives slug uniqueness, read time, and content hash
// from these inputs.
type CreateContentInput struct {
	AuthorID        pgtype.UUID
	OrganizationID  pgtype.UUID
	SpaceID         pgtype.UUID
	ContentType     string
	Title           string
	Slug            string
	Body            string
	BodyHtml        string //nolint:revive // matches sqlc-generated field name
	FieldValues     []byte
	ContentHash     *string
	GeoSpaceID      pgtype.UUID
	HeaderImageID   pgtype.UUID
	FeaturedImageID pgtype.UUID
	VideoSourceID   pgtype.UUID
	CanonicalUrl    *string //nolint:revive // matches sqlc-generated field name
	MetaTitle       *string
	MetaDescription *string
	OgImageUrl      *string //nolint:revive // matches sqlc-generated field name
	SeoIndexable    bool
	// FederateOptOut is the member's per-content "don't federate" flag
	// (§127 A4 / §126) — gates the atproto feed.post and AP object
	// projections; default false = federatable.
	FederateOptOut bool
	Status         string
	Visibility     string
	PublishAt      pgtype.Timestamptz
	GuideCategory  *string
	// Journey-aware recommendation metadata (§14 / ADR-064a).
	JourneyStage  *string
	VisaRoute     *string
	SourceCountry *string
	TargetCountry *string
	// SkipThreadAnchorMint suppresses the publish-seam thread mint — used by
	// the legacy tool-anchor conversion, where the pre-existing tool thread
	// becomes the guide's thread and a freshly minted shell would only have
	// to be deleted again.
	SkipThreadAnchorMint bool
	// SkipStoryModeration lets moderator callers (story.verify,
	// content.edit_any, super-admin) set published/scheduled directly on
	// content_type='story' — author-facing writes always clamp to in_review.
	SkipStoryModeration bool
	// AI provenance fields (ADR-088). When AIGenerated is true, the service
	// stamps ai_generated_at with the current time if the caller leaves it
	// empty. AIModel records the model/category used for the draft.
	AIGenerated   bool
	AIGeneratedAt pgtype.Timestamptz
	AIModel       *string
	// Source provenance for promoted/ingested content (v1 sources directory).
	IntelSourceID pgtype.UUID
	IntelRecordID pgtype.UUID
	// StudioJobID links a generated draft back to the studio job that
	// produced it (ADR-076 final hardening) — the adoption lookup key a
	// re-claiming generation execution uses instead of regenerating.
	StudioJobID pgtype.UUID
	// CreatedByUserID records the authenticated operator when the visible
	// author is a delegated persona (§68). Internal ownership only — never
	// serialized; grants the operator author-equivalent manage rights.
	CreatedByUserID pgtype.UUID
	// Comparison metadata (§30) is written atomically with comparison
	// content rows. Generic /content creates omit these fields and default
	// to a detailed comparison; JCE passes its explicit quick/detailed depth
	// and config. The metadata row is what makes the content reachable
	// through the canonical /jce/comparisons contract.
	ComparisonDepth          string
	ComparisonConfig         []byte
	ComparisonPromotedFromID pgtype.UUID
	ComparisonPromotedAt     pgtype.Timestamptz
}

// resolveSpaceCountryCode walks a space's parent_id chain until it reaches
// a country and returns its 2-letter geo_code. Returns "" for non-geo spaces
// or when the chain has no country.
func resolveSpaceCountryCode(ctx context.Context, q *gen.Queries, spaceID pgtype.UUID) (string, error) {
	const maxDepth = 5

	currentID := spaceID
	for range maxDepth {
		space, err := q.GetSpaceByID(ctx, currentID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return "", nil
			}

			return "", err
		}

		if space.Level == "country" {
			if space.GeoCode != nil {
				return strings.ToUpper(strings.TrimSpace(*space.GeoCode)), nil
			}

			return "", nil
		}

		if !space.ParentID.Valid || space.ParentID == space.ID {
			return "", nil
		}

		currentID = space.ParentID
	}

	return "", nil
}

// normalizeJourneyFields canonicalizes the journey metadata supplied by the
// client so stored values match the VisitorContext normalization rules.
// Unknown but non-empty values are discarded for country codes and the journey
// stage; visa routes fall back to "other" so the boost logic still works.
func normalizeJourneyFields(journeyStage, visaRoute, sourceCountry, targetCountry **string) {
	if journeyStage != nil && *journeyStage != nil && **journeyStage != "" {
		n := visitor.NormalizeJourneyStage(**journeyStage)
		if n == "" {
			*journeyStage = nil
		} else {
			**journeyStage = n
		}
	}

	if visaRoute != nil && *visaRoute != nil && **visaRoute != "" {
		**visaRoute = visitor.NormalizeVisaRoute(**visaRoute)
	}

	if sourceCountry != nil && *sourceCountry != nil && **sourceCountry != "" {
		n := visitor.NormalizeCountry(**sourceCountry)
		if n == "" {
			*sourceCountry = nil
		} else {
			**sourceCountry = n
		}
	}

	if targetCountry != nil && *targetCountry != nil && **targetCountry != "" {
		n := visitor.NormalizeCountry(**targetCountry)
		if n == "" {
			*targetCountry = nil
		} else {
			**targetCountry = n
		}
	}
}

// contentGeoFromFieldValues extracts source/target country from the content's
// own field_values geo keys (e.g. a visa guide's origin_country /
// destination_country fields, or a banking guide's country field). Values
// may be ISO codes or country names. These are author-provided metadata
// about the post's subject — the author's profile is deliberately NOT a
// source: an author can write about journeys unrelated to their own
// (§14 Global Template Literals / §71).
func contentGeoFromFieldValues(fieldValues []byte) (source, target string) {
	if len(fieldValues) == 0 {
		return "", ""
	}

	var fv map[string]any
	if err := json.Unmarshal(fieldValues, &fv); err != nil {
		return "", ""
	}

	source = literals.ToCountryCode(literals.GeoFieldValue(fv, "source_country", "origin_country"))
	target = literals.ToCountryCode(literals.GeoFieldValue(fv, "target_country", "destination_country", "country"))

	return source, target
}

// effectiveStoryJourney resolves the canonical story origin/destination across
// the two equivalent §79 entry points: structured field_values and the
// Journey tab columns. An explicit Journey column wins when both are present;
// otherwise either side can fill the other.
func effectiveStoryJourney(fieldValues []byte, source, target *string) (*string, *string) {
	fieldSource, fieldTarget := contentGeoFromFieldValues(fieldValues)

	if (source == nil || strings.TrimSpace(*source) == "") && fieldSource != "" {
		source = &fieldSource
	} else if source != nil {
		if code := literals.ToCountryCode(*source); code != "" {
			source = &code
		}
	}

	if (target == nil || strings.TrimSpace(*target) == "") && fieldTarget != "" {
		target = &fieldTarget
	} else if target != nil {
		if code := literals.ToCountryCode(*target); code != "" {
			target = &code
		}
	}

	return source, target
}

// effectiveStoryJourneyForUpdate resolves the canonical journey values for a
// PATCH. Explicit Journey-column input wins over simultaneous structured-field
// input (the §79 conflict rule), but a newly supplied structured field must
// beat the merely-preserved stored column; otherwise the custom-field entry
// point could never change a destination once target_country existed.
func effectiveStoryJourneyForUpdate(inputFieldValues, effectiveFieldValues []byte, inputSource, inputTarget, storedSource, storedTarget *string) (*string, *string) {
	inputFieldSource, inputFieldTarget := contentGeoFromFieldValues(inputFieldValues)
	effectiveFieldSource, effectiveFieldTarget := contentGeoFromFieldValues(effectiveFieldValues)

	resolve := func(inputField, effectiveField string, inputColumn, storedColumn *string) *string {
		if inputColumn != nil {
			if strings.TrimSpace(*inputColumn) == "" {
				// Explicit clear — the empty pointer must survive as a signal;
				// collapsing it into "absent" would resurrect the stored value
				// and silently revert the user's deletion (§79 regression).
				return inputColumn
			}
			if code := literals.ToCountryCode(*inputColumn); code != "" {
				return &code
			}
			return inputColumn
		}
		if inputField != "" {
			if code := literals.ToCountryCode(inputField); code != "" {
				return &code
			}
			return &inputField
		}
		if storedColumn != nil && strings.TrimSpace(*storedColumn) != "" {
			if code := literals.ToCountryCode(*storedColumn); code != "" {
				return &code
			}
			return storedColumn
		}
		if effectiveField != "" {
			if code := literals.ToCountryCode(effectiveField); code != "" {
				return &code
			}
			return &effectiveField
		}
		return nil
	}

	return resolve(inputFieldSource, effectiveFieldSource, inputSource, storedSource),
		resolve(inputFieldTarget, effectiveFieldTarget, inputTarget, storedTarget)
}

// mergeStoryJourneyFieldValues projects canonical Journey-tab countries into
// a copy of field_values. When the duplicate inputs conflict, the normalized
// contents journey columns win so contents, field_values, and story_meta
// cannot diverge again.
func mergeStoryJourneyFieldValues(fieldValues []byte, source, target *string) []byte {
	values := map[string]any{}
	if len(fieldValues) > 0 {
		if err := json.Unmarshal(fieldValues, &values); err != nil || values == nil {
			return fieldValues
		}
	}

	copyValues := make(map[string]any, len(values)+2)
	for k, v := range values {
		copyValues[k] = v
	}

	changed := false
	if target != nil {
		if strings.TrimSpace(*target) == "" {
			if _, ok := copyValues["destination_country"]; ok {
				delete(copyValues, "destination_country")
				changed = true
			}
		} else if code := literals.ToCountryCode(*target); code != "" &&
			literals.ToCountryCode(literals.GeoFieldValue(copyValues, "target_country", "destination_country", "country")) != code {
			copyValues["destination_country"] = code
			changed = true
		}
	}
	if source != nil {
		if strings.TrimSpace(*source) == "" {
			if _, ok := copyValues["origin_country"]; ok {
				delete(copyValues, "origin_country")
				changed = true
			}
		} else if code := literals.ToCountryCode(*source); code != "" &&
			literals.ToCountryCode(literals.GeoFieldValue(copyValues, "source_country", "origin_country")) != code {
			copyValues["origin_country"] = code
			changed = true
		}
	}
	if !changed {
		return fieldValues
	}

	b, err := json.Marshal(copyValues)
	if err != nil {
		return fieldValues
	}
	return b
}

// validateStoryRelocationYear enforces the §79 whole-year contract for the
// composer and standalone API alike. Empty/absent remains valid; drafts may
// be completed later.
func validateStoryRelocationYear(fieldValues []byte) error {
	if len(fieldValues) == 0 {
		return nil
	}
	var values map[string]any
	if err := json.Unmarshal(fieldValues, &values); err != nil {
		return nil
	}
	raw, present := values["relocation_year"]
	if !present || raw == nil {
		return nil
	}

	var year int64
	switch v := raw.(type) {
	case float64:
		if math.Trunc(v) != v {
			return fmt.Errorf("%w: relocation_year must be a whole year", ErrInvalidStoryMetadata)
		}
		year = int64(v)
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 16)
		if err != nil {
			return fmt.Errorf("%w: relocation_year must be a whole year", ErrInvalidStoryMetadata)
		}
		year = n
	default:
		return fmt.Errorf("%w: relocation_year must be a number", ErrInvalidStoryMetadata)
	}

	if year < 1900 || year > int64(time.Now().Year()) {
		return fmt.Errorf("%w: relocation_year must be between 1900 and %d", ErrInvalidStoryMetadata, time.Now().Year())
	}
	return nil
}

// storyPublicationProjection resolves the canonical journey values and the
// field_values projection used for live story validation/sync. A missing or
// unresolvable destination is a required-field failure because the wall
// cannot project the row without it.
func storyPublicationProjection(contentType string, fieldValues []byte, source, target *string) ([]byte, *string, *string, error) {
	if contentType != TypeStory {
		return fieldValues, source, target, nil
	}
	source, target = effectiveStoryJourney(fieldValues, source, target)
	if target == nil || literals.ToCountryCode(*target) == "" {
		return nil, nil, nil, fmt.Errorf("%w: destination_country", ErrMissingRequiredFields)
	}
	merged := mergeStoryJourneyFieldValues(fieldValues, source, target)
	if err := validateStoryRelocationYear(merged); err != nil {
		return nil, nil, nil, err
	}
	return merged, source, target, nil
}

// syncStoryMeta upserts the story_meta companion row for a story content row
// written through the generic contents pipeline (/create composer, AI tools)
// so the Story Wall and its origin/destination/visa/profession filters keep
// working regardless of the submission surface (§79). Source/target country
// codes or names resolve to the platform's country-level geo spaces; the
// structured fields come from field_values (the story_fields group). The
// wall requires a destination — when none resolves, the meta row is skipped
// until a destination is provided.
func (s *Service) syncStoryMeta(ctx context.Context, q *gen.Queries, contentID pgtype.UUID, source, target *string, fieldValues []byte) error {
	if target == nil {
		return nil
	}

	destCode := literals.ToCountryCode(*target)
	if destCode == "" {
		return nil
	}

	dest, err := q.GetCountrySpaceIDByGeoCode(ctx,

		&destCode,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: destination_country has no active country space", ErrMissingRequiredFields)
		}
		return fmt.Errorf("story destination space lookup: %w", err)
	}

	var origin pgtype.UUID

	originResolved := false

	if source != nil {
		if srcCode := literals.ToCountryCode(*source); srcCode != "" {
			if sp, err := q.GetCountrySpaceIDByGeoCode(ctx,

				&srcCode,
			); err == nil {
				origin = sp
				originResolved = true
			}
		}
	}

	var fv map[string]any
	_ = json.Unmarshal(fieldValues, &fv)

	// str reads a field_values scalar; repeater values join into a single
	// text column (e.g. most_useful_resource). Items may be plain strings or
	// item_fields objects — {name, link} pairs render as "Name — Link" (§79).
	str := func(key string) *string {
		switch v := fv[key].(type) {
		case string:
			v = strings.TrimSpace(v)
			if v == "" {
				return nil
			}

			return &v
		case []any:
			parts := make([]string, 0, len(v))

			for _, item := range v {
				switch it := item.(type) {
				case string:
					if s := strings.TrimSpace(it); s != "" {
						parts = append(parts, s)
					}
				case map[string]any:
					name, _ := it["name"].(string)
					link, _ := it["link"].(string)
					name = strings.TrimSpace(name)
					link = strings.TrimSpace(link)

					switch {
					case name != "" && link != "":
						parts = append(parts, name+" — "+link)
					case name != "":
						parts = append(parts, name)
					case link != "":
						parts = append(parts, link)
					}
				}
			}

			if len(parts) == 0 {
				return nil
			}

			joined := strings.Join(parts, "; ")

			return &joined
		default:
			return nil
		}
	}

	var year *int16

	switch v := fv["relocation_year"].(type) {
	case float64:
		if v > 0 && v <= math.MaxInt16 {
			y := int16(v)
			year = &y
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 16); err == nil && n > 0 {
			y := int16(n)
			year = &y
		}
	}

	// Merge semantics: a field_values key that is present overwrites the
	// column (empty values clear it); a key that is absent keeps the existing
	// value. Without this, any contents update that omits field_values —
	// e.g. PATCH /stories/:id, which delegates to UpdateContent — would wipe
	// every structured story field to NULL.
	mergeStr := func(key string, existing *string) *string {
		if _, present := fv[key]; present {
			return str(key)
		}

		return existing
	}
	mergeYear := func(existing *int16) *int16 {
		if _, present := fv["relocation_year"]; !present {
			return existing
		}

		return year
	}

	existingMeta, metaErr := q.GetStoryMetaByContent(ctx,
		contentID,
	)
	// Origin is optional: when no source country is provided at all, keep the
	// stored origin space instead of wiping it (contents.source_country is
	// only populated for content that carries journey metadata).
	// A nil source carries no information (legacy rows, partial callers) —
	// preserve the existing origin. A non-nil empty source is an explicit
	// clear (§79): the origin must leave the wall projection too.
	sourceCleared := source != nil && strings.TrimSpace(*source) == ""
	if metaErr == nil && !originResolved && !sourceCleared {
		origin = existingMeta.OriginSpaceID
	}

	if metaErr != nil && !errors.Is(metaErr, pgx.ErrNoRows) {
		return fmt.Errorf("getting existing story metadata: %w", metaErr)
	}

	if metaErr == nil {
		err = q.UpdateStoryMetaByContent(ctx, gen.UpdateStoryMetaByContentParams{
			ContentID: contentID,

			OriginSpaceID:      origin,
			DestinationSpaceID: dest,
			RelocationYear:     mergeYear(existingMeta.RelocationYear),
			VisaCategory:       mergeStr("visa_category", existingMeta.VisaCategory),
			Profession:         mergeStr("profession", existingMeta.Profession),
			BiggestChallenge:   mergeStr("biggest_challenge", existingMeta.BiggestChallenge),
			MostUsefulResource: mergeStr("most_useful_resource", existingMeta.MostUsefulResource),
			BestAdvice:         mergeStr("best_advice", existingMeta.BestAdvice),
		})
	} else if errors.Is(metaErr, pgx.ErrNoRows) {
		err = q.InsertStoryMeta(ctx, gen.InsertStoryMetaParams{
			ContentID:          contentID,
			OriginSpaceID:      origin,
			DestinationSpaceID: dest,
			RelocationYear:     year,
			VisaCategory:       str("visa_category"),
			Profession:         str("profession"),
			BiggestChallenge:   str("biggest_challenge"),
			MostUsefulResource: str("most_useful_resource"),
			BestAdvice:         str("best_advice"),
		})
	}

	if err != nil {
		return fmt.Errorf("upserting story metadata: %w", err)
	}

	// §79: published stories federate into the destination country Space
	// feed via content_spaces. A story created through the composer keeps
	// the author's picked primary space, but the destination must still be
	// present as an additional assignment or the destination feed misses it.
	// When the destination changed, the old federation row is dropped so the
	// story leaves the stale feed. A user's explicit primary assignment is
	// never touched.
	spaces, spErr := q.GetContentSpaces(ctx, contentID)
	if spErr != nil {
		slog.Warn("content: story destination federation lookup failed", "content_id", contentID, "error", spErr)
		return nil
	}

	destPresent := false

	var stale pgtype.UUID

	for _, sp := range spaces {
		if isSameUUID(sp.SpaceID, dest) {
			destPresent = true
			break
		}
	}

	if metaErr == nil && existingMeta.DestinationSpaceID.Valid && !isSameUUID(existingMeta.DestinationSpaceID, dest) {
		// Only remove the old destination when it exists as a non-primary
		// federation row — if the author explicitly filed the story there,
		// that is their choice, not our stale assignment.
		for _, sp := range spaces {
			if isSameUUID(sp.SpaceID, existingMeta.DestinationSpaceID) && !sp.IsPrimary {
				stale = existingMeta.DestinationSpaceID
			}
		}
	}

	// Remove the stale federation row first (delete-all + rebuild minus the
	// stale space, since content_spaces has no single-row delete query),
	// then add the new destination — rebuilding from the snapshot taken
	// before the add keeps the ordering correct.
	if stale.Valid {
		if err := q.DeleteContentSpaces(ctx, contentID); err == nil {
			for _, sp := range spaces {
				if isSameUUID(sp.SpaceID, stale) {
					continue
				}

				if err := q.AddContentSpace(ctx, gen.AddContentSpaceParams{
					ContentID: contentID,
					SpaceID:   sp.SpaceID,
					IsPrimary: sp.IsPrimary,
				}); err != nil {
					slog.Warn("content: story federation rebuild failed", "content_id", contentID, "error", err)
					break
				}
			}
		} else {
			slog.Warn("content: stale story federation removal failed", "content_id", contentID, "error", err)
		}
	}

	if !destPresent {
		if err := q.AddContentSpace(ctx, gen.AddContentSpaceParams{
			ContentID: contentID,
			SpaceID:   dest,
			IsPrimary: false,
		}); err != nil {
			slog.Warn("content: story destination federation failed", "content_id", contentID, "error", err)
		}
	}

	return nil
}

// syncStoryMetaBestEffort preserves the historically non-fatal create/edit
// behaviour: drafts may be incomplete, but publish/schedule call the strict
// variant directly so a failed projection cannot reach the wall invisibly.
func (s *Service) syncStoryMetaBestEffort(ctx context.Context, q *gen.Queries, contentID pgtype.UUID, source, target *string, fieldValues []byte) {
	if err := s.syncStoryMeta(ctx, q, contentID, source, target, fieldValues); err != nil {
		slog.Warn("content: story meta sync failed", "content_id", contentID, "error", err)
	}
}

// inferJourneyMetadataForCreate fills in source/target country and journey
// stage for newly created content when the caller left them unset. It uses
// only the content's own geo signals: explicit values, then field_values
// country keys, then the primary space's geo_code (which itself may have
// been auto-assigned from the title's country/state/city keywords via
// FindSpacesByKeywords). The author's profile is never used.
func (s *Service) inferJourneyMetadataForCreate(ctx context.Context, q *gen.Queries, input *CreateContentInput) {
	normalizeJourneyFields(&input.JourneyStage, &input.VisaRoute, &input.SourceCountry, &input.TargetCountry)

	src, dst := contentGeoFromFieldValues(input.FieldValues)
	if (input.SourceCountry == nil || *input.SourceCountry == "") && src != "" {
		input.SourceCountry = &src
	}

	if (input.TargetCountry == nil || *input.TargetCountry == "") && dst != "" {
		input.TargetCountry = &dst
	}

	// §79: a story's origin/destination are explicit structured fields — the
	// destination drives story_meta (and therefore wall visibility), so it
	// must never be inferred from the posting space. A story filed into an
	// unrelated space would otherwise surface on the wall under the wrong
	// country. Other content types keep the space fallback since their
	// journey fields only feed recommendations.
	if input.ContentType == TypeStory {
		return
	}

	primarySpaceID := input.GeoSpaceID
	if !primarySpaceID.Valid {
		primarySpaceID = input.SpaceID
	}

	if input.TargetCountry == nil && primarySpaceID.Valid {
		code, err := resolveSpaceCountryCode(ctx, q, primarySpaceID)
		if err == nil && code != "" {
			input.TargetCountry = &code
		}
	}
}

// CreateContent creates a new content row, ensuring slug uniqueness within
// the platform. If the provided slug is empty, one is derived from the title.
// The content hash and read time are computed automatically from the body.
func (s *Service) CreateContent(ctx context.Context, input CreateContentInput) (gen.CreateContentRow, error) {
	// The insert, content_spaces, initial revision, and media-ref tracking
	// commit atomically — a mid-flow failure must not leave a partial row.
	// The nil-guard keeps bare Service{read, write} test doubles working.
	var content gen.CreateContentRow
	var err error
	if s.db != nil {
		err = db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
			var err error
			content, err = s.createContent(ctx, q, q, input)
			return err
		})
	} else {
		content, err = s.createContent(ctx, s.read, s.write, input)
	}
	if err != nil {
		return content, err
	}

	if content.ContentType == TypeReview {
		syncProductReviewStats(ctx, content.FieldValues)
	}

	// §64: record the content.created activity so badge/challenge triggers
	// (e.g. first_post) can fire. Fire-and-forget. The WithQueries variant
	// does not emit — it runs inside a caller's transaction, so the row is
	// not committed yet.
	s.emitActivity(ctx, input.AuthorID, wallet.ActivityKeyContentCreated, "content:"+content.ID.String(), map[string]interface{}{
		"content_type": string(input.ContentType),
	})

	// Unified-discussion spec: a row born published gets its canonical
	// discussion thread immediately — every content has a /thread page.
	if content.Status == StatusPublished && !input.SkipThreadAnchorMint {
		s.maybeMintThreadAnchor(ctx, content.ContentType, content.ID, content.AuthorID)

		// §127 A2: project the post into the author's mini-PDS repo. This
		// emit must stay post-commit — inside createContent it fires while
		// the caller's tx is still uncommitted, and the task would find no
		// row and permanently skip the projection.
		if content.Visibility == VisibilityPublic {
			s.emitAtprotoPublish(ctx, content.AuthorID, content.ID)
		}

		// §126 M2: fan the new post out to remote followers. The task
		// re-checks every eligibility gate at run time — a row that leaves
		// the federatable set before execution delivers Delete, not a
		// stale Create.
		worker.EnqueueFederationFanout(ctx, content.ID)

		// §97: a guide born published may auto-provision its pathway row.
		// field_values comes from the row, not a re-read — the caller's tx
		// may still be uncommitted.
		s.emitGuidePublish(ctx, content.ID, content.ContentType, content.GuideCategory, content.FieldValues)
	}

	return content, nil
}

// CreateContentWithQueries creates a content row using the provided *gen.Queries
// instance for both reads and writes. This is used by callers that need to
// include content creation inside a larger transaction (e.g. the comparison
// service's CreateComparison method, which must atomically create the content
// row plus its items and dimensions). Ref: §6.2 transaction boundary, BUG-001.
// Post-commit side effects (activity, thread anchor, atproto projection)
// fire only from CreateContent — a caller creating a published+public
// federatable row must emit its own atproto publish after its tx commits.
func (s *Service) CreateContentWithQueries(ctx context.Context, q *gen.Queries, input CreateContentInput) (gen.CreateContentRow, error) {
	return s.createContent(ctx, q, q, input)
}

// createContent is the shared implementation behind CreateContent and
// CreateContentWithQueries. It accepts separate read/write queries so the
// non-transactional path can use the reader/writer split while the
// transactional path uses a single queries instance for both.
func (s *Service) createContent(ctx context.Context, readQ, writeQ *gen.Queries, input CreateContentInput) (gen.CreateContentRow, error) {
	// Caller-supplied slugs are canonicalized exactly like title-derived
	// slugs — direct API writes cannot bypass the composer's lowercase,
	// charset, and length rules.
	slug := Slugify(input.Title)
	if strings.TrimSpace(input.Slug) != "" {
		slug = Slugify(input.Slug)
	}

	uniqueSlug, err := s.ensureUniqueSlugWithQueries(ctx, readQ, slug)
	if err != nil {
		return gen.CreateContentRow{}, fmt.Errorf("ensuring unique slug: %w", err)
	}

	fieldValues := input.FieldValues
	if fieldValues == nil {
		fieldValues = []byte("{}")
	}

	// §14/§29: a product review is editable in place; a second non-deleted
	// review by the same author for the same product is a conflict, not a new post.
	if input.ContentType == TypeReview {
		fieldValues = canonicalizeReviewFieldValues(fieldValues)
		input.FieldValues = fieldValues
		if err := ensureUniqueReviewProduct(ctx, readQ, input.AuthorID, reviewProductID(fieldValues), pgtype.UUID{}); err != nil {
			return gen.CreateContentRow{}, err
		}
	}

	// Default status and visibility to safe public-draft values. The HTTP
	// handler already does this, but non-HTTP callers (AI agent, imports,
	// bulk creation) can omit the fields and still satisfy the DB CHECK.
	if input.Status == "" {
		input.Status = StatusDraft
	}

	// Moderation-queue bypass: moderator callers (SkipStoryModeration) and
	// bot persona authors publish/schedule directly — persona posts are
	// staff-curated, not member submissions. The is_bot read only runs when
	// a publish/schedule status would otherwise be clamped.
	skipModeration := input.SkipStoryModeration
	if !skipModeration && (input.Status == StatusPublished || input.Status == StatusScheduled) {
		skipModeration = s.botAuthored(ctx, input.AuthorID)
	}

	// §79: story submissions always enter the moderation queue. Publish and
	// schedule requests through the generic contents pipeline clamp to
	// in_review — moderator approval paths publish directly.
	if input.ContentType == TypeStory && !skipModeration &&
		(input.Status == StatusPublished || input.Status == StatusScheduled) {
		input.Status = StatusInReview
	}

	// content.require_content_review gates every content type behind the
	// in_review moderation queue when enabled (Rule 3).
	if !skipModeration &&
		(input.Status == StatusPublished || input.Status == StatusScheduled) &&
		s.requireContentReview(ctx) {
		input.Status = StatusInReview
	}

	// §14: the review structured contract is a service invariant as well as
	// an HTTP contract — agent/import/internal callers must not be able to
	// write malformed complete reviews or publish incomplete ones.
	if input.ContentType == TypeReview {
		if err := validateReviewFieldValues(ctx, readQ, fieldValues, reviewStatusRequiresComplete(input.Status)); err != nil {
			return gen.CreateContentRow{}, err
		}
	}

	if input.Visibility == "" {
		input.Visibility = VisibilityPublic
	}

	// Stamp AI generation time when the caller marks a draft as AI-generated
	// but does not provide the generation timestamp (ADR-088 / §106).
	aiGeneratedAt := input.AIGeneratedAt
	if input.AIGenerated && !aiGeneratedAt.Valid {
		aiGeneratedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}

	// Validate status/visibility for non-HTTP callers (agent tools, imports,
	// domain services like comparison) that bypass handler-level validation.
	// Without this, a bad value surfaces as a raw contents_*_check violation
	// instead of a clean sentinel error.
	if !IsValidStatus(input.Status) {
		return gen.CreateContentRow{}, fmt.Errorf("%w: %q", ErrInvalidStatus, input.Status)
	}

	if !IsValidVisibility(input.Visibility) {
		return gen.CreateContentRow{}, fmt.Errorf("%w: %q", ErrInvalidVisibility, input.Visibility)
	}

	// §14: guide_category applies to guide rows only and must reference an
	// admin-configured category. An unknown slug would silently bypass the
	// category's required-field gate at publish time.
	if err := s.applyGuideCategoryInput(ctx, &input.GuideCategory, input.ContentType); err != nil {
		return gen.CreateContentRow{}, err
	}

	// §14 list amendment: item media references must resolve to live image
	// assets — a missing row otherwise renders a broken image slot.
	if input.ContentType == TypeList && len(fieldValues) > 0 {
		if err := s.validateListMediaRefs(ctx, fieldValues); err != nil {
			return gen.CreateContentRow{}, err
		}
	}

	// Render markdown body to HTML when no HTML form is supplied.
	// The frontend detail pages render body_html, so a missing value
	// would show unformatted plain text (Section 14 / §15).
	bodyHTML := SanitizeHTML(input.BodyHtml)
	if bodyHTML == "" && strings.TrimSpace(input.Body) != "" {
		bodyHTML = SanitizeHTML(RenderBodyHTML(input.Body))
	}

	// §79: drafts may be incomplete, but a story cannot enter moderation or
	// go live without its narrative body. This check runs after the
	// publish-to-in_review clamp so author submissions are covered too.
	if input.ContentType == TypeStory &&
		(input.Status == StatusInReview || input.Status == StatusPublished || input.Status == StatusScheduled) &&
		strings.TrimSpace(input.Body) == "" {
		return gen.CreateContentRow{}, ErrBodyTooShort
	}

	// Compute content hash from body if not provided.
	// Skip hashing for empty bodies — the unique index has
	// `WHERE content_hash IS NULL`, so NULL hashes don't collide.
	// Without this, every empty-body draft gets the same hash and
	// the autosave's first fire (before the user types body content)
	// hits a 409 duplicate_content (Rule 12 / §41).
	//
	// For video posts, append the video_source_id so the same body text
	// with different sources does not collide (§106).
	contentHash := input.ContentHash
	if contentHash == nil && strings.TrimSpace(stripMarkdown(input.Body)) != "" {
		var h string
		if input.ContentType == TypeVideo && input.VideoSourceID.Valid {
			h = ComputeContentHashWithDistinguisher(input.Body, input.VideoSourceID.String())
		} else {
			h = ComputeContentHash(input.Body)
		}

		contentHash = &h
	}

	// Published or scheduled content must have a primary space. A provided
	// SpaceID / GeoSpaceID will be written as the primary content_space
	// immediately after the contents row is inserted (BUG-007).
	if (input.Status == StatusPublished || input.Status == StatusScheduled) &&
		!input.SpaceID.Valid && !input.GeoSpaceID.Valid {
		return gen.CreateContentRow{}, ErrMissingPrimarySpace
	}

	// Post-as-org (ADR-062): attributing to an org requires the author be an
	// owner/admin/editor of it. author_id remains the human, always.
	if input.OrganizationID.Valid {
		role, err := readQ.GetOrganizationMemberRole(ctx, gen.GetOrganizationMemberRoleParams{
			OrganizationID: input.OrganizationID,
			UserID:         input.AuthorID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return gen.CreateContentRow{}, ErrOrgPostForbidden
			}

			return gen.CreateContentRow{}, fmt.Errorf("checking org membership: %w", err)
		}

		if !isOrgPostRole(role) {
			return gen.CreateContentRow{}, ErrOrgPostForbidden
		}
	}

	// Journey-aware recommendations: infer source/target countries from the
	// content's own field_values and the primary space when not explicitly
	// set. The author's profile is never a source — authors can write about
	// destinations unrelated to their own journey.
	s.inferJourneyMetadataForCreate(ctx, readQ, &input)

	// §79: the Journey tab and story_fields inputs are equivalent entry
	// points. Store the canonical structured projection so validation,
	// reopening the composer, and story_meta all read the same value.
	if input.ContentType == TypeStory {
		input.SourceCountry, input.TargetCountry = effectiveStoryJourney(fieldValues, input.SourceCountry, input.TargetCountry)
		fieldValues = mergeStoryJourneyFieldValues(fieldValues, input.SourceCountry, input.TargetCountry)
		input.FieldValues = fieldValues
		if err := validateStoryRelocationYear(fieldValues); err != nil {
			return gen.CreateContentRow{}, err
		}
		if input.Status == StatusPublished || input.Status == StatusScheduled {
			projectionFields, _, _, err := storyPublicationProjection(input.ContentType, fieldValues, input.SourceCountry, input.TargetCountry)
			if err != nil {
				return gen.CreateContentRow{}, err
			}
			if err := s.validateRequiredFields(ctx, input.ContentType, input.GuideCategory, projectionFields); err != nil {
				return gen.CreateContentRow{}, err
			}
		}
	}

	// §79: when the caller did not pick a space, file the story into its
	// destination country space (same behaviour as POST /stories).
	if input.ContentType == TypeStory && !input.GeoSpaceID.Valid && !input.SpaceID.Valid {
		if input.TargetCountry != nil {
			if code := literals.ToCountryCode(*input.TargetCountry); code != "" {
				if sp, err := readQ.GetCountrySpaceIDByGeoCode(ctx, &code); err == nil {
					input.GeoSpaceID = sp
				}
			}
		}
	}

	// Same substance derivation as the update paths — a thin born row
	// starts noindex instead of waiting for its first edit to flip it.
	if d := s.deriveSeoIndexable(ctx, input.ContentType, input.Status, input.Visibility, input.Body); d != nil {
		// A deliberate false at birth is distinguishable from the default:
		// creates default seo_indexable to true, so a false input always
		// means the author toggled it off — respect the divergence and
		// stamp the sticky marker so later derivation respects it too.
		// True is ambiguous (default OR deliberate) and therefore cannot
		// override the derivation — a deliberate index-this-thin-row is a
		// create-then-edit away. The asymmetry is inherent to the boolean
		// contract; the update path's delta detection has no such luxury.
		if !input.SeoIndexable && *d {
			// Both writes: the local fieldValues (copied at function head
			// and fed to the INSERT params) and input.FieldValues must not
			// drift — the story-journey merge above already depends on
			// that invariant.
			fieldValues = mergeSeoManualLock(input.FieldValues, true)
			input.FieldValues = fieldValues
		} else {
			input.SeoIndexable = *d
		}
	}

	content, err := writeQ.CreateContent(ctx, gen.CreateContentParams{
		AuthorID:        input.AuthorID,
		OrganizationID:  input.OrganizationID,
		SpaceID:         input.SpaceID,
		ContentType:     input.ContentType,
		Title:           input.Title,
		Slug:            uniqueSlug,
		Body:            input.Body,
		BodyHtml:        bodyHTML,
		FieldValues:     fieldValues,
		ContentHash:     contentHash,
		GeoSpaceID:      input.GeoSpaceID,
		HeaderImageID:   input.HeaderImageID,
		FeaturedImageID: input.FeaturedImageID,
		VideoSourceID:   input.VideoSourceID,
		CanonicalUrl:    input.CanonicalUrl,
		MetaTitle:       input.MetaTitle,
		MetaDescription: input.MetaDescription,
		OgImageUrl:      input.OgImageUrl,
		SeoIndexable:    input.SeoIndexable,
		Status:          input.Status,
		Visibility:      input.Visibility,
		ReadTimeMinutes: ComputeReadTime(input.Body),
		PublishAt:       input.PublishAt,
		// Rows born published get their stamp here — UpdateContentStatus only
		// fires on transitions, so without this the row's published_at stays
		// NULL forever (anchor-minted threads, imports).
		PublishedAt: pgtype.Timestamptz{
			Time:  time.Now(),
			Valid: input.Status == StatusPublished,
		},
		GuideCategory:   input.GuideCategory,
		JourneyStage:    input.JourneyStage,
		VisaRoute:       input.VisaRoute,
		SourceCountry:   input.SourceCountry,
		TargetCountry:   input.TargetCountry,
		AiGenerated:     input.AIGenerated,
		AiModel:         input.AIModel,
		AiGeneratedAt:   aiGeneratedAt,
		IntelSourceID:   input.IntelSourceID,
		IntelRecordID:   input.IntelRecordID,
		StudioJobID:     input.StudioJobID,
		CreatedByUserID: input.CreatedByUserID,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if isDuplicateReviewViolation(err) {
				return gen.CreateContentRow{}, ErrDuplicateReview
			}
			return gen.CreateContentRow{}, ErrDuplicateContent
		}

		return gen.CreateContentRow{}, fmt.Errorf("creating content: %w", err)
	}

	// §30: every comparison content row must carry its JCE metadata row in
	// the same transaction. Detailed is the safe default for rows authored
	// through the generic contents pipeline (the publishable composer);
	// quick comparisons are created only by JCE and pass DepthQuick explicitly.
	if input.ContentType == TypeComparison {
		depth := input.ComparisonDepth
		if depth == "" {
			depth = "detailed"
		}
		if depth != "quick" && depth != "detailed" {
			return gen.CreateContentRow{}, fmt.Errorf("invalid comparison depth: %s", depth)
		}
		config := input.ComparisonConfig
		if len(config) == 0 {
			config = []byte("{}")
		}
		if err := writeQ.InsertComparisonContentMetadata(ctx, gen.InsertComparisonContentMetadataParams{
			ContentID:      content.ID,
			Depth:          depth,
			PromotedFromID: input.ComparisonPromotedFromID,
			PromotedAt:     input.ComparisonPromotedAt,
			Config:         config,
		}); err != nil {
			return gen.CreateContentRow{}, fmt.Errorf("inserting comparison metadata: %w", err)
		}
	}

	// Create the initial content_space row for the primary space (Section 14).
	// This keeps content_spaces authoritative and ensures list-by-space and
	// fan-out queries work regardless of the legacy contents.space_id column.
	if input.SpaceID.Valid || input.GeoSpaceID.Valid {
		primarySpaceID := input.SpaceID
		if !primarySpaceID.Valid {
			primarySpaceID = input.GeoSpaceID
		}

		if err := writeQ.AddContentSpace(ctx, gen.AddContentSpaceParams{
			ContentID: content.ID,
			SpaceID:   primarySpaceID,
			IsPrimary: true,
		}); err != nil {
			return gen.CreateContentRow{}, fmt.Errorf("adding primary content_space: %w", err)
		}

		if err := writeQ.SetContentSpaceID(ctx, gen.SetContentSpaceIDParams{
			ContentID: content.ID,
			SpaceID:   primarySpaceID,
		}); err != nil {
			return gen.CreateContentRow{}, fmt.Errorf("setting primary content space: %w", err)
		}
	}

	// Create the initial revision.
	if _, err := writeQ.CreateContentRevision(ctx, gen.CreateContentRevisionParams{
		ContentID:   content.ID,
		FieldValues: fieldValues,
		Title:       input.Title,
		Body:        input.Body,
		BodyHtml:    input.BodyHtml,
		EditedBy:    input.AuthorID,
	}); err != nil {
		return gen.CreateContentRow{}, fmt.Errorf("creating initial revision: %w", err)
	}

	// §14: register every media reference this row carries so deletes can
	// report "in use" — cover columns, list item slots, body embeds, and
	// media-typed custom field values.
	if err := SyncMediaRefs(ctx, readQ, writeQ, content.ID, MediaRefSource{
		ContentType:     input.ContentType,
		GuideCategory:   input.GuideCategory,
		FieldValues:     fieldValues,
		Body:            input.Body,
		BodyHTML:        bodyHTML,
		OgImageURL:      derefString(input.OgImageUrl),
		HeaderImageID:   input.HeaderImageID,
		FeaturedImageID: input.FeaturedImageID,
	}); err != nil {
		return gen.CreateContentRow{}, fmt.Errorf("syncing media fields: %w", err)
	}

	// §79: keep the story_meta companion row in sync for stories written
	// through the generic contents pipeline. A row born live must project
	// atomically; drafts may remain incomplete and retry on a later edit.
	if input.ContentType == TypeStory {
		if content.Status == StatusPublished || content.Status == StatusScheduled {
			if err := s.syncStoryMeta(ctx, writeQ, content.ID, input.SourceCountry, input.TargetCountry, fieldValues); err != nil {
				return gen.CreateContentRow{}, err
			}
		} else {
			s.syncStoryMetaBestEffort(ctx, writeQ, content.ID, input.SourceCountry, input.TargetCountry, fieldValues)
		}
	}

	s.emitWebhook(ctx, "content.created", map[string]any{
		"content_id": content.ID,
		"slug":       content.Slug,
		"title":      content.Title,
		"author_id":  content.AuthorID,
	})

	// When content is created directly as published (bypassing the dedicated
	// POST /content/{id}/publish flow), also emit the content.published
	// webhook — subscribers to content.published (e.g. RSS, notifications)
	// would otherwise miss this content. The content_scores row and affiliate
	// scan are handled by the CreateContent handler (§32, §55).
	// (The atproto emit deliberately lives in CreateContent post-commit —
	// enqueuing from inside this shared impl races the caller's tx.)
	if content.Status == StatusPublished {
		s.emitWebhook(ctx, "content.published", map[string]any{
			"content_id": content.ID,
			"slug":       content.Slug,
			"title":      content.Title,
			"actor_id":   content.AuthorID,
		})
		s.purgeEdgeContent(ctx, content.ID, content.ContentType, content.Slug)
	}

	return content, nil
}

// GetContent returns the content with the given ID, scoped to the platform.
func (s *Service) GetContent(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	content, err := s.read.GetContentByID(ctx,
		id,
	)
	if err != nil {
		return gen.GetContentByIDRow{}, fmt.Errorf("getting content: %w", err)
	}

	return content, nil
}

// GetContentStrong returns the same row read through the writer pool.
// Verification paths (publishing.verify) need read-your-writes consistency:
// once a read replica backs s.read, a verify that lands before replication
// catches up would report a freshly written or freshly deleted row
// incorrectly — the publish-then-verify contract cannot tolerate that.
func (s *Service) GetContentStrong(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error) {
	content, err := s.write.GetContentByID(ctx,
		id,
	)
	if err != nil {
		return gen.GetContentByIDRow{}, fmt.Errorf("getting content: %w", err)
	}

	return content, nil
}

// GetContentByStudioJob looks up the draft a generation execution already
// produced for a studio job (ADR-076 final hardening — draft adoption). A
// re-claiming execution calls this before regenerating: when a prior
// attempt crashed after the atomic CreateContent commit but before marking
// the job, the row is adoptable — complete by construction — and the
// pipeline resumes at post-processing instead of duplicating provider
// spend. Returns pgx.ErrNoRows when no draft exists (the normal case).
func (s *Service) GetContentByStudioJob(ctx context.Context, studioJobID pgtype.UUID) (gen.GetContentByStudioJobRow, error) {
	row, err := s.read.GetContentByStudioJob(ctx, studioJobID)
	if err != nil {
		return gen.GetContentByStudioJobRow{}, err
	}

	return row, nil
}

// IsContentDeleted reports whether the row exists and is soft-deleted.
// GetContentByID filters deleted_at, so callers needing to distinguish
// "missing" (404) from "already deleted" (idempotent success) probe here.
// Returns the underlying error — pgx.ErrNoRows when no such row exists.
func (s *Service) IsContentDeleted(ctx context.Context, id pgtype.UUID) (bool, error) {
	deletedAt, err := s.read.GetContentDeletedAt(ctx, id)
	if err != nil {
		return false, fmt.Errorf("checking content deleted state: %w", err)
	}

	return deletedAt.Valid, nil
}

// AdminContentDetail is the §22 admin content detail payload: the full
// joined content row plus its moderation-history projection (reports and
// resolutions, admin audit actions, appeals and resolutions, editorial/AI
// reviews, and the auto-hide event).
type AdminContentDetail struct {
	gen.AdminGetContentRow
	ModerationHistory []gen.AdminListContentModerationHistoryRow `json:"moderation_history"`
}

// GetAdminContent returns the admin detail view of a single content row —
// full contents columns plus author/space joins, is_featured, the open
// report count, and the §22 moderation-history projection. Includes
// soft-deleted rows so removed content stays viewable (and restorable) in
// the admin panel.
func (s *Service) GetAdminContent(ctx context.Context, id pgtype.UUID) (AdminContentDetail, error) {
	content, err := s.read.AdminGetContent(ctx, id)
	if err != nil {
		return AdminContentDetail{}, fmt.Errorf("getting admin content: %w", err)
	}

	// History is a read-side projection: a transient failure must not take
	// the whole detail view down — log and return the content with an empty
	// timeline instead.
	history, err := s.read.AdminListContentModerationHistory(ctx, id)
	if err != nil {
		slog.Warn("admin content: moderation history failed", "content_id", id.String(), "error", err)
	}
	if history == nil {
		history = []gen.AdminListContentModerationHistoryRow{}
	}

	return AdminContentDetail{AdminGetContentRow: content, ModerationHistory: history}, nil
}

// botAuthored reports whether the effective author is a bot persona account
// (users.is_bot). Persona-authored content is staff-curated and bypasses the
// member-facing review queue — posts publish/schedule directly instead of
// being clamped to in_review.
func (s *Service) botAuthored(ctx context.Context, authorID pgtype.UUID) bool {
	if !authorID.Valid {
		return false
	}
	bot, err := s.read.GetUserIsBot(ctx, authorID)
	return err == nil && bot
}

// IsBotUser reports whether the given user is a bot backing account
// (users.is_bot = true). The author-override paths use it to restrict
// content.assign_author to bot personas — authorship as a real user goes
// through admin impersonation instead (SEC-002).
func (s *Service) IsBotUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	return s.read.GetUserIsBot(ctx, userID)
}

// IsActivePersonaUser reports whether the user backs an active ai_personas
// row. The delegated-actor resolver uses this lifecycle check so paused or
// retired personas cannot be driven directly by user id (§68).
func (s *Service) IsActivePersonaUser(ctx context.Context, userID pgtype.UUID) (bool, error) {
	row, err := s.read.GetAIPersonaByUserID(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return row.Status == "active", nil
}

// DB exposes the database pools for fire-and-forget audit writes
// (personas.AuditAttribution) — same accessor pattern as personas.Store.DB.
func (s *Service) DB() *db.DB { return s.db }

// UserGeoSpaceID returns the user's current_geo_space_id — used to default
// content geo when a delegated persona authors content without an explicit
// geo_space_id (delegated-authorship spec: persona geo is the default
// activity location).
func (s *Service) UserGeoSpaceID(ctx context.Context, userID pgtype.UUID) (pgtype.UUID, error) {
	row, err := s.read.GetUserCurrentGeoSpace(ctx, userID)
	if err != nil {
		return pgtype.UUID{}, err
	}
	return row.CurrentGeoSpaceID, nil
}

// WriteContentAudit records an admin audit_logs entry for a moderation
// action on content — feeds the §22 audit trail and surfaces in the
// moderation-history projection (target_type 'content'). Callers treat the
// returned error as best-effort (log, don't fail the request).
func (s *Service) WriteContentAudit(ctx context.Context, actor pgtype.UUID, actionType string, contentID pgtype.UUID, metadata map[string]any) error {
	targetType := "content"
	meta, _ := json.Marshal(metadata)
	_, err := s.write.CreateAuditLog(ctx, gen.CreateAuditLogParams{
		ActorUserID: actor,
		ActionType:  actionType,
		TargetType:  &targetType,
		TargetID:    contentID,
		Metadata:    meta,
	})
	return err
}

// GetContentBySlug returns the content matching the given slug, scoped to
// the platform.
func (s *Service) GetContentBySlug(ctx context.Context, slug string) (gen.GetContentBySlugRow, error) {
	content, err := s.read.GetContentBySlug(ctx,
		slug,
	)
	if err != nil {
		return gen.GetContentBySlugRow{}, fmt.Errorf("getting content by slug: %w", err)
	}

	return content, nil
}

// GetContentDetailBySlug returns the enriched single-content row used by the
// public /content/{slug} reading page: author name/username/avatar, space
// name/slug, tag slugs, featured + header image storage refs, and blog_series
// navigation. Mirrors the blog package's GetBlogPostDetail for non-blog
// content types (guide, page, comparison, discussion, …).
func (s *Service) GetContentDetailBySlug(ctx context.Context, slug string) (gen.GetContentDetailBySlugRow, error) {
	content, err := s.read.GetContentDetailBySlug(ctx,
		slug,
	)
	if err != nil {
		return gen.GetContentDetailBySlugRow{}, fmt.Errorf("getting content detail by slug: %w", err)
	}

	return content, nil
}

// GetContentDetailBySlugAndType returns the enriched single-content row for the
// public /post/{content_type}/{slug} social page. Disambiguates by content_type.
func (s *Service) GetContentDetailBySlugAndType(ctx context.Context, contentType, slug string) (gen.GetContentDetailBySlugAndTypeRow, error) {
	content, err := s.read.GetContentDetailBySlugAndType(ctx, gen.GetContentDetailBySlugAndTypeParams{
		ContentType: contentType,
		Slug:        slug,
	})
	if err != nil {
		return gen.GetContentDetailBySlugAndTypeRow{}, fmt.Errorf("getting content detail by slug and type: %w", err)
	}

	return content, nil
}

// ListContents returns a page of content for the given platform, newest first.
// Pass a zero-value CursorCreatedAt for the first page. When q is non-empty,
// results are filtered by case-insensitive match on title, slug, or body.
// Visibility is gated by the supplied filter.
func (s *Service) ListContents(ctx context.Context, q string, cursor pgtype.Timestamptz, cursorID pgtype.UUID, limit int32, filter visibility.VisibilityFilter) ([]gen.ListContentsRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.ListContents(ctx, gen.ListContentsParams{
		Q:                 q,
		CursorCreatedAt:   cursor,
		CursorID:          cursorID,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing contents: %w", err)
	}

	return contents, nil
}

// SearchContents uses Meilisearch to find content matching the query, then
// fetches the full rows (with JOINed author/space names) from PostgreSQL by ID.
// Returns the same column set as ListContents but with Meilisearch-grade
// full-text search (typo tolerance, relevance ranking) instead of ILIKE.
// Call this when a ContentSearcher is wired and q is non-empty.
func (s *Service) SearchContents(ctx context.Context, q string, limit int32, filter visibility.VisibilityFilter) ([]gen.ListContentsByIDsRow, error) {
	if s.searcher == nil {
		return nil, errors.New("no content searcher configured")
	}

	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	ids, err := s.searcher.SearchContentIDs(ctx, q, int(limit))
	if err != nil {
		return nil, fmt.Errorf("searching content via Meilisearch: %w", err)
	}

	if len(ids) == 0 {
		return []gen.ListContentsByIDsRow{}, nil
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	return s.read.ListContentsByIDs(ctx, gen.ListContentsByIDsParams{
		Ids:               ids,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
}

// ListFeaturedContentsByType returns rows from the generic content_featured
// junction (Section 14 — generic featured list powering the Featured tabs
// on /guides, /stories, /forum). contentType ” means all types.
func (s *Service) ListFeaturedContentsByType(ctx context.Context, contentType string, offset, limit int32, filter visibility.VisibilityFilter) ([]gen.ListFeaturedContentsByTypeRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	rows, err := s.read.ListFeaturedContentsByType(ctx, gen.ListFeaturedContentsByTypeParams{
		ContentType:       contentType,
		PageOffset:        offset,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing featured contents: %w", err)
	}

	return rows, nil
}

// FeatureContent adds a content row to the shared content_featured junction
// (Section 14 — generic featuring; gated by the content.feature node).
func (s *Service) FeatureContent(ctx context.Context, contentID pgtype.UUID, order int32, until pgtype.Timestamptz) (gen.ContentFeatured, error) {
	return s.write.FeatureContent(ctx, gen.FeatureContentParams{
		ContentID:     contentID,
		FeaturedOrder: order,
		FeaturedUntil: until,
	})
}

// UnfeatureContent removes a content row from content_featured.
func (s *Service) UnfeatureContent(ctx context.Context, contentID pgtype.UUID) error {
	return s.write.UnfeatureContent(ctx,

		contentID,
	)
}

// ListContentsByType returns a page of content filtered by content_type and
// optional guide_category. Composite cursor (created_at, id) prevents pages
// with identical timestamps from being skipped. sort='popular' orders by
// view_count and paginates via offset (cursor pagination only applies to the
// default created_at order); sort='roadmap' ranks by the visitor's journey
// signals (stage > destination > visa > origin) then canonical §87 stage
// order — empty signals degrade to plain stage order.
func (s *Service) ListContentsByType(ctx context.Context, contentType, guideCategory string, cursor pgtype.Timestamptz, cursorID pgtype.UUID, offset, limit int32, sort string, vctx visitor.VisitorContext, filter visibility.VisibilityFilter) ([]gen.ListContentsByTypeRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.ListContentsByType(ctx, gen.ListContentsByTypeParams{
		ContentType:       contentType,
		GuideCategory:     guideCategory,
		CursorCreatedAt:   cursor,
		CursorID:          cursorID,
		Sort:              sort,
		VStage:            vctx.JourneyStage,
		VDest:             vctx.DestinationCountry,
		VVisa:             vctx.VisaRoute,
		VOrigin:           vctx.OriginCountry,
		PageOffset:        offset,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing contents by type: %w", err)
	}

	return contents, nil
}

// ListContentsBySpace returns a page of content filtered by space_id.
// Visibility is gated by the supplied filter. An empty contentTypes lists
// all types; a non-empty slice restricts to those content_types (the space
// hub's Blog/Stories/Guides/Discussions tabs — §05 hub-redesign
// amendment; the Discussions tab passes forum_thread+discussion).
func (s *Service) ListContentsBySpace(ctx context.Context, spaceID pgtype.UUID, cursor pgtype.Timestamptz, cursorID pgtype.UUID, limit int32, contentTypes []string, filter visibility.VisibilityFilter) ([]gen.ListContentsBySpaceRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.ListContentsBySpace(ctx, gen.ListContentsBySpaceParams{
		SpaceID:           spaceID,
		ContentTypes:      contentTypes,
		CursorCreatedAt:   cursor,
		CursorID:          cursorID,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing contents by space: %w", err)
	}

	return contents, nil
}

// CountContentsBySpace returns the total number of contents in a space
// visible under the supplied filter (and matching contentTypes when set) —
// backs meta.total on GET /spaces/{slug}/content so hub type tabs can show
// real counts without paginating.
func (s *Service) CountContentsBySpace(ctx context.Context, spaceID pgtype.UUID, contentTypes []string, filter visibility.VisibilityFilter) (int64, error) {
	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	total, err := s.read.CountContentsBySpace(ctx, gen.CountContentsBySpaceParams{
		SpaceID:           spaceID,
		ContentTypes:      contentTypes,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return 0, fmt.Errorf("counting contents by space: %w", err)
	}

	return total, nil
}

// SearchContentsBySpace returns content within a space whose title matches the
// query (case-insensitive substring). Used by the space search tab
// (GET /spaces/{slug}/content?q=...). Offset-paginated.
// Visibility is gated by the supplied filter.
func (s *Service) SearchContentsBySpace(ctx context.Context, spaceID pgtype.UUID, query string, limit, offset int32, filter visibility.VisibilityFilter) ([]gen.SearchContentsBySpaceRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	if offset < 0 {
		offset = 0
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.SearchContentsBySpace(ctx, gen.SearchContentsBySpaceParams{
		SpaceID:           spaceID,
		Query:             &query,
		PageLimit:         limit,
		PageOffset:        offset,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("searching contents by space: %w", err)
	}

	return contents, nil
}

// SearchContentsByTypeAndSpace returns content of a specific type within a
// space whose title matches the query. Used by the JCE picker when a content
// leaf is scoped to a geo or entity space. Offset-paginated.
func (s *Service) SearchContentsByTypeAndSpace(ctx context.Context, spaceID pgtype.UUID, contentType, query string, limit, offset int32, filter visibility.VisibilityFilter) ([]gen.SearchContentsByTypeAndSpaceRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	if offset < 0 {
		offset = 0
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.SearchContentsByTypeAndSpace(ctx, gen.SearchContentsByTypeAndSpaceParams{
		SpaceID:           spaceID,
		ContentType:       contentType,
		Query:             &query,
		PageLimit:         limit,
		PageOffset:        offset,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("searching contents by type and space: %w", err)
	}

	return contents, nil
}

// UpdateContentInput holds the parameters for updating an existing content row.
type UpdateContentInput struct {
	// AuthorID reassigns contents.author_id (content.assign_author paths —
	// the caller validates permission and that the target is a bot persona).
	// An invalid UUID preserves the stored author.
	AuthorID        pgtype.UUID
	Title           string
	Slug            string
	Body            string
	BodyHtml        string //nolint:revive // matches sqlc-generated field name
	FieldValues     []byte
	ContentHash     *string
	SpaceID         pgtype.UUID
	GeoSpaceID      pgtype.UUID
	HeaderImageID   pgtype.UUID
	FeaturedImageID pgtype.UUID
	VideoSourceID   pgtype.UUID
	CanonicalUrl    *string //nolint:revive // matches sqlc-generated field name
	MetaTitle       *string
	MetaDescription *string
	OgImageUrl      *string //nolint:revive // matches sqlc-generated field name
	SeoIndexable    *bool
	// FederateOptOut is *bool like the other toggle columns: omitted
	// preserves the stored flag, non-nil writes it (§127 A4).
	FederateOptOut *bool
	Status         string
	Visibility     string
	PublishAt      pgtype.Timestamptz
	// ClearPublishAt NULLs publish_at. An invalid PublishAt means "keep the
	// stored schedule" — publish_at is otherwise managed by ScheduleContent
	// and the PATCH publish_at field.
	ClearPublishAt bool
	// IsLocked/IsPinned are *bool so a PATCH that omits them preserves the
	// stored flags; non-nil writes the value (including explicit false).
	IsLocked       *bool
	IsPinned       *bool
	OrganizationID pgtype.UUID
	// ClearOrganizationID NULLs organization_id ("post as yourself"). An
	// invalid UUID alone now means "keep the stored attribution".
	ClearOrganizationID bool
	// ClearFeaturedImageID/ClearHeaderImageID NULL the image columns when
	// set. An invalid UUID alone now means "keep the stored image".
	ClearFeaturedImageID bool
	ClearHeaderImageID   bool
	// ExpectedUpdatedAt is the optimistic-lock precondition (U1): when valid,
	// the update only proceeds if the stored updated_at still equals it. A
	// mismatch returns ErrStaleWrite so the composer can reload-merge instead
	// of silently overwriting a concurrent edit.
	ExpectedUpdatedAt pgtype.Timestamptz
	// ClearCanonicalUrl/ClearMetaTitle/ClearMetaDescription/ClearOgImageUrl
	// write NULL to the nullable SEO columns. A nil *string alone now means
	// "keep the stored value" — these flags restore the explicit JSON null
	// clear semantics.
	ClearCanonicalUrl    bool
	ClearMetaTitle       bool
	ClearMetaDescription bool
	ClearOgImageUrl      bool
	GuideCategory        *string
	// ClearGuideCategory writes NULL to guide_category — restores the
	// "uncategorized" state a JSON null or empty string requests (§14).
	ClearGuideCategory bool
	AIGeneratedAt      pgtype.Timestamptz
	AIModel            *string
	// BypassSpaceCheck lets admins update the primary space without the
	// per-space membership/permission gate.
	BypassSpaceCheck bool
	// SkipThreadAnchorMint suppresses the publish-seam thread mint — used by
	// the legacy tool-anchor conversion, where the pre-existing tool thread
	// becomes the guide's thread and a freshly minted shell would only have
	// to be deleted again.
	SkipThreadAnchorMint bool
	// SkipStoryModeration lets moderator callers publish/schedule stories
	// directly instead of re-entering the §79 in_review queue.
	SkipStoryModeration bool
	// Journey-aware recommendation metadata.
	JourneyStage  *string
	VisaRoute     *string
	SourceCountry *string
	TargetCountry *string
	// Source provenance for promoted/ingested content (v1 sources directory).
	IntelSourceID pgtype.UUID
	IntelRecordID pgtype.UUID
}

// inferJourneyMetadataForUpdate fills in source/target country for an existing
// content row when the update leaves them unset. It uses only the content's
// own geo signals: field_values country keys (the caller's payload when sent,
// else the stored values), then the primary space's geo_code. The author's
// profile is never used — an author can write about other destinations.
func (s *Service) inferJourneyMetadataForUpdate(ctx context.Context, q *gen.Queries, existing gen.GetContentByIDRow, input *UpdateContentInput) {
	normalizeJourneyFields(&input.JourneyStage, &input.VisaRoute, &input.SourceCountry, &input.TargetCountry)

	fieldValues := input.FieldValues
	if len(fieldValues) == 0 {
		fieldValues = existing.FieldValues
	}

	src, dst := contentGeoFromFieldValues(fieldValues)
	// Only a nil pointer means "absent" — a non-nil empty string is an
	// explicit clear (§79 standalone edit contract) and must not be
	// re-filled from the stored projection.
	if input.SourceCountry == nil && src != "" {
		input.SourceCountry = &src
	}

	if input.TargetCountry == nil && dst != "" {
		input.TargetCountry = &dst
	}

	// §79: a story's origin/destination are explicit structured fields —
	// never infer the destination from the posting space, or a story filed
	// into an unrelated space surfaces on the wall under the wrong country.
	if existing.ContentType == TypeStory {
		return
	}

	primarySpaceID := input.GeoSpaceID
	if !primarySpaceID.Valid {
		primarySpaceID = input.SpaceID
	}

	if !primarySpaceID.Valid {
		primarySpaceID = existing.GeoSpaceID
	}

	if !primarySpaceID.Valid {
		primarySpaceID = existing.SpaceID
	}

	if (input.TargetCountry == nil || *input.TargetCountry == "") && primarySpaceID.Valid {
		code, err := resolveSpaceCountryCode(ctx, q, primarySpaceID)
		if err == nil && code != "" {
			input.TargetCountry = &code
		}
	}
}

// UpdateContent updates an existing content row, recording a revision and
// tracking slug changes in slug_history. The old slug is preserved for
// 301 redirects.
func (s *Service) UpdateContent(ctx context.Context, id, editedBy pgtype.UUID, input UpdateContentInput, bypassEditWindow bool) (gen.UpdateContentRow, error) {
	// Pre-state read off Writer — the wasPublic/isPublic decision below
	// (webhooks, atproto emit) must see committed truth; a lagged replica
	// could report a just-published row as draft and skip the emit.
	existing, err := s.write.GetContentByID(ctx,
		id,
	)
	if err != nil {
		return gen.UpdateContentRow{}, fmt.Errorf("getting existing content for update: %w", err)
	}

	// U1 optimistic lock: when the caller supplies expected_updated_at,
	// reject the write if the row moved since the editor loaded it.
	if input.ExpectedUpdatedAt.Valid && existing.UpdatedAt.Valid &&
		!input.ExpectedUpdatedAt.Time.Equal(existing.UpdatedAt.Time) {
		return gen.UpdateContentRow{}, errpkg.ErrStaleWrite
	}

	// Edit-window enforcement (BL-008 / Section 49): the original author may
	// only edit within `content.edit_window_minutes` of creation. Moderators
	// and admins editing someone else's post bypass this check because they
	// are not the author. Super admins bypass even on their own content.
	// A zero/missing created_at is treated as "no limit".
	// The window only applies to published posts (BUG-CE-008) — drafts and
	// scheduled content are in-progress work and must stay editable.
	if !bypassEditWindow && existing.Status == StatusPublished &&
		existing.AuthorID.Valid && existing.CreatedAt.Valid &&
		(existing.AuthorID.Bytes == editedBy.Bytes || existing.CreatedByUserID.Bytes == editedBy.Bytes) {
		windowMinutes := defaultEditWindowMinutes
		if s.settings != nil {
			windowMinutes = s.settings.GetIntOr(ctx, "content.edit_window_minutes", defaultEditWindowMinutes)
		}

		if windowMinutes > 0 {
			deadline := existing.CreatedAt.Time.Add(time.Duration(windowMinutes) * time.Minute)
			if time.Now().After(deadline) {
				return gen.UpdateContentRow{}, ErrEditWindowExpired
			}
		}
	}

	// Preserve omitted top-level scalar fields; an empty value means "no
	// change" for partial updates from both the REST API and agent tools.
	if input.Title == "" {
		input.Title = existing.Title
	}

	if input.Status == "" {
		input.Status = existing.Status
	}

	// Moderation-queue bypass (same rule as create): moderator callers and
	// bot persona authors publish/schedule directly. The effective author is
	// the override when set, else the stored author — a human editing a
	// bot-authored post keeps the bot's queue exemption, and a human-authored
	// post re-attributed to a bot gains it.
	skipModeration := input.SkipStoryModeration
	if !skipModeration && (input.Status == StatusPublished || input.Status == StatusScheduled) {
		effectiveAuthor := input.AuthorID
		if !effectiveAuthor.Valid {
			effectiveAuthor = existing.AuthorID
		}
		skipModeration = s.botAuthored(ctx, effectiveAuthor)
	}

	// §79: stories always re-enter the moderation queue on publish/schedule —
	// author-facing status writes clamp to in_review (same as create).
	if existing.ContentType == TypeStory && !skipModeration &&
		(input.Status == StatusPublished || input.Status == StatusScheduled) {
		input.Status = StatusInReview
	}

	// content.require_content_review gates every content type behind the
	// in_review moderation queue when enabled (Rule 3), same as create.
	if !skipModeration &&
		(input.Status == StatusPublished || input.Status == StatusScheduled) &&
		s.requireContentReview(ctx) {
		input.Status = StatusInReview
	}

	if input.Visibility == "" {
		input.Visibility = existing.Visibility
	}

	// Same guard as createContent: reject invalid status/visibility from
	// non-HTTP callers before the UPDATE hits the DB CHECK constraint.
	if !IsValidStatus(input.Status) {
		return gen.UpdateContentRow{}, fmt.Errorf("%w: %q", ErrInvalidStatus, input.Status)
	}

	if !IsValidVisibility(input.Visibility) {
		return gen.UpdateContentRow{}, fmt.Errorf("%w: %q", ErrInvalidVisibility, input.Visibility)
	}

	// §14: guide_category applies to guide rows only and must reference an
	// admin-configured category. An empty string is an explicit clear, same
	// as a JSON null (ClearGuideCategory).
	if input.GuideCategory != nil && strings.TrimSpace(*input.GuideCategory) == "" {
		input.GuideCategory = nil
		input.ClearGuideCategory = true
	}

	if input.ClearGuideCategory {
		input.GuideCategory = nil
	}

	if err := s.applyGuideCategoryInput(ctx, &input.GuideCategory, existing.ContentType); err != nil {
		return gen.UpdateContentRow{}, err
	}

	// §14 list amendment: item media references must resolve to live image
	// assets — only re-checked when the caller resubmits field_values.
	if existing.ContentType == TypeList && len(input.FieldValues) > 0 {
		if err := s.validateListMediaRefs(ctx, input.FieldValues); err != nil {
			return gen.UpdateContentRow{}, err
		}
	}

	newSlug := existing.Slug
	if strings.TrimSpace(input.Slug) != "" {
		candidate := Slugify(input.Slug)
		if candidate != existing.Slug {
			if strings.EqualFold(candidate, existing.Slug) {
				// Canonicalizing a legacy mixed-case row must not collide with
				// the row itself in the case-insensitive uniqueness lookup.
				newSlug = candidate
			} else {
				uniqueSlug, err := s.EnsureUniqueSlug(ctx, candidate)
				if err != nil {
					return gen.UpdateContentRow{}, fmt.Errorf("ensuring unique slug on update: %w", err)
				}

				newSlug = uniqueSlug
			}
		}
	}

	// Preserve body, body_html, and content_hash on metadata-only updates
	// where the client omits those fields (BUG-004). The SQL UPDATE uses
	// COALESCE for content_hash; this service-level fallback keeps body/body_html
	// from being overwritten when both are empty.
	if input.Body == "" && input.BodyHtml == "" {
		input.Body = existing.Body
		input.BodyHtml = existing.BodyHtml

		if input.ContentHash == nil && existing.ContentHash != nil && *existing.ContentHash != "" {
			existingHash := *existing.ContentHash
			input.ContentHash = &existingHash
		}
	}

	// Render markdown body to HTML when no HTML form is supplied. body_html is
	// the canonical rendered form used by detail pages (Section 14 / §15).
	if input.BodyHtml == "" && strings.TrimSpace(input.Body) != "" {
		input.BodyHtml = SanitizeHTML(RenderBodyHTML(input.Body))
	}

	// §79: the moderation queue is not a dumping ground for empty story
	// shells. Drafts may stay incomplete; in_review/live rows may not.
	if existing.ContentType == TypeStory &&
		(input.Status == StatusInReview || input.Status == StatusPublished || input.Status == StatusScheduled) &&
		strings.TrimSpace(input.Body) == "" {
		return gen.UpdateContentRow{}, ErrBodyTooShort
	}

	// System field_values keys ("_" prefixed — the seo manual lock and any
	// future internal state) must be merged into a resubmitted bag BEFORE
	// the derivation logic below runs, not after: the lock checks read the
	// effective bag, and derivation may deliberately clear the marker — a
	// later merge would re-add it, undoing the clear. Editorial keys remain
	// fully replaceable; only the system namespace is merged.
	if len(input.FieldValues) > 0 && len(existing.FieldValues) > 0 {
		input.FieldValues = preserveSystemFieldKeys(input.FieldValues, existing.FieldValues)
	}

	// §14/§29: enforce the one-review slot against the effective post-update
	// author and product. field_values is wholesale-replacement for reviews,
	// so an omitted bag preserves the stored product while an author
	// reassignment still has to be checked.
	if existing.ContentType == TypeReview {
		if len(input.FieldValues) > 0 {
			input.FieldValues = canonicalizeReviewFieldValues(input.FieldValues)
		}
		effectiveReviewFields := existing.FieldValues
		if len(input.FieldValues) > 0 {
			effectiveReviewFields = input.FieldValues
		}
		effectiveAuthor := existing.AuthorID
		if input.AuthorID.Valid {
			effectiveAuthor = input.AuthorID
		}
		if err := ensureUniqueReviewProduct(ctx, s.write, effectiveAuthor, reviewProductID(effectiveReviewFields), id); err != nil {
			return gen.UpdateContentRow{}, err
		}
		if len(input.FieldValues) > 0 || reviewStatusRequiresComplete(input.Status) {
			if err := validateReviewFieldValues(ctx, s.write, effectiveReviewFields, reviewStatusRequiresComplete(input.Status)); err != nil {
				return gen.UpdateContentRow{}, err
			}
		}
	}

	// §30/§43: JCE comparison rows derive seo_indexable — detailed depth +
	// published + public + enough body words to pass the comparison word
	// gate. Deriving it here keeps the stored flag correct no matter which
	// write path (JCE update, studio autosave PATCH) lands the row. A nil
	// derivation means the row is not JCE-registered (legacy wizard
	// comparison): leave input.SeoIndexable alone so the editorial toggle
	// keeps working.
	if existing.ContentType == TypeComparison {
		if derived := s.comparisonSeoIndexable(ctx, id, input.Status, input.Visibility, input.Body); derived != nil {
			input.SeoIndexable = derived
		}
	}

	// §43: seo_indexable derives from the substance gate for prose types —
	// thin rows stay out of the index and fleshed-out rows promote without
	// a manual flip. The editorial override: an explicit input wins, and
	// diverging from the derivation stamps the field_values marker that
	// parks the row in manual mode until the editor realigns with the
	// derived value. Effective values throughout — a partial PATCH leaves
	// untouched inputs empty.
	{
		effStatus := input.Status
		if effStatus == "" {
			effStatus = existing.Status
		}
		effVisibility := input.Visibility
		if effVisibility == "" {
			effVisibility = existing.Visibility
		}
		effBody := input.Body
		if strings.TrimSpace(effBody) == "" {
			effBody = existing.Body
		}
		effFields := input.FieldValues
		if len(effFields) == 0 {
			effFields = existing.FieldValues
		}
		if derived := s.deriveSeoIndexable(ctx, existing.ContentType, effStatus, effVisibility, effBody); derived != nil {
			// "Explicit" means the write actually CHANGES the flag.
			// Editorial UIs echo the loaded row's value back on unrelated
			// saves; treating the echo as a deliberate choice would lock
			// manual mode on the first body edit and kill auto-promotion.
			explicit := input.SeoIndexable != nil && *input.SeoIndexable != existing.SeoIndexable
			switch {
			case explicit:
				// Explicit write: the editor's value lands as given.
				// Diverging from the derivation locks manual mode;
				// aligning with it clears the lock — nothing to remember.
				if *input.SeoIndexable == *derived {
					if seoManualLocked(effFields) {
						input.FieldValues = mergeSeoManualLock(effFields, false)
					}
				} else {
					input.FieldValues = mergeSeoManualLock(effFields, true)
				}
			case seoManualLocked(effFields):
				// Manual mode — the stored editorial choice stands.
			default:
				input.SeoIndexable = derived
			}
		}
	}

	// Post-as-org (ADR-062): attributing an org on this post requires the
	// editor be an owner/admin/editor of that org. Symmetric with CreateContent.
	// The guard only runs when the input sets an org — OrganizationID persists
	// when omitted, and removal is an explicit org-admin action (or an
	// explicit organization_id null clear), not a side effect of edits.
	if input.OrganizationID.Valid {
		role, err := s.read.GetOrganizationMemberRole(ctx, gen.GetOrganizationMemberRoleParams{
			OrganizationID: input.OrganizationID,
			UserID:         editedBy,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return gen.UpdateContentRow{}, ErrOrgPostForbidden
			}

			return gen.UpdateContentRow{}, fmt.Errorf("checking org membership on update: %w", err)
		}

		if !isOrgPostRole(role) {
			return gen.UpdateContentRow{}, ErrOrgPostForbidden
		}
	}

	// Duplicate-content pre-check (Rule 12 / BL-006): if a content_hash is
	// supplied, verify no other row in this platform already has it. The unique
	// index idx_contents_platform_content_hash is the ultimate guard, but this
	// yields a clean 409 duplicate_content instead of a raw 23505 violation.
	if input.ContentHash != nil && *input.ContentHash != "" {
		if _, err := s.read.GetContentByHash(ctx, gen.GetContentByHashParams{
			ContentHash: input.ContentHash,
			ExcludeID:   id,
		}); err == nil {
			return gen.UpdateContentRow{}, ErrDuplicateContent
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return gen.UpdateContentRow{}, fmt.Errorf("checking content hash uniqueness: %w", err)
		}
	}

	// Determine the primary space for this update. Prefer an explicit new
	// space_id, then an explicit geo_space_id, then the existing values.
	primarySpaceID := input.SpaceID
	if !primarySpaceID.Valid {
		primarySpaceID = input.GeoSpaceID
	}

	if !primarySpaceID.Valid {
		primarySpaceID = existing.GeoSpaceID
	}

	if !primarySpaceID.Valid {
		primarySpaceID = existing.SpaceID
	}

	// Published/scheduled content must have a primary space. If the caller
	// is setting the primary space in this same update, the sync below will
	// create it; otherwise we must ensure one already exists (BUG-007).
	if input.Status == StatusPublished || input.Status == StatusScheduled {
		if !primarySpaceID.Valid {
			if err := hasPrimarySpace(ctx, s.read, id); err != nil {
				return gen.UpdateContentRow{}, err
			}
		}
	}

	// Journey-aware recommendations: infer source/target country for this
	// content when the update leaves them unset.
	s.inferJourneyMetadataForUpdate(ctx, s.read, existing, &input)

	params := buildUpdateContentParams(id, input, existing, newSlug, primarySpaceID)

	// §79: canonicalize the duplicate Journey/story_fields country inputs and
	// validate structured metadata on every story save, not only direct API
	// submissions. params.FieldValues is already the effective preserve-on-omit
	// projection, so this also heals older rows when they are edited.
	var storySource, storyTarget *string
	if existing.ContentType == TypeStory {
		storySource, storyTarget = effectiveStoryJourneyForUpdate(
			input.FieldValues,
			params.FieldValues,
			input.SourceCountry,
			input.TargetCountry,
			existing.SourceCountry,
			existing.TargetCountry,
		)
		params.SourceCountry = storySource
		params.TargetCountry = storyTarget
		params.FieldValues = mergeStoryJourneyFieldValues(params.FieldValues, storySource, storyTarget)
		if err := validateStoryRelocationYear(params.FieldValues); err != nil {
			return gen.UpdateContentRow{}, err
		}
	}
	liveStoryUpdate := existing.ContentType == TypeStory && (params.Status == StatusPublished || params.Status == StatusScheduled)

	// BUG-CE-001: a PATCH-driven transition to published must stamp
	// published_at — the dedicated path stamps it inside UpdateContentStatus.
	transitionedToPublished := input.Status == StatusPublished && existing.Status != StatusPublished
	if transitionedToPublished && !params.PublishedAt.Valid {
		params.PublishedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	}

	// BUG-CE-001: PATCH-driven transitions into live statuses must meet the
	// same invariants as the dedicated endpoints — primary space (§14),
	// content.min_length, and required custom fields (§23/§25). The checks
	// run against the EFFECTIVE values — a PATCH that grows a stub body or
	// fills a required field and publishes in one shot must not fail on the
	// stored stubs, and a PATCH that empties a required value must not pass
	// on the stored ones.
	transitionedToLive := (input.Status == StatusPublished || input.Status == StatusScheduled) &&
		existing.Status != input.Status
	if liveStoryUpdate {
		// §79: the wall-projection invariant applies to every update that
		// leaves the story live, not only transitions — a PATCH must not
		// clear the destination of an already-published story either.
		if _, _, _, err := storyPublicationProjection(existing.ContentType, params.FieldValues, storySource, storyTarget); err != nil {
			return gen.UpdateContentRow{}, err
		}
	}
	if transitionedToLive {
		// The resolved primarySpaceID already reflects this update's
		// space_id input or the stored primary — only fall back to the
		// content_spaces rows when neither is set (a PATCH that assigns a
		// space and publishes in one shot must not 400 on the stale check).
		if !primarySpaceID.Valid {
			if err := hasPrimarySpace(ctx, s.read, id); err != nil {
				return gen.UpdateContentRow{}, err
			}
		}

		minLength := defaultMinLength
		if s.settings != nil {
			minLength = s.settings.GetIntOr(ctx, "content.min_length", defaultMinLength)
		}
		effectiveBody := input.Body
		if effectiveBody == "" {
			effectiveBody = existing.Body
		}
		if len(strings.TrimSpace(effectiveBody)) < minLength {
			return gen.UpdateContentRow{}, ErrBodyTooShort
		}

		effectiveFields := input.FieldValues
		if len(effectiveFields) == 0 {
			effectiveFields = existing.FieldValues
		}
		effectiveGuideCategory := input.GuideCategory
		if effectiveGuideCategory == nil && !input.ClearGuideCategory {
			effectiveGuideCategory = existing.GuideCategory
		}
		validationFields := effectiveFields
		if existing.ContentType == TypeStory {
			var err error
			validationFields, _, _, err = storyPublicationProjection(existing.ContentType, params.FieldValues, storySource, storyTarget)
			if err != nil {
				return gen.UpdateContentRow{}, err
			}
		}
		if err := s.validateRequiredFields(ctx, existing.ContentType, effectiveGuideCategory, validationFields); err != nil {
			return gen.UpdateContentRow{}, err
		}
	}

	// Update + media-ref sync commit atomically: a sync failure must not
	// leave tracking rows describing the pre-update field set. The
	// nil-guard keeps bare Service{read, write} test doubles working.
	var content gen.UpdateContentRow
	var spacesSynced bool
	runUpdate := func(read, write *gen.Queries) error {
		var err error
		content, err = write.UpdateContent(ctx, params)
		if err != nil {
			if isDuplicateReviewViolation(err) {
				return ErrDuplicateReview
			}
			return fmt.Errorf("updating content: %w", err)
		}

		// §14: re-derive the tracked media references from the values actually
		// written — params carries the post-merge set (preserve-on-omit and
		// explicit clears already resolved).
		syncGuideCategory := params.GuideCategory
		if syncGuideCategory == nil && !input.ClearGuideCategory {
			syncGuideCategory = existing.GuideCategory
		}

		if err := SyncMediaRefs(ctx, read, write, content.ID, MediaRefSource{
			ContentType:     existing.ContentType,
			GuideCategory:   syncGuideCategory,
			FieldValues:     params.FieldValues,
			Body:            params.Body,
			BodyHTML:        params.BodyHtml,
			OgImageURL:      derefString(params.OgImageUrl),
			HeaderImageID:   params.HeaderImageID,
			FeaturedImageID: params.FeaturedImageID,
		}); err != nil {
			return fmt.Errorf("syncing media fields: %w", err)
		}

		// §79: a PATCH can itself be the publish/schedule transition. In that
		// case the wall projection must succeed inside the same transaction;
		// otherwise a moderator-approved story can go live with no wall row.
		if liveStoryUpdate {
			if err := s.syncStoryMeta(ctx, write, content.ID, storySource, storyTarget, params.FieldValues); err != nil {
				return err
			}
		}

		// content_spaces re-assignment and the revision row commit with the
		// update: post-commit, either failure would error the result with
		// the content write already committed — a retry then double-writes.
		if input.SpaceID.Valid || input.GeoSpaceID.Valid {
			existingSpaces, err := read.GetContentSpaces(ctx, content.ID)
			if err != nil {
				return fmt.Errorf("getting content spaces for update: %w", err)
			}

			additional := make([]pgtype.UUID, 0, len(existingSpaces))
			syncNeeded := true

			for _, sp := range existingSpaces {
				if sp.IsPrimary && isSameUUID(sp.SpaceID, primarySpaceID) {
					// Primary unchanged — the delete+reinsert below would only
					// churn identical rows and stamp a second updated_at on every
					// autosave. Skip it. (No is_primary row → keep syncing to
					// repair drift.)
					syncNeeded = false
				}
				if !isSameUUID(sp.SpaceID, primarySpaceID) {
					additional = append(additional, sp.SpaceID)
				}
			}

			// §79 stories always sync — UpdateContentSpaces re-appends the
			// destination-country assignment, so skipping here would let a
			// removed destination stay un-federated.
			if existing.ContentType == TypeStory {
				syncNeeded = true
			}

			if syncNeeded {
				spacesUpdatedAt, err := s.updateContentSpacesQ(ctx, write, content.ID, editedBy, primarySpaceID, additional, input.BypassSpaceCheck)
				if err != nil {
					return fmt.Errorf("updating content spaces: %w", err)
				}

				// The space sync stamps a second updated_at on the row — the
				// response must report that later timestamp or the caller's
				// expected_updated_at precondition 409s on the very next save.
				if spacesUpdatedAt.Valid {
					content.UpdatedAt = spacesUpdatedAt
				}

				spacesSynced = true
			}
		}

		// Create a revision.
		if _, err := write.CreateContentRevision(ctx, gen.CreateContentRevisionParams{
			ContentID:   id,
			FieldValues: params.FieldValues,
			Title:       input.Title,
			Body:        input.Body,
			BodyHtml:    input.BodyHtml,
			EditedBy:    editedBy,
		}); err != nil {
			return fmt.Errorf("creating revision: %w", err)
		}

		return nil
	}

	if s.db != nil {
		err = db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
			return runUpdate(q, q)
		})
	} else {
		err = runUpdate(s.read, s.write)
	}
	if err != nil {
		return gen.UpdateContentRow{}, err
	}

	// Re-filing inside the update transaction changed the thread's space
	// gate — reconcile post-commit exactly like the standalone spaces path.
	if spacesSynced && primarySpaceID.Valid {
		s.reconcileThreadAnchorSpace(ctx, content.ID, primarySpaceID)
	}

	// §79: keep story_meta in sync after story updates through the generic
	// contents pipeline. Journey pointers fall back to the stored values —
	// the UPDATE uses COALESCE, so nil means "unchanged".
	if existing.ContentType == TypeStory && !liveStoryUpdate {
		src := input.SourceCountry
		if src == nil {
			src = existing.SourceCountry
		}

		dst := input.TargetCountry
		if dst == nil {
			dst = existing.TargetCountry
		}

		s.syncStoryMetaBestEffort(ctx, s.write, content.ID, src, dst, params.FieldValues)
	}

	s.emitWebhook(ctx, "content.updated", map[string]any{
		"content_id": content.ID,
		"slug":       content.Slug,
		"title":      content.Title,
		"actor_id":   editedBy,
	})

	// BUG-CE-001: complete the publish pipeline for PATCH-driven
	// transitions — the content_scores row (feed queries INNER JOIN it,
	// a missing row makes the post invisible) and the content.published
	// webhook that subscribers (RSS, notifications) expect.
	if transitionedToPublished {
		if err := s.write.EnsureContentScore(ctx, content.ID); err != nil {
			slog.Warn("content: failed to ensure content_scores on patch-publish",
				"content_id", content.ID.String(), "error", err)
		}

		s.emitWebhook(ctx, "content.published", map[string]any{
			"content_id": content.ID,
			"slug":       content.Slug,
			"title":      content.Title,
			"actor_id":   editedBy,
		})
	}

	// Purge both slugs — a rename leaves the old URL cached at the edge.
	// Only publicly served revisions can sit in the edge cache; edits to
	// drafts/members-only content would burn CDN purge quota on pages the
	// edge never cached (ADR-134).
	wasPublic := existing.Status == StatusPublished && existing.Visibility == VisibilityPublic
	isPublic := content.Status == StatusPublished && content.Visibility == VisibilityPublic
	if wasPublic || isPublic {
		s.purgeEdgeContent(ctx, content.ID, content.ContentType, existing.Slug, content.Slug)
	}

	// Unified-discussion spec: crossing INTO public-live mints the canonical
	// discussion thread (get-or-create — idempotent across repeat flips);
	// crossing OUT drops it — a thread left live would leak the title and
	// conversation of a draft/members-only row via /thread/{slug}.
	if isPublic && !wasPublic {
		s.maybeMintThreadAnchor(ctx, existing.ContentType, content.ID, content.AuthorID)
	} else if wasPublic && !isPublic {
		s.maybeDeleteThreadAnchor(ctx, existing.ContentType, content.ID)
	}

	// §127 A2: the mini-PDS repo mirrors public-live state — while public,
	// upsert refreshes the post (text/canonical URL may have changed);
	// leaving public removes the record. An author reassignment while
	// public additionally tombstones the outgoing repo's copy — the index
	// row still resolves the old account's URI. The delete emits FIRST:
	// it resolves targets by reading the record index at emit time, and
	// emitting the publish first lets a fast worker land the new author's
	// index row inside that read — tombstoning the record just projected.
	if wasPublic && (!isPublic || existing.AuthorID != content.AuthorID) {
		s.emitAtprotoDelete(ctx, content.ID)
	}
	if isPublic {
		s.emitAtprotoPublish(ctx, content.AuthorID, content.ID)
	}
	if content.Status == StatusPublished {
		s.emitGuidePublish(ctx, content.ID, content.ContentType, content.GuideCategory, content.FieldValues)
	}
	// §127 A4: flipping federate_opt_out on a row that stays public-live
	// tombstones the projected record — the publish emit above only
	// enqueues a task whose eligibility re-check skips, which leaves the
	// old record live. The delete emit resolves by index rows, so an
	// opt-out with nothing projected is a harmless no-op.
	if content.FederateOptOut && !existing.FederateOptOut {
		s.emitAtprotoDelete(ctx, content.ID)
	}

	// §126 M2: one emit covers every update shape — visibility flips,
	// opt-out toggles, plain edits. The task fans out Create/Update or
	// Delete{tombstone} off current state, so the emit stays unconditional.
	worker.EnqueueFederationFanout(ctx, content.ID)

	if content.ContentType == TypeReview {
		syncProductReviewStats(ctx, content.FieldValues)
		// A product reassignment is not part of the public contract, but if a
		// moderator repairs one, the previously linked product must lose the row.
		if existing.ContentType == TypeReview && reviewProductID(existing.FieldValues) != reviewProductID(content.FieldValues) {
			syncProductReviewStats(ctx, existing.FieldValues)
		}
	}

	return content, nil
}

// buildUpdateContentParams maps an UpdateContentInput onto the generated
// UPDATE params. The UpdateContent query writes most columns unconditionally
// via sqlc.narg (not COALESCE), so every field the caller did not explicitly
// provide is seeded from the existing row — an omitted field must preserve
// the stored value, not NULL it.
//
// Rules:
//   - published_at is never writable here; it is stamped by
//     UpdateContentStatus, so the stored value always passes through.
//   - organization_id: an invalid input keeps the stored attribution unless
//     ClearOrganizationID requests an explicit NULL ("post as yourself").
//     The org role-guard only runs when setting an org.
//   - *string fields (canonical_url, meta_title, meta_description,
//     og_image_url): nil keeps the stored value, non-nil writes as-is, and
//     the matching Clear* flag writes an explicit NULL (JSON null clear).
//   - publish_at, header_image_id, featured_image_id: invalid keeps the
//     stored value unless the matching Clear* flag requests an explicit NULL.
//   - is_locked / is_pinned: nil keeps the stored flag; non-nil writes the
//     pointed-at value so callers can both set and unset.
func buildUpdateContentParams(id pgtype.UUID, input UpdateContentInput, existing gen.GetContentByIDRow, newSlug string, primarySpaceID pgtype.UUID) gen.UpdateContentParams {
	params := gen.UpdateContentParams{
		ID:                 id,
		AuthorID:           input.AuthorID,
		Title:              input.Title,
		Slug:               newSlug,
		Body:               input.Body,
		BodyHtml:           input.BodyHtml,
		ContentHash:        input.ContentHash,
		GeoSpaceID:         primarySpaceID,
		VideoSourceID:      input.VideoSourceID,
		SeoIndexable:       input.SeoIndexable,
		FederateOptOut:     input.FederateOptOut,
		Status:             input.Status,
		Visibility:         input.Visibility,
		ReadTimeMinutes:    ComputeReadTime(input.Body),
		GuideCategory:      input.GuideCategory,
		ClearGuideCategory: input.ClearGuideCategory,
		AiGeneratedAt:      input.AIGeneratedAt,
		AiModel:            input.AIModel,
		JourneyStage:       input.JourneyStage,
		VisaRoute:          input.VisaRoute,
		SourceCountry:      input.SourceCountry,
		TargetCountry:      input.TargetCountry,
		IntelSourceID:      input.IntelSourceID,
		IntelRecordID:      input.IntelRecordID,

		// Preserve-on-omit seeds.
		FieldValues:     input.FieldValues,
		OrganizationID:  input.OrganizationID,
		CanonicalUrl:    input.CanonicalUrl,
		MetaTitle:       input.MetaTitle,
		MetaDescription: input.MetaDescription,
		OgImageUrl:      input.OgImageUrl,
		PublishAt:       input.PublishAt,
		PublishedAt:     existing.PublishedAt,
		HeaderImageID:   input.HeaderImageID,
		FeaturedImageID: input.FeaturedImageID,
		IsLocked:        existing.IsLocked,
		IsPinned:        existing.IsPinned,
	}

	if params.FieldValues == nil {
		params.FieldValues = existing.FieldValues
	}

	// Preserve-on-omit: an invalid author_id keeps the stored attribution;
	// the author-override path always supplies a valid bot user ID.
	if !input.AuthorID.Valid {
		params.AuthorID = existing.AuthorID
	}

	if !input.OrganizationID.Valid {
		params.OrganizationID = existing.OrganizationID
	}

	if input.ClearOrganizationID && !input.OrganizationID.Valid {
		params.OrganizationID = pgtype.UUID{}
	}

	if input.CanonicalUrl == nil {
		params.CanonicalUrl = existing.CanonicalUrl
	}

	if input.ClearCanonicalUrl && input.CanonicalUrl == nil {
		params.CanonicalUrl = nil
	}

	if input.MetaTitle == nil {
		params.MetaTitle = existing.MetaTitle
	}

	if input.ClearMetaTitle && input.MetaTitle == nil {
		params.MetaTitle = nil
	}

	if input.MetaDescription == nil {
		params.MetaDescription = existing.MetaDescription
	}

	if input.ClearMetaDescription && input.MetaDescription == nil {
		params.MetaDescription = nil
	}

	if input.OgImageUrl == nil {
		params.OgImageUrl = existing.OgImageUrl
	}

	if input.ClearOgImageUrl && input.OgImageUrl == nil {
		params.OgImageUrl = nil
	}

	if !input.PublishAt.Valid {
		params.PublishAt = existing.PublishAt
	}

	if input.ClearPublishAt && !input.PublishAt.Valid {
		params.PublishAt = pgtype.Timestamptz{}
	}

	if !input.HeaderImageID.Valid {
		params.HeaderImageID = existing.HeaderImageID
	}

	if input.ClearHeaderImageID && !input.HeaderImageID.Valid {
		params.HeaderImageID = pgtype.UUID{}
	}

	if !input.FeaturedImageID.Valid {
		params.FeaturedImageID = existing.FeaturedImageID
	}

	if input.ClearFeaturedImageID && !input.FeaturedImageID.Valid {
		params.FeaturedImageID = pgtype.UUID{}
	}

	if input.IsLocked != nil {
		params.IsLocked = *input.IsLocked
	}

	if input.IsPinned != nil {
		params.IsPinned = *input.IsPinned
	}

	return params
}

// ApplyExplicitNullClears marks the Clear* flags on input for each nullable
// PATCH key the raw request body set to a literal JSON null. encoding/json
// decodes null into a nil pointer exactly like an absent key, so handlers
// re-scan the raw object to distinguish "clear this column" from "not sent"
// (preserve-on-omit). Empty-string clears are handled separately at decode
// time and are unaffected.
func ApplyExplicitNullClears(raw map[string]json.RawMessage, input *UpdateContentInput) {
	if isExplicitNull(raw, "featured_image_id") {
		input.ClearFeaturedImageID = true
	}

	if isExplicitNull(raw, "header_image_id") {
		input.ClearHeaderImageID = true
	}

	if isExplicitNull(raw, "organization_id") {
		input.ClearOrganizationID = true
	}

	if isExplicitNull(raw, "publish_at") {
		input.ClearPublishAt = true
	}

	if isExplicitNull(raw, "canonical_url") {
		input.ClearCanonicalUrl = true
	}

	if isExplicitNull(raw, "meta_title") {
		input.ClearMetaTitle = true
	}

	if isExplicitNull(raw, "meta_description") {
		input.ClearMetaDescription = true
	}

	if isExplicitNull(raw, "og_image_url") {
		input.ClearOgImageUrl = true
	}

	if isExplicitNull(raw, "guide_category") {
		input.ClearGuideCategory = true
	}
}

// isExplicitNull reports whether key is present in the raw JSON object with
// a literal null value.
func isExplicitNull(raw map[string]json.RawMessage, key string) bool {
	v, ok := raw[key]
	return ok && strings.TrimSpace(string(v)) == "null"
}

// UpdateContentStatus changes the status of a content row (e.g. draft to
// published). When transitioning to 'published', published_at is stamped
// if it was previously null. Publishing or scheduling requires a primary
// space (Section 14 / BUG-007).
func (s *Service) UpdateContentStatus(ctx context.Context, id pgtype.UUID, status string) (gen.UpdateContentStatusRow, error) {
	if !IsValidStatus(status) {
		return gen.UpdateContentStatusRow{}, fmt.Errorf("%w: %q", ErrInvalidStatus, status)
	}

	// Pre-state read off Writer — the transition decision below
	// (atproto emit, validation) needs committed truth, not replica lag.
	row, err := s.write.GetContentByID(ctx, id)
	if err != nil {
		return gen.UpdateContentStatusRow{}, fmt.Errorf("getting content for status change: %w", err)
	}

	if row.ContentType == TypeReview && reviewStatusRequiresComplete(status) {
		if err := validateReviewFieldValues(ctx, s.write, row.FieldValues, true); err != nil {
			return gen.UpdateContentStatusRow{}, err
		}
	}

	if row.ContentType == TypeStory && (status == StatusInReview || status == StatusPublished || status == StatusScheduled) &&
		strings.TrimSpace(row.Body) == "" {
		return gen.UpdateContentStatusRow{}, ErrBodyTooShort
	}

	liveTransition := status == StatusPublished || status == StatusScheduled
	liveStory := liveTransition && row.ContentType == TypeStory
	storyFields := row.FieldValues
	var storySource, storyTarget *string
	if liveTransition {
		if err := hasPrimarySpace(ctx, s.read, id); err != nil {
			return gen.UpdateContentStatusRow{}, err
		}

		validationFields := row.FieldValues
		if liveStory {
			var err error
			storyFields, storySource, storyTarget, err = storyPublicationProjection(row.ContentType, row.FieldValues, row.SourceCountry, row.TargetCountry)
			if err != nil {
				return gen.UpdateContentStatusRow{}, err
			}
			validationFields = storyFields
		}

		// BUG-CE-009: required custom fields are enforced server-side on
		// publish transitions — the gate.ts required-field check is UI-only.
		if err := s.validateRequiredFields(ctx, row.ContentType, row.GuideCategory, validationFields); err != nil {
			return gen.UpdateContentStatusRow{}, err
		}
	}

	params := gen.UpdateContentStatusParams{Status: status, ID: id}

	// §30/§43: comparison rows derive seo_indexable from depth + status +
	// visibility + the body word gate. Status transitions (publish, archive)
	// are inputs to that derivation, so the flag is recomputed here rather
	// than left stale.
	if row.ContentType == TypeComparison {
		params.SeoIndexable = s.comparisonSeoIndexable(ctx, id, status, row.Visibility, row.Body)
	}

	// Same substance derivation on status transitions — publish/archive
	// are inputs to it, so the flag cannot go stale. A manual-locked row
	// keeps its editorial override.
	if seoDerivableContentType(row.ContentType) && row.ContentType != TypeComparison && !seoManualLocked(row.FieldValues) {
		params.SeoIndexable = s.deriveSeoIndexable(ctx, row.ContentType, status, row.Visibility, row.Body)
	}

	var content gen.UpdateContentStatusRow
	runStatusUpdate := func(q *gen.Queries) error {
		// §79: publish/schedule is the final wall-projection gate. Sync inside
		// the same transaction as the status mutation so a legacy row can be
		// healed, while a failed projection can never become live invisibly.
		if liveStory {
			if err := s.syncStoryMeta(ctx, q, id, storySource, storyTarget, storyFields); err != nil {
				return err
			}
		}
		var err error
		content, err = q.UpdateContentStatus(ctx, params)
		if err != nil {
			return fmt.Errorf("updating content status: %w", err)
		}
		return nil
	}
	if s.db != nil {
		err = db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error { return runStatusUpdate(q) })
	} else {
		err = runStatusUpdate(s.write)
	}
	if err != nil {
		return gen.UpdateContentStatusRow{}, err
	}

	// Ensure a content_scores row exists when content is published. The feed
	// queries (explore/top/rising/space/profile) INNER JOIN content_scores, so
	// a missing row excludes the content from those feeds entirely. The row is
	// created with zero defaults; the engagement worker increments it as
	// views/votes/comments/bookmarks arrive. Ref: Section 32, Guide §21.
	if status == StatusPublished {
		if err := s.write.EnsureContentScore(ctx, content.ID); err != nil {
			// Non-fatal: a missing score row degrades ranking but does not
			// break the publish. Log and continue.
			slog.Warn("content: failed to ensure content_scores row on publish",
				"content_id", content.ID.String(), "error", err)
		}

		s.emitWebhook(ctx, "content.published", map[string]any{
			"content_id": content.ID,
			"slug":       content.Slug,
			"title":      content.Title,
			"actor_id":   content.AuthorID,
		})

		// Unified-discussion spec: the publish transition mints the
		// canonical discussion thread (get-or-create — idempotent).
		s.maybeMintThreadAnchor(ctx, row.ContentType, content.ID, content.AuthorID)
	} else if row.Status == StatusPublished {
		// Leaving 'published' drops the canonical thread — a live thread
		// would leak the title/conversation of a now-unpublished row.
		s.maybeDeleteThreadAnchor(ctx, row.ContentType, content.ID)
	}

	// Scoped retrieval (§69 amendment): reconcile RAG state on every status
	// transition, not just the HTTP update route — blog review, agent draft
	// approval, and studio publishing all funnel through here. Leaving
	// 'published' purges chunks; entering it re-indexes (the embed task also
	// refreshes visibility/space/author scope metadata). Fire-and-forget:
	// the retrieval-time EXISTS guard already fails closed on status.
	if status == StatusPublished {
		worker.EnqueueContentEmbedding(ctx, id)
	} else {
		worker.PurgeRAGEntity(ctx, "content", id)
	}

	// Search index sync on every status transition — the indexer upserts
	// published+public rows and deletes everything else, so drafts, archives,
	// in_review holds, and moderation removals all reconcile through the one
	// path (covers blog review, studio publish, agent draft approval, and
	// direct /publish + /archive routes that skip the update handler).
	worker.EnqueueSearchIndexSync(ctx, "content", id)

	// Every status transition purges the edge cache — unpublishing must drop
	// the cached copy just as publishing refreshes it (ADR-134).
	s.purgeEdgeContent(ctx, content.ID, content.ContentType, content.Slug)

	// §127 A2: mirror the transition in the author's mini-PDS repo —
	// publish upserts app.bsky.feed.post (the task re-checks public
	// visibility at write time), leaving published deletes the record.
	if status == StatusPublished && content.Visibility == VisibilityPublic {
		s.emitAtprotoPublish(ctx, content.AuthorID, content.ID)
	} else if row.Status == StatusPublished && row.Visibility == VisibilityPublic {
		s.emitAtprotoDelete(ctx, content.ID)
	}
	if status == StatusPublished {
		s.emitGuidePublish(ctx, content.ID, content.ContentType, content.GuideCategory, content.FieldValues)
	}

	// §126 M2: status transitions federate through the same convergent
	// task — publish/restore → Create-or-Update, unpublish → Delete when
	// the object was previously delivered.
	worker.EnqueueFederationFanout(ctx, content.ID)

	if content.ContentType == TypeReview {
		syncProductReviewStats(ctx, content.FieldValues)
	}

	return content, nil
}

// seoIndexableManualKey is the field_values marker recording a deliberate
// editorial seo_indexable override. Derivation owns the flag while no
// marker exists; an explicit write that diverges from the derived value
// stamps the marker and derivation steps aside until the editor realigns
// (explicit value matching the derivation clears it — nothing left to
// remember). The leading underscore keeps it out of the details card.
const seoIndexableManualKey = "_seo_indexable_manual"

// seoManualLocked reports whether the effective field values carry the
// manual-override marker.
func seoManualLocked(fieldValues []byte) bool {
	if len(fieldValues) == 0 {
		return false
	}
	var fv map[string]any
	if err := json.Unmarshal(fieldValues, &fv); err != nil {
		return false
	}
	v, _ := fv[seoIndexableManualKey].(bool)
	return v
}

// preserveSystemFieldKeys merges "_" prefixed keys from the stored bag
// into an incoming resubmission. Keys in that namespace are system
// implementation state, never editorial data — the details card already
// hides them, and no editor payload constructs them. A corrupt bag on
// either side passes the incoming bag through unchanged: dropping
// editorial data to save a flag would be worse than losing the flag.
func preserveSystemFieldKeys(incoming, stored []byte) []byte {
	var inMap, storedMap map[string]any
	if err := json.Unmarshal(incoming, &inMap); err != nil {
		return incoming
	}
	if err := json.Unmarshal(stored, &storedMap); err != nil {
		return incoming
	}
	merged := false
	for k, v := range storedMap {
		if strings.HasPrefix(k, "_") {
			if _, ok := inMap[k]; !ok {
				inMap[k] = v
				merged = true
			}
		}
	}
	if !merged {
		return incoming
	}
	out, err := json.Marshal(inMap)
	if err != nil {
		return incoming
	}
	return out
}

// mergeSeoManualLock returns the field values with the marker set or
// removed, preserving every other key. base is the effective field bag
// (the update's own when resubmitted, else the stored row's).
func mergeSeoManualLock(base []byte, locked bool) []byte {
	fv := map[string]any{}
	if len(base) > 0 {
		// A corrupt bag must not be clobbered — leave it untouched rather
		// than dropping editorial data to record a flag.
		if err := json.Unmarshal(base, &fv); err != nil {
			return base
		}
	}
	if locked {
		fv[seoIndexableManualKey] = true
	} else {
		delete(fv, seoIndexableManualKey)
	}
	out, err := json.Marshal(fv)
	if err != nil {
		return base
	}
	return out
}

// seoDerivableContentType reports whether seo_indexable derives from the
// substance gate for the type (§43). Discussions and forum threads are
// excluded: a thread's substance is its comment stream, not the body —
// their indexing follows the discussion quality gate (canonical shells,
// discussion_min_comments) rather than word count. Comparison rows derive
// through the JCE depth-aware path instead (comparisonSeoIndexable),
// which takes precedence in the write paths.
func seoDerivableContentType(contentType string) bool {
	return seoderive.DerivableContentType(contentType)
}

// deriveSeoIndexable computes the substance-gated flag: published +
// public + body words past the per-type §43 gate
// (seo.sitemap.{type}_min_words, falling back to
// seo.sitemap.content_min_words, then the spec defaults). This replaces
// the manual toggle for prose types — thin content stays out of the
// index no matter which write path lands the row, and fleshed-out
// content promotes automatically.
func (s *Service) deriveSeoIndexable(ctx context.Context, contentType, status, visibility, body string) *bool {
	if !seoDerivableContentType(contentType) {
		return nil
	}
	lookup := func(key string, def int) int { return def }
	if s.settings != nil {
		lookup = func(key string, def int) int { return s.settings.GetIntOr(ctx, key, def) }
	}
	v := ProseSeoIndexable(status, visibility, body, SeoMinWordsForType(lookup, contentType))
	return &v
}

// SeoDerivableContentType reports whether the word-count derivation governs
// a content type — exported for raw-write paths (the scheduled-publish
// worker) that must apply the same dispatch.
func SeoDerivableContentType(contentType string) bool {
	return seoderive.DerivableContentType(contentType)
}

// SeoMinWordsForType resolves the §43 substance gate for a prose type:
// seo.sitemap.{type}_min_words where the type has its own key, else the
// content fallback. lookup mirrors system_settings access (key, default)
// — pass a default-echo func for spec defaults. Shared by the service
// derivation and the scheduled-publish worker so the dispatch cannot drift.
func SeoMinWordsForType(lookup func(key string, def int) int, contentType string) int {
	return seoderive.MinWordsForType(lookup, contentType)
}

// ProseSeoIndexable is the pure §43 substance gate: published + public +
// body words past the per-type threshold. Exported for the ingestion
// pipelines (intelligence promoter) that write rows through raw sqlc and
// therefore bypass the service-layer derivation — machine content must
// obey the same gate or thin rows index while editorial rows don't.
func ProseSeoIndexable(status, visibility, body string, minWords int) bool {
	return seoderive.ProseIndexable(status, visibility, body, minWords)
}

// SeoManualLocked reports whether the field_values bag carries the sticky
// manual-override marker. Exported for the same raw-write pipelines: a
// row an editor explicitly pinned must not be re-derived by machine
// updates any more than by service writes.
func SeoManualLocked(fieldValues []byte) bool {
	return seoderive.ManualLocked(fieldValues)
}

// DefaultGuideMinWords exposes the §43 spec default for guide substance —
// the fallback the service derivation uses when seo.sitemap.guide_min_words
// is unset, so raw-write pipelines share one fallback chain.
func DefaultGuideMinWords() int {
	return seoderive.DefaultGuideMinWords()
}

// DefaultContentMinWords exposes the §43 fallback substance gate for prose
// types without their own seo.sitemap.{type}_min_words key.
func DefaultContentMinWords() int {
	return seoderive.DefaultContentMinWords()
}

// comparisonSeoIndexable derives the stored seo_indexable flag for a// comparisonSeoIndexable derives the stored seo_indexable flag for a
// comparison row: the JCE depth from comparison_content_metadata, the
// effective status/visibility, and the body's word count against
// seo.sitemap.comparison_min_words (§43). The same derivation runs on every
// write path that can change one of its inputs so the flag cannot go stale.
// A missing metadata row means the comparison is not JCE-registered —
// legacy wizard comparisons carry no depth and use the editorial flag like
// any other content type — so nil is returned to preserve the stored flag.
func (s *Service) comparisonSeoIndexable(ctx context.Context, id pgtype.UUID, status, visibility, body string) *bool {
	// Read off Writer — a replica can lag a just-promoted metadata row and
	// report no depth, writing a wrong durable flag.
	meta, err := s.write.GetComparisonContentMetadata(ctx, id)
	if err != nil {
		return nil
	}
	depth := meta.Depth

	minWords := bots.DefaultSitemapQualityConfig().ComparisonMinWords
	if s.settings != nil {
		minWords = s.settings.GetIntOr(ctx, "seo.sitemap.comparison_min_words", minWords)
	}

	v := bots.ComparisonSeoIndexable(depth, status, visibility, len(strings.Fields(body)), minWords)
	return &v
}

// emitAtprotoPublish enqueues the feed.post upsert for a publish/edit
// transition (§127 A2, Rule 8). Authors without an active mini-PDS
// account get nothing — a disabled account's repo stays frozen by
// design. The task re-checks eligibility and resolves the owning repo
// at write time, so a row that leaves the public set before the task
// runs is never projected.
func (s *Service) emitAtprotoPublish(ctx context.Context, authorID, contentID pgtype.UUID) {
	// Read off Writer so a just-enabled account is visible (read-your-
	// writes — the replica can lag an opt-in + immediate publish).
	acct, err := s.write.GetAtprotoAccountByUserID(ctx, authorID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("content: atproto account lookup failed", "author_id", authorID.String(), "error", err)
		}
		return
	}
	if acct.Status != atproto.AccountStatusActive {
		return
	}
	worker.EnqueueAtprotoPublishContent(ctx, contentID)
}

// emitGuidePublish fires the post-publish guide hook (§97 — the
// attestation pathway auto-provisioner). Fire-and-forget like the other
// publish side effects: failures are logged, never propagated — the
// publish write has already settled. Only guide rows carry a
// guide_category for the hook to act on.
func (s *Service) emitGuidePublish(ctx context.Context, contentID pgtype.UUID, contentType string, guideCategory *string, fieldValues []byte) {
	if s.guidePubHook == nil || contentType != TypeGuide || guideCategory == nil || *guideCategory == "" || !contentID.Valid {
		return
	}
	if err := s.guidePubHook.OnGuidePublished(ctx, contentID, *guideCategory, fieldValues); err != nil {
		slog.Warn("content: guide publish hook failed", "id", contentID.String(), "error", err)
	}
}

// emitAtprotoDelete enqueues the atproto:delete_record task for a
// content's projected feed.post (§127 A2). It resolves (account, uri)
// from the atproto_records index row — the durable proof a record was
// projected — so it works even after the contents row is soft-deleted
// or its pre-read failed. No index row means nothing was ever
// projected, and the join keeps disabled-account repos frozen.
func (s *Service) emitAtprotoDelete(ctx context.Context, contentID pgtype.UUID) {
	// Read off Writer so a just-projected index row is visible — an
	// unpublish landing inside replication lag must still find it.
	recs, err := s.write.GetAtprotoRecordsByContent(ctx, contentID)
	if err != nil {
		slog.Warn("content: atproto record lookup failed", "content_id", contentID.String(), "error", err)
		return
	}
	for _, rec := range recs {
		worker.EnqueueAtprotoDeleteRecord(ctx, rec.AccountID, rec.Uri)
	}
}

// ScheduleContent sets status='scheduled' and publish_at for a future publish
// time, without touching title/body/other fields (catalog: POST
// /content/:id/schedule). Callers must also enqueue the scheduled_publish
// Asynq task with ProcessAt=publishAt for the actual publish to happen.
// Scheduled content must have a primary space (Section 14 / BUG-007).
func (s *Service) ScheduleContent(ctx context.Context, id pgtype.UUID, publishAt time.Time) (gen.ScheduleContentRow, error) {
	// Pre-state read off Writer — a lagged replica reporting published
	// as still-draft would skip the tombstone emit for the live record.
	row, err := s.write.GetContentByID(ctx, id)
	if err != nil {
		return gen.ScheduleContentRow{}, fmt.Errorf("getting content for scheduling: %w", err)
	}

	if err := hasPrimarySpace(ctx, s.read, id); err != nil {
		return gen.ScheduleContentRow{}, err
	}

	if row.ContentType == TypeStory && strings.TrimSpace(row.Body) == "" {
		return gen.ScheduleContentRow{}, ErrBodyTooShort
	}

	storyFields := row.FieldValues
	var storySource, storyTarget *string
	validationFields := row.FieldValues
	liveStory := row.ContentType == TypeStory
	if liveStory {
		var err error
		storyFields, storySource, storyTarget, err = storyPublicationProjection(row.ContentType, row.FieldValues, row.SourceCountry, row.TargetCountry)
		if err != nil {
			return gen.ScheduleContentRow{}, err
		}
		validationFields = storyFields
	}

	// BUG-CE-009: required custom fields are enforced server-side on
	// schedule transitions — the gate.ts required-field check is UI-only.
	if err := s.validateRequiredFields(ctx, row.ContentType, row.GuideCategory, validationFields); err != nil {
		return gen.ScheduleContentRow{}, err
	}

	var content gen.ScheduleContentRow
	runSchedule := func(q *gen.Queries) error {
		// Same transactional wall-projection invariant as publish (§79).
		if liveStory {
			if err := s.syncStoryMeta(ctx, q, id, storySource, storyTarget, storyFields); err != nil {
				return err
			}
		}
		var err error
		content, err = q.ScheduleContent(ctx, gen.ScheduleContentParams{
			PublishAt: pgtype.Timestamptz{Time: publishAt, Valid: true},
			ID:        id,
		})
		if err != nil {
			return fmt.Errorf("scheduling content: %w", err)
		}
		return nil
	}
	if s.db != nil {
		err = db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error { return runSchedule(q) })
	} else {
		err = runSchedule(s.write)
	}
	if err != nil {
		return gen.ScheduleContentRow{}, err
	}

	// status='scheduled' content is not indexable — re-sync removes any stale
	// published doc until the scheduled_publish task fires (which re-indexes
	// again on the published transition). Fire-and-forget.
	worker.EnqueueSearchIndexSync(ctx, "content", id)

	// §127 A2: scheduling a live row pulls it out of public-live — tombstone
	// the projected feed.post; the scheduled_publish transition re-projects.
	if row.Status == StatusPublished && row.Visibility == VisibilityPublic {
		s.emitAtprotoDelete(ctx, id)
	}

	// §126 M2: scheduling likewise pulls the object out of the federatable
	// set — Delete fans out if it was previously delivered.
	worker.EnqueueFederationFanout(ctx, id)

	return content, nil
}

// applyGuideCategoryInput normalizes and validates an incoming
// guide_category: empty strings mean "uncategorized" (normalized to nil),
// the category applies only when contentType == 'guide', and the slug must
// exist in the admin-configured set. Validation is skipped when no checker
// is wired (tests).
func (s *Service) applyGuideCategoryInput(ctx context.Context, category **string, contentType string) error {
	if *category == nil {
		return nil
	}

	cat := strings.TrimSpace(**category)
	if cat == "" {
		*category = nil
		return nil
	}

	if contentType != TypeGuide {
		return fmt.Errorf("%w %q applies only to guide content", ErrInvalidGuideCategory, cat)
	}

	if s.guideCatCheck == nil {
		*category = &cat
		return nil
	}

	exists, err := s.guideCatCheck.GuideCategoryExists(ctx, cat)
	if err != nil {
		return fmt.Errorf("checking guide category: %w", err)
	}

	if !exists {
		return fmt.Errorf("%w %q is not a registered category", ErrInvalidGuideCategory, cat)
	}

	*category = &cat

	return nil
}

// validateRequiredFields enforces is_required custom fields on publish and
// schedule transitions (§23/§25 / BUG-CE-009). Groups assigned to the
// "content_type", "content_type:{slug}", and "content_type:guide:{category}"
// entity classes are unioned; every is_required key must hold a non-empty
// value in field_values.
func (s *Service) validateRequiredFields(ctx context.Context, contentType string, guideCategory *string, fieldValues []byte) error {
	// §14 list amendment: a published listicle needs ≥1 item — the composer
	// gates this client-side; the server gate covers API-authored drafts.
	// Placed first so it never touches the DB for the common empty case.
	if contentType == TypeList {
		var fv struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal(fieldValues, &fv)
		if len(fv.Items) == 0 {
			return fmt.Errorf("%w: %s", ErrMissingRequiredFields, "items")
		}
	}

	classes := []string{"content_type", "content_type:" + contentType}
	if contentType == TypeGuide && guideCategory != nil && *guideCategory != "" {
		classes = append(classes, "content_type:guide:"+*guideCategory)
	}

	var required []string
	seenGroups := map[pgtype.UUID]bool{}

	for _, class := range classes {
		groups, err := s.read.ListCustomFieldGroupsAndEntityClass(ctx, class)
		if err != nil {
			return fmt.Errorf("listing field groups for required-field check: %w", err)
		}

		for _, g := range groups {
			// A group may surface under several entity classes — dedupe so
			// its fields are fetched once.
			if seenGroups[g.ID] {
				continue
			}
			seenGroups[g.ID] = true

			fields, err := s.read.ListCustomFieldsByGroup(ctx, g.ID)
			if err != nil {
				return fmt.Errorf("listing custom fields for required-field check: %w", err)
			}

			for _, f := range fields {
				// Only frontend-visible fields: a required-but-hidden field
				// can't be filled by the composer, so enforcing it would
				// make publish unreachable (BUG-CE-009).
				if f.IsRequired && f.ShowInFrontend {
					required = append(required, f.Key)
				}
			}
		}
	}

	if len(required) == 0 {
		return nil
	}

	var values map[string]any
	if len(fieldValues) > 0 {
		_ = json.Unmarshal(fieldValues, &values)
	}

	var missing []string

	for _, key := range required {
		v, ok := values[key]
		if !ok || v == nil {
			missing = append(missing, key)
			continue
		}

		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) == "" {
				missing = append(missing, key)
			}
		case []any:
			if len(t) == 0 {
				missing = append(missing, key)
			}
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("%w: %s", ErrMissingRequiredFields, strings.Join(missing, ", "))
	}

	return nil
}

// IncrementContentView increments the view count of a content row.
func (s *Service) IncrementContentView(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.IncrementContentView(ctx,
		id,
	); err != nil {
		return fmt.Errorf("incrementing content view: %w", err)
	}

	return nil
}

// RecordContentViewWithDetails records a deduplicated row in
// user_content_views with country_code and session_id (Section 14 — view
// tracking), then increments the view count only when the detailed row was
// actually inserted. The user_content_views PK deduplicates per user/session
// per day; ON CONFLICT DO NOTHING prevents duplicates, and the returned
// command tag tells us whether the insert succeeded.
//
// For anonymous users, user_id is invalid and session_id is used for
// deduplication. When a new view is recorded, a corresponding platform event
// (content.viewed) is also written so Section 40 analytics (traffic sources,
// engagement) can source real-time data. The optional referrer is captured
// from the request header/body and stored in the event meta.
func (s *Service) RecordContentViewWithDetails(ctx context.Context, id, userID pgtype.UUID, sessionID, countryCode, referrer *string) error {
	tag, err := s.write.RecordContentView(ctx, gen.RecordContentViewParams{
		ContentID:   id,
		UserID:      userID,
		SessionID:   sessionID,
		CountryCode: countryCode,
	})
	if err != nil {
		return fmt.Errorf("recording content view: %w", err)
	}

	if tag.RowsAffected() == 0 {
		// Duplicate view for this user/session/day; do not increment the count.
		return nil
	}

	if err := s.write.IncrementContentView(ctx,
		id,
	); err != nil {
		return fmt.Errorf("incrementing content view: %w", err)
	}

	meta := map[string]any{}
	if referrer != nil && *referrer != "" {
		meta["referrer"] = *referrer
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshaling view event meta: %w", err)
	}

	eventType := "content.viewed"
	entityType := "content"

	if _, err := s.write.CreatePlatformEvent(ctx, gen.CreatePlatformEventParams{
		EventType:   eventType,
		UserID:      userID,
		EntityType:  &entityType,
		EntityID:    id,
		Meta:        metaBytes,
		CountryCode: countryCode,
		SessionID:   sessionID,
		IsSynthetic: false,
	}); err != nil {
		return fmt.Errorf("recording content viewed platform event: %w", err)
	}

	return nil
}

// IncrementContentCommentCount increments the denormalized comment_count on a
// content row. Called when a comment is created so feed cards (which read
// contents.comment_count) show accurate counts immediately. Ref: Section 32.
func (s *Service) IncrementContentCommentCount(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.IncrementContentCommentCount(ctx,
		id,
	); err != nil {
		return fmt.Errorf("incrementing content comment count: %w", err)
	}

	return nil
}

// DecrementContentCommentCount decrements the denormalized comment_count on a
// content row (clamped at 0). Called when a comment is removed.
func (s *Service) DecrementContentCommentCount(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.DecrementContentCommentCount(ctx,
		id,
	); err != nil {
		return fmt.Errorf("decrementing content comment count: %w", err)
	}

	return nil
}

// EnsureContentScore creates a zero-default content_scores row if one does not
// yet exist. Idempotent (ON CONFLICT DO NOTHING). Required so INNER JOIN feed
// queries do not exclude content and so the engagement worker can increment
// counts in place. Ref: Section 32, Guide §21.
func (s *Service) EnsureContentScore(ctx context.Context, contentID pgtype.UUID) error {
	if err := s.write.EnsureContentScore(ctx, contentID); err != nil {
		return fmt.Errorf("ensuring content score: %w", err)
	}

	return nil
}

// DeleteContent soft-deletes a content row, scoped to the platform.
func (s *Service) DeleteContent(ctx context.Context, id pgtype.UUID) error {
	// Fetch the row before soft-deleting so the webhook payload can carry
	// the slug/title/author (the deleted_at filter would hide it after).
	existing, err := s.read.GetContentByID(ctx,
		id,
	)
	if err != nil {
		// Non-fatal: proceed with the delete even if the pre-read fails
		// (the row may already be gone); the webhook is best-effort.
		slog.Warn("content: pre-delete fetch for webhook payload", "content_id", id.String(), "error", err)
	}

	if err := s.write.DeleteContent(ctx,
		id,
	); err != nil {
		return fmt.Errorf("deleting content: %w", err)
	}

	s.emitWebhook(ctx, "content.deleted", map[string]any{
		"content_id": id,
		"slug":       existing.Slug,
		"title":      existing.Title,
		"actor_id":   existing.AuthorID,
	})

	s.purgeEdgeContent(ctx, id, existing.ContentType, existing.Slug)

	// §127 A2: a live repo record must not outlive its canonical row. The
	// index row is the proof a record exists — firing unconditionally also
	// covers the pre-read-failure path where `existing` is zero-valued.
	s.emitAtprotoDelete(ctx, id)

	// §126 M2: remote followers get Delete{tombstone} if the object was
	// ever delivered — the task no-ops when it never left the building.
	worker.EnqueueFederationFanout(ctx, id)

	// Unified-discussion spec: the canonical discussion thread dies with
	// its content row — /thread/{slug} 404s and drops out of listings.
	s.maybeDeleteThreadAnchor(ctx, existing.ContentType, id)

	if existing.ContentType == TypeReview {
		syncProductReviewStats(ctx, existing.FieldValues)
	}

	return nil
}

// HardDeleteContent permanently removes a content row that is already
// soft-deleted (admin ?force=true — gated by admin.hard_delete). Children
// cascade via ON DELETE CASCADE; NO ACTION dependents surface as
// errpkg.ErrInUse. Returns pgx.ErrNoRows when missing and
// errpkg.ErrNotDeleted while live.
func (s *Service) HardDeleteContent(ctx context.Context, id pgtype.UUID) error {
	// Read slug+type before the row disappears so the edge purge can still
	// target the canonical URL — the soft-delete purge ran earlier, but a
	// failed purge gets retried here (ADR-134). GetContentSlugTypeAny sees
	// soft-deleted rows; GetContentByID does not.
	var slug, contentType string
	if st, err := s.read.GetContentSlugTypeAny(ctx, id); err == nil {
		slug = st.Slug
		contentType = st.ContentType
	}

	// §127: resolve the projected index rows BEFORE the delete —
	// atproto_records.content_id is ON DELETE SET NULL, so once the row
	// is gone nothing attributes the records to tombstone. The admin
	// handler resolves its own set because its ForceDelete fallback
	// bypasses this method; service callers (story AdminHardDelete et
	// al.) rely on this copy. Enqueue only after the delete confirms.
	atprotoRecs, aerr := s.write.GetAtprotoRecordsByContent(ctx, id)
	if aerr != nil {
		slog.Warn("content: atproto record lookup before hard delete failed",
			"content_id", id.String(), "error", aerr)
	}

	affected, err := s.write.HardDeleteContent(ctx, id)
	if err != nil {
		if errpkg.IsFKViolation(err) {
			return errpkg.ErrInUse
		}

		return fmt.Errorf("hard deleting content: %w", err)
	}

	if affected == 0 {
		exists, err := s.read.ContentExistsAny(ctx, id)
		if err != nil {
			return fmt.Errorf("check content exists: %w", err)
		}

		if !exists {
			return pgx.ErrNoRows
		}

		return errpkg.ErrNotDeleted
	}

	s.purgeEdgeContent(ctx, id, contentType, slug)

	for _, rec := range atprotoRecs {
		worker.EnqueueAtprotoDeleteRecord(ctx, rec.AccountID, rec.Uri)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Content Revisions
// ---------------------------------------------------------------------------

// ListContentRevisions returns the full revision history for a content row,
// newest first. Platform-scoped for defense-in-depth (BUG-012).
func (s *Service) ListContentRevisions(ctx context.Context, contentID pgtype.UUID) ([]gen.ContentRevision, error) {
	revisions, err := s.read.ListContentRevisions(ctx,

		contentID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing content revisions: %w", err)
	}

	return revisions, nil
}

// GetContentRevision returns a specific revision by ID. Platform-scoped for
// defense-in-depth (BUG-012).
func (s *Service) GetContentRevision(ctx context.Context, id, contentID pgtype.UUID) (gen.ContentRevision, error) {
	revision, err := s.read.GetContentRevision(ctx, gen.GetContentRevisionParams{
		ID:        id,
		ContentID: contentID,
	})
	if err != nil {
		return gen.ContentRevision{}, fmt.Errorf("getting content revision: %w", err)
	}

	return revision, nil
}

// requireContentReview reports whether the platform forces publish/schedule
// writes through the in_review moderation queue
// (content.require_content_review, Rule 3). Falls back to false when the
// settings reader is unwired.
func (s *Service) requireContentReview(ctx context.Context) bool {
	return s.settings != nil && s.settings.GetBoolOr(ctx, "content.require_content_review", false)
}

// ---------------------------------------------------------------------------
// Space Pinned Posts
// ---------------------------------------------------------------------------

// PinContent pins a content row to a space. The pinnedBy user and position
// are recorded. If the content is already pinned, the unique constraint
// prevents a duplicate.
//
// §80 curation amendment: pinning expresses "this belongs here", so content
// not yet directly assigned is auto-assigned additively (is_primary=false)
// in the same transaction as the pin — the moderator pinning a geo-scoped
// library row is unambiguously exercising editorial authority over the
// space, and the assignment is exactly the anchoring outcome pinning
// intends. Content that does not exist at all fails content_not_in_space.
// A zero or negative position appends after the current maximum so
// curators pinning from outside the pinned-list UI need not read it first.
func (s *Service) PinContent(ctx context.Context, spaceID, contentID, pinnedBy pgtype.UUID, position int32) (gen.SpacePinnedPost, error) {
	run := func(q *gen.Queries) (gen.SpacePinnedPost, error) {
		inSpace, err := q.IsContentInSpace(ctx, gen.IsContentInSpaceParams{
			SpaceID:   spaceID,
			ContentID: contentID,
		})
		if err != nil {
			return gen.SpacePinnedPost{}, fmt.Errorf("checking content space membership: %w", err)
		}

		if !inSpace {
			exists, err := q.ContentExistsAny(ctx, contentID)
			if err != nil {
				return gen.SpacePinnedPost{}, fmt.Errorf("checking content existence: %w", err)
			}
			if !exists {
				return gen.SpacePinnedPost{}, fmt.Errorf("content_not_in_space: content %s does not exist", contentID.String())
			}
			if err := q.EnsureContentSpace(ctx, gen.EnsureContentSpaceParams{
				ContentID: contentID,
				SpaceID:   spaceID,
			}); err != nil {
				return gen.SpacePinnedPost{}, fmt.Errorf("auto-assigning content to space: %w", err)
			}
		}

		maxPinned := 5
		if s.settings != nil {
			maxPinned = s.settings.GetIntOr(ctx, "spaces.max_pinned_posts", 5)
		}

		if maxPinned > 0 {
			existing, err := q.ListPinnedContent(ctx, spaceID)
			if err != nil {
				return gen.SpacePinnedPost{}, fmt.Errorf("checking pinned count: %w", err)
			}

			if len(existing) >= maxPinned {
				return gen.SpacePinnedPost{}, fmt.Errorf("max_pinned_posts_reached: space already has %d pinned posts (limit %d)", len(existing), maxPinned)
			}
		}

		if position <= 0 {
			maxPos, err := q.MaxPinnedPositionInSpace(ctx, spaceID)
			if err != nil {
				return gen.SpacePinnedPost{}, fmt.Errorf("resolving pin append position: %w", err)
			}
			position = maxPos + 1
		}

		pin, err := q.PinContentToSpace(ctx, gen.PinContentToSpaceParams{
			SpaceID:   spaceID,
			ContentID: contentID,
			PinnedBy:  pinnedBy,
			Position:  position,
		})
		if err != nil {
			return gen.SpacePinnedPost{}, fmt.Errorf("pinning content to space: %w", err)
		}

		return pin, nil
	}

	// The auto-assign insert and the pin commit atomically — a mid-flow
	// failure must not leave content assigned-but-unpinned (or the reverse).
	// The nil-guard keeps bare Service{read, write} test doubles working.
	if s.db != nil {
		var pin gen.SpacePinnedPost
		err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
			var err error
			pin, err = run(q)
			return err
		})
		return pin, err
	}
	return run(s.write)
}

// UnpinContent removes a pin from a space.
func (s *Service) UnpinContent(ctx context.Context, spaceID, contentID pgtype.UUID) error {
	if err := s.write.UnpinContentFromSpace(ctx, gen.UnpinContentFromSpaceParams{
		SpaceID:   spaceID,
		ContentID: contentID,
	}); err != nil {
		return fmt.Errorf("unpinning content from space: %w", err)
	}

	return nil
}

// ListPinnedContent returns all pinned posts for a space, ordered by position.
func (s *Service) ListPinnedContent(ctx context.Context, spaceID pgtype.UUID) ([]gen.SpacePinnedPost, error) {
	pins, err := s.read.ListPinnedContent(ctx, spaceID)
	if err != nil {
		return nil, fmt.Errorf("listing pinned content: %w", err)
	}

	return pins, nil
}

// ListPinnedContentBySpace returns the pinned content rows for a space in pin
// order — the full content payload the space hub's Pinned tab renders, not
// just pin metadata. Visibility is gated by the supplied filter so guests
// never see members/private pins.
func (s *Service) ListPinnedContentBySpace(ctx context.Context, spaceID pgtype.UUID, filter visibility.VisibilityFilter) ([]gen.ListPinnedContentBySpaceRow, error) {
	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	rows, err := s.read.ListPinnedContentBySpace(ctx, gen.ListPinnedContentBySpaceParams{
		SpaceID:           spaceID,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing pinned content by space: %w", err)
	}

	return rows, nil
}

// IsContentPinned returns true if the given content is pinned to the space.
func (s *Service) IsContentPinned(ctx context.Context, spaceID, contentID pgtype.UUID) (bool, error) {
	pinned, err := s.read.IsContentPinned(ctx, gen.IsContentPinnedParams{
		SpaceID:   spaceID,
		ContentID: contentID,
	})
	if err != nil {
		return false, fmt.Errorf("checking if content is pinned: %w", err)
	}

	return pinned, nil
}

// ---------------------------------------------------------------------------
// Reactions
// ---------------------------------------------------------------------------

// ListReactionTypes returns all reaction types for a platform, ordered by position.
func (s *Service) ListReactionTypes(ctx context.Context) ([]gen.ReactionType, error) {
	types, err := s.read.ListReactionTypes(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing reaction types: %w", err)
	}

	return types, nil
}

// GetReactionType returns a single reaction type by platform and key.
func (s *Service) GetReactionType(ctx context.Context, key string) (gen.ReactionType, error) {
	rt, err := s.read.GetReactionType(ctx,

		key,
	)
	if err != nil {
		return gen.ReactionType{}, fmt.Errorf("getting reaction type: %w", err)
	}

	return rt, nil
}

// CreateReactionType creates a new reaction type with the given key, emoji,
// label, and position for a specific platform.
func (s *Service) CreateReactionType(ctx context.Context, key, emoji, label string, enabled bool, position int32) (gen.ReactionType, error) {
	rt, err := s.write.CreateReactionType(ctx, gen.CreateReactionTypeParams{
		Key:      key,
		Emoji:    emoji,
		Label:    label,
		Enabled:  enabled,
		Position: position,
	})
	if err != nil {
		return gen.ReactionType{}, fmt.Errorf("creating reaction type: %w", err)
	}

	return rt, nil
}

// UpdateReactionType updates an existing reaction type by platform and key.
func (s *Service) UpdateReactionType(ctx context.Context, key, emoji, label string, enabled bool, position int32) (gen.ReactionType, error) {
	rt, err := s.write.UpdateReactionType(ctx, gen.UpdateReactionTypeParams{
		Emoji:    emoji,
		Label:    label,
		Enabled:  enabled,
		Position: position,

		Key: key,
	})
	if err != nil {
		return gen.ReactionType{}, fmt.Errorf("updating reaction type: %w", err)
	}

	return rt, nil
}

// DeleteReactionType removes a reaction type by key, then deletes the
// reaction rows that referenced it. The reactions_reaction_key_fkey
// constraint was dropped (migration 000954) so achievement reactions can
// use emoji keys — orphan cleanup is now explicit, committed atomically
// with the type delete.
func (s *Service) DeleteReactionType(ctx context.Context, key string) error {
	return db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.DeleteReactionType(ctx, key); err != nil {
			return fmt.Errorf("deleting reaction type: %w", err)
		}

		if err := q.DeleteReactionsByKey(ctx, key); err != nil {
			return fmt.Errorf("deleting reactions for key: %w", err)
		}

		return nil
	})
}

// AddReaction adds a reaction from a user to an entity. One reaction per
// user per entity (migration 001023): re-adding the same key is an idempotent
// no-op, and adding a different key switches the existing row to the new key
// instead of stacking a second reaction. The returned row's PreviousKey
// distinguishes the three outcomes: NULL = fresh insert, same key = no-op,
// different key = switch.
func (s *Service) AddReaction(ctx context.Context, entityType string, entityID, userID pgtype.UUID, reactionKey string) (gen.AddReactionRow, error) {
	reaction, err := s.write.AddReaction(ctx, gen.AddReactionParams{
		EntityType:  entityType,
		EntityID:    entityID,
		UserID:      userID,
		ReactionKey: reactionKey,
	})
	if err != nil {
		return gen.AddReactionRow{}, fmt.Errorf("adding reaction: %w", err)
	}

	// ADR-136: the content author earns reaction.added points (self-reacts
	// excluded). A switch reverts the previous key's award before awarding
	// the new key so the author never holds points for a reaction that no
	// longer exists. Same-key no-ops award nothing.
	if entityType == "content" {
		if authorID, aerr := s.read.GetContentAuthorID(ctx, entityID); aerr == nil && authorID.Valid && authorID != userID {
			switched := reaction.PreviousKey != nil && *reaction.PreviousKey != reactionKey
			if switched {
				s.emitReactionRevert(ctx, entityID, userID, authorID, *reaction.PreviousKey)
			}
			if reaction.PreviousKey == nil || switched {
				s.emitReactionAward(ctx, entityID, userID, authorID, reactionKey, reaction.CreatedAt.Time.UnixMicro())
			}
		}
	}

	return reaction, nil
}

// emitReactionRevert reverses the reaction.added award for the given
// (entity, reactor, key) tuple — used when a reaction is removed or switched
// to a different key.
func (s *Service) emitReactionRevert(ctx context.Context, entityID, userID, authorID pgtype.UUID, reactionKey string) {
	prefix := reactionRefPrefix(entityID, userID, reactionKey)
	if priorRef, lerr := s.write.GetLatestActivityEventReferenceByPrefixAndKey(ctx,
		gen.GetLatestActivityEventReferenceByPrefixAndKeyParams{ActivityKey: wallet.ActivityKeyReactionAdded, Prefix: prefix + "%"}); lerr == nil {
		s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionReverted, priorRef+":undo",
			map[string]interface{}{"undoes_key": wallet.ActivityKeyReactionAdded, "undoes": priorRef})
	} else if !errors.Is(lerr, pgx.ErrNoRows) {
		slog.Warn("content: prior reaction award lookup failed", "prefix", prefix, "error", lerr)
	}
}

// reactionRefPrefix is the dedupe namespace for one (entity, reactor, key)
// tuple of reaction point events.
func reactionRefPrefix(entityID, userID pgtype.UUID, reactionKey string) string {
	return "reaction:" + entityID.String() + ":" + userID.String() + ":" + reactionKey + ":"
}

// emitReactionAward emits reaction.added with the reaction row's
// created_at as the transition marker — unique per physical insert and
// replay-safe (re-adds after removal get a fresh row + timestamp).
func (s *Service) emitReactionAward(ctx context.Context, entityID, userID, authorID pgtype.UUID, reactionKey string, createdMicro int64) {
	prefix := reactionRefPrefix(entityID, userID, reactionKey)
	s.emitActivity(ctx, authorID, wallet.ActivityKeyReactionAdded, fmt.Sprintf("%s%d", prefix, createdMicro), nil)
}

// RemoveReaction removes a user's reaction from an entity. Returns whether
// a row was actually deleted so callers only decrement the engagement
// counter on a real removal (E-003).
func (s *Service) RemoveReaction(ctx context.Context, entityType string, entityID, userID pgtype.UUID, reactionKey string) (bool, error) {
	rows, err := s.write.RemoveReaction(ctx, gen.RemoveReactionParams{
		EntityType:  entityType,
		EntityID:    entityID,
		UserID:      userID,
		ReactionKey: reactionKey,
	})
	if err != nil {
		return false, fmt.Errorf("removing reaction: %w", err)
	}

	// ADR-136: removing a reaction reverts its award. undoes targets the
	// most recent reaction.added event for this (entity, reactor, key);
	// processing skips cleanly if it never credited.
	if rows > 0 && entityType == "content" {
		if authorID, aerr := s.read.GetContentAuthorID(ctx, entityID); aerr == nil && authorID.Valid && authorID != userID {
			s.emitReactionRevert(ctx, entityID, userID, authorID, reactionKey)
		}
	}

	return rows > 0, nil
}

// CanReactToContent reports whether the (authenticated) viewer may see —
// and therefore react to — the content. Mirrors the comments visibility
// cascade (C-001): published, not deleted/auto-hidden, live public or
// member space, and the contents.visibility axis (private = author only).
// Reactions on invisible or nonexistent content must not exist (E-002).
func (s *Service) CanReactToContent(ctx context.Context, contentID, userID pgtype.UUID) (bool, error) {
	visible, err := s.read.IsContentVisibleToUser(ctx, gen.IsContentVisibleToUserParams{
		ContentID: contentID,
		UserID:    userID,
	})
	if err != nil {
		return false, fmt.Errorf("checking content visibility for reaction: %w", err)
	}

	return visible, nil
}

// CanViewContentReactions is the guest-aware variant used by the public
// reaction-counts read — 'members' content stays hidden from anonymous
// viewers (same predicate as CanViewComments, §49).
func (s *Service) CanViewContentReactions(ctx context.Context, contentID, viewerID pgtype.UUID, authed bool) (bool, error) {
	visible, err := s.read.CanViewComments(ctx, gen.CanViewCommentsParams{
		ContentID: contentID,
		UserID:    viewerID,
		Authed:    authed,
	})
	if err != nil {
		return false, fmt.Errorf("checking content visibility for reactions: %w", err)
	}

	return visible, nil
}

// ListReactorsByEntity returns the "who reacted" rows (user display info
// per reaction) for the ReactionRail popover.
func (s *Service) ListReactorsByEntity(ctx context.Context, entityType string, entityID pgtype.UUID, reactionKey *string, limit, offset int32) ([]gen.ListReactorsByEntityRow, error) {
	key := ""
	if reactionKey != nil {
		key = *reactionKey
	}
	rows, err := s.read.ListReactorsByEntity(ctx, gen.ListReactorsByEntityParams{
		EntityType:  entityType,
		EntityID:    entityID,
		ReactionKey: key,
		PageLimit:   limit,
		PageOffset:  offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing reactors: %w", err)
	}
	return rows, nil
}

// CountReactionsByEntity returns reaction counts grouped by reaction key.
func (s *Service) CountReactionsByEntity(ctx context.Context, entityType string, entityID pgtype.UUID) ([]gen.CountReactionsByEntityRow, error) {
	counts, err := s.read.CountReactionsByEntity(ctx, gen.CountReactionsByEntityParams{
		EntityType: entityType,
		EntityID:   entityID,
	})
	if err != nil {
		return nil, fmt.Errorf("counting reactions by entity: %w", err)
	}

	return counts, nil
}

// GetUserReactions returns all reactions a specific user has on an entity.
func (s *Service) GetUserReactions(ctx context.Context, entityType string, entityID, userID pgtype.UUID) ([]gen.GetUserReactionsRow, error) {
	reactions, err := s.read.GetUserReactions(ctx, gen.GetUserReactionsParams{
		EntityType: entityType,
		EntityID:   entityID,
		UserID:     userID,
	})
	if err != nil {
		return nil, fmt.Errorf("getting user reactions: %w", err)
	}

	return reactions, nil
}

// ViewerContentState is the caller's interaction state for one content item.
type ViewerContentState struct {
	ReactionKeys []string `json:"reaction_keys"`
	Bookmarked   bool     `json:"bookmarked"`
	Vote         int      `json:"vote"`
}

// GetViewerContentStates returns the caller's reaction keys + bookmark + vote
// state for a batch of content ids in three queries. Backs GET /me/content-states so
// card lists resolve all per-item viewer state in one round-trip instead of
// firing /reactions/me + /bookmark per card.
func (s *Service) GetViewerContentStates(ctx context.Context, userID pgtype.UUID, ids []pgtype.UUID) (map[string]*ViewerContentState, error) {
	states := make(map[string]*ViewerContentState, len(ids))

	reactionRows, err := s.read.GetUserReactionsForContents(ctx, gen.GetUserReactionsForContentsParams{
		UserID: userID,
		Ids:    ids,
	})
	if err != nil {
		return nil, fmt.Errorf("getting batch user reactions: %w", err)
	}

	for _, row := range reactionRows {
		st := states[row.EntityID.String()]
		if st == nil {
			st = &ViewerContentState{}
			states[row.EntityID.String()] = st
		}

		st.ReactionKeys = append(st.ReactionKeys, row.ReactionKey)
	}

	bookmarked, err := s.read.ListBookmarkedContentIDs(ctx, gen.ListBookmarkedContentIDsParams{
		UserID: userID,
		Ids:    ids,
	})
	if err != nil {
		return nil, fmt.Errorf("getting batch bookmarks: %w", err)
	}

	for _, entityID := range bookmarked {
		st := states[entityID.String()]
		if st == nil {
			st = &ViewerContentState{}
			states[entityID.String()] = st
		}

		st.Bookmarked = true
	}

	votes, err := s.read.GetUserVotesForContents(ctx, gen.GetUserVotesForContentsParams{
		UserID: userID,
		Ids:    ids,
	})
	if err != nil {
		return nil, fmt.Errorf("getting batch user votes: %w", err)
	}

	for _, row := range votes {
		st := states[row.ContentID.String()]
		if st == nil {
			st = &ViewerContentState{}
			states[row.ContentID.String()] = st
		}

		st.Vote = int(row.Value)
	}

	return states, nil
}

// ---------------------------------------------------------------------------
// JSON-LD Templates
// ---------------------------------------------------------------------------

// GetJSONLDTemplate returns the active JSON-LD template for a content type
// within a platform.
func (s *Service) GetJSONLDTemplate(ctx context.Context, contentType string) (gen.ContentTypeJsonldTemplate, error) {
	tmpl, err := s.read.GetJSONLDTemplate(ctx,

		contentType,
	)
	if err != nil {
		return gen.ContentTypeJsonldTemplate{}, fmt.Errorf("getting JSON-LD template: %w", err)
	}

	return tmpl, nil
}

// ResolveJSONLD fetches the active admin-managed JSON-LD template for the
// given content type, interpolates the supplied field values into the
// {{field_key}} placeholders, and returns the ready-to-emit JSON-LD. When no
// active template exists for the content type, it returns (nil, nil) so the
// caller can fall back to a hardcoded generator (Section 14, Section 26).
func (s *Service) ResolveJSONLD(ctx context.Context, contentType string, fields map[string]string) (json.RawMessage, error) {
	tmpl, err := s.GetJSONLDTemplate(ctx, contentType)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}

		return nil, err
	}

	body, err := seo.InterpolateJSONLD(tmpl.Template, fields)
	if err != nil {
		return nil, fmt.Errorf("interpolating JSON-LD template for %q: %w", contentType, err)
	}

	return body, nil
}

// ListJSONLDTemplates returns all JSON-LD templates for a platform, optionally
// filtered by q (matches content_type or template body).
func (s *Service) ListJSONLDTemplates(ctx context.Context, q pgtype.Text) ([]gen.ContentTypeJsonldTemplate, error) {
	templates, err := s.read.ListJSONLDTemplates(ctx, q.String)
	if err != nil {
		return nil, fmt.Errorf("listing JSON-LD templates: %w", err)
	}

	return templates, nil
}

// UpsertJSONLDTemplate creates or updates a JSON-LD template for a content
// type within a platform.
func (s *Service) UpsertJSONLDTemplate(ctx context.Context, contentType string, template []byte, isActive bool) (gen.ContentTypeJsonldTemplate, error) {
	tmpl, err := s.write.UpsertJSONLDTemplate(ctx, gen.UpsertJSONLDTemplateParams{
		ContentType: contentType,
		Template:    template,
		IsActive:    isActive,
	})
	if err != nil {
		return gen.ContentTypeJsonldTemplate{}, fmt.Errorf("upserting JSON-LD template: %w", err)
	}

	return tmpl, nil
}

// DeleteJSONLDTemplate removes a JSON-LD template by ID, scoped to platform.
func (s *Service) DeleteJSONLDTemplate(ctx context.Context, id pgtype.UUID) error {
	if err := s.write.DeleteJSONLDTemplate(ctx,
		id,
	); err != nil {
		return fmt.Errorf("deleting JSON-LD template: %w", err)
	}

	return nil
}

// ---------------------------------------------------------------------------
// Content Scores
// ---------------------------------------------------------------------------

// UpsertContentScore creates or updates the score row for a content item.
func (s *Service) UpsertContentScore(ctx context.Context, contentID pgtype.UUID, voteScore, commentCount, viewCount, bookmarkCount int32, velocityScore pgtype.Numeric) (gen.ContentScore, error) {
	score, err := s.write.UpsertContentScore(ctx, gen.UpsertContentScoreParams{
		ContentID:     contentID,
		VoteScore:     voteScore,
		CommentCount:  commentCount,
		ViewCount:     viewCount,
		BookmarkCount: bookmarkCount,
		VelocityScore: velocityScore,
	})
	if err != nil {
		return gen.ContentScore{}, fmt.Errorf("upserting content score: %w", err)
	}

	return gen.ContentScore{
		ContentID:          score.ContentID,
		VoteScore:          score.VoteScore,
		CommentCount:       score.CommentCount,
		ViewCount:          score.ViewCount,
		BookmarkCount:      score.BookmarkCount,
		VelocityScore:      score.VelocityScore,
		ReactionCount:      score.ReactionCount,
		RelevanceEmbedding: score.RelevanceEmbedding,
		LastScoredAt:       score.LastScoredAt,
	}, nil
}

// GetContentScore returns the score row for a content item.
func (s *Service) GetContentScore(ctx context.Context, contentID pgtype.UUID) (gen.ContentScore, error) {
	score, err := s.read.GetContentScore(ctx, contentID)
	if err != nil {
		return gen.ContentScore{}, fmt.Errorf("getting content score: %w", err)
	}

	return gen.ContentScore{
		ContentID:          score.ContentID,
		VoteScore:          score.VoteScore,
		CommentCount:       score.CommentCount,
		ViewCount:          score.ViewCount,
		BookmarkCount:      score.BookmarkCount,
		VelocityScore:      score.VelocityScore,
		ReactionCount:      score.ReactionCount,
		RelevanceEmbedding: score.RelevanceEmbedding,
		LastScoredAt:       score.LastScoredAt,
	}, nil
}

// ---------------------------------------------------------------------------
// Content Tags
// ---------------------------------------------------------------------------

// AddContentTag associates a tag with content. Idempotent (ON CONFLICT DO NOTHING).
func (s *Service) AddContentTag(ctx context.Context, contentID, tagID pgtype.UUID) error {
	if err := s.write.AddContentTag(ctx, gen.AddContentTagParams{
		ContentID: contentID,
		TagID:     tagID,
	}); err != nil {
		return fmt.Errorf("adding content tag: %w", err)
	}

	return nil
}

// RemoveContentTag disassociates a tag from content.
func (s *Service) RemoveContentTag(ctx context.Context, contentID, tagID pgtype.UUID) error {
	if err := s.write.RemoveContentTag(ctx, gen.RemoveContentTagParams{
		ContentID: contentID,
		TagID:     tagID,
	}); err != nil {
		return fmt.Errorf("removing content tag: %w", err)
	}

	return nil
}

// ListContentTags returns all tags associated with the given content.
func (s *Service) ListContentTags(ctx context.Context, contentID pgtype.UUID) ([]gen.ListContentTagsRow, error) {
	tags, err := s.read.ListContentTags(ctx, contentID)
	if err != nil {
		return nil, fmt.Errorf("listing content tags: %w", err)
	}

	return tags, nil
}

// ListContentByTag returns published content items tagged with the given tag.
// The cursor is a composite (created_at, id) pair to avoid skipping items
// that share the same created_at timestamp. Ref: §4.1.
// Visibility is gated by the supplied filter.
func (s *Service) ListContentByTag(ctx context.Context, tagID pgtype.UUID, cursorCreatedAt pgtype.Timestamptz, cursorID pgtype.UUID, limit int32, filter visibility.VisibilityFilter) ([]gen.ListContentByTagRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	requesterID, canSeeUnpublished, canSeeMembers, canSeePrivate := filter.Params()

	contents, err := s.read.ListContentByTag(ctx, gen.ListContentByTagParams{
		TagID: tagID,

		CursorCreatedAt:   cursorCreatedAt,
		CursorID:          cursorID,
		PageLimit:         limit,
		RequesterID:       requesterID,
		CanSeeUnpublished: canSeeUnpublished,
		CanSeeMembers:     canSeeMembers,
		CanSeePrivate:     canSeePrivate,
	})
	if err != nil {
		return nil, fmt.Errorf("listing content by tag: %w", err)
	}

	return contents, nil
}

// ---------------------------------------------------------------------------
// Content Shares
// ---------------------------------------------------------------------------

// ShareContent records a share event and returns the created share.
func (s *Service) ShareContent(ctx context.Context, contentID, userID pgtype.UUID, platform string) (gen.ContentShare, error) {
	if platform == "" {
		platform = "link"
	}

	share, err := s.write.CreateContentShare(ctx, gen.CreateContentShareParams{
		ContentID: contentID,
		UserID:    userID,
		Platform:  platform,
	})
	if err != nil {
		return gen.ContentShare{}, fmt.Errorf("sharing content: %w", err)
	}

	return share, nil
}

// CountContentShares returns the total share count for content.
func (s *Service) CountContentShares(ctx context.Context, contentID pgtype.UUID) (int32, error) {
	count, err := s.read.CountContentShares(ctx,

		contentID,
	)
	if err != nil {
		return 0, fmt.Errorf("counting content shares: %w", err)
	}

	return count, nil
}

// ---------------------------------------------------------------------------
// Bookmarks
// ---------------------------------------------------------------------------

// CreateBookmark saves a bookmark for the given entity. Idempotent — upserts
// folder. folderID is the optional FK to bookmark_folders (BL-011); pass a
// zero pgtype.UUID for "unfiled". When folder is empty, the default folder
// is resolved from the entity/content type and created lazily.
func (s *Service) CreateBookmark(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID, folder string, folderID pgtype.UUID) (gen.CreateBookmarkRow, error) {
	contentType := ""

	if entityType == EntityContent || entityType == TypeBlogPost {
		c, err := s.read.GetContentByID(ctx,
			entityID,
		)

		switch {
		case err == nil:
			contentType = c.ContentType
		case errors.Is(err, pgx.ErrNoRows):
			// nothing to do; contentType stays empty
		default:
			slog.Warn("content: failed to look up content type for bookmark folder", "error", err)
		}
	}

	if folder == "" {
		if s.folderResolver != nil {
			f, err := s.folderResolver.Resolve(ctx, userID, entityType, contentType)
			if err == nil && f.ID != "" {
				folder = f.Name

				var fid pgtype.UUID
				if scanErr := fid.Scan(f.ID); scanErr == nil {
					folderID = fid
				}
			} else if err != nil {
				slog.Warn("content: failed to resolve default bookmark folder", "error", err)
			}
		}

		if folder == "" {
			folder = "default"
		}
	}

	bm, err := s.write.CreateBookmark(ctx, gen.CreateBookmarkParams{
		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
		Folder:     folder,
		FolderID:   folderID,
	})
	if err != nil {
		return gen.CreateBookmarkRow{}, fmt.Errorf("creating bookmark: %w", err)
	}

	// Gamification v2 — typed-save activity keys feed save badges
	// (Opportunity Hunter, Service Seeker). Deduped per entity.
	switch contentType {
	case TypeJobListing:
		s.emitActivity(ctx, userID, "job.saved", "job.saved:"+entityID.String(), nil)
	case TypeServiceListing:
		s.emitActivity(ctx, userID, "service.saved", "service.saved:"+entityID.String(), nil)
	}

	return bm, nil
}

// SetBookmarkFolder moves an existing bookmark into a folder (BL-011).
// Pass a zero pgtype.UUID to unfile the bookmark. Platform-scoped for
// defense-in-depth (BE-05).
func (s *Service) SetBookmarkFolder(ctx context.Context, userID pgtype.UUID, entityType string, entityID, folderID pgtype.UUID) error {
	if err := s.write.SetBookmarkFolder(ctx, gen.SetBookmarkFolderParams{
		FolderID: folderID,

		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
	}); err != nil {
		return fmt.Errorf("setting bookmark folder: %w", err)
	}

	return nil
}

// ValidateFolderOwnership checks that a bookmark folder belongs to the given
// user and platform. Returns nil if the folder exists and is owned by the user.
// Returns ErrNotFound if the folder does not exist or is owned by another user.
// A zero/invalid folderID is treated as "unfiled" and returns nil (BL-013).
func (s *Service) ValidateFolderOwnership(ctx context.Context, folderID, userID pgtype.UUID) error {
	if !folderID.Valid || folderID.Bytes == [16]byte{} {
		return nil
	}

	_, err := s.read.GetBookmarkFolder(ctx, gen.GetBookmarkFolderParams{
		ID: folderID,

		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("%w: folder not owned by user", errpkg.ErrNotFound)
	}

	return nil
}

// RemoveBookmark deletes a user's bookmark for the given entity.
// Platform-scoped for defense-in-depth (BE-05).
func (s *Service) RemoveBookmark(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) error {
	if err := s.write.DeleteBookmark(ctx, gen.DeleteBookmarkParams{
		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
	}); err != nil {
		return fmt.Errorf("deleting bookmark: %w", err)
	}

	return nil
}

// IsBookmarked checks if a user has bookmarked the given entity.
func (s *Service) IsBookmarked(ctx context.Context, userID pgtype.UUID, entityType string, entityID pgtype.UUID) (bool, error) {
	result, err := s.read.IsBookmarked(ctx, gen.IsBookmarkedParams{
		UserID:     userID,
		EntityType: entityType,
		EntityID:   entityID,
	})
	if err != nil {
		return false, fmt.Errorf("checking bookmark: %w", err)
	}

	return result, nil
}

// ListBookmarks returns all bookmarks for a user.
func (s *Service) ListBookmarks(ctx context.Context, userID pgtype.UUID, limit, offset int32) ([]gen.ListBookmarksByUserRow, error) {
	if limit <= 0 || limit > MaxPageSize {
		limit = DefaultPageSize
	}

	bms, err := s.read.ListBookmarksByUser(ctx, gen.ListBookmarksByUserParams{
		UserID:     userID,
		PageLimit:  limit,
		PageOffset: offset,
	})
	if err != nil {
		return nil, fmt.Errorf("listing bookmarks: %w", err)
	}

	return bms, nil
}

// ---------------------------------------------------------------------------
// Related Content (pgvector cosine similarity)
// ---------------------------------------------------------------------------

// GetRelatedContent returns up to limit content items most similar to the given
// content, ranked by cosine distance on the relevance_embedding vector.
// An empty contentType returns related items across all types.
func (s *Service) GetRelatedContent(ctx context.Context, excludeID pgtype.UUID, embedding pgvector.Vector, contentType string, limit int32) ([]gen.GetRelatedContentRow, error) {
	if limit <= 0 || limit > 12 {
		limit = 12
	}

	contents, err := s.read.GetRelatedContent(ctx, gen.GetRelatedContentParams{
		ExcludeID:   excludeID,
		Embedding:   &embedding,
		ContentType: contentType,
		PageLimit:   limit,
	})
	if err != nil {
		return nil, fmt.Errorf("getting related content: %w", err)
	}

	return contents, nil
}

// ---------------------------------------------------------------------------
// Content Spaces (multi-space assignment — Section 14)
// ---------------------------------------------------------------------------

// GetContentSpaces returns all space assignments for a content item, with
// the primary space first (Section 14: content_spaces).
func (s *Service) GetContentSpaces(ctx context.Context, contentID pgtype.UUID) ([]gen.GetContentSpacesRow, error) {
	return s.read.GetContentSpaces(ctx, contentID)
}

// UpdateContentSpaces replaces the full set of space assignments for a
// content item. The primary space is mirrored on contents.space_id and
// contents.geo_space_id for backward-compatible queries, and a
// content_spaces row is inserted for each assigned space (exactly one with
// is_primary = true). All space IDs are verified to exist in the platform
// before the transaction commits (BUG-018). The entire operation runs in a
// transaction.
func (s *Service) UpdateContentSpaces(ctx context.Context, contentID, userID, primarySpaceID pgtype.UUID, additionalSpaceIDs []pgtype.UUID, bypassSpaceCheck bool) (pgtype.Timestamptz, error) {
	var updatedAt pgtype.Timestamptz

	err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		var err error
		updatedAt, err = s.updateContentSpacesQ(ctx, q, contentID, userID, primarySpaceID, additionalSpaceIDs, bypassSpaceCheck)
		return err
	})

	// Unified-discussion spec: re-filing changes the thread's space gate —
	// a live post moved into a closed space loses its /thread page, and
	// moving back into a public one re-mints.
	if err == nil {
		s.reconcileThreadAnchorSpace(ctx, contentID, primarySpaceID)
	}

	return updatedAt, err
}

// updateContentSpacesQ runs the content_spaces re-assignment through an
// existing transaction's querier so callers (notably UpdateContent) can
// commit it with their own writes — a standalone post-commit sync errors
// the result with the content update already committed.
func (s *Service) updateContentSpacesQ(ctx context.Context, q *gen.Queries, contentID, userID, primarySpaceID pgtype.UUID, additionalSpaceIDs []pgtype.UUID, bypassSpaceCheck bool) (pgtype.Timestamptz, error) {
	var updatedAt pgtype.Timestamptz

	row, err := q.GetContentByID(ctx, contentID)
	if err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("getting content for spaces update: %w", err)
	}

	// Snapshot current assignments — the posting-permission gate below
	// only applies to spaces newly added by this call. Re-checking
	// grandfathered assignments on every save blocks plain edits when a
	// space's posting_perm tightens after the post was filed (verified /
	// moderators / inactive) — editing is not a new posting. The legacy
	// contents.space_id/geo_space_id columns count as assigned too —
	// rows filed before content_spaces existed carry no join rows yet.
	existingSet := map[[16]byte]bool{}
	if row.SpaceID.Valid {
		existingSet[row.SpaceID.Bytes] = true
	}
	if row.GeoSpaceID.Valid {
		existingSet[row.GeoSpaceID.Bytes] = true
	}
	if rows, err := q.GetContentSpaces(ctx, contentID); err == nil {
		for _, sp := range rows {
			existingSet[sp.SpaceID.Bytes] = true
		}
	}

	// Validate that the primary and all additional spaces exist in
	// this platform before mutating anything (BUG-018).
	spaceIDs := append([]pgtype.UUID{primarySpaceID}, additionalSpaceIDs...)
	for _, sid := range spaceIDs {
		if !sid.Valid {
			return pgtype.Timestamptz{}, ErrInvalidSpace
		}

		if _, err := q.GetSpaceByID(ctx,
			sid,
		); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return pgtype.Timestamptz{}, ErrInvalidSpace
			}

			return pgtype.Timestamptz{}, fmt.Errorf("validating content space: %w", err)
		}
	}

	// Enforce the space posting-permission / membership axis for
	// non-admin callers (Section 45 / BUG-018) — new assignments only.
	if !bypassSpaceCheck && s.spaceChecker != nil {
		for _, sid := range spaceIDs {
			if existingSet[sid.Bytes] {
				continue
			}

			ok, err := s.spaceChecker.CanPostInSpace(ctx, sid, userID)
			if err != nil {
				return pgtype.Timestamptz{}, fmt.Errorf("checking space permission: %w", err)
			}

			if !ok {
				return pgtype.Timestamptz{}, ErrNotSpaceMember
			}
		}
	}

	// §79: a story always federates into its destination country Space
	// feed — keep story_meta.destination_space_id in the assignment set
	// even when the caller (e.g. the composer's space editor) replaces it,
	// or every save would silently un-federate the story. The destination
	// never requires a posting grant and never displaces the primary.
	if row.ContentType == TypeStory {
		if meta, err := q.GetStoryMetaByContent(ctx, contentID); err == nil && meta.DestinationSpaceID.Valid && !isSameUUID(meta.DestinationSpaceID, primarySpaceID) {
			present := false
			for _, sid := range additionalSpaceIDs {
				if isSameUUID(sid, meta.DestinationSpaceID) {
					present = true
					break
				}
			}
			if !present {
				additionalSpaceIDs = append(additionalSpaceIDs, meta.DestinationSpaceID)
			}
		}
	}

	// Clear existing assignments.
	if err := q.DeleteContentSpaces(ctx, contentID); err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("deleting content_spaces: %w", err)
	}

	// Insert primary space and keep the contents row in sync.
	if err := q.AddContentSpace(ctx, gen.AddContentSpaceParams{
		ContentID: contentID,
		SpaceID:   primarySpaceID,
		IsPrimary: true,
	}); err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("adding primary content_space: %w", err)
	}

	if err := q.SetContentSpaceID(ctx, gen.SetContentSpaceIDParams{
		ContentID: contentID,
		SpaceID:   primarySpaceID,
	}); err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("setting primary space on content: %w", err)
	}

	// Insert additional spaces.
	for _, sid := range additionalSpaceIDs {
		if isSameUUID(sid, primarySpaceID) {
			continue // don't duplicate the primary
		}

		if err := q.AddContentSpace(ctx, gen.AddContentSpaceParams{
			ContentID: contentID,
			SpaceID:   sid,
			IsPrimary: false,
		}); err != nil {
			return pgtype.Timestamptz{}, fmt.Errorf("adding content_space: %w", err)
		}
	}

	// Read back the bumped updated_at — SetContentSpaceID stamps it and
	// callers need the value to keep the U1 optimistic lock in sync
	// (BUG-CE-006). Inside the tx so the read can't race a later write.
	row, err = q.GetContentByID(ctx, contentID)
	if err != nil {
		return pgtype.Timestamptz{}, fmt.Errorf("reading content updated_at: %w", err)
	}
	updatedAt = row.UpdatedAt

	return updatedAt, nil
}

// ClearContentSpaces removes every space assignment for a content item and
// NULLs contents.space_id/geo_space_id (BUG-CE-013). Previously the
// spaces endpoint required a non-empty primary, so clearing was impossible.
// Callers must only invoke this for non-published statuses — publishing
// without a primary is already blocked by hasPrimarySpace.
func (s *Service) ClearContentSpaces(ctx context.Context, contentID pgtype.UUID) (pgtype.Timestamptz, error) {
	var updatedAt pgtype.Timestamptz

	err := db.WithTx(ctx, s.db.Writer, func(q *gen.Queries) error {
		if err := q.DeleteContentSpaces(ctx, contentID); err != nil {
			return fmt.Errorf("deleting content_spaces: %w", err)
		}

		if err := q.SetContentSpaceID(ctx, gen.SetContentSpaceIDParams{
			ContentID: contentID,
			SpaceID:   pgtype.UUID{}, // NULL — no primary
		}); err != nil {
			return fmt.Errorf("clearing primary space on content: %w", err)
		}

		row, err := q.GetContentByID(ctx, contentID)
		if err != nil {
			return fmt.Errorf("reading content updated_at: %w", err)
		}
		updatedAt = row.UpdatedAt

		return nil
	})

	return updatedAt, err
}

// isSameUUID returns true when two pgtype.UUID values are equal and valid.
func isSameUUID(a, b pgtype.UUID) bool {
	return a.Valid && b.Valid && a.Bytes == b.Bytes
}

// hasPrimarySpace returns nil when the content has at least one primary
// space assignment in content_spaces, otherwise ErrMissingPrimarySpace.
func hasPrimarySpace(ctx context.Context, q *gen.Queries, contentID pgtype.UUID) error {
	spaces, err := q.GetContentSpaces(ctx, contentID)
	if err != nil {
		return fmt.Errorf("getting content spaces: %w", err)
	}

	for _, sp := range spaces {
		if sp.IsPrimary {
			return nil
		}
	}

	return ErrMissingPrimarySpace
}

// SetContentSpaceID updates only the space_id column on a content item.
// Used by the auto-assign feature to set the primary space after keyword
// matching. Ref: sections/05-geo-first-space-system.md.
func (s *Service) SetContentSpaceID(ctx context.Context, contentID, spaceID pgtype.UUID) error {
	return s.write.SetContentSpaceID(ctx, gen.SetContentSpaceIDParams{
		ContentID: contentID,
		SpaceID:   spaceID,
	})
}

// forumThreadIndexStats returns the forum-thread signals the §43 sitemap
// quality gate needs for a content row: reply count and solved state.
// isThread is false when no forum_threads row backs the content.
func (s *Service) forumThreadIndexStats(ctx context.Context, contentID pgtype.UUID) (replies int, solved, isThread bool) {
	row, err := gen.New(s.db.Reader).GetForumThreadStats(ctx, contentID)
	if err != nil {
		return 0, false, false
	}

	return int(row.ReplyCount), row.Solved, true
}
