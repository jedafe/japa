# Wiki UX Upgrade Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Rebuild `/wiki` and `/wiki/*` into a discovery-first knowledge hub — visible identity, always-on search, featured guides/destinations with real photography, a dedicated `/wiki/destinations` directory, cross-destination topic pages, and explicit mobile-inline fallbacks for everything the desktop right rail carries — matching the approved mockups (`Japa.to Wiki_ Explore Your Journey.png`, `Japa.to Wiki_ Explore, Discover, Move.png`) and the `/compare` upgrade's UX standard.

**Architecture:** Four additive backend extensions to `internal/wiki` (batched `header_url` on paginated destinations, `GET /wiki/featured-destinations`, `GET /wiki/topics` aggregation, `GET /wiki/topics/{category}/pages` listing) plus a frontend split of the current landing into a pure hub (`/wiki`) and a paginated directory (`/wiki/destinations`), built on existing shared primitives (`WikiTabs`, `EmptyState`, `PaginationControls`, `GuideSlideOver`, generalized `CategoryTile`/`CardRail`). All reading/editing/feedback logic is preserved — this is a presentation-layer reorganization over existing data, plus the read-only endpoints.

**Tech Stack:** Go + sqlc + pgx/v5 (`internal/wiki`), SvelteKit 2 + Svelte 5 runes + Tailwind v4 (`apps/main`), vitest, `go test`, agent-browser for visual verification.

**Mockup decisions (confirmed with the project owner):**
1. Full-stack, all at once — backend additions are in scope.
2. Topics are **cross-destination topic pages** (`/wiki/topics/{category}`), backed by a new aggregation endpoint — not links out to `/guides`.
3. Guide-page navigation stays **tabbed** (mockup 2) — the mockup-1 docs-style left-TOC long-scroll is rejected: it collides with the app shell's left nav, and the tab model maps 1:1 to the backend's category/page structure (each tab a real, SEO-indexable page).
4. Destination cards become **photos with a flag accent** — `header_image_id`-derived photo as card art, small flag/geo-code badge overlay, flag-only fallback when no photo exists.

