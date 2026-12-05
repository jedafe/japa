<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { ogCardUrl } from '#lib/seo/og.js';
	import { breadcrumbJsonLd } from '#lib/seo/breadcrumbs.js';
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// §80 Hub UX: /wiki is the discovery-first knowledge hub — visible
	// mission, always-on wiki-page search, featured guide, browse-by-topic,
	// popular guides, assessment + request CTAs. The destination directory
	// lives at /wiki/destinations.
	import type { Component } from 'svelte';
	import { t, siteName } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { goto } from '$app/navigation';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import { CategoryTile } from '#lib/components/ui/index.js';
	import { categoryIconResolved, categoryTint } from '#lib/components/wiki/icons.js';
	import WikiFeaturedGuide from '#lib/components/wiki/WikiFeaturedGuide.svelte';
	import WikiPopularGuides from '#lib/components/wiki/WikiPopularGuides.svelte';
	import WikiAssessmentCta from '#lib/components/wiki/WikiAssessmentCta.svelte';
	import WikiRequestCard from '#lib/components/wiki/WikiRequestCard.svelte';
	import { topicTileModels } from '#lib/components/wiki/wikiHub.js';
	import { page } from '$app/state';
	import { BookOpen, Search } from 'lucide-svelte';
	import { LandingRenderer } from '@japaconnect/landing-blocks';
	import { browser } from '$app/env';
	import { apiBaseUrl } from '#lib/api/client.js';
	import type { PageData } from './$types';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';
	import type { AutocompleteSuggestion } from '#lib/types/search.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));

	const fetchCtx = $derived(
		browser ? { fetch, apiBase: apiBaseUrl, surface: 'main' as const } : undefined
	);

	let { data }: { data: PageData } = $props();

	const wikiEnabled = $derived(data.features?.['wiki.enabled'] !== false);
	// §80 community field ops — destination structured data is
	// community-editable when the structured_edits flag is on.
	const structuredEditsOn = $derived(
		wikiEnabled && data.features?.['wiki.structured_edits'] === true
	);

	// Wiki-page search — covers articles across every destination, not just
	// destination names. On any upstream error it degrades to the
	// destination-level fetcher (plan T8) so the panel never dead-ends;
	// selecting a hit navigates to the page/destination url.
	async function searchWikiPages(q: string): Promise<AutocompleteItem[]> {
		const query = q.trim();
		if (!query) return [];
		try {
			const res = await api.get<{ suggestions: AutocompleteSuggestion[] }>(
				`/search/autocomplete?q=${encodeURIComponent(query)}&type=wiki_page&limit=8`
			);
			return (res.data?.suggestions ?? [])
				.filter((s) => s.url)
				.map((s) => ({
					id: s.url ?? s.id,
					label: s.title ?? '',
					sublabel: s.excerpt ?? ''
				}));
		} catch {
			try {
				const res = await api.get<{ slug: string; name: string; geo_code?: string }[]>(
					`/wiki/destinations?q=${encodeURIComponent(query)}&has_wiki=false&limit=8`
				);
				return (res.data ?? []).map((d) => ({
					id: `/wiki/${encodeURIComponent(d.slug)}`,
					label: d.name,
					sublabel: d.geo_code ?? ''
				}));
			} catch {
				return [];
			}
		}
	}

	function onSelectWikiPage(item: AutocompleteItem) {
		if (item.id) goto(item.id);
	}

	// Topic tiles — the shared helper prepends the synthetic Destinations
	// tile. Icons fall back through categoryIconResolved (slug map) when the
	// api carries no configured icon; tints come from categoryTint so a
	// category reads the same color on every wiki surface (design tokens,
	// dark-mode safe — never hardcoded hex).
	function tileCategory(href: string): string {
		return href.split('/').pop() ?? '';
	}
	const tiles = $derived(
		topicTileModels(data.topics ?? []).map((tile) => {
			const cat = tileCategory(tile.href);
			return {
				...tile,
				component: categoryIconResolved(cat, tile.icon) as unknown as Component,
				tint: cat === 'destinations' ? 'var(--color-primary)' : categoryTint(cat).fg,
				count: tile.count
			};
		})
	);

	function topicSubtitle(category: string): string {
		if (!category) return '';
		return t(`wiki.topic_desc_${category}`, '');
	}

	function countLabel(count: number): string {
		return t(
			count === 1 ? 'wiki.guides_count_one' : 'wiki.guides_count',
			count === 1 ? '{count} guide' : '{count} guides',
			{ count }
		);
	}

	const wikiHomeJsonLd = $derived({
		'@context': 'https://schema.org',
		'@type': 'CollectionPage',
		name: t('wiki.hub_title', 'The Japa.to Wiki'),
		description: t('wiki.hub_mission', 'Practical knowledge for every step of your journey.'),
		url: `${siteOrigin}/wiki`
	});
	const wikiHomeBreadcrumbJsonLd = $derived(
		breadcrumbJsonLd([
			{ name: 'Home', path: siteOrigin },
			{ name: t('wiki.heading', 'Wiki'), path: `${siteOrigin}/wiki` }
		])
	);
