import { redirect, error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiList, apiGet } from '#lib/server/api.js';
import type { SavedScholarship } from '#lib/types/index.js';
import { defaultReminderDays } from '#lib/scholarships/defaultReminder.js';

/**
 * Saved Scholarships tracker — Section 73, ADR-073.
 * Shows all scholarships the authenticated user has saved, with their
 * application status, notes, and reminder configuration.
 *
 * Anonymous users are redirected to the login page.
 *
 * API: GET /scholarships/saved — user's saved list (auth only).
 *      GET /scholarships/statuses — canonical status options.
 *
 * Ref: japaconnect-engineering/sections/73-scholarship-finder.md
 */
export const load: PageServerLoad = async (event) => {
	const { features } = await event.parent();
	if (!features['scholarship_finder.enabled']) {
		throw error(404, { code: 'feature_disabled', message: 'Scholarship Finder is not available' });
	}

	if (!event.locals.user) {
		throw redirect(302, '/login?redirect=/scholarships/saved');
	}

	const ctx = apiContext(event);

	// Optional status filter (?status=saved|researching|applied|...) — the
	// backend filters the tracker list server-side. The set of valid values
	// comes from GET /scholarships/statuses below.
	const statusFilter = event.url.searchParams.get('status') ?? '';

	// Server-side pagination (?page=, 1-based). The backend resolves legacy
	// `page` into the row offset and echoes meta.total for the controls.
	const pageSize = 25;
	const rawPage = parseInt(event.url.searchParams.get('page') ?? '1', 10);
	const currentPage = Number.isFinite(rawPage) && rawPage > 0 ? rawPage : 1;

	const [savedResult, statuses] = await Promise.all([
		apiList<SavedScholarship>(
			ctx,
			`/scholarships/saved?page_size=${pageSize}&page=${currentPage}${statusFilter ? `&status=${encodeURIComponent(statusFilter)}` : ''}`
		).catch(() => ({ items: [] as SavedScholarship[], meta: undefined })),
		apiGet<{ value: string; label: string }[]>(ctx, '/scholarships/statuses').catch(
			() => [] as { value: string; label: string }[]
		)
	]);

	return {
		saved: savedResult.items,
		statuses,
		statusFilter,
		total: savedResult.meta?.total ?? savedResult.items.length,
		currentPage,
		pageSize,
		defaultReminderDays: defaultReminderDays(event.locals.siteSettings)
	};
};
