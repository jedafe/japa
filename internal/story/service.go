// Package story — service.go orchestrates story submission, editing,
// deletion, filtered listing, and admin verification. It delegates content
// row creation to the content.Service (§14) and manages the story_meta
// extension table via the local Store. Feature-flagged via story.enabled
// system_setting (§79).
// // Ref: japaconnect-engineering/sections/79-community-story-wall.md
// //	japaconnect-engineering/adr/ADR-087-community-story-wall.md
package story

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/bots"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/media"
)

// ContentService is the subset of content.Service the story package needs.
// Defined as an interface so the story package depends on a narrow contract,
// not the full content service.
type ContentService interface {
	CreateContent(ctx context.Context, input content.CreateContentInput) (gen.CreateContentRow, error)
	GetContent(ctx context.Context, id pgtype.UUID) (gen.GetContentByIDRow, error)
	UpdateContent(ctx context.Context, id, editedBy pgtype.UUID, input content.UpdateContentInput, bypassEditWindow bool) (gen.UpdateContentRow, error)
	DeleteContent(ctx context.Context, id pgtype.UUID) error
	HardDeleteContent(ctx context.Context, id pgtype.UUID) error
	IsContentDeleted(ctx context.Context, id pgtype.UUID) (bool, error)
}

// FeatureChecker checks whether a feature flag is enabled for a platform.
// Satisfied by *features.Checker via structural typing — defined locally to
// avoid importing the features package (keeps the dependency graph clean).
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// StoryDTO is the API response shape for a single story.
// //nolint:revive // exported: stutter naming is intentional.
type StoryDTO struct {
	ID                string `json:"id"`
	AuthorID          string `json:"author_id,omitempty"`
	Title             string `json:"title"`
	Slug              string `json:"slug"`
	Body              string `json:"body"`
	BodyHTML          string `json:"body_html"`
	Status            string `json:"status"`
	Visibility        string `json:"visibility"`
	ViewCount         int32  `json:"view_count"`
	CommentCount      int32  `json:"comment_count"`
	PublishedAt       string `json:"published_at"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
	OriginSpaceID     string `json:"origin_space_id,omitempty"`
	OriginSpaceName   string `json:"origin_space_name,omitempty"`
	OriginSpaceCode   string `json:"origin_space_code,omitempty"`
	DestSpaceID       string `json:"destination_space_id"`
	DestSpaceName     string `json:"destination_space_name"`
	DestSpaceCode     string `json:"destination_space_code,omitempty"`
	DestSpaceSlug     string `json:"destination_space_slug,omitempty"`
	RelocationYear    int16  `json:"relocation_year,omitempty"`
	VisaCategory      string `json:"visa_category,omitempty"`
	Profession        string `json:"profession,omitempty"`
	BiggestChallenge  string `json:"biggest_challenge,omitempty"`
	MostUsefulRes     string `json:"most_useful_resource,omitempty"`
	BestAdvice        string `json:"best_advice,omitempty"`
	Verified          bool   `json:"verified"`
	DeletedAt         string `json:"deleted_at,omitempty"`
	AuthorName        string `json:"author_name,omitempty"`
	AuthorUsername    string `json:"author_username,omitempty"`
	AuthorDisplayName string `json:"author_display_name,omitempty"`
	AuthorAvatar      string `json:"author_avatar,omitempty"`
	// §79 inheritance — engagement counts for wall cards and the author
	// verification badge (§07), matching the feed card contract.
	ReactionCount          int32  `json:"reaction_count"`
	BookmarkCount          int32  `json:"bookmark_count"`
	AuthorVerified         bool   `json:"author_verified"`
	AuthorVerificationType string `json:"author_verification_type,omitempty"`
	// Series membership (shared blog_series model — the story single renders
	// the same series navigation card as the blog single).
	SeriesID    string `json:"series_id,omitempty"`
	SeriesTitle string `json:"series_title,omitempty"`
	SeriesSlug  string `json:"series_slug,omitempty"`
	SeriesPart  *int32 `json:"series_part,omitempty"`
	SeriesTotal int64  `json:"series_total,omitempty"`
	// §34 cover/hero media — resolved from joined media storage refs.
	FeaturedImageURL string `json:"featured_image_url,omitempty"`
	HeaderImageURL   string `json:"header_image_url,omitempty"`
	// §43 indexability — the detail page emits noindex when Indexable is false.
	SeoIndexable bool `json:"seo_indexable"`
	Indexable    bool `json:"indexable"`
}

// SubmitStoryInput is the request body for POST /stories.
type SubmitStoryInput struct {
	Title              string `json:"title"`
	Body               string `json:"body"`
	OriginSpaceID      string `json:"origin_space_id"`
	DestinationSpaceID string `json:"destination_space_id"`
	RelocationYear     int16  `json:"relocation_year"`
	VisaCategory       string `json:"visa_category"`
	Profession         string `json:"profession"`
	BiggestChallenge   string `json:"biggest_challenge"`
	MostUsefulResource string `json:"most_useful_resource"`
	BestAdvice         string `json:"best_advice"`
	// §14 visibility inheritance — optional; defaults to 'public'. Must be a
	// valid contents.visibility value when provided.
	Visibility string `json:"visibility"`
}

// EditStoryInput is the request body for PATCH /stories/:id.
type EditStoryInput struct {
	Title              *string `json:"title"`
	Body               *string `json:"body"`
	OriginSpaceID      *string `json:"origin_space_id"`
	DestinationSpaceID *string `json:"destination_space_id"`
	RelocationYear     *int16  `json:"relocation_year"`
	VisaCategory       *string `json:"visa_category"`
	Profession         *string `json:"profession"`
	BiggestChallenge   *string `json:"biggest_challenge"`
	MostUsefulResource *string `json:"most_useful_resource"`
	BestAdvice         *string `json:"best_advice"`
}

// Service holds the business logic for the Community Story Wall.
type Service struct {
	store      *Store
	content    ContentService
	settings   *config.Settings
	checker    FeatureChecker
	dispatcher AIDispatcher
}

// AIDispatcher is the subset of the AI Gateway the story service needs to
// generate draft stories (content_generation category, ADR-088).
type AIDispatcher interface {
	Dispatch(ctx context.Context, category string, req ai.Request) (ai.Response, error)
}

// NewService creates a story service.
func NewService(store *Store, contentSvc ContentService, settings *config.Settings) *Service {
	return &Service{
		store:    store,
		content:  contentSvc,
		settings: settings,
	}
}

// SetFeatureChecker injects the feature flag checker so Enabled can read the
// feature_flags table (the single source of truth for feature reachability)
// instead of system_settings. Falls back to system_settings when nil.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// SetDispatcher injects the AI Gateway dispatcher for draft generation
// (ADR-088). Optional: when nil, GenerateDraft falls back to the prompt
// as the story body.
func (s *Service) SetDispatcher(d AIDispatcher) { s.dispatcher = d }

// Enabled checks whether the story feature is enabled for the given platform.
// Delegates to the features.Checker (feature_flags table) when available,
// falling back to system_settings for backward compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "story.enabled")
	}

	if s.settings == nil {
		return false
	}

	return s.settings.GetBoolOr(ctx, "story.enabled", false)
}

// Submit creates a new story — a contents row with content_type='story' plus
// a story_meta row. The story is created in 'pending' status so it enters the
// moderation queue immediately per §79 ("Submission requires moderation
// approval before publication").
// Auth required (story.create permission checked at route level).
func validRelocationYear(year int16) bool {
	return year >= 1900 && year <= int16(time.Now().Year())
}

// storyResourceItems converts the legacy free-text resource field into the
// composer's repeater shape. The standalone API stores one semicolon-joined
// string in story_meta; field_values keeps the editable item form so a story
// opened in /studio/create does not lose the field (§79 convergence).
func storyResourceItems(value string) []map[string]string {
	parts := strings.Split(value, "; ")
	items := make([]map[string]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if name, link, ok := strings.Cut(part, " — "); ok {
			items = append(items, map[string]string{"name": strings.TrimSpace(name), "link": strings.TrimSpace(link)})
		} else if strings.HasPrefix(part, "http://") || strings.HasPrefix(part, "https://") {
			items = append(items, map[string]string{"link": part})
		} else {
			items = append(items, map[string]string{"name": part})
		}
	}
	return items
}

func setStringField(values map[string]any, key, value string) {
	if strings.TrimSpace(value) == "" {
		delete(values, key)
		return
	}
	values[key] = value
}

func marshalStoryFieldValues(values map[string]any) []byte {
	b, err := json.Marshal(values)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// submitFieldValues mirrors the standalone story payload into the generic
// contents.field_values object. The composer and the publish-time required
// field gate read field_values; story_meta remains the indexed wall projection.
func submitFieldValues(input SubmitStoryInput, sourceCountry, targetCountry *string) []byte {
	values := map[string]any{}
	if sourceCountry != nil && *sourceCountry != "" {
		values["origin_country"] = *sourceCountry
	}
	if targetCountry != nil && *targetCountry != "" {
		values["destination_country"] = *targetCountry
	}
	if input.RelocationYear > 0 {
		values["relocation_year"] = input.RelocationYear
	}
	setStringField(values, "visa_category", input.VisaCategory)
	setStringField(values, "profession", input.Profession)
	setStringField(values, "biggest_challenge", input.BiggestChallenge)
	setStringField(values, "best_advice", input.BestAdvice)
	if strings.TrimSpace(input.MostUsefulResource) != "" {
		values["most_useful_resource"] = storyResourceItems(input.MostUsefulResource)
	}
	return marshalStoryFieldValues(values)
}

// editFieldValues applies a standalone story PATCH to the composer's
// field_values projection. Nil input keys preserve the stored value; explicit
// empty strings clear optional keys. This keeps the legacy endpoint and the
// unified composer editing the same structured data (§79).
func editFieldValues(existing []byte, input EditStoryInput, newOriginCode, newDestCode string, originProvided bool) []byte {
	values := map[string]any{}
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &values)
	}
	if input.DestinationSpaceID != nil && newDestCode != "" {
		values["destination_country"] = newDestCode
	}
	if originProvided {
		if newOriginCode != "" {
			values["origin_country"] = newOriginCode
		} else {
			delete(values, "origin_country")
		}
	}
	if input.RelocationYear != nil {
		if *input.RelocationYear == 0 {
			delete(values, "relocation_year")
		} else {
			values["relocation_year"] = *input.RelocationYear
		}
	}
	for _, f := range []struct {
		in  *string
		key string
	}{
		{input.VisaCategory, "visa_category"},
		{input.Profession, "profession"},
		{input.BiggestChallenge, "biggest_challenge"},
		{input.BestAdvice, "best_advice"},
	} {
		if f.in != nil {
			setStringField(values, f.key, *f.in)
		}
	}
	if input.MostUsefulResource != nil {
		if strings.TrimSpace(*input.MostUsefulResource) == "" {
			delete(values, "most_useful_resource")
		} else {
			values["most_useful_resource"] = storyResourceItems(*input.MostUsefulResource)
		}
	}
	return marshalStoryFieldValues(values)
}

func (s *Service) Submit(ctx context.Context, authorID pgtype.UUID, input SubmitStoryInput) (StoryDTO, error) {
	if input.Title == "" || input.DestinationSpaceID == "" {
		return StoryDTO{}, fmt.Errorf("%w: title and destination_space_id are required", ErrValidation)
	}

	if strings.TrimSpace(input.Body) == "" {
		return StoryDTO{}, fmt.Errorf("%w: body is required", ErrValidation)
	}

	if input.RelocationYear != 0 && !validRelocationYear(input.RelocationYear) {
		return StoryDTO{}, fmt.Errorf("%w: invalid relocation_year", ErrValidation)
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return StoryDTO{}, fmt.Errorf("%w: invalid destination_space_id", ErrValidation)
	}

	var originSpaceID pgtype.UUID
	if input.OriginSpaceID != "" {
		if err := originSpaceID.Scan(input.OriginSpaceID); err != nil {
			return StoryDTO{}, fmt.Errorf("%w: invalid origin_space_id", ErrValidation)
		}
	}

	// §14 visibility inheritance — defaults to public; any supplied value must
	// be one of the valid contents.visibility values.
	vis := content.VisibilityPublic

	if input.Visibility != "" {
		if !content.IsValidVisibility(input.Visibility) {
			return StoryDTO{}, fmt.Errorf("%w: invalid visibility %q", ErrValidation, input.Visibility)
		}

		vis = input.Visibility
	}

	// Keep the contents row's journey metadata in sync with story_meta:
	// target_country mirrors the destination space and source_country mirrors
	// the origin space, so syncStoryMeta (which derives origin/destination
	// from these columns on every contents update) does not wipe them.
	// The lookups also validate that the supplied space IDs exist — otherwise
	// the story_meta insert would surface a raw FK violation as a 500.
	var sourceCountry, targetCountry *string

	if originSpaceID.Valid {
		code, err := s.store.GetCountrySpaceGeoCode(ctx, originSpaceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryDTO{}, fmt.Errorf("%w: origin_space_id is not a country space", ErrValidation)
		}

		if err != nil {
			return StoryDTO{}, fmt.Errorf("story: resolve origin space: %w", err)
		}

		if code != "" {
			sourceCountry = &code
		}
	}

	destCode, err := s.store.GetCountrySpaceGeoCode(ctx, destSpaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoryDTO{}, fmt.Errorf("%w: destination_space_id is not a country space", ErrValidation)
	}

	if err != nil {
		return StoryDTO{}, fmt.Errorf("story: resolve destination space: %w", err)
	}

	if destCode != "" {
		targetCountry = &destCode
	}

	contentRow, err := s.content.CreateContent(ctx, content.CreateContentInput{
		AuthorID:      authorID,
		ContentType:   content.TypeStory,
		Title:         input.Title,
		Body:          input.Body,
		FieldValues:   submitFieldValues(input, sourceCountry, targetCountry),
		Status:        content.StatusInReview, // submit directly into moderation queue per §79
		Visibility:    vis,
		GeoSpaceID:    destSpaceID, // file story in destination country space
		SourceCountry: sourceCountry,
		TargetCountry: targetCountry,
	})
	if err != nil {
		return StoryDTO{}, fmt.Errorf("story: create content: %w", err)
	}

	var relocationYear pgtype.Int2
	if input.RelocationYear > 0 {
		relocationYear = pgtype.Int2{Int16: input.RelocationYear, Valid: true}
	}

	meta := StoryMeta{
		ContentID:          contentRow.ID,
		OriginSpaceID:      originSpaceID,
		DestinationSpaceID: destSpaceID,
		RelocationYear:     relocationYear,
		Verified:           false,
	}
	if input.VisaCategory != "" {
		meta.VisaCategory = &input.VisaCategory
	}

	if input.Profession != "" {
		meta.Profession = &input.Profession
	}

	if input.BiggestChallenge != "" {
		meta.BiggestChallenge = &input.BiggestChallenge
	}

	if input.MostUsefulResource != "" {
		meta.MostUsefulResource = &input.MostUsefulResource
	}

	if input.BestAdvice != "" {
		meta.BestAdvice = &input.BestAdvice
	}

	if err := s.store.CreateStoryMeta(ctx, meta); err != nil {
		slog.Error("story: create story_meta failed after content creation", "content_id", contentRow.ID, "error", err)
		return StoryDTO{}, fmt.Errorf("story: create story_meta: %w", err)
	}

	return s.getStoryDTOByID(ctx, contentRow.ID)
}

// GetBySlug returns a single published story by its slug. Anonymous-accessible.
// sitemapCfg resolves §43 quality thresholds from system_settings
// (seo.sitemap.*), falling back to spec defaults — matching the sitemap gate.
func (s *Service) sitemapCfg(ctx context.Context) bots.SitemapQualityConfig {
	cfg := bots.DefaultSitemapQualityConfig()
	if s.settings != nil {
		cfg.StoryMinWords = s.settings.GetIntOr(ctx, "seo.sitemap.story_min_words", cfg.StoryMinWords)
	}
	return cfg
}

func (s *Service) GetBySlug(ctx context.Context, slug string) (StoryDTO, error) {
	row, err := s.store.GetStoryBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryDTO{}, pgx.ErrNoRows
		}

		return StoryDTO{}, fmt.Errorf("story: get by slug: %w", err)
	}

	dto := rowToDTO(row)
	// §43 quality gate — story uses the generic min-words threshold
	// (seo.sitemap.content_min_words); no engagement gate for this type.
	dto.SeoIndexable = row.SeoIndexable
	dto.Indexable = bots.IsContentIndexableByType(bots.ContentIndexableInput{
		ContentType:  "story",
		Status:       row.Status,
		Visibility:   row.Visibility,
		WordCount:    len(strings.Fields(row.Body)),
		CommentCount: int(row.CommentCount),
		SeoIndexable: row.SeoIndexable,
	}, s.sitemapCfg(ctx))
	return dto, nil
}

// List returns a paginated, filtered list of published stories.
// pageSize and pageOffset follow the conventions/api-response-format.md
// offset pagination convention (?page_size=N&page_offset=N). requesterID,
// canSeeMembers, and canSeePrivate carry the caller's §14 visibility rights —
// guests see public stories only.
func (s *Service) List(ctx context.Context, originSpaceID, destSpaceID pgtype.UUID, visaCategory, profession, sort string, pageSize, pageOffset int32, requesterID pgtype.UUID, canSeeMembers, canSeePrivate bool) ([]StoryDTO, int64, error) {
	if pageSize <= 0 {
		pageSize = 20
	}

	if pageOffset < 0 {
		pageOffset = 0
	}

	rows, total, err := s.store.ListStories(ctx, ListStoriesFilter{
		OriginSpaceID: originSpaceID,
		DestSpaceID:   destSpaceID,
		VisaCategory:  visaCategory,
		Profession:    profession,
		Sort:          sort,
		Status:        content.StatusPublished,
		RequesterID:   requesterID,
		CanSeeMembers: canSeeMembers,
		CanSeePrivate: canSeePrivate,
		Limit:         pageSize,
		Offset:        pageOffset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("story: list: %w", err)
	}

	dtos := make([]StoryDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, rowToDTO(r))
	}

	return dtos, total, nil
}

// EditOwn updates the author's own story. The caller must verify ownership
// (story.edit_own permission + author_id match). Only the provided (non-nil)
// fields are updated. If bypassOwnership is true (caller has story.edit_any),
// the ownership check is skipped so moderators/admins can edit any story.
func (s *Service) EditOwn(ctx context.Context, contentID, userID pgtype.UUID, input EditStoryInput, bypassOwnership bool) (StoryDTO, error) {
	// Fetch existing content to verify ownership.
	existing, err := s.content.GetContent(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryDTO{}, pgx.ErrNoRows
		}

		return StoryDTO{}, fmt.Errorf("story: edit: get content: %w", err)
	}

	if !bypassOwnership && existing.AuthorID != userID {
		return StoryDTO{}, ErrNotOwner
	}

	if input.RelocationYear != nil && *input.RelocationYear != 0 && !validRelocationYear(*input.RelocationYear) {
		return StoryDTO{}, fmt.Errorf("%w: invalid relocation_year", ErrValidation)
	}

	// Resolve geo-space changes up front so the contents row's journey
	// metadata (target_country / source_country) stays in sync with
	// story_meta — otherwise a destination change would leave the content
	// tagged with the old country and a later generic update would clobber
	// the story_meta destination back to it. geo_space_id is intentionally
	// left untouched: writing it would route through content_spaces'
	// membership-gated UpdateContentSpaces path.
	var newDestSpaceID, newOriginSpaceID pgtype.UUID

	var newDestCode, newOriginCode string

	originProvided := input.OriginSpaceID != nil

	if input.DestinationSpaceID != nil {
		if *input.DestinationSpaceID == "" {
			return StoryDTO{}, fmt.Errorf("%w: destination_space_id cannot be cleared", ErrValidation)
		}

		if err := newDestSpaceID.Scan(*input.DestinationSpaceID); err != nil {
			return StoryDTO{}, fmt.Errorf("%w: invalid destination_space_id", ErrValidation)
		}

		code, err := s.store.GetCountrySpaceGeoCode(ctx, newDestSpaceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryDTO{}, fmt.Errorf("%w: destination_space_id is not a country space", ErrValidation)
		} else if err != nil {
			return StoryDTO{}, fmt.Errorf("story: edit: resolve destination space: %w", err)
		}

		newDestCode = code
	}

	if input.OriginSpaceID != nil {
		if *input.OriginSpaceID == "" {
			newOriginSpaceID = pgtype.UUID{} // explicit clear
		} else {
			if err := newOriginSpaceID.Scan(*input.OriginSpaceID); err != nil {
				return StoryDTO{}, fmt.Errorf("%w: invalid origin_space_id", ErrValidation)
			}

			code, err := s.store.GetCountrySpaceGeoCode(ctx, newOriginSpaceID)
			if errors.Is(err, pgx.ErrNoRows) {
				return StoryDTO{}, fmt.Errorf("%w: origin_space_id is not a country space", ErrValidation)
			} else if err != nil {
				return StoryDTO{}, fmt.Errorf("story: edit: resolve origin space: %w", err)
			}

			newOriginCode = code
		}
	}

	// Build content update input from non-nil fields. UpdateContent
	// overwrites with empty strings, so preserve existing values when
	// the input field is nil.
	updateInput := content.UpdateContentInput{
		Title:       existing.Title,
		Body:        existing.Body,
		FieldValues: editFieldValues(existing.FieldValues, input, newOriginCode, newDestCode, originProvided),
	}
	if input.Title != nil {
		updateInput.Title = *input.Title
	}

	if input.Body != nil {
		updateInput.Body = *input.Body
	}

	if newDestSpaceID.Valid {
		// §79: a story's primary space IS its destination country space —
		// the filing is structural, not a posting grant, so the space
		// membership check is bypassed exactly as on the create path
		// (CreateContent inserts the content_spaces row without a
		// CanPostInSpace check). The space is already validated as an
		// existing country-level space above.
		updateInput.GeoSpaceID = newDestSpaceID
		updateInput.BypassSpaceCheck = true

		if newDestCode != "" {
			updateInput.TargetCountry = &newDestCode
		}
	}

	if originProvided {
		if newOriginSpaceID.Valid && newOriginCode != "" {
			updateInput.SourceCountry = &newOriginCode
		} else {
			cleared := ""
			updateInput.SourceCountry = &cleared
		}
	}

	if _, err := s.content.UpdateContent(ctx, contentID, userID, updateInput, false); err != nil {
		return StoryDTO{}, fmt.Errorf("story: edit: update content: %w", err)
	}

	// Stories file in exactly one space (§79) — drop the previous
	// destination's content_spaces row that UpdateContentSpaces kept as an
	// additional space.
	if newDestSpaceID.Valid {
		if err := s.store.PruneContentSpacesExcept(ctx, contentID, newDestSpaceID); err != nil {
			slog.Warn("story: edit: prune stale content_spaces failed", "content_id", contentID, "error", err)
		}
	}

	// Update story_meta fields. UpdateStoryMeta rewrites the whole row, so
	// start from the existing meta and apply only the provided (non-nil)
	// fields — a partial PATCH must not wipe the rest (destination_space_id
	// is NOT NULL, so a zero-value meta would violate the constraint).
	// An explicitly empty string clears a nullable field.
	meta, err := s.store.GetStoryMeta(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The content update above already committed. A missing meta row
			// here means the story has no resolvable destination — drafts may
			// be incomplete — so there is no wall projection to update.
			// Returning 404 after a successful edit would misreport the
			// outcome; when a destination is later set, the contents pipeline
			// sync creates the row.
			slog.Info("story: edit: no story_meta to update (no destination yet)", "content_id", contentID)
			return s.getStoryDTOByID(ctx, contentID)
		}

		return StoryDTO{}, fmt.Errorf("story: edit: get story_meta: %w", err)
	}

	if originProvided {
		meta.OriginSpaceID = newOriginSpaceID
	}

	if input.DestinationSpaceID != nil {
		meta.DestinationSpaceID = newDestSpaceID
	}

	if input.RelocationYear != nil {
		if *input.RelocationYear == 0 {
			meta.RelocationYear = pgtype.Int2{}
		} else {
			meta.RelocationYear = pgtype.Int2{Int16: *input.RelocationYear, Valid: true}
		}
	}

	for _, f := range []struct {
		in  *string
		out **string
	}{
		{input.VisaCategory, &meta.VisaCategory},
		{input.Profession, &meta.Profession},
		{input.BiggestChallenge, &meta.BiggestChallenge},
		{input.MostUsefulResource, &meta.MostUsefulResource},
		{input.BestAdvice, &meta.BestAdvice},
	} {
		if f.in != nil {
			if *f.in == "" {
				*f.out = nil
			} else {
				*f.out = f.in
			}
		}
	}

	if err := s.store.UpdateStoryMeta(ctx, contentID, meta); err != nil {
		return StoryDTO{}, fmt.Errorf("story: edit: update story_meta: %w", err)
	}

	return s.getStoryDTOByID(ctx, contentID)
}

// DeleteOwn soft-deletes the author's own story. The caller must verify
// ownership (story.delete_own permission + author_id match). If
// bypassOwnership is true (caller has story.delete_any), the ownership check
// is skipped so moderators/admins can delete any story.
func (s *Service) DeleteOwn(ctx context.Context, contentID, userID pgtype.UUID, bypassOwnership bool) error {
	existing, err := s.content.GetContent(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// GetContent filters soft-deleted rows — the row may exist in
			// trash, which is already the desired end state: idempotent
			// success. Only a genuinely missing row is a 404.
			if deleted, derr := s.content.IsContentDeleted(ctx, contentID); derr == nil && deleted {
				return nil
			}

			return pgx.ErrNoRows
		}

		return fmt.Errorf("story: delete: get content: %w", err)
	}

	if !bypassOwnership && existing.AuthorID != userID {
		return ErrNotOwner
	}

	if err := s.content.DeleteContent(ctx, contentID); err != nil {
		return fmt.Errorf("story: delete: %w", err)
	}

	return nil
}

// AdminHardDelete permanently removes a soft-deleted story's contents row
// (admin ?force=true — gated by admin.hard_delete). Returns pgx.ErrNoRows
// when missing and errpkg.ErrNotDeleted while live.
func (s *Service) AdminHardDelete(ctx context.Context, contentID pgtype.UUID) error {
	if err := s.content.HardDeleteContent(ctx, contentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("story: hard delete: %w", err)
	}

	return nil
}

// Verify marks a story as verified by an admin (story.verify permission).
// Sets hitl_reviewed_by and hitl_reviewed_at per ADR-088 HITL review audit
// trail.
func (s *Service) Verify(ctx context.Context, contentID, adminUserID pgtype.UUID) error {
	if err := s.store.VerifyStory(ctx, contentID, adminUserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("story: verify: %w", err)
	}

	return nil
}

// Unverify marks a story as unverified by an admin (story.verify permission).
// Clears the verified flag and the HITL review audit trail.
func (s *Service) Unverify(ctx context.Context, contentID pgtype.UUID) error {
	if err := s.store.UnverifyStory(ctx, contentID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}

		return fmt.Errorf("story: unverify: %w", err)
	}

	return nil
}

// AdminList returns all stories (any status) for the moderation queue.
// pageSize and pageOffset follow the conventions/api-response-format.md
// offset pagination convention. sort may be "latest" (default), "oldest",
// or "title". destSpaceID optionally filters by destination country.
func (s *Service) AdminList(ctx context.Context, status, q string, verified *bool, sort string, destSpaceID pgtype.UUID, deleted string, pageSize, pageOffset int32) ([]StoryDTO, int64, error) {
	if pageSize <= 0 {
		pageSize = 20
	}

	if pageOffset < 0 {
		pageOffset = 0
	}

	rows, total, err := s.store.AdminListStories(ctx, AdminListStoriesFilter{
		Status:      status,
		Verified:    verified,
		Q:           q,
		Sort:        sort,
		DestSpaceID: destSpaceID,
		Deleted:     deleted,
		Limit:       pageSize,
		Offset:      pageOffset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("story: admin list: %w", err)
	}

	dtos := make([]StoryDTO, 0, len(rows))
	for _, r := range rows {
		dtos = append(dtos, rowToDTO(r))
	}

	return dtos, total, nil
}

// getStoryDTOByID fetches a story by content_id and converts to DTO.
// Uses the joined GetStoryByID query so origin/destination space names and
// author info are populated.
func (s *Service) getStoryDTOByID(ctx context.Context, contentID pgtype.UUID) (StoryDTO, error) {
	row, err := s.store.GetStoryByID(ctx, contentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoryDTO{}, pgx.ErrNoRows
		}

		return StoryDTO{}, fmt.Errorf("story: get by id: %w", err)
	}

	dto := rowToDTO(row)
	dto.SeoIndexable = row.SeoIndexable
	dto.Indexable = bots.IsContentIndexableByType(bots.ContentIndexableInput{
		ContentType:  "story",
		Status:       row.Status,
		Visibility:   row.Visibility,
		WordCount:    len(strings.Fields(row.Body)),
		CommentCount: int(row.CommentCount),
		SeoIndexable: row.SeoIndexable,
	}, s.sitemapCfg(ctx))
	return dto, nil
}

// ErrValidation is returned for client-side validation failures (missing or
// malformed input). Handlers map this to HTTP 400.
var ErrValidation = errors.New("validation error")

// ErrNotOwner is returned when a user tries to edit or delete a story they
// did not author.
var ErrNotOwner = errors.New("not the story author")

// rowToDTO converts a StoryRow (joined query result) to a StoryDTO.
func rowToDTO(r StoryRow) StoryDTO {
	dto := StoryDTO{
		ID:           r.ID.String(),
		AuthorID:     r.AuthorID.String(),
		Title:        r.Title,
		Slug:         r.Slug,
		Body:         r.Body,
		BodyHTML:     r.BodyHTML,
		Status:       r.Status,
		Visibility:   r.Visibility,
		ViewCount:    r.ViewCount,
		CommentCount: r.CommentCount,
		PublishedAt:  formatTs(r.PublishedAt),
		CreatedAt:    formatTs(r.CreatedAt),
		UpdatedAt:    formatTs(r.UpdatedAt),
		Verified:     r.Verified,

		ReactionCount:  r.ReactionCount,
		BookmarkCount:  r.BookmarkCount,
		AuthorVerified: r.AuthorVerified,
	}
	if r.AuthorVerificationType != nil {
		dto.AuthorVerificationType = *r.AuthorVerificationType
	}
	if r.DeletedAt.Valid {
		dto.DeletedAt = formatTs(r.DeletedAt)
	}

	if r.OriginSpaceID.Valid {
		dto.OriginSpaceID = r.OriginSpaceID.String()
	}

	if r.OriginSpaceName != nil {
		dto.OriginSpaceName = *r.OriginSpaceName
	}

	if r.OriginSpaceCode != nil {
		dto.OriginSpaceCode = *r.OriginSpaceCode
	}

	if r.DestSpaceID.Valid {
		dto.DestSpaceID = r.DestSpaceID.String()
	}

	if r.DestSpaceName != nil {
		dto.DestSpaceName = *r.DestSpaceName
	}

	if r.DestSpaceCode != nil {
		dto.DestSpaceCode = *r.DestSpaceCode
	}

	if r.DestSpaceSlug != nil {
		dto.DestSpaceSlug = *r.DestSpaceSlug
	}

	if r.RelocationYear.Valid {
		dto.RelocationYear = r.RelocationYear.Int16
	}

	if r.VisaCategory != nil {
		dto.VisaCategory = *r.VisaCategory
	}

	if r.Profession != nil {
		dto.Profession = *r.Profession
	}

	if r.BiggestChallenge != nil {
		dto.BiggestChallenge = *r.BiggestChallenge
	}

	if r.MostUsefulResource != nil {
		dto.MostUsefulRes = *r.MostUsefulResource
	}

	if r.BestAdvice != nil {
		dto.BestAdvice = *r.BestAdvice
	}

	if r.AuthorName != nil {
		dto.AuthorName = *r.AuthorName
	}

	if r.AuthorUsername != nil {
		dto.AuthorUsername = *r.AuthorUsername
	}

	if r.AuthorDisplayName != nil {
		dto.AuthorDisplayName = *r.AuthorDisplayName
	}

	if r.AuthorAvatar != nil {
		dto.AuthorAvatar = *r.AuthorAvatar
	}

	if r.SeriesID.Valid {
		dto.SeriesID = r.SeriesID.String()
	}

	if r.SeriesTitle != nil {
		dto.SeriesTitle = *r.SeriesTitle
	}

	if r.SeriesSlug != nil {
		dto.SeriesSlug = *r.SeriesSlug
	}

	if r.SeriesPart.Valid {
		part := r.SeriesPart.Int32
		dto.SeriesPart = &part
	}

	dto.SeriesTotal = r.SeriesTotal

	if r.FeaturedStorageBucket != nil && r.FeaturedStoragePath != nil {
		dto.FeaturedImageURL = media.MediaURL(*r.FeaturedStorageBucket, *r.FeaturedStoragePath, media.ImageProxyOpts{})
	}

	if r.HeaderStorageBucket != nil && r.HeaderStoragePath != nil {
		dto.HeaderImageURL = media.MediaURL(*r.HeaderStorageBucket, *r.HeaderStoragePath, media.ImageProxyOpts{})
	}

	return dto
}

// formatTs renders a pgtype.Timestamptz as RFC 3339 UTC, or "" if NULL.
func formatTs(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// GenerateDraftRequest is the input for AI-generated story drafts (ADR-088,
// routed from the Content Studio).
type GenerateDraftRequest struct {
	DestinationSpaceID string `json:"destination_space_id"`
	VisaCategory       string `json:"visa_category"`
	Profession         string `json:"profession"`
	Prompt             string `json:"prompt"`
	// StudioJobID links the generated draft to the studio job that produced
	// it (ADR-076 final hardening) — the draft-adoption lookup key. Zero for
	// non-studio callers.
	StudioJobID pgtype.UUID `json:"-"`
}

// GenerateDraftResponse is the response from Content Agent draft generation.
type GenerateDraftResponse struct {
	Status     string `json:"status"`
	Message    string `json:"message"`
	ContentID  string `json:"content_id"`
	StoryTitle string `json:"story_title"`
}

// GenerateDraft creates a story draft via the Content Agent (§79, ADR-088).
// It creates a contents row with content_type='story' (status='draft') and a
// story_meta row with ai_generated=true, ai_model='content_agent_v1'. The
// draft requires HITL verification before publication.
// // When an AI dispatcher is wired (SetDispatcher), the method calls the AI
// Gateway via the "content_generation" category. If the dispatcher is nil,
// the draft is still created with the prompt as the body so a reviewer can
// fill it manually (graceful degradation).
func (s *Service) GenerateDraft(ctx context.Context, authorID pgtype.UUID, input GenerateDraftRequest) (GenerateDraftResponse, error) {
	if input.DestinationSpaceID == "" {
		return GenerateDraftResponse{}, errors.New("destination_space_id is required")
	}

	var destSpaceID pgtype.UUID
	if err := destSpaceID.Scan(input.DestinationSpaceID); err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("invalid destination_space_id: %w", err)
	}

	// Build the prompt sent to the Content Agent.
	prompt := input.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf(
			"Generate a community story about relocating to destination_space_id=%s, visa_category=%s, profession=%s. Include the biggest challenge, most useful resource, and best advice.",
			input.DestinationSpaceID, input.VisaCategory, input.Profession,
		)
	}

	// ai_prompt_hash = SHA256(prompt) for audit traceability.
	sum := sha256.Sum256([]byte(prompt))
	promptHash := hex.EncodeToString(sum[:])

	// Call the AI Gateway when a dispatcher is wired.
	body := prompt

	storyTitle := "AI Draft: " + input.VisaCategory
	if input.Profession != "" {
		storyTitle = fmt.Sprintf("AI Draft: %s (%s)", input.Profession, input.VisaCategory)
	}

	if s.dispatcher != nil {
		resp, aiErr := s.dispatcher.Dispatch(ctx, "content_generation", ai.Request{
			Category: "content_generation",
			Payload: map[string]any{
				"prompt": prompt,

				"guide_type": "story",
			},
		})
		if aiErr != nil {
			return GenerateDraftResponse{}, fmt.Errorf("story: AI generation failed: %w", aiErr)
		}

		if text, ok := resp.Raw["text"].(string); ok {
			body = text
		} else if text, ok := resp.Raw["content"].(string); ok {
			body = text
		} else if text, ok := resp.Raw["output"].(string); ok {
			body = text
		}

		slog.Info("story: AI Gateway generated draft", "destination_space_id", input.DestinationSpaceID, "visa_category", input.VisaCategory, "prompt_hash", promptHash)
	}

	// 1. Create the contents row with content_type='story', status='draft'.
	contentRow, err := s.content.CreateContent(ctx, content.CreateContentInput{
		AuthorID:    authorID,
		ContentType: content.TypeStory,
		Title:       storyTitle,
		Body:        body,
		Status:      content.StatusDraft,
		Visibility:  content.VisibilityPublic,
		GeoSpaceID:  destSpaceID,
		StudioJobID: input.StudioJobID,
	})
	if err != nil {
		return GenerateDraftResponse{}, fmt.Errorf("story: generate draft: create content: %w", err)
	}

	// 2. Create the story_meta row with AI provenance fields.
	aiModel := "content_agent_v1"

	meta := StoryMeta{
		ContentID:          contentRow.ID,
		DestinationSpaceID: destSpaceID,
		Verified:           false,
		AiGenerated:        true,
		AiModel:            &aiModel,
	}
	if input.VisaCategory != "" {
		meta.VisaCategory = &input.VisaCategory
	}

	if input.Profession != "" {
		meta.Profession = &input.Profession
	}

	if err := s.store.CreateStoryMeta(ctx, meta); err != nil {
		slog.Error("story: generate draft: create story_meta failed", "content_id", contentRow.ID, "error", err)
		return GenerateDraftResponse{}, fmt.Errorf("story: generate draft: create story_meta: %w", err)
	}

	return GenerateDraftResponse{
		Status:     "accepted",
		Message:    "Content Agent draft created in 'draft' status with story_meta. Review and verify to publish.",
		ContentID:  contentRow.ID.String(),
		StoryTitle: storyTitle,
	}, nil
}
