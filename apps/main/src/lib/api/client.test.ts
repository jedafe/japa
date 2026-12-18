import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { buildApiUrl } from '@japaconnect/api-url';

vi.mock('$app/state', () => ({
	page: {
		url: new URL('http://localhost/'),
		data: { isAuthed: true }
	}
}));

import { accessTokenExpired, accessTokenNeedsRefresh, ensureAccessToken } from './client';
import { clearAccessToken, getAccessToken, seedAccessToken } from './token.svelte';
import { wsClient } from '../realtime/wsClient';

const fetchMock = vi.fn();
vi.stubGlobal('fetch', fetchMock);

function jwt(offsetMs: number): string {
	const encode = (value: unknown) =>
		btoa(JSON.stringify(value)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
	return `${encode({ alg: 'HS256', typ: 'JWT', kid: 'test' })}.${encode({
		exp: Math.floor((Date.now() + offsetMs) / 1000),
		jti: crypto.randomUUID(),
		uid: crypto.randomUUID()
	})}.signature`;
}

function jsonResponse(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'content-type': 'application/json' }
	});
}

describe('buildApiUrl', () => {
	it('does not double-prefix /api/v1 when the path already includes it', () => {
		expect(buildApiUrl('/api/v1/ai/models', '/api/v1')).toBe('/api/v1/ai/models');
		expect(buildApiUrl('/api/v1/ai/voices', '/api/v1')).toBe('/api/v1/ai/voices');
	});

	it('adds the /api/v1 prefix for short paths', () => {
		expect(buildApiUrl('/me/profile', '/api/v1')).toBe('/api/v1/me/profile');
	});

	it('works with a full backend origin that already includes /api/v1', () => {
		expect(buildApiUrl('/api/v1/ai/models', 'http://localhost:8080/api/v1')).toBe(
			'http://localhost:8080/api/v1/ai/models'
		);
	});

	it('preserves /api/v1 in path when base does not include it', () => {
		expect(buildApiUrl('/api/v1/ai/models', 'http://localhost:8080')).toBe(
			'http://localhost:8080/api/v1/ai/models'
		);
	});

	it('adds a leading slash to bare paths', () => {
		expect(buildApiUrl('me/profile', '/api/v1')).toBe('/api/v1/me/profile');
	});

	it('strips trailing slashes from the base', () => {
		expect(buildApiUrl('/ai/models', '/api/v1/')).toBe('/api/v1/ai/models');
	});
});

describe('access token freshness', () => {
	let now = 1_800_000_000_000;

	beforeEach(() => {
		now += 10_000;
		vi.useFakeTimers();
		vi.setSystemTime(now);
		fetchMock.mockReset();
		clearAccessToken();
		wsClient.disconnect();
	});

	afterEach(() => {
		wsClient.disconnect();
		clearAccessToken();
		vi.useRealTimers();
	});

	it('detects tokens inside the refresh window', () => {
		expect(accessTokenNeedsRefresh(jwt(-1_000))).toBe(true);
		expect(accessTokenNeedsRefresh(jwt(30_000))).toBe(true);
		expect(accessTokenNeedsRefresh(jwt(2 * 60_000))).toBe(false);
		expect(accessTokenExpired(jwt(-1_000))).toBe(true);
		expect(accessTokenExpired(jwt(30_000))).toBe(false);
		expect(accessTokenNeedsRefresh('not-a-jwt')).toBe(true);
		expect(accessTokenExpired('not-a-jwt')).toBe(true);
	});

	it('does not mint a websocket ticket when session refresh fails', async () => {
		fetchMock.mockResolvedValue(jsonResponse(401, {
			error: { code: 'invalid_refresh_token', message: 'expired' }
		}));

		await wsClient.connect();

		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/auth/refresh');
	});

	it('does not mint a websocket ticket with an expired token after refresh fails', async () => {
		seedAccessToken(jwt(-1_000));
		fetchMock.mockResolvedValue(jsonResponse(401, {
			error: { code: 'invalid_refresh_token', message: 'expired' }
		}));

		await wsClient.connect();

		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/auth/refresh');
	});

	it('refreshes before minting a websocket ticket with an expiring token', async () => {
		const fresh = jwt(2 * 60 * 60_000);
		seedAccessToken(jwt(30_000));
		fetchMock
			.mockResolvedValueOnce(jsonResponse(200, { access_token: fresh }))
			.mockResolvedValueOnce(jsonResponse(200, { data: { ticket: 'ticket-1' } }));

		await wsClient.connect();

		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/auth/refresh');
		expect(fetchMock.mock.calls[1][0]).toBe('/api/v1/auth/ws-ticket');
		expect((fetchMock.mock.calls[1][1]?.headers as Record<string, string>).authorization).toBe(
			`Bearer ${fresh}`
		);
	});

	it('refreshes an expiring token before use', async () => {
		const fresh = jwt(2 * 60 * 60_000);
		seedAccessToken(jwt(-1_000));
		fetchMock.mockResolvedValue(jsonResponse(200, { access_token: fresh }));

		await expect(ensureAccessToken()).resolves.toBe(true);

		expect(getAccessToken()).toBe(fresh);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/auth/refresh');
	});

	it('keeps a fresh token without a refresh round-trip', async () => {
		const fresh = jwt(2 * 60 * 60_000);
		seedAccessToken(fresh);

		await expect(ensureAccessToken()).resolves.toBe(true);

		expect(getAccessToken()).toBe(fresh);
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('falls back to a still-valid token when proactive refresh fails', async () => {
		const nearlyExpired = jwt(30_000);
		seedAccessToken(nearlyExpired);
		fetchMock.mockResolvedValue(jsonResponse(500, {
			error: { code: 'internal_error', message: 'temporary' }
		}));

		await expect(ensureAccessToken()).resolves.toBe(true);

		expect(getAccessToken()).toBe(nearlyExpired);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][0]).toBe('/api/auth/refresh');
	});
});
