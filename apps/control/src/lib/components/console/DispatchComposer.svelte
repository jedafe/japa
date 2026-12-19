<script lang="ts">
	// Ref: .jeos/specs/2026-12-19-control-agent-console.md — the dispatch
	// composer. Writes the work into the platform as state first (the
	// console_jobs row IS the state-first contract), then hands the job to
	// the dispatch dialog for terminal delivery. Context never travels
	// through the PTY — the agent pulls the brief through its MCP tools.
	import { api } from '#lib/api.js';
	import { LoaderCircle, CirclePlus } from 'lucide-svelte';
	import type { ConsoleJob } from './DispatchDialog.svelte';

	export interface ConsoleWorkflowField {
		key: string;
		label: string;
		type: string;
		required: boolean;
		placeholder?: string;
		options?: string[];
	}
	export interface ConsoleWorkflow {
		key: string;
		label: string;
		description: string;
		fields: ConsoleWorkflowField[];
		template: string;
	}

	let {
		workflows = [],
		onprepared
	}: {
		workflows?: ConsoleWorkflow[];
		onprepared: (job: ConsoleJob) => void;
	} = $props();

	let workflowKey = $state('');
	let goal = $state('');
	let params = $state<Record<string, string>>({});
	let preparing = $state(false);
	let error = $state('');

	const workflow = $derived(workflows.find((w) => w.key === workflowKey) ?? null);

	// Reset params when the workflow changes so stale keys never leak
	// across workflow shapes.
	$effect(() => {
		void workflowKey;
		params = {};
	});

	const canSubmit = $derived(
		!!workflow &&
			goal.trim().length > 0 &&
			!preparing &&
			(workflow.fields ?? []).every((f) => !f.required || (params[f.key] ?? '').trim().length > 0)
	);

	async function prepare() {
		if (!canSubmit || !workflow) return;
		preparing = true;
		error = '';
		try {
			const res = await api<ConsoleJob>('/control/console-jobs', {
				method: 'POST',
				body: { workflow: workflow.key, goal: goal.trim(), params }
			});
			if (res.ok) {
				onprepared(res.data);
				goal = '';
				params = {};
			} else {
				error = res.error;
			}
		} finally {
			preparing = false;
		}
	}
</script>

<div class="composer">
	<h3 class="composer-title"><CirclePlus size={15} /> New dispatch</h3>

	<label class="flabel" for="wf-select">Workflow</label>
	<select id="wf-select" class="input" bind:value={workflowKey}>
		<option value="" disabled>choose a playbook…</option>
		{#each workflows as w (w.key)}
			<option value={w.key}>{w.label}</option>
		{/each}
	</select>
	{#if workflow}
		<p class="wf-desc">{workflow.description}</p>
	{/if}

	{#if workflow}
		{#each workflow.fields as f (f.key)}
			<label class="flabel" for="wf-field-{f.key}">{f.label}{f.required ? ' *' : ''}</label>
			{#if f.type === 'select'}
				<select id="wf-field-{f.key}" class="input" bind:value={params[f.key]}>
					<option value="">—</option>
					{#each f.options ?? [] as opt (opt)}
						<option value={opt}>{opt}</option>
					{/each}
				</select>
			{:else}
				<input
					id="wf-field-{f.key}"
					class="input"
					type="text"
					placeholder={f.placeholder ?? ''}
					bind:value={params[f.key]}
				/>
			{/if}
		{/each}
	{/if}

	<label class="flabel" for="wf-goal">Goal</label>
	<textarea
		id="wf-goal"
		class="input goal"
		rows="3"
		placeholder="what the agent should publish or accomplish — it reads the full brief through its platform tools"
		bind:value={goal}
	></textarea>

	{#if error}<p class="error-text">{error}</p>{/if}

	<button type="button" class="btn primary" disabled={!canSubmit} onclick={prepare}>
		{#if preparing}<LoaderCircle size={14} class="spin" />{:else}<CirclePlus size={14} />{/if}
		Prepare dispatch
	</button>
</div>

<style>
	.composer {
		display: flex;
		flex-direction: column;
		gap: 0.45rem;
	}
	.composer-title {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		font-size: 0.85rem;
		font-weight: 600;
		margin: 0 0 0.2rem;
	}
	.flabel {
		font-size: 0.72rem;
		font-weight: 500;
		color: var(--color-muted-foreground, #8b949e);
		margin-top: 0.25rem;
	}
	.input {
		width: 100%;
		font-size: 0.82rem;
		background: var(--color-background, #0d1117);
		color: var(--color-foreground, #e6edf3);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.4rem;
		padding: 0.42rem 0.6rem;
	}
	.input.goal {
		resize: vertical;
		font-family: inherit;
	}
	.wf-desc {
		font-size: 0.72rem;
		color: var(--color-muted-foreground, #8b949e);
		margin: 0;
	}
	.error-text {
		font-size: 0.75rem;
		color: var(--color-danger, #f85149);
		margin: 0;
	}
	.btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 0.4rem;
		font-size: 0.82rem;
		font-weight: 500;
		border-radius: 0.4rem;
		padding: 0.45rem 0.9rem;
		cursor: pointer;
		border: 1px solid transparent;
		margin-top: 0.4rem;
	}
	.btn.primary {
		background: var(--color-primary, #1f6feb);
		color: #fff;
	}
	.btn.primary:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}
</style>