</script>

<SeoHead
	title={`${t('wiki.heading', 'Wiki')} — ${siteName()}`}
	description={t('wiki.hub_mission', 'Practical knowledge for every step of your journey.')}
	ogTitle={t('wiki.hub_title', 'The Japa.to Wiki')}
	ogImage={ogCardUrl(page.url.origin, 'wiki')}
	jsonLd={[wikiHomeJsonLd, wikiHomeBreadcrumbJsonLd]}
/>

<div class="mx-auto w-full max-w-3xl px-4 pb-10 pt-4 sm:px-6">
	{#if !wikiEnabled}
		<div class="mt-8">
			<EmptyState
				icon={BookOpen}
				title={t('wiki.coming_soon', 'Wiki is not enabled for this destination')}
				body={t('wiki.coming_soon_body', 'Wiki is currently disabled. Please check back later.')}
			/>
		</div>
	{:else}
		<!-- §16/§80 — builder-managed hero wins this slot when a published
		     Page Builder page with slug "wiki" exists. -->
		{#if data.builderBlocks?.length}
			<div class="wiki-builder-hero -mx-4 mb-4 sm:-mx-6">
				<LandingRenderer
					blocks={data.builderBlocks}
					{fetchCtx}
					geoCountry={data.contentCountry}
					features={data.features}
				/>
			</div>
		{/if}

		<!-- Plain header — the mockups' hub identity. NOT EntityHero /
		     ListPageBar: both render their own h1 and would collide. -->
		<header class="pt-2">
			<nav aria-label="Breadcrumb" class="text-xs text-[var(--color-muted)]">
				<a href="/" class="hover:text-[var(--color-primary-text)] hover:underline">{t('nav.home', 'Home')}</a>
				<span class="mx-1.5">/</span>
				<span aria-current="page" class="text-[var(--color-text)]">{t('wiki.heading', 'Wiki')}</span>
			</nav>
			<h1 class="mt-2 text-2xl font-bold tracking-tight text-[var(--color-text)] sm:text-3xl">
				{t('wiki.hub_title', 'The Japa.to Wiki')}
			</h1>
			<p class="mt-1.5 text-sm text-[var(--color-muted)] sm:text-base">
				{t('wiki.hub_mission', 'Practical knowledge for every step of your journey.')}
			</p>
			{#if structuredEditsOn}
				<p class="mt-2 text-xs text-[var(--color-muted)]">
					{t('wiki.community_data_note', 'Guides and destination data are community-maintained — suggest edits on any wiki page.')}
				</p>
			{/if}
		</header>

		<!-- Always-on search — wiki pages across every destination. -->
		<div class="mt-5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2 text-xs font-medium text-[var(--color-text)] sm:text-sm">
				<Search size={16} />
				{t('wiki.search_label', 'Search the wiki')}
			</div>
			<Autocomplete
				id="wiki-hub-search"
				placeholder={t('wiki.search_placeholder', 'Search guides and destinations…')}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={searchWikiPages}
				selectedId={null}
				selectedLabel={null}
				onSelect={onSelectWikiPage}
			/>
		</div>

		{#if data.featuredGuide}
			<div class="mt-6">
				<WikiFeaturedGuide guide={data.featuredGuide} />
			</div>
		{/if}

		{#if tiles.length > 1}
			<section class="mt-8 space-y-3">
				<div class="flex items-center justify-between gap-3">
					<h2 class="text-sm font-semibold text-[var(--color-text)]">
						{t('wiki.browse_topics', 'Browse by topic')}
					</h2>
					<a
						href="/wiki/topics"
						class="text-xs font-medium text-[var(--color-primary-text)] hover:underline"
					>
						{t('wiki.view_all_topics', 'View all topics')} ›
					</a>
				</div>
				<div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
					{#each tiles as tile (tile.href)}
						<CategoryTile
							icon={tile.component}
							tint={tile.tint}
							name={tile.name}
							subtitle={topicSubtitle(tile.href.split('/').pop() ?? '')}
							count={countLabel(tile.count)}
							href={tile.href}
						/>
					{/each}
				</div>
			</section>
		{/if}

		{#if data.popularGuides?.length}
			<div class="mt-8">
				<WikiPopularGuides guides={data.popularGuides} />
			</div>
		{/if}

		<div class="mt-8 grid gap-4 sm:grid-cols-2">
			<WikiRequestCard kind="guide" />
			<WikiAssessmentCta variant="card" />
		</div>
	{/if}
</div>
