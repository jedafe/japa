<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { toolOgCard } from '#lib/seo/og.js';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { ArrowLeft, FileBadge } from 'lucide-svelte';
	import EcaGuideDetailPanel from '#lib/components/tools/EcaGuideDetailPanel.svelte';
	import { currencySymbol } from '#lib/utils/currency.js';
	import type { PageData } from './$types';

	/**
	 * ECA guide detail page — the deep-link target of the editorial guide
	 * CTA (conventions/guide-tool-binding.md). Renders the guide header
	 * facts plus the shared detail panel (steps, documents, community
	 * reports, share-your-experience form).
	 *
	 * Ref: japaconnect-engineering/sections/109-eca-guide.md
	 */
	let { data }: { data: PageData } = $props();

	const detail = $derived(data.detail);
	const authed = $derived(data.authed);
	const guide = $derived(detail.guide);

	// Human label for a purpose enum value — the same i18n keys the list
	// page uses, falling back to the raw value so unknown backend values
	// still render something readable.
	function purposeLabel(purpose: string): string {
		const key = `eca_guide.purpose_${purpose}`;
		const label = t(key, '');
		return label || purpose.replaceAll('_', ' ');
	}

	// Fee display — managed symbol prefix; skips the prefix when the fee
	// string already embeds the code (e.g. "200 USD"). currencies arrives
	// via the root layout data, same as the list page.
	function feeText(currency: string | null | undefined, fee: string | null | undefined): string {
		if (!fee) return '';
		const c = currency?.trim().toUpperCase();
		if (c && fee.toUpperCase().includes(c)) return fee;
		const sym = currencySymbol(c, data.currencies) || c || '';
		return sym ? `${sym} ${fee}` : fee;
	}

	const providerName = $derived(guide.provider_name ?? guide.provider_slug ?? 'ECA provider');
	const title = $derived(
		`${providerName} — ${purposeLabel(guide.purpose)}${guide.destination_space_name ? ` — ${guide.destination_space_name}` : ''}`
	);
	const description = $derived(
		t(
			'eca_guide.detail_seo_description',
			'Step-by-step credential evaluation pathway with community-verified fee and turnaround reports.'
		)
	);
</script>

<SeoHead {title} {description} ogImage={toolOgCard(page.url.origin, page.url.pathname)} />

<div class="mx-auto max-w-3xl px-4 py-6">
	<a href="/tools/eca-guide" class="inline-flex items-center gap-1 text-sm text-[var(--color-muted)] hover:text-[var(--color-text)]">
		<ArrowLeft size={15} class="rtl:-scale-x-100" />
		{t('eca_guide.back_to_tool', 'All ECA guides')}
	</a>

	<div class="mt-4 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
		<div class="flex items-start gap-3 p-4">
			<span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<FileBadge size={18} />
			</span>
			<div class="min-w-0">
				<h1 class="text-lg font-semibold text-[var(--color-text)]">
					{providerName} — {purposeLabel(guide.purpose)}
				</h1>
				<div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-[var(--color-muted)]">
					{#if guide.destination_space_name}
						<span>{guide.destination_space_name}</span>
					{/if}
					{#if guide.fee_estimate}
						<span>{feeText(guide.currency, guide.fee_estimate)}</span>
					{/if}
					{#if guide.timeline_estimate}
						<span>{guide.timeline_estimate}</span>
					{/if}
				</div>
			</div>
		</div>

		<div class="border-t border-[var(--color-border)] p-4">
			<EcaGuideDetailPanel {detail} {authed} />
		</div>
	</div>
</div>
