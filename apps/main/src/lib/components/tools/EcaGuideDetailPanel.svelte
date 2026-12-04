<script lang="ts">
	import { api } from '#lib/api/client.js';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { ExternalLink, Timer } from 'lucide-svelte';
	import VerifiedBadge from '#lib/components/ui/VerifiedBadge.svelte';
	import type { EcaGuideDetail } from '#lib/types/index.js';

	/**
	 * EcaGuideDetailPanel — the full detail surface for one ECA guide:
	 * pathway steps, documents/accepted-for, official/editorial links,
	 * community reports, and the share-your-experience form (§109).
	 *
	 * Shared by the inline expansion on /tools/eca-guide and the deep-link
	 * detail page /tools/eca-guide/[id] (guide-tool-binding.md — the
	 * editorial CTA resolves here). State is internal so both hosts mount
	 * it as-is; collapsing/re-expanding remounts and resets the form.
	 *
	 * Ref: japaconnect-engineering/sections/109-eca-guide.md
	 */
	let { detail, authed }: { detail: EcaGuideDetail; authed: boolean } = $props();

	// Community update form state — the step selector submits the stable
	// step_id read from the effective projection (guide-tool-binding.md);
	// the index rides along as display context.
	let updateFee = $state('');
	let updateDays = $state<number | ''>('');
	let updateStep = $state<number | ''>('');
	let updateNote = $state('');
	let submittingUpdate = $state(false);
	let updateSuccess = $state(false);
	let updateError = $state('');

	const inputCls =
		'w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm text-[var(--color-text)]';

	// documents_required is a plain string list per the API contract, but
	// legacy/admin-authored rows may carry {document, notes} objects —
	// render either shape without breaking.
	function docLabel(doc: unknown): string {
		if (typeof doc === 'string') return doc;
		if (doc && typeof doc === 'object') {
			const d = doc as { document?: string; notes?: string };
			return [d.document, d.notes].filter(Boolean).join(' — ');
		}
		return '';
	}

	async function submitUpdate() {
		if (!authed) return;
		submittingUpdate = true;
		updateError = '';
		// Stable step identity (guide-tool-binding.md) — the id is the
		// authoritative locator; the index stays as display context.
		const stepId =
			updateStep === ''
				? undefined
				: (detail?.guide?.pathway_steps?.[updateStep] as { step_id?: unknown } | undefined)?.step_id;
		const res = await api.post<{ id: string; status: string }>(`/eca/guides/${detail.guide.id}/updates`, {
			fee_estimate: updateFee || undefined,
			turnaround_days: updateDays === '' ? undefined : updateDays,
			note: updateNote || undefined,
			step_index: updateStep === '' ? undefined : updateStep,
			step_id: typeof stepId === 'string' && stepId ? stepId : undefined
		});
		submittingUpdate = false;
		if (!res.error) {
			updateSuccess = true;
			updateFee = '';
			updateDays = '';
			updateNote = '';
			updateStep = '';
		} else {
			updateError = res.error.message || t('eca_guide.update_failed', 'Could not submit your report.');
		}
	}
</script>

