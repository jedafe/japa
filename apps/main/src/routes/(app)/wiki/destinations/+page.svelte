<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { ogCardUrl } from '#lib/seo/og.js';
	import { breadcrumbJsonLd } from '#lib/seo/breadcrumbs.js';
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// §80 Hub UX: the dedicated destination directory — explore map,
	// featured carousel, region filter chips, photo-first card grid,
	// crawlable numbered pagination. Moved off the /wiki landing, which is
	// now the pure hub.
	import { t, siteName } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { goto } from '$app/navigation';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import AutocompleteSelect from '#lib/components/ui/AutocompleteSelect.svelte';
	import { CardRail, PaginationControls } from '#lib/components/ui/index.js';
	import WikiDestinationCard from '#lib/components/wiki/WikiDestinationCard.svelte';
	import { destinationArt } from '#lib/components/wiki/wikiHub.js';
	import WikiRequestCard from '#lib/components/wiki/WikiRequestCard.svelte';
	import type { WikiDestination, WikiTypeItem } from '#lib/types/index.js';
	import { page } from '$app/state';
	import { ArrowRight, Globe, MapPin } from 'lucide-svelte';
	import { flagUrl } from '#lib/utils/flags.js';
	import { ExploreMapBlock } from '@japaconnect/landing-blocks';
	import { browser } from '$app/env';
	import { apiBaseUrl } from '#lib/api/client.js';
	import type { PageData } from './$types';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	const fetchCtx = $derived(
		browser ? { fetch, apiBase: apiBaseUrl, surface: 'main' as const } : undefined
	);
	const exploreProps = {
		headline: '',
		subtitle: '',
		geo_source: 'api' as const,
		pin_limit: 10,
		show_toolbar: false,
		show_legend: false,
		show_region_filter: false,
		show_col_index: false,
		// Bottom partitioning keeps the overlay-only quick-stats child from
		// reserving an empty left aside; the hidden panels never render.
		aside_position: 'bottom' as const,
		stats_position: 'overlay' as const
	};

	let { data }: { data: PageData } = $props();

	// Broken/expired slide media descends the destinationArt fallback chain
	// (photo → logo → flag → no panel) rather than showing the browser's
	// broken-image glyph — same contract as WikiDestinationCard.
	let failedArt = $state(new Set<string>());

	const chain = $derived(data.chain ?? []);
	const galleryType = $derived(
		chain.find((t) => t.space_type_slug === 'country') ?? chain[1] ?? chain[0] ?? null
	);
	const hubs = $derived(data.hubDestinations ?? []);
	const activeRegion = $derived(data.region ?? '');
	const activeHub = $derived(hubs.find((h) => h.name === activeRegion) ?? null);
	const totalPages = $derived(Math.max(1, Math.ceil((data.total ?? 0) / (data.pageSize ?? 24))));

	function typeLabel(wt: WikiTypeItem): string {
		return t(`wiki.type_${wt.space_type_slug}`, wt.label ?? wt.space_type_name);
	}

	function toAutocompleteItem(d: WikiDestination): AutocompleteItem {
		return { id: d.slug, label: d.name, sublabel: d.geo_code ?? '' };
	}

	// Destination-scoped search — the grid toolbar's direct-navigation picker.
	async function searchAll(q: string): Promise<AutocompleteItem[]> {
		const query = q.trim();
		if (!query) return [];
		try {
			const usp = new URLSearchParams({
				has_wiki: 'false',
				q: query,
				...(galleryType ? { level: galleryType.space_type_slug } : {})
			});
			if (data.hasContent) usp.set('has_content', 'true');
			const res = await api.get<WikiDestination[]>(`/wiki/destinations?${usp.toString()}`);
			return (res.data ?? []).map(toAutocompleteItem);
		} catch {
			return [];
		}
	}

	function onSelectDestination(item: AutocompleteItem) {
		if (item.id) goto(`/wiki/${encodeURIComponent(item.id)}`);
	}

	// URL-driven filtering — every control navigates, the server re-renders.
	function paramsUrl(next: { sort?: string; region?: string; page?: number; q?: string }): string {
		const usp = new URLSearchParams();
		const s = next.sort ?? data.sort;
		const r = next.region ?? activeRegion;
		const p = next.page ?? 1;
		const q = next.q ?? data.q ?? '';
		if (s && s !== 'name') usp.set('sort', s);
		if (r) usp.set('region', r);
		if (q) usp.set('q', q);
		if (p > 1) usp.set('page', String(p));
		const qs = usp.toString();
		return qs ? `/wiki/destinations?${qs}` : '/wiki/destinations';
	}

	function gotoParams(next: { sort?: string; region?: string; page?: number; q?: string }) {
		goto(paramsUrl(next));
	}

	// Crawlable pagination — real hrefs let crawlers reach every page of the
	// grid without JavaScript (the SEO reason pagination replaced load-more).
	function pageHref(p: number): string {
		return paramsUrl({ page: p });
	}

	function destinationsCountLabel(n: number): string {
		return t(
			n === 1 ? 'wiki.destinations_count_one' : 'wiki.destinations_count',
			n === 1 ? '{count} destination' : '{count} destinations'
		).replace('{count}', String(n));
	}

	const sortOptions = $derived([
		{ value: 'name', label: t('wiki.sort_az', 'A–Z') },
		{ value: 'page_count', label: t('wiki.sort_most_guides', 'Most guides') }
	]);

	const directoryJsonLd = $derived({
		'@context': 'https://schema.org',
		'@type': 'CollectionPage',
		name: t('wiki.destinations_title', 'Explore destinations'),
		description: t('wiki.destinations_subtitle', 'Every country, state, and city the community covers.'),
		url: `${siteOrigin}/wiki/destinations`
	});
	const directoryBreadcrumbJsonLd = $derived(
		breadcrumbJsonLd([
			{ name: 'Home', path: siteOrigin },
			{ name: t('wiki.heading', 'Wiki'), path: `${siteOrigin}/wiki` },
			{ name: t('wiki.destinations_title', 'Explore destinations'), path: `${siteOrigin}/wiki/destinations` }
		])
	);
