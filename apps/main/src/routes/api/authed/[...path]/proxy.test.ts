import { describe, expect, it, vi } from 'vitest';

// The Bearer-only backend makes a bare cross-origin apiBase useless to the
// §115 panel package — this proxy is the whole fix. Pin the two behaviors
// the fix depends on: the session Bearer is attached upstream, and the
// response body passes through unbuffered (SSE streams must survive).
vi.mock('$app/env/private', () => ({
	PRIVATE_API_BASE_URL: 'http://internal-api:8080'
}));
vi.mock('$app/env/public', () => ({
	PUBLIC_JC_API_URL: 'https://api.example.com/api/v1',
	PUBLIC_JC_COOKIE_PREFIX: 'jc'
}));

// api.ts prefers process.env over the compile-time var — pin it so the
// dev machine's own PRIVATE_API_BASE_URL can't leak into the assertion.
process.env.PRIVATE_API_BASE_URL = 'http://internal-api:8080';

const { GET, POST } = await import('./+server');

function mockEvent(opts: {
	path: string;
	method?: string;
	token?: string | null;
	body?: string;
	headers?: Record<string, string>;
	search?: string;
	upstream: (url: string, init: { method: string; headers: Headers }) => Response;
}) {
	const reqHeaders = new Headers(opts.headers ?? {});
	return {
		params: { path: opts.path },
		request: {
			method: opts.method ?? 'GET',
			headers: reqHeaders,
			arrayBuffer: async () => new TextEncoder().encode(opts.body ?? '').buffer
		},
		url: new URL(`https://japa.to/api/authed/${opts.path}${opts.search ?? ''}`),
		fetch: async (url: string, init: { method: string; headers: Headers }) => opts.upstream(url, init),
		cookies: { get: () => null },
		locals: { token: opts.token ?? null, requestHost: 'japa.to', csrfToken: null },
		getClientAddress: () => '203.0.113.7'
	} as never;
}

describe('authed proxy', () => {
	it('attaches the session Bearer to the upstream call', async () => {
		let seenAuth: string | null = null;
		let seenUrl = '';
		const event = mockEvent({
			path: 'ai/conversations',
			token: 'test-token-123',
			search: '?anchor=panel%3Ageneral',
			upstream: (url, init) => {
				seenUrl = url;
				seenAuth = init.headers.get('authorization');
				return new Response('{"data":[]}', { status: 200, headers: { 'content-type': 'application/json' } });
			}
		});
		const res = await GET(event);
		expect(res.status).toBe(200);
		expect(seenAuth).toBe('Bearer test-token-123');
		expect(seenUrl).toBe('http://internal-api:8080/api/v1/ai/conversations?anchor=panel%3Ageneral');
	});

	it('passes the SSE stream through unbuffered', async () => {
		const sseBody = new ReadableStream({
			start(controller) {
				controller.enqueue(new TextEncoder().encode('data: {"type":"final_response"}\n\n'));
				controller.close();
			}
		});
		const event = mockEvent({
			path: 'ai/chat',
			method: 'POST',
			token: 'test-token-123',
			body: '{"message":"hi"}',
			headers: { 'content-type': 'application/json', accept: 'text/event-stream' },
			upstream: () => new Response(sseBody, { status: 200, headers: { 'content-type': 'text/event-stream' } })
		});
		const res = await POST(event);
		expect(res.status).toBe(200);
		expect(res.headers.get('content-type')).toBe('text/event-stream');
		const text = await res.text();
		expect(text).toContain('final_response');
	});

	it('omits the authorization header for guests', async () => {
		let seenAuth: string | null = 'sentinel';
		const event = mockEvent({
			path: 'ai/conversations',
			token: null,
			upstream: (_url, init) => {
				seenAuth = init.headers.get('authorization');
				return new Response('{"error":{"code":"missing_token"}}', { status: 401 });
			}
		});
		const res = await GET(event);
		expect(res.status).toBe(401);
		expect(seenAuth).toBeNull();
	});
});
