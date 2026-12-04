<script lang="ts">
	import { EntityPage, type EntityPageConfig } from '#lib/components/entity/index.js';
	import type { EntityPageController } from '#lib/components/entity/entity-page.svelte';
	import { walletApi } from '#lib/api.js';
	import { t } from '#lib/stores/i18n.svelte.js';
	import { hasPermission } from '#lib/stores/permissions.svelte.js';
	import { Modal } from '#lib/components/ui/modal/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { RotateCcw, XCircle, Eye } from 'lucide-svelte';

	let controller = $state<EntityPageController | undefined>();
	let writeOffRow = $state<any | null>(null);
	let note = $state('');
	let error = $state('');
	let busy = $state(false);
	const canView = $derived(hasPermission('wallet.admin.credits_refund'));

	const config: EntityPageConfig = {
		title: t('recovery.title', 'Wallet Recovery Cases'),
		description: t('recovery.desc', 'Refund or clawback reversals blocked because the recipient no longer has enough credits. Retry after balance replenishes, or write off with an explicit audit note.'),
		readonly: true,
		pageSize: 25,
		fields: [{ key: 'id', label: 'ID', type: 'text' }],
		filters: [{ key: 'status', label: t('common.status', 'Status'), options: [
			{ value: 'open', label: t('common.open', 'Open') }, { value: 'resolved', label: t('common.resolved', 'Resolved') }, { value: 'written_off', label: t('recovery.written_off', 'Written off') }
		] }],
		viewSnippet: RecoveryCaseView,
		columns: [
			{ key: 'created_at', sortable: true, label: t('common.created', 'Created'), render: (v: string) => new Date(v).toLocaleString() },
			{ key: 'kind', sortable: true, label: t('recovery.kind', 'Kind'), render: (v: string) => v.replaceAll('_', ' ') },
			{ key: 'user_id', sortable: true, sortKey: 'username', label: t('common.user', 'User'), render: (_: string, row: any) => `<span>${row.username ?? ''}</span><br><span class="font-mono text-xs" style="color: var(--color-muted)">${row.email ?? row.user_id}</span>` },
			{ key: 'amount', sortable: true, label: t('recovery.credits', 'Credits') },
			{ key: 'status', sortable: true, label: t('common.status', 'Status') },
			{ key: 'reason', label: t('common.reason', 'Reason') }
		],
		load: async ({ page, pageSize, q, sort, filter }) => {
			const qs = new URLSearchParams({ page: String(page), page_size: String(pageSize) });
			if (filter.status) qs.set('status', filter.status);
			if (q) qs.set('q', q);
			if (sort) qs.set('sort', sort);
			const res = await walletApi.listWalletRecoveryCases(qs.toString());
			if (!res.ok || !res.data) throw new Error(('error' in res ? res.error : undefined) ?? t('common.load_error', 'Failed to load'));
			return { data: res.data.data ?? [], total: res.data.meta?.total ?? 0, totalPages: res.data.meta?.total_pages ?? 1 };
		},
		actions: [
			{ label: t('common.view', 'View'), icon: Eye, onclick: (row, ctx) => ctx?.openView(row) },
			{ label: t('recovery.retry', 'Retry reversal'), icon: RotateCcw, show: (row) => row.status === 'open', onclick: async (row, ctx) => {
				error = ''; const res = await walletApi.retryWalletRecoveryCase(row.id);
				if (!res.ok) error = res.error ?? t('recovery.retry_failed', 'Retry failed'); else ctx?.reload();
			} },
			{ label: t('recovery.write_off', 'Write off'), icon: XCircle, variant: 'destructive', show: (row) => row.status === 'open', onclick: (row) => { writeOffRow = row; note = ''; } }
		]
	};

	async function confirmWriteOff() {
		if (!writeOffRow || !note.trim()) return;
		busy = true; error = '';
		const res = await walletApi.writeOffWalletRecoveryCase(writeOffRow.id, note.trim());
		busy = false;
		if (!res.ok) { error = res.error ?? t('recovery.writeoff_failed', 'Write-off failed'); return; }
		writeOffRow = null; controller?.reload();
	}
</script>

{#if canView}
	<EntityPage {config} bind:controller />
{:else}
	<p class="text-sm" style="color: var(--color-muted)">{t('common.no_permission', 'You do not have permission to manage wallet recovery cases.')}</p>
{/if}
{#if error}<p class="mt-4 text-sm" style="color: var(--color-danger)">{error}</p>{/if}

<Modal open={!!writeOffRow} title={t('recovery.write_off', 'Write off')} onclose={() => (writeOffRow = null)}>
	<div class="space-y-3">
		<p class="text-sm" style="color: var(--color-muted)">{t('recovery.writeoff_help', 'Write off this unrecovered credit amount. A note is required and is stored with the resolution audit trail.')}</p>
		<textarea class="w-full rounded-lg border p-2" style="border-color: var(--color-border-input)" rows="4" bind:value={note} placeholder={t('common.reason', 'Reason')}></textarea>
	</div>
	{#snippet footer()}
		<Button variant="outline" onclick={() => (writeOffRow = null)}>{t('common.cancel', 'Cancel')}</Button>
		<Button variant="destructive" disabled={busy || !note.trim()} onclick={confirmWriteOff}>{t('recovery.write_off', 'Write off')}</Button>
	{/snippet}
</Modal>

{#snippet RecoveryCaseView({ row }: { row: any })}
	<div class="space-y-4 text-sm">
		<div class="grid grid-cols-2 gap-3">
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.user', 'User')}</p><p>{row.username ?? row.user_id}</p><p class="text-xs" style="color: var(--color-muted)">{row.email ?? ''}</p></div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.status', 'Status')}</p><p>{row.status}</p></div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('recovery.kind', 'Kind')}</p><p>{row.kind?.replaceAll('_', ' ')}</p></div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('recovery.credits', 'Credits')}</p><p>{row.amount}</p></div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.created', 'Created')}</p><p>{new Date(row.created_at).toLocaleString()}</p></div>
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('recovery.source', 'Source')}</p><p class="font-mono text-xs break-all">{row.source_id}</p></div>
		</div>
		<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('common.reason', 'Reason')}</p><p>{row.reason}</p></div>
		{#if row.resolution_note}
			<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('recovery.resolution', 'Resolution')}</p><p>{row.resolution_note}</p></div>
		{/if}
		<div><p class="text-xs uppercase" style="color: var(--color-muted)">{t('recovery.metadata', 'Metadata')}</p><pre class="mt-1 overflow-auto rounded-lg p-2 text-xs" style="background: var(--color-surface-alt)">{JSON.stringify(row.metadata ?? {}, null, 2)}</pre></div>
	</div>
{/snippet}
