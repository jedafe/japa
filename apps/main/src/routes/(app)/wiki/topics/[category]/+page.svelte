<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// §80 Hub UX: /wiki/topics/[category] — cross-destination listing.
	// h1 lives inside EntityHero; filters are URL-param driven.
	import { goto } from '$app/navigation';
	import { page as pageState } from '$app/state';
	import EntityHero from '#lib/components/ui/EntityHero.svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import JceSelect from '#lib/components/ui/JceSelect.svelte';
	import PaginationControls from '#lib/components/ui/PaginationControls.svelte';
	import ContentGridCard from '#lib/components/feed/ContentGridCard.svelte';
	import { guideToFeedItem } from '#lib/utils/guide.js';
	import { humanizeToken } from '#lib/components/wiki/wikiHub.js';
	import { categoryIconResolved } from '#lib/components/wiki/icons.js';
	import { flagUrl } from '#lib/utils/flags.js';
	import { t, i18n } from '#lib/i18n/index.js';
	import { ThumbsUp, BookOpen, Compass, Search } from 'lucide-svelte';
	import type { Component } from 'svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	const label = $derived(data.topic?.label || humanizeToken(data.category));
	// categoryIconResolved: a recognized admin-configured lucide name wins;
	// empty/unknown icons fall back to the category slug map rather than a
	// generic circle (plan T13 hero contract).
	const heroIcon = $derived(categoryIconResolved(data.category, data.topic?.icon));

	const totalPages = $derived(Math.max(1, Math.ceil(data.total / data.limit)));
	const GEO_LEVELS = new Set(['country', 'state', 'city']);

	// --- URL-param driven filters -------------------------------------------
	function paramUrl(key: string, value: string): string {
		const params = new URLSearchParams(pageState.url.search);
		if (value) params.set(key, value);
		else params.delete(key);
		if (key !== 'page') params.delete('page'); // filter changes reset paging
		const qs = params.toString();
		return `/wiki/topics/${encodeURIComponent(data.category)}${qs ? `?${qs}` : ''}`;
	}

	function setParam(key: string, value: string) {
		goto(paramUrl(key, value), { replace: true });
	}

	// Crawlable pagination — real hrefs so crawlers reach every page.
	function pageHref(p: number): string {
		return paramUrl('page', p > 1 ? String(p) : '');
	}

	let searchDraft = $state('');
	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => {
		searchDraft = data.q;
	});
	function onSearchInput(value: string) {
		searchDraft = value;
		clearTimeout(searchTimer);
		searchTimer = setTimeout(() => setParam('q', value.trim()), 350);
	}

	const levelOptions = $derived([
		{ value: '', label: t('wiki.topics_all_levels', 'All levels') },
		...data.levels.map((lv) => ({ value: lv, label: t(`wiki.level_${lv}`, humanizeToken(lv)) }))
	]);
	const sortOptions = $derived([
		{ value: 'recent', label: t('wiki.topics_sort_recent', 'Recent') },
		{ value: 'popular', label: t('wiki.topics_sort_popular', 'Most helpful') },
		{ value: 'az', label: t('wiki.topics_sort_az', 'A–Z') }
	]);

	function formatDate(iso: string): string {
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return '';
		return d.toLocaleDateString(i18n.locale, { year: 'numeric', month: 'short', day: 'numeric' });
	}
</script>

<SeoHead
	title={t('wiki.topic_seo_title', '{topic} guides across destinations', { topic: label })}
	description={t('wiki.topic_seo_desc', 'Community-maintained {topic} guides for every destination — compare, read and contribute.', { topic: label.toLowerCase() })}
	robots={data.pages.length === 0 && !data.q && !data.level ? 'noindex' : ''}
/>

