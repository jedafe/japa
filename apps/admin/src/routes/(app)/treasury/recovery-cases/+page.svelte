<script lang="ts">
	import { EntityPage, type EntityPageConfig } from '#lib/components/entity/index.js';
	import type { EntityPageController } from '#lib/components/entity/entity-page.svelte';
	import { treasuryApi } from '#lib/api.js';
	import { t } from '#lib/stores/i18n.svelte.js';
	import { hasPermission } from '#lib/stores/permissions.svelte.js';
	import { Modal } from '#lib/components/ui/modal/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Eye, XCircle } from 'lucide-svelte';

	let controller = $state<EntityPageController | undefined>();
	let writeOffRow = $state<any | null>(null);
	let detail = $state<{ case: any; applications: any[] } | null>(null);
	let note = $state('');
	let error = $state('');
	let busy = $state(false);
	const canView = $derived(hasPermission('treasury.view'));
	const canWriteOff = $derived(hasPermission('treasury.recovery_manage'));

	function formatMinor(minor: number, asset = 'USDC') {
		return `${(Number(minor ?? 0) / 1_000_000).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 6 })} ${asset}`;
	}

	async function openDetail(row: any) {
		error = '';
		const res = await treasuryApi.getRecoveryCase(row.id);
		if (!res.ok || !res.data) { error = ('error' in res ? res.error : undefined) ?? t('common.load_error', 'Failed to load'); return; }
		detail = res.data;
	}

	const config: EntityPageConfig = {
		title: t('backed_recovery.title', 'Backed Recovery Cases'),
		description: t('backed_recovery.desc', 'Fiat tips refunded after treasury-backed stablecoin settlement. Recovery is netted from future platform-controlled inflows; existing non-custodial wallet balances are never frozen or debited.'),
		readonly: true,
		pageSize: 25,
		fields: [{ key: 'id', label: 'ID', type: 'text' }],
		filters: [{ key: 'status', label: t('common.status', 'Status'), options: [
			{ value: 'open', label: t('common.open', 'Open') },
			{ value: 'resolved', label: t('common.resolved', 'Resolved') },
			{ value: 'written_off', label: t('backed_recovery.written_off', 'Written off') }
		] }],
		columns: [
			{ key: 'created_at', sortable: true, label: t('common.created', 'Created'), render: (v: string) => new Date(v).toLocaleString() },
			{ key: 'user_id', sortable: true, sortKey: 'username', label: t('common.user', 'User'), render: (_: string, row: any) => `<span>${row.username ?? ''}</span><br><span class="font-mono text-xs" style="color: var(--color-muted)">${row.email ?? row.user_id}</span>` },
			{ key: 'amount_minor', sortable: true, label: t('backed_recovery.amount', 'Obligation'), render: (v: number, row: any) => formatMinor(v, row.asset) },
			{ key: 'recovered_minor', label: t('backed_recovery.recovered', 'Recovered'), render: (v: number, row: any) => formatMinor(v, row.asset) },
			{ key: 'remaining_minor', label: t('backed_recovery.remaining', 'Remaining'), render: (v: number, row: any) => formatMinor(v, row.asset) },
			{ key: 'status', sortable: true, label: t('common.status', 'Status') },
			{ key: 'asset', label: t('backed_recovery.asset', 'Asset') }
		],
		load: async ({ page, pageSize, q, sort, filter }) => {
			const qs = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
			if (filter.status) qs.set('status', filter.status);
			if (q) qs.set('q', q);
			if (sort) qs.set('sort', sort);
			const res = await treasuryApi.listRecoveryCases(qs.toString());
			if (!res.ok || !res.data) throw new Error(('error' in res ? res.error : undefined) ?? t('common.load_error', 'Failed to load'));
			return { data: res.data.data ?? [], total: res.data.meta?.total ?? 0, totalPages: res.data.meta?.total_pages ?? 1 };
		},
		actions: [
			{ label: t('common.view', 'View'), icon: Eye, onclick: (row) => openDetail(row) },
			{ label: t('backed_recovery.write_off', 'Write off'), icon: XCircle, variant: 'destructive', show: (row) => canWriteOff && row.status === 'open', onclick: (row) => { writeOffRow = row; note = ''; } }
		]
	};

	async function confirmWriteOff() {
		if (!writeOffRow || !note.trim()) return;
		busy = true; error = '';
		const res = await treasuryApi.writeOffRecoveryCase(writeOffRow.id, note.trim());
		busy = false;
		if (!res.ok) { error = res.error ?? t('backed_recovery.writeoff_failed', 'Write-off failed'); return; }
		writeOffRow = null; controller?.reload();
	}
