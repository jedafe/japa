# Wiki UX Upgrade Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rebuild `/wiki` and `/wiki/*` into a discovery-first knowledge hub — visible identity, always-on search, featured guides/destinations with real photography, cross-destination topic pages, and explicit mobile-inline fallbacks for everything the desktop right rail carries — matching the approved mockups (`Japa.to Wiki_ Explore Your Journey.png`, `Japa.to Wiki_ Explore, Discover, Move.png`) and the `/compare` upgrade's UX standard.

**Architecture:** Three additive backend extensions to `internal/wiki` (`header_url` on paginated destinations, `GET /wiki/topics` aggregation, `GET /wiki/topics/{category}/pages` cross-destination listing) plus a frontend rebuild of the wiki landing, destination index, and page detail around existing shared primitives (`EntityHero`, `CompareCategoryCard`→`CategoryTile`, `WikiTabs`, `EmptyState`, `GuideSlideOver`). All reading/editing/feedback logic is preserved — this is a presentation-layer reorganization over existing data, plus the three read-only endpoints.

**Tech Stack:** Go + sqlc + pgx/v5 (`internal/wiki`), SvelteKit 2 + Svelte 5 runes + Tailwind v4 (`apps/main`), vitest, `go test`, Playwright/agent-browser for visual verification.

**Mockup decisions (confirmed with the project owner):**
1. Full-stack, all at once — backend additions are in scope.
2. Topics are **cross-destination topic pages** (`/wiki/topics/{category}`), backed by a new aggregation endpoint — not links out to `/guides`.
3. Guide-page navigation stays **tabbed** (mockup 2) — the mockup-1 docs-style left-TOC long-scroll is rejected: it collides with the app shell's left nav, and the tab model maps 1:1 to the backend's category/page structure (each tab a real, SEO-indexable page).
4. Destination cards become **photos with a flag accent** — `header_image_id`-derived photo as card art, small flag/geo-code badge overlay, flag-only fallback when no photo exists.

## Critical analysis of the mockups (what we adopt vs reject)

**Adopt:**
- Landing as a knowledge hub: visible H1 + mission (the current H1 block is literally `hidden`), always-visible search (currently rendered only when `total > 12`), featured-guide hero, topic browse with counts, popular-guides list with read-time/updated metadata, new-user assessment CTA.
- Photography on destination cards; featured-destination spotlight; region filter chips (exist); destination count + sort control.
- Guide page: prominent hero image, byline, Save/Share actions, quick-facts/at-a-glance rail (exists), related guides, "was this helpful" (exists), readiness-assessment cross-link.

**Reject / adapt:**
- Left "On this page" sidebar column (mockup 1) — collides with the shell's left nav; the existing right-rail TOC + inline `TocBlock` + `TocFloat` already cover it.
- Auto-playing carousels — the featured carousel is manual scroll-snap with dots/arrows, `prefers-reduced-motion` respected.
- Desktop-only thinking — the mockups never show mobile. **The single biggest real UX defect this plan fixes:** the app shell drops the right sidebar entirely below 1280px (`apps/main/src/lib/components/shell/AppShell.svelte` `@media (max-width: 1279px)`), so tablet/mobile wiki readers currently get **no quick facts, no related articles, no guides, no popular cities**. Every rail card that carries core wayfinding gets an inline `<xl` rendering in the content column.
- The bookmark icon on popular-guide rows is a stretch item (final pass), not core.

## Design direction

### `/wiki` landing — hub wireframe

```
┌──────────────────────────────────────────────────────────┐
│ EntityHero — crumbs Home/Wiki, BookOpen badge,           │
│ "The Japa.to Wiki" + mission line, stats:                │
│ N destinations · M guides · K topics                     │
│ actions: [How it works] [Start assessment]  art: HeroArtWiki│
├──────────────────────────────────────────────────────────┤
│ 🔍 Search the wiki…  (autocomplete type=wiki_page)       │
├──────────────────────────────────────────────────────────┤
│ FEATURED GUIDE — image right, eyebrow, title, excerpt,   │
│ [Read guide →]                          (or hidden if ∅) │
├──────────────────────────────────────────────────────────┤
│ Browse topics            View all topics ›               │
│ [tile][tile][tile][tile]  icon+name+"N guides"           │
│ [tile][tile][tile][tile]  2-col mobile / 4-col desktop   │
├──────────────────────────────────────────────────────────┤
│ Featured destinations                                    │
│ ◀ [photo-card][photo-card][photo-card] ▶  scroll-snap    │
│   Canada · 64 guides · flag badge        dots ●○○        │
├──────────────────────────────────────────────────────────┤
│ Explore the map (existing ExploreMapBlock, below fold)   │
├──────────────────────────────────────────────────────────┤
│ All destinations (96)           [region chips] [sort ▾]  │
│ [photo][photo][photo]  grid 2-col mobile / 3-col desktop │
│ …  [Load more]                                           │
├──────────────────────────────────────────────────────────┤
│ Popular guides              View all guides ›            │
│ [thumb] Title — category · 12 min · updated 3d ago       │
│ ×5 rows                                                  │
├──────────────────────────────┬───────────────────────────┤
│ Can't find what you need?    │ New to Japa.to?           │
│ [Request a guide]            │ [Start assessment →]      │
└──────────────────────────────┴───────────────────────────┘
```

Mobile: hero shrinks (art hidden — built into EntityHero), search stays, featured guide stacks image-on-top, tiles 2-col, carousel swipe, destinations 2-col, guides rows keep small thumbs.

### `/wiki/[space]` destination index — wireframe

```
┌──────────────────────────────────────────────────────────┐
│ breadcrumb row (Wiki › … › Name)      [New][Save][Share] │
├──────────────────────────────────────────────────────────┤
│ HERO PHOTO full-width (max-h-72..80, gradient overlay)   │
│   flag badge + Name + kind chip + tagline                │
│   meta: N guides · updated date                          │
│   (fallback: explore map / plain header when no photo)   │
├──────────────────────────────────────────────────────────┤
│ WikiTabs sticky — Overview | Why | Visa | Cost | … More▾ │
├──────────────────────────────────────────────────────────┤
│ intro prose                                              │
│ [xl:hidden QUICK FACTS card — inline on mobile/tablet]   │
│ Step-by-step guides — 3 photo cards + View all           │
│ Category sections — icon-tinted rows w/ sub-chips        │
│ Related entities (visa routes, universities…)            │
│ Ask-a-question CTA                                       │
│ [xl:hidden rail rescue: guides · related · popular]      │
└──────────────────────────────────────────────────────────┘
```

### `/wiki/[space]/[page]` article — changes only

