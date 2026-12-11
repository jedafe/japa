import { PRIVATE_API_BASE_URL } from '$app/env/private';
import { buildApiUrl } from '@japaconnect/api-url';
import { redirect, type RequestEvent } from '@sveltejs/kit';
import type { ApiErr, ApiOk, ListMeta } from '#lib/types/index.js';
import { REFRESH_COOKIE } from '#lib/server/cookieNames.js';

/** Server-only base URL for the Go backend (no /api/v1 suffix). */
export const API_BASE =
	process.env.PRIVATE_API_BASE_URL || PRIVATE_API_BASE_URL || 'http://localhost:8080';
export const API_V1 = `${API_BASE}/api/v1`;

/**
 * Surface identifier sent on every backend call (X-JC-Surface). The backend
 * resolves feature flags and geo rules per surface — the valid values are
 * defined in internal/features/eval.go (ValidSurface).
 */
export const JC_SURFACE = 'main';

/**
 * Per-request timeout (ms) for backend calls originating from the SSR server.
 * Without an explicit timeout a slow/stuck backend hangs the page indefinitely
 * and the swallowing catch blocks in hooks.server.ts hide the failure. 5s is
 * long enough to absorb a cold DB connection without making a degraded backend
 * feel like a hang. Tuned for the SSR critical path, not background work.
 */
const REQUEST_TIMEOUT_MS = 5000;

/** Typed transport error; carries the backend's status + error code. */
export class ApiError extends Error {
	constructor(
		public readonly status: number,
		public readonly code: string,
		message: string
	) {
		super(message);
		this.name = 'ApiError';
	}
}

export interface ApiContext {
	fetch: typeof fetch;
	token: string | null;
	/** Hostname with the port stripped — forwarded to the backend for host-based routing. */
	host: string;
	/**
	 * Best-guess client IP for cache keys and geo hints — resolved from
	 * CF-Connecting-IP / X-Forwarded-For / X-Real-IP / socket in that order.
	 * Authoritative resolution stays backend-side (internal/clientip, §37);
	 * this is never a security control.
	 */
	clientIP: string | null;
	/**
	 * Composed X-Forwarded-For chain: the inbound header verbatim plus the
	 * socket-observed client appended (RFC 7239). Forwarded verbatim so the
	 * backend's trusted-proxy walker sees every hop — synthesizing a single
	 * "real client" IP here would let direct clients smuggle spoofed
	 * CF-Connecting-IP values straight into sessions/audit/geo.
	 */
	forwardedFor: string | null;
	/** Inbound X-Real-IP, forwarded verbatim. */
	realIP: string | null;
	/** Inbound CF-Connecting-IP, forwarded verbatim. */
	cfConnectingIP: string | null;
	/** Inbound User-Agent — forwarded so the backend records the real device
	 * on sessions (login/device alerts) instead of the SSR runtime's. */
	userAgent: string | null;
	/**
	 * Double-submit CSRF token (Ref: §5.2). Attached as X-CSRF-Token on every
	 * non-GET request so the backend's csrf.Middleware accepts the mutation.
	 * Null for guests (no mutations) or when the token could not be fetched.
	 */
	csrfToken: string | null;
	/**
	 * Raw `jc_refresh` cookie value forwarded to the backend so endpoints like
	 * GET /me/sessions can identify the current session (JEOS §50). Null when
	 * the cookie is absent (guests, or sessions logged out elsewhere).
	 */
	refreshCookie: string | null;
	/**
	 * Raw `jc_journey_token` cookie value forwarded to the backend so guest
	 * journey context is available on SSR calls (ADR-064a / 2026-08-21).
	 */
	journeyCookie: string | null;
}

