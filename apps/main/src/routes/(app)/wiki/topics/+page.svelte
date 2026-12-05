<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// §80 Hub UX: /wiki/topics — the cross-destination topic index. h1 lives
	// inside EntityHero; nothing else on the page renders one.
	import EntityHero from '#lib/components/ui/EntityHero.svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { CategoryTile, resolveIcon } from '#lib/components/ui/index.js';
	import { topicTileModels, type TopicTileModel } from '#lib/components/wiki/wikiHub.js';
	import { t } from '#lib/i18n/index.js';
	import { LayoutGrid, BookOpen, Compass } from 'lucide-svelte';
	import type { Component } from 'svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	// Full tile grid sorted by count desc — the destinations tile leads as
	// the directory entry point (consistent with the hub). Tints rotate
	// through the same palette as the hub grid.
	const TILE_TINTS = ['#4f7cff', '#22a06b', '#8b5cf6', '#e8a13a', '#f97316', '#ec4899', '#06b6d4'];
	const tiles = $derived(
		topicTileModels(data.topics ?? [])
			.map((tile, i) => ({
				...tile,
				component: resolveIcon(tile.icon) as unknown as Component,
				tint: TILE_TINTS[i % TILE_TINTS.length]
			}))
			.sort((a, b) => (a.href === '/wiki/destinations' ? -1 : b.href === '/wiki/destinations' ? 1 : b.count - a.count))
	);

	const totalPages = $derived((data.topics ?? []).reduce((sum, topic) => sum + topic.page_count, 0));
	const totalTopics = $derived((data.topics ?? []).length);

	function subtitleFor(tile: TopicTileModel): string {
		if (tile.href === '/wiki/destinations') {
			return t('wiki.topics_destinations_subtitle', 'Every wiki-enabled place');
		}
		const row = (data.topics ?? []).find((topic) => tile.href.endsWith(`/topics/${topic.category}`));
		if (!row) return '';
		return t(
			row.space_count === 1 ? 'wiki.topics_space_count_one' : 'wiki.topics_space_count',
			row.space_count === 1 ? '{count} destination' : '{count} destinations',
			{ count: row.space_count }
		);
	}
</script>

<SeoHead
	title={t('wiki.topics_seo_title', 'Browse wiki topics')}
	description={t('wiki.topics_seo_desc', 'Guides grouped by topic across every destination — visas, housing, work, study and more.')}
/>

<div class="mx-auto w-full max-w-3xl px-4 pb-16">
	<EntityHero
		class="mt-4"
		icon={LayoutGrid}
		accent="var(--color-primary)"
		heading={t('wiki.topics_heading', 'Topics')}
		description={t('wiki.topics_hero_desc', 'Every guide in the wiki, grouped by what you are trying to do — across all destinations.')}
		crumbs={[
			{ label: t('common.home', 'Home'), href: '/' },
			{ label: t('wiki.heading', 'Wiki'), href: '/wiki' },
			{ label: t('wiki.topics_heading', 'Topics') }
		]}
		stats={[
			{ icon: LayoutGrid, value: String(totalTopics), label: t('wiki.topics_stat_topics', 'Topics') },
			{ icon: BookOpen, value: String(totalPages), label: t('wiki.topics_stat_pages', 'Guides') }
		]}
	/>

	{#if data.loadError}
		<div class="mt-6">
			<EmptyState
				icon={Compass}
				title={t('wiki.topics_error_title', 'Topics unavailable')}
				body={t('wiki.topics_error_body', 'The topic index could not be loaded right now. Try again shortly.')}
			/>
		</div>
	{:else if tiles.length === 0}
		<div class="mt-6">
			<EmptyState
				icon={Compass}
				title={t('wiki.topics_empty_title', 'No topics yet')}
				body={t('wiki.topics_empty_body', 'Guides will group into topics as the wiki grows.')}
			/>
		</div>
	{:else}
		<div class="mt-6 grid grid-cols-1 gap-3 sm:grid-cols-2">
			{#each tiles as tile (tile.href)}
				<CategoryTile
					icon={tile.component}
					tint={tile.tint}
					name={tile.name}
					subtitle={subtitleFor(tile)}
					count={t(tile.count === 1 ? 'wiki.guides_count_one' : 'wiki.guides_count', tile.count === 1 ? '{count} guide' : '{count} guides', { count: tile.count })}
					href={tile.href}
				/>
			{/each}
		</div>
	{/if}
</div>