- Action row gains Share (missing today); category chip becomes an eyebrow over the title.
- `<xl` inline insertions after the prose: quick facts (when space-scoped), related articles at the bottom.
- Prev/Next restyled as two cards (label + title) instead of bare links.

### `/wiki/topics` + `/wiki/topics/[category]` — new routes

```
/wiki/topics:        EntityHero + full tile grid (all categories, counts)
/wiki/topics/{cat}:  EntityHero(topic icon/name, N pages · M destinations)
                     filter row: search · level select · sort(recent|popular|az)
                     rows: [flag/photo] Page title — Space name · excerpt
                           8 min read · updated … · helpful count
                     pagination
                     "Guides about {topic}" — 4 guide cards + view all
```

## Global Constraints

- **Bun only, at repo root.** `bun install` in repo root only; never inside `apps/*`. Root `bun.lock` is the only lockfile.
- **Rule 16:** every piece of data comes from the API. No hardcoded topics, counts, or guide rows in frontend code. i18n fallback strings in `t()` calls are fine; data arrays are not.
- **All copy via `t()`** with `wiki.*` keys added to `apps/main/src/lib/i18n/en.json` (and `fr.json` where a translation exists — English fallback is acceptable for new keys, matching repo practice).
- **Tokens only:** `--color-*` CSS vars, `--radius*`. No hardcoded hex in components (hero accent uses `var(--color-primary)`). RTL icons keep `rtl:-scale-x-100`.
- **Svelte 5 runes** (`$state`, `$derived`, `$props`, `$effect`); lucide-svelte icons; Bits UI where applicable.
- **JEOS update first:** the three backend additions change §80's surface — append a short amendment to `.jeos/sections/80-destination-wiki.md` in the same commit as the first backend task (Rule 1: section files are the source of truth).
- **After sqlc changes:** run `sqlc generate` (config `sqlc.yaml`, queries in `internal/db/queries/`). Never hand-edit `internal/db/gen/` (Rule 2).
- **Commit to `main`** after every task, matching repo message style (`feat:`, `fix:` …). No AI attribution anywhere (Rule 17).
- **Feature-flag aware:** everything new degrades gracefully when `wiki.enabled` is off or endpoints are empty — sections hide themselves rather than render empty shells.
- **SEO preserved:** existing JSON-LD, canonicals, `noindex` crawl gates, and `rel="nofollow"` conventions on stub/thin pages are untouched.
- **Performance:** photos resolve through imgproxy (sized webp crops), `loading="lazy"` + `decoding="async"` below the fold, fixed aspect ratios to prevent CLS, `content-visibility:auto` on grid cards.

---

### Task 1: Backend — `header_url` on paginated `/wiki/destinations` rows

**Files:**
- Modify: `internal/db/queries/wiki.sql` (`ListWikiDestinations` ~line 189: add `sp.header_image_id` to SELECT and GROUP BY)
- Modify: `internal/wiki/store.go` (`WikiDestination` struct ~line 137, `ListWikiDestinations` mapping ~line 494)
- Modify: `internal/wiki/service.go` (`GetWikiDestinations` DTO mapping ~line 684, add `resolveHeaderURL`)
- Modify: `internal/wiki/handlers_types.go` or wherever `WikiDestinationDTO` is declared
- Modify: `.jeos/sections/80-destination-wiki.md` (Reader UX amendment — append)
- Test: `internal/wiki/service_ops_test.go` or nearest existing service test file (append)

**Interfaces:**
- Consumes: `spaces.header_image_id` (already selected by `/spaces` handlers; resolved via `media.GetMediaURL` with imgproxy opts).
- Produces: `WikiDestinationDTO.HeaderURL string` serialized as `header_url` (640×360 webp crop, empty when unset/unresolvable). Frontend Tasks 6+ consume it as `dest.header_url`.

- [ ] **Step 1: JEOS amendment**

Append to `.jeos/sections/80-destination-wiki.md` under the Reader UX amendment:

```markdown
**Destination card photos.** Paginated `GET /wiki/destinations` rows gain
`header_url` — the space's `header_image_id` resolved to a 640×360 webp
imgproxy crop (same resolution path as `logo_url`; paginated responses only,
empty string when unset or the resolver is unwired). Powers the photo-first
destination cards and featured carousel on the rebuilt `/wiki` landing.
```

- [ ] **Step 2: Write the failing test**

In the wiki service test file, add a mapping test mirroring the existing logo test pattern (check how `resolveLogoURL` is tested — if untested, test the DTO mapping instead):

