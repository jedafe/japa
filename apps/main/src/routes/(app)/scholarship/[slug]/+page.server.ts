import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet, apiList } from '#lib/server/api.js';
import type { Scholarship, SavedScholarship } from '#lib/types/index.js';
import { defaultReminderDays } from '#lib/scholarships/defaultReminder.js';

/**
 * Scholarship detail page — Section 73, ADR-073.
 * SSR loads the full scholarship guide and, for authenticated users, the
 * user's saved record and status options.
 *
 * API: GET /scholarships/:slug — full scholarship detail (slug is the canonical key).
 *      GET /scholarships/saved — user's saved list (auth only).
 *      GET /scholarships/statuses — canonical status options.
 *
 * Ref: japaconnect-engineering/sections/73-scholarship-finder.md
 */
export const load: PageServerLoad = async (event) => {
	const { features } = await event.parent();
	if (!features['scholarship_finder.enabled']) {
		throw error(404, { code: 'feature_disabled', message: 'Scholarship Finder is not available' });
	}

	const ctx = apiContext(event);
	const guideId = event.params.slug;

	// The detail fetch resolves the slug polymorphically first; the saved
	// lookup then keys off the canonical projection id it returns — the
	// tracker filter accepts ids, not slugs.
	const scholarship = await apiGet<Scholarship>(ctx, `/scholarships/${guideId}`).catch(() => null);

	if (!scholarship) {
		throw error(404, { code: 'scholarship_not_found', message: 'Scholarship not found' });
	}

	const [savedItem, statuses] = await Promise.all([
		event.locals.user
			? apiList<SavedScholarship>(
					ctx,
					`/scholarships/saved?guide_id=${encodeURIComponent(scholarship.id)}&page_size=1`
				)
					.then((r) => r.items[0] ?? null)
					.catch(() => null)
			: Promise.resolve(null),
		apiGet<{ value: string; label: string }[]>(ctx, '/scholarships/statuses').catch(
			() => [] as { value: string; label: string }[]
		)
	]);

	return {
		scholarship,
		savedItem,
		statuses,
		authed: !!event.locals.user,
		defaultReminderDays: defaultReminderDays(event.locals.siteSettings)
	};
};