/** Build an ApiContext from a SvelteKit request event. */
export function apiContext(event: RequestEvent): ApiContext {
	// getClientAddress() throws (not null) when the runtime can't read the
	// socket address — dev-server restarts, exotic proxies. A null IP only
	// weakens IP-based backend heuristics; an unhandled throw 500s the load.
	let observed: string | null = null;
	try {
		observed = event.getClientAddress();
	} catch {
		observed = null;
	}

	const inHeaders = event.request.headers;
	const inXff = inHeaders.get('x-forwarded-for');
	const inXri = inHeaders.get('x-real-ip');
	const inCfIp = inHeaders.get('cf-connecting-ip');

	// Best-guess resolution — the CDN edge's origin header carries the real
	// client when the request transited Cloudflare; the socket peer is the
	// last resort (ADR-134 §5).
	const clientIP =
		inCfIp?.trim() || inXff?.split(',')[0]?.trim() || inXri?.trim() || observed;

	// Preserve the inbound forwarding trail verbatim and append the client
	// this server observed (RFC 7239) — the backend's trusted-proxy walker
	// needs every hop to distinguish CDN-transited requests from direct ones.
	const forwardedFor = [inXff?.trim(), observed].filter(Boolean).join(', ') || null;

	return {
		fetch: event.fetch,
		token: event.locals.token,
		host: event.locals.requestHost,
		clientIP,
		forwardedFor,
		realIP: inXri?.trim() || null,
		cfConnectingIP: inCfIp?.trim() || null,
		userAgent: inHeaders.get('user-agent'),
		csrfToken: event.locals.csrfToken ?? null,
		refreshCookie: event.cookies.get(REFRESH_COOKIE) ?? null,
		journeyCookie: event.cookies.get('jc_journey_token') ?? null
	};
}

/**
 * Verbatim client-forwarding headers for backend fetches made outside
 * apiContext (feed/well-known proxy endpoints). Spread into the request
 * headers: composed XFF chain (inbound value + observed client, RFC 7239),
 * X-Real-IP, CF-Connecting-IP, and User-Agent when present. The values are never
 * synthesized — the backend's trusted-proxy resolver (internal/clientip,
 * §37) decides their weight and the CDN-edge recovery can tell
 * CDN-transited traffic from direct hits.
 */
export function forwardingHeaders(
	event: Pick<RequestEvent, 'request' | 'getClientAddress'>
): Record<string, string> {
	let observed: string | null = null;
	try {
		observed = event.getClientAddress();
	} catch {
		observed = null;
	}

	const inXff = event.request.headers.get('x-forwarded-for');
	const inXri = event.request.headers.get('x-real-ip');
	const inCf = event.request.headers.get('cf-connecting-ip');

	const headers: Record<string, string> = {};
	const xff = [inXff?.trim(), observed].filter(Boolean).join(', ');
	if (xff) headers['x-forwarded-for'] = xff;
	if (inXri?.trim()) headers['x-real-ip'] = inXri.trim();
	if (inCf?.trim()) headers['cf-connecting-ip'] = inCf.trim();
	const ua = event.request.headers.get('user-agent');
	if (ua?.trim()) headers['user-agent'] = ua.trim();
	return headers;
}

/**
 * Short-TTL in-process cache for shared public GET catalogs. Endpoints like
 * GET /geo/countries, GET /site/settings/public, and GET /catalogs/* return
 * the same payload for every caller on a given host, yet are awaited
 * serially inside dozens of SSR loads — each round-trip adds backend
 * latency to TTFB. Caching them collapses those calls; the TTL bounds
 * staleness (60s for admin-editable settings, 5m for slow-moving catalogs).
 *
 * Safety: keyed by host+path so tenant-scoped responses never cross hosts.
 * Only GETs on the allowlist are cached — anything user-scoped (/me/*,
 * personalized feeds) or mutating bypasses entirely. In-flight requests
 * dedupe via singleflight so a burst of concurrent page loads issues one
 * backend call, not N.
 */