```go
func TestGetWikiDestinations_HeaderURLMapping(t *testing.T) {
	// Given a destination row with a valid HeaderMediaID and a wired media
	// resolver, the DTO carries a non-empty HeaderURL; an invalid UUID
	// yields "". Mirror the table structure of the existing DTO tests.
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `go test ./internal/wiki/ -run TestGetWikiDestinations_HeaderURLMapping -v`
Expected: FAIL — `WikiDestinationDTO` has no `HeaderURL` field.

- [ ] **Step 4: Implement**

In `internal/db/queries/wiki.sql` `ListWikiDestinations`: add `sp.header_image_id` to the SELECT list (after `sp.logo_media_id`) and to the GROUP BY. Run `sqlc generate`.

In `internal/wiki/store.go`: add `HeaderMediaID pgtype.UUID` to `WikiDestination` and map `r.HeaderImageID` in `ListWikiDestinations`.

In `internal/wiki/service.go`:

```go
// resolveHeaderURL resolves a space header image to a 640×360 webp imgproxy
// URL — the card-art crop for photo-first destination tiles. Best-effort,
// never errors; mirrors resolveLogoURL.
func (s *Service) resolveHeaderURL(ctx context.Context, headerMediaID pgtype.UUID) string {
	if !headerMediaID.Valid || s.media == nil {
		return ""
	}
	m, err := s.media.GetMedia(ctx, headerMediaID)
	if err != nil {
		return ""
	}
	return s.media.GetMediaURL(&m, media.ImageProxyOpts{Width: 640, Height: 360, Format: "webp"})
}
```

In the paginate branch of `GetWikiDestinations` (next to `dto.LogoURL = ...`):

```go
dto.HeaderURL = s.resolveHeaderURL(ctx, d.HeaderMediaID)
```

Add `HeaderURL string `json:"header_url,omitempty"`` to `WikiDestinationDTO`.

Check `media.ImageProxyOpts` supports width+height crop semantics matching the logo call (verify against `internal/media` — if the opts struct uses different field names, mirror exactly what `spaces/Handlers.resolveHeaderURL` passes).

- [ ] **Step 5: Run tests**

Run: `go test ./internal/wiki/ -v -run 'TestGetWikiDestinations|TestListWikiDestinations'`
Expected: PASS. Then `go build ./...`.

- [ ] **Step 6: Commit**

```bash
git add internal/db/queries/wiki.sql internal/db/gen internal/wiki .jeos/sections/80-destination-wiki.md
git commit -m "feat(wiki): expose header_url on paginated destinations rows"
```

---

### Task 2: Backend — `GET /wiki/topics` aggregation endpoint

**Files:**
- Modify: `internal/db/queries/wiki.sql` (new `ListWikiTopicCounts` query)
- Modify: `internal/wiki/store_types.go` or `store.go` (store method)
- Modify: `internal/wiki/service_types.go`/`service.go` (`ListTopics`)
- Modify: `internal/wiki/handlers.go` (`HandleListTopics`) + `internal/server/server.go` (route, next to `/wiki/categories` ~line 9206)
- Modify: `internal/content/wiki_guides.go` (export the boost-map resolver for wiring)
- Modify: `.jeos/sections/80-destination-wiki.md` (append)
- Test: `internal/wiki/service_ops_test.go` (append) or a new `topics_test.go`

**Interfaces:**
- Consumes: `wiki_pages.category` tokens across all enabled wiki types; `wiki_type_categories` label/icon; the wiki→guide category alias map (`internal/content/wiki_guides.go` defaults + `wiki.guide_category_map` setting).
- Produces:

```
GET /api/v1/wiki/topics →
{ "data": [
  { "category": "cost_of_living", "label": "Cost of Living", "icon": "wallet" | null,
    "page_count": 137, "space_count": 42, "guide_categories": ["banking","culture_lifestyle"] }
] }
```

Sorted `page_count` DESC, label ASC tiebreak. Only categories with `page_count > 0` are returned (empty topics are noise on the landing). `label`/`icon` resolve from the `wiki_type_categories` row of the earliest-positioned enabled wiki type that declares the category (ties: lowest category position). `guide_categories` is the resolved boost list (exact slug + aliases) so the frontend topic page can query `/content?type=guide&guide_category=` without duplicating the server-side map.

- [ ] **Step 1: Write the failing test**

```go
func TestListTopics_AggregatesAcrossTypes(t *testing.T) {
	// Seed two spaces of different wiki types sharing the cost_of_living
	// category, one approved prose revision each, plus one stub-only page.
	// Expect: one topic row, page_count=2, space_count=2, label from the
	// earliest type's category row, guide_categories containing "banking".
}
```

(If the existing test harness can't seed wiki types cheaply, follow the harness conventions in `internal/wiki/service_ops_test.go`/`entity_test.go` — copy the closest existing fixture pattern.)

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/wiki/ -run TestListTopics -v`
Expected: FAIL — `ListTopics` undefined.

- [ ] **Step 3: Implement**

New query in `internal/db/queries/wiki.sql`:

```sql
-- name: ListWikiTopicCounts :many
-- §80 Topics amendment: cross-type aggregation of wiki pages per category
-- token. "Pages with real prose" mirrors the destination page_count rule —
-- a seeded stub has no approved non-fields revision.
SELECT wp.category,
       COUNT(DISTINCT wp.id) AS page_count,
       COUNT(DISTINCT wp.space_id) AS space_count
FROM wiki_pages wp
JOIN spaces sp ON sp.id = wp.space_id AND sp.deleted_at IS NULL AND sp.status = 'active'
JOIN wiki_type_configs wtc ON wtc.space_type_id = sp.space_type_id AND wtc.enabled = true
WHERE wp.is_active = true
  AND wp.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM wiki_revisions wr
      WHERE wr.wiki_page_id = wp.id
        AND wr.status = 'approved'
        AND wr.kind <> 'fields'
        AND wr.deleted_at IS NULL
  )
GROUP BY wp.category;
```

(`wiki_pages.deleted_at` confirmed — added by `migrations/000742_wiki_page_soft_delete.up.sql`.)

Label/icon resolution query:

```sql
-- name: ListWikiTopicPresentation :many
-- Label/icon per category token: the declaring row of the earliest-positioned
-- enabled wiki type (ties broken by category position, then label).
SELECT DISTINCT ON (wtc2.category)
       wtc2.category, wtc2.label, wtc2.icon
FROM wiki_type_categories wtc2
JOIN wiki_type_configs wtc ON wtc.space_type_id = wtc2.space_type_id AND wtc.enabled = true
ORDER BY wtc2.category, wtc.position ASC, wtc2.position ASC, wtc2.label ASC;
```

(`wiki_type_categories.icon` confirmed — added by `migrations/000753_wiki_category_icon.up.sql` as `icon text`.)

Service: `ListTopics(ctx)` joins counts × presentation in Go, drops zero-count categories, resolves `guide_categories` through an injected mapper:

```go
// GuideCategoryMapper resolves a wiki category token to the guide categories
// that should rank/filter for it — injected by the server wiring so wiki
// doesn't import content (dependency direction stays content→wiki-free).
type GuideCategoryMapper func(ctx context.Context, wikiCategory string) []string
```

Export the boost resolver in `internal/content/wiki_guides.go`:

```go
// ResolveGuideBoostCategories exposes resolveGuideBoostCategories for the
// wiki topics wiring (§80 Topics amendment).
func (s *Service) ResolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string {
	return s.resolveGuideBoostCategories(ctx, wikiCategory)
}
```

Wire in `internal/server/server.go` where wiki handlers are constructed (find the `wikiHandlers :=` / `wiki.NewHandlers` call site and add the mapper option/field). Route registration next to `/wiki/categories` (~line 9206), same auth posture (public read — confirm by matching the surrounding wiki reads):

```go
r.Get("/wiki/topics", wikiHandlers.HandleListTopics)
```

JEOS amendment appended in the same commit.

- [ ] **Step 4: Run tests + build**

Run: `go test ./internal/wiki/ ./internal/content/ -run 'Topic' -v && go build ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(wiki): cross-destination topics aggregation endpoint"
```

---

### Task 3: Backend — `GET /wiki/topics/{category}/pages` listing endpoint

**Files:**
- Modify: `internal/db/queries/wiki.sql` (`ListWikiTopicPages`, `CountWikiTopicPages`, `GetLatestApprovedRevisionContents` batch query)
- Modify: `internal/wiki/store.go`, `internal/wiki/service.go`, `internal/wiki/handlers.go`, `internal/server/server.go`
- Modify: `.jeos/sections/80-destination-wiki.md` (append)
- Test: `internal/wiki/topics_test.go` (append or new)

**Interfaces:**
- Consumes: Task 2's category vocabulary.
- Produces:

```
GET /api/v1/wiki/topics/{category}/pages?q=&level=&region=&sort=recent|popular|az&page=&limit=
→ { "data": [
    { "space_slug":"canada","space_name":"Canada","space_level":"country","geo_code":"CA",
      "slug":"cost-of-living","title":"Cost of Living in Canada","is_featured":true,
      "excerpt":"…160 chars…","read_minutes":8,"updated_at":"…","helpful_up":23 }
  ],
  "pagination": { "page":1,"limit":24,"total":137 } }
```

