// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// (Destination Guide Library Blend)
import { apiGetEnvelope, type ApiContext } from '#lib/server/api.js';
import type { GuideListItem } from '#lib/types/content.js';

/** Small SSR sample for wiki guide-discovery modules. Featured guides are
 * preferred; when none are scoped to the destination, popular guides are the
 * algorithmic fallback. Fails soft so wiki reading never depends on the
 * editorial library. */
export async function loadWikiGuideSample(
	ctx: ApiContext,
	spaceSlug: string,
	pageSize = 3,
	wikiCategory?: string
): Promise<GuideListItem[]> {
	const load = async (sort: string, category?: string) => {
		const params = new URLSearchParams({ sort, page_size: String(pageSize), include_total: '0' });
		if (category) params.set('wiki_category', category);
		const res = await apiGetEnvelope<GuideListItem[]>(
			ctx,
			`/wiki/${encodeURIComponent(spaceSlug)}/guides?${params.toString()}`
		).catch(() => null);
		return res?.data ?? [];
	};
	// §80 Guide Relevance Matching — when the hosting wiki page's category is
	// known, a single popular+boost read is the correct sample: the backend
	// ranks pinned first, then category-mapped guides, then by popularity, so
	// contextual relevance never depends on global featuring. The categoryless
	// path (destination index) keeps the editorial featured-first fallback.
	if (wikiCategory) {
		return load('popular', wikiCategory);
	}
	const [featured, popular] = await Promise.all([load('featured'), load('popular')]);
	return featured.length > 0 ? featured : popular;
}
