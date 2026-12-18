import { PUBLIC_JC_API_URL } from '$app/env/public';
import { page } from '$app/state';
import { untrack } from 'svelte';
import { getCsrfToken, refreshCsrfToken } from '#lib/api/csrf.svelte.js';
import { getAccessToken, seedAccessToken, clearAccessToken } from '#lib/api/token.svelte.js';
import { buildApiUrl } from '@japaconnect/api-url';
import type { ListMeta } from '#lib/types/index.js';

/**
 * Browser-side API client for mutations and client-initiated reads.
 * Requests go to PUBLIC_JC_API_URL (proxied to the backend in dev). The proxy
 * converts the jc_token cookie into a Bearer header and forwards the request host,
 * so callers only pass path + body.
 *
 * Mutating requests (POST/PATCH/PUT/DELETE) attach the X-CSRF-Token header from
 * the double-submit CSRF token store (Ref: §5.2 — audit finding C1). On a 403
 * csrf_token_invalid the token is refreshed once and the request retried.
 */

export interface ClientResult<T> {
	data: T | null;
	error: { code: string; message: string; status: number; data?: Record<string, unknown> } | null;
	status: number;
}

// Global error callback — registered by the root layout to surface failures
// callers don't (network loss, 5xx, mutating 403s) via the toast host.
// Avoids circular imports between the API client and the toast store.
type GlobalErrorHandler = (error: { code: string; message: string; status: number }) => void;
let globalErrorHandler: GlobalErrorHandler | null = null;

export function setGlobalErrorHandler(handler: GlobalErrorHandler | null): void {
	globalErrorHandler = handler;
}

/** Errors worth surfacing globally: connectivity loss, server faults, and
 *  permission rejections on mutations (CSRF 403s are retried separately —
 *  a genuine mutating 403 is a real "you can't do this" the page may not
 *  render). Page-level concerns (validation 4xx on form submissions) stay
 *  caller-owned so forms keep showing their inline errors without a
 *  duplicate toast. */
function shouldReportGlobally(
	status: number,
	code: string | undefined,
	isMutating: boolean,
	silent: boolean
): boolean {
	// Callers opt out for fire-and-forget traffic (view pings, beacons)
	// by passing { 'x-silent-error': '1' } in headers — a failed telemetry
	// call should never surface a user-facing toast.
	if (silent) return false;
	if (status >= 500) return true;
	// Mutating 4xx failures that aren't per-field validation belong to the
	// user: permission walls (403, minus transient CSRF codes the client
	// retries itself) and rate limiting (429).
	if (isMutating) {
		if (status === 403 && code !== 'csrf_token_invalid' && code !== 'csrf_token_missing') return true;
		if (status === 429) return true;
	}
	return false;
}

/** Result including sidecar envelope fields (e.g. deleted_user_ids for GDPR). */
export interface ClientEnvelopeResult<T> extends ClientResult<T> {
	/** Raw envelope body (data + sidecar fields like deleted_user_ids). */
	envelope: Record<string, unknown> | null;
}

const API_BASE = (PUBLIC_JC_API_URL ?? '/api/v1').replace(/\/+$/, '');

export const apiBaseUrl = API_BASE;

/**
 * Surface identifier sent on every backend call (X-JC-Surface). The backend
 * resolves feature flags and geo rules per surface — the valid values are
 * defined in internal/features/eval.go (ValidSurface).
 */
const JC_SURFACE = 'main';

const MUTATING_METHODS = new Set(['POST', 'PATCH', 'PUT', 'DELETE']);

/** In-flight browser refresh; shared so concurrent 401s coalesce into one call. */
let refreshPromise: Promise<boolean> | null = null;

// A successful refresh rotates the one-time-use jc_refresh cookie. A second
// refresh fired before the browser has applied the Set-Cookie would present
// the just-revoked cookie, trip the server's reuse detection, and revoke the
// entire session family. A refresh that succeeded within this window is
// treated as still valid — the retrying request only needs the rotated
// jc_token cookie, not another refresh-cookie rotation.
const REFRESH_OK_TTL_MS = 3_000;
let lastRefreshOkAt = 0;

