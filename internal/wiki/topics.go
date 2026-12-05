package wiki

// Ref: japaconnect-engineering/sections/80-destination-wiki.md (Topics amendment)
// Cross-destination topics aggregation — cached, singleflighted, public data.

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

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

// topicLabelForDisplay strips the literal "{name} " host-template prefix
// (migration 000910) — a cross-destination topic has no host name.
func topicLabelForDisplay(label string) string {
	return strings.TrimSpace(strings.TrimPrefix(label, "{name} "))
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
	counts, err := s.store.ListWikiTopicCounts(ctx)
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
