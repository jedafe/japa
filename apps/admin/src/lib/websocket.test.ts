import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
	refreshAccessToken: vi.fn()
}));

vi.mock('#lib/api/client.js', async (importOriginal) => ({
	...(await importOriginal<typeof import('#lib/api/client.js')>()),
	refreshAccessToken: mocks.refreshAccessToken
}));

import { wsClient } from './websocket';
import { clearAccessToken, setAccessToken } from '#lib/api/token.js';

class WebSocketMock {
	static readonly OPEN = 1;
	readyState = 0;
	onopen: (() => void) | null = null;
	onclose: (() => void) | null = null;
	onmessage: (() => void) | null = null;
	onerror: (() => void) | null = null;

	constructor(
		public readonly url: string,
		public readonly protocols?: string | string[]
	) {}

	close(): void {
		this.readyState = 3;
	}

	send(): void {}
}

vi.stubGlobal('WebSocket', WebSocketMock);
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

function ticketResponse(status = 200) {
	return {
		ok: status >= 200 && status < 300,
		status,
		json: async () => ({ data: { ticket: 'ticket-1' } })
	} as Response;
}

describe('admin websocket ticket auth', () => {
	beforeEach(() => {
		wsClient.disconnect();
		clearAccessToken();
		mocks.refreshAccessToken.mockReset();
		fetchMock.mockReset();
	});

	afterEach(() => {
		wsClient.disconnect();
		clearAccessToken();
	});

	it('refreshes an expiring access token before minting a ticket', async () => {
		const expiring = jwt(30_000);
		const fresh = jwt(60 * 60_000);
		setAccessToken(expiring);
		mocks.refreshAccessToken.mockImplementation(async () => {
			setAccessToken(fresh);
			return true;
		});
		fetchMock.mockResolvedValue(ticketResponse());

		await wsClient.connect();

		expect(mocks.refreshAccessToken).toHaveBeenCalledTimes(1);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][1]?.headers.Authorization).toBe(`Bearer ${fresh}`);
	});

	it('refreshes and retries once when the ticket mint rejects the bearer', async () => {
		const rejected = jwt(60 * 60_000);
		const replacement = jwt(2 * 60 * 60_000);
		setAccessToken(rejected);
		mocks.refreshAccessToken.mockImplementation(async () => {
			setAccessToken(replacement);
			return true;
		});
		fetchMock
			.mockResolvedValueOnce(ticketResponse(401))
			.mockResolvedValueOnce(ticketResponse());

		await wsClient.connect();

		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(fetchMock.mock.calls[0][1]?.headers.Authorization).toBe(`Bearer ${rejected}`);
		expect(fetchMock.mock.calls[1][1]?.headers.Authorization).toBe(`Bearer ${replacement}`);
	});

	it('uses a still-valid token when proactive refresh fails', async () => {
		const nearlyExpired = jwt(30_000);
		setAccessToken(nearlyExpired);
		mocks.refreshAccessToken.mockResolvedValue(false);
		fetchMock.mockResolvedValue(ticketResponse());

		await wsClient.connect();

		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(fetchMock.mock.calls[0][1]?.headers.Authorization).toBe(`Bearer ${nearlyExpired}`);
	});

	it('does not mint a ticket with an expired token when refresh fails', async () => {
		setAccessToken(jwt(-1_000));
		mocks.refreshAccessToken.mockResolvedValue(false);

		await wsClient.connect();

		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('does not mint a ticket when no usable session can be restored', async () => {
		mocks.refreshAccessToken.mockResolvedValue(false);

		await wsClient.connect();

		expect(fetchMock).not.toHaveBeenCalled();
	});
});