`sort`: `recent` = updated_at DESC (default), `popular` = helpful up-votes DESC then updated, `az` = title ASC. `level` matches `spaces.level` or the space_type slug (same convention as destinations). `excerpt`/`read_minutes` derive in Go from the latest approved non-fields revision content (plain-text extraction — find the existing Go-side TipTap text extractor, e.g. in the search indexer `internal/search/indexer.go` or RAG package, and reuse it rather than writing a second one).

- [ ] **Step 1: Write the failing test**

```go
func TestListTopicPages_FiltersAndSorts(t *testing.T) {
	// Seed pages in one category across two spaces (different levels),
	// cast helpful votes on one. Expect: default sort recent; sort=popular
	// puts the up-voted page first; level filter narrows; excerpt ≤160
	// chars; read_minutes ≥1 for non-empty prose.
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/wiki/ -run TestListTopicPages -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

Queries:

```sql
-- name: ListWikiTopicPages :many
SELECT wp.id, wp.slug, wp.title, wp.is_featured, wp.updated_at,
       sp.slug AS space_slug, sp.name AS space_name, sp.level AS space_level,
       sp.geo_code,
       (SELECT COUNT(*) FROM wiki_page_feedback f
         WHERE f.wiki_page_id = wp.id AND f.vote = 'up') AS helpful_up
FROM wiki_pages wp
JOIN spaces sp ON sp.id = wp.space_id AND sp.deleted_at IS NULL AND sp.status = 'active'
JOIN wiki_type_configs wtc ON wtc.space_type_id = sp.space_type_id AND wtc.enabled = true
LEFT JOIN space_types st ON st.id = sp.space_type_id
WHERE wp.category = @category
  AND wp.is_active = true
  AND EXISTS (SELECT 1 FROM wiki_revisions wr
              WHERE wr.wiki_page_id = wp.id AND wr.status = 'approved'
                AND wr.kind <> 'fields' AND wr.deleted_at IS NULL)
  AND (@level::text = '' OR sp.level = @level OR st.slug = @level)
  AND (@region::text = '' OR sp.region = @region)
  AND (@search::text = '' OR wp.title ILIKE '%' || @search || '%' OR sp.name ILIKE '%' || @search || '%')
ORDER BY
  CASE WHEN @sort::text = 'popular' THEN
    (SELECT COUNT(*) FROM wiki_page_feedback f WHERE f.wiki_page_id = wp.id AND f.vote = 'up')
  END DESC NULLS LAST,
  CASE WHEN @sort::text = 'recent' THEN wp.updated_at END DESC NULLS LAST,
  CASE WHEN @sort::text = 'az' THEN wp.title END ASC,
  wp.updated_at DESC
LIMIT NULLIF(@page_limit::int, 0) OFFSET @page_offset;

-- name: CountWikiTopicPages :one
-- same WHERE lattice, COUNT(*)

-- name: GetLatestApprovedRevisionContents :many
-- Latest approved non-fields revision content per page id (batch, one row
-- per page) for excerpt/read-time derivation.
SELECT DISTINCT ON (wr.wiki_page_id) wr.wiki_page_id, wr.content
FROM wiki_revisions wr
WHERE wr.wiki_page_id = ANY(@page_ids::uuid[])
  AND wr.status = 'approved'
  AND wr.kind <> 'fields'
  AND wr.deleted_at IS NULL
ORDER BY wr.wiki_page_id, wr.created_at DESC;
```

(Adjust to the exact revision-ordering convention used elsewhere — check how `current_content` is resolved in the existing page query and mirror it, e.g. there may be a `is_current` flag or a ordering by version/created_at.)

Service: validate `category` (`^[a-z0-9_]+$`, 400 `invalid_category` otherwise), unknown-but-valid categories return an empty page — not 404 (a topic with zero pages is a valid empty state). `sort` validation like destinations (`invalid_input` on unknown). Default limit from `wiki.destinations_page_limit` is fine to reuse; cap 100.

Excerpt/read-time: find the existing plain-text extraction for TipTap JSON (grep `internal/search/indexer.go` and `internal/rag` for the text flattener — reuse it). Excerpt = first 157 chars + `…` at word boundary; `read_minutes` = `max(1, ceil(words/200))` matching the frontend convention.

Route in `internal/server/server.go` **before** `/wiki/{space_slug}` so chi doesn't swallow `topics` as a space slug — actually chi matches literal segments before wildcards at the same position regardless of registration order, but register adjacent to `/wiki/topics` for readability:

```go
r.Get("/wiki/topics/{category}/pages", wikiHandlers.HandleListTopicPages)
```

Verify no conflict: `/wiki/topics` and `/wiki/topics/{category}/pages` are literal-first segments, while `/wiki/{space_slug}` is a wildcard — chi prefers the literal. Confirm with a quick handler test hitting `/api/v1/wiki/topics`.

JEOS amendment appended in the same commit.

- [ ] **Step 4: Run tests + build**

Run: `go test ./internal/wiki/ -run 'Topic' -v && go build ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(wiki): cross-destination topic pages listing endpoint"
```

---

### Task 4: Frontend — extract `CategoryTile` to shared ui + add fields API cache

**Files:**
- Create: `apps/main/src/lib/components/ui/CategoryTile.svelte`
- Modify: `apps/main/src/lib/components/ui/index.ts` (export)
- Modify: `apps/main/src/lib/components/compare/CompareCategoryCard.svelte` (re-export shim or update compare call sites)
- Modify: `apps/main/src/lib/api/wiki.js` — add in-flight/TTL cache to `getEntityFields`

**Interfaces:**
- Consumes: existing `CompareCategoryCard` props (`icon`, `tint`, `name`, `subtitle`, `count`, `href`, `selected`, `class`).
- Produces:
  - `CategoryTile` — the same tile, generically named; compare pages keep working unchanged.
  - `getEntityFields(entityType, entityId)` — now deduplicates concurrent calls and caches resolved payloads for 60s keyed by `{type}:{id}`, so `WikiQuickFacts` can render in the desktop rail AND inline on `<xl` without double-fetching.

- [ ] **Step 1: Move the component**

Copy `CompareCategoryCard.svelte` → `ui/CategoryTile.svelte`, rename the doc comment ("Category tile for directory/hub landings"), keep every prop and class identical. Export from `ui/index.ts`. Replace `CompareCategoryCard.svelte`'s contents with a thin re-export so no compare call site changes:

```svelte
<script lang="ts">
	// Back-compat shim — the tile graduated to the shared ui kit for the
	// wiki hub upgrade; new consumers import CategoryTile from ui.
	export { default } from '../ui/CategoryTile.svelte';
