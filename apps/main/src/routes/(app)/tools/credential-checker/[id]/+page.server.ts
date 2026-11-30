import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet } from '#lib/server/api.js';
import type { CredentialPathwayDetail } from '#lib/types/index.js';

/**
 * Credential pathway detail page — the deep-link target of the editorial
 * guide CTA (conventions/guide-tool-binding.md — tool_path
 * /tools/credential-checker/{id}).
 *
 * API: GET /credentials/:id — { pathway, notes } (public).
 *
 * Ref: japaconnect-engineering/sections/94-credential-checker.md, ADR-042 (flag → 404).
 */
export const load: PageServerLoad = async (event) => {
	const { features } = await event.parent();
	if (!features['credential_checker.enabled']) {
		throw error(404, { code: 'feature_disabled', message: 'Credential Checker is not available' });
	}

	const ctx = apiContext(event);
	const authed = !!event.locals.user;

	// /credentials/{id} returns { pathway, notes } — non-standard envelope.
	let detail: CredentialPathwayDetail | null = null;
	try {
		detail = await apiGet<CredentialPathwayDetail>(ctx, `/credentials/${event.params.id}`);
	} catch {
		detail = null;
	}

	if (!detail?.pathway) {
		throw error(404, { code: 'credential_pathway_not_found', message: 'Credential pathway not found' });
	}

	return { detail, authed };
};
