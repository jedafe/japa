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
	import { topicTileModels } from '#lib/components/wiki/wikiHub.js';
	import { page } from '$app/state';
	import { BookOpen } from 'lucide-svelte';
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

	// Wiki-page search — covers articles across every destination, not just
	// destination names. On any upstream error it degrades to the
	// destination-level fetcher (plan T8) so the panel never dead-ends;
	// selecting a hit navigates to the page/destination url.
	async function searchWikiPages(q: string): Promise<AutocompleteItem[]> {
		const query = q.trim();
		if (!query) return [];
		// api.get resolves with { data: null, error } on failure rather than
		// throwing — the fallback must trigger on res.error/empty results,
		// never in a catch. The search backend is optional infrastructure
		// (dev often answers 503 search_unavailable), so the destinations
		// index doubles as the degradation path. has_wiki defaults to true
		// server-side — passing false would surface wiki-less dead ends.
		const res = await api.get<{ suggestions: AutocompleteSuggestion[] }>(
			`/search/autocomplete?q=${encodeURIComponent(query)}&type=wiki_page&limit=8`
		);
		const suggestions = res.error
			? []
			: (res.data?.suggestions ?? [])
					.filter((s) => s.url)
					.map((s) => ({
						id: s.url ?? s.id,
						label: s.title ?? '',
						sublabel: s.excerpt ?? ''
					}));
		if (suggestions.length > 0) return suggestions;
		const fb = await api.get<{ slug: string; name: string; geo_code?: string }[]>(
			`/wiki/destinations?q=${encodeURIComponent(query)}&limit=8`
		);
		return (fb.data ?? []).map((d) => ({
			id: `/wiki/${encodeURIComponent(d.slug)}`,
			label: d.name,
			sublabel: d.geo_code ?? ''
		}));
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

	// Featured slide deck — the curated hero plus the popular guides,
	// deduped by id; the component shuffles and rotates them client-side.
	const featuredDeck = $derived.by(() => {
		const pool = [...(data.featuredGuide ? [data.featuredGuide] : []), ...(data.popularGuides ?? [])];
		const seen = new Set<string>();
		return pool.filter((g) => (seen.has(g.id) ? false : (seen.add(g.id), true)));
	});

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
		<header class="pt-2 text-center">
			<h1 class="text-2xl font-bold tracking-tight text-[var(--color-text)] sm:text-3xl">
				{t('wiki.hub_title', 'The Japa.to Wiki')}
			</h1>
			<p class="mt-1.5 text-sm text-[var(--color-muted)] sm:text-base">
				{t('wiki.hub_mission', 'Practical knowledge for every step of your journey.')}
			</p>
		</header>

		<!-- Always-on search — wiki pages across every destination. The mock
		     renders it as one large bare input directly under the mission. -->
		<div class="mt-5">
			<Autocomplete
				id="wiki-hub-search"
				placeholder={t('wiki.search_hub_placeholder', 'What do you want to learn about?')}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={searchWikiPages}
				selectedId={null}
				selectedLabel={null}
				onSelect={onSelectWikiPage}
				inputClass="h-12 rounded-full px-5 text-sm sm:text-base"
			/>
		</div>

		{#if featuredDeck.length > 0}
			<div class="mt-6">
				<WikiFeaturedGuide guides={featuredDeck} />
			</div>
		{/if}

		{#if tiles.length > 1}
			<section class="mt-8 space-y-3">
				<div class="flex items-center justify-between gap-3">
					<h2 class="text-sm font-semibold text-[var(--color-text)]">
						{t('wiki.explore_topics', 'Explore knowledge by topic')}
					</h2>
					<a
						href="/wiki/topics"
						class="text-xs font-medium text-[var(--color-primary-text)] hover:underline"
					>
						{t('wiki.browse_all_topics', 'Browse all topics')} ›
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
							layout="stacked"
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

		<!-- Mock: no request-guide card on the hub — the assessment CTA
		     spans the full width alone. -->
		<div class="mt-8">
			<WikiAssessmentCta variant="card" />
		</div>
	{/if}
</div>
