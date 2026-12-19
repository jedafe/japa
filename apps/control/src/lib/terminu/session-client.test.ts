// Ref: .jeos/specs/2026-12-19-control-agent-console.md — the resync and
// insert-attribution contracts are the load-bearing correctness properties
// of the console client: a dropped frame sequence must replay honestly,
// and insert bytes must never flow on a grant that belongs to another
// invocation.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { TerminuSessionClient } from './session-client';

type Handler = ((e: { data: unknown }) => void) | null;

class FakeWebSocket {
	static instances: FakeWebSocket[] = [];
	static OPEN = 1;

	readonly url: string;
	readyState = 0;
	binaryType = 'arraybuffer';
	onopen: (() => void) | null = null;
	onmessage: Handler = null;
	onclose: (() => void) | null = null;
	sent: unknown[] = [];
	closed = false;

	constructor(url: string) {
		this.url = url;
		FakeWebSocket.instances.push(this);
	}

	send(data: unknown) {
		this.sent.push(data);
	}

	close() {
		this.closed = true;
		this.readyState = 3;
		this.onclose?.();
	}

	// test helpers
	simulateOpen() {
		this.readyState = 1;
		this.onopen?.();
	}
	simulateJSON(msg: Record<string, unknown>) {
		this.onmessage?.({ data: JSON.stringify(msg) });
	}
	simulateBinary(seq: number, payload: number[]) {
		const buf = new ArrayBuffer(8 + payload.length);
		const view = new DataView(buf);
		// 8-byte big-endian sequence prefix
		for (let i = 0; i < 8; i++) {
			view.setUint8(i, (seq / 256 ** (7 - i)) & 0xff);
		}
		new Uint8Array(buf, 8).set(payload);
		this.onmessage?.({ data: buf });
	}
	lastJSON(): Record<string, unknown> | null {
		for (let i = this.sent.length - 1; i >= 0; i--) {
			if (typeof this.sent[i] === 'string') return JSON.parse(this.sent[i] as string);
		}
		return null;
	}
	binaryPayloads(): number[][] {
		// ArrayBuffer.isView, never instanceof: under jsdom the encoder's
		// Uint8Array is cross-realm and instanceof lies.
		return this.sent
			.filter((s): s is Uint8Array => ArrayBuffer.isView(s))
			.map((u) => Array.from(u));
	}
}

function makeClient() {
	const collected = {
		data: [] as { payload: Uint8Array; live: boolean }[],
		opened: [] as number[],
		errors: [] as string[],
		eof: undefined as number | null | undefined
	};
	const client = new TerminuSessionClient('wss://shell.example.test/ws/session/abc', {
		data: (payload, live) => collected.data.push({ payload, live }),
		open: (nextSeq) => collected.opened.push(nextSeq),
		close: () => {},
		eof: (code) => {
			collected.eof = code;
		},
		error: (code) => collected.errors.push(code)
	});
	return { client, collected };
}

function connectAndHello() {
	const ws = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
	ws.simulateOpen();
	ws.simulateJSON({ type: 'hello', next_seq: 1 });
	return ws;
}


// flushInsertQueue lets the serialized invocation microtask fire — in
// production the network round trip is always slower than a microtask;
// in tests the flush is the honest synchronization point.
async function flushInsertQueue() {
	for (let i = 0; i < 5; i++) await Promise.resolve();
}