</script>
```

Hmm — Svelte can't re-export a component as default like that; instead make the shim a passthrough:

```svelte
<script lang="ts">
	import CategoryTile from '../ui/CategoryTile.svelte';
	let props = $props();
</script>

<CategoryTile {...props} />
```

Verify prop forwarding preserves `class` and snippet-less usage; alternatively update the two compare call sites (`compare/+page.svelte` imports) to `CategoryTile` directly and delete the old file — prefer this, it's only a few import sites (grep first).

- [ ] **Step 2: Add the fields cache**

In `apps/main/src/lib/api/wiki.js` wrap the existing exported fetch:

```ts
const fieldsCache = new Map<string, { at: number; promise: Promise<WikiEntityFieldsResponse> }>();
const FIELDS_TTL_MS = 60_000;

// Dedupes concurrent callers and caches for 60s — the wiki rail + mobile
// inline fallback render the same entity's facts twice on one page.
export function getEntityFields(entityType: string, entityId: string) {
	const key = `${entityType}:${entityId}`;
	const hit = fieldsCache.get(key);
	if (hit && Date.now() - hit.at < FIELDS_TTL_MS) return hit.promise;
	const promise = uncachedGetEntityFields(entityType, entityId).finally(() => {
		// Errors must not be cached — a transient failure shouldn't blank
		// the card for a minute.
		promise.catch(() => fieldsCache.delete(key));
	});
	fieldsCache.set(key, { at: Date.now(), promise });
	return promise;
}
```

(Rename the existing implementation to `uncachedGetEntityFields`; keep the public signature identical. Check whether `SuggestEdit`/`EntityFieldsPanel` also use it — the 60s TTL is safe for read-only rendering, but mutation flows (suggest-edit submission) must invalidate: add and export `invalidateEntityFieldsCache(entityType, entityId)` and call it from the suggest-edit success path.)

- [ ] **Step 3: Verify**

Run: `cd apps/main && bunx svelte-check --tsconfig ./tsconfig.json 2>&1 | tail -5` (baseline-compare error count before/after — repo may carry pre-existing warnings) and `bun run build` if feasible. Expected: no new errors.

- [ ] **Step 4: Commit**

```bash
git commit -m "refactor(main): share category tile, cache wiki entity fields"
```

---

### Task 5: Frontend — wiki shared components (destination card, carousel, featured guide, topic tile wiring, popular guides, assessment CTA)

**Files:**
- Create: `apps/main/src/lib/components/wiki/WikiDestinationCard.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiCarousel.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiFeaturedGuide.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiPopularGuides.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiAssessmentCta.svelte`
- Create: `apps/main/src/lib/components/heroes/HeroArtWiki.svelte`
- Test: none (visual components — verified in Task 13's screenshot pass)

**Interfaces** — these are the building blocks Tasks 6-9 compose:

- `WikiDestinationCard` props: `{ slug, name, geoCode?, region?, pageCount, headerUrl?, logoUrl?, href, class? }` — renders aspect-[4/3] photo card: `header_url` object-cover; on missing photo falls back to the bundled `flagUrl(geoCode)` art, then the emoji/globe fallback (same chain as today). Overlay: bottom gradient, name + geo-code chip + `{count} guides` in white, small flag badge (`flagUrl`, 20×14 rounded-2px) top-start when a photo is shown (flag accent per owner decision). Hover: slight scale on image, border-primary. `content-visibility:auto`, `loading="lazy"` below first row.
- `WikiCarousel` props: `{ items: T[], itemWidth?, ariaLabel }` + `item` snippet — horizontal scroll-snap container (`snap-x snap-mandatory`, `scroll-smooth` unless reduced motion), prev/next buttons appearing on desktop hover and always on touch, dot indicators synced via scroll position (`IntersectionObserver` or scroll-left math — match the closest existing carousel in the codebase if one exists; grep `snap-x` first), keyboard-focusable, buttons `aria-label`s, edge fade masks optional.
- `WikiFeaturedGuide` props: `{ guide: GuideListItem }` — mockup card: eyebrow `wiki.featured_guide`, title (2 lines max), purpose/excerpt, read-time chip, primary CTA `Read guide →` linking `/guide/{slug}`, right-side image (`featured_image_url ?? header_image_url` via `remoteImageUrl`) — on mobile image stacks on top aspect-[16/9].
- `WikiPopularGuides` props: `{ guides: GuideListItem[], viewAllHref? }` — rows: 56px thumb, title line-clamp-1, meta line `category label · N min read · Updated {relative}` (use `RelativeTime` component — check `#lib/components/ui/RelativeTime.svelte` exists, it does), whole row an anchor to `/guide/{slug}`.
- `WikiAssessmentCta` — small card: "New to Japa.to?" + "Take our readiness assessment…" + primary button to `/tools/readiness`. Verify the exact public route exists (`apps/main/src/routes/(app)/tools/readiness`).
- `HeroArtWiki` — decorative hero art in the vocabulary of the other `HeroArt*.svelte` files: open-book/compass/globe motif, accent-driven, `aria-hidden`, desktop-only rendering is handled by `EntityHero` itself. **Read `HeroArtCompare.svelte` first and match its structure/size.**

All copy through `t('wiki.*', …)` — add keys to `apps/main/src/lib/i18n/en.json` in the same commit: `wiki.featured_guide`, `wiki.read_guide`, `wiki.browse_topics`, `wiki.view_all_topics`, `wiki.featured_destinations`, `wiki.all_destinations`, `wiki.popular_guides`, `wiki.view_all_guides`, `wiki.new_to_japa`, `wiki.new_to_japa_body`, `wiki.start_assessment`, `wiki.search_placeholder` ("Search the wiki…"), `wiki.guides_count`/`wiki.guides_count_one`, `wiki.explore_map_title`, etc.

- [ ] **Step 1: Build `WikiDestinationCard` + `WikiCarousel`**
- [ ] **Step 2: Build `WikiFeaturedGuide` + `WikiPopularGuides` + `WikiAssessmentCta`**
- [ ] **Step 3: Build `HeroArtWiki` + i18n keys**
- [ ] **Step 4: Verify with a scratch render** — temporarily mount the components on a test route or in `/wiki` behind the existing structure, screenshot desktop + mobile viewport (agent-browser), delete the scratch wiring. Expected: cards render photos/flags correctly, carousel scrolls and dots track, no layout shift from unsized images.
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(main): wiki hub shared components"
```

---

### Task 6: Rebuild `/wiki` landing as the knowledge hub

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/+page.server.ts` — extend load
- Modify: `apps/main/src/routes/(app)/wiki/+page.svelte` — rebuild layout
- Modify: `apps/main/src/lib/i18n/en.json` (keys)
- Uses: Tasks 1, 2, 4, 5 outputs.

