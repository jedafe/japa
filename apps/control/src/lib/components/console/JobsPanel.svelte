<script lang="ts">
	// Ref: .jeos/specs/2026-12-19-control-agent-console.md — dispatch truth,
	// never agent progress. This table tracks the delivery of kickoffs into
	// the terminal; what the agent then produces is visible on the platform
	// surfaces it writes to, not here.
	import { api, apiList } from '#lib/api.js';
	import DataTable from '#lib/components/DataTable.svelte';
	import { confirmDialog } from '@japaconnect/ui';
	import type { DataTableColumn, DataTableRowAction } from '#lib/api/types.js';
	import { escapeHtml } from '#lib/utils.js';
	import { Send, Ban, Trash2, Eraser } from 'lucide-svelte';
	import type { ConsoleJob } from './DispatchDialog.svelte';

	let {
		ondispatch,
		onjobschanged
	}: {
		ondispatch: (job: ConsoleJob) => void;
		onjobschanged?: () => void;
	} = $props();

	let jobs = $state<ConsoleJob[]>([]);
	let total = $state(0);
	let page = $state(1);
	let pageSize = $state(10);
	let loading = $state(false);
	let statusFilter = $state('');
	let search = $state('');
	let searchTimer: ReturnType<typeof setTimeout> | null = null;
	let actionError = $state('');

	export async function refresh() {
		loading = true;
		try {
			const qs = new URLSearchParams();
			qs.set('page', String(page));
			qs.set('limit', String(pageSize));
			if (statusFilter) qs.set('status', statusFilter);
			if (search.trim()) qs.set('q', search.trim());
			const res = await apiList<ConsoleJob[]>(`/control/console-jobs?${qs}`);
			if (res.ok) {
				jobs = Array.isArray(res.data) ? res.data : [];
				total = (res.meta?.total as number) ?? jobs.length;
			}
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		void page;
		void pageSize;
		void statusFilter;
		refresh();
	});

	function onSearchInput(v: string) {
		search = v;
		if (searchTimer) clearTimeout(searchTimer);
		searchTimer = setTimeout(() => {
			page = 1;
			refresh();
		}, 350);
	}

	function statusBadge(status: string): string {
		const colors: Record<string, string> = {
			pending: 'var(--color-warning, #d29922)',
			dispatched: 'var(--color-success, #3fb950)',
			delivery_failed: 'var(--color-danger, #f85149)',
			cancelled: 'var(--color-muted-foreground, #8b949e)'
		};
		const c = colors[status] ?? '#8b949e';
		return `<span style="display:inline-flex;align-items:center;gap:0.3rem;font-size:0.72rem"><span style="width:7px;height:7px;border-radius:9999px;background:${c}"></span>${escapeHtml(status.replace('_', ' '))}</span>`;
	}

	const columns: DataTableColumn[] = [
		{
			key: 'created_at',
			label: 'Created',
			sortable: true,
			render: (v) => `<span style="font-size:0.72rem;white-space:nowrap">${escapeHtml(new Date(v as string).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }))}</span>`
		},
		{ key: 'workflow', label: 'Workflow', sortable: true, render: (v) => `<code style="font-size:0.72rem">${escapeHtml(String(v))}</code>` },
		{
			key: 'goal',
			label: 'Goal',
			render: (v) => {
				const s = String(v ?? '');
				return `<span style="font-size:0.75rem" title="${escapeHtml(s)}">${escapeHtml(s.length > 70 ? s.slice(0, 70) + '…' : s)}</span>`;
			}
		},
		{ key: 'status', label: 'Status', sortable: true, render: (v) => statusBadge(String(v)) }
	];

	const rowActions: DataTableRowAction[] = [
		{
			label: 'Dispatch',
			icon: Send,
			onClick: (row) => ondispatch(row as unknown as ConsoleJob),
			hidden: (row) => (row as unknown as ConsoleJob).status !== 'pending'
		},
		{
			label: 'Cancel',
			icon: Ban,
			onClick: (row) => cancelJob(row as unknown as ConsoleJob),
			hidden: (row) => (row as unknown as ConsoleJob).status !== 'pending' && row.status !== 'delivery_failed'
		},
		{
			label: 'Delete',
			icon: Trash2,
			variant: 'destructive',
			onClick: (row) => deleteJob(row as unknown as ConsoleJob)
		}
	];

	async function cancelJob(row: ConsoleJob) {
		if (!(await confirmDialog('Cancel this pending dispatch? The kickoff will never be delivered.', { title: 'Cancel dispatch', confirmLabel: 'Cancel job' }))) return;
		const res = await api(`/control/console-jobs/${row.id}`, {
			method: 'PATCH',
			body: { status: 'cancelled' }
		});
		if (!res.ok) actionError = res.error;
		await refresh();
		onjobschanged?.();
	}

	async function deleteJob(row: ConsoleJob) {
		if (!(await confirmDialog("Remove this row from the ledger? This only affects the console's delivery record — never the agent's work product.", { title: 'Delete dispatch row', confirmLabel: 'Delete' }))) return;
		const res = await api(`/control/console-jobs/${row.id}`, { method: 'DELETE' });
		if (!res.ok) actionError = res.error;
		await refresh();
		onjobschanged?.();
	}

	async function clearFinished() {
		if (!(await confirmDialog('Remove all dispatched, delivery-failed, and cancelled rows? Pending rows — undelivered intent — are never cleared.', { title: 'Clear finished rows', confirmLabel: 'Clear finished' }))) return;
		const res = await api('/control/console-jobs/clear', { method: 'POST', body: {} });
		if (!res.ok) actionError = res.error;
		await refresh();
		onjobschanged?.();
	}
