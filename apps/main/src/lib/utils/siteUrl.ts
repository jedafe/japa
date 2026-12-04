/**
 * Canonical site origin (Section 26). The backend injects its configured
 * public site origin (JC_SITE_URL) into the public settings payload as
 * `general.site_url` — the same origin emails, JSON-LD, and federation use.
 * Canonicalization signals (<link rel="canonical">, og:url, breadcrumb
 * JSON-LD URLs) must be stable across host aliases: when the setting is
 * present it wins over the request origin; otherwise the request origin is
 * the development fallback.
 *
 * Pure helper — pass siteSettings in so it works in SSR, server loads, and
 * components alike (same pattern as geoMarkets.ts).
 */

export type SiteSettingsLike = Record<string, unknown> | undefined | null;

/** Stable canonical origin for the platform, falling back to the request origin. */
export function canonicalOrigin(settings: SiteSettingsLike, fallbackOrigin: string): string {
	const raw = settings?.['general.site_url'];
	if (typeof raw === 'string' && /^https?:\/\//.test(raw)) {
		return raw.replace(/\/+$/, '');
	}
	return fallbackOrigin.replace(/\/+$/, '');
}
