import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet } from '#lib/server/api.js';
import type { EcaGuideDetail } from '#lib/types/index.js';

/**
 * ECA guide detail page — the deep-link target of the editorial guide CTA
 * (conventions/guide-tool-binding.md — tool_path /tools/eca-guide/{id}).
 *
 * API: GET /eca/guides/:id — guide detail + community updates (public).
 *
 * Ref: japaconnect-engineering/sections/109-eca-guide.md, ADR-042 (flag → 404).
 */
export const load: PageServerLoad = async (event) => {
	const { features } = await event.parent();
	if (!features['eca_guide.enabled']) {
		throw error(404, { code: 'feature_disabled', message: 'ECA Evaluation Guide is not available' });
	}

	const ctx = apiContext(event);
	const authed = !!event.locals.user;

	let detail: EcaGuideDetail | null = null;
	try {
		detail = await apiGet<EcaGuideDetail>(ctx, `/eca/guides/${event.params.id}`);
	} catch {
		detail = null;
	}

	if (!detail) {
		throw error(404, { code: 'eca_guide_not_found', message: 'ECA guide not found' });
	}

	return { detail, authed };
};
