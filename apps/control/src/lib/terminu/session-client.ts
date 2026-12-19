// Ref: .jeos/specs/2026-12-19-control-agent-console.md
// WebSocket client implementing the local-session subset of Terminu's
// session protocol (.teos/conventions/websocket-message-catalog.md):
// attach{last_seq} → hello{next_seq} → binary seq-prefixed data frames,
// input as the only PTY writer, resize, eof, and the ADR-015 insert-no-enter
// dance (declare payload → validated grant → bytes flow as ordinary input).
// Reconnects carry the last seen seq — the resync contract is implemented
// honestly: a dropped frame sequence replays from the ring, never silently.

import type { InsertOutcome } from './types';

export type SessionClientEvents = {
	// live=false marks frames replayed from the ring (history) — they are
	// not queries the foreground program is still waiting on.
	data: (payload: Uint8Array, live: boolean) => void;
	open: (nextSeq: number) => void;
	close: () => void;
	eof: (exitCode: number | null) => void;
	error: (code: string, message: string) => void;
	state?: (m: { state: string; kind?: string; confidence?: string }) => void;
	prompt?: (p: { kind: string; title: string; options?: { label: string; hint?: string }[] | null }) => void;
	promptClear?: () => void;
};

const BACKOFF = [500, 1000, 2000, 4000, 8000, 15000];

// A connection surviving this long earned its backoff reset — shorter
// lives keep escalating, exactly the flood-drop-loop defense.
const STABLE_MS = 5000;

function insertOpID(): string {
	const b = new Uint8Array(8);
	crypto.getRandomValues(b);
	return 'ins_' + Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
}

export class TerminuSessionClient {
	private ws: WebSocket | null = null;
	private lastSeq = 0;
	private streamInstance = '';
	private tries = 0;
	private closed = false;
	private live = false;
	private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
	private helloAt = 0;
	// At most one insert invocation is ever in flight: the wire protocol
	// carries no positional correlation, so invocations serialize through
	// insertTail — a grant can then be attributed exactly, by op_id, and
	// bytes flow only after the invocation's own applied grant on this
	// same ordered connection.
	private pendingInsert: {
		payload: string;
		opID: string;
		resolve: (r: InsertOutcome) => void;
		timer: ReturnType<typeof setTimeout>;
	} | null = null;
	private insertTail: Promise<unknown> = Promise.resolve();

	constructor(
		private url: string,
		private ev: SessionClientEvents
	) {}

	connect() {
		if (this.closed) return;
		const ws = new WebSocket(this.url);
		ws.binaryType = 'arraybuffer';
		this.ws = ws;

		ws.onopen = () => {
			this.live = false; // replay precedes hello on every (re)attach
			const attach: Record<string, unknown> = { type: 'attach', last_seq: this.lastSeq };
			if (this.streamInstance) attach.stream_instance = this.streamInstance;
			ws.send(JSON.stringify(attach));
		};
		ws.onmessage = (e) => {
			if (e.data instanceof ArrayBuffer) {
				const buf = new Uint8Array(e.data);
				if (buf.length < 8) return;
				const seq = Number(buf.slice(0, 8).reduce((v, b) => v * 256n + BigInt(b), 0n));
				if (seq > this.lastSeq) {
					this.lastSeq = seq;
					this.ev.data(buf.subarray(8), this.live);
				}
				// seq <= lastSeq: boundary duplicate from snapshot+subscribe — drop.
				return;
			}
			let msg: Record<string, unknown>;
			try {
				msg = JSON.parse(e.data as string);
			} catch {
				return;
			}
			switch (msg.type) {
				case 'hello': {
					this.helloAt = Date.now();
					this.live = true;
					// Incarnation truth: a changed instance means the sequence
					// namespace reset — positions from the old incarnation would
					// silently drop the new one's replay, which restarts low.
					const nextInstance = typeof msg.stream_instance === 'string' ? (msg.stream_instance as string) : '';
					if (this.streamInstance && nextInstance && this.streamInstance !== nextInstance) {
						this.lastSeq = 0;
					}
					this.streamInstance = nextInstance;
					this.ev.open(msg.next_seq as number);
					break;
				}
				case 'eof':
					this.closed = true;
					this.ev.eof((msg.exit_code as number | null) ?? null);
					break;
				case 'error':
					if (msg.code === 'resync_overflow') {
						this.lastSeq = 0; // snapshot follows
					}
					this.ev.error(msg.code as string, msg.message as string);
					break;
				case 'state':
					this.ev.state?.(msg as never);
					break;
				case 'prompt':
					this.ev.prompt?.(msg as never);
					break;
				case 'prompt_clear':
					this.ev.promptClear?.();
					break;
				case 'insert_result':
					this.settleInsert(msg as { outcome?: string; context?: string; reason?: string; op_id?: string });
					break;
			}
		};
		ws.onclose = () => {
			// A dead socket can never deliver the grant — settle the
			// invocation as undelivered rather than hanging the dispatch UI.
			if (this.pendingInsert) {
				clearTimeout(this.pendingInsert.timer);
				this.pendingInsert.resolve({ outcome: 'denied', reason: 'evidence_unavailable' });
				this.pendingInsert = null;
			}
			this.ev.close();
			if (this.closed) return;
			if (this.helloAt && Date.now() - this.helloAt >= STABLE_MS) {
				this.tries = 0;
			}
			this.helloAt = 0;
			const delay = BACKOFF[Math.min(this.tries++, BACKOFF.length - 1)];
			this.reconnectTimer = setTimeout(() => this.connect(), delay);
		};
	}

