<script lang="ts">
	// /escrows — §128.5 arbitration and execution-proof queue.
	import { t } from '#lib/stores/i18n.svelte.js';
	import { escrowApi } from '#lib/api.js';
	import PageHeader from '#lib/components/layout/page-header.svelte';
	import { Card, CardContent } from '#lib/components/ui/card/index.js';
	import { DataTable } from '#lib/components/ui/data-table/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Modal } from '#lib/components/ui/modal/index.js';
	import { Search } from 'lucide-svelte';

	type Escrow = {
		id: string; booking_id: string; buyer_user_id?: string; seller_user_id?: string;
		vault_address: string; asset: string; amount_minor: number; fee_minor: number;
		state: string; booking_status?: string; booking_intent?: string; service_title?: string; organization_name?: string; funded_sig?: string; release_sig?: string; confirmation_deadline?: string;
		arbiter_decision?: { released_to?: string; note?: string } | null; created_at?: string;
	};

	let rows = $state<Escrow[]>([]);
	let loading = $state(true);
	let errorMessage = $state('');
	let page = $state(0);
	let pageSize = $state(20);
	let totalRows = $state(0);
	let totalPages = $state(1);
	let stateFilter = $state('');
	let selected = $state<Escrow | null>(null);
	let viewOpen = $state(false);
	let releasedTo = $state<'buyer' | 'seller'>('seller');
	let note = $state('');
	let releaseSig = $state('');
	let busy = $state(false);

	function short(v?: string) { return v ? (v.length > 18 ? `${v.slice(0, 8)}…${v.slice(-6)}` : v) : '—'; }
	function minor(v: number, asset = 'USDC') { return `${(v / 1_000_000).toLocaleString(undefined, { maximumFractionDigits: 6 })} ${asset}`; }
	async function loadRows() {
		loading = true; errorMessage = '';
		const params = new URLSearchParams({ page_size: String(pageSize), offset: String(page * pageSize) });
		if (stateFilter) params.set('state', stateFilter);
		const res = await escrowApi.list(params.toString());
		loading = false;
		if (!res.ok) { errorMessage = res.error; return; }
		rows = res.data?.data ?? [];
		const total = res.data?.meta?.total ?? 0;
		totalRows = total;
		totalPages = Math.max(1, Math.ceil(total / pageSize));
	}
	let rulingIdemKey = $state('');
	function open(row: Escrow) {
		selected = row; viewOpen = true; note = ''; releaseSig = ''; rulingIdemKey = crypto.randomUUID();
		releasedTo = row.arbiter_decision?.released_to === 'buyer' ? 'buyer' : 'seller';
	}
	async function submitRuling(phase2 = false) {
		if (!selected) return;
		busy = true; errorMessage = '';
		const body = phase2
			? { release_sig: releaseSig.trim() }
			: { released_to: releasedTo, note: note.trim() };
		const key = rulingIdemKey || crypto.randomUUID();
		const res = phase2 && selected.state !== 'disputed'
			? await escrowApi.complete(selected.id, releaseSig.trim(), key)
			: await escrowApi.arbitrate(selected.id, body, key);
		busy = false;
		if (!res.ok) { errorMessage = res.error; return; }
		viewOpen = false;
		await loadRows();
	}

	const columns = [
		{ key: 'id', label: t('app.escrows.col_id', 'Escrow'), render: (v: string) => `<span class="font-mono text-xs">${short(v)}</span>` },
		{ key: 'service_title', label: t('app.escrows.col_service', 'Service'), render: (v: string, r: Escrow) => `${v || '—'}<span class="block font-mono text-xs text-muted-foreground">${short(r.booking_id)}</span>` },
		{ key: 'state', label: t('app.escrows.col_state', 'State'), render: (v: string) => `<span class="inline-flex rounded-full border px-2 py-0.5 text-xs font-medium">${v.replaceAll('_', ' ')}</span>` },
		{ key: 'amount_minor', label: t('app.escrows.col_amount', 'Seller amount'), render: (v: number, r: Escrow) => minor(v, r.asset) },
		{ key: 'fee_minor', label: t('app.escrows.col_fee', 'Fee'), render: (v: number, r: Escrow) => minor(v, r.asset) },
		{ key: 'confirmation_deadline', label: t('app.escrows.col_deadline', 'Deadline'), render: (v?: string) => v ? new Date(v).toLocaleString() : '—' },
		{ key: 'created_at', label: t('app.escrows.col_created', 'Created'), render: (v?: string) => v ? new Date(v).toLocaleDateString() : '—' }
	];
	const actions = [
		{ label: t('app.escrows.view_arbitrate', 'View / arbitrate'), onclick: (row: Escrow) => open(row) }
	];

	loadRows();
</script>

<svelte:head><title>{t('app.escrows.title', 'Service Escrows')} — Admin</title></svelte:head>
<PageHeader title={t('app.escrows.title', 'Service Escrows')} description={t('app.escrows.desc', 'Squads 2-of-3 service escrow arbitration and execution tracking')} />

