<script lang="ts">
	// Ref: .jeos/specs/2026-12-19-control-agent-console.md — state-first
	// dispatch delivery. The dialog performs the insert-no-enter dance on
	// the attached terminal socket and records the delivery truth back to
	// the platform: dispatched on applied+Enter, pending-with-reason on
	// denial (the job stays retryable), delivery_failed only when the
	// operator explicitly gives up.
	import { api } from '#lib/api.js';
	import { insertDenialText } from '#lib/terminu/types.js';
	import { X, Send, LoaderCircle, TriangleAlert } from 'lucide-svelte';

	export interface ConsoleJob {
		id: string;
		workflow: string;
		goal: string;
		params: Record<string, unknown>;
		kickoff: string;
		client_operation_id: string;
		status: string;
		session_ref: string | null;
		error: string | null;
		created_at: string;
		dispatched_at: string | null;
	}

	let {
		job,
		terminalConnected = false,
		sessionLabel = '',
		insertText,
		sendKeys,
		onclose,
		onsettled
	}: {
		job: ConsoleJob;
		terminalConnected: boolean;
		sessionLabel: string;
		insertText: (payload: string) => Promise<{ outcome: 'applied' | 'denied'; context?: string; reason?: string }>;
		sendKeys: (bytes: string) => void;
		onclose: () => void;
		onsettled: () => void;
	} = $props();

	let kickoff = $state('');
	let dispatching = $state(false);
	let denial = $state('');
	let done = $state<'dispatched' | null>(null);
	let patchError = $state('');

	// Initialize editable kickoff from the job — the operator may trim it
	// pre-dispatch; the row stores the final text (PATCHed before insert).
	$effect(() => {
		kickoff = job.kickoff;
		denial = '';
		done = null;
		patchError = '';
	});

	const kickoffSingleLine = $derived(!/[\r\n]/.test(kickoff));
	const kickoffValid = $derived(kickoff.trim().length > 0 && kickoffSingleLine && kickoff.length <= 4000);

	async function persistKickoffIfEdited(): Promise<boolean> {
		if (kickoff === job.kickoff) return true;
		const res = await api<{ data: ConsoleJob }>(`/control/console-jobs/${job.id}`, {
			method: 'PATCH',
			body: { kickoff }
		});
		if (!res.ok) {
			patchError = res.error;
			return false;
		}
		return true;
	}

	async function dispatch() {
		if (dispatching || !kickoffValid) return;
		dispatching = true;
		denial = '';
		patchError = '';
		try {
			if (!(await persistKickoffIfEdited())) return;

			const result = await insertText(kickoff);
			if (result.outcome === 'applied') {
				// The grant released the kickoff bytes into the composer — the
				// Enter keystroke that submits it travels as ordinary input,
				// exactly as the operator typing it (ADR-015: insert-no-enter).
				sendKeys('\r');
				const res = await api(`/control/console-jobs/${job.id}`, {
					method: 'PATCH',
					body: { status: 'dispatched', session_ref: sessionLabel || null }
				});
				if (res.ok) {
					done = 'dispatched';
					onsettled();
				} else {
					// Bytes are already in the terminal — the truth is the job
					// DID dispatch; a PATCH failure here is a recording problem,
					// surfaced as such rather than misreporting the delivery.
					patchError = `delivered to the terminal, but recording the outcome failed: ${res.error}`;
					done = 'dispatched';
					onsettled();
				}
			} else {
				// Denial is not failure — nothing was typed, the job stays
				// pending and retryable. The reason is surfaced verbatim.
				denial = insertDenialText(result.reason ?? '');
			}
		} finally {
			dispatching = false;
		}
	}
</script>