/**
 * Refresh the access token via the SvelteKit /api/auth/refresh endpoint.
 * The backend rotates the refresh token and the endpoint sets both jc_token
 * and jc_refresh cookies, so the next proxied request will carry the new
 * access token automatically. Returns true on success.
 */
async function refreshSession(): Promise<boolean> {
	if (refreshPromise) return refreshPromise;
	if (Date.now() - lastRefreshOkAt < REFRESH_OK_TTL_MS) return true;
	refreshPromise = (async () => {
		try {
			const res = await fetch('/api/auth/refresh', {
				method: 'POST',
				credentials: 'include'
			});
			if (!res.ok) return false;
			lastRefreshOkAt = Date.now();
			// The endpoint returns the freshly minted access token in the body —
			// seed the in-memory store so retried requests carry the new Bearer.
			try {
				const body = await res.clone().json() as { access_token?: string };
				if (body?.access_token) seedAccessToken(body.access_token);
			} catch {
				// Body absent/unparseable — the cookie was still rotated; the
				// retried request will 401 again and re-enter refresh.
			}
			return true;
		} catch {
			return false;
		} finally {
			refreshPromise = null;
		}
	})();
	return refreshPromise;
}

const ACCESS_TOKEN_REFRESH_WINDOW_MS = 60_000;

function accessTokenExpiresAt(token: string): number | null {
	try {
		const payload = token.split('.')[1];
		if (!payload) return null;
		const normalized = payload.replace(/-/g, '+').replace(/_/g, '/');
		const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4);
		const claims = JSON.parse(atob(padded)) as { exp?: unknown };
		return typeof claims.exp === 'number' ? claims.exp * 1000 : null;
	} catch {
		return null;
	}
}

export function accessTokenNeedsRefresh(token: string, now = Date.now()): boolean {
	const expiresAt = accessTokenExpiresAt(token);
	return expiresAt === null || expiresAt <= now + ACCESS_TOKEN_REFRESH_WINDOW_MS;
}

export function accessTokenExpired(token: string, now = Date.now()): boolean {
	const expiresAt = accessTokenExpiresAt(token);
	return expiresAt === null || expiresAt <= now;
}

export async function ensureAccessToken(): Promise<boolean> {
	const token = untrack(getAccessToken);
	if (token && !accessTokenNeedsRefresh(token)) return true;
	await refreshSession();
	const current = untrack(getAccessToken);
	return current !== null && !accessTokenExpired(current);
}

function withCsrfHeader(method: string, headers: Record<string, string>): Record<string, string> {
	// untrack: credential stores are $state, and a synchronous read inside a
	// caller's $effect would subscribe the effect to token rotation — a
	// seed/refresh then re-fires the effect (duplicate fetches).
	const token = untrack(getCsrfToken);
	if (MUTATING_METHODS.has(method.toUpperCase()) && token) {
		return { ...headers, 'x-csrf-token': token };
	}
	return headers;
}

async function clientFetch<T>(
	path: string,
	init: RequestInit = {}
): Promise<ClientResult<T>> {
	const r = await clientFetchRaw<T>(path, init);
	return { data: r.data, error: r.error, status: r.status };
}

