import type { Handle } from '@sveltejs/kit/hooks';
import { redirect } from '@sveltejs/kit';
import { building } from '$app/env';
import { JC_ENV, PUBLIC_JC_ENV } from '$app/env/private';
import { apiContext, apiGet, ApiError } from '#lib/server/api.js';
import { tryRefreshSession, clearSessionCookies, SESSION_COOKIE, REFRESH_COOKIE } from '#lib/server/auth.js';
import { buildThemeOverrides } from '@japaconnect/ui/theme';
import { isRtl } from '#lib/i18n/rtl.js';

/**
 * In-process cache for GET /site/settings/public (same pattern as the main
 * app's hooks). Appearance/theme settings are global and change rarely, so
 * a 30s TTL avoids a serial backend round-trip on every request while still
 * applying admin changes quickly. Keyed by request host; stale entries are
 * served on fetch failure; misses are not cached.
 * Ref: conventions/system-settings-catalog.md
 */
const SETTINGS_TTL_MS = 30_000;
const settingsCache = new Map<string, { value: Record<string, unknown>; expiresAt: number }>();
import type { SessionUser } from '#lib/types/index.js';

/**
 * Japa Academy — the single learning surface (ADR-063 consolidation).
 * The former dual-shell (Learn vs University) has been unified: the app
 * always renders the Japa Academy shell with the creator-economy
 * marketplace. The canonical host is configured via the
 * `academy.subdomain` and `academy.custom_domain` system_settings
 * (ADR-063 §2); the edge/proxy routes the configured host to this app
 * and the backend uses the hostname for host-based routing. The
 * academy.japa.to host redirects to the configured academy host
 * (handled by the edge/proxy).
 * Ref: japaconnect-engineering/conventions/system-settings-catalog.md
 */

/** ADR-056 frontend-edge redirect resolution (see the main app hook for the
 * full rationale). Browser navigations never traverse API-host middleware. */
interface RedirectResolution { target_url: string | null; http_status: number | null }
const redirectCache = new Map<string, { value: RedirectResolution; expiresAt: number }>();
const STATIC_OR_INFRA_PATH = /^\/(?:api(?:\/|$)|_app(?:\/|$)|\.well-known(?:\/|$)|sitemap[^/]*\.xml$|robots\.txt$|favicon\.)/;
function appendOriginalQuery(target: string, search: string): string {
	return search ? target + (target.includes('?') ? '&' : '?') + search.slice(1) : target;
}
async function resolveBrowserRedirect(event: Parameters<Handle>[0]['event'], lookupPath: string): Promise<RedirectResolution | null> {
	const key = `${event.locals.requestHost}|${lookupPath}`;
	const now = Date.now();
	const cached = redirectCache.get(key);
	if (cached && cached.expiresAt > now) return cached.value;
	try {
		const value = await apiGet<RedirectResolution>(apiContext(event), `/redirects/resolve?path=${encodeURIComponent(lookupPath)}`) ?? { target_url: null, http_status: null };
		if (redirectCache.size >= 5000) redirectCache.clear();
		redirectCache.set(key, { value, expiresAt: now + (value.target_url ? 15 * 60_000 : 60_000) });
		return value;
	} catch {
		return null;
	}
}
async function throwBrowserRedirect(event: Parameters<Handle>[0]['event'], enabledLanguages: string[], pathLocale: string | null): Promise<void> {
	if (building || (event.request.method !== 'GET' && event.request.method !== 'HEAD') || STATIC_OR_INFRA_PATH.test(event.url.pathname)) return;
	const originalPath = event.url.pathname;
	const lowerPath = originalPath.toLowerCase();
	if (lowerPath !== originalPath) throw redirect(301, appendOriginalQuery(lowerPath, event.url.search));
	let lookupPath = originalPath;
	let localePrefix = '';
	if (pathLocale && enabledLanguages.includes(pathLocale)) localePrefix = `/${pathLocale}`;
	let resolved = await resolveBrowserRedirect(event, lookupPath);
	let strippedLocaleLookup = false;
	if (!resolved?.target_url && localePrefix) {
		lookupPath = originalPath.slice(localePrefix.length) || '/';
		resolved = await resolveBrowserRedirect(event, lookupPath);
		strippedLocaleLookup = true;
	}
	if (!resolved?.target_url || resolved.target_url === lookupPath) return;
	let target = resolved.target_url;
	if (strippedLocaleLookup && target.startsWith('/') && !target.startsWith('//') && !target.startsWith(`${localePrefix}/`)) target = localePrefix + target;
	if (target !== originalPath) {
		const status = resolved.http_status === 302 || resolved.http_status === 307 ? resolved.http_status : 301;
		throw redirect(status, appendOriginalQuery(target, event.url.search));
	}
}