</script>

<SeoHead
	title={`${t('wiki.destinations_title', 'Explore destinations')} — ${siteName()}`}
	description={t('wiki.destinations_subtitle', 'Every country, state, and city the community covers.')}
	ogTitle={t('wiki.destinations_title', 'Explore destinations')}
	ogImage={ogCardUrl(page.url.origin, 'wiki')}
	jsonLd={[directoryJsonLd, directoryBreadcrumbJsonLd]}
/>

<div class="mx-auto w-full max-w-6xl px-4 pb-10 pt-4 sm:px-6">
	<header class="pt-2">
		<nav aria-label="Breadcrumb" class="text-xs text-[var(--color-muted)]">
			<a href="/" class="hover:text-[var(--color-primary-text)] hover:underline">{t('nav.home', 'Home')}</a>
			<span class="mx-1.5">/</span>
			<a href="/wiki" class="hover:text-[var(--color-primary-text)] hover:underline">{t('wiki.heading', 'Wiki')}</a>
			<span class="mx-1.5">/</span>
			<span aria-current="page" class="text-[var(--color-text)]">{t('wiki.destinations_title', 'Explore destinations')}</span>
		</nav>
		<h1 class="mt-2 text-2xl font-bold tracking-tight text-[var(--color-text)] sm:text-3xl">
			{t('wiki.destinations_title', 'Explore destinations')}
		</h1>
		<p class="mt-1.5 text-sm text-[var(--color-muted)] sm:text-base">
			{t('wiki.destinations_subtitle', 'Every country, state, and city the community covers.')}
		</p>
	</header>

	<!-- The explore map leads the directory — aside panels suppressed so
	     the interactive canvas stands directly under its heading. -->
	<section class="destination-map mt-5 space-y-3">
		<h2 class="text-sm font-semibold text-[var(--color-text)]">
			{t('wiki.explore_map_heading', 'Explore the map')}
		</h2>
		<ExploreMapBlock props={exploreProps} {fetchCtx} />
	</section>

	<!-- Featured carousel — curated destinations, mockup slide layout. -->
	{#if data.featured?.length}
		<section class="mt-6">
			<CardRail
				heading={t('wiki.featured_destinations', 'Featured destinations')}
				ariaLabel={t('wiki.featured_destinations', 'Featured destinations')}
				keyedItems={data.featured}
				dots
				slideClass="w-full sm:w-[26rem]"
			>
				{#snippet item(dest: WikiDestination)}
					{@const art = destinationArt({
						headerUrl: dest.header_url && !failedArt.has(dest.header_url) ? dest.header_url : '',
						logoUrl: dest.logo_url && !failedArt.has(dest.logo_url) ? dest.logo_url : '',
						geoCode: dest.geo_code ?? '',
						level: dest.level ?? ''
					})}
					<a
						href="/wiki/{encodeURIComponent(dest.slug)}"
						class="group flex w-full overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] transition-shadow hover:shadow-md"
					>
						{#if art.kind === 'photo'}
							{@const photoArtUrl = art.url}
							<div class="w-2/5 shrink-0 overflow-hidden">
								<img
									src={photoArtUrl}
									alt=""
									width="320"
									height="240"
									loading="lazy"
									decoding="async"
									onerror={() => {
										failedArt = new Set(failedArt).add(photoArtUrl);
									}}
									class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
								/>
							</div>
						{:else if art.kind === 'logo'}
							{@const logoArtUrl = art.url}
							<div class="grid w-2/5 shrink-0 place-items-center overflow-hidden bg-[var(--color-surface-subtle)]">
								<img
									src={logoArtUrl}
									alt=""
									width="128"
									height="128"
									loading="lazy"
									decoding="async"
									onerror={() => {
										failedArt = new Set(failedArt).add(logoArtUrl);
									}}
									class="h-16 w-16 object-contain"
								/>
							</div>
						{:else if art.kind === 'flag'}
							{@const slideFlag = flagUrl(art.geoCode)}
							{#if slideFlag}
								<div class="w-2/5 shrink-0 overflow-hidden">
									<img
										src={slideFlag}
										alt=""
										width="320"
										height="240"
										loading="lazy"
										decoding="async"
										class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
									/>
								</div>
							{/if}
						{/if}
						<div class="flex min-w-0 flex-1 flex-col justify-center gap-1.5 p-4">
							<div class="flex items-center gap-2">
								<span class="truncate font-semibold text-[var(--color-text)]">{dest.name}</span>
								{#if dest.geo_code}
									<span class="shrink-0 rounded-full bg-[var(--color-surface-subtle)] px-2 py-0.5 text-[10px] font-semibold uppercase text-[var(--color-muted)]">
										{dest.geo_code}
									</span>
								{/if}
							</div>
							{#if dest.description}
								<p class="line-clamp-2 text-xs text-[var(--color-muted)]">{dest.description}</p>
							{/if}
							<span class="mt-1 inline-flex items-center gap-1 text-xs font-medium text-[var(--color-primary-text)]">
								{t('wiki.view_guide', 'View guide')}
								<ArrowRight size={13} class="rtl:-scale-x-100" />
							</span>
						</div>
					</a>
				{/snippet}
			</CardRail>
		</section>
	{/if}

	{#if hubs.length > 0}
		<!-- Region filter chips — horizontal scroll row on mobile. -->
		<nav
			aria-label={t('wiki.filter_by_region', 'Filter by region')}
			class="mt-6 flex snap-x gap-1.5 overflow-x-auto pb-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
		>
			{#if activeRegion}
				<a
					href="/wiki/destinations"
					class="inline-flex min-h-11 shrink-0 snap-start items-center gap-1.5 rounded-full border border-[var(--color-border)] px-3 py-1.5 text-xs font-medium text-[var(--color-muted)] transition-colors hover:text-[var(--color-primary-text)]"
				>
					{t('wiki.region_all', 'All regions')}
				</a>
			{/if}
			{#each hubs as hub (hub.slug)}
				{@const active = hub.name === activeRegion}
				<a
					href={active ? '/wiki/destinations' : `/wiki/destinations?region=${encodeURIComponent(hub.name)}`}
					aria-current={active ? 'true' : undefined}
					class="inline-flex min-h-11 shrink-0 snap-start items-center gap-1.5 rounded-full border px-3 py-1.5 text-xs font-medium transition-colors {active
						? 'border-[var(--color-primary)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]'
						: 'border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)] hover:border-[var(--color-primary)]/60 hover:text-[var(--color-primary-text)]'}"
				>
					<Globe size={13} class={active ? '' : 'text-[var(--color-muted)]'} />
					{hub.name}
				</a>
			{/each}
			{#if activeHub}
				<a
					href="/wiki/{encodeURIComponent(activeHub.slug)}"
					class="inline-flex min-h-11 shrink-0 snap-start items-center gap-1 px-2 py-1.5 text-xs font-medium text-[var(--color-primary-text)] transition-colors hover:underline"
				>
					{t('wiki.region_hub_link', 'Open the {name} wiki →', { name: activeHub.name })}
				</a>
			{/if}
		</nav>
	{/if}

	<div class="mt-6">
		{#if data.destinations.length === 0 && (data.total ?? 0) === 0}
			<EmptyState
				icon={MapPin}
				title={t('wiki.no_destinations', 'No wikis yet')}
				body={t('wiki.no_destinations_body', 'No destination wikis are available right now.')}
			/>
		{:else}
			<div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
				<h2 class="text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)] sm:text-sm">
					<span class="hidden sm:inline">
						{galleryType ? typeLabel(galleryType) : t('wiki.all_destinations', 'All destinations')}
					</span>
					<span class="font-normal normal-case tracking-normal sm:ms-2">
						{destinationsCountLabel(data.total ?? 0)}
					</span>
				</h2>
				<div class="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-center sm:justify-end">
					<div class="min-w-0 sm:w-72">
						<Autocomplete
							id="wiki-destination-search"
							placeholder={t('wiki.destination_search_hint', 'Search a country…')}
							emptyMessage={t('common.no_results', 'No results found')}
							fetcher={searchAll}
							selectedId={null}
							selectedLabel={null}
							onSelect={onSelectDestination}
						/>
					</div>
					<div class="w-full sm:w-40 shrink-0">
						<AutocompleteSelect
							value={data.sort ?? 'name'}
							options={sortOptions}
							onValueChange={(v) => gotoParams({ sort: v, page: 1 })}
							id="wiki-destination-sort"
							ariaLabel={t('wiki.sort_label', 'Sort destinations')}
						/>
					</div>
				</div>
			</div>

			<div class="grid grid-cols-2 gap-3.5 md:grid-cols-3">
				{#each data.destinations as dest (dest.slug)}
					<WikiDestinationCard
						slug={dest.slug}
						name={dest.name}
						geoCode={dest.geo_code ?? ''}
						level={dest.level}
						pageCount={dest.page_count}
						headerUrl={dest.header_url ?? ''}
						logoUrl={dest.logo_url ?? ''}
						href="/wiki/{encodeURIComponent(dest.slug)}"
					/>
				{/each}
			</div>

			<!-- Numbered pagination — server-rendered ?page=N URLs let crawlers
			     reach every destination (load-more is JS-only by design). -->
			{#if totalPages > 1}
				<div class="mt-6 flex justify-center">
					<PaginationControls
						page={data.page ?? 1}
						{totalPages}
						onPageChange={(p) => gotoParams({ page: p })}
						hrefForPage={pageHref}
					/>
				</div>
			{/if}
		{/if}
	</div>

	<div class="mt-8">
		<WikiRequestCard kind="destination" />
	</div>
</div>

<style>
	/* The directory supplies its own spacing; the standalone explorer's
	   landing-page padding would otherwise recreate a framed shell. */
	.destination-map :global(.explore-map) {
		padding: 0;
	}
</style>