<div class="space-y-6">
	{#if errorMessage}<div class="rounded-lg border border-danger bg-danger-50 px-4 py-3 text-sm text-danger-700">{errorMessage}</div>{/if}
	<Card><CardContent>
		<div class="flex flex-wrap items-end gap-4">
			<div>
				<label class="mb-1 block text-sm font-medium" for="escrow-state">{t('app.escrows.filter_state', 'State')}</label>
				<select id="escrow-state" bind:value={stateFilter} onchange={() => { page = 0; loadRows(); }} class="w-52 rounded-md border border-input bg-surface px-3 py-2 text-sm">
					<option value="">{t('common.all', 'All')}</option>
					<option value="funding">funding</option><option value="funded">funded</option>
					<option value="release_pending">release pending</option><option value="refund_pending">refund pending</option>
					<option value="disputed">disputed</option><option value="released">released</option><option value="refunded">refunded</option>
				</select>
			</div>
			<Button onclick={() => { page = 0; loadRows(); }}><Search class="size-4" />{t('common.filter', 'Filter')}</Button>
		</div>
	</CardContent></Card>
	<Card><CardContent>
		<DataTable {columns} data={rows} serverSide bind:page bind:pageSize {totalRows} {totalPages} pageSizeOptions={[10,20,50]} {actions} {loading}
			onpagechange={(p) => { page = p; loadRows(); }} onpagesizechange={() => { page = 0; loadRows(); }} emptyMessage={t('app.escrows.empty', 'No escrows found')} />
	</CardContent></Card>
</div>

<Modal bind:open={viewOpen} title={t('app.escrows.detail_title', 'Escrow detail')} size="lg">
	{#if selected}
		<div class="space-y-4 text-sm">
			<dl class="grid grid-cols-2 gap-3">
				<div><dt class="text-xs text-muted-foreground">Escrow</dt><dd class="font-mono text-xs">{selected.id}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Service / booking</dt><dd>{selected.service_title || '—'}<span class="block font-mono text-xs">{selected.booking_id}</span></dd></div>
				<div><dt class="text-xs text-muted-foreground">Booking state</dt><dd>{selected.booking_status || '—'} / {selected.booking_intent || '—'}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Organization</dt><dd>{selected.organization_name || 'Individual provider'}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Buyer user</dt><dd class="font-mono text-xs">{selected.buyer_user_id}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Seller user</dt><dd class="font-mono text-xs">{selected.seller_user_id}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Vault</dt><dd class="break-all font-mono text-xs">{selected.vault_address}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Amount / fee</dt><dd>{minor(selected.amount_minor, selected.asset)} / {minor(selected.fee_minor, selected.asset)}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Funding tx</dt><dd class="break-all font-mono text-xs">{selected.funded_sig || '—'}</dd></div>
				<div><dt class="text-xs text-muted-foreground">Execution tx</dt><dd class="break-all font-mono text-xs">{selected.release_sig || '—'}</dd></div>
			</dl>
			{#if selected.arbiter_decision?.note}<div class="rounded-md bg-muted p-3 text-xs">{selected.arbiter_decision.note}</div>{/if}
			{#if selected.state === 'disputed'}
				<div class="space-y-3 border-t pt-4">
					<h3 class="font-medium">{t('app.escrows.ruling', 'Record ruling')}</h3>
					<select bind:value={releasedTo} class="w-full rounded-md border border-input bg-surface px-3 py-2 text-sm">
						<option value="seller">{t('app.escrows.release_seller', 'Release to seller')}</option>
						<option value="buyer">{t('app.escrows.refund_buyer', 'Refund to buyer')}</option>
					</select>
					<textarea bind:value={note} rows="3" class="w-full rounded-md border border-input bg-surface px-3 py-2 text-sm" placeholder={t('app.escrows.note_ph', 'Ruling note')}></textarea>
					<Button disabled={busy} onclick={() => submitRuling(false)}>{t('app.escrows.save_ruling', 'Save ruling')}</Button>
				</div>
			{/if}
			{#if selected.state === 'disputed' || selected.state === 'release_pending' || selected.state === 'refund_pending'}
				<div class="space-y-2 border-t pt-3">
					<p class="text-xs text-muted-foreground">{t('app.escrows.phase2_hint', 'After the Squads ceremony executes, submit the transaction signature.')}</p>
					<input bind:value={releaseSig} class="w-full rounded-md border border-input bg-surface px-3 py-2 font-mono text-xs" placeholder={t('app.escrows.sig_ph', 'Executed transaction signature')} />
					<Button disabled={busy || !releaseSig.trim()} onclick={() => submitRuling(true)}>{t('app.escrows.complete_execution', 'Complete execution')}</Button>
				</div>
			{:else if selected.state !== 'disputed'}
				<p class="text-xs text-muted-foreground">{t('app.escrows.no_action', 'No execution action is available in this state.')}</p>
			{/if}
		</div>
	{/if}
</Modal>