	// send writes bytes to the PTY — the only writer, exactly as typing.
	send(bytes: Uint8Array | string) {
		if (this.ws?.readyState !== WebSocket.OPEN) return;
		if (typeof bytes === 'string') {
			this.ws.send(new TextEncoder().encode(bytes) as Uint8Array<ArrayBuffer>);
			return;
		}
		// The strict TS lib types want an exact ArrayBuffer-backed view —
		// copy when the view is a window into a larger or shared buffer.
		const exact = bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength && bytes.buffer instanceof ArrayBuffer
			? (bytes as Uint8Array<ArrayBuffer>)
			: new Uint8Array(bytes);
		this.ws.send(exact);
	}

	resize(cols: number, rows: number) {
		if (this.ws?.readyState === WebSocket.OPEN) {
			this.ws.send(JSON.stringify({ type: 'resize', cols, rows }));
		}
	}

	get connected(): boolean {
		return this.ws?.readyState === WebSocket.OPEN && this.live;
	}

	// requestInsert carries one insert-no-enter invocation through the
	// catalogued dance (ADR-015): declare the exact payload, wait for the
	// server's validated grant, and only then let the bytes flow as
	// ordinary input on this same connection. A denial delivers nothing.
	requestInsert(payload: string): Promise<InsertOutcome> {
		const run = this.insertTail.then(() => this.invokeInsert(payload));
		this.insertTail = run.catch(() => {});
		return run;
	}

	private invokeInsert(payload: string): Promise<InsertOutcome> {
		if (this.ws?.readyState !== WebSocket.OPEN) {
			return Promise.resolve({ outcome: 'denied', reason: 'evidence_unavailable' });
		}
		return new Promise<InsertOutcome>((resolve) => {
			const opID = insertOpID();
			const timer = setTimeout(() => {
				// Identity-checked abandonment: a timer whose invocation
				// already settled must not touch the successor's pending.
				if (this.pendingInsert?.opID === opID) {
					this.pendingInsert = null;
					resolve({ outcome: 'denied', reason: 'evidence_unavailable' });
				}
			}, 10000);
			this.pendingInsert = { payload, opID, resolve, timer };
			this.ws!.send(JSON.stringify({ type: 'insert_text', payload, op_id: opID }));
		});
	}

	private settleInsert(msg: { outcome?: string; context?: string; reason?: string; op_id?: string }) {
		const pending = this.pendingInsert;
		if (!pending) return;
		// Attribution is exact, never positional: a result whose token is
		// not the pending invocation's own belongs to an abandoned
		// invocation and is dropped whole.
		if (msg.op_id !== pending.opID) return;
		clearTimeout(pending.timer);
		this.pendingInsert = null;
		if (msg.outcome === 'applied') {
			// The grant is for exactly the declared payload — bytes flow now
			// as ordinary input frames, indistinguishable downstream from
			// typing (ADR-009/ADR-015).
			this.send(pending.payload);
			pending.resolve({ outcome: 'applied', context: msg.context });
		} else {
			pending.resolve({ outcome: 'denied', reason: msg.reason });
		}
	}

	detach() {
		this.closed = true;
		if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
		try {
			if (this.ws?.readyState === WebSocket.OPEN) {
				this.ws.send(JSON.stringify({ type: 'detach' }));
			}
			this.ws?.close();
		} catch {
			/* already gone */
		}
	}

	// resync drops the socket — the close handler reconnects with last_seq
	// and the server replays anything missed.
	resync() {
		if (this.closed) return;
		try {
			this.ws?.close();
		} catch {
			/* already gone */
		}
	}
}
