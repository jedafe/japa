// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// §80 Hub UX: /wiki is a discovery-first knowledge hub — popular destinations,
// featured + popular guides, search. The destination directory moved to
// /wiki/destinations; legacy directory params redirect there so shared
// links keep working.
import type { PageServerLoad } from './$types';
import { redirect } from '@sveltejs/kit';
import { apiContext, apiGetEnvelope, apiList, ApiError } from '#lib/server/api.js';
import { resolveGeoContext } from '#lib/server/published-page.js';
import {
	normalizeLegacyBlocks,
	resolveGeoCopy,
	getGeoTokens,
	type Block
} from '@japaconnect/landing-blocks';
import type { PageBuilderPage, WikiDestination } from '#lib/types/index.js';
import type { GuideListItem } from '#lib/types/content.js';
import { wikiPopularDestinationsPath } from '#lib/components/wiki/wikiHub.js';

export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);

	// Directory params are meaningless on the hub — 301 them to the
	// directory preserving the contract for shared links.
	const legacyKeys = ['region', 'sort', 'page', 'q'];
	const legacy = new URLSearchParams();
	for (const key of legacyKeys) {
		const v = event.url.searchParams.get(key);
		if (v) legacy.set(key, v);
	}
	if (legacy.size > 0) {
		throw redirect(301, `/wiki/destinations?${legacy.toString()}`);
	}

	// Hub payloads — all parallel, each degrading to empty so one failed
	// upstream never 500s the hub.
	const popularDestinationsPromise = apiList<WikiDestination>(
		ctx,
		wikiPopularDestinationsPath()
	).catch(() => null);
	const featuredPromise = apiGetEnvelope<GuideListItem[]>(
		ctx,
		'/content?type=guide&featured=1&page_size=1'
	).catch(() => null);
	const popularPromise = apiGetEnvelope<GuideListItem[]>(
		ctx,
		'/content?type=guide&sort=popular&page_size=5'
	).catch(() => null);

	// §16/§80 — optional Page Builder hero: a published page with slug "wiki"
	// renders its blocks above the hub content (same convention as the
	// "homepage" slug on /). Fetched in parallel; any failure degrades to
	// the plain header.
	const builderPagePromise = apiGetEnvelope<PageBuilderPage>(ctx, '/pages/wiki')
		.then((envelope) => envelope)
		.catch((err) => {
			if (!(err instanceof ApiError && err.status === 404)) {
				console.error('[WIKI LOAD] /pages/wiki fetch failed:', err);
			}
			return null;
		});

	// Geo context is needed whenever the builder page carries blocks — fire it
	// alongside instead of paying a GeoIP round-trip after the envelope lands.
	const geoPromise = resolveGeoContext(event);

	const [popularDestinationsRes, featuredRes, popularRes] = await Promise.all([
		popularDestinationsPromise,
		featuredPromise,
		popularPromise
	]);

	const popularDestinations = popularDestinationsRes?.items ?? [];
	const popularGuides = popularRes?.data ?? [];
	// Featured fallback: when nothing is curated, the top popular guide
	// leads the hero slot — same payload, no extra round-trip.
	const featuredGuide = featuredRes?.data?.[0] ?? popularGuides[0] ?? null;
	// The fallback hero IS popularGuides[0] — drop it from the rows so the
	// same guide never renders twice in one viewport.
	const popularRows = featuredGuide
		? popularGuides.filter((g) => g.id !== featuredGuide.id)
		: popularGuides;

	let builderBlocks: Block[] | null = null;
	let contentCountry: string | undefined;
	const builderEnvelope = await builderPagePromise;
	const rawBlocks = builderEnvelope?.data?.blocks;
	if (Array.isArray(rawBlocks) && rawBlocks.length > 0) {
		const { geoCountry, geoCountryName } = await geoPromise;
		const tokens = getGeoTokens(geoCountry, 'en', geoCountryName);
		const literals = builderEnvelope?.literals ?? {};
		const blocks = normalizeLegacyBlocks(rawBlocks) as Block[];
		builderBlocks = resolveGeoCopy(blocks, {
			contentCountry: geoCountry,
			tokens,
			locale: 'en',
			literals
		}) as unknown as Block[];
		contentCountry = geoCountry;
	}

	return {
		popularDestinations,
		featuredGuide,
		popularGuides: popularRows,
		builderBlocks,
		contentCountry
	};
};
