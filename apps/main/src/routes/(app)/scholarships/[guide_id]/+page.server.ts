import { error, redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet } from '#lib/server/api.js';
import type { Scholarship } from '#lib/types/index.js';

/**
 * Legacy guide-keyed detail URL — permanently redirects to the canonical
 * /scholarship/[slug] page. The backend endpoint resolves the polymorphic
 * key (projection id or guide id) and always carries the projection slug.
 *
 * Ref: japaconnect-engineering/sections/73-scholarship-finder.md
 */
export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);
	const key = event.params.guide_id;

	const scholarship = await apiGet<Scholarship>(ctx, `/scholarships/${key}`).catch(() => null);

	if (!scholarship) {
		throw error(404, { code: 'scholarship_not_found', message: 'Scholarship not found' });
	}

	if (scholarship.slug) {
		throw redirect(301, `/scholarship/${scholarship.slug}`);
	}

	// Defensive: rows without a slug should not exist (NOT NULL + UNIQUE
	// since migration 000906) — fall back to the id-keyed canonical path.
	throw redirect(301, `/scholarship/${scholarship.id}`);
};
