<script lang="ts">
	// Ref: japaconnect-engineering/sections/128-stablecoin-wallet-custody.md §128.5
	// Booking escrow orchestration panel. The vault creation/signing ceremonies
	// happen in the member's Squads/passkey wallet; this panel carries the exact
	// parameters and records the resulting addresses/signatures with the API.
	import { page } from '$app/state';
	import { api } from '#lib/api/client.js';
	import { t } from '#lib/i18n/index.js';
	import { AlertCircle, CheckCircle2, Copy, ShieldCheck } from 'lucide-svelte';
	import type { ServiceBooking } from '#lib/types/index.js';

	interface Escrow {
		id: string;
		booking_id: string;
		buyer_user_id?: string;
		seller_user_id?: string;
		vault_address: string;
		buyer_address?: string;
		seller_address?: string;
		arbiter_address?: string;
		asset: string;
		amount_minor: number;
		fee_minor: number;
		state: string;
		funded_sig?: string;
		release_sig?: string;
		confirmation_deadline?: string;
		arbiter_decision?: { released_to?: string; note?: string; decided_by?: string } | null;
		created_at?: string;
	}
	interface EscrowSetup {
		escrow_id: string;
		booking_id: string;
		buyer_address: string;
		seller_address: string;
		arbiter_address: string;
		asset: string;
		amount_minor: number;
		fee_minor: number;
	}

	interface Props {
		booking: ServiceBooking;
		viewerId: string;
		onChanged?: () => void | Promise<void>;
	}
	let { booking, viewerId, onChanged }: Props = $props();

	const enabled = $derived(!!(page.data.features as Record<string, boolean> | undefined)?.['feature.escrow_services']);
	const escrowRelevant = $derived(enabled && booking.intent === 'booking' && booking.purchase_mode === 'full');
	const canPrepare = $derived(escrowRelevant && booking.status === 'confirmed');
	let escrow = $state<Escrow | null>(null);
	let setup = $state<EscrowSetup | null>(null);
	let loading = $state(false);
	let busy = $state(false);
	let error = $state('');
	let notice = $state('');
	let vaultInput = $state('');
	let fundingSig = $state('');
	let releaseSig = $state('');
	let refundSig = $state('');
	let refundNote = $state('');
	let disputeReason = $state('');
	let loadedFor = $state('');

	// Render for every full booking that already has an escrow, even after the
	// booking itself is fulfilled/cancelled/disputed — otherwise the parties
	// would lose the only path to finish or recover the vault exactly when the
	// booking lifecycle moves on. The prepare action remains confirmation-gated.
	const eligible = $derived(escrowRelevant && (canPrepare || escrow != null));

	const isBuyer = $derived(!!escrow?.buyer_user_id && escrow.buyer_user_id === viewerId);
	const isSeller = $derived(!!escrow?.seller_user_id && escrow.seller_user_id === viewerId);
	const totalMinor = $derived((escrow?.amount_minor ?? setup?.amount_minor ?? 0) + (escrow?.fee_minor ?? setup?.fee_minor ?? 0));
	const pendingVault = $derived(!escrow?.vault_address || escrow.vault_address.startsWith('pending:'));
	const vaultSetup = $derived<EscrowSetup | null>(
		setup ??
			(escrow?.buyer_address && escrow?.seller_address && escrow?.arbiter_address
				? {
						escrow_id: escrow.id,
						booking_id: escrow.booking_id,
						buyer_address: escrow.buyer_address,
						seller_address: escrow.seller_address,
						arbiter_address: escrow.arbiter_address,
						asset: escrow.asset,
						amount_minor: escrow.amount_minor,
						fee_minor: escrow.fee_minor
					}
				: null)
	);

	function tokenAmount(minor: number): string {
		return `${(minor / 1_000_000).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 6 })} ${escrow?.asset ?? setup?.asset ?? 'USDC'}`;
	}
	function idem(key: string) {
		return { 'Idempotency-Key': `${booking.id}:escrow:${key}` };
	}
	async function copy(text: string) {
		try {
			await navigator.clipboard.writeText(text);
			notice = t('escrow.copied', 'Copied');
		} catch {
			error = t('escrow.copy_failed', 'Copy failed — select and copy the value manually.');
		}
	}
	async function load() {
		if (!escrowRelevant || loading) return;
		loading = true;
		error = '';
		const res = await api.get<Escrow[]>(`/me/escrows?booking_id=${encodeURIComponent(booking.id)}`);
		loading = false;
		if (res.error) {
			// Feature/RBAC pilot gates can legitimately make the route unavailable;
			// keep the booking usable and surface no noisy hard failure.
			if (res.error.status === 403 || res.error.status === 404) return;
			error = res.error.message;
			return;
		}
		escrow = res.data?.[0] ?? null;
	}
	$effect(() => {
		if (booking.id !== loadedFor) {
			loadedFor = booking.id;
			escrow = null;
			setup = null;
			error = '';
			notice = '';
			void load();
		}
	});
	async function afterMutation() {
		await load();
		await onChanged?.();
	}
	async function run(action: () => Promise<{ error: { message?: string } | null }>) {
		busy = true;
		error = '';
		notice = '';
		const res = await action();
		if (res.error) {
			error = res.error.message ?? t('bookings.action_failed', 'Action failed');
			busy = false;
			return;
		}
		busy = false;
		await afterMutation();
	}
	async function prepare() {
		await run(async () => {
			const res = await api.post<EscrowSetup>('/me/escrows', { booking_id: booking.id }, idem('prepare'));
			if (!res.error) setup = res.data;
			return res;
		});
	}
	async function registerVault() {
		const id = escrow?.id;
		if (!id || !vaultInput.trim()) return;
		await run(() =>
			api.post(`/me/escrows/${id}/vault`, { vault_address: vaultInput.trim() }, idem('vault'))
		);
		vaultInput = '';
	}
	async function markFunded() {
		const id = escrow?.id;
		if (!id || !fundingSig.trim()) return;
		await run(() =>
			api.post(`/me/escrows/${id}/funded`, { tx_signature: fundingSig.trim() }, idem('funded'))
		);
		fundingSig = '';
	}
	async function confirmRelease(withSig = false) {
		const id = escrow?.id;
		if (!id) return;
		const sig = withSig ? releaseSig.trim() : '';
		await run(() =>
			api.post(`/me/escrows/${id}/confirm-release`, { release_sig: sig }, idem(`release:${sig || 'authorize'}`))
		);
		releaseSig = '';
	}
	async function refund() {
		const id = escrow?.id;
		if (!id) return;
		await run(() =>
			api.post(`/me/escrows/${id}/refund`, {
				release_sig: refundSig.trim(),
				note: refundNote.trim()
			}, idem(`refund:${refundSig.trim() || 'authorize'}`))
		);
		refundSig = '';
		refundNote = '';
	}
	async function dispute() {
		const id = escrow?.id;
		if (!id || !disputeReason.trim()) return;
		await run(() =>
			api.post(`/me/escrows/${id}/dispute`, { reason: disputeReason.trim() }, idem('dispute'))
		);
		disputeReason = '';
	}
