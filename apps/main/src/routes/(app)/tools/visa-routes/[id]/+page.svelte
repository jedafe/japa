<script lang="ts">
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { Route, ArrowLeft, ExternalLink, DollarSign, Map, RefreshCw, AlertTriangle, ClipboardCheck, GitCompare, Clock } from 'lucide-svelte';
	import type { PageData } from './$types';
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { toolOgCard } from '#lib/seo/og.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));

	/**
	 * Visa Route detail page — Section 90, ADR-098.
	 *
	 * Ref: japaconnect-engineering/sections/90-visa-route-comparison.md
	 */
	let { data }: { data: PageData } = $props();

	const route = $derived(data.route!);

	const title = $derived(`${route.name} — ${t('visa_routes.title', 'Visa Route Comparison')}`);
	const description = $derived(route.eligibility_summary ?? t('visa_routes.subtitle', 'Compare visa routes side by side.'));
	// Section 26 — self-referencing canonical on the clean ID URL (origin +
	// pathname, never the query-string form) so filtered hits consolidate.
	const canonical = $derived(`${siteOrigin}/tools/visa-routes/${route.id}`);
	// HowTo JSON-LD built from the route requirements (Section 26 — visa
	// detail pages expose application steps); FAQPage covers the
	// eligibility summary when no stepwise requirements exist.
	const visaJsonLd = $derived.by(() => {
		const steps = Object.entries(route.requirements ?? {})
			.filter(([, v]) => v != null && String(v).trim() !== '')
			.map(([k, v], i) => ({
				'@type': 'HowToStep',
				position: i + 1,
				name: k.replace(/_/g, ' '),
				text: String(v)
			}));
		if (steps.length > 0) {
			return JSON.stringify({
				'@context': 'https://schema.org',
				'@type': 'HowTo',
				name: route.name,
				description,
				step: steps
			});
		}
		if (route.eligibility_summary) {
			return JSON.stringify({
				'@context': 'https://schema.org',
				'@type': 'FAQPage',
				mainEntity: [
					{
						'@type': 'Question',
						name: `Who is eligible for ${route.name}?`,
						acceptedAnswer: { '@type': 'Answer', text: route.eligibility_summary }
					}
				]
			});
		}
		return data.jsonLd ? JSON.stringify(data.jsonLd) : '';
	});

	function formatFee(fee: number | null | undefined): string {
		if (fee == null) return '—';
		return new Intl.NumberFormat('en-US', {
			style: 'currency',
			currency: 'USD',
			maximumFractionDigits: 0
		}).format(fee);
	}

	function formatProcessingDays(days: number | null | undefined, sampleCount: number | null | undefined): string {
		if (days == null) return '—';
		const base = `${Math.round(days)} ${t('visa_routes.days', 'days')}`;
		if (sampleCount != null && sampleCount > 0) {
			return `${base} (${sampleCount} ${t('visa_routes.reports', 'reports')})`;
		}
		return base;
	}
</script>

<!-- Canonical + JSON-LD mean this page is meant to rank — robots
     noindex/nofollow would contradict that and waste the markup. -->
<SeoHead
	{title}
	{description}
	{canonical}
	jsonLd={visaJsonLd}
	ogImage={toolOgCard(page.url.origin, page.url.pathname)}
/>

