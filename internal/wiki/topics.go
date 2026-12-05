package wiki

// Ref: japaconnect-engineering/sections/80-destination-wiki.md (Topics amendment)
// Cross-destination topics aggregation — cached, singleflighted, public data.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/rag"
	"github.com/jedafe/japa/internal/valkey"
	"golang.org/x/sync/singleflight"
)

// topicsFlight collapses concurrent cold-cache recomputes of the
// /wiki/topics payload — same rationale as entityIndexFlight.
var topicsFlight singleflight.Group

// GuideCategoryResolver maps a wiki category token to its boost list of
// guide categories. Satisfied by content.Service in production wiring;
// nil in tests — guide_categories then resolves empty, never an error.
type GuideCategoryResolver interface {
	ResolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string
}

// SetGuideCategoryResolver injects the guide-category boost resolver used
// to annotate each topic row (§80 Topics amendment).
func (s *Service) SetGuideCategoryResolver(r GuideCategoryResolver) { s.guideResolver = r }

// topicLabelForDisplay strips the "{name}" host-template token labels like
// "{name} Universities" or "Embassies & Consulates in {name}" carry — a
// cross-destination topic has no host name to expand it against. Same
// semantics as bareNameTokenLabel: every occurrence removed (mid-label
// included), whitespace runs normalized.
func topicLabelForDisplay(label string) string {
	return bareNameTokenLabel(label)
}

// humanizeTopicToken is the fallback label when no enabled wiki type
// declares the category: underscores become spaces, words title-cased.
func humanizeTopicToken(token string) string {
	words := strings.Fields(strings.ReplaceAll(token, "_", " "))
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}

	return strings.Join(words, " ")
}

// mergeTopicRows joins aggregation rows with presentation rows into the
// sorted DTO slice: page_count DESC, label ASC tiebreak; zero-count rows
// drop. Missing presentation falls back to the humanized token with an
// empty icon. resolveGuides may be nil — GuideCategories is then empty,
// never nil (JSON renders [] not null).
func mergeTopicRows(counts []topicCountRow, presentation map[string]topicPresentationRow, resolveGuides func(string) []string) []WikiTopicDTO {
	out := make([]WikiTopicDTO, 0, len(counts))

	for _, c := range counts {
		if c.PageCount <= 0 {
			continue
		}

		dto := WikiTopicDTO{
			Category:        c.Category,
			PageCount:       c.PageCount,
			SpaceCount:      c.SpaceCount,
			GuideCategories: []string{},
		}

		if pres, ok := presentation[c.Category]; ok {
			dto.Label = topicLabelForDisplay(pres.Label)
			dto.Icon = pres.Icon
		} else {
			dto.Label = humanizeTopicToken(c.Category)
		}

		if resolveGuides != nil {
			if cats := resolveGuides(c.Category); len(cats) > 0 {
				dto.GuideCategories = cats
			}
		}

		out = append(out, dto)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].PageCount != out[j].PageCount {
			return out[i].PageCount > out[j].PageCount
		}

		return out[i].Label < out[j].Label
	})

	return out
}

// topicsCacheTTL mirrors entityIndexCacheTTL — tunable via
// wiki.topics_cache_ttl_seconds; 0 disables the cache entirely.
func (s *Service) topicsCacheTTL(ctx context.Context) time.Duration {
	secs := 300
	if s.settings != nil {
		secs = s.settings.GetIntOr(ctx, "wiki.topics_cache_ttl_seconds", 300)
	}
	if secs < 0 {
		secs = 300
	}

	return time.Duration(secs) * time.Second
}

// ListTopics serves GET /wiki/topics — the cached cross-type category
// aggregation (§80 Topics amendment). Read-through cache + singleflight
// leader collapse mirror the jc:wiki:entity_index precedent; the payload is
// public aggregate data with no per-user variance.
func (s *Service) ListTopics(ctx context.Context) ([]WikiTopicDTO, error) {
	cacheKey := valkey.MustKey("wiki:topics")
	ttl := s.topicsCacheTTL(ctx)
	if s.vk != nil && ttl > 0 {
		if cached, err := s.vk.Get(ctx, cacheKey).Result(); err == nil && cached != "" {
			var hit []WikiTopicDTO
			if err := json.Unmarshal([]byte(cached), &hit); err == nil {
				return hit, nil
			}
		}
	}

	v, err, _ := topicsFlight.Do("topics", func() (any, error) {
		detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return s.listTopicsUncached(detached)
	})
	if err != nil {
		return nil, err
	}
	out, _ := v.([]WikiTopicDTO)

	if s.vk != nil && ttl > 0 {
		if raw, err := json.Marshal(out); err == nil {
			_ = s.vk.Set(ctx, cacheKey, raw, ttl).Err()
		}
	}

	return out, nil
}

