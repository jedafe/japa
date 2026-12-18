import { PUBLIC_JC_API_URL } from '$app/env/public';
import { buildApiUrl } from '@japaconnect/api-url';
import { csrfHeaders, refreshCsrfToken, isUnsafeMethod } from './csrf';
import { getAccessToken, setAccessToken, clearAccessToken } from './token';

// Global error callback — registered by the root layout to surface 403
// permission errors to the user via the notification system. Avoids
// circular imports between the API client and the notifications store.
type GlobalErrorHandler = (error: { code: string; message: string; status: number; isMutating?: boolean }) => void;
let globalErrorHandler: GlobalErrorHandler | null = null;

export function setGlobalErrorHandler(handler: GlobalErrorHandler | null): void {
	globalErrorHandler = handler;
}

export interface ApiOk<T> { data: T }
export interface ApiErr { error: { code: string; message: string; status: number } }

export interface ApiResult<T> {
	data: T | null;
	// Full parsed JSON response body. Present on success only; useful for
	// accessing top-level pagination metadata (total, total_pages) that some
	// backends put alongside `data` instead of nesting it inside `data`.
	body?: any;
	// Suggested download filename parsed from Content-Disposition.
	// Present only when apiFetch is called with responseKind 'blob'.
	filename?: string;
	error: ApiErr['error'] | null;
	status: number;
}

/**
 * Surface identifier sent on every backend call (X-JC-Surface). The backend
 * resolves feature flags and geo rules per surface — the valid values are
 * defined in internal/features/eval.go (ValidSurface).
 */
const JC_SURFACE = 'admin';

let refreshPromise: Promise<boolean> | null = null;

// isCsrfRejection reports whether an error envelope denotes a CSRF token failure
// so the client can refresh the token and retry exactly once.
function isCsrfRejection(status: number, err: ApiErr['error'] | null): boolean {
	if (status !== 403) return false;
	return err?.code === 'csrf_token_invalid' || err?.code === 'csrf_token_missing';
}

// refreshAccessToken performs a single shared /auth/refresh request. Multiple
// concurrent callers (e.g. layout restore + 401 retries) de-duplicate through
// refreshPromise so the one-time refresh cookie is not reused and revoked.
export async function refreshAccessToken(): Promise<boolean> {
	if (refreshPromise) return refreshPromise;
	return attemptRefresh();
}

// A successful /auth/refresh rotates the one-time-use refresh cookie. A
// second refresh fired before the browser has applied the Set-Cookie would
// present the just-revoked cookie, trip the server's reuse detection, and
// revoke the entire session family (observed: every full-page reload bounced
// the user to /login). A refresh that succeeded within this window is
// treated as still valid — the retrying request only needs the new access
// token, not another cookie rotation.
const REFRESH_OK_TTL_MS = 3_000;
let lastRefreshOkAt = 0;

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

async function attemptRefresh(): Promise<boolean> {
	if (refreshPromise) return refreshPromise;
	if (Date.now() - lastRefreshOkAt < REFRESH_OK_TTL_MS) return true;
	refreshPromise = (async () => {
		try {
			const res = await fetch(buildApiUrl('/auth/refresh', PUBLIC_JC_API_URL), {
				method: 'POST',
				credentials: 'include',
				headers: { 'Content-Type': 'application/json', 'X-JC-Surface': JC_SURFACE },
			});
			if (res.ok) {
				const body = await res.json();
				const newToken = body?.data?.access_token;
				if (newToken) {
					setAccessToken(newToken);
					lastRefreshOkAt = Date.now();
					return true;
				}
			}
			return false;
		} catch {
			return false;
		} finally {
			refreshPromise = null;
		}
	})();
	return refreshPromise;
}

