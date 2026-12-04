// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// (Destination Guide Library Blend)
import type { PageServerLoad } from './$types';
import { error } from '@sveltejs/kit';
import {
	apiContext,
	apiGet,
	apiGetEnvelope,
	ApiError,
} from '#lib/server/api.js';
import { attachAuthorUsernames } from '#lib/server/users.js';
import { resolveWikiScope } from '#lib/server/wiki-scope.js';
import type {
	ContentTypeMeta,
	SpaceDetail,
	WikiPageIndex,
	WikiSpaceRef,
} from '#lib/types/index.js';
import type { GuideListItem } from '#lib/types/content.js';

type WikiApiCategory = {
	slug: string;
	label_key: string;
	label: string;
	page_templates?: {
		slug: string;
		label: string;
		position: number;
		parent_template_id?: string;
	}[];
	page_slug?: string;
	directory?: boolean;
	empty?: boolean;
	icon?: string;
	field_group_id?: string;
	field_group_slug?: string;
};

type WikiIndexEnvelope = {
	data: WikiPageIndex[] | null;
	indexable?: boolean;
	ancestors?: WikiSpaceRef[];
	ancestors_alt?: WikiSpaceRef[];
	kind?: string;
};

type GuideEnvelope = {
	data: GuideListItem[] | null;
	pagination?: { page?: number; limit?: number; total?: number };
	has_more?: boolean;
};

const PAGE_SIZE = 24;
const ROADMAP_PAGE_SIZE = 100;
const TABS = new Set(['latest', 'popular', 'featured', 'roadmap']);

/** Destination-scoped guide library at /wiki/{space}/guides. The guide rows
 * come from the backend collection route; wiki index/categories are loaded
 * only so the page keeps the destination knowledge-hub chrome. */
export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);
	const spaceSlug = event.params.space_slug;
	const authed = !!event.locals.user;
	const userPermissions = event.locals.user?.permissions ?? [];
	const rawTab = event.url.searchParams.get('tab') ?? 'latest';
	const tab = TABS.has(rawTab) ? rawTab : 'latest';
	const category = event.url.searchParams.get('category') ?? '';
	const stage = event.url.searchParams.get('stage') ?? '';
	const offset = Math.max(
		0,
		parseInt(event.url.searchParams.get('offset') ?? '0', 10) || 0,
	);
	const pageSize = tab === 'roadmap' ? ROADMAP_PAGE_SIZE : PAGE_SIZE;

	const guideParams = new URLSearchParams({
		sort: tab,
		page_size: String(pageSize),
	});
	if (category) guideParams.set('guide_category', category);
	if (offset > 0) guideParams.set('page_offset', String(offset));

	try {
		const indexPromise = apiGetEnvelope<WikiPageIndex[]>(
			ctx,
			`/wiki/${encodeURIComponent(spaceSlug)}`,
		);
		const [indexRes, spaceDetail, catRes, typesRes, guidesRes] =
			await Promise.all([
				indexPromise,
				apiGet<SpaceDetail>(
					ctx,
					`/spaces/${encodeURIComponent(spaceSlug)}`,
				).catch(() => null),
				apiGetEnvelope<WikiApiCategory[]>(
					ctx,
					`/wiki/categories?space=${encodeURIComponent(spaceSlug)}`,
				).catch(() => null),
				apiGetEnvelope<ContentTypeMeta[]>(ctx, '/content-types').catch(
					() => null,
				),
				apiGetEnvelope<GuideListItem[]>(
					ctx,
					`/wiki/${encodeURIComponent(spaceSlug)}/guides?${guideParams.toString()}`,
				).catch(() => null),
			]);

		const indexEnvelope = indexRes as unknown as WikiIndexEnvelope;
		const items = (indexEnvelope.data ?? []).filter(
			(p) => authed || p.indexable !== false,
		);
		const guideEnvelope =
			(guidesRes as unknown as GuideEnvelope | null) ?? null;
		const guides = guideEnvelope?.data ?? [];
		if (guides.length > 0) await attachAuthorUsernames(ctx, guides);
		const total = guideEnvelope?.pagination?.total ?? guides.length;
		const hasMore = guideEnvelope?.has_more === true;

		return {
			spaceSlug,
			index: items,
			indexable: indexEnvelope.indexable ?? true,
			ancestors: indexEnvelope.ancestors ?? [],
			ancestorsAlt: indexEnvelope.ancestors_alt ?? [],
			spaceKind: indexEnvelope.kind ?? '',
			spaceDetail,
			apiCategories: catRes?.data ?? ([] as WikiApiCategory[]),
			wikiScope: resolveWikiScope(spaceDetail?.space?.level, catRes?.scope),
			// §80 type-aware library wording — the raw categories-endpoint
			// scope is the wiki-type token ('university', 'attraction', or the
			// space-type slug for rarer types). The page substitutes it for the
			// space name in the non-geo description template.
			wikiTypeScope: catRes?.scope ?? '',

			items: guides,
			categories:
				(typesRes?.data ?? []).find((ct) => ct.value === 'guide')?.categories ??
				[],
			category,
			tab,
			stage,
			offset,
			pageSize,
			total,
			hasMore,
			nextOffset: hasMore ? offset + guides.length : null,
			roadmapTruncated: tab === 'roadmap' && hasMore,
			loadError: guidesRes === null,
			authed,
			userPermissions,
		};
	} catch (e) {
		if (e instanceof ApiError && e.status === 404) {
			error(404, {
				code: 'wiki_not_found',
				message: 'Wiki not found for this destination',
			});
		}
		event.setHeaders({ 'x-robots-tag': 'noindex, nofollow' });
		error(502, {
			code: 'upstream_error',
			message: 'Failed to load destination guides',
		});
	}
};
