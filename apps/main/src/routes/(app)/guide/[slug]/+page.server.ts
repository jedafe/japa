import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { loadContentArticle } from '#lib/server/content-article.js';
import { contentHref } from '#lib/utils/contentLink.js';
import { apiContext, apiGet, apiList, ApiError } from '#lib/server/api.js';
import { DOC_TYPES } from '#lib/attestation/steps.js';
import type { AttestationPathwayWithAi, CredentialPathway, EcaGuide, GeoCountry, Scholarship } from '#lib/types/index.js';

/**
 * Guide single page at /guide/{slug} — the canonical detail route for
 * content_type 'guide' (§14, ADR-058 route families). Shares the generic
 * content loader; a non-guide slug under /guide is redirected to its own
 * canonical route.
 *
 * §73 integration: when the guide is also a scholarship (its content id is
 * the scholarship guide_id), load the matching Scholarship so the page can
 * render a "View Scholarship" CTA.
 */
export const load: PageServerLoad = async (event) => {
	const data = await loadContentArticle(event);

	if (data.article.content_type !== 'guide') {
		throw redirect(301, `${contentHref(data.article)}${event.url.search}`);
	}

	const ctx = apiContext(event);
	let scholarship: { guide_id: string; slug: string; title: string } | null = null;
	try {
		const res = await apiGet<Scholarship>(ctx, `/scholarships/${data.article.id}`);
		scholarship = {
			guide_id: res.guide_id,
			slug: res.slug,
			title: res.title
		};
	} catch (err) {
		// 404 simply means this guide is not also in the scholarship finder.
		if (!(err instanceof ApiError && err.status === 404)) {
			// Degrade silently — the guide page should still render.
		}
	}

	// §97 attestation integration — when the guide is in the attestation
	// category, resolve its geo_countries field values (geo codes) into
	// country names server-side so the details card and CTA text are
	// human-readable in SSR output (matters for SEO — crawlers see names,
	// not "NG"), and build the cross-link href into the interactive tool.
	// An optional pathway_id is validated against the public endpoint so a
	// stale/deleted pathway falls back to the corridor-filtered tool
	// landing instead of a 404.
	const isAttestationGuide =
		data.article.content_type === 'guide' && data.article.guide_category === 'attestation';
	const fv = (data.article.field_values ?? {}) as Record<string, unknown>;
	const uuidRe = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
	const corridorHref = (): string => {
		const q = new URLSearchParams();
		if (typeof fv.destination_country === 'string' && fv.destination_country.trim()) {
			q.set('dest_geo', fv.destination_country.trim().toUpperCase());
		}
		if (typeof fv.issuing_country === 'string' && fv.issuing_country.trim()) {
			q.set('issuing_geo', fv.issuing_country.trim().toUpperCase());
		}
		if (
			typeof fv.document_type === 'string' &&
			(DOC_TYPES as readonly { value: string }[]).some((d) => d.value === fv.document_type)
		) {
			q.set('doc_type', fv.document_type);
		}
		const s = q.toString();
		return `/tools/attestation-guide${s ? `?${s}` : ''}`;
	};

	let geoCountries: GeoCountry[] = [];
	let attestationToolHref: string | null = null;
	let attestationPathway: AttestationPathwayWithAi | null = null;
	let ecaToolHref: string | null = null;
	let ecaGuideItem: EcaGuide | null = null;
	let credentialPathwayItem: CredentialPathway | null = null;
	let credentialToolHref: string | null = null;
	let housingToolHref: string | null = null;
	const guideCategory = data.article.guide_category;
	const needsGeo =
		guideCategory === 'attestation' ||
		guideCategory === 'eca' ||
		guideCategory === 'credential' ||
		guideCategory === 'accommodation';
	const { features } = await event.parent();
	if (needsGeo) {
		geoCountries = await apiList<GeoCountry>(ctx, '/geo/countries')
			.then((r) => r.items)
			.catch(() => [] as GeoCountry[]);
	}

	// geo code → space id — the tool landings take ?dest=<space id> while
	// editorial field_values store geo_countries codes (§97 pattern).
	const spaceIdOf = (geo: unknown) =>
		typeof geo === 'string' && geo.trim()
			? (geoCountries.find((c) => c.geo_code?.toUpperCase() === geo.trim().toUpperCase())?.id ?? null)
			: null;

	if (isAttestationGuide) {
		if (features['attestation_guide.enabled']) {
			const pid = typeof fv.pathway_id === 'string' ? fv.pathway_id.trim() : '';
			let linked = false;
			if (uuidRe.test(pid)) {
				try {
					attestationPathway = await apiGet<AttestationPathwayWithAi>(ctx, `/attestation/${pid}`);
					attestationToolHref = `/tools/attestation-guide/${pid}`;
					linked = true;
				} catch {
					// Stale/unpublished pathway id — fall through to resolution.
				}
			}
			// Auto-resolution: the document_type + issuing/destination country
			// combination is the pathway's natural key, so a guide links to its
			// pathway without anyone filling pathway_id manually. A single
			// unambiguous match deep-links straight to the pathway; anything
			// else falls back to the corridor-filtered tool landing.
			if (!linked) {
				const docType =
					typeof fv.document_type === 'string' &&
					(DOC_TYPES as readonly { value: string }[]).some(
						(d) => d.value === fv.document_type
					)
						? fv.document_type
						: '';
				const destId = spaceIdOf(fv.destination_country);
				const issId = spaceIdOf(fv.issuing_country);
				if (docType && destId && issId) {
					try {
						const qs = new URLSearchParams({
							dest: destId,
							issuing: issId,
							doc_type: docType,
							page_size: '2'
						});
						const res = await apiList<AttestationPathwayWithAi>(
							ctx,
							`/attestation?${qs}`
						);
						if (res.items.length === 1) {
							attestationPathway = res.items[0];
							attestationToolHref = `/tools/attestation-guide/${res.items[0].id}`;
							linked = true;
						}
					} catch {
						// Lookup failure — fall back to the corridor link.
					}
				}
			}
			if (!linked) attestationToolHref = corridorHref();
		}
	}

	// §109 — eca-category guides deep-link into the ECA tool on its natural
	// key (destination × provider slug × purpose). The landing accepts
	// ?dest=<space id>&provider=<slug>&purpose=<enum>, so no extra fetch is
	// needed beyond the geo code → space id resolution.
	if (guideCategory === 'eca' && features['eca_guide.enabled']) {
		const q = new URLSearchParams();
		const destId = spaceIdOf(fv.destination_country);
		if (destId) q.set('dest', destId);
		if (typeof fv.provider === 'string' && fv.provider.trim()) {
			q.set('provider', fv.provider.trim().toLowerCase());
		}
		if (
			typeof fv.purpose === 'string' &&
			[
				'immigration',
				'study',
				'scholarship',
				'employment',
				'professional_licensure',
				'professional_membership',
				'pension_recognition'
			].includes(fv.purpose)
		) {
			q.set('purpose', fv.purpose);
		}
		const s = q.toString();
		if (s) ecaToolHref = `/tools/eca-guide${s ? `?${s}` : ''}`;

		// Resolve the tool item itself so the editorial page can project its
		// effective CFV-overlaid values (§109 CFV/surface integration — the
		// same projection contract as the attestation branch). An explicit
		// guide_id wins; otherwise the provider × destination × purpose
		// natural key resolves a single unambiguous published row.
		const gid = typeof fv.guide_id === 'string' ? fv.guide_id.trim() : '';
		if (uuidRe.test(gid)) {
			try {
				const detail = await apiGet<{ guide: EcaGuide }>(ctx, `/eca/guides/${gid}`);
				ecaGuideItem = detail.guide;
			} catch {
				// Stale/unpublished guide id — fall through to resolution.
			}
		}
		if (!ecaGuideItem) {
			const destId2 = spaceIdOf(fv.destination_country);
			const provider =
				typeof fv.provider === 'string' && fv.provider.trim()
					? fv.provider.trim().toLowerCase()
					: '';
			const purpose = typeof fv.purpose === 'string' ? fv.purpose : '';
			if (destId2 && provider && purpose) {
				try {
					const qs = new URLSearchParams({ dest: destId2, provider, purpose });
					const res = await apiList<EcaGuide>(ctx, `/eca/guides?${qs}`);
					if (res.items.length === 1) {
						ecaGuideItem = res.items[0];
					}
				} catch {
					// Lookup failure — the editorial page renders without the projection.
				}
			}
		}
		if (ecaGuideItem) ecaToolHref = `/tools/eca-guide/${ecaGuideItem.id}`;
	}

	// §94 — credential-category guides deep-link into the credential checker
	// on its natural key (profession × issuing × destination). The tool's
	// ?profession= filter takes the profession id while field_values stores
	// the slug, so resolve it against the public professions list.
	if (guideCategory === 'credential' && features['credential_checker.enabled']) {
		const q = new URLSearchParams();
		const destId = spaceIdOf(fv.destination_country);
		const issId = spaceIdOf(fv.issuing_country);
		if (destId) q.set('dest', destId);
		if (issId) q.set('issuing', issId);
		const profSlug = typeof fv.profession === 'string' ? fv.profession.trim().toLowerCase() : '';
		if (profSlug) {
			try {
				const { items: professions } = await apiList<{ id: string; slug: string }>(
					ctx,
					'/credentials/professions'
				);
				const prof = professions.find((p) => p.slug?.toLowerCase() === profSlug);
				if (prof) q.set('profession', prof.id);
			} catch {
				// Lookup failure — land on the corridor-filtered tool page.
			}
		}
		const s = q.toString();
		if (s) credentialToolHref = `/tools/credential-checker${s ? `?${s}` : ''}`;

		// Resolve the tool item itself so the editorial page can project its
		// effective CFV-overlaid values (§94 CFV/surface integration — the
		// same projection contract as the attestation/eca branches). An
		// explicit pathway_id wins; otherwise the profession × issuing ×
		// destination natural key resolves a single unambiguous published row.
		const cpid = typeof fv.pathway_id === 'string' ? fv.pathway_id.trim() : '';
		if (uuidRe.test(cpid)) {
			try {
				const detail = await apiGet<{ pathway: CredentialPathway }>(
					ctx,
					`/credentials/${cpid}`
				);
				credentialPathwayItem = detail.pathway;
			} catch {
				// Stale/unpublished pathway id — fall through to resolution.
			}
		}
		if (!credentialPathwayItem) {
			const destId2 = spaceIdOf(fv.destination_country);
			const issId2 = spaceIdOf(fv.issuing_country);
			const profSlug2 = typeof fv.profession === 'string' ? fv.profession.trim().toLowerCase() : '';
			if (destId2 && issId2 && profSlug2) {
				try {
					const { items: professions } = await apiList<{ id: string; slug: string }>(
						ctx,
						'/credentials/professions'
					);
					const prof = professions.find((p) => p.slug?.toLowerCase() === profSlug2);
					if (prof) {
						const qs = new URLSearchParams({
							dest: destId2,
							issuing: issId2,
							profession: prof.id,
							page_size: '2'
						});
						const res = await apiList<CredentialPathway>(ctx, `/credentials?${qs}`);
						if (res.items.length === 1) {
							credentialPathwayItem = res.items[0];
						}
					}
				} catch {
					// Lookup failure — the editorial page renders without the projection.
				}
			}
		}
		if (credentialPathwayItem) credentialToolHref = `/tools/credential-checker/${credentialPathwayItem.id}`;
	}

	// §96 — accommodation-category guides deep-link into the housing tool on
	// its natural key (destination geo code + city + accommodation_type).
	// An explicit guide_id deep-links to the tool detail when the row
	// resolves (validated against the public endpoint); otherwise a single
	// natural-key match deep-links, and anything else lands on the
	// dest+type-filtered tool landing.
	if (guideCategory === 'accommodation' && features['housing_guide.enabled']) {
		const guid = typeof fv.guide_id === 'string' ? fv.guide_id.trim() : '';
		let linked = false;
		if (uuidRe.test(guid)) {
			try {
				await apiGet(ctx, `/housing-guide/${guid}`);
				housingToolHref = `/tools/housing-guide/${guid}`;
				linked = true;
			} catch {
				// Stale/unpublished guide id — fall through to resolution.
			}
		}
		if (!linked) {
			const destId = spaceIdOf(fv.destination_country);
			const accomType =
				typeof fv.accommodation_type === 'string' ? fv.accommodation_type.trim().toLowerCase() : '';
			const cityName = typeof fv.city === 'string' ? fv.city.trim() : '';
			if (destId) {
				try {
					const qs = new URLSearchParams({ dest: destId, page_size: '50' });
					if (accomType) qs.set('type', accomType);
					const res = await apiList<{ id: string; city_space_name?: string | null }>(
						ctx,
						`/housing-guide?${qs}`
					);
					const matches = res.items.filter(
						(g) => (g.city_space_name ?? '').toLowerCase() === cityName.toLowerCase()
					);
					if (matches.length === 1) {
						housingToolHref = `/tools/housing-guide/${matches[0].id}`;
						linked = true;
					}
				} catch {
					// Lookup failure — land on the corridor-filtered tool page.
				}
				if (!linked) {
					const q = new URLSearchParams({ dest: destId });
					if (accomType) q.set('type', accomType);
					housingToolHref = `/tools/housing-guide?${q}`;
				}
			}
		}
	}

	// The guide is the editorial projection of the same logical item. When a
	// single pathway resolved, project its effective CFV-overlaid field values
	// into the article copy used for rendering. The article row itself is not
	// mutated; the interactive tool remains the write/lifecycle surface.
	let article = data.article;
	if (attestationPathway) {
		const projectedFieldValues: Record<string, unknown> = {
			...fv,
			...((attestationPathway.field_values ?? {}) as Record<string, unknown>)
		};
		if (Array.isArray(attestationPathway.pathway_steps)) {
			projectedFieldValues.pathway_steps = attestationPathway.pathway_steps;
		}
		// Typed identity/lifecycle values remain authoritative even if a CFV row
		// carries the same schema keys. Keep the editorially resolved corridor and
		// link values intact, and project typed operational values under the
		// editorial schema keys used by the details card.
		for (const key of ['document_type', 'issuing_country', 'destination_country', 'pathway_id'] as const) {
			if (fv[key] != null) projectedFieldValues[key] = fv[key];
		}
		projectedFieldValues.apostille_required = attestationPathway.apostille_required;
		if (attestationPathway.community_last_verified) {
			projectedFieldValues.last_verified = attestationPathway.community_last_verified;
		}
		article = { ...article, field_values: projectedFieldValues };
	}

	if (ecaGuideItem) {
		const projectedFieldValues: Record<string, unknown> = {
			...fv,
			...((ecaGuideItem.field_values ?? {}) as Record<string, unknown>)
		};
		if (Array.isArray(ecaGuideItem.pathway_steps)) {
			projectedFieldValues.pathway_steps = ecaGuideItem.pathway_steps;
		}
		// Typed identity/lifecycle values remain authoritative even if a CFV row
		// carries the same schema keys — keep the editorially resolved natural-key
		// and link values intact.
		for (const key of ['provider', 'destination_country', 'purpose', 'guide_id'] as const) {
			if (fv[key] != null) projectedFieldValues[key] = fv[key];
		}
		if (ecaGuideItem.fee_estimate) projectedFieldValues.fee_estimate = ecaGuideItem.fee_estimate;
		if (ecaGuideItem.timeline_estimate) {
			projectedFieldValues.timeline_estimate = ecaGuideItem.timeline_estimate;
		}
		article = { ...article, field_values: projectedFieldValues };
	}

	if (credentialPathwayItem) {
		const projectedFieldValues: Record<string, unknown> = {
			...fv,
			...((credentialPathwayItem.field_values ?? {}) as Record<string, unknown>)
		};
		if (Array.isArray(credentialPathwayItem.pathway_steps)) {
			projectedFieldValues.pathway_steps = credentialPathwayItem.pathway_steps;
		}
		// Typed identity/lifecycle values remain authoritative even if a CFV row
		// carries the same schema keys — keep the editorially resolved natural-key
		// and link values intact.
		for (const key of ['profession', 'issuing_country', 'destination_country', 'pathway_id'] as const) {
			if (fv[key] != null) projectedFieldValues[key] = fv[key];
		}
		if (credentialPathwayItem.timeline_estimate) {
			projectedFieldValues.timeline_estimate = credentialPathwayItem.timeline_estimate;
		}
		if (credentialPathwayItem.cost_estimate_usd) {
			projectedFieldValues.cost_estimate_usd = credentialPathwayItem.cost_estimate_usd;
		}
		article = { ...article, field_values: projectedFieldValues };
	}

	return {
		...data,
		article,
		scholarship,
		geoCountries,
		attestationPathway,
		attestationToolHref,
		ecaToolHref,
		credentialToolHref,
		housingToolHref,
		ecaGuideItem,
		credentialPathwayItem
	};
};