<div class="mx-auto w-full max-w-3xl px-4 pb-16">
	<EntityHero
		class="mt-4"
		icon={heroIcon}
		accent="var(--color-primary)"
		heading={label}
		description={t(`wiki.topic_desc_${data.category}`, t('wiki.topic_desc_fallback', 'Community guides on this topic across every destination.'))}
		crumbs={[
			{ label: t('common.home', 'Home'), href: '/' },
			{ label: t('wiki.heading', 'Wiki'), href: '/wiki' },
			{ label: t('wiki.topics_heading', 'Topics'), href: '/wiki/topics' },
			{ label }
		]}
		stats={[
			{ icon: BookOpen, value: String(data.topic?.page_count ?? data.total), label: t('wiki.topics_stat_pages', 'Guides') },
			{ icon: Compass, value: String(data.topic?.space_count ?? 0), label: t('wiki.topics_stat_destinations', 'Destinations') }
		]}
	/>

	<!-- Filter row — search debounced, level + sort selects; all URL-driven. -->
	<div class="mt-6 flex flex-wrap items-center gap-2">
		<div class="relative min-w-0 flex-1 sm:max-w-xs">
			<Search size={15} class="pointer-events-none absolute start-3 top-1/2 -translate-y-1/2 text-[var(--color-muted)]" />
			<input
				type="search"
				value={searchDraft}
				oninput={(e) => onSearchInput((e.target as HTMLInputElement).value)}
				aria-label={t('wiki.topics_search_placeholder', 'Search in this topic')}
				placeholder={t('wiki.topics_search_placeholder', 'Search in this topic')}
				class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] py-2 pe-3 ps-9 text-sm text-[var(--color-text)] placeholder:text-[var(--color-muted)] focus:border-[var(--color-primary)] focus:outline-none"
			/>
		</div>
		<JceSelect
			options={levelOptions}
			value={data.level}
			onchange={(v) => setParam('level', v)}
			class="w-40"
		/>
		<JceSelect
			options={sortOptions}
			value={data.sort}
			onchange={(v) => setParam('sort', v)}
			class="w-40"
		/>
	</div>

	{#if data.loadError}
		<div class="mt-6">
			<EmptyState
				icon={Compass}
				title={t('wiki.topics_error_title', 'Topic unavailable')}
				body={t('wiki.topics_error_body', 'The topic index could not be loaded right now. Try again shortly.')}
			/>
		</div>
	{:else if data.pages.length === 0}
		<div class="mt-6">
			<EmptyState
				icon={BookOpen}
				title={t('wiki.topic_empty_title', 'No guides in this topic yet')}
				body={t('wiki.topic_empty_body', 'This topic is waiting for its first guide — or try clearing the filters.')}
			/>
			<div class="mt-3 text-center">
				<a href="/wiki/topics" class="text-sm font-medium text-[var(--color-primary-text)] hover:underline">
					{t('wiki.topics_back', 'All topics')}
				</a>
			</div>
		</div>
	{:else}
		<!-- Result rows — flag thumb for geo levels, icon chip otherwise. -->
		<ul class="mt-6 space-y-3">
			{#each data.pages as row (`${row.space_slug}/${row.slug}`)}
				{@const isGeo = GEO_LEVELS.has(row.space_level)}
				<li>
					<a
						href="/wiki/{encodeURIComponent(row.space_slug)}/{encodeURIComponent(row.slug)}"
						class="flex items-start gap-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3.5 transition-colors hover:bg-[var(--color-surface-subtle)]"
					>
						{#if isGeo && row.geo_code}
							<img
								src={flagUrl(row.geo_code)}
								alt=""
								class="mt-0.5 h-8 w-11 shrink-0 rounded border border-[var(--color-border)] object-cover"
								loading="lazy"
							/>
						{:else}
							{@const FallbackIcon = heroIcon}
							<span class="mt-0.5 grid h-9 w-9 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-[var(--color-primary-text)]">
								<FallbackIcon size={16} />
							</span>
						{/if}
						<span class="min-w-0 flex-1">
							<span class="block truncate text-sm font-semibold text-[var(--color-text)]">{row.title}</span>
							<span class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-[var(--color-muted)]">
								<span class="font-medium text-[var(--color-text-subtle)]">{row.space_name}</span>
								{#if row.geo_code}
									<span class="rounded bg-[var(--color-surface-subtle)] px-1.5 py-0.5 text-[10px] font-medium uppercase">{row.geo_code}</span>
								{/if}
							</span>
							{#if row.excerpt}
								<span class="mt-1 line-clamp-2 block text-xs text-[var(--color-muted)]">{row.excerpt}</span>
							{/if}
							<span class="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-[var(--color-muted)]">
								{#if row.read_minutes}
									<span>{t('wiki.read_time', '{min} min read', { min: row.read_minutes })}</span>
								{/if}
								<span>{t('wiki.updated_on', 'Updated {date}', { date: formatDate(row.updated_at) })}</span>
								{#if row.helpful_up > 0}
									<span class="inline-flex items-center gap-1">
										<ThumbsUp size={11} />
										{row.helpful_up}
									</span>
								{/if}
							</span>
						</span>
					</a>
				</li>
			{/each}
		</ul>

		{#if totalPages > 1}
			<div class="mt-6">
				<PaginationControls
					page={data.page}
					{totalPages}
					onPageChange={(p) => setParam('page', String(p))}
					hrefForPage={pageHref}
				/>
			</div>
		{/if}
	{/if}

	<!-- Guides strip — editorial guides boosted onto this topic. -->
	{#if data.guides.length > 0}
		<section class="mt-10">
			<div class="mb-3 flex items-center justify-between">
				<h2 class="text-base font-semibold text-[var(--color-text)]">
					{t('wiki.topic_guides_heading', 'Step-by-step guides')}
				</h2>
				{#if data.firstGuideCategory}
					<a
						href="/guides?category={encodeURIComponent(data.firstGuideCategory)}"
						class="text-sm font-medium text-[var(--color-primary-text)] hover:underline"
					>
						{t('wiki.view_all_guides', 'View all guides')}
					</a>
				{/if}
			</div>
			<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
				{#each data.guides as guide (guide.id)}
					<ContentGridCard item={guideToFeedItem(guide)} />
				{/each}
			</div>
		</section>
	{/if}
</div>