**Server load additions** (all parallel `Promise.all`, each `.catch()`-degrading to empty so the page never 500s on one failed upstream):

```
topics           GET /wiki/topics                                        → topics[]
featuredGuides   GET /content?type=guide&featured=1&page_size=1          → hero guide (fallback: sort=popular&page_size=1)
popularGuides    GET /content?type=guide&sort=popular&page_size=5        → rows
```

(Featured-destination carousel data needs no extra call — derive client-side: top 8 by `page_count` from the already-loaded destination window when sort=page_count is available, else a second tiny call `GET /wiki/destinations?level={gallery}&sort=page_count&limit=8&page=1` with the same has_content/region rules. Prefer the explicit second call — the default A–Z first page won't contain the most-guideful destinations.)

**Page structure** (replaces the current template top-to-bottom; keeps the builder-blocks hero override when `data.builderBlocks` is set — the builder page still wins the hero slot, everything below it is the new hub):

1. `<EntityHero icon={BookOpen} heading={t('wiki.hub_title','The Japa.to Wiki')} description={t('wiki.landing_description')} accent="var(--color-primary)" crumbs=[Home, Wiki] stats=[destinations total, guides total (sum of topics page_count, or omit if zero), topics count]>` with `art` = `HeroArtWiki`, actions snippet: "How it works" ghost button opening `GuideSlideOver` (reuse the compare pattern: admin-editable via a `wiki_guide` general-setting key — check the compare implementation's settings key `compare_guide` in `+page.svelte` and mirror it with `wiki_guide`; verify the admin settings payload accepts it — if not, use the non-editable fallback guide content only), and a secondary link-button "Start assessment →" to `/tools/readiness`. Container `--page-gutter` matching compare (`max(1rem, calc((100% - 72rem)/2))`), content column `max-w-6xl` — **widen from the current max-w-4xl**, the hub needs the breathing room the mockups use.
2. Search panel: the existing `Autocomplete` component but fed by `GET /search/autocomplete?type=wiki_page&q=` — check the response shape (`AutocompleteSuggestion`) and map `title`/`url`; fall back to the destination-level fetcher if the search endpoint errors. Selecting a result navigates to its URL. Always rendered (drop the `total > 12` gate).
3. `WikiFeaturedGuide` (hidden when no guide).
4. Browse topics — `CategoryTile` grid (`grid-cols-2 lg:grid-cols-4`), tinted icons via the existing `categoryIconResolved`/`categoryTint` helpers keyed by the category token, count = `page_count` formatted `{count} guides`, href `/wiki/topics/{category}`. Show first 8 (sorted as returned — page_count desc); "View all topics ›" links `/wiki/topics`.
5. Featured destinations — `WikiCarousel` of `WikiDestinationCard` (top-by-guides sample), each card linking `/wiki/{slug}`.
6. Explore-map section (existing block, now under a real section heading).
7. All destinations — header row: "All destinations ({total})" + existing sort select; existing region chips row; grid of `WikiDestinationCard` replacing the inline flag tiles (`grid-cols-2 md:grid-cols-3`); keep the load-more accumulation logic exactly as-is (it already paginates correctly), passing `header_url`/`logo_url` through.
8. Popular guides — `WikiPopularGuides` + "View all guides ›" → `/guides`.
9. Bottom pair: existing request-a-guide card (keep markup, restyle to match) + `WikiAssessmentCta` side by side on `sm+`.

**Things to preserve verbatim:** `SeoHead` + JSON-LD blocks, the `wikiEnabled`/`structuredEditsOn` gates, builder-blocks override, region param behavior, guest `has_content` behavior, `?sort` param contract.

- [ ] **Step 1: Extend the server load + write it failing-first manually** (no test infra for SSR loads in this repo — verification is the svelte-check + screenshot pass in Task 13)
- [ ] **Step 2: Rebuild the template section by section** — commit-per-section is fine within the task, or one commit at the end; keep the old grid code until the new card grid renders correctly, then delete.
- [ ] **Step 3: Screenshot verification loop** — run `cd apps/main && bunx vite dev --port 3000` (or use the running instance), open `/wiki` in agent-browser at 1440px and 390px, iterate on spacing/typography until it matches the mockups' information hierarchy. Check: search always visible, tiles aligned, carousel swipe works with touch emulation, images lazy-load without CLS.
- [ ] **Step 4: `bunx svelte-check` clean of new errors**
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(wiki): rebuild landing as discovery-first knowledge hub"
```

---

### Task 7: Mobile rail rescue — extract rail cards + `WikiMobileRail` inline fallbacks

**Files:**
- Create: `apps/main/src/lib/components/wiki/WikiRelatedCard.svelte` (extracted from `WikiSidebar`)
- Create: `apps/main/src/lib/components/wiki/WikiGuidesCard.svelte` (extracted from `WikiSidebar`)
- Create: `apps/main/src/lib/components/wiki/WikiPopularPlacesCard.svelte` (extracted)
- Create: `apps/main/src/lib/components/wiki/WikiMobileRail.svelte`
- Modify: `apps/main/src/lib/components/wiki/WikiSidebar.svelte` (compose the extracted cards)
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/+page.svelte` and `[page_slug]/+page.svelte` (mount the inline fallback)

**Interfaces:**
- Consumes: Task 4's deduped `getEntityFields` (quick facts fetch once per entity even when rendered twice).
- Produces: `WikiMobileRail` props `{ spaceSlug, spaceName, spaceId, spaceLevel, pages, guides?, currentPageSlug?, wikiOnly }` — renders, inside a single `xl:hidden` wrapper at the end of the content column: quick facts (`WikiQuickFacts`), guides card, related-articles card, popular-places card. Each card hides itself when empty, so the wrapper collapses to nothing when there's no data. The popular-places fetch (client-side `/wiki/destinations?within=`) must also dedupe — it's keyed by space slug in a module-level cache identical in spirit to Task 4 (extract the fetch logic into the shared card; `WikiSidebar` and `WikiMobileRail` both use it, so the extraction itself dedupes because only one instance of each card type mounts per breakpoint... careful: `xl:hidden` + rail hidden by the shell means both exist in DOM at once on desktop (rail visible, inline hidden) — the inline copy still mounts and fetches! Gate the mobile rail's fetching with a `mediaQuery` check: only fetch when `window.matchMedia('(max-width: 1279px)').matches`, re-evaluating on resize. Implement via a tiny `mediaQueryStore` utility if one exists — grep `matchMedia` in `#lib` first and reuse the existing pattern).

- [ ] **Step 1: Extract the three cards from WikiSidebar** — cut each `<section>` into its own component with props; `WikiSidebar` composes them; verify the sidebar renders unchanged (screenshot diff).
- [ ] **Step 2: Build `WikiMobileRail`** with the matchMedia gate.
- [ ] **Step 3: Mount on both wiki routes** at the end of the center column.
- [ ] **Step 4: Verify** — at 1440px: no duplicate visible cards, one network fetch per entity; at 1100px and 390px: cards appear inline in order quick-facts → guides → related → places.
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(wiki): inline mobile fallbacks for rail cards"
```

---

### Task 8: Rebuild `/wiki/[space]` destination index header + content organization

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/+page.svelte`
- Modify: `apps/main/src/lib/components/wiki/WikiTabs.svelte` (mobile polish: active-tab scroll-into-view + edge fades)
- Modify: `apps/main/src/lib/i18n/en.json`

**Interfaces:**
- Consumes: `data.spaceDetail.header_url` (exists), `logo_url`, `data.index` counts, `cardGroups` etc. — all already loaded, no server changes.

**Changes:**

1. **Hero treatment.** When `heroUrl` exists, render the hero photo full-width (`max-w-3xl` column widens to `max-w-4xl` for the header band) `h-44 sm:h-64` object-cover rounded-2xl with a bottom gradient overlay; the flag/logo badge (existing `displayLogo`, `h-14 w-14` ring-2 ring-surface) overlaps the hero's bottom-start edge `-mt-7 ms-4`; title + kind chip + tagline sit next to/below the badge. Meta line under tagline: `{total pages} guides · Updated {lastUpdated}` (both already computed). The explore-map variant (when geo resolves and the map lazy-loads) stays as today — the map replaces the static hero, and the badge/title treatment applies to whichever hero renders. When neither exists, keep the current plain title block.
2. **Action row stays** in the breadcrumb bar (already compact: New page / Save / Share) — restyle buttons to the shared `rounded-[var(--radius)] border` pattern already in use; no layout change.
3. **WikiTabs mobile polish:** on mount and active-tab change, `scrollIntoView({ inline: 'nearest' })` the active tab within the strip (the strip already collapses overflow into "More" — verify measurement still correct after the hero change since width context changes). Add edge-fade gradients when scrollable. Do not rewrite the measurement logic.
4. **Content organization:** keep the existing order (intro → guides sample → category cards → related entities → CTA → data panel) with these upgrades:
   - Insert `<WikiMobileRail>` inline facts card right after the intro on `<xl` (part of Task 7's mount; the rest of the rail rescue renders at page bottom).
   - Category cards: upgrade rows — larger touch target (`py-4` → `py-4.5` on mobile fine), icon chip keeps category tint, add the per-category page count chip (`{n}` pages — derive from `group.pages.length + group.templates.length`), keep sub-link chips. Add `active:scale-[0.99]` press feedback on mobile.
   - Guide sample cards: verify `ContentGridCard` renders cover images — if guides lack covers, the row already degrades; no change.
   - "Compare with other countries/regions" cross-link — when the space level maps to a comparison type (check `compareFamilies`/type list already loaded? — simplest: reuse the existing rollup compare-rail convention: link `/compare?type={countries|states|cities|universities}&source={level}&preselect={spaceId}` only when that type exists; implement as a small ghost link under the quick-facts/data panel, matching the mockup's "Compare with other countries ›").
5. **Readiness cross-link:** small inline card after the guides section: "Not sure where to start? Take the readiness assessment" → `/tools/readiness` (reuse `WikiAssessmentCta`).

**Preserve:** SEO blocks, breadcrumb ancestors logic, save-toggle logic, guest-empty states, directory/entity groups, wiki-only banner.

- [ ] **Step 1: Hero + badge + meta**
- [ ] **Step 2: WikiTabs scroll-into-view + fades**
- [ ] **Step 3: Content upgrades (counts, compare link, assessment card)**
- [ ] **Step 4: Screenshot loop** — 1440/768/390px on a country space, a city space, and a university space; verify hero fallbacks (photo / map / none).
- [ ] **Step 5: svelte-check + commit**

```bash
git commit -m "feat(wiki): photo-first destination index header and content polish"
```

---

### Task 9: Polish `/wiki/[space]/[page]` article — actions, mobile insertions, prev/next cards

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/[page_slug]/+page.svelte`
- Modify: `apps/main/src/lib/i18n/en.json`

**Changes:**

1. **Header:** category chip moves above the title as an eyebrow (`text-xs uppercase tracking-wide` tinted in the category color); title stays. Byline row unchanged (already matches mockup).
2. **Action row:** add `ShareButton` (exists in `#lib/components/ui`) next to History; group order: Edit (primary) · History · Share · Calculator-conditional. Overflow into a small menu on very narrow screens is optional — wrap is acceptable (`flex-wrap` already).
3. **Mobile insertions** (`xl:hidden`, using Task 7 cards):
   - After the prose/structured panels: quick facts for the host space when they exist.
   - After the helpful widget: related-articles card (excludes current page — `WikiRelatedCard` already supports this).
4. **Prev/Next restyle:** two cards in a `grid-cols-2 gap-3` (single column when only one), each a bordered surface card: small uppercase label ("Previous"/"Next" via `t('wiki.prev_page')`/`t('wiki.next_page')` — add keys) + truncated title + chevron on the outer edge; mobile-friendly min-h-14.
5. **TOC:** verify `TocBlock` renders expanded enough on mobile (the mockups effectively expose TOC on-page); keep collapsed-by-default but ensure the toggle is obvious (`chevron` rotate). No structural change.
6. **Helpful widget:** verify it matches mockup placement (it does — bottom card); restyle yes/no buttons with icons already present.

- [ ] **Step 1–4 implementation**
- [ ] **Step 5: Screenshot loop** — article with long TOC at 390px: check tab strip, TOC, inline facts, related bottom; 1440px: rail unchanged.
- [ ] **Step 6: svelte-check + commit**

```bash
git commit -m "feat(wiki): article mobile fallbacks, share action, prev/next cards"
```

---

### Task 10: `/wiki/topics` index + `/wiki/topics/[category]` pages

**Files:**
- Create: `apps/main/src/routes/(app)/wiki/topics/+page.server.ts` + `+page.svelte`
- Create: `apps/main/src/routes/(app)/wiki/topics/[category]/+page.server.ts` + `+page.svelte`
- Modify: `apps/main/src/lib/i18n/en.json`
- Consumes: Tasks 2-5 outputs.

**CRITICAL ROUTING CHECK FIRST:** `apps/main/src/routes/(app)/wiki/[space_slug]` is a dynamic segment — a literal `topics` directory sibling **wins** in SvelteKit (static segments beat dynamic). Verify no existing destination space is literally slugged `topics` (extremely unlikely — it's a reserved-ish word; note in the commit that the slug becomes unreachable if it ever exists, same class of tradeoff as the existing `/wiki/e` literal). Also confirm `/wiki/e` proves the precedent — yes, it already shadows the space slug `e`.

**`/wiki/topics` index:** `EntityHero` (icon `LayoutGrid` or `BookOpen`, crumbs Home/Wiki/Topics, stats total topics+pages) + the full `CategoryTile` grid sorted by count, each tile subtitle showing `{space_count} destinations` and count `{page_count} guides`. Server load: `GET /wiki/topics` — degrade to empty-state ("No topics yet") on error.

**`/wiki/topics/[category]` detail:**
- Server load: parallel — topic metadata (find within `GET /wiki/topics` rows; 404 the page via `error(404)` when the category token is absent there — except don't 404 when topics endpoint errors entirely: render empty state instead to avoid false 404s during outages), first page of `GET /wiki/topics/{category}/pages` with the URL's `sort`/`level`/`q`/`page` params, and `GET /content?type=guide&guide_category={first mapped guide_category}&page_size=4` when `guide_categories` is non-empty.
- `EntityHero` — topic icon (same `categoryIconResolved`), name = topic label, description from a `wiki.topic_desc_{category}` i18n key family with a generic fallback, stats: `{page_count} guides` · `{space_count} destinations`.
- Filter row: search input (debounced, URL-driven like compare's `setSearch`), level select (`JceSelect` — options: all + the distinct levels present in results or a static geo chain country/state/city/university — prefer deriving from `/wiki/types` already loaded in root? simplest: static options list is a Rule-16 violation risk; instead derive client-side from the unfiltered first page's `space_level` values — document the choice), sort select (Recent/Most helpful/A–Z), all URL-param driven (`goto` + server reload, same pattern as compare).
- Result rows: card list — start-side mini thumb (space photo `header_url` if the listing endpoint is extended to carry it — hmm: scope decision — v1 rows use the **flag** for geo levels and a category-tinted icon chip otherwise; extending the endpoint with space header is a cheap follow-up, note it in the JEOS amendment as optional), title, `space_name` as a breadcrumb-ish line with geo_code chip, excerpt line-clamp-2, meta row: read minutes · updated · helpful count (`ThumbsUp` icon). Row links `/wiki/{space_slug}/{slug}` with the `rel=nofollow` convention for consistency — topic pages list only prose-bearing pages (the endpoint filters), so nofollow is unnecessary; omit.
- Pagination: reuse `PaginationControls`.
- Guides section: "Step-by-step guides" strip — 4 `ContentGridCard` (reuse `guideToFeedItem`) + "View all" link to `/guides?category={slug}` (verify `/guides` reads `?category=` — yes it does).
- Empty topic (valid but no pages): `EmptyState` with copy "No guides in this topic yet" + link back to `/wiki/topics`.

- [ ] **Step 1: topics index**
- [ ] **Step 2: topic detail + filters + rows**
- [ ] **Step 3: guides blend + empty states**
- [ ] **Step 4: Screenshot loop + svelte-check + commit**

```bash
git commit -m "feat(wiki): cross-destination topic browse pages"
```

---

### Task 11: `/wiki/e` entity surfaces + guides subpage alignment sweep

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/e/+page.svelte`, `e/[type_slug]/+page.svelte`, `e/[type_slug]/[entity]/[page_slug]/+page.svelte` (small alignment only)
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/guides/+page.svelte` (small alignment)

Light-touch consistency pass — these surfaces already use `EntityHero` and the tab strip:

1. Apply the same mobile-rail rescue where a sidebar exists (entity pages use `WikiSidebar`? — check; if yes, mount `WikiMobileRail` the same way).
2. Verify filter controls collapse gracefully at 390px — move any overflowing sort/filter selects into the modal pattern (`JceSelect modal`) the compare workspace uses.
3. Verify typography/breadcrumbs match the new wiki pages (same crumb size, same gutter).

- [ ] **Step 1–3 + screenshot sweep + commit**

```bash
git commit -m "feat(wiki): align entity surfaces with hub design language"
```

---

### Task 12: Full verification pass — responsive, a11y, performance, regression

- [ ] **Step 1: Route matrix screenshots** — agent-browser at 1440 / 768 / 390 px: `/wiki`, `/wiki/topics`, `/wiki/topics/cost_of_living` (or whichever category has data), `/wiki/{a-country}`, `/wiki/{a-country}/{a-page}`, `/wiki/e/university` — compare against mockups for hierarchy; check no horizontal overflow anywhere (`document.documentElement.scrollWidth <= innerWidth`).
- [ ] **Step 2: Interaction checks** — carousel keyboard/swipe, search autocomplete keyboard nav, tabs overflow into More at 390px, save/share toggles, helpful widget, load-more accumulation, region chip filtering, sort persistence in URL, back/forward resync.
- [ ] **Step 3: Accessibility pass** — focus visible on all new controls, aria-current on tabs/chips, carousel `aria-roledescription`, images with empty alt are decorative-only, reduced-motion: carousel `scroll-smooth` disabled.
- [ ] **Step 4: Performance check** — landing initial payload: hero images sized crops only, map still lazy/below fold, no duplicate `/wiki/destinations` calls on load (network tab), fields API single-fetch per entity.
- [ ] **Step 5: Guest vs member** — verify `has_content` guest filtering still applies to the grid and the featured carousel doesn't leak stub-only destinations to guests (it must use the same `has_content` param when unauthenticated — check Task 6 implemented this).
- [ ] **Step 6: Dark mode + RTL spot-check** — EntityHero has dark-variant styles already; verify card overlays readable in dark theme; `rtl:-scale-x-100` on directional icons.
- [ ] **Step 7: `bun run build` in apps/main, `go build ./...`, full `go test ./internal/wiki/ ./internal/content/`**
- [ ] **Step 8: Final commit**

```bash
git commit -m "feat(wiki): responsive and accessibility verification pass"
```

---

## Self-review notes

- Spec coverage: mockup elements → featured guide (T5/T6), topics (T2/T3/T10), photos (T1/T5), carousel (T5/T6), popular guides (T5/T6), quick facts mobile (T7), tabs polish (T8), save/share (T8/T9), assessment CTA (T5/T8), request-a-guide (kept, T6), was-this-helpful (exists), readiness (T5/T8), sort/count destinations (T6), region chips (kept), byline/read-time (exists).
- Risk: chi routing of `/wiki/topics` vs `/wiki/{space_slug}` — chi prefers literal segments over wildcards, but must be smoke-tested; `/wiki/e` is the existing precedent.
- Risk: `GuideSlideOver` admin-edit path depends on a general-settings key accepting `wiki_guide` — fallback is read-only content; don't block the landing on it.
