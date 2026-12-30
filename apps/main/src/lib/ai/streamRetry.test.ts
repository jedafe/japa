// §115 transport-failure contract — streamChatWithRetry must retry a
// pre-first-event network failure exactly once, never retry after events
// have flowed (re-posting would duplicate the turn server-side), and never
// retry server-answered errors or user aborts.
import { describe, expect, it } from 'vitest';
import { streamChatWithRetry } from '@japaconnect/ai-panel';
import { AgentRequestError, type AgentEvent, type StreamChatOptions } from '@japaconnect/ai-panel';

function makeStream(
	behavior: (attempt: number) => 'fail' | 'empty' | 'events-then-fail' | 'events'
) {
	let attempts = 0;
	const fn = async function* (_opts: StreamChatOptions): AsyncGenerator<AgentEvent, void, unknown> {
		attempts++;
		const mode = behavior(attempts);
		if (mode === 'fail') throw new TypeError('Failed to fetch');
		if (mode === 'events' || mode === 'events-then-fail') {
			yield { type: 'session_start', session_id: 's1' } as AgentEvent;
			yield { type: 'delta', content: 'hi' } as AgentEvent;
		}
		if (mode === 'events-then-fail') throw new TypeError('network error');
	};
	return { fn, attempts: () => attempts };
}

const opts: StreamChatOptions = { message: 'hi' };

describe('streamChatWithRetry', () => {
	it('retries a pre-first-event network failure once and streams the retry', async () => {
		const { fn, attempts } = makeStream((a) => (a === 1 ? 'fail' : 'events'));
		const events: AgentEvent[] = [];
		for await (const ev of streamChatWithRetry(fn, opts, { retryDelayMs: 1 })) events.push(ev);
		expect(attempts()).toBe(2);
		expect(events).toHaveLength(2);
		expect(events[0].type).toBe('session_start');
	});

	it('surfaces the failure when the retry also fails', async () => {
		const { fn, attempts } = makeStream(() => 'fail');
		await expect(async () => {
			for await (const _ of streamChatWithRetry(fn, opts, { retryDelayMs: 1 })) void _;
		}).rejects.toThrow('Failed to fetch');
		expect(attempts()).toBe(2); // original + exactly one retry — no more
	});

	it('never retries once events have flowed — rethrowing would duplicate the turn', async () => {
		const { fn, attempts } = makeStream(() => 'events-then-fail');
		const events: AgentEvent[] = [];
		await expect(async () => {
			for await (const ev of streamChatWithRetry(fn, opts, { retryDelayMs: 1 })) events.push(ev);
		}).rejects.toThrow('network error');
		expect(attempts()).toBe(1);
		expect(events).toHaveLength(2); // the consumer keeps what arrived
	});

	it('never retries a server-answered AgentRequestError', async () => {
		const fn = async function* (_opts: StreamChatOptions): AsyncGenerator<AgentEvent, void, unknown> {
			throw new AgentRequestError(429, 'rate_limited', 'Slow down');
		};
		let attempts = 0;
		const counting = (o: StreamChatOptions) => {
			attempts++;
			return fn(o);
		};
		await expect(async () => {
			for await (const _ of streamChatWithRetry(counting, opts, { retryDelayMs: 1 })) void _;
		}).rejects.toThrow('Slow down');
		expect(attempts).toBe(1);
	});

	it('never retries after user abort', async () => {
		const controller = new AbortController();
		controller.abort();
		const fn = async function* (_opts: StreamChatOptions): AsyncGenerator<AgentEvent, void, unknown> {
			throw new DOMException('Aborted', 'AbortError');
		};
		let attempts = 0;
		const counting = (o: StreamChatOptions) => {
			attempts++;
			return fn(o);
		};
		await expect(async () => {
			for await (const _ of streamChatWithRetry(counting, { ...opts, signal: controller.signal }, { retryDelayMs: 1 }))
				void _;
		}).rejects.toThrow();
		expect(attempts).toBe(1);
	});
});