</script>

{#if canView}
	<EntityPage {config} bind:controller />
{:else}
	<p class="text-sm" style="color: var(--color-muted)">{t('common.no_permission', 'You do not have permission to view backed recovery cases.')}</p>
{/if}
{#if error}<p class="mt-4 text-sm" style="color: var(--color-danger)">{error}</p>{/if}

<Modal open={!!writeOffRow} title={t('backed_recovery.write_off', 'Write off')} onclose={() => (writeOffRow = null)}>
	<div class="space-y-3">
		<p class="text-sm" style="color: var(--color-muted)">{t('backed_recovery.writeoff_help', 'Permanently accept the remaining treasury shortfall. This never touches the member wallet. A note is required and is audit-logged.')}</p>
		<textarea class="w-full rounded-lg border p-2" style="border-color: var(--color-border-input)" rows="4" bind:value={note} placeholder={t('common.reason', 'Reason')}></textarea>
	</div>
	{#snippet footer()}
		<Button variant="outline" onclick={() => (writeOffRow = null)}>{t('common.cancel', 'Cancel')}</Button>
		<Button variant="destructive" disabled={busy || !note.trim()} onclick={confirmWriteOff}>{t('backed_recovery.write_off', 'Write off')}</Button>
	{/snippet}
</Modal>

<Modal open={!!detail} title={t('backed_recovery.case_detail', 'Recovery case detail')} onclose={() => (detail = null)}>
	{#if detail}
		{@const row = detail.case}
		<div class="space-y-4 text-sm">
			<div class="grid grid-cols-2 gap-3">
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.user', 'User')}</p><p>{row.username ?? row.user_id}</p><p class="text-xs" style="color: var(--color-muted)">{row.email ?? ''}</p></div>
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.status', 'Status')}</p><p>{row.status}</p></div>
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.amount', 'Obligation')}</p><p>{formatMinor(row.amount_minor, row.asset)}</p></div>
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.remaining', 'Remaining')}</p><p>{formatMinor(row.remaining_minor, row.asset)}</p></div>
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.source', 'Tip')}</p><p class="font-mono text-xs break-all">{row.source_id}</p></div>
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.payment', 'Payment')}</p><p class="font-mono text-xs break-all">{row.payment_id || '—'}</p></div>
			</div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.reason', 'Reason')}</p><p>{row.reason}</p></div>
			{#if row.resolution_note}
				<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.resolution', 'Resolution')}</p><p>{row.resolution_note}</p></div>
			{/if}
			<div>
				<p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.applications', 'Netting applications')}</p>
				{#if detail.applications?.length}
					<div class="mt-2 space-y-2">
						{#each detail.applications as app}
							<div class="rounded-lg border p-2 text-xs" style="border-color: var(--color-border)">
								<span>{formatMinor(app.amount_minor, row.asset)}</span> · <span>{app.status}</span> · <span class="font-mono break-all">{app.source_id}</span>
							</div>
						{/each}
					</div>
				{:else}
					<p class="mt-1 text-xs" style="color: var(--color-muted)">{t('backed_recovery.no_applications', 'No recovery has been netted yet.')}</p>
				{/if}
			</div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('backed_recovery.metadata', 'Evidence metadata')}</p><pre class="mt-1 overflow-auto rounded-lg p-2 text-xs" style="background: var(--color-surface-alt)">{JSON.stringify(row.metadata ?? {}, null, 2)}</pre></div>
		</div>
	{/if}
	{#snippet footer()}
		<Button variant="outline" onclick={() => (detail = null)}>{t('common.close', 'Close')}</Button>
	{/snippet}
</Modal>
