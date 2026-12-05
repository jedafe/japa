// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// §80 Hub UX: /wiki/topics — the cross-destination topic index. Every
// tile aggregates guides across all wiki-enabled spaces (GET /wiki/topics).
import type { PageServerLoad } from './$types';
import { apiContext, apiGetEnvelope } from '#lib/server/api.js';
import type { WikiTopicRow } from '#lib/components/wiki/wikiHub.js';

export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);
	const topicsRes = await apiGetEnvelope<WikiTopicRow[]>(ctx, '/wiki/topics').catch(() => null);
	return {
		topics: topicsRes?.data ?? [],
		loadError: topicsRes === null
	};
};