const PUBLIC_GET_CACHE: Array<[RegExp, number]> = [
	[/^\/geo\/countries(?:[/?]|$)/, 5 * 60_000],
	[/^\/geo\/states\/[^/]+\/cities/, 5 * 60_000],
	[/^\/site\/settings\/public/, 60_000],
	[/^\/space-types/, 5 * 60_000],
	[/^\/catalogs\//, 5 * 60_000],
	[/^\/i18n\//, 5 * 60_000],
	// Viewer-independent public profile data — the member profile page fans
	// out to ~45 calls per navigation, so a shared 60s cache collapses
	// repeat visits and concurrent viewers of the same profile. Anything
	// caller-scoped (follow status, followers/following is_following,
	// block/mute status, bookmarks) or possibly viewer-flagged (content,
	// replies, likes, spaces) stays uncached.
	[/^\/users\/[^/]+\/certificates(?:[/?]|$)/, 60_000],
	[/^\/users\/[^/]+\/badges(?:[/?]|$)/, 60_000],
	[/^\/users\/[^/]+\/japa-stage(?:[/?]|$)/, 60_000],
	[/^\/users\/[^/]+\/media(?:[/?]|$)/, 60_000],
	[/^\/u\/[^/]+\/videos(?:[/?]|$)/, 60_000],
	// /geo/me answers with pure GeoIP data (country/city/suggested spaces are
	// IP-derived, not session-derived) — response varies only by client IP,
	// so it is cached keyed by host+path+IP. 30m matches the backend's own
	// jc:visitor:ctx:ip cache TTL.
	[/^\/geo\/me(?:[/?]|$)/, 30 * 60_000],
	// Only /pages/{slug}?…geo=… URLs are cacheable: SSR loaders append the
	// resolved destination geo plus a `_src` source-country marker so the
	// path — and therefore the cache key — fully determines the geo context
	// the backend resolves literals with. Bare /pages/{slug} fetches never
	// match and stay uncached: keying a backend-GeoIP'd response by path
	// alone would leak one country's copy to another.
	[/^\/pages\/[a-z0-9-]+\?[^ ]*\bgeo=/i, 60_000]
];
// /geo/me responses depend on the caller's IP — the cache key must carry it.
const IP_KEYED_GET = /^\/geo\/me(?:[/?]|$)/;
// /pages/ payloads may also reflect member/journey origin context that a
// path-only key cannot capture — cache anonymous requests only.
const ANON_ONLY_GET = /^\/pages\//;
const PUBLIC_GET_CACHE_MAX = 500;
const publicGetCache = new Map<string, { expires: number; payload: unknown }>();
const publicGetInflight = new Map<string, Promise<ApiOk<unknown>>>();

function publicGetTtl(path: string): number {
	for (const [pattern, ttl] of PUBLIC_GET_CACHE) {
		if (pattern.test(path)) return ttl;
	}
	return 0;
}

/** Drop cached public GETs matching a prefix (e.g. after a known mutation). */
export function invalidatePublicGetCache(pathPrefix?: string): void {
	if (!pathPrefix) {
		publicGetCache.clear();
		return;
	}
	for (const key of publicGetCache.keys()) {
		if (key.includes(`|${pathPrefix}`)) publicGetCache.delete(key);
	}
}

async function request<T>(
	ctx: ApiContext,
	method: string,
	path: string,
	body?: unknown
): Promise<ApiOk<T>> {
	if (method === 'GET') {
		const ttl = publicGetTtl(path);
		const cacheable =
			ttl > 0 && !(ANON_ONLY_GET.test(path) && (ctx.token || ctx.journeyCookie));
		if (cacheable) {
			const key = IP_KEYED_GET.test(path)
				? `${ctx.host}|${path}|ip:${ctx.clientIP ?? ''}`
				: `${ctx.host}|${path}`;
			const hit = publicGetCache.get(key);
			if (hit && hit.expires > Date.now()) return hit.payload as ApiOk<T>;
			const pending = publicGetInflight.get(key);
			if (pending) return pending as Promise<ApiOk<T>>;
			const p = requestUncached<T>(ctx, method, path, body).then((payload) => {
				publicGetCache.set(key, { expires: Date.now() + ttl, payload });
				if (publicGetCache.size > PUBLIC_GET_CACHE_MAX) {
					const oldest = publicGetCache.keys().next().value;
					if (oldest) publicGetCache.delete(oldest);
				}
				return payload;
			});
			publicGetInflight.set(key, p as Promise<ApiOk<unknown>>);
			try {
				return await p;
			} finally {
				publicGetInflight.delete(key);
			}
		}
	}
	return requestUncached<T>(ctx, method, path, body);
}

async function requestUncached<T>(
	ctx: ApiContext,
	method: string,
	path: string,
	body?: unknown
): Promise<ApiOk<T>> {
	const headers: Record<string, string> = {
		'content-type': 'application/json',
		// Forward the host header to the backend for reverse-proxy correctness.
		// X-Forwarded-Host is the portable channel; Host is set too for direct-fetch environments.
		host: ctx.host,
		'x-forwarded-host': ctx.host,
		// Identify this surface for scoped feature-flag resolution.
		'x-jc-surface': JC_SURFACE
	};
	// Forward the real client trail so the backend's GeoIP middleware and
	// IP-based controls resolve the visitor's address, not this server's
	// (ADR-064 / §37). The headers are the inbound values verbatim — never
	// synthesized — so the backend's trusted-proxy model decides their
	// weight, and the real device reaches session/device tracking.
	if (ctx.forwardedFor) headers['x-forwarded-for'] = ctx.forwardedFor;
	if (ctx.realIP) headers['x-real-ip'] = ctx.realIP;
	if (ctx.cfConnectingIP) headers['cf-connecting-ip'] = ctx.cfConnectingIP;
	if (ctx.userAgent) headers['user-agent'] = ctx.userAgent;
	if (ctx.token) headers.authorization = `Bearer ${ctx.token}`;
	// Attach the double-submit CSRF token on every mutating request so the
	// backend's csrf.Middleware (Ref: §5.2) accepts it. GETs are exempt.
	if (method !== 'GET' && ctx.csrfToken) headers['x-csrf-token'] = ctx.csrfToken;
	// Forward the jc_refresh cookie so the backend can identify the current
	// session (e.g. GET /me/sessions flags the current session per JEOS §50),
	// and the jc_journey_token cookie so guest journey context is available
	// on SSR (ADR-064a).
	const cookies: string[] = [];
	if (ctx.refreshCookie) cookies.push(`${REFRESH_COOKIE}=${ctx.refreshCookie}`);
	if (ctx.journeyCookie) cookies.push(`jc_journey_token=${ctx.journeyCookie}`);
	if (cookies.length) headers.cookie = cookies.join('; ');

	// Abort the fetch after REQUEST_TIMEOUT_MS so a slow/stuck backend cannot
	// hang the SSR critical path. The controller + timer are cleaned up via
	// the finally block below to avoid leaking a pending timer per request.
	// Idempotent GETs retry once on a thrown fetch (timeout abort / network
	// error) — a single transient blip must not 500 the whole page load.
	let res: Response | undefined;
	let fetchErr: unknown;
	const maxAttempts = method === 'GET' ? 2 : 1;
	for (let attempt = 0; attempt < maxAttempts && res === undefined; attempt++) {
		const controller = new AbortController();
		const timer = setTimeout(() => controller.abort(), REQUEST_TIMEOUT_MS);
		try {
			res = await ctx.fetch(buildApiUrl(path, API_BASE), {
				method,
				headers,
				body: body === undefined ? undefined : JSON.stringify(body),
				signal: controller.signal
			});
		} catch (err) {
			fetchErr = err;
		} finally {
			clearTimeout(timer);
		}
	}
	if (res === undefined) throw fetchErr;

	let payload: unknown = null;
	try {
		payload = await res.json();
	} catch {
		payload = null;
	}

	const isErrorEnvelope =
		payload !== null && typeof payload === 'object' && 'error' in payload;

	if (!res.ok || isErrorEnvelope) {
		const err = (payload as ApiErr | null)?.error;
		// §22: a banned/suspended session is confined to the appeal channel.
		// BanEnforcement 403s every non-exempt endpoint, so without a global
		// mapping every SSR page load would surface a generic 500. Redirect
		// the page to /dashboard/appeals instead — its data calls all hit the
		// exempt prefix, so it renders fully for banned users.
		// GET-only: mutations via /api/* server routes keep the raw 403 so
		// client code sees the real error. Skipped on the roadmap host where
		// the appeals surface doesn't exist (avoids a redirect loop).
		if (
			method === 'GET' &&
			res.status === 403 &&
			err?.code === 'account_banned' &&
			!ctx.host.startsWith('roadmap.')
		) {
			throw redirect(303, '/dashboard/appeals');
		}
		throw new ApiError(res.status, err?.code ?? 'api_error', err?.message ?? res.statusText);
	}

	return (payload ?? { data: null }) as ApiOk<T>;
}

/** GET a single resource, unwrapping the `{ data }` envelope. */
export async function apiGet<T>(ctx: ApiContext, path: string): Promise<T> {
	const { data } = await request<T>(ctx, 'GET', path);
	return data;
}

/**
 * GET a single resource, returning the full response envelope (including
 * optional `json_ld` and `can_solve` fields). Use this when an endpoint
 * emits sidecar data beyond the standard `{ data }` wrapper.
 */
export async function apiGetEnvelope<T>(ctx: ApiContext, path: string): Promise<ApiOk<T>> {
	return request<T>(ctx, 'GET', path);
}

/**
 * GET a list endpoint. The backend returns `{ data: T[] }` (bare array, no
 * wrapper object) and may include `meta`; a null/absent data becomes `[]`.
 */
export async function apiList<T>(
	ctx: ApiContext,
	path: string
): Promise<{ items: T[]; meta?: ListMeta }> {
	const payload = await request<T[] | null>(ctx, 'GET', path);
	// Some backends still return total/page/limit/total_pages at the root of
	// the envelope rather than under `meta` (e.g. GET /tags). Map them so
	// callers can use `meta` uniformly — without this, `total_pages` is
	// dropped and paginated pages never render their controls.
	const raw = payload as unknown as {
		// Most list endpoints emit a bare array under `data`, but some nest
		// the page as {data:{items:[...], meta?}} (e.g. GET /ticket-types) —
		// normalize below so callers always get an array back.
		data: T[] | { items?: T[]; meta?: ListMeta } | null;
		meta?: ListMeta;
		pagination?: { total?: number; page?: number; limit?: number; page_size?: number; page_offset?: number };
		total?: number;
		page?: number;
		limit?: number;
		total_pages?: number;
		next_cursor?: string | null;
		has_more?: boolean;
	};
	// A `pagination` sidecar (e.g. GET /stories, GET /wiki/.../history) maps
	// into the same ListMeta shape so callers can read meta.total/page/limit
	// uniformly. The wiki endpoints emit {page, limit, total}; older ones emit
	// {page_size, page_offset} — cover both spellings.
	const nestedData =
		raw.data !== null && typeof raw.data === 'object' && !Array.isArray(raw.data)
			? (raw.data as {
					items?: T[];
					meta?: ListMeta;
					next_cursor?: string | null;
					has_more?: boolean;
				})
			: undefined;
	const items = Array.isArray(raw.data)
		? raw.data
		: Array.isArray(nestedData?.items)
			? nestedData.items
			: [];
	let meta =
		raw.meta ??
		nestedData?.meta ??
		(raw.pagination?.total !== undefined
		? {
			total: raw.pagination.total,
			page: raw.pagination.page,
			limit: raw.pagination.limit ?? raw.pagination.page_size
		}
		: raw.total !== undefined
				? { total: raw.total, page: raw.page, limit: raw.limit, total_pages: raw.total_pages }
			: undefined);
	// Cursor-paginated endpoints (§48 DM lists) emit next_cursor/has_more as
	// top-level sidecars — surface them through meta so callers can resume.
	const nextCursor = raw.next_cursor ?? nestedData?.next_cursor;
	const hasMore = raw.has_more ?? nestedData?.has_more;
	if (nextCursor !== undefined || hasMore !== undefined) {
		meta = {
			...meta ?? {},
			next_cursor: nextCursor ?? meta?.next_cursor,
			has_more: hasMore
		};
	}
	return { items, meta };
}

/**
 * GET a radar-style list endpoint. The radar feed endpoints
 * (GET /intel/radar, GET /intel/radar/followed) use a non-standard
 * envelope per spec §739: {items, next_cursor, has_more, counts_by_type,
 * counts_by_country, followed_space_ids} — the array is under `items`,
 * not `data`. This helper reads `items` from the raw payload and passes
 * through the sidecar fields as `meta` so callers can access counts and
 * pagination state.
 */
export async function apiRadarList<T>(
	ctx: ApiContext,
	path: string
): Promise<{ items: T[]; meta?: Record<string, unknown> }> {
	// request() casts the raw JSON as ApiOk<T> = {data: T}, but the radar
	// endpoint's raw payload IS the envelope (no `data` wrapper). Access
	// the fields directly from the returned object.
	const payload = await request<Record<string, unknown>>(ctx, 'GET', path);
	const raw = payload as unknown as Record<string, unknown>;
	const items = raw['items'] as T[] | undefined ?? [];
	const meta: Record<string, unknown> = {};
	for (const key of [
		'next_cursor',
		'has_more',
		'counts_by_type',
		'counts_by_country',
		'followed_space_ids',
		// GET /intel/scholarships facet sidecar (country + degree_level
		// distributions over the filtered result set).
		'facets'
	]) {
		if (key in raw) meta[key] = raw[key];
	}
	return { items, meta };
}

export async function apiPost<T>(ctx: ApiContext, path: string, body?: unknown): Promise<T> {
	const { data } = await request<T>(ctx, 'POST', path, body);
	return data;
}

export async function apiPatch<T>(ctx: ApiContext, path: string, body?: unknown): Promise<T> {
	const { data } = await request<T>(ctx, 'PATCH', path, body);
	return data;
}

export async function apiPut<T>(ctx: ApiContext, path: string, body?: unknown): Promise<T> {
	const { data } = await request<T>(ctx, 'PUT', path, body);
	return data;
}

export async function apiDelete<T>(ctx: ApiContext, path: string): Promise<T> {
	const { data } = await request<T>(ctx, 'DELETE', path);
	return data;
}