<!-- Pathway steps -->
{#if detail.guide.pathway_steps?.length}
	<div class="mb-4 space-y-3">
		{#each detail.guide.pathway_steps as step (step.step)}
			<div class="flex gap-3">
				<div class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)]/10 text-xs font-semibold text-[var(--color-primary-text)]">
					{step.step}
				</div>
				<div>
					<div class="text-sm font-medium text-[var(--color-text)]">{step.title}</div>
					{#if step.detail}
						<div class="mt-0.5 text-xs text-[var(--color-muted)]">{step.detail}</div>
					{/if}
					{#if step.duration}
						<div class="mt-0.5 flex items-center gap-1 text-xs text-[var(--color-muted)]"><Timer size={11} class="rtl:-scale-x-100" />{step.duration}</div>
					{/if}
				</div>
			</div>
		{/each}
	</div>
{/if}

<!-- Documents required -->
{#if detail.guide.documents_required?.length}
	<div class="mb-3">
		<div class="mb-1 text-xs font-semibold uppercase text-[var(--color-muted)]">
			{t('eca_guide.documents', 'Documents required')}
		</div>
		<div class="flex flex-wrap gap-1">
			{#each detail.guide.documents_required as doc, i (i)}
				<span class="rounded bg-[var(--color-surface-subtle)] px-2 py-0.5 text-xs text-[var(--color-text)]">{docLabel(doc)}</span>
			{/each}
		</div>
	</div>
{/if}

<!-- Accepted-for programs (§109: which programs this provider
     is accepted for at the destination) -->
{#if detail.guide.accepted_for?.length}
	<div class="mb-3">
		<div class="mb-1 text-xs font-semibold uppercase text-[var(--color-muted)]">
			{t('eca_guide.accepted_for', 'Accepted for')}
		</div>
		<div class="flex flex-wrap gap-1">
			{#each detail.guide.accepted_for as prog, i (i)}
				<span class="rounded bg-[var(--color-surface-subtle)] px-2 py-0.5 text-xs text-[var(--color-text)]">{prog}</span>
			{/each}
		</div>
	</div>
{/if}

{#if detail.guide.official_url}
	<a href={detail.guide.official_url} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-xs underline text-[var(--color-primary-text)]">
		<ExternalLink size={11} class="rtl:-scale-x-100" />
		{t('eca_guide.official', 'Official website')}
	</a>
{/if}

<!-- §109 editorial cross-link — the in-depth guide that
     claims this tool row (guide_slug on the detail DTO). -->
{#if detail.guide.guide_slug}
	<a href="/guide/{detail.guide.guide_slug}" class="ms-3 inline-flex items-center gap-1 text-xs underline text-[var(--color-primary-text)]">
		<ExternalLink size={11} class="rtl:-scale-x-100" />
		{t('eca_guide.read_guide', 'Read the in-depth guide')}
	</a>
{/if}

<!-- Community updates -->
{#if detail.updates.length > 0}
	<div class="mt-4 border-t border-[var(--color-border)] pt-3">
		<div class="mb-2 text-xs font-semibold uppercase text-[var(--color-muted)]">
			{t('eca_guide.community', 'Community reports')}
		</div>
		{#each detail.updates as update (update.id)}
			<div class="mb-2 text-xs text-[var(--color-text)]">
				<span class="inline-flex items-center gap-1 font-medium">{update.user_name ?? t('eca_guide.anon_member', 'Member')}<VerifiedBadge verified={update.user_verified} type={update.user_verification_type} size={12} /></span>
				{#if update.fee_estimate}
					· {t('eca_guide.paid_fmt', 'paid {fee}', { fee: update.fee_estimate })}
				{/if}
				{#if update.turnaround_days}
					· {t('eca_guide.turnaround_fmt', '{days}d turnaround', { days: update.turnaround_days })}
				{/if}
				{#if update.note}
					<p class="mt-0.5 text-[var(--color-muted)]">{update.note}</p>
				{/if}
			</div>
		{/each}
	</div>
{/if}

<!-- Submit update -->
{#if authed}
	{#if updateSuccess}
		<p class="mt-3 text-xs text-[var(--color-success)]">
			{t('eca_guide.update_thanks', 'Thanks — your report is pending review.')}
		</p>
	{:else}
		<div class="mt-4 border-t border-[var(--color-border)] pt-3">
			<div class="mb-2 text-xs font-semibold uppercase text-[var(--color-muted)]">
				{t('eca_guide.share', 'Share your experience')}
			</div>
			<div class="grid grid-cols-1 gap-2 sm:grid-cols-4">
				<input type="text" bind:value={updateFee} placeholder={t('eca_guide.fee_placeholder', 'Fee paid (e.g. $230 CAD)')} class="{inputCls} text-sm" />
				<input type="number" bind:value={updateDays} placeholder={t('eca_guide.days_placeholder', 'Turnaround (days)')} class="{inputCls} text-sm" min="0" />
				<select bind:value={updateStep} class="{inputCls} text-sm" aria-label={t('eca_guide.step_label', 'Step (optional)')}>
					<option value="">{t('eca_guide.step_placeholder', 'Step (optional)')}</option>
					{#each detail.guide.pathway_steps ?? [] as step, i (i)}
						<option value={i}>{step.step}. {step.title}</option>
					{/each}
				</select>
				<input type="text" bind:value={updateNote} maxlength={500} placeholder={t('eca_guide.note_placeholder', 'Short note (optional)')} class="{inputCls} text-sm" />
			</div>
			<button
				class="mt-2 inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)] hover:border-[var(--color-primary)] disabled:opacity-50"
				onclick={submitUpdate}
				disabled={submittingUpdate || (!updateFee && updateDays === '' && !updateNote)}
			>
				{submittingUpdate ? t('eca_guide.submitting', 'Submitting…') : t('eca_guide.submit', 'Submit report')}
			</button>
			{#if updateError}
				<p class="mt-2 text-xs text-[var(--color-danger)]">{updateError}</p>
			{/if}
		</div>
	{/if}
{:else}
	<a href="/login?redirect={encodeURIComponent(page.url.pathname)}" class="mt-3 inline-block text-xs underline text-[var(--color-primary-text)]">
		{t('eca_guide.signin_to_share', 'Sign in to share your experience')}
	</a>
{/if}