// Environments that must never be indexed (fail-open: unset/unrecognized
// env is treated as indexable so misconfigured prod can't deindex itself).
const BLOCKS_INDEXING = new Set(['development', 'dev', 'staging', 'stage', 'test', 'preview', 'local']);

export const handle: Handle = async ({ event, resolve }) => {
	// Hostname excludes the port; forwarded to the backend for host-based routing.
	event.locals.requestHost = event.url.hostname;
	event.locals.token = event.cookies.get(SESSION_COOKIE) ?? null;

	// Detect locale prefix in the URL path (e.g. /fr/tracks → 'fr').
	// Ref: §18 (i18n language packs), ADR-013.
	const localePrefixMatch = event.url.pathname.match(/^\/([a-z]{2})(?=\/|$)/);
	const pathLocale = localePrefixMatch?.[1] ?? null;

	// Fetch public site settings once per request, shared between theme
	// and locale resolution. Ref: conventions/system-settings-catalog.md
	const themeCookie = event.cookies.get('jc_theme');
	const localeCookie = event.cookies.get('jc_locale');
	// Always fetch: admin appearance overrides (appearance.*) are compiled into
	// %jc.themevars% on every response, so settings are needed on all requests.
	const needSettings = true;

	let siteSettings: Record<string, unknown> = {};
	if (needSettings && !building) {
		const host = event.url.host;
		const cached = settingsCache.get(host);
		const now = Date.now();
		if (cached && cached.expiresAt > now) {
			siteSettings = cached.value;
		} else {
			try {
				siteSettings = await apiGet<Record<string, unknown>>(apiContext(event), '/site/settings/public') ?? {};
				settingsCache.set(host, { value: siteSettings, expiresAt: now + SETTINGS_TTL_MS });
			} catch {
				siteSettings = cached?.value ?? {};
			}
		}
	}

	// Theme: prefer cookie, then appearance.dark_mode_default, then 'light'.
	// 'system' is a valid selection — the SSR markup can't know the OS
	// preference, so resolvedTheme falls back to dark_mode_default and the
	// client theme store corrects data-theme after hydration.
	event.locals.theme =
		themeCookie === 'dark' || themeCookie === 'light' || themeCookie === 'system'
		? themeCookie
			: siteSettings['appearance.dark_mode_default'] === true
				? 'dark'
				: 'light';
	event.locals.resolvedTheme =
		event.locals.theme === 'system'
			? siteSettings['appearance.dark_mode_default'] === true
				? 'dark'
				: 'light'
		: event.locals.theme;

	// Locale resolution: URL prefix > cookie > i18n.default_language > 'en'.
	// Valid prefix → set cookie + rewrite URL so SvelteKit routes to the
	// unprefixed page tree. Browser URL stays /fr/tracks; page renders French.
	// Ref: §18, conventions/system-settings-catalog.md (i18n.enabled_languages)
	const enabledLanguages = (siteSettings['i18n.enabled_languages'] as string | undefined ?? 'en,fr').split(',').map((l) => l.trim()).filter(Boolean);

	await throwBrowserRedirect(event, enabledLanguages, pathLocale);

	if (pathLocale && enabledLanguages.includes(pathLocale)) {
		event.locals.locale = pathLocale;
		event.cookies.set('jc_locale', pathLocale, {
			path: '/',
			maxAge: 60 * 60 * 24 * 365,
			httpOnly: false,
			sameSite: 'lax'
		});
		event.url.pathname = event.url.pathname.slice(3) || '/';
	} else if (localeCookie && enabledLanguages.includes(localeCookie)) {
		event.locals.locale = localeCookie;
	} else {
		const defaultLang = siteSettings['i18n.default_language'] as string | undefined ?? 'en';
		event.locals.locale = enabledLanguages.includes(defaultLang) ? defaultLang : 'en';
	}
	event.locals.user = null;
	event.locals.siteSettings = siteSettings;

	// Resolve the session. The app is public: an absent or invalid token
	// simply means "guest" — never a redirect to login. Enrollment and progress
	// are CSR-only (ADR-060 SSR/CSR boundary).
	//
	// Silent refresh: jc_token's 15min TTL expires mid-session constantly.
	// When the access cookie is gone or stale, exchange the 30d jc_refresh for
	// a fresh pair server-side instead of forcing a login bounce (§02).
	if (!event.locals.token && !building) {
		await tryRefreshSession(event);
	}
	if (event.locals.token && !building) {
		try {
			event.locals.user = await apiGet<SessionUser>(apiContext(event), '/me');
		} catch (err) {
			if (err instanceof ApiError && (err.status === 401 || err.status === 403)) {
				if (await tryRefreshSession(event)) {
					try {
						event.locals.user = await apiGet<SessionUser>(apiContext(event), '/me');
					} catch {
						event.locals.user = null;
					}
				} else {
					// Stale credential with no valid refresh — drop both cookie
					// variants (host-only + shared domain) and continue as guest.
					clearSessionCookies(event);
					event.locals.token = null;
				}
			}
			// Any other failure (backend unreachable) also degrades to guest.
		}
	}

	// Fetch the double-submit CSRF token for authenticated users so server-side
	// mutations (form actions, apiPost/apiPatch/apiDelete) can attach the
	// X-CSRF-Token header. Also mirror the csrf_token cookie onto the browser
	// response so client-side CSR mutations (enrollment/progress — ADR-060) can
	// echo it back. The backend's Set-Cookie from the server-side /csrf fetch is
	// consumed by SvelteKit's server fetch and never reaches the browser, so we
	// set it explicitly here.
	// Ref: japa-bugs-hunters.md §5.2 (CSRF) — audit finding C1.
	event.locals.csrfToken = null;
	if (event.locals.token && !building) {
		try {
			const csrf = await apiGet<{ csrfToken: string }>(apiContext(event), '/csrf');
			event.locals.csrfToken = csrf?.csrfToken ?? null;
			if (event.locals.csrfToken) {
				event.cookies.set('csrf_token', event.locals.csrfToken, {
					path: '/',
					httpOnly: false,
					secure: true,
					sameSite: 'lax'
				});
			}
		} catch {
			event.locals.csrfToken = null;
		}
	}

	// §124 — PWA head tags: theme-color (pwa.theme_color → appearance
	// .primary_color) + iOS install meta. Admin-controlled name is
	// attribute-escaped; colors are hex-whitelist-validated.
	// Ref: .jeos/sections/124-progressive-web-app.md
	const pwaThemeColor = (() => {
		for (const v of [
			siteSettings['pwa.theme_color'],
			siteSettings['appearance.primary_color']
		]) {
			if (typeof v === 'string' && (/^#[0-9a-fA-F]{3,8}$/).test(v.trim())) return v.trim();
		}
		return '#3b49df';
	})();
	const pwaAppName = `${String(siteSettings['pwa.short_name'] || siteSettings['pwa.name'] || siteSettings['general.site_name'] || 'JapaConnect').replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;')} Academy`;
	// The admin-uploaded manifest icon doubles as the iOS home-screen icon —
	// bundled 180px default when unset.
	const pwaAppleIcon = String(siteSettings['pwa.icon_192'] || '/apple-touch-icon.png')
		.replace(/&/g, '&amp;')
		.replace(/"/g, '&quot;')
		.replace(/</g, '&lt;');
	const pwaMeta = [
		`<meta name="theme-color" content="${pwaThemeColor}" />`,
		`<meta name="mobile-web-app-capable" content="yes" />`,
		`<meta name="apple-mobile-web-app-capable" content="yes" />`,
		`<meta name="apple-mobile-web-app-status-bar-style" content="default" />`,
		`<meta name="apple-mobile-web-app-title" content="${pwaAppName}" />`,
		`<meta name="application-name" content="${pwaAppName}" />`,
		`<link rel="apple-touch-icon" href="${pwaAppleIcon}" />`
	].join('');

	const response = await resolve(event, {
		transformPageChunk: ({ html }) =>
			html
				.replace('%jc.pwa-meta%', () => pwaMeta)
				.replace('%jc.themevars%', () => buildThemeOverrides(siteSettings))
				.replace('%jc.theme%', () => event.locals.resolvedTheme)
				.replace(
					'lang="en"',
					() => `lang="${event.locals.locale}" dir="${isRtl(event.locals.locale ?? '') ? 'rtl' : 'ltr'}"`
				)
	});
	response.headers.set('X-Content-Type-Options', 'nosniff');
	response.headers.set('Referrer-Policy', 'strict-origin-when-cross-origin');
	response.headers.set('Permissions-Policy', 'camera=(), microphone=(), geolocation=(), payment=()');
	if (BLOCKS_INDEXING.has((PUBLIC_JC_ENV ?? JC_ENV ?? '').toLowerCase())) {
		response.headers.set('X-Robots-Tag', 'noindex');
	}
	if (response.headers.get('content-type')?.startsWith('text/html')) {
		response.headers.set('X-Accel-Buffering', 'no');
	}
	// §124 — personalized responses are never cacheable (service worker,
	// browser HTTP cache, or shared proxy). Endpoints that set their own
	// Cache-Control keep it.
	if (event.locals.user && !response.headers.has('cache-control')) {
		const ct = response.headers.get('content-type') ?? '';
		if (ct.startsWith('text/html') || ct.startsWith('application/json')) {
			response.headers.set('cache-control', 'private, no-store');
		}
	}
	return response;
};