/** Internal: clientFetch that also returns the raw parsed envelope body. */
async function clientFetchRaw<T>(
	path: string,
	init: RequestInit = {}
): Promise<ClientEnvelopeResult<T>> {
	const method = (init.method ?? 'GET').toString().toUpperCase();
	const isFormData = init.body instanceof FormData;
	// Opt-out for fire-and-forget calls: pass { 'x-silent-error': '1' } in
	// headers to skip the global toast on failure. Client-side only — it is
	// stripped before the request goes out.
	const h = { ...(init.headers ?? {}) as Record<string, string> };
	const silent = h['x-silent-error'] === '1' || h['X-Silent-Error'] === '1';
	delete h['x-silent-error'];
	delete h['X-Silent-Error'];
	const baseHeaders: Record<string, string> = {
		// For FormData, let the browser set the multipart boundary.
		...isFormData ? {} : { 'content-type': 'application/json' },
		// Identify this surface for scoped feature-flag resolution.
		'x-jc-surface': JC_SURFACE,
		...h
	};

	// The Go API authenticates Authorization: Bearer only — the HttpOnly
	// jc_token cookie cannot be read by JS. The in-memory token (seeded
	// from SSR page data / refresh)
	// is the browser's credential. Bearer also makes the request CSRF-exempt
	// (IsNonCookieAuthenticated) since cross-site callers can't forge headers.
	// Computed inside doFetch so the post-refresh retry picks up the newly
	// seeded token — a captured header would replay a null/expired Bearer and
	// 401 again with "Authorization header is required".
	function authHeaders(): Record<string, string> {
		const accessToken = untrack(getAccessToken);
		if (accessToken && !('authorization' in baseHeaders) && !('Authorization' in baseHeaders)) {
			return { ...baseHeaders, authorization: `Bearer ${accessToken}` };
		}
		return baseHeaders;
	}

	async function doFetch(): Promise<Response> {
		return fetch(buildApiUrl(path, API_BASE), {
			...init,
			credentials: 'include',
			headers: withCsrfHeader(method, authHeaders())
		});
	}

	try {
		let res = await doFetch();

		// On an expired/revoked access token, try to refresh once and retry.
		if (res.status === 401) {
			let errBody: { error?: { code?: string } } | null = null;
			try {
				errBody = await res.clone().json() as { error?: { code?: string } };
			} catch {
				errBody = null;
			}
			const code = errBody?.error?.code;
			// An expired/missing/revoked access token may be recoverable with
			// the HttpOnly jc_refresh cookie. Don't retry credentials errors.
			if (code === 'missing_token' || code === 'invalid_token' || code === 'token_revoked') {
				const refreshed = await refreshSession();
				if (refreshed) {
					res = await doFetch();
				} else if (page.data?.isAuthed === true) {
					// The session is unrecoverable — the refresh token was
					// revoked or expired (password change, logout on a sibling
					// surface, or family revocation per §02). Reloading lets
					// hooks.server.ts clear the dead cookies and render the
					// guest view; authed-only loads (e.g. /settings/*) redirect
					// to /login server-side. Guests never reach this branch —
					// without the isAuthed gate a guest hitting an authed
					// endpoint would reload-loop.
					clearAccessToken();
					window.location.reload();
				}
			}
		}

		// On a CSRF rejection, refresh the token once and retry the same request.
		if (res.status === 403 && MUTATING_METHODS.has(method)) {
			let errBody: { error?: { code?: string } } | null = null;
			try {
				errBody = await res.clone().json() as { error?: { code?: string } };
			} catch {
				errBody = null;
			}
			if (errBody?.error?.code === 'csrf_token_invalid') {
				await refreshCsrfToken();
				res = await doFetch();
			}
		}

		let body: unknown = null;
		// 204 No Content carries no body — res.json() would throw on the
		// empty stream, so data stays null (callers treat null as success
		// with no payload, e.g. wiki/jce delete paths).
		if (res.status !== 204) {
			// Sniff the content type: text/plain (or empty) bodies that
			// carry JSON (proxies/health shims) still decode; anything else
			// yields null instead of a json() throw.
			const contentType = res.headers.get('content-type') ?? '';
			if (contentType.includes('json') || contentType.includes('text') || contentType === '') {
				try {
					const text = await res.text();
					body = text.trim() === '' ? null : JSON.parse(text) as unknown;
				} catch {
					body = null;
				}
			}
		}

		if (!res.ok || body && typeof body === 'object' && 'error' in body) {
			const err = (body as 
				{ 
					error?: { 
						code?: string;
						message?: string;
						data?: Record<string, unknown>
					 }
				 } |
				null)?.error;

			const code = err?.code ?? 'request_failed';
			const message = err?.message ?? res.statusText;
			if (
				globalErrorHandler &&
				shouldReportGlobally(res.status, code, MUTATING_METHODS.has(method), silent)
			) {
				globalErrorHandler({ code, message, status: res.status });
			}
			return {
				data: null,
				envelope: null,
				error: {
					code,
					message,
					status: res.status,
					data: err?.data
				},
				status: res.status
			};
		}

		return {
			data: (body as { data: T } | null)?.data ?? null,
			envelope: body as Record<string, unknown> | null ?? null,
			error: null,
			status: res.status
		};
	} catch (e) {
		// Caller-intentional aborts (AbortController on unmount/navigation)
		// aren't failures — they return the same shape but skip the toast.
		const isAbort = e instanceof DOMException && e.name === 'AbortError';
		const message = e instanceof Error ? e.message : 'Network error';
		if (globalErrorHandler && !isAbort && !silent) {
			globalErrorHandler({ code: 'network_error', message, status: 0 });
		}
		return {
			data: null,
			envelope: null,
			error: {
				code: 'network_error',
				message,
				status: 0
			},
			status: 0
		};
	}
}

