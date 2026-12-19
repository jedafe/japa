<script lang="ts">
	// Ref: .jeos/specs/2026-12-19-control-agent-console.md
	// Native terminal pane: xterm.js wired browser-direct to the Terminu
	// session websocket. The pane owns the socket, which is what makes
	// dispatch trivial — injected bytes travel the exact same input frame
	// path as typing, the only PTY writer Terminu has (ADR-009).
	import { onMount } from 'svelte';
	import '@xterm/xterm/css/xterm.css';
	import { TerminuSessionClient } from '#lib/terminu/session-client.js';
	import type { InsertOutcome } from '#lib/terminu/types.js';
	import { RefreshCw, CircleAlert } from 'lucide-svelte';

	let {
		wsUrl = '',
		sessionId = '',
		onconnectionchange = undefined,
		onprompt = undefined,
		oneof = undefined
	}: {
		wsUrl?: string;
		sessionId?: string;
		onconnectionchange?: (connected: boolean) => void;
		onprompt?: (p: { kind: string; title: string } | null) => void;
		oneof?: (exitCode: number | null) => void;
	} = $props();

	let termEl = $state<HTMLDivElement | null>(null);
	let connected = $state(false);
	let ended = $state(false);
	let exitCode = $state<number | null>(null);
	let attachError = $state('');

	let term: import('@xterm/xterm').Terminal | null = null;
	let fitAddon: import('@xterm/addon-fit').FitAddon | null = null;
	let client: TerminuSessionClient | null = null;
	let resizeObserver: ResizeObserver | null = null;
	let attachSeq = 0;
	let attachedSessionId = '';

	function setConnected(v: boolean) {
		if (connected !== v) {
			connected = v;
			onconnectionchange?.(v);
		}
	}

	async function attach() {
		const mySeq = ++attachSeq;
		teardownClient();
		ended = false;
		exitCode = null;
		attachError = '';
		if (!wsUrl || !term) return;
		// Switching sessions means a different screen entirely — reset.
		// Reconnecting the SAME session must not: the seq-cursor resume
		// replays only the missed bytes and the screen stays continuous.
		if (attachedSessionId !== sessionId) {
			term.reset();
			attachedSessionId = sessionId;
		}

		const c = new TerminuSessionClient(wsUrl, {
			data: (payload) => {
				// Generation-guarded like every other event: frames already
				// queued in the event loop still fire after a detach, and a
				// stale generation's bytes must never reach the fresh screen.
				if (mySeq !== attachSeq) return;
				term?.write(payload);
			},
			open: () => {
				if (mySeq !== attachSeq) return;
				setConnected(true);
				fitAndResize(c);
			},
			close: () => {
				if (mySeq !== attachSeq) return;
				setConnected(false);
			},
			eof: (code) => {
				if (mySeq !== attachSeq) return;
				ended = true;
				exitCode = code;
				setConnected(false);
				oneof?.(code);
			},
			error: (code, message) => {
				if (mySeq !== attachSeq) return;
				if (code !== 'resync_overflow') attachError = message || code;
			},
			prompt: (p) => {
				if (mySeq !== attachSeq) return;
				onprompt?.({ kind: p.kind, title: p.title });
			},
			promptClear: () => {
				if (mySeq !== attachSeq) return;
				onprompt?.(null);
			}
		});
		client = c;
		c.connect();
	}

	function teardownClient() {
		client?.detach();
		client = null;
		setConnected(false);
	}

	function fitAndResize(c: TerminuSessionClient | null = client) {
		if (!fitAddon || !term || !c) return;
		try {
			fitAddon.fit();
			c.resize(term.cols, term.rows);
		} catch {
			/* zero-geometry during layout transitions */
		}
	}

	// insertText runs the insert-no-enter dance on the pane's own socket —
	// the dispatch path. Returns the outcome verbatim so the composer can
	// surface denials honestly.
	export function insertText(payload: string): Promise<InsertOutcome> {
		if (!client) return Promise.resolve({ outcome: 'denied', reason: 'evidence_unavailable' });
		return client.requestInsert(payload);
	}

	// sendKeys types bytes as ordinary input — the Enter that completes a
	// dispatch, or anything else the UI legitimately types for the operator.
	export function sendKeys(bytes: string) {
		client?.send(bytes);
	}

	export function resync() {
		client?.resync();
	}

	export function focusTerminal() {
		term?.focus();
	}

	onMount(() => {
		let disposed = false;
		(async () => {
			const [{ Terminal }, { FitAddon }] = await Promise.all([
				import('@xterm/xterm'),
				import('@xterm/addon-fit')
			]);
			if (disposed || !termEl) return;
			const t = new Terminal({
				cursorBlink: true,
				fontSize: 13,
				fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
				scrollback: 5000,
				theme: {
					background: '#0d1117',
					foreground: '#e6edf3',
					cursor: '#7d8590',
					selectionBackground: '#264f78'
				}
			});
			const fit = new FitAddon();
			t.loadAddon(fit);
			t.open(termEl);
			t.onData((data) => client?.send(data));
			term = t;
			fitAddon = fit;
			fitAndResize();

			resizeObserver = new ResizeObserver(() => fitAndResize());
			resizeObserver.observe(termEl);

			attach();
		})();
		return () => {
			disposed = true;
			teardownClient();
			resizeObserver?.disconnect();
			term?.dispose();
			term = null;
			fitAddon = null;
		};
	});

	// Re-attach when the target session changes under a live pane.
	$effect(() => {
		void wsUrl;
		void sessionId;
		if (term) attach();
	});
</script>

<div class="terminal-wrap">
	<div class="terminal-statusbar">
		<span class="status-dot" class:live={connected} class:dead={!connected}></span>
		<span class="status-text">
			{#if ended}
				session ended{exitCode !== null ? ` (exit ${exitCode})` : ''}
			{:else if connected}
				connected
			{:else}
				connecting…
			{/if}
		</span>
		{#if attachError}
			<span class="attach-error" title={attachError}>
				<CircleAlert size={13} />
				{attachError}
			</span>
		{/if}
		<button type="button" class="resync-btn" title="Force resync" onclick={resync}>
			<RefreshCw size={13} />
		</button>
	</div>
	<div class="terminal-host" bind:this={termEl}></div>
</div>

<style>
	.terminal-wrap {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		background: #0d1117;
		border-radius: 0.5rem;
		overflow: hidden;
		border: 1px solid var(--color-border, #30363d);
	}
	.terminal-statusbar {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.3rem 0.6rem;
		font-size: 0.72rem;
		font-family: ui-monospace, monospace;
		color: #8b949e;
		background: #161b22;
		border-bottom: 1px solid #30363d;
	}
	.status-dot {
		width: 8px;
		height: 8px;
		border-radius: 9999px;
		flex-shrink: 0;
	}
	.status-dot.live {
		background: #3fb950;
	}
	.status-dot.dead {
		background: #f85149;
	}
	.status-text {
		flex-shrink: 0;
	}
	.attach-error {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
		color: #f85149;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.resync-btn {
		margin-left: auto;
		display: inline-flex;
		padding: 0.15rem;
		color: #8b949e;
		background: none;
		border: none;
		cursor: pointer;
		border-radius: 0.25rem;
	}
	.resync-btn:hover {
		color: #e6edf3;
		background: #30363d;
	}
	.terminal-host {
		flex: 1;
		min-height: 0;
		padding: 0.4rem 0.2rem 0.2rem 0.5rem;
	}
	.terminal-host :global(.xterm) {
		height: 100%;
	}
</style>
