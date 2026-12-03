import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet, ApiError } from '#lib/server/api.js';
import { hasPerm } from '#lib/server/auth.js';
import type { DealPartner } from '#lib/types/index.js';

/**
 * Partner landing page at /deal/{provider} — public, SSR, indexable. Shows
 * the affiliate provider profile and its active deals.
 *
 * Ref: japaconnect-engineering/sections/55-coupons-external-affiliates.md (Deal Pages)
 */
export const load: PageServerLoad = async (event) => {
	const { features } = await event.parent();
	if (!features?.['feature.products.deals']) {
		throw error(404, { code: 'feature_disabled', message: 'Deals are not available' });
	}
	const ctx = apiContext(event);
	try {
		const partner = await apiGet<DealPartner>(ctx, `/deals/partners/${event.params.provider}`);
		return {
			partner,
			// Staff gate for the inline provider edit form (§55).
			canManageProviders: hasPerm(
				event.locals.user?.permissions,
				'affiliate.providers.manage'
			)
		};
	} catch (err) {
		if (err instanceof ApiError && err.status === 404) {
			throw error(404, { code: 'not_found', message: 'Partner not found' });
		}
		throw err;
	}
};
