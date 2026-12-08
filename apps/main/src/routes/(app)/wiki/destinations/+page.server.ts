// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// §80 Hub UX: the destination directory — moved off the /wiki landing.
// URL-driven (?region=&sort=&page=&q=) so crawlers reach every page of
// the grid without JavaScript.
import type { PageServerLoad } from './$types';
import { apiContext, apiList } from '#lib/server/api.js';
import type { WikiDestination, WikiTypeItem } from '#lib/types/index.js';
import { wikiDestinationChain } from '#lib/utils/wikiTypeChain.js';

// No page-size constant: pagination engages with ?page alone so the
// backend sizes pages via the admin-configurable wiki.destinations_page_limit
// setting (§80 Reader UX) — the effective limit comes back on the response
// envelope.
export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);

	const pageNo = Math.max(1, parseInt(event.url.searchParams.get('page') ?? '1', 10) || 1);
	const sort = event.url.searchParams.get('sort') === 'page_count' ? 'page_count' : 'name';
	const region = event.url.searchParams.get('region') ?? '';
	const q = event.url.searchParams.get('q')?.trim() ?? '';
	// §wiki-seo guest surface — logged-out visitors only see destinations
	// with real prose; members keep the full stub-bearing list.
	const hasContent = !event.locals.user;

	let destinations: WikiDestination[] = [];
	let featured: WikiDestination[] = [];
	let hubDestinations: WikiDestination[] = [];
	let regions: string[] = [];
	let total = 0;
	let pageSize = 24; // fallback only — the envelope's effective limit wins
	let types: WikiTypeItem[] = [];
	let chain: WikiTypeItem[] = [];

	try {
		const typesRes = await apiList<WikiTypeItem>(ctx, '/wiki/types');
		types = (typesRes.items ?? [])
			.filter((t) => t.enabled !== false)
			.sort((a, b) => a.position - b.position);
		chain = wikiDestinationChain(types);

		const rootSlug = chain[0]?.space_type_slug ?? '';
		const gallerySlug =
			chain.find((t) => t.space_type_slug === 'country')?.space_type_slug ??
			chain[1]?.space_type_slug ??
			rootSlug;

		const fetches: Promise<void>[] = [];

		if (gallerySlug) {
			const usp = new URLSearchParams({
				level: gallerySlug,
				has_wiki: 'false',
				sort,
				page: String(pageNo)
			});
			if (hasContent) usp.set('has_content', 'true');
			if (region) usp.set('region', region);
			if (q) usp.set('q', q);
			fetches.push(
				apiList<WikiDestination>(ctx, `/wiki/destinations?${usp.toString()}`)
					.then((res) => {
						destinations = res?.items ?? [];
						total = res?.meta?.total ?? destinations.length;
						pageSize = res?.meta?.limit ?? pageSize;
					})
					.catch(() => undefined)
			);
		}

		// Featured carousel — same guest prose contract as the grid.
		const featUsp = new URLSearchParams({ limit: '6' });
		if (hasContent) featUsp.set('has_content', 'true');
		fetches.push(
			apiList<WikiDestination>(ctx, `/wiki/featured-destinations?${featUsp.toString()}`)
				.then((res) => {
					featured = res?.items ?? [];
				})
				.catch(() => undefined)
		);

		// Region chips use the wiki's public continent-style taxonomy — the
		// wiki type hierarchy only supplies optional hub links, so a missing
		// type edge can never hide the filters.
		fetches.push(
			apiList<string>(ctx, '/wiki/destination-regions')
				.then((res) => {
					regions = res?.items ?? [];
				})
				.catch(() => undefined)
		);

		// Hub spaces for the optional "Open the {region} wiki" link.
		if (rootSlug && rootSlug !== chain.find((t) => t.space_type_slug === 'country')?.space_type_slug) {
			const hubUsp = new URLSearchParams({
				level: rootSlug,
				has_wiki: 'false',
				limit: '50',
				sort: 'name'
			});
			fetches.push(
				apiList<WikiDestination>(ctx, `/wiki/destinations?${hubUsp.toString()}`)
					.then((res) => {
						hubDestinations = res?.items ?? [];
					})
					.catch(() => undefined)
			);
		}

		await Promise.all(fetches);
	} catch {
		/* degrade to empty directory */
	}

	return {
		destinations,
		featured,
		hubDestinations,
		regions,
		region,
		q,
		total,
		page: pageNo,
		pageSize,
		sort,
		hasContent,
		types,
		chain
	};
};
