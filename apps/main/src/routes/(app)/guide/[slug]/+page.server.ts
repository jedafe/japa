import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { loadContentArticle } from '#lib/server/content-article.js';
import { contentHref } from '#lib/utils/contentLink.js';
import { apiContext, apiGet, apiList, ApiError } from '#lib/server/api.js';
import type { GeoCountry, Scholarship } from '#lib/types/index.js';

/**
 * Guide single page at /guide/{slug} — the canonical detail route for
 * content_type 'guide' (§14, ADR-058 route families). Shares the generic
 * content loader; a non-guide slug under /guide is redirected to its own
 * canonical route.
 *
 * §73 integration: when the guide is also a scholarship (its content id is
 * the scholarship guide_id), load the matching Scholarship so the page can
 * render a "View Scholarship" CTA.
 *
 * Tool integration (conventions/guide-tool-binding.md): the backend resolves
 * tool bindings and effective values into the `tool_links` envelope sibling;
 * this loader only applies the generic projection algorithm — overlay each
 * bound entity's effective field_values, then re-pin the editorially
 * authoritative identity keys. No per-category resolution logic lives here:
 * adding a new tool-category binding must never touch this file.
 */
export const load: PageServerLoad = async (event) => {
	const data = await loadContentArticle(event);

	if (data.article.content_type !== 'guide') {
		throw redirect(301, `${contentHref(data.article)}${event.url.search}`);
	}

	const ctx = apiContext(event);
	let scholarship: { guide_id: string; slug: string; title: string } | null = null;
	try {
		const res = await apiGet<Scholarship>(ctx, `/scholarships/${data.article.id}`);
		scholarship = {
			guide_id: res.guide_id,
			slug: res.slug,
			title: res.title
		};
	} catch (err) {
		// 404 simply means this guide is not also in the scholarship finder.
		if (!(err instanceof ApiError && err.status === 404)) {
			// Degrade silently — the guide page should still render.
		}
	}

	// Geo countries resolve geo_countries field values into human-readable
	// names in SSR output (crawlers see names, not "NG"). This is editorial
	// rendering — independent of tool binding, so it must keep working even
	// when a tool is feature-flagged off (the binding then emits nothing).
	// The list covers the categories whose schemas carry geo_countries
	// fields; unlike binding resolution, which is fully generic, category
	// rendering knowledge legitimately lives in the reading surface.
	const geoFieldCategories = ['attestation', 'eca', 'credential', 'accommodation'];
	const targetCountry = (data.article.target_country ?? '').trim().toUpperCase();
	let geoCountries: GeoCountry[] = [];
	if (geoFieldCategories.includes(data.article.guide_category ?? '') || targetCountry) {
		geoCountries = await apiList<GeoCountry>(ctx, '/geo/countries')
			.then((r) => r.items)
			.catch(() => [] as GeoCountry[]);
	}
	const destinationCountry = targetCountry
		? geoCountries.find((c) => (c.geo_code ?? '').toUpperCase() === targetCountry)
		: undefined;
	// /geo/countries proves the country space exists, not that its wiki type
	// is enabled. Probe the wiki index before linking readers there; failure
	// degrades to no context card rather than a dead link.
	const destinationWikiEnabled = destinationCountry
		? await apiGet<unknown>(ctx, `/wiki/${encodeURIComponent(destinationCountry.slug)}`)
				.then(() => true)
				.catch(() => false)
		: false;

	// The guide is the editorial projection of the same logical item. Apply
	// the binding convention's generic projection: the entity's effective
	// (CFV-overlaid) values spread over the editorial bag, then the editorial
	// identity keys win back. The article row itself is not mutated; the
	// interactive tool remains the write/lifecycle surface.
	const fv = (data.article.field_values ?? {}) as Record<string, unknown>;
	let projectedFv: Record<string, unknown> | null = null;
	for (const link of data.toolLinks) {
		if (!link.field_values) continue;
		projectedFv = { ...(projectedFv ?? fv), ...link.field_values };
		for (const key of link.identity_keys ?? []) {
			if (fv[key] != null) projectedFv[key] = fv[key];
		}
	}
	const article = projectedFv ? { ...data.article, field_values: projectedFv } : data.article;

	return {
		...data,
		article,
		scholarship,
		geoCountries,
		destinationWiki: destinationCountry && destinationWikiEnabled
			? {
					slug: destinationCountry.slug,
					name: destinationCountry.name,
					geo_code: destinationCountry.geo_code
				}
			: null
	};
};