func (s *Service) listTopicsUncached(ctx context.Context) ([]WikiTopicDTO, error) {
	// Counts apply the same §43 floor as the listing — a tile count must
	// never advertise rows the topic page omits (and guests can't read).
	counts, err := s.store.ListWikiTopicCounts(ctx, int32(s.wikiMinWords(ctx))) // #nosec G115 — bounded setting
	if err != nil {
		return nil, err
	}

	presentation, err := s.store.ListWikiTopicPresentation(ctx)
	if err != nil {
		return nil, err
	}

	var resolveGuides func(string) []string
	if s.guideResolver != nil {
		resolveGuides = func(cat string) []string {
			return s.guideResolver.ResolveGuideBoostCategories(ctx, cat)
		}
	}

	return mergeTopicRows(counts, presentation, resolveGuides), nil
}

// topicExcerpt trims prose to cap bytes at a word boundary, ellipsis-
// terminated when truncated. Short text passes through untouched.
func topicExcerpt(text string, cap int) string {
	text = strings.TrimSpace(text)
	if len(text) <= cap {
		return text
	}

	// Reserve the ellipsis width (3 bytes in UTF-8) so the trimmed excerpt
	// never exceeds the byte cap.
	budget := cap - len("…")
	if budget < 1 {
		budget = 1
	}

	cut := text[:budget]
	// Walk back to the last space so words never split mid-token.
	if idx := strings.LastIndex(cut, " "); idx > 0 {
		cut = cut[:idx]
	}

	return strings.TrimSpace(cut) + "…"
}

// readMinutes derives the reading-time affordance: ceil(words/200), with a
// 1-minute floor for any non-empty prose and 0 for empty (the row hides it).
func readMinutes(text string) int {
	words := len(strings.Fields(text))
	if words == 0 {
		return 0
	}

	minutes := (words + 199) / 200
	if minutes < 1 {
		minutes = 1
	}

	return minutes
}

// validTopicSorts is the closed sort vocabulary for topic listings.
var validTopicSorts = map[string]bool{"recent": true, "popular": true, "az": true}

// validTopicCategory is the category-token shape (§80 Topics amendment) —
// anything else is a malformed request, not an empty result set.
var validTopicCategory = regexp.MustCompile(`^[a-z0-9_]+$`)

// ErrInvalidCategory marks a malformed topic category token — the handler
// maps it to 400 invalid_category (distinct from a valid-but-empty topic,
// which is a 200 empty page).
var ErrInvalidCategory = errors.New("invalid category")

// ListTopicPages serves GET /wiki/topics/{category}/pages — one paginated
// cross-space listing with excerpts and read times batch-derived from the
// latest approved prose revisions (§80 Topics amendment). Rows carry the
// §43 indexability floor (seo.sitemap.wiki_min_words): the listing is a
// public discovery surface, and a row guests would bounce off is a dead
// end by definition. Returns the effective limit so the pagination
// envelope never echoes an uncapped echo of the request.
func (s *Service) ListTopicPages(ctx context.Context, category, level, region, search, sort string, page, limit int32) ([]WikiTopicPageDTO, int64, int32, error) {
	if !validTopicCategory.MatchString(category) {
		return nil, 0, 0, ErrInvalidCategory
	}

	if !validTopicSorts[sort] {
		return nil, 0, 0, fmt.Errorf("%w: sort must be recent, popular or az", ErrInvalidInput)
	}

	if page < 1 {
		page = 1
	}

	if limit <= 0 {
		// §80 plan contract — the topic listing reuses the directory's
		// admin-configurable page size rather than hardcoding one.
		limit = 24
		if s.settings != nil {
			limit = clampInt32Setting(s.settings.GetIntOr(ctx, "wiki.destinations_page_limit", 24), 1, 100)
		}
	}

	if limit > 100 {
		limit = 100
	}

	if limit < 1 {
		limit = 1
	}

	minWords := int32(s.wikiMinWords(ctx)) // #nosec G115 — bounded setting

	rows, total, err := s.store.ListWikiTopicPages(ctx, category, level, region, search, sort, page, limit, minWords)
	if err != nil {
		return nil, 0, 0, err
	}

	// Batch the prose fetch — one query per listing, never per row.
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}

	contents, err := s.store.LatestApprovedRevisionContents(ctx, ids)
	if err != nil {
		return nil, 0, 0, err
	}

	out := make([]WikiTopicPageDTO, 0, len(rows))
	for _, r := range rows {
		dto := WikiTopicPageDTO{
			SpaceSlug:  r.SpaceSlug,
			SpaceName:  r.SpaceName,
			SpaceLevel: r.SpaceLevel,
			GeoCode:    r.GeoCode,
			Slug:       r.Slug,
			Title:      r.Title,
			IsFeatured: r.IsFeatured,
			HelpfulUp:  r.HelpfulUp,
		}
		if r.UpdatedAt.Valid {
			dto.UpdatedAt = r.UpdatedAt.Time.UTC().Format(time.RFC3339)
		}

		if body, ok := contents[r.ID]; ok {
			plain := rag.ExtractPlainText(string(body))
			dto.Excerpt = topicExcerpt(plain, 160)
			dto.ReadMinutes = readMinutes(plain)
		}

		out = append(out, dto)
	}

	return out, total, limit, nil
}
