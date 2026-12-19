import type { PageServerLoad, Actions } from './$types';
import { apiContext, apiDelete, ApiError } from '#lib/server/api.js';

/**
 * Newsletter unsubscribe page at /unsubscribe (Section 62, ADR-082).
 * Public page accessed via the unsubscribe link in email headers (List-Unsubscribe).
 * Accepts ?token= or ?email= query params and performs a one-click unsubscribe.
 *
 * Ref: japaconnect-engineering/sections/62-newsletter.md
 */
export const load: PageServerLoad = async (event) => {
	const token = event.url.searchParams.get('token') ?? '';
	const email = event.url.searchParams.get('email') ?? '';
	return { token, email, authed: !!event.locals.user };
};

export const actions: Actions = {
	unsubscribe: async (event) => {
		const ctx = apiContext(event);
		const form = await event.request.formData();
		const token = (form.get('token') as string | null)?.trim() ?? '';
		const email = (form.get('email') as string | null)?.trim() ?? '';

		const params = new URLSearchParams();
		if (token) params.set('token', token);
		else if (email) params.set('email', email);
		else return { error: 'missing_param' };

		try {
			// Scope-aware redemption (migration 001356): the API reports which
			// stream actually stopped so the confirmation copy is truthful —
			// a digest one-click must not claim all email stopped.
			const result = await apiDelete<{ scope?: string; fully_unsubscribed?: boolean }>(
				ctx,
				`/newsletter/unsubscribe?${params.toString()}`
			);
			return { ok: true, scope: result?.scope ?? 'all', fullyUnsubscribed: result?.fully_unsubscribed ?? true };
		} catch (err) {
			if (err instanceof ApiError) {
				return { error: err.code };
			}
			return { error: 'network_error' };
		}
	}
};
