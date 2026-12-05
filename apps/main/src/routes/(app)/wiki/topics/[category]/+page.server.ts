// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// §80 Hub UX: /wiki/topics/[category] — cross-destination topic detail.
// URL-param driven filters (sort/level/q/page) reload server-side, same
// pattern as /compare.
import type { PageServerLoad } from './$types';
import { error } from '@sveltejs/kit';
import { apiContext, apiGetEnvelope, apiList } from '#lib/server/api.js';
import type { WikiTopicRow } from '#lib/components/wiki/wikiHub.js';
import type { GuideListItem } from '#lib/types/content.js';

export interface WikiTopicPageRow {
	space_slug: string;
	space_name: string;
	space_level: string;
	geo_code?: string;
	slug: string;
	title: string;
	is_featured: boolean;
	excerpt?: string;
	read_minutes?: number;
	updated_at: string;
	helpful_up: number;
}

interface WikiTypeRow {
	space_type_slug: string;
	enabled: boolean;
}

const VALID_SORTS = new Set(['recent', 'popular', 'az']);

export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);
	const category = event.params.category;

	const sortParam = event.url.searchParams.get('sort') ?? 'recent';
	const sort = VALID_SORTS.has(sortParam) ? sortParam : 'recent';
	const level = event.url.searchParams.get('level') ?? '';
	const q = event.url.searchParams.get('q') ?? '';
	const pageParam = Number.parseInt(event.url.searchParams.get('page') ?? '1', 10);
	const page = Number.isFinite(pageParam) && pageParam > 0 ? pageParam : 1;

	const listingParams = new URLSearchParams();
	listingParams.set('sort', sort);
	if (level) listingParams.set('level', level);
	if (q) listingParams.set('q', q);
	if (page > 1) listingParams.set('page', String(page));

	// All parallel, each degrading independently — a failed upstream never
	// 500s the topic page.
	const topicsPromise = apiGetEnvelope<WikiTopicRow[]>(ctx, '/wiki/topics').catch(() => null);
	const pagesPromise = apiList<WikiTopicPageRow>(
		ctx,
		`/wiki/topics/${encodeURIComponent(category)}/pages?${listingParams.toString()}`
	).catch(() => null);
	const typesPromise = apiGetEnvelope<WikiTypeRow[]>(ctx, '/wiki/types').catch(() => null);

	const [topicsRes, pagesRes, typesRes] = await Promise.all([topicsPromise, pagesPromise, typesPromise]);

	// 404 only when the topics index loaded fine AND the category is absent —
	// a failed topics fetch must not produce a false 404.
	if (topicsRes !== null) {
		const exists = (topicsRes.data ?? []).some((row) => row.category === category);
		if (!exists) throw error(404, { code: 'wiki_topic_not_found', message: 'Topic not found' });
	}

	const topic = (topicsRes?.data ?? []).find((row) => row.category === category) ?? null;

	// Guides blend — only when the topic resolves boost categories.
	let guides: GuideListItem[] = [];
	const firstGuideCategory = topic?.guide_categories?.[0];
	if (firstGuideCategory) {
		const guidesRes = await apiGetEnvelope<GuideListItem[]>(
			ctx,
			`/content?type=guide&guide_category=${encodeURIComponent(firstGuideCategory)}&page_size=4`
		).catch(() => null);
		guides = guidesRes?.data ?? [];
	}

	// Level filter options — geo levels present in the enabled wiki types,
	// deduped, Rule-16-clean (no hardcoded level list).
	const levels = [
		...new Set(
			(typesRes?.data ?? [])
				.filter((row) => row.enabled)
				.map((row) => row.space_type_slug)
				.filter(Boolean)
		)
	];

	return {
		category,
		topic,
		pages: pagesRes?.items ?? [],
		total: pagesRes?.meta?.total ?? 0,
		page,
		limit: pagesRes?.meta?.limit ?? 24,
		loadError: pagesRes === null,
		sort,
		level,
		q,
		levels,
		guides,
		firstGuideCategory: firstGuideCategory ?? ''
	};
};