export const api = {
	get: <T>(path: string) => clientFetch<T>(path, { method: 'GET' }),
	/** Like get() but also returns the raw envelope (sidecar fields like deleted_user_ids). */
	getEnvelope: <T>(path: string): Promise<ClientEnvelopeResult<T>> =>
		clientFetchRaw<T>(path, { method: 'GET' }),
	post: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
		clientFetch<T>(path, {
			method: 'POST',
			body: body ? JSON.stringify(body) : undefined,
			headers
		}),
	/** Like post() but also returns the raw envelope. Needed for endpoints
	 *  whose contract intentionally returns top-level fields rather than the
	 *  standard { data } wrapper (e.g. POST /auth/step-up). */
	postEnvelope: <T>(path: string, body?: unknown, headers?: Record<string, string>): Promise<ClientEnvelopeResult<T>> =>
		clientFetchRaw<T>(path, {
			method: 'POST',
			body: body ? JSON.stringify(body) : undefined,
			headers
		}),
	postMultipart: <T>(path: string, formData: FormData) =>
		clientFetch<T>(path, {
			method: 'POST',
			body: formData
		}),
	/** Binary GET (e.g. /me/atproto/export's CAR stream). Shares the
	 *  Bearer + refresh-on-401 transport but returns the raw body with
	 *  the Content-Disposition filename instead of a JSON envelope. */
	download: async (
		path: string
	): Promise<{ blob: Blob | null; filename: string | null; status: number }> => {
		const doFetch = () => {
			const token = untrack(getAccessToken);
			return fetch(buildApiUrl(path, API_BASE), {
				method: 'GET',
				credentials: 'include',
				headers: {
					'x-jc-surface': JC_SURFACE,
					...(token ? { authorization: `Bearer ${token}` } : {})
				}
			});
		};
		let res = await doFetch();
		if (res.status === 401 && (await refreshSession())) {
			res = await doFetch();
		}
		if (!res.ok) return { blob: null, filename: null, status: res.status };
		const cd = res.headers.get('content-disposition') ?? '';
		const m = /filename\*?=(?:UTF-8'')?"?([^";]+)/i.exec(cd);
		return {
			blob: await res.blob(),
			filename: m ? decodeURIComponent(m[1]) : null,
			status: res.status
		};
	},
	patch: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
		clientFetch<T>(path, {
			method: 'PATCH',
			body: body ? JSON.stringify(body) : undefined,
			headers
		}),
	put: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
		clientFetch<T>(path, {
			method: 'PUT',
			body: body ? JSON.stringify(body) : undefined,
			headers
		}),
	delete: <T>(path: string, body?: unknown, headers?: Record<string, string>) =>
		clientFetch<T>(path, {
			method: 'DELETE',
			body: body ? JSON.stringify(body) : undefined,
			headers
		})
};
