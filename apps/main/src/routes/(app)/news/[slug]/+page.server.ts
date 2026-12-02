import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { loadContentArticle } from '#lib/server/content-article.js';
import { contentHref } from '#lib/utils/contentLink.js';

/**
 * News single page at /news/{slug} — the canonical detail route for
 * content_type 'news' (§14 news route family, ADR-058 route families).
 * Shares the generic content loader; a non-news slug under /news is
 * redirected to its own canonical route.
 */
export const load: PageServerLoad = async (event) => {
	const data = await loadContentArticle(event);

	if (data.article.content_type !== 'news') {
		throw redirect(301, `${contentHref(data.article)}${event.url.search}`);
	}

	return data;
};