</script>

{#if eligible}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="flex items-start justify-between gap-3">
			<div>
				<h2 class="inline-flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
					<ShieldCheck size={16} /> {t('escrow.heading', 'Secure escrow')}
				</h2>
				<p class="mt-1 text-xs text-[var(--color-muted)]">
					{t('escrow.hint', 'Funds sit in a 2-of-3 Squads vault controlled by buyer, seller, and the platform arbiter.')}
				</p>
			</div>
			{#if escrow}
				<span class="rounded-full bg-[var(--color-surface-subtle)] px-2 py-1 text-xs font-medium capitalize text-[var(--color-text)]">
					{t(`escrow.state_${escrow.state}`, escrow.state.replaceAll('_', ' '))}
				</span>
			{/if}
		</div>

		{#if error}
			<p class="mt-3 flex items-center gap-2 rounded-[var(--radius)] bg-red-500/10 px-3 py-2 text-xs text-red-500" role="alert">
				<AlertCircle size={14} /> {error}
			</p>
		{/if}
		{#if notice}
			<p class="mt-3 flex items-center gap-2 rounded-[var(--radius)] bg-emerald-500/10 px-3 py-2 text-xs text-emerald-600">
				<CheckCircle2 size={14} /> {notice}
			</p>
		{/if}

		{#if loading}
			<p class="mt-3 text-xs text-[var(--color-muted)]">{t('common.loading', 'Loading…')}</p>
		{:else if !escrow && canPrepare}
			<div class="mt-3">
				<button type="button" disabled={busy} onclick={prepare}
					class="rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-sm font-medium text-[var(--color-primary-contrast)] hover:bg-[var(--color-primary-hover)] disabled:opacity-50">
					{t('escrow.prepare', 'Prepare escrow vault')}
				</button>
			</div>
		{:else if !escrow}
			<p class="mt-3 text-xs text-[var(--color-muted)]">
				{t('escrow.waiting_confirmation', 'Escrow becomes available after the provider confirms this booking.')}
			</p>
		{:else}
			<dl class="mt-3 grid grid-cols-2 gap-3 text-sm sm:grid-cols-3">
				<div><dt class="text-xs text-[var(--color-muted)]">{t('escrow.seller_amount', 'Seller amount')}</dt><dd>{tokenAmount(escrow.amount_minor)}</dd></div>
				<div><dt class="text-xs text-[var(--color-muted)]">{t('escrow.platform_fee', 'Platform fee')}</dt><dd>{tokenAmount(escrow.fee_minor)}</dd></div>
				<div><dt class="text-xs text-[var(--color-muted)]">{t('escrow.total_required', 'Funding required')}</dt><dd class="font-medium">{tokenAmount(totalMinor)}</dd></div>
			</dl>

			{#if vaultSetup}
				<div class="mt-3 space-y-2 rounded-[var(--radius)] bg-[var(--color-surface-subtle)] p-3 text-xs">
					<p class="font-medium text-[var(--color-text)]">{t('escrow.vault_params', 'External-ceremony pilot: these registry identities and the 2-of-3 quorum describe the vault. Automated in-browser signing is not available yet; use the platform-approved ceremony before registering a vault address.')}</p>
					{#each [['buyer', vaultSetup.buyer_address], ['seller', vaultSetup.seller_address], ['arbiter', vaultSetup.arbiter_address]] as row}
						<div class="flex items-center gap-2">
							<span class="w-14 capitalize text-[var(--color-muted)]">{row[0]}</span>
							<code class="min-w-0 flex-1 truncate">{row[1]}</code>
							<button type="button" aria-label={t('escrow.copy', 'Copy')} onclick={() => copy(row[1])}><Copy size={13} /></button>
						</div>
					{/each}
				</div>
			{/if}

			{#if escrow.state === 'funding'}
				<div class="mt-3 space-y-3">
					{#if pendingVault}
						<label class="block text-xs font-medium text-[var(--color-muted)]" for="escrow-vault">{t('escrow.vault_address', 'Squads vault address')}</label>
						<div class="flex gap-2">
							<input id="escrow-vault" bind:value={vaultInput} class="min-w-0 flex-1 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 font-mono text-xs" placeholder={t('escrow.vault_ph', 'Vault PDA')} />
							<button type="button" disabled={busy || !vaultInput.trim()} onclick={registerVault} class="rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2 text-xs font-medium">{t('escrow.register_vault', 'Register vault')}</button>
						</div>
					{:else}
						<div class="rounded-[var(--radius)] bg-[var(--color-surface-subtle)] p-2 text-xs">
							<span class="text-[var(--color-muted)]">{t('escrow.vault', 'Vault')}</span>
							<code class="ms-2 break-all">{escrow.vault_address}</code>
						</div>
						<label class="block text-xs font-medium text-[var(--color-muted)]" for="escrow-funding-sig">{t('escrow.funding_sig', 'Funding transaction signature')}</label>
						<div class="flex gap-2">
							<input id="escrow-funding-sig" bind:value={fundingSig} class="min-w-0 flex-1 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 font-mono text-xs" placeholder={t('escrow.sig_ph', 'Transaction signature')} />
							<button type="button" disabled={busy || !fundingSig.trim()} onclick={markFunded} class="rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-xs font-medium text-[var(--color-primary-contrast)]">{t('escrow.mark_funded', 'Mark funded')}</button>
						</div>
					{/if}
				</div>
			{:else if escrow.state === 'funded'}
				<div class="mt-3 space-y-3">
					{#if isBuyer}
						<button type="button" disabled={busy} onclick={() => confirmRelease(false)} class="rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-sm font-medium text-[var(--color-primary-contrast)]">
							{t('escrow.confirm_delivery', 'Confirm delivery')}
						</button>
					{/if}
					{#if isBuyer || isSeller}
						<div class="grid gap-2 sm:grid-cols-[1fr_auto]">
							<input bind:value={refundNote} class="rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-xs" placeholder={t('escrow.refund_note_ph', 'Refund note (optional)')} />
							<button type="button" disabled={busy} onclick={refund} class="rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2 text-xs font-medium text-[var(--color-text)]">
								{t('escrow.authorize_refund', 'Authorize refund')}
							</button>
						</div>
						<div class="flex gap-2">
							<input bind:value={disputeReason} class="min-w-0 flex-1 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-xs" placeholder={t('escrow.dispute_reason_ph', 'Reason for dispute')} />
							<button type="button" disabled={busy || !disputeReason.trim()} onclick={dispute} class="rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2 text-xs font-medium text-[var(--color-danger)]">
								{t('escrow.dispute', 'Dispute')}
							</button>
						</div>
					{/if}
				</div>
			{:else if escrow.state === 'release_pending' || escrow.state === 'refund_pending'}
				<div class="mt-3 space-y-2">
					<p class="text-xs text-[var(--color-muted)]">
						{t('escrow.execution_pending', 'Authorization is recorded. Complete the 2-of-3 transaction in Squads, then submit the executed signature.')}
					</p>
					<div class="flex gap-2">
						<input bind:value={releaseSig} class="min-w-0 flex-1 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 font-mono text-xs" placeholder={t('escrow.executed_sig_ph', 'Executed transaction signature')} />
						{#if escrow.state === 'release_pending'}
							<button type="button" disabled={busy || !releaseSig.trim() || !isBuyer} onclick={() => confirmRelease(true)} class="rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-xs font-medium text-[var(--color-primary-contrast)]">{t('escrow.complete_release', 'Complete release')}</button>
						{:else}
							<button type="button" disabled={busy || !releaseSig.trim()} onclick={() => { refundSig = releaseSig; refund(); }} class="rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-xs font-medium text-[var(--color-primary-contrast)]">{t('escrow.complete_refund', 'Complete refund')}</button>
						{/if}
					</div>
				</div>
			{:else if escrow.state === 'disputed'}
				<p class="mt-3 rounded-[var(--radius)] bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
					{t('escrow.disputed_hint', 'This escrow is frozen while the platform arbiter reviews the dispute.')}
				</p>
			{:else}
				<p class="mt-3 rounded-[var(--radius)] bg-emerald-500/10 px-3 py-2 text-xs text-emerald-600">
					{escrow.state === 'released' ? t('escrow.released_hint', 'Escrow released to the seller.') : t('escrow.refunded_hint', 'Escrow refunded to the buyer.')}
				</p>
			{/if}

			{#if escrow.funded_sig || escrow.release_sig}
				<div class="mt-3 space-y-1 text-xs text-[var(--color-muted)]">
					{#if escrow.funded_sig}<div>{t('escrow.funding_tx', 'Funding tx')}: <code class="break-all">{escrow.funded_sig}</code></div>{/if}
					{#if escrow.release_sig}<div>{t('escrow.execution_tx', 'Execution tx')}: <code class="break-all">{escrow.release_sig}</code></div>{/if}
				</div>
			{/if}
		{/if}
	</section>
{/if}