<div class="dialog-backdrop" role="presentation" onclick={(e) => e.target === e.currentTarget && onclose()}>
	<div class="dialog" role="dialog" aria-modal="true" aria-label="Dispatch job to terminal">
		<div class="dialog-head">
			<h3>Dispatch to terminal</h3>
			<button type="button" class="icon-btn" onclick={onclose} aria-label="Close"><X size={16} /></button>
		</div>

		<div class="field">
			<span class="label">Goal</span>
			<p class="goal-text">{job.goal}</p>
		</div>

		<div class="field">
			<label class="label" for="kickoff-edit">Kickoff — single line, typed into the agent composer</label>
			<textarea
				id="kickoff-edit"
				class="kickoff-input"
				rows="3"
				bind:value={kickoff}
				disabled={dispatching || done !== null}
			></textarea>
			{#if !kickoffSingleLine}
				<p class="hint error">the terminal insert path accepts no line breaks — flatten to one line</p>
			{:else}
				<p class="hint">{kickoff.length} / 4000 bytes · idempotency key <code>{job.client_operation_id.slice(0, 8)}…</code> is embedded — the agent reuses it verbatim on every write</p>
			{/if}
		</div>

		{#if denial}
			<div class="banner warn">
				<TriangleAlert size={15} />
				<div>
					<strong>Insertion denied — nothing was typed.</strong>
					<p>{denial}. The job stays pending; you can retry, or click into the terminal and paste the kickoff manually.</p>
				</div>
			</div>
		{/if}
		{#if patchError}
			<div class="banner warn"><TriangleAlert size={15} /><p>{patchError}</p></div>
		{/if}
		{#if done}
			<div class="banner ok">
				<strong>Dispatched.</strong> The kickoff is in the agent's composer. Work product lands in the platform as the agent writes — watch the terminal and the surfaces it publishes to.
			</div>
		{/if}

		<div class="dialog-foot">
			<button type="button" class="btn ghost" onclick={onclose}>{done ? 'Close' : 'Cancel'}</button>
			{#if !done}
				<button
					type="button"
					class="btn primary"
					disabled={!terminalConnected || !kickoffValid || dispatching}
					title={terminalConnected ? '' : 'terminal is not connected'}
					onclick={dispatch}
				>
					{#if dispatching}<LoaderCircle size={15} class="spin" />{:else}<Send size={15} />{/if}
					{dispatching ? 'Inserting…' : 'Dispatch'}
				</button>
			{/if}
		</div>
	</div>
</div>

<style>
	.dialog-backdrop {
		position: fixed;
		inset: 0;
		background: rgba(0, 0, 0, 0.55);
		display: flex;
		align-items: center;
		justify-content: center;
		z-index: 60;
		padding: 1rem;
	}
	.dialog {
		width: 100%;
		max-width: 34rem;
		background: var(--color-card, #161b22);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.75rem;
		padding: 1.1rem 1.25rem;
		display: flex;
		flex-direction: column;
		gap: 0.9rem;
		max-height: 90vh;
		overflow-y: auto;
	}
	.dialog-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	.dialog-head h3 {
		font-size: 1rem;
		font-weight: 600;
	}
	.icon-btn {
		background: none;
		border: none;
		color: var(--color-muted-foreground, #8b949e);
		cursor: pointer;
		padding: 0.25rem;
		border-radius: 0.3rem;
	}
	.icon-btn:hover {
		color: var(--color-foreground, #e6edf3);
	}
	.field .label {
		font-size: 0.75rem;
		font-weight: 500;
		color: var(--color-muted-foreground, #8b949e);
		display: block;
		margin-bottom: 0.3rem;
	}
	.goal-text {
		font-size: 0.85rem;
		margin: 0;
		white-space: pre-wrap;
	}
	.kickoff-input {
		width: 100%;
		font-family: ui-monospace, monospace;
		font-size: 0.78rem;
		background: var(--color-background, #0d1117);
		color: var(--color-foreground, #e6edf3);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.4rem;
		padding: 0.5rem 0.6rem;
		resize: vertical;
	}
	.hint {
		font-size: 0.7rem;
		color: var(--color-muted-foreground, #8b949e);
		margin: 0.3rem 0 0;
	}
	.hint.error {
		color: var(--color-danger, #f85149);
	}
	.hint code {
		font-size: 0.68rem;
	}
	.banner {
		display: flex;
		gap: 0.5rem;
		align-items: flex-start;
		font-size: 0.8rem;
		border-radius: 0.4rem;
		padding: 0.55rem 0.7rem;
	}
	.banner p {
		margin: 0.15rem 0 0;
	}
	.banner.warn {
		background: color-mix(in srgb, var(--color-warning, #d29922) 12%, transparent);
		border: 1px solid color-mix(in srgb, var(--color-warning, #d29922) 40%, transparent);
		color: var(--color-warning, #d29922);
	}
	.banner.warn p {
		color: var(--color-foreground, #e6edf3);
	}
	.banner.ok {
		background: color-mix(in srgb, var(--color-success, #3fb950) 12%, transparent);
		border: 1px solid color-mix(in srgb, var(--color-success, #3fb950) 40%, transparent);
		color: var(--color-success, #3fb950);
	}
	.dialog-foot {
		display: flex;
		justify-content: flex-end;
		gap: 0.5rem;
	}
	.btn {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		font-size: 0.82rem;
		font-weight: 500;
		border-radius: 0.4rem;
		padding: 0.45rem 0.9rem;
		cursor: pointer;
		border: 1px solid transparent;
	}
	.btn.ghost {
		background: none;
		border-color: var(--color-border, #30363d);
		color: var(--color-foreground, #e6edf3);
	}
	.btn.primary {
		background: var(--color-primary, #1f6feb);
		color: #fff;
	}
	.btn.primary:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
	:global(.spin) {
		animation: spin 1s linear infinite;
	}
	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}
</style>
