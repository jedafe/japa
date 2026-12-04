import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { loadContentArticle } from '#lib/server/content-article.js';
import { contentHref } from '#lib/utils/contentLink.js';

/**
 * Product review single page at /review/{slug} — canonical detail route for
 * content_type 'review' (§14 review amendment, ADR-058 route families).
 */
export const load: PageServerLoad = async (event) => {
	const data = await loadContentArticle(event);

	if (data.article.content_type !== 'review') {
		throw redirect(301, `${contentHref(data.article)}${event.url.search}`);
	}

	return data;
};