// dispatch performs a single fetch attempt with CSRF headers attached for unsafe
// methods, parsing the standard {data|error} envelope. With responseKind
// 'blob' the body is returned as a Blob (for file downloads) instead of
// being parsed as JSON — the 401-refresh path still applies.
async function dispatch<T>(
	url: string,
	options: RequestInit,
	fetcher: typeof fetch,
	withCsrf: boolean,
	skipRefresh: boolean = false,
	responseKind: 'json' | 'blob' = 'json',
	silent: boolean = false
): Promise<ApiResult<T>> {
	const baseHeaders = options.headers as Record<string, string> | undefined;

	const headers = withCsrf
		? await csrfHeaders(options.method, baseHeaders)
		: baseHeaders;

	const accessToken = getAccessToken();
	const authHeader: Record<string, string> = accessToken ? { Authorization: `Bearer ${accessToken}` } : {};
	const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData;
	const jsonHeader: Record<string, string> = isFormData ? {} : { 'Content-Type': 'application/json' };

	const res = await fetcher(url, {
		...options,
		credentials: 'include',
		headers: {
			...jsonHeader,
			...authHeader,
			// Identify this surface for scoped feature-flag resolution.
			'X-JC-Surface': JC_SURFACE,
			...headers ?? {}
		}
	});

	if (res.status === 401 && !skipRefresh) {
		const refreshed = await attemptRefresh();
		if (refreshed) {
			const retryToken = getAccessToken();
			const retryAuth: Record<string, string> = retryToken
				? { Authorization: `Bearer ${retryToken}` }
				: {};
			const retryRes = await fetcher(url, {
				...options,
				credentials: 'include',
				headers: {
					...jsonHeader,
					...retryAuth,
					'X-JC-Surface': JC_SURFACE,
					...await csrfHeaders(options.method, headers),
				},
			});
			if (responseKind === 'blob' && retryRes.ok) {
				return {
					data: await retryRes.blob() as T,
					filename: filenameFromDisposition(retryRes.headers.get('content-disposition')),
					error: null,
					status: retryRes.status
				};
			}
			if (retryRes.ok) {
				const body = await retryRes.json();
				return { data: (body as ApiOk<T>).data, body, error: null, status: retryRes.status };
			}
		}
		clearAccessToken();
		return { data: null, error: { code: 'unauthorized', message: 'Session expired', status: 401 }, status: 401 };
	}

	if (responseKind === 'blob') {
		if (!res.ok) {
			const text = await res.text().catch(() => '');
			let msg = res.statusText;
			try {
				const body = JSON.parse(text);
				if (body?.error?.message) msg = body.error.message;
			} catch {
				if (text) msg = text;
			}
			return { data: null, error: { code: 'download_failed', message: msg, status: res.status }, status: res.status };
		}

		return {
			data: await res.blob() as T,
			filename: filenameFromDisposition(res.headers.get('content-disposition')),
			error: null,
			status: res.status
		};
	}

	if (res.status === 204 || res.status === 205 || res.headers.get('content-length') === '0') {
		return { data: null, error: null, status: res.status };
	}

	const text = await res.text();
	if (!text) {
		return { data: null, error: null, status: res.status };
	}

	let body: any;
	try {
		body = JSON.parse(text);
	} catch {
		return { data: null, error: { code: 'invalid_response', message: 'Invalid JSON response', status: res.status }, status: res.status };
	}

	if (!res.ok || 'error' in body) {
		const err = 'error' in body ? body.error : { code: 'unknown', message: res.statusText, status: res.status };
		// Surface 403 permission errors globally (non-CSRF — CSRF 403s are
		// handled by the retry path in apiFetch below). isMutating lets the
		// registered handler decide how loudly to surface it (toast only for
		// mutations; the notification bell still records read-side 403s).
		// 'x-silent-error' callers (telemetry pings) skip it entirely.
		if (res.status === 403 && !silent && err.code !== 'csrf_token_invalid' && err.code !== 'csrf_token_missing' && globalErrorHandler) {
			globalErrorHandler({ ...err, isMutating: isUnsafeMethod(options.method) });
		}
		return { data: null, error: err, status: res.status };
	}

	return { data: (body as ApiOk<T>).data, body, error: null, status: res.status };
}

// retryAfterCsrfRefresh re-issues a fresh CSRF token and retries the request
// once. Returns the retry result (which may itself carry a 403 if the token
// still fails, at which point we surface the error).
async function retryAfterCsrfRefresh<T>(
	url: string,
	options: RequestInit,
	fetcher: typeof fetch,
	responseKind: 'json' | 'blob' = 'json',
	silent: boolean = false
): Promise<ApiResult<T>> {
	await refreshCsrfToken(fetcher);
	return dispatch<T>(url, options, fetcher, true, false, responseKind, silent);
}

// filenameFromDisposition parses the suggested filename from a
// Content-Disposition header (RFC 6266 filename= and RFC 5987 filename*=),
// returning undefined when absent so callers can fall back to a local name.
function filenameFromDisposition(header: string | null): string | undefined {
	if (!header) return undefined;
	const star = header.match(/filename\*\s*=\s*UTF-8''([^;]+)/i);
	if (star?.[1]) {
		try {
			return decodeURIComponent(star[1].trim().replace(/^"|"$/g, ''));
		} catch {
			return star[1].trim().replace(/^"|"$/g, '');
		}
	}
	const plain = header.match(/filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;]+)/i);
	const name = (plain?.[1] ?? plain?.[2])?.trim();
	return name || undefined;
}

export async function apiFetch<T>(
	path: string,
	options: RequestInit = {},
	fetchFn?: typeof fetch,
	responseKind: 'json' | 'blob' = 'json'
): Promise<ApiResult<T>> {
	const fetcher = fetchFn ?? fetch;
	const url = buildApiUrl(path, PUBLIC_JC_API_URL);
	const skipRefresh = options.headers && (options.headers as Record<string, string>)['X-Skip-Refresh'] === '1';
	// Opt-out for fire-and-forget calls: 'x-silent-error': '1' skips the
	// global toast/bell on failure. Read before the header is stripped.
	const silent =
		(options.headers as Record<string, string> | undefined)?.['x-silent-error'] === '1' ||
		(options.headers as Record<string, string> | undefined)?.['X-Silent-Error'] === '1';
	const cleanOptions = { ...options };
	if (cleanOptions.headers) {
		// Strip client-side control headers — they steer local behavior and
		// must not reach the wire (precedent: X-Skip-Refresh).
		const h = { ...cleanOptions.headers as Record<string, string> };
		delete h['X-Skip-Refresh'];
		delete h['x-silent-error'];
		delete h['X-Silent-Error'];
		cleanOptions.headers = h;
	}

	try {
		const result = await dispatch<T>(url, cleanOptions, fetcher, true, skipRefresh, responseKind, silent);

		if (!skipRefresh && isCsrfRejection(result.status, result.error)) {
			return retryAfterCsrfRefresh<T>(url, cleanOptions, fetcher, responseKind, silent);
		}

		return result;
	} catch (err) {
		return {
			data: null,
			error: { code: 'network_error', message: err instanceof Error ? err.message : 'Network error', status: 0 },
			status: 0,
		};
	}
}
