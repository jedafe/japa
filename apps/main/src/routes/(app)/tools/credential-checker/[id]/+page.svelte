<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { toolOgCard } from '#lib/seo/og.js';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { ArrowLeft, BadgeCheck, Route, Clock, DollarSign, MapPin } from 'lucide-svelte';
	import CredentialPathwayDetailPanel from '#lib/components/tools/CredentialPathwayDetailPanel.svelte';
	import type { PageData } from './$types';

	/**
	 * Credential pathway detail page — the deep-link target of the
	 * editorial guide CTA (conventions/guide-tool-binding.md). Renders the
	 * pathway header facts plus the shared detail panel (description,
	 * steps, links, community notes, note form).
	 *
	 * Ref: japaconnect-engineering/sections/94-credential-checker.md
	 */
	let { data }: { data: PageData } = $props();

	const detail = $derived(data.detail);
	const authed = $derived(data.authed);
	const pathway = $derived(detail.pathway);

	const corridor = $derived(
		pathway.issuing_space_name && pathway.destination_space_name
			? `${pathway.issuing_space_name} → ${pathway.destination_space_name}`
			: (pathway.destination_space_name ?? '')
	);
	const title = $derived(
		`${pathway.profession_name}${corridor ? ` — ${corridor}` : ''}`
	);
	const description = $derived(
		t(
			'credential_checker.detail_seo_description',
			'Credential recognition pathway — regulatory body, steps, timeline, cost, and community notes.'
		)
	);
</script>

<SeoHead {title} {description} ogImage={toolOgCard(page.url.origin, page.url.pathname)} />

<div class="mx-auto max-w-3xl px-4 py-6">
	<a href="/tools/credential-checker" class="inline-flex items-center gap-1 text-sm text-[var(--color-muted)] hover:text-[var(--color-text)]">
		<ArrowLeft size={15} class="rtl:-scale-x-100" />
		{t('credential_checker.back_to_tool', 'All credential pathways')}
	</a>

	<div class="mt-4 overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
		<div class="flex items-start gap-3 p-4">
			<span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<BadgeCheck size={18} />
			</span>
			<div class="min-w-0">
				<h1 class="text-lg font-semibold text-[var(--color-text)]">
					{pathway.profession_name}
				</h1>
				<p class="mt-0.5 text-sm text-[var(--color-muted)]">
					{pathway.regulatory_body}
				</p>
				<div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--color-muted)]">
					<span class="flex items-center gap-1">
						<Route size={12} />
						{pathway.pathway_type}
					</span>
					{#if pathway.timeline_estimate}
						<span class="flex items-center gap-1">
							<Clock size={12} />
							{pathway.timeline_estimate}
						</span>
					{/if}
					{#if pathway.cost_estimate_usd}
						<span class="flex items-center gap-1">
							<DollarSign size={12} />
							{pathway.cost_estimate_usd}
						</span>
					{/if}
					{#if corridor}
						<span class="flex items-center gap-1">
							<MapPin size={12} />
							{corridor}
						</span>
					{/if}
				</div>
			</div>
		</div>

		<div class="space-y-4 border-t border-[var(--color-border)] p-4">
			<CredentialPathwayDetailPanel {pathway} notes={detail.notes} {authed} />
		</div>
	</div>
</div>