</script>

<div class="jobs-panel">
	<div class="jobs-head">
		<h3 class="jobs-title">Dispatch ledger</h3>
		<div class="jobs-controls">
			<input
				class="input search"
				type="search"
				placeholder="search goals…"
				value={search}
				oninput={(e) => onSearchInput(e.currentTarget.value)}
			/>
			<select class="input filter" bind:value={statusFilter} onchange={() => (page = 1)}>
				<option value="">all states</option>
				<option value="pending">pending</option>
				<option value="dispatched">dispatched</option>
				<option value="delivery_failed">delivery failed</option>
				<option value="cancelled">cancelled</option>
			</select>
			<button type="button" class="btn ghost" title="Remove all finished rows — pending rows are never cleared" onclick={clearFinished}>
				<Eraser size={14} />
			</button>
		</div>
	</div>
	{#if actionError}<p class="error-text">{actionError}</p>{/if}
	<DataTable
		{columns}
		rows={jobs}
		totalRows={total}
		bind:page
		bind:pageSize
		{rowActions}
		{loading}
		selectable={false}
		emptyMessage="No dispatches yet — prepare one above"
	/>
</div>


<style>
	.jobs-panel {
		display: flex;
		flex-direction: column;
		gap: 0.5rem;
		min-width: 0;
	}
	.jobs-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		flex-wrap: wrap;
	}
	.jobs-title {
		font-size: 0.85rem;
		font-weight: 600;
		margin: 0;
	}
	.jobs-controls {
		display: flex;
		align-items: center;
		gap: 0.4rem;
	}
	.input {
		font-size: 0.78rem;
		background: var(--color-background, #0d1117);
		color: var(--color-foreground, #e6edf3);
		border: 1px solid var(--color-border, #30363d);
		border-radius: 0.4rem;
		padding: 0.35rem 0.55rem;
	}
	.input.search {
		width: 10rem;
	}
	.btn {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		font-size: 0.78rem;
		border-radius: 0.4rem;
		padding: 0.35rem 0.55rem;
		cursor: pointer;
		border: 1px solid var(--color-border, #30363d);
		background: none;
		color: var(--color-foreground, #e6edf3);
	}
	.error-text {
		font-size: 0.75rem;
		color: var(--color-danger, #f85149);
		margin: 0;
	}
</style>