<div class="mx-auto w-full max-w-3xl">
	<div class="mx-4 border-b border-[var(--color-border)] px-4 py-3">
		<a
			href="/tools/visa-routes"
			class="inline-flex items-center gap-1.5 text-sm text-[var(--color-muted)] hover:text-[var(--color-text)]"
		>
			<ArrowLeft class="rtl:-scale-x-100" size={16} />
			{t('visa_routes.back', 'Back to visa routes')}
		</a>
	</div>

	<div class="p-4 space-y-4">
		<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-5">
			<div class="flex items-start gap-3">
				<div class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
					<Route size={20} />
				</div>
				<div class="min-w-0 flex-1">
					<h1 class="text-lg font-semibold text-[var(--color-text)]">{route.name}</h1>
					<span class="inline-flex items-center rounded-full bg-[var(--color-surface-subtle)] px-2 py-0.5 text-xs text-[var(--color-muted)]">
						{route.visa_category}
					</span>
				</div>
			</div>

			{#if route.eligibility_summary}
				<p class="mt-4 text-sm text-[var(--color-text-subtle)] whitespace-pre-line">{route.eligibility_summary}</p>
			{/if}
		</div>

		<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 space-y-3">
			<h2 class="text-sm font-semibold text-[var(--color-text)]">{t('visa_routes.overview', 'Route overview')}</h2>
			<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
				<div class="flex items-start gap-2">
					<DollarSign size={16} class="mt-0.5 text-[var(--color-muted)]" />
					<div>
						<span class="text-xs text-[var(--color-muted)]">{t('visa_routes.fee', 'Typical fee')}</span>
						<p class="text-sm text-[var(--color-text)]">{formatFee(route.typical_fee_usd)}</p>
					</div>
				</div>
				<div class="flex items-start gap-2">
					<Map size={16} class="mt-0.5 text-[var(--color-muted)]" />
					<div>
						<span class="text-xs text-[var(--color-muted)]">{t('visa_routes.path_to_pr', 'Path to PR')}</span>
						<p class="text-sm text-[var(--color-text)]">{route.path_to_pr || '—'}</p>
					</div>
				</div>
				<div class="flex items-start gap-2">
					<RefreshCw size={16} class="mt-0.5 text-[var(--color-muted)]" />
					<div>
						<span class="text-xs text-[var(--color-muted)]">{t('visa_routes.renewal_terms', 'Renewal terms')}</span>
						<p class="text-sm text-[var(--color-text)]">{route.renewal_terms || '—'}</p>
					</div>
				</div>
				<div class="flex items-start gap-2">
					<AlertTriangle size={16} class="mt-0.5 text-[var(--color-muted)]" />
					<div>
						<span class="text-xs text-[var(--color-muted)]">{t('visa_routes.restrictions', 'Restrictions')}</span>
						<p class="text-sm text-[var(--color-text)]">{route.restrictions || '—'}</p>
					</div>
				</div>
				<!-- §83 typical processing time (median reported) -->
				<div class="flex items-start gap-2">
					<Clock size={16} class="mt-0.5 text-[var(--color-muted)]" />
					<div>
						<span class="text-xs text-[var(--color-muted)]">{t('visa_routes.processing_time', 'Processing time')}</span>
						<p class="text-sm text-[var(--color-text)]">{formatProcessingDays(route.typical_processing_days, route.processing_sample_count)}</p>
					</div>
				</div>
			</div>
		</div>

		<div class="flex flex-wrap items-center gap-3">
			{#if route.gov_source_url}
				<a
					href={route.gov_source_url}
					target="_blank"
					rel="noopener noreferrer"
					class="inline-flex items-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-[var(--color-primary-contrast)] hover:opacity-90"
				>
					{t('visa_routes.view_source', 'View official source')}
					<ExternalLink class="rtl:-scale-x-100" size={14} />
				</a>
			{/if}
			<a
				href="/compare?type=visa-types&preselect={encodeURIComponent(route.id)}"
				class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] hover:border-[var(--color-primary)] hover:text-[var(--color-primary-text)]"
			>
				<GitCompare size={16} />
				{t('visa_routes.compare', 'Compare this route')}
			</a>
			<!-- §70 checklist deep link — checklist_guide_id is only
			     populated when the linked guide is published, so the
			     deep link can never land on a dead checklist. route_id
			     preserves this comparison as the checklist's back-context;
			     without a published guide it still backfills the
			     selector's destination + visa type. -->
			<a
				href={route.checklist_guide_id ? `/tools/visa-checklist?guide_id=${encodeURIComponent(route.checklist_guide_id)}&route_id=${encodeURIComponent(route.id)}` : `/tools/visa-checklist?route_id=${encodeURIComponent(route.id)}`}
				class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] hover:border-[var(--color-primary)] hover:text-[var(--color-primary-text)]"
			>
				<ClipboardCheck size={16} />
				{t('visa_routes.to_checklist', 'Document checklist')}
			</a>
		</div>
	</div>
</div>