**Structure decision (from the v2 review):** both mockups independently put the destination directory on its own page (`/wiki/destinations`) — the `/wiki` hub carries no destination grid at all. The v1 plan folded everything into one very long landing; v2 adopts the mockup split. Destination detail URLs stay at `/wiki/{space}` (the mockups' `/wiki/destinations/canada` is aspirational — migrating URLs would break every canonical/JSON-LD/bookmark in the wild); the breadcrumb visually gains the `Destinations` crumb.

## Critical analysis of the mockups (what we adopt vs reject)

**Adopt:**
- Hub/directory split: `/wiki` = search + featured guide + topics + popular guides + assessment CTA; `/wiki/destinations` = destination-scoped search + featured-destination carousel + region filter + sortable photo grid + request-a-destination card.
- Plain header on hub and directory (breadcrumb + H1 + mission line) — neither mockup uses a hero panel there; `EntityHero` stays reserved for the topic pages the mockups don't cover.
- Topic tiles carry a one-line description under the name, then the count (`Immigration — Visas, permits and pathways to move — 76 guides`); the first tile in both mockups is `Destinations` itself, linking to the directory.
- Featured guide hero with real photography; popular-guides rows with category · read-time · updated metadata; new-user assessment CTA.
- Destination detail: full-width hero photo, eyebrow over title, Save/Share actions, quick-facts/at-a-glance rail (exists), related guides, "was this helpful" (exists), readiness-assessment card **in the right rail** (green card in both mockups), compare-with-other-countries rail link.

**Reject / adapt:**
- Left "On this page" sidebar column (mockup 1) — collides with the shell's left nav; the existing right-rail TOC + inline `TocBlock`/`TocFloat` already cover it. (Decision 3.)
- Auto-playing carousels — the featured carousel is manual scroll-snap with arrows + dots, `prefers-reduced-motion` respected.
- Desktop-only thinking — the mockups never show mobile. **The single biggest real UX defect this plan fixes:** the app shell drops the right sidebar entirely below 1280px (`apps/main/src/lib/components/shell/AppShell.svelte` `@media (max-width: 1279px)`), so tablet/mobile wiki readers currently get **no quick facts, no related articles, no guides, no popular cities**. Every rail card that carries core wayfinding gets an inline `<xl` rendering in the content column.
- Byline "By {single author} ✓" on the destination hero — wiki pages are community-edited; a single-author byline is misleading. Keep the `Updated` date only.
- The mockups' duplicate region control (both an `All Regions` select AND region chips) — chips win; they're the existing pattern and better touch targets.
- The bookmark icon on popular-guide rows is a stretch item (final pass), not core.

## Design direction

### `/wiki` landing — hub wireframe (no destination grid)

```
┌──────────────────────────────────────────────────────────┐
│ crumbs Home/Wiki                                         │
│ The Japa.to Wiki (visible h1) + mission line             │
│ 🔍 Search the wiki…  (autocomplete type=wiki_page)       │
├──────────────────────────────────────────────────────────┤
│ FEATURED GUIDE — image right, eyebrow, title, excerpt,   │
│ [Read guide →]                          (or hidden if ∅) │
├──────────────────────────────────────────────────────────┤
│ Browse all topics              View all topics ›         │
│ [tile][tile][tile]  icon+name+desc line+"N guides"       │
│ [tile][tile][tile]  first tile: Destinations → directory │
├──────────────────────────────────────────────────────────┤
│ Popular guides                 View all guides ›         │
│ [thumb] Title — category · 12 min · Updated 3d ago  ×5   │
├──────────────────────────────┬───────────────────────────┤
│ Can't find what you need?    │ New to Japa.to?           │
│ [Request a guide]            │ [Start assessment →]      │
└──────────────────────────────┴───────────────────────────┘
```

### `/wiki/destinations` — directory wireframe (new route)

```
┌──────────────────────────────────────────────────────────┐
│ crumbs Home/Wiki/Destinations                            │
│ Destinations (h1) + subtitle                             │
│ 🔍 Search destinations… (existing space autocomplete)    │
├──────────────────────────────────────────────────────────┤
│ FEATURED DESTINATION — carousel: photo left, name+desc   │
│ + chips right, ‹ › arrows + dots       (or hidden if ∅)  │
├──────────────────────────────────────────────────────────┤
│ Filter by region  [All][North America][Europe]… (chips)  │
│ All destinations (96)                      [sort ▾]      │
│ [photo][photo][photo]  grid 2-col mobile / 3-col desktop │
│ [PaginationControls — ?page= URL-driven, crawlable]      │
├──────────────────────────────────────────────────────────┤
│ Can't find a destination?  [Request a destination]       │
└──────────────────────────────────────────────────────────┘
```

### `/wiki/[space]` destination index — wireframe

```
┌──────────────────────────────────────────────────────────┐
│ breadcrumb row (Wiki › Destinations › … › Name)          │
│                                              [New][Save] │
├──────────────────────────────────────────────────────────┤
│ HERO PHOTO full-width (h-44 sm:h-64, gradient overlay)   │
│   flag/logo badge overlapping bottom edge + Name + kind  │
│   meta: N guides · Updated date                          │
│   (fallback chain: photo → explore map → plain header)   │
├──────────────────────────────────────────────────────────┤
│ WikiTabs sticky — Overview | Why | Visa | Cost | … More▾ │
├──────────────────────────────────────────────────────────┤
│ intro prose (overview excerpt)                           │
│ [xl:hidden QUICK FACTS card — inline on mobile/tablet]   │
│ Step-by-step guides — 3 photo cards + View all           │
│ Category sections — icon-tinted rows w/ counts+sub-chips │
│ Related entities (visa routes, universities…)            │
│ readiness assessment inline card                         │
│ [xl:hidden rail rescue: guides · related · popular]      │
└──────────────────────────────────────────────────────────┘
```

### `/wiki/[space]/[page]` article — changes only

- Action row gains Share (missing today); category chip becomes an eyebrow over the title.
- `<xl` inline insertions after the prose: quick facts (when space-scoped), related articles at the bottom.
- Prev/Next restyled as two cards (label + title) instead of bare links.

### `/wiki/topics` + `/wiki/topics/[category]` — new routes

```
/wiki/topics:        EntityHero + full tile grid (all categories, counts+descs)
/wiki/topics/{cat}:  EntityHero(topic icon/name, N pages · M destinations)
                     filter row: search · level select · sort(recent|popular|az)
                     rows: [flag/icon chip] Page title — Space name · excerpt
                           8 min read · updated … · helpful count
                     pagination
                     "Step-by-step guides about {topic}" — 4 cards + view all
```

## Global Constraints

- **Bun only, at repo root.** `bun install` in repo root only; never inside `apps/*`. Root `bun.lock` is the only lockfile.
- **Rule 16:** every piece of data comes from the API. No hardcoded topics, counts, or guide rows in frontend code. i18n fallback strings in `t()` calls are fine; data arrays are not.
- **All copy via `t()`** with `wiki.*` keys added to `apps/main/src/lib/i18n/en.json` (and `fr.json` where a translation exists — English fallback is acceptable for new keys, matching repo practice).
- **Tokens only:** `--color-*` CSS vars, `--radius*`. No hardcoded hex in components. RTL icons keep `rtl:-scale-x-100`.
- **JEOS update first (Rule 1):** the backend additions change §80's surface — append a short amendment to `.jeos/sections/80-destination-wiki.md` in the same commit as the first backend task that needs it.
- **Catalog-first (Rules 3+4):** new Valkey keys go in `.jeos/conventions/valkey-keys-catalog.md` BEFORE use; new system settings go in `.jeos/conventions/system-settings-catalog.md` + `internal/control/settings_catalog.go` + the §80 settings table + an `INSERT … ON CONFLICT DO NOTHING` seed migration (the 000760/001287 convention), all in the same commit as the code that reads them.
- **After sqlc changes:** run `sqlc generate` (config `sqlc.yaml`, queries in `internal/db/queries/`). Never hand-edit `internal/db/gen/` (Rule 2).
- **Commit to `main`** after every task, matching repo message style (`feat:`, `fix:` …). No AI attribution anywhere (Rule 17).
- **Feature-flag aware:** everything new degrades gracefully when `wiki.enabled` is off or endpoints are empty — sections hide themselves rather than render empty shells.
- **SEO preserved:** existing JSON-LD, canonicals, `noindex` crawl gates, and `rel="nofollow"` conventions on stub/thin pages are untouched. New public surfaces (`/wiki/destinations`, `/wiki/topics*`) ship with canonicals + sitelinks in the same pass that creates them.
- **Performance:** photos resolve through imgproxy (sized webp crops), `loading="lazy"` + `decoding="async"` below the fold, fixed aspect ratios to prevent CLS, `content-visibility:auto` on grid cards. **Media resolution is batched** — one `ListMediaByIDs` per response, never per-row `GetMedia` (the `directoryChildImages` precedent).
- **Test harnesses (verified):** Go unit tests use pure-function fabrication or `&Service{}` nil-store validation tests (`service_types_test.go` pattern); Go integration tests use `opsTestStore(t)` which skips unless `JC_TEST_DATABASE_URL` is set, with `seedOpsFixture` + `t.Cleanup` DELETEs (`store_ops_test.go` pattern). Frontend uses vitest + jsdom + `@testing-library/svelte` with `vi.mock('$app/state')` (see `ServiceCard.test.ts`). Every test seeds unique slug/category tokens (e.g. `wop-<uuid>`) — the integration DB is shared.

---

### Task 0: Pre-flight verification (no code changes)

**Files:** none — read-only checks, results recorded in the commit message of Task 1.

- [ ] **Step 1: Photo coverage check.** The photo-first design is only as good as the data. Run against the dev/staging DB (or ask the owner for the production numbers):

```sql
SELECT sp.level,
       COUNT(*) AS total,
       COUNT(*) FILTER (WHERE sp.header_image_id IS NOT NULL) AS with_header,
       COUNT(*) FILTER (WHERE sp.logo_media_id IS NOT NULL)   AS with_logo
FROM spaces sp
JOIN wiki_type_configs wtc ON wtc.space_type_id = sp.space_type_id AND wtc.enabled = true
WHERE sp.status = 'active' AND sp.deleted_at IS NULL
GROUP BY sp.level ORDER BY sp.level;
```

If `with_header` coverage on countries is under ~40%, flag it to the owner before Task 1 — the fallback chain (logo → flag art) still ships, but the mockup look depends on real photos. Do not block the plan on this; the design is explicitly fallback-first.

- [ ] **Step 2: Slug-shadow check.** `/wiki/destinations`, `/wiki/topics` become literal frontend routes shadowing any space with those slugs (the `/wiki/e` precedent). Verify:

```sql
SELECT slug FROM spaces WHERE slug IN ('destinations', 'topics', 'e') AND deleted_at IS NULL;
```

Any hit besides the already-accepted `e` gets flagged to the owner (rename the space or accept the shadow — same tradeoff class as `/wiki/e`).

- [ ] **Step 3: Baselines.** `go build ./...` and `go test ./internal/wiki/ -short 2>&1 | tail -3` pass on a clean tree; `cd apps/main && bunx svelte-check --tsconfig ./tsconfig.json 2>&1 | tail -3` — record the pre-existing error/warning counts; every later task compares against this baseline.

- [ ] **Step 4: Confirm the shell rail behavior.** Read `shellHideSidebar`'s producer in the `(app)` layout load and note whether mobile UAs mount the right rail at all. This decides whether the Task 10 inline cards are net-zero-cost (shared cache dedupes) or strictly additive — either way the design is the same, but the verification step in Task 15 needs to know what to measure.

---

### Task 1: Backend — batched `header_url` + `logo_url` on paginated `/wiki/destinations` rows

**Files:**
- Modify: `internal/db/queries/wiki.sql` (`ListWikiDestinations` ~line 189: add `sp.header_image_id` to SELECT and GROUP BY)
- Modify: `internal/wiki/store.go` (`WikiDestination` struct ~line 137, `ListWikiDestinations` mapping ~line 494)
- Modify: `internal/wiki/service.go` (`GetWikiDestinations` DTO mapping ~line 684 — replace per-row `resolveLogoURL` with the batch resolver)
- Modify: `internal/wiki/handlers_types.go` or wherever `WikiDestinationDTO` is declared
- Modify: `.jeos/sections/80-destination-wiki.md` (Reader UX amendment — append)
- Test: `internal/wiki/service_ops_test.go` (append unit test) and `internal/wiki/store_ops_test.go` (append integration test)

**Interfaces:**
- Consumes: `spaces.header_image_id`; the existing `directoryChildImages` batch precedent (`service_hierarchy.go:414-475`): one `store.ListMediaByIDs` per response, `media.ImageProxyOpts{Width: 640, Height: 360, Format: "webp"}`.
- Produces: `WikiDestinationDTO.HeaderURL string` serialized as `header_url` (640×360 webp crop, empty when unset/unresolvable). `LogoURL` keeps its exact current crop semantics but is resolved from the same batch. Frontend Tasks 6+ consume `dest.header_url`/`dest.logo_url`.

**Why batch:** the v1 draft resolved media per-row (`GetMedia` inside the loop) — a 24-row page would issue 24–48 media lookups on every grid render. `directoryChildImages` already established the correct pattern in this codebase: collect ids → one `ListMediaByIDs` → in-memory join → `GetMediaURL` signing. This task fixes the existing per-row `resolveLogoURL` at the same time.

- [ ] **Step 1: JEOS amendment**

Append to `.jeos/sections/80-destination-wiki.md` under the Reader UX amendment:

```markdown
**Destination card photos.** Paginated `GET /wiki/destinations` rows gain
`header_url` — the space's `header_image_id` resolved to a 640×360 webp
imgproxy crop (empty string when unset or the resolver is unwired). Logo and
header media for a page of rows resolve in ONE `ListMediaByIDs` batch query
(the `directoryChildImages` pattern) — never per-row. Powers the photo-first
destination cards and featured carousel on the rebuilt `/wiki` surfaces.
```

- [ ] **Step 2: Write the failing tests**

Unit test in `internal/wiki/service_ops_test.go` — pure in-memory join logic. Extract the batch-join into a testable pure helper `destinationArtURLs(rows, mediaByID)` during implementation; the test fabricates inputs:

```go
func TestDestinationArtURLs_HeaderPreferredLogoFallback(t *testing.T) {
	headerID := mustUUID(t, genUUIDText(t))
	logoID := mustUUID(t, genUUIDText(t))

	header := &gen.Medium{ID: headerID}
	logo := &gen.Medium{ID: logoID}
	byID := map[pgtype.UUID]*gen.Medium{headerID: header, logoID: logo}

	// Row with both ids → art is the header media row.
	// Row with only a logo → art nil for header, logo resolves.
	// Row whose media is missing from the batch → both empty.
	// Assert the helper returns the exact *gen.Medium pointers the
	// URL signer will receive (selection logic), in one pass.
}
```

Integration test in `internal/wiki/store_ops_test.go` (skips without `JC_TEST_DATABASE_URL`):

```go
func TestListWikiDestinations_CarriesHeaderImageID(t *testing.T) {
	store, database := opsTestStore(t)
	ctx := t.Context()
	fx := seedOpsFixture(t, ctx, database)

	// Point the fixture space's header_image_id at a random uuid (the media
	// row need not exist — selection is by id), then list destinations and
	// assert the row's HeaderMediaID round-trips.
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/wiki/ -run 'TestDestinationArtURLs|TestListWikiDestinations_CarriesHeader' -v`
Expected: FAIL — helper/field undefined.

- [ ] **Step 4: Implement**

In `internal/db/queries/wiki.sql` `ListWikiDestinations`: add `sp.header_image_id` to the SELECT list (after `sp.logo_media_id`) and to the GROUP BY. Run `sqlc generate`.

In `internal/wiki/store.go`: add `HeaderMediaID pgtype.UUID` to `WikiDestination` and map it in `ListWikiDestinations`.

In `internal/wiki/service.go`, in the paginate branch of `GetWikiDestinations`, replace the per-row `resolveLogoURL` loop with the batch pattern (mirroring `directoryChildImages`):

```go
// Collect every distinct media id across the page (logos + headers),
// fetch once, then resolve per-row URLs from the in-memory join.
seen := make(map[pgtype.UUID]struct{}, len(dests)*2)
ids := make([]pgtype.UUID, 0, len(dests)*2)
for _, d := range dests {
	for _, mid := range []pgtype.UUID{d.LogoMediaID, d.HeaderMediaID} {
		if mid.Valid {
			if _, dup := seen[mid]; !dup {
				seen[mid] = struct{}{}
				ids = append(ids, mid)
			}
		}
	}
}
mediaByID := map[pgtype.UUID]*gen.Medium{}
if s.media != nil && len(ids) > 0 {
	if rows, err := s.store.ListMediaByIDs(ctx, ids); err == nil {
		for i := range rows {
			mediaByID[rows[i].ID] = &rows[i]
		}
	} else {
		slog.Warn("wiki: destinations media batch failed", "error", err)
	}
}
```

Then per row: `dto.LogoURL` signs `mediaByID[d.LogoMediaID]` with the EXACT opts the current `resolveLogoURL` passes (read them, don't guess); `dto.HeaderURL` signs `mediaByID[d.HeaderMediaID]` with `media.ImageProxyOpts{Width: 640, Height: 360, Format: "webp"}`; missing rows or nil media yield empty strings. Delete `resolveLogoURL` if it has no other callers (grep first — keep it if shared).

Add `HeaderURL string \`json:"header_url,omitempty"\`` to `WikiDestinationDTO`.

- [ ] **Step 5: Run tests + build**

Run: `go test ./internal/wiki/ -v -run 'TestDestinationArtURLs|TestGetWikiDestinations|TestListWikiDestinations' && go build ./...`
Expected: PASS. Confirm no other `resolveLogoURL` callers broke.

- [ ] **Step 6: Commit**

```bash
git add internal/db/queries/wiki.sql internal/db/gen internal/wiki .jeos/sections/80-destination-wiki.md
git commit -m "feat(wiki): expose header_url on destinations rows, batch-resolve card media"
```

---

### Task 2: Backend — `GET /wiki/featured-destinations` with admin curation

**Files:**
- Modify: `internal/db/queries/wiki.sql` (new `ListWikiFeaturedDestinationCandidates` query)
- Modify: `internal/wiki/store.go`, `internal/wiki/service.go`, `internal/wiki/handlers.go`, `internal/server/server.go`
- Modify: `.jeos/conventions/system-settings-catalog.md` + `internal/control/settings_catalog.go` + `.jeos/sections/80-destination-wiki.md` (settings table) + new seed migration
- Test: `internal/wiki/service_ops_test.go` (unit — curation ordering/fallback logic), `internal/wiki/store_ops_test.go` (integration — query)

**Interfaces:**
- Consumes: Task 1's batch media resolution; the `wiki.featured_destination_slugs` setting (json array of space slugs in curated order, admin-editable in Control → Settings).
- Produces:

```
GET /api/v1/wiki/featured-destinations?limit=6 →
{ "data": [ { same DTO shape as /wiki/destinations rows: slug, name, geo_code,
  region, level, page_count, description, logo_url, header_url } ] }
```

Ordering: curated slugs first in setting order, then top-by-`page_count` fill (name tiebreak) up to `limit` (default 6, cap 12). `?has_content=true` applies the same guest filter as the directory. **Unpaginated by design** — it's a carousel payload, never a directory.

**Why a dedicated endpoint (not a `?slugs=` filter on `/wiki/destinations`):** the directory query is a 12-positional-argument hot path shared by sidebars/rollups; the featured set is curated presentation data with a different ordering contract (setting order + fill). A separate narrow endpoint keeps both honest and is cacheable independently.

- [ ] **Step 1: Register the setting (catalog-first, Rule 3/4)**

Same commit, four places:
1. `.jeos/conventions/system-settings-catalog.md` — add a row: `wiki.featured_destination_slugs` | `[]` | json | Curated space slugs for the wiki directory featured carousel, in display order; empty = top-by-guides fallback (§80).
2. `internal/control/settings_catalog.go` — `"wiki.featured_destination_slugs": {Type: "json", DefaultValue: "[]", Description: "Curated space slugs for the wiki featured-destination carousel, in display order (§80).", Panel: "control"},` (mirror the exact field names of neighboring json entries — read one first).
3. `.jeos/sections/80-destination-wiki.md` — settings table row + endpoint amendment.
4. New migration pair `00XXXX_wiki_featured_destinations_seed.up/down.sql` mirroring `000760` exactly: `INSERT INTO system_settings (key, value) VALUES ('wiki.featured_destination_slugs', to_jsonb('[]'::json)) ON CONFLICT (key) DO NOTHING;` — check the actual jsonb literal convention in `000760_wiki_destinations_page_limit_seed.up.sql` and copy it.

- [ ] **Step 2: Write the failing tests**

Unit — the ordering/merge logic as a pure function (extract `mergeFeaturedOrder(curated []string, rows []WikiDestination, limit int) []WikiDestination`):

```go
func TestMergeFeaturedOrder_CuratedFirstThenFill(t *testing.T) {
	// rows: canada(64 pages), germany(44), japan(30), france(27)
	// curated: ["japan", "canada"]
	// limit 3 → japan, canada, germany (curated order wins, then page_count fill)
	// curated slugs missing from rows are skipped silently (renamed/deleted spaces)
	// empty curated → pure page_count order
}
```

Integration — seed two spaces with wiki pages, assert the query returns them in `page_count` order with correct counts:

```go
func TestListFeaturedDestinationCandidates_PageCountOrder(t *testing.T) {
	store, database := opsTestStore(t)
	// seed fixture space + approved-prose wiki pages; a second space with fewer
	// pages; assert ordering and that stub-only spaces (no approved prose) are
	// excluded when has_content filtering applies.
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/wiki/ -run 'TestMergeFeaturedOrder|TestListFeaturedDestinationCandidates' -v`
Expected: FAIL.

- [ ] **Step 4: Implement**

Query in `internal/db/queries/wiki.sql` — a trimmed copy of the `ListWikiDestinations` lattice (same joins, same active/enabled/education-guard predicates, same prose-existence rule for `has_content`) minus the within-CTE/parent/search filters, ordered by the same `page_count` expression DESC, `LIMIT NULLIF(@lim::int, 0)`:

```sql
-- name: ListWikiFeaturedDestinationCandidates :many
-- §80 Topics/Hub amendment: candidate pool for the featured-destination
-- carousel — every enabled destination with its page_count, ordered most
-- guides first. Curation ordering is applied in Go (setting-driven), not SQL.
```

(Copy the exact WHERE/HAVING lattice from `ListWikiDestinations` — do not paraphrase; divergence between directory and featured filtering is a bug class.)

Service: read curated slugs via `s.settings.GetJSON`/the exact getter convention used for json settings in this codebase (check how `wiki.guide_category_map` is read — mirror it), cap at 24 input slugs; fetch the candidate pool sized `limit + len(curated)`; merge via `mergeFeaturedOrder`; batch-resolve media exactly like Task 1. Guests (`has_content` param) filter identically to the directory.

Handler + route — register adjacent to `/wiki/destinations` in `internal/server/server.go` (~line 9200s, literal segment, no conflict — `/wiki/featured-destinations` is one segment):

```go
r.Get("/wiki/featured-destinations", wikiHandlers.HandleListFeaturedDestinations)
```

- [ ] **Step 5: Run tests + build**

Run: `go test ./internal/wiki/ -run 'Featured' -v && go build ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git commit -m "feat(wiki): featured-destinations endpoint with curated ordering"
```

---

### Task 3: Backend — `GET /wiki/topics` aggregation endpoint (cached)

**Files:**
- Modify: `internal/db/queries/wiki.sql` (new `ListWikiTopicCounts` + `ListWikiTopicPresentation` queries)
- Modify: `internal/wiki/store.go` / `store_types.go` (store methods + row types)
- Modify: `internal/wiki/service.go` / `service_types.go` (`ListTopics` + `WikiTopic` type)
- Modify: `internal/wiki/handlers.go` (`HandleListTopics`) + `internal/server/server.go` (route next to `/wiki/categories` ~line 9206)
- Modify: `internal/content/wiki_guides.go` (export the boost-map resolver)
- Modify: `.jeos/conventions/valkey-keys-catalog.md` + `.jeos/conventions/system-settings-catalog.md` + `internal/control/settings_catalog.go` + `.jeos/sections/80-destination-wiki.md` + new seed migration
- Test: `internal/wiki/topics_test.go` (new — unit) + `internal/wiki/store_ops_test.go` (integration)

**Interfaces:**
- Consumes: `wiki_pages.category` tokens across all enabled wiki types; `wiki_type_categories` label/icon; the wiki→guide category alias map (`internal/content/wiki_guides.go` defaults + `wiki.guide_category_map` setting); the `jc:wiki:entity_index` caching precedent (`entity_directory.go:108-133` — TTL setting + singleflight).
- Produces:

```
GET /api/v1/wiki/topics →
{ "data": [
  { "category": "cost_of_living", "label": "Cost of Living", "icon": "wallet",
    "page_count": 137, "space_count": 42, "guide_categories": ["banking","culture_lifestyle"] }
] }
```

Sorted `page_count` DESC, label ASC tiebreak; only `page_count > 0` rows. `label`/`icon` come from the earliest-positioned enabled wiki type declaring the category (ties: lowest category position). `guide_categories` is the resolved boost list so the frontend topic page can query `/content?type=guide&guide_category=` without duplicating the server-side map.

**Schema semantics decided in review (implement exactly):**
1. **Space-bound pages only.** `wiki_pages.space_id` is nullable (migration 000899: exactly one of `space_id`/`entity_id` is set). Entity-bound pages (visa routes, embassies) are OUT of scope for topics v1 — topics are cross-*destination* by the owner's decision, and entity pages stay reachable via `/wiki/e`. The join `spaces sp ON sp.id = wp.space_id` naturally excludes them; document this in the JEOS amendment as a deliberate v1 boundary.
2. **`{name}` template tokens must be stripped.** Migration 000910 prefixes some category labels with `{name} ` (host-scoped rendering, e.g. `{name} Visa Routes`). A cross-destination topic has no host name — the service strips the literal `{name} ` prefix during presentation mapping.
3. **"Real prose" rule mirrors the directory exactly** — a page counts only when it has an approved non-`fields` revision (same EXISTS lattice as `ListWikiDestinations`).

- [ ] **Step 1: Register the cache key + TTL setting (catalog-first)**

Same commit, five places:
1. `.jeos/conventions/valkey-keys-catalog.md` — add: `jc:wiki:topics` | `wiki.topics_cache_ttl_seconds` (default 300s) | Cached /wiki/topics category-counts payload — collapses the cross-type COUNT fan-out to one GET (§80).
2. `.jeos/conventions/system-settings-catalog.md` — add: `wiki.topics_cache_ttl_seconds` | `300` | int | Valkey TTL for the cached /wiki/topics payload (key `jc:wiki:topics`, §80). `0` disables the cache; negative falls back to default.
3. `internal/control/settings_catalog.go` — mirror the `wiki.entity_index_cache_ttl_seconds` entry (line ~628) with the new key/description.
4. `.jeos/sections/80-destination-wiki.md` — settings table row + endpoint amendment (including the space-bound-only and `{name}`-strip decisions).
5. New seed migration pair mirroring `001287_wiki_settings_seeds.up/down.sql` for the single key `wiki.topics_cache_ttl_seconds` = 300.

- [ ] **Step 2: Write the failing tests**

Unit in `internal/wiki/topics_test.go` — pure presentation mapping (extract `topicLabelForDisplay(label string) string` and `mergeTopicRows(counts, presentation)` as pure functions):

```go
func TestTopicLabelForDisplay_StripsNameToken(t *testing.T) {
	if got := topicLabelForDisplay("{name} Visa Routes"); got != "Visa Routes" {
		t.Fatalf("want token stripped, got %q", got)
	}
	if got := topicLabelForDisplay("Cost of Living"); got != "Cost of Living" {
		t.Fatalf("plain label must pass through, got %q", got)
	}
}

func TestMergeTopicRows_DropsZeroCountAndSorts(t *testing.T) {
	// counts: cost_of_living=5, overview=9, empty_category absent
	// presentation: labels for both
	// expect: overview first (higher count), label tiebreak rule,
	// zero-count rows dropped.
}
```

Integration in `internal/wiki/store_ops_test.go`:

```go
func TestListWikiTopicCounts_AggregatesAcrossTypes(t *testing.T) {
	store, database := opsTestStore(t)
	// seed two enabled-type spaces sharing one unique category token
	// (e.g. "topictest_<uuid>") with approved prose revisions, plus one
	// stub-only page in the same category — expect count 2/spaces 2,
	// proving the prose filter excludes the stub. Use the unique token so
	// the shared-DB test is isolation-proof.
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/wiki/ -run 'Topic' -v`
Expected: FAIL — undefined.

- [ ] **Step 4: Implement**

Queries in `internal/db/queries/wiki.sql`:

```sql
-- name: ListWikiTopicCounts :many
-- §80 Topics amendment: cross-type aggregation of wiki pages per category
-- token. Space-bound pages only (entity-bound pages are a /wiki/e surface).
-- "Pages with real prose" mirrors the destination page_count rule — a
-- seeded stub has no approved non-fields revision.
SELECT wp.category,
       COUNT(DISTINCT wp.id) AS page_count,
       COUNT(DISTINCT wp.space_id) AS space_count
FROM wiki_pages wp
JOIN spaces sp ON sp.id = wp.space_id AND sp.deleted_at IS NULL AND sp.status = 'active'
JOIN wiki_type_configs wtc ON wtc.space_type_id = sp.space_type_id AND wtc.enabled = true
WHERE wp.is_active = true
  AND wp.deleted_at IS NULL
  AND wp.category <> ''
  AND EXISTS (
      SELECT 1 FROM wiki_revisions wr
      WHERE wr.wiki_page_id = wp.id
        AND wr.status = 'approved'
        AND wr.kind <> 'fields'
        AND wr.deleted_at IS NULL
  )
GROUP BY wp.category;

-- name: ListWikiTopicPresentation :many
-- Label/icon per category token: the declaring row of the earliest-positioned
-- enabled wiki type (ties broken by category position, then label).
SELECT DISTINCT ON (wtc2.category)
       wtc2.category, wtc2.label, wtc2.icon
FROM wiki_type_categories wtc2
JOIN wiki_type_configs wtc ON wtc.space_type_id = wtc2.space_type_id AND wtc.enabled = true
ORDER BY wtc2.category, wtc.position ASC, wtc2.position ASC, wtc2.label ASC;
```

(`wiki_type_categories` columns confirmed from migration 000739 + 000753: `space_type_id, slug, category, label, field_group_id, position, is_system, icon`. `wiki_pages.deleted_at` confirmed — 000744.)

Service `ListTopics(ctx)`:
- Cache read-through exactly mirroring `entity_directory.go:108-133`: read `wiki.topics_cache_ttl_seconds` via `s.settings.GetIntOr` (300 default; 0 = no read/no write), singleflight the fan-out (copy the `entityIndexFlight` pattern — a package-level `singleflight.Group` or the struct-field pattern already there), marshal the DTO slice to Valkey key `jc:wiki:topics` (no per-user variance — the payload is public aggregate data; document that in the key catalog entry).
- On miss: run both queries, join in Go via `mergeTopicRows`, strip `{name} ` via `topicLabelForDisplay`, resolve `guide_categories` per row.
- Fallback when a category has no presentation row (deleted type): `label` = humanized token (`strings.ReplaceAll(category, "_", " ")` + title case — implement tiny helper, test it), `icon` empty.

Guide-category wiring — wiki already imports `contentpkg` (confirmed in `service.go` imports), so no dependency-direction problem exists. Still keep the seam narrow:

```go
// In internal/content/wiki_guides.go:
// ResolveGuideBoostCategories exposes resolveGuideBoostCategories for the
// wiki topics wiring (§80 Topics amendment).
func (s *Service) ResolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string {
	return s.resolveGuideBoostCategories(ctx, wikiCategory)
}
```

At the wiki service/handlers construction site in `internal/server/server.go` (find the existing `wikiHandlers :=`/service construction — there is already an adapter precedent at server.go:11183 `guideCategoryListerAdapter`; mirror it), pass a small interface satisfaction:

```go
type guideCategoryResolver interface {
	ResolveGuideBoostCategories(ctx context.Context, wikiCategory string) []string
}
```

Nil-safe: when the resolver is nil (tests, unwired), `guide_categories` is an empty array — never an error.

Route registration next to `/wiki/categories` (~line 9206), same auth posture as the surrounding public wiki reads:

```go
r.Get("/wiki/topics", wikiHandlers.HandleListTopics)
```

- [ ] **Step 5: Run tests + build**

Run: `go test ./internal/wiki/ ./internal/content/ -run 'Topic' -v && go build ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git commit -m "feat(wiki): cached cross-destination topics aggregation endpoint"
```

---

### Task 4: Backend — `GET /wiki/topics/{category}/pages` listing endpoint + index migration

**Files:**
- Create: `migrations/00XXXX_wiki_pages_category_index.up.sql` + `.down.sql`
- Modify: `internal/db/queries/wiki.sql` (`ListWikiTopicPages`, `CountWikiTopicPages`, `GetLatestApprovedRevisionContents`)
- Modify: `internal/wiki/store.go`, `internal/wiki/service.go`, `internal/wiki/handlers.go`, `internal/server/server.go`
- Modify: `.jeos/sections/80-destination-wiki.md` (append)
- Test: `internal/wiki/topics_test.go` (unit) + `internal/wiki/store_ops_test.go` (integration)

**Interfaces:**
- Consumes: Task 3's category vocabulary; `rag.ExtractPlainText` (`internal/rag/text.go` — already imported by `internal/wiki`, zero new dependency).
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

`sort`: `recent` = updated_at DESC (default), `popular` = helpful up-votes DESC then updated, `az` = title ASC. Unknown sorts → 400 `invalid_input` mirroring the destinations validation. `level` matches `spaces.level` or the space_type slug (same convention as destinations). Unknown-but-valid categories return an empty page, not 404 (a valid empty state).

- [ ] **Step 1: Migration — partial index for the cross-space category scan**

Without this, every topic listing seq-scans `wiki_pages`. Follow the `CREATE INDEX CONCURRENTLY` precedent in migration 001290 exactly, including its invalid-leftover guard (read it first — concurrent index creation can't run in a transaction and failed attempts leave INVALID indexes):

```sql
-- 00XXXX_wiki_pages_category_index.up.sql
-- §80 Topics amendment: topic page listings filter wiki_pages by
-- (category, is_active, deleted_at IS NULL) across all spaces.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_wiki_pages_category_active
    ON wiki_pages (category)
    WHERE is_active = true AND deleted_at IS NULL;
```

(Copy 001290's exact transaction/guard scaffolding — `CREATE INDEX CONCURRENTLY` cannot run inside a migration transaction; check how this repo's migration runner handles that file before writing yours. The `.down.sql` drops the index concurrently with the same guard.)

- [ ] **Step 2: Write the failing tests**

Unit in `internal/wiki/topics_test.go` — excerpt/read-time derivation as pure functions:

```go
func TestTopicExcerpt_TrimsAtWordBoundary(t *testing.T) {
	long := strings.Repeat("word ", 60) // 300 chars
	got := topicExcerpt(long, 160)
	if len(got) > 160 {
		t.Fatalf("excerpt exceeds cap: %d", len(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("excerpt must end with ellipsis, got %q", got[len(got)-10:])
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "…"), "wor") {
		t.Fatalf("excerpt cut mid-word: %q", got)
	}
}

func TestReadMinutes(t *testing.T) {
	if got := readMinutes(""); got != 0 {
		t.Fatalf("empty prose → 0 minutes (row hides it), got %d", got)
	}
	if got := readMinutes(strings.Repeat("word ", 200)); got != 1 {
		t.Fatalf("200 words → 1 minute floor, got %d", got)
	}
	if got := readMinutes(strings.Repeat("word ", 450)); got != 3 {
		t.Fatalf("450 words → ceil(450/200)=3, got %d", got)
	}
}
```

Integration in `internal/wiki/store_ops_test.go`:

```go
func TestListWikiTopicPages_FiltersAndSorts(t *testing.T) {
	store, database := opsTestStore(t)
	// unique category token; two spaces at different levels; approved prose
	// on both pages; cast one 'up' feedback vote on the older page.
	// expect: default recent order; sort=popular puts the voted page first;
	// level filter narrows to one row; count query agrees with list length.
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `go test ./internal/wiki/ -run 'TestTopicExcerpt|TestReadMinutes|TestListWikiTopicPages' -v`
Expected: FAIL.

- [ ] **Step 4: Implement**

Queries in `internal/db/queries/wiki.sql`:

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
  AND wp.deleted_at IS NULL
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
-- Same WHERE lattice, COUNT(*) wrapping a DISTINCT-id subselect in the same
-- shape CountWikiDestinations uses.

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

Before finalizing the revision-ordering clause: read how the existing page-load query picks the current approved revision (grep `is_current` / `current_revision` in `internal/db/queries/wiki.sql`) and mirror THAT ordering exactly — if revisions carry a monotonically increasing `version` or an `is_current` flag, use it instead of `created_at`.

Service: validate `category` (`^[a-z0-9_]+$`, 400 `invalid_category`); validate `sort` against the enum (400 `invalid_input`); default limit — reuse `wiki.destinations_page_limit` (24) exactly like the destinations handler, cap 100. Fetch the page rows, batch-fetch contents for the page ids in ONE `GetLatestApprovedRevisionContents` call, derive `excerpt` (first 160 chars at a word boundary + `…`) and `read_minutes` (`max(1, ceil(words/200))`; 0 for empty) with `rag.ExtractPlainText` — import already present in the package.

Route in `internal/server/server.go` adjacent to `/wiki/topics` — chi prefers literal segments over wildcards regardless of registration order, but keep them adjacent for readability, and add the smoke assertion below:

```go
r.Get("/wiki/topics/{category}/pages", wikiHandlers.HandleListTopicPages)
```

**Routing smoke check (manual, part of this step):** `curl -s localhost:8080/api/v1/wiki/topics | head -c 200` returns the topics payload (not a space-slug lookup error), proving chi resolves the literal before `/wiki/{space_slug}`.

JEOS amendment appended in the same commit.

- [ ] **Step 5: Run tests + build**

Run: `go test ./internal/wiki/ -run 'Topic' -v && go build ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git commit -m "feat(wiki): cross-destination topic pages listing endpoint"
```

---

### Task 5: Backend — sitemap + indexability coverage for the new public surfaces

**Files:**
- Modify: `internal/seo/sitemap_extended.go` (`ServeWikiSitemap` ~line 432, or add a topics section following the existing sectioning pattern)
- Modify: `internal/seo/` tests if a sitemap test file exists (grep first)
- Test: extend the existing sitemap test or add `sitemap_topics_test.go`

**Interfaces:**
- Consumes: Task 3's `ListTopics` (reuse the cached service method — the sitemap must not bypass the cache); the existing wiki sitemap conventions (`seo.sitemap.wiki_min_words` 250-word floor, prose-bearing pages only).
- Produces: `/wiki/topics` and every non-empty `/wiki/topics/{category}` URL in the sitemap with `lastmod` = latest `wiki_pages.updated_at` per category where cheap, omitted otherwise.

**Why:** the new topic pages and `/wiki/destinations` are public indexable surfaces; the existing wiki sitemap only covers prose-bearing wiki pages. `/wiki/destinations` is a static route — add it to the static-routes section if one exists in the sitemap (grep how `/wiki` itself is emitted — mirror exactly that).

- [ ] **Step 1: Write the failing test**

```go
func TestWikiSitemap_IncludesTopicsAndDirectory(t *testing.T) {
	// seed/derive two categories with pages; render the sitemap payload;
	// assert it contains <loc>…/wiki/topics</loc>,
	// <loc>…/wiki/topics/{category}</loc> for non-empty topics only, and
	// <loc>…/wiki/destinations</loc>. Assert a zero-page category is absent.
}
```

(Match the harness of whatever sitemap test exists — read it first; if none exists, test the pure URL-collection helper extracted during implementation.)

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/seo/ -run 'TestWikiSitemap' -v`
Expected: FAIL — URLs absent.

- [ ] **Step 3: Implement**

In the wiki sitemap assembly, after the existing page loop: append `/wiki/destinations` (static, changefreq daily), `/wiki/topics`, and one entry per topic row from `ListTopics` (skip `page_count == 0` — they can't occur given the endpoint filters, but belt-and-braces). Respect the same output-cap/sectioning conventions already in the file.

- [ ] **Step 4: Run tests + build**

Run: `go test ./internal/seo/ -v && go build ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git commit -m "feat(seo): cover wiki topics and directory in the wiki sitemap"
```

---

### Task 6: Frontend — shared foundation (`CategoryTile`, `CardRail`, `WikiDestinationCard`, pure helpers)

**Files:**
- Create: `apps/main/src/lib/components/ui/CategoryTile.svelte`
- Create: `apps/main/src/lib/components/ui/CardRail.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiDestinationCard.svelte`
- Create: `apps/main/src/lib/components/wiki/wikiHub.ts` (pure helpers)
- Create: `apps/main/src/lib/components/wiki/wikiHub.test.ts` (vitest)
- Modify: `apps/main/src/lib/components/ui/index.ts` (exports)
- Modify: the compare call sites of `CompareCategoryCard` (grep first — expected: `apps/main/src/routes/(app)/compare/+page.svelte` and possibly the compare workspace)
- Modify: `apps/main/src/lib/components/compare/ComparisonCardRail.svelte` (reimplement as thin wrapper over `CardRail`)
- Delete: `apps/main/src/lib/components/compare/CompareCategoryCard.svelte` (after call sites move)

**Interfaces:**
- Produces:
  - `CategoryTile` — props identical to today's `CompareCategoryCard` (`icon`, `tint`, `name`, `subtitle`, `count`, `href`, `selected`, `class`), generically named, exported from `ui/index.ts`. Note `categoryTint` helpers return a bg/fg pair — the tile consumes the fg for the icon chip exactly as the compare card does today (copy the existing markup, change nothing).
  - `CardRail` — generic one-row slider generalized from `ComparisonCardRail` (100 lines, verified): props `{ heading?, ariaLabel, keyedItems: T[], dots?: boolean }` + `item` snippet. Ports verbatim: RTL-normalized edge detection (`scrollLeft` sign conventions), `ResizeObserver` re-measure, edge-gated ‹ › buttons with `disabled` states, `snap-x snap-mandatory items-stretch` scroller, hidden scrollbars. Adds opt-in dot indicators (scroll-position synced: active dot = round(scrollLeft / clientWidth)) and `scroll-smooth` disabled under `prefers-reduced-motion` (media check in the scrollBy behavior — `behavior: prefersReducedMotion ? 'auto' : 'smooth'`).
  - `WikiDestinationCard` — props `{ slug, name, geoCode?, level?, pageCount, headerUrl?, logoUrl?, href, class? }`. Card art chain (pure function `destinationArt` in `wikiHub.ts`, unit-tested): `headerUrl` → cover photo; else `logoUrl` → centered contain on tinted surface; else `flagUrl(geoCode)` for geo levels → cover; else globe-icon tile. Overlay: bottom gradient with name + geo-code chip + `{count} guides` in white; 20×14 rounded flag badge top-start **only when a photo is shown** (flag accent, owner decision 4). `aspect-[4/3]`, `content-visibility:auto`, hover scale on the image, `loading="lazy" decoding="async"` with explicit width/height attrs.
  - `wikiHub.ts` pure helpers: `destinationArt(input)`, `topicTileModels(topics, totalWikiPages)` (prepends the synthetic `Destinations` tile — navigation, not data: its count is the sum of topic `page_count`s, its href `/wiki/destinations`), `humanizeToken(token)` (shared home for the helper currently duplicated in `ContentArticlePage.svelte:118`, `ContentGridCard`, the guides page, and wiki guides — this task creates the shared copy; later tasks migrate call sites opportunistically, no big-bang refactor), `formatGuideMeta(guide)` (`category label · N min · Updated {date}` — uses `updated_at ?? published_at` when present, locale date formatting NOT `RelativeTime` inside SSR rows to avoid hydration text mismatch).
  - `ComparisonCardRail` keeps its exact public API (`heading`, `items`, `authed`, `badgeOf`) — internally it delegates the scroller to `CardRail`. Zero visual change on `/comparisons` (screenshot-verified in this task).

- [ ] **Step 1: Write the failing vitest file**

`apps/main/src/lib/components/wiki/wikiHub.test.ts` — mirror the harness of an existing api/component test (`apps/main/src/lib/api/client.test.ts` or `ServiceCard.test.ts` — read one first for the exact vitest setup idioms):

```ts
import { describe, it, expect } from 'vitest';
import { destinationArt, topicTileModels, humanizeToken } from './wikiHub.js';

describe('destinationArt', () => {
	it('prefers the header photo over every fallback', () => {
		const art = destinationArt({ headerUrl: 'h', logoUrl: 'l', geoCode: 'CA', level: 'country' });
		expect(art).toEqual({ kind: 'photo', url: 'h' });
	});
	it('falls back to logo for non-geo spaces, flag for geo, globe last', () => {
		expect(destinationArt({ logoUrl: 'l', level: 'university' }).kind).toBe('logo');
		expect(destinationArt({ geoCode: 'CA', level: 'country' }).kind).toBe('flag');
		expect(destinationArt({}).kind).toBe('globe');
	});
});

describe('topicTileModels', () => {
	it('prepends the Destinations tile whose count is the page sum', () => {
		const tiles = topicTileModels([
			{ category: 'overview', label: 'Overview', icon: '', page_count: 3, space_count: 2, guide_categories: [] },
			{ category: 'cost_of_living', label: 'Cost of Living', icon: '', page_count: 4, space_count: 2, guide_categories: [] }
		]);
		expect(tiles[0].href).toBe('/wiki/destinations');
		expect(tiles[0].count).toBe(7);
		expect(tiles).toHaveLength(3);
	});
});

describe('humanizeToken', () => {
	it('title-cases underscore tokens', () => {
		expect(humanizeToken('cost_of_living')).toBe('Cost Of Living');
	});
});
```

(Run the input shapes against the real `WikiTopic` DTO when wiring — adjust field names to the generated API types.)

- [ ] **Step 2: Run to verify failure**

Run: `cd apps/main && bunx vitest run src/lib/components/wiki/wikiHub.test.ts`
Expected: FAIL — module missing.

- [ ] **Step 3: Implement `wikiHub.ts` + tests pass**

- [ ] **Step 4: Extract `CategoryTile`.** Copy `CompareCategoryCard.svelte` (66 lines) verbatim into `ui/CategoryTile.svelte`, rename the doc comment, export from `ui/index.ts`. Grep the compare call sites (`grep -rn "CompareCategoryCard" apps/main/src`) and switch each import to `CategoryTile`; delete the old file. Run the compare page visually — zero change expected.

- [ ] **Step 5: Build `CardRail`** porting the `ComparisonCardRail` internals with the `item` snippet + dots. Reimplement `ComparisonCardRail` as the thin wrapper:

```svelte
<CardRail {heading} keyedItems={items} ariaLabel={heading}>
	{#snippet item(comparison)}
		<ComparisonVsCard summary={comparison} badge={badgeOf(comparison, …)} {authed} class="w-full" />
	{/snippet}
</CardRail>
```

(Keep the exact `w-72 sm:w-[19rem]` slide sizing behavior — either as a CardRail prop `slideClass` or inside the snippet wrapper; screenshot-compare `/comparisons` before/after at 1440 and 390.)

- [ ] **Step 6: Build `WikiDestinationCard`** consuming `destinationArt` — all copy through `t()` (`wiki.guides_count`/`wiki.guides_count_one` keys added to `en.json` in the same commit).

- [ ] **Step 7: Verify**

Run: `cd apps/main && bunx vitest run src/lib/components/wiki && bunx svelte-check --tsconfig ./tsconfig.json 2>&1 | tail -3` — compare against the Task 0 baseline; no new errors. Screenshot `/comparisons` + `/compare` at 1440/390 — no visual diff.

- [ ] **Step 8: Commit**

```bash
git commit -m "refactor(main): share category tile and card rail, add wiki destination card"
```

---

### Task 7: Frontend — hub building blocks (`WikiFeaturedGuide`, `WikiPopularGuides`, `WikiAssessmentCta`, `WikiRequestCard`)

**Files:**
- Create: `apps/main/src/lib/components/wiki/WikiFeaturedGuide.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiPopularGuides.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiAssessmentCta.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiRequestCard.svelte`
- Modify: `apps/main/src/lib/i18n/en.json` (keys)
- Test: extend `wikiHub.test.ts` for `formatGuideMeta`

**Interfaces** — the building blocks Tasks 8/9/13 compose:

- `WikiFeaturedGuide` props `{ guide: GuideListItem }` — mockup card: eyebrow `wiki.featured_guide`, title (line-clamp-2), purpose/excerpt line, read-time chip when the payload carries one, primary CTA `Read guide →` linking `/guide/{slug}`, right-side image (`featured_image_url` — confirmed present on the content types at `apps/main/src/lib/types/content.ts:66`; fall back to no-image layout, not a broken img). Mobile: image stacks on top `aspect-video`. Verify the exact guide href convention (`/guide/{slug}` vs `/guides/{slug}` — grep an existing guide card and copy it exactly).
- `WikiPopularGuides` props `{ guides: GuideListItem[], viewAllHref? }` — rows: 56px thumb (or category-tinted icon chip when no image), title line-clamp-1, meta line from `formatGuideMeta` (Task 6), whole row an anchor. Bookmark affordance is OUT (stretch item).
- `WikiAssessmentCta` props `{ variant?: 'card' | 'rail' }` — "New to Japa.to?" + one-line body + primary button to `/tools/readiness` (route confirmed: `apps/main/src/routes/(app)/tools/readiness`). The `rail` variant is the compact green-accent card the mockups pin to the destination sidebar bottom.
- `WikiRequestCard` props `{ kind: 'guide' | 'destination' }` — extracts the existing request-a-guide markup from the current `/wiki` landing (lines ~400-415: title/body/cta keys `wiki.request_guide_*` — the CTA points at the public feedback form; copy the exact href) and parameterizes copy keys so the directory can say "Can't find a destination…? Request a destination" (`wiki.request_destination_*` new keys) over the SAME underlying feedback mechanism.

All copy through `t('wiki.*', …)` — add keys to `apps/main/src/lib/i18n/en.json` in the same commit: `wiki.featured_guide`, `wiki.read_guide`, `wiki.browse_topics`, `wiki.view_all_topics`, `wiki.popular_guides`, `wiki.view_all_guides`, `wiki.new_to_japa`, `wiki.new_to_japa_body`, `wiki.start_assessment`, `wiki.search_placeholder`, `wiki.request_destination_title`, `wiki.request_destination_body`, `wiki.request_destination_cta`, `wiki.featured_destinations`, `wiki.all_destinations`, `wiki.filter_by_region`, `wiki.request_guide_title/body/cta` (moved, not duplicated — check whether the landing keys are reused elsewhere before moving).

- [ ] **Step 1: Extend `wikiHub.test.ts` with `formatGuideMeta` cases** (updated_at preferred over published_at; missing dates omit the segment rather than print "Invalid Date"; read-time included only when present). Run → FAIL → implement → PASS.
- [ ] **Step 2: Build the four components** — scratch-mount them on a throwaway route or a temporary block in `/wiki` behind the existing markup; screenshot at 1440/390 with agent-browser; delete the scratch wiring.
- [ ] **Step 3: svelte-check baseline-compare + commit**

```bash
git commit -m "feat(main): wiki hub building-block components"
```

---

### Task 8: Rebuild `/wiki` as the pure knowledge hub

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/+page.server.ts` — replace directory loading with hub loading
- Modify: `apps/main/src/routes/(app)/wiki/+page.svelte` — rebuild layout
- Modify: `apps/main/src/lib/i18n/en.json`
- Uses: Tasks 1–7 outputs.

**Server load** (all parallel, each `.catch()`-degrading to empty so one failed upstream never 500s the hub):

```
topics          GET /wiki/topics                                    → tiles
featuredGuide   GET /content?type=guide&featured=1&page_size=1      → hero
                (fallback when empty: sort=popular&page_size=1)
popularGuides   GET /content?type=guide&sort=popular&page_size=5    → rows
```

(`?featured=1` confirmed real — `content/handlers.go:2022-2025` over the `content_featured` junction.) The directory data moves OUT of this load entirely (Task 9's page). Keep whatever the builder-blocks override and `wikiEnabled`/`structuredEditsOn` gates need — read the current load before rewriting and carry those inputs over verbatim.

**Page structure** (replaces the current template; keeps the builder-blocks hero override when `data.builderBlocks` is set — the builder page still wins the hero slot, everything below it is the new hub):

1. Plain header matching the mockups (NOT `EntityHero`, NOT `ListPageBar` — both render h1s and the collision was a v1 defect): breadcrumb `Home / Wiki`, visible `h1` `wiki.hub_title` ("The Japa.to Wiki"), mission line `wiki.hub_mission` ("Practical knowledge for every step of your journey."). Container `--page-gutter` matching compare (`max(1rem, calc((100% - 72rem)/2))`), content `max-w-3xl` — the mockups' hub is intentionally narrow.
2. Search panel: the existing `Autocomplete` fed by `GET /search/autocomplete?type=wiki_page&q=` — map `title`/`url` from the `AutocompleteSuggestion` shape (read the existing search implementation first and copy its mapping); fall back to the destination-level fetcher on error. Always rendered (drop the `total > 12` gate).
3. `WikiFeaturedGuide` (hidden when no guide).
4. Browse topics — `CategoryTile` grid (`grid-cols-2 lg:grid-cols-3` — the mockups use 3 columns of wider tiles) fed by `topicTileModels(data.topics)` (the Destinations tile comes first by construction). Tile subtitle = the `wiki.topic_desc_{category}` i18n line when it exists, omitted otherwise; count = `{page_count}` formatted `{count} guides`; hrefs `/wiki/topics/{category}` except the Destinations tile's `/wiki/destinations`. "View all topics ›" → `/wiki/topics`.
5. Popular guides — `WikiPopularGuides` + "View all guides ›" → `/guides`.
6. Bottom pair: `WikiRequestCard kind="guide"` + `WikiAssessmentCta` side by side on `sm+`, stacked on mobile.

**Gone from the landing** (moved, not deleted): the region chips, the destination grid, the load-more logic, the explore-map block — all re-home to `/wiki/destinations` in Task 9. The `/wiki` URL's existing `?region`/`?sort` params become meaningless — they 301-redirect to `/wiki/destinations?…` in the server load (preserve the contract for shared links; check how many params the current page honors and redirect them all).

**Preserve verbatim:** `SeoHead` + JSON-LD blocks (adjust the description copy only), the `wikiEnabled`/`structuredEditsOn` gates, the builder-blocks override, guest behavior (no `has_content` concern left — the hub carries no destination rows; the featured/popular guide endpoints already enforce public visibility server-side).

- [ ] **Step 1: Rewrite the server load** — hub data + legacy-param redirects.
- [ ] **Step 2: Rebuild the template** section by section.
- [ ] **Step 3: Screenshot verification loop** — `cd apps/main && bunx vite dev --port 3000` (or the running instance), agent-browser at 1440/768/390: search always visible, tiles aligned (description lines present where keyed), featured guide stacks correctly, no horizontal overflow (`document.documentElement.scrollWidth <= innerWidth`), no CLS from unsized images.
- [ ] **Step 4: `bunx svelte-check` baseline-compare + vitest run**
- [ ] **Step 5: Commit**

```bash
git commit -m "feat(wiki): rebuild landing as discovery-first knowledge hub"
```

---

### Task 9: `/wiki/destinations` — the dedicated directory page

**Files:**
- Create: `apps/main/src/routes/(app)/wiki/destinations/+page.server.ts` + `+page.svelte`
- Modify: `apps/main/src/lib/i18n/en.json`
- Consumes: Tasks 1, 2, 6, 7 outputs; the current landing's directory logic (moved here).

**CRITICAL ROUTING CHECK FIRST:** `apps/main/src/routes/(app)/wiki/[space_slug]` is a dynamic segment — literal siblings win in SvelteKit (the `/wiki/e` precedent). Task 0 already verified no space is slugged `destinations`/`topics`; note in the commit that these slugs become unreachable spaces, same tradeoff class as `/wiki/e`.

**Server load** — URL-driven (`?region=&sort=&page=&q=`):

```
featured   GET /wiki/featured-destinations?limit=6          → carousel
           (guests: has_content=true — mirror how the current landing
           decides guest vs member and pass the same param)
page       GET /wiki/destinations?level={gallery}&region=&sort=&page=&limit=24
           (+ has_content for guests — copy the exact param logic moved
           off the old landing)
```

**Page structure:**

1. Plain header (same as hub): crumbs `Home / Wiki / Destinations`, h1 `wiki.destinations_title` ("Explore Destinations"/"Destinations" — pick the mockup-1 phrasing), subtitle line.
2. Destination search — MOVE the existing landing autocomplete here verbatim (it is already destination-scoped).
3. Featured carousel — `CardRail` with dots, slides = a new inline `FeaturedDestinationSlide` block in the page file (photo start-side, name + description excerpt + level/kind chips + `View guide →`, mockup layout); hidden when the endpoint returns empty.
4. "Filter by region" chips — the existing chip row moved here; on mobile it becomes a horizontal scroll row (`flex overflow-x-auto snap-x`, chips `min-h-11 items-center` for touch size, `[scrollbar-width:none]`).
5. "All destinations ({total})" + sort select (existing control moved).
6. Grid of `WikiDestinationCard` — `grid-cols-2 md:grid-cols-3 gap-3.5`, replacing the inline flag tiles.
7. **Numbered pagination via `PaginationControls`** replacing load-more — this is a deliberate SEO/crawlability decision: server-rendered `?page=N` URLs let crawlers reach every destination (load-more is JS-only). The component is confirmed present at `apps/main/src/lib/components/ui/PaginationControls.svelte`.
8. `WikiRequestCard kind="destination"` at the bottom.

**Preserve:** the guest `has_content` filtering exactly, the explore-map block — re-home it here under a section heading (it is destination data); `SeoHead` + JSON-LD adapted for the directory (`CollectionPage` if the current landing emits one — copy and adjust URLs); canonical `/wiki/destinations`.

- [ ] **Step 1: Move the directory logic** — server load + grid + chips + sort + autocomplete, photo cards in place of flag tiles.
- [ ] **Step 2: Featured carousel + request card + map section.**
- [ ] **Step 3: Pagination swap** — delete the load-more accumulation logic; verify `?page=2` SSR-renders a different grid (view-source check, no JS).
- [ ] **Step 4: Screenshot loop** — 1440/768/390; carousel swipe + dots with touch emulation; chips scroll row; grid fallbacks (photo / logo / flag / globe) — if the dev DB has no header images, force the fallbacks by temporarily emptying props in the scratch harness.
- [ ] **Step 5: svelte-check baseline-compare + commit**

```bash
git commit -m "feat(wiki): dedicated destinations directory with photo grid and pagination"
```

---

### Task 10: Mobile rail rescue — extract rail cards + `WikiMobileRail` inline fallbacks

**Files:**
- Create: `apps/main/src/lib/components/wiki/WikiRelatedCard.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiGuidesCard.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiPopularPlacesCard.svelte`
- Create: `apps/main/src/lib/components/wiki/WikiMobileRail.svelte`
- Modify: `apps/main/src/lib/components/wiki/WikiSidebar.svelte` (compose the extracted cards + add the assessment rail card)
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/+page.svelte` and `[page_slug]/+page.svelte` (mount the inline fallback)

**Interfaces:**
- Consumes: the ALREADY-EXISTING browser-only cache in `apps/main/src/lib/api/wiki.ts` (`getEntityFields` lines 156-196 — dedupe + invalidation are already implemented; **do not rebuild them**, the v1 plan's cache step is dropped).
- Produces:
  - The three extracted cards with props matching the sections they replace in `WikiSidebar` (read the sidebar source first: quick-facts section, guides section `{ guides: GuideListItem[] }`, related section `{ pages, currentPageSlug? }`, popular-places section). `WikiPopularPlacesCard` owns the client fetch currently inline in the sidebar (`/wiki/destinations?within={slug}&level=city` then `?parent={slug}` fallback, lines 55-100) — move it verbatim into the card and wrap it in a module-level slug-keyed promise cache so the rail instance and the inline instance never double-fetch:

```ts
const placesCache = new Map<string, Promise<WikiDestination[]>>();
function fetchPlaces(slug: string): Promise<WikiDestination[]> {
	let hit = placesCache.get(slug);
	if (!hit) {
		hit = (async () => { /* moved fetch logic verbatim */ })();
		placesCache.set(slug, hit);
		hit.catch(() => placesCache.delete(slug)); // never cache failures
	}
	return hit;
}
```

  - `WikiMobileRail` props `{ spaceSlug, spaceName, spaceId, spaceLevel, pages, guides, currentPageSlug? }` — renders inside ONE `xl:hidden` wrapper at the end of the content column: quick facts (`WikiQuickFacts`), guides card, related card, popular-places card, in that order. Each card self-hides when empty, so the wrapper collapses to nothing when there's no data.

**Design correction from review (implement exactly):** the v1 plan's `matchMedia` fetch-gating is dropped. Rationale: visibility is pure CSS (`xl:hidden` on the inline copy; the shell's media query hides the rail below 1280px), and fetches are already deduped — `getEntityFields` is browser-cached, popular-places is now slug-cached, guides/related are prop-driven (no fetch). Both instances may mount, but the network cost is the same as today's rail alone, and there is no JS gating to go stale across resizes. SSR renders both copies; CSS decides which is visible — no hydration mismatch because nothing is conditional in JS.

- [ ] **Step 1: Extract the three cards from `WikiSidebar`** — cut each `<section>` into its component with props; `WikiSidebar` composes them. Screenshot a destination page at 1440 before/after — zero visual diff.
- [ ] **Step 2: Add the assessment rail card to `WikiSidebar`** — `WikiAssessmentCta variant="rail"` pinned as the last sidebar section (both mockups show it there). It is static — no data dependency, so it renders even when every other card is empty.
- [ ] **Step 3: Build `WikiMobileRail`** composing the extracted cards + `WikiQuickFacts`.
- [ ] **Step 4: Mount on both wiki routes** — space index: the quick-facts portion ALSO appears once right after the intro prose (it's the highest-value glanceable data; the rest renders at page bottom) — implement by rendering `WikiMobileRail` once at the bottom and a lone `<div class="xl:hidden"><WikiQuickFacts entityType="space" entityId={spaceId} /></div>` after the intro (the api cache makes the double mount free). Page detail: full rail at the bottom only.
- [ ] **Step 5: Verify** — 1440px: no duplicate visible cards, one network fetch per entity (devtools network tab filtered to `entity-fields` + `destinations`); 1100px and 390px: cards visible inline in order; resize across the xl boundary both ways — no duplicate fetches.
- [ ] **Step 6: Commit**

```bash
git commit -m "feat(wiki): inline mobile fallbacks for rail cards"
```

---

### Task 11: Rebuild `/wiki/[space]` destination index header + content organization

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/+page.svelte`
- Modify: `apps/main/src/lib/components/wiki/WikiTabs.svelte` (mobile polish only)
- Modify: `apps/main/src/lib/i18n/en.json`

**Interfaces:**
- Consumes: `data.spaceDetail.header_url` (exists), `logo_url`, `data.index` counts, `cardGroups` — all already loaded, no server changes.

**Changes:**

1. **Breadcrumb gains the directory crumb** — `Wiki › Destinations › …ancestors… › Name` where `Destinations` links `/wiki/destinations` (visual trail matching the mockups without changing any URLs). Read the existing crumb construction and insert the segment after the Wiki crumb. Verify the breadcrumb component's mobile behavior on deep chains — if it doesn't already collapse middle crumbs at 390px, add `max-width` truncation to middle segments (small CSS-only change, do not rebuild the component).
2. **Hero treatment.** When `heroUrl` exists: full-width photo `h-44 sm:h-64 object-cover rounded-2xl` with bottom gradient overlay; the flag/logo badge (existing `displayLogo`, `h-14 w-14 ring-2 ring-surface`) overlaps the hero's bottom-start edge `-mt-7 ms-4`; title + kind chip + tagline sit below/beside it. Meta line: `{total pages} guides · Updated {lastUpdated}` (both already computed). The explore-map variant stays as today — the map REPLACES the static hero when geo resolves, and the badge/title treatment applies to whichever hero renders (do not stack them — that was a v1 ambiguity). When neither exists, keep the plain title block.
3. **Category eyebrow**: the index doesn't need it (it IS the overview) — skip; that change is article-only (Task 12).
4. **WikiTabs mobile polish only:** on mount and active-tab change, `scrollIntoView({ inline: 'nearest' })` the active tab within the strip; edge-fade gradients when scrollable. Do NOT rewrite the measurement logic. Sticky behavior: leave `sticky top-0` as-is — the shell's mobile top bar already slides away on scroll-down specifically so page-level sticky bars own the top edge (`createScrollHide`, AppShell.svelte:95-98); verify in the browser pass rather than re-engineer.
5. **Content organization:** keep the existing order with these upgrades:
   - Inline quick facts right after the intro (Task 10 mount).
   - Category cards: icon chip keeps its tint; add the per-category page-count chip (`{n}` — derive from `group.pages.length + group.templates.length`); larger mobile touch target (`py-4`); `active:scale-[0.99]` press feedback.
   - Compare cross-link — a ghost link under the data panel matching the mockups' "Compare with other countries ›": `/compare?type={countries|states|cities|universities}&preselect={spaceId}` ONLY when the space's level maps to one of those types (small pure helper in `wikiHub.ts` — `compareTypeForLevel(level)` returns the type or null — add a vitest case); hidden otherwise.
   - Readiness inline card after the guides section (`WikiAssessmentCta variant="card"`).

**Preserve:** SEO blocks, breadcrumb ancestors logic, save-toggle logic, guest-empty states, directory/entity groups, wiki-only banner.

- [ ] **Step 1: Hero + badge + meta + breadcrumb crumb**
- [ ] **Step 2: WikiTabs scroll-into-view + fades**
- [ ] **Step 3: Content upgrades (counts, compare link, assessment card) + vitest for `compareTypeForLevel`**
- [ ] **Step 4: Screenshot loop** — 1440/768/390 on a country, a city, and a university; verify hero fallbacks (photo / map / plain) and no double h1.
- [ ] **Step 5: svelte-check + commit**

```bash
git commit -m "feat(wiki): photo-first destination index header and content polish"
```

---

### Task 12: Polish `/wiki/[space]/[page]` article — actions, mobile insertions, prev/next cards

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/[page_slug]/+page.svelte`
- Modify: `apps/main/src/lib/i18n/en.json`

**Changes:**

1. **Header:** category chip moves above the title as an eyebrow (`text-xs uppercase tracking-wide` tinted in the category color); title stays; byline row unchanged.
2. **Action row:** add `ShareButton` (confirmed in `#lib/components/ui`) next to History; order: Edit (primary) · History · Share · conditional extras; `flex-wrap` acceptable on narrow screens.
3. **Mobile insertions** (`xl:hidden`, Task 10 cards): quick facts for the host space after the prose/structured panels; related-articles card after the helpful widget (`WikiRelatedCard` already supports excluding the current page).
4. **Prev/Next restyle:** two cards in `grid grid-cols-2 gap-3` (single column when only one exists): bordered surface cards, small uppercase label (`t('wiki.prev_page')`/`t('wiki.next_page')` — add keys), truncated title, chevron on the outer edge, `min-h-14`.
5. **TOC:** verify `TocBlock` mobile affordance — the collapsed toggle must be obvious (chevron rotate); no structural change.
6. **Helpful widget:** verify placement/styling matches the mockup bottom card; keep as-is otherwise.

- [ ] **Steps 1–4 implementation**
- [ ] **Step 5: Screenshot loop** — long-TOC article at 390px: tab strip, TOC toggle, inline facts, related bottom; 1440px: rail unchanged.
- [ ] **Step 6: svelte-check + commit**

```bash
git commit -m "feat(wiki): article mobile fallbacks, share action, prev/next cards"
```

---

### Task 13: `/wiki/topics` index + `/wiki/topics/[category]` pages

**Files:**
- Create: `apps/main/src/routes/(app)/wiki/topics/+page.server.ts` + `+page.svelte`
- Create: `apps/main/src/routes/(app)/wiki/topics/[category]/+page.server.ts` + `+page.svelte`
- Modify: `apps/main/src/lib/i18n/en.json`
- Consumes: Tasks 3–7 outputs.

**`/wiki/topics` index:** `EntityHero` (icon `LayoutGrid`, crumbs Home/Wiki/Topics, stats total topics + total pages — h1 lives inside EntityHero here, and NOTHING else on the page renders an h1) + the full `CategoryTile` grid sorted by count, subtitle `{space_count} destinations` + desc line when keyed, count `{page_count} guides`. Server load: `GET /wiki/topics`, degrade to `EmptyState` on error. Include the Destinations tile first (same `topicTileModels` helper — it links to the directory, consistent with the hub).

**`/wiki/topics/[category]` detail:**
- Server load, parallel: the topics list (reuse for metadata — find the row for `category`; `error(404)` when absent BUT if the topics fetch itself failed render an empty state instead of a false 404), the first `GET /wiki/topics/{category}/pages` page honoring the URL's `sort`/`level`/`q`/`page` params, `GET /wiki/types` (confirmed existing — `server.go:9209`; powers the level filter options, Rule-16-clean), and `GET /content?type=guide&guide_category={first guide_category}&page_size=4` when `guide_categories` is non-empty.
- `EntityHero` — topic icon (`categoryIconResolved` fallback when `icon` empty), name = label, description from `wiki.topic_desc_{category}` with generic fallback, stats `{page_count} guides` · `{space_count} destinations`.
- Filter row: debounced search input, level `JceSelect` (options = `All levels` + the wiki types list mapped to their geo levels — read the `/wiki/types` payload shape when wiring), sort select (Recent/Most helpful/A–Z) — all URL-param driven (`goto` + server reload, same pattern as compare).
- Result rows: card list — start-side thumb: `flagUrl(geo_code)` for geo levels else category-tinted icon chip (v1 deliberate — extending the endpoint with space `header_url` is a cheap follow-up noted in the JEOS amendment); title; `space_name` + geo-code chip line; excerpt line-clamp-2; meta row read-minutes · updated · helpful count with `ThumbsUp`. Rows link `/wiki/{space_slug}/{slug}` — no `rel=nofollow` (the endpoint lists only prose-bearing pages).
- Pagination: `PaginationControls`.
- Guides strip: 4 `ContentGridCard` (reuse `guideToFeedItem`) + "View all" → `/guides?category={slug}` (`/guides` reads `?category=` — verified).
- Empty topic (valid, no pages): `EmptyState` "No guides in this topic yet" + link back to `/wiki/topics`.
- SEO: canonical per page; `noindex` when the result set is empty; `SeoHead` copy keyed `wiki.topic_seo_*`.

- [ ] **Step 1: topics index**
- [ ] **Step 2: topic detail + filters + rows**
- [ ] **Step 3: guides blend + empty states + SEO**
- [ ] **Step 4: Screenshot loop + svelte-check + commit**

```bash
git commit -m "feat(wiki): cross-destination topic browse pages"
```

---

### Task 14: `/wiki/e` entity surfaces, guides subpage, directory-panel alignment sweep

**Files:**
- Modify: `apps/main/src/routes/(app)/wiki/e/+page.svelte`, `e/[type_slug]/+page.svelte`, `e/[type_slug]/[entity]/[page_slug]/+page.svelte` (small alignment only)
- Modify: `apps/main/src/routes/(app)/wiki/[space_slug]/guides/+page.svelte` (small alignment)
- Modify: `apps/main/src/lib/components/wiki/WikiDirectoryPanel.svelte` (card reuse)

Light-touch consistency pass:

1. **Mobile-rail rescue completeness:** check whether the entity detail page and the `[space]/guides` subpage mount `WikiSidebar`/`SetSidebar` (the sidebar is used in 4 routes — index, page detail, guides, history). Wherever it appears, mount `WikiMobileRail` the same way as Tasks 10-12. History page: decide in-pass — if the rail there is navigation-only, skip it and note why.
2. **`WikiDirectoryPanel` card alignment:** it already renders image-first cards at 16/9 (`image_url`, lines 159-166 — batch-resolved server-side). Restyle those cards to visually match `WikiDestinationCard` (same overlay gradient, same meta line, same rounded/border tokens) — do NOT change its data flow; this is a CSS convergence so directory children and destination grids read as one system.
3. Filter controls at 390px: move any overflowing sort/filter selects into the modal pattern (`JceSelect` modal) the compare workspace uses.
4. Typography/breadcrumb alignment: same crumb size, same gutter as the new pages.

- [ ] **Steps 1–4 + screenshot sweep + commit**

```bash
git commit -m "feat(wiki): align entity surfaces with hub design language"
```

---

### Task 15: Full verification pass — responsive, a11y, performance, regression

- [ ] **Step 1: Route matrix screenshots** — agent-browser at 1440 / 768 / 390 px: `/wiki`, `/wiki/destinations`, `/wiki/topics`, `/wiki/topics/{a-category-with-data}`, `/wiki/{a-country}`, `/wiki/{a-country}/{a-page}`, `/wiki/e/university` — compare against the two mockups for hierarchy; assert no horizontal overflow anywhere (`document.documentElement.scrollWidth <= innerWidth`).
- [ ] **Step 2: Interaction checks** — carousel keyboard/swipe/dots, search autocomplete keyboard nav, tabs overflow into More at 390px, sticky tab strip behavior while scrolling down/up on mobile (the shell's scroll-hide top bar is designed to yield — confirm no overlap), save/share toggles, helpful widget, region chip filtering, sort persistence in URL, back/forward resync, `?page=2` SSR correctness on the directory (view-source).
- [ ] **Step 3: Accessibility pass** — focus visible on all new controls, aria-current on tabs/chips, `CardRail` arrows disabled-state contrast, images with empty alt are decorative-only, reduced-motion: rail `scrollBy` falls back to `auto`.
- [ ] **Step 4: Performance check** — landing payload: no `/wiki/destinations` call fires on `/wiki` at all anymore (it moved); directory initial HTML contains the first grid page server-rendered; one `ListMediaByIDs` per destinations response (backend log or query count in the integration test); entity-fields single-fetch per entity across rail duplication (network tab); images lazy below fold, no CLS.
- [ ] **Step 5: Guest vs member** — `has_content` guest filtering on the directory grid AND the featured carousel; no stub-only destinations leak to guests; topics endpoints are public-read consistent with the surrounding wiki reads.
- [ ] **Step 6: Dark mode + RTL spot-check** — card overlays readable in dark theme; `rtl:-scale-x-100` on directional icons; carousel edge logic correct in RTL (the ported normalization).
- [ ] **Step 7: Activity-tracking sanity** — confirm in the activity logs that topic-listing XHRs don't inflate `wiki.page_viewed` gamification counts beyond the existing directory-XHR behavior (the middleware rule `{Prefix: "/wiki/", MinDepth: 1}` treats them the same — if the existing destinations XHR already counts, topics counting likewise is consistent; if it doesn't, nothing to do). Document the observed behavior in the commit message; only escalate if topic rows count DOUBLE per page view.
- [ ] **Step 8: `bun run build` in apps/main, `go build ./...`, full `go test ./internal/wiki/ ./internal/content/ ./internal/seo/` + `bunx vitest run` in apps/main**
- [ ] **Step 9: Final commit**

```bash
git commit -m "feat(wiki): responsive and accessibility verification pass"
```

---

## Self-review notes

- **Spec coverage:** mockup elements → hub header/search (T8), featured guide (T7/T8), topics tiles+desc (T3/T8/T13), popular guides (T7/T8), assessment CTA incl. rail variant (T7/T8/T10/T11), directory page+featured carousel+region chips+sort+pagination+request card (T2/T9), photo cards (T1/T6), destination hero/tabs/counts/compare-link (T11), article share/eyebrow/prev-next (T12), quick-facts/at-a-glance rail + mobile rescue (T10), was-this-helpful (exists), readiness (T7), visa-pathway entities (existing related-entities rendering — verified sufficient for v1).
- **v1 defects fixed in this revision:** N+1 media resolution (now batched); missing curation path for featured destinations (T2 setting+endpoint); missing topics caching (T3 Valkey+singleflight+catalogs); missing index migration (T4); `{name}` token stripping (T3); space-vs-entity page semantics decided (T3); `getEntityFields` cache duplication dropped (already existed); matchMedia gating dropped in favor of CSS+cache (T10); h1 collision eliminated (plain headers on hub/directory); `wiki.js`→`wiki.ts` filename corrected; sitemap coverage added (T5); hub/directory split per both mockups (T8/T9); crawlable numbered pagination replaces JS-only load-more (T9); `ComparisonCardRail` generalized instead of a parallel carousel (T6); concrete test code replaces placeholder skeletons throughout.
- **Known tradeoffs:** `/wiki/destinations` and `/wiki/topics` shadow same-named space slugs (the `/wiki/e` precedent — Task 0 verifies none exist); entity-bound wiki pages are out of topics v1 (documented in the JEOS amendment); topic rows use flags not photos in v1 (cheap follow-up noted).
- **Risks:** chi routing literal-vs-wildcard — smoke-tested in T4; `GuideSlideOver` admin-edit path for a `wiki_guide` settings key was dropped from scope (the hub no longer carries a How-it-works button — the assessment CTA covers the new-user need; re-add only if the owner asks); photo coverage unknown — Task 0 measures before any visual commitment.