describe('TerminuSessionClient', () => {
	beforeEach(() => {
		FakeWebSocket.instances = [];
		vi.stubGlobal('WebSocket', FakeWebSocket);
	});
	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it('sends attach with last_seq 0 on first connect', () => {
		const { client } = makeClient();
		client.connect();
		const ws = FakeWebSocket.instances[0];
		ws.simulateOpen();
		expect(ws.lastJSON()).toMatchObject({ type: 'attach', last_seq: 0 });
		client.detach();
	});

	it('decodes binary frames: strips the seq prefix, drops duplicates', () => {
		const { client, collected } = makeClient();
		client.connect();
		const ws = connectAndHello();

		ws.simulateBinary(1, [104, 105]); // "hi"
		ws.simulateBinary(2, [33]); // "!"
		ws.simulateBinary(2, [33]); // boundary duplicate — must drop
		ws.simulateBinary(1, [0]); // replayed older frame — must drop

		expect(collected.data.length).toBe(2);
		expect(Array.from(collected.data[0].payload)).toEqual([104, 105]);
		expect(Array.from(collected.data[1].payload)).toEqual([33]);
		expect(collected.data[0].live).toBe(true);
		client.detach();
	});

	it('reattach carries the last seen seq — the resync contract', () => {
		vi.useFakeTimers();
		try {
			const { client } = makeClient();
			client.connect();
			const ws = connectAndHello();
			ws.simulateBinary(41, [120]);
			ws.close(); // triggers reconnect backoff

			vi.advanceTimersByTime(600);
			const ws2 = FakeWebSocket.instances[1];
			ws2.simulateOpen();
			expect(ws2.lastJSON()).toMatchObject({ type: 'attach', last_seq: 41 });
			client.detach();
		} finally {
			vi.useRealTimers();
		}
	});

	it('resync_overflow resets the cursor so the snapshot is not deduped away', () => {
		const { client, collected } = makeClient();
		client.connect();
		const ws = connectAndHello();
		ws.simulateBinary(50, [1]);
		ws.simulateJSON({ type: 'error', code: 'resync_overflow', message: 'ring overflowed' });
		// snapshot replay restarts low — must not be dropped as stale
		ws.simulateBinary(3, [2]);
		expect(collected.data.length).toBe(2);
		client.detach();
	});

	it('insert dance: bytes flow only after an applied grant with the matching op_id', async () => {
		const { client } = makeClient();
		client.connect();
		const ws = connectAndHello();

		const promise = client.requestInsert('echo hello');
		await flushInsertQueue();
		const declared = ws.lastJSON();
		expect(declared).toMatchObject({ type: 'insert_text', payload: 'echo hello' });
		const opId = declared?.op_id as string;
		expect(opId).toBeTruthy();

		// no bytes before the grant
		expect(ws.binaryPayloads()).toEqual([]);

		ws.simulateJSON({ type: 'insert_result', outcome: 'applied', context: 'shell_line', op_id: opId });
		const result = await promise;
		expect(result.outcome).toBe('applied');
		// the exact payload bytes now flow as ordinary input
		const payloads = ws.binaryPayloads();
		expect(payloads.length).toBe(1);
		expect(new TextDecoder().decode(new Uint8Array(payloads[0]))).toBe('echo hello');
		client.detach();
	});

	it('insert attribution is exact: a wrong op_id result releases nothing', async () => {
		const { client } = makeClient();
		client.connect();
		const ws = connectAndHello();

		const promise = client.requestInsert('rm -rf careful');
		await flushInsertQueue();
		const declared = ws.lastJSON();
		const opId = declared?.op_id as string;

		ws.simulateJSON({ type: 'insert_result', outcome: 'applied', op_id: 'ins_forged0000' });
		// wrong token — dropped whole; nothing typed, invocation still pending
		expect(ws.binaryPayloads()).toEqual([]);

		ws.simulateJSON({ type: 'insert_result', outcome: 'denied', reason: 'alt_screen_active', op_id: opId });
		const result = await promise;
		expect(result).toMatchObject({ outcome: 'denied', reason: 'alt_screen_active' });
		expect(ws.binaryPayloads()).toEqual([]);
		client.detach();
	});

	it('insert serializes: a second invocation waits for the first to settle', async () => {
		const { client } = makeClient();
		client.connect();
		const ws = connectAndHello();

		const p1 = client.requestInsert('first');
		const p2 = client.requestInsert('second');
		await flushInsertQueue();
		// only the first declaration is on the wire
		const declarations = ws.sent.filter((s) => typeof s === 'string' && (s as string).includes('insert_text'));
		expect(declarations.length).toBe(1);

		const first = ws.lastJSON();
		ws.simulateJSON({ type: 'insert_result', outcome: 'applied', op_id: first?.op_id });
		await p1;
		await flushInsertQueue();

		// now the second invocation fires its own declaration
		const declarations2 = ws.sent.filter((s) => typeof s === 'string' && (s as string).includes('insert_text'));
		expect(declarations2.length).toBe(2);

		const second = ws.lastJSON();
		expect(second?.payload).toBe('second');
		ws.simulateJSON({ type: 'insert_result', outcome: 'denied', reason: 'classification_busy', op_id: second?.op_id });
		const r2 = await p2;
		expect(r2.outcome).toBe('denied');
		client.detach();
	});

	it('socket death mid-insert settles the invocation as undelivered', async () => {
		vi.useFakeTimers();
		try {
			const { client } = makeClient();
			client.connect();
			const ws = connectAndHello();
			const promise = client.requestInsert('payload');
			await flushInsertQueue();
			ws.close();
			const result = await promise;
			expect(result).toMatchObject({ outcome: 'denied', reason: 'evidence_unavailable' });
			client.detach();
		} finally {
			vi.useRealTimers();
		}
	});

	it('eof marks the session ended — no reconnect', () => {
		vi.useFakeTimers();
		try {
			const { client, collected } = makeClient();
			client.connect();
			const ws = connectAndHello();
			ws.simulateJSON({ type: 'eof', exit_code: 0 });
			ws.close();
			vi.advanceTimersByTime(20_000);
			expect(collected.eof).toBe(0);
			expect(FakeWebSocket.instances.length).toBe(1);
		} finally {
			vi.useRealTimers();
		}
	});
});
