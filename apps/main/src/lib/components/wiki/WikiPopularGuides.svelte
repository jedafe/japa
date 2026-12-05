<script lang="ts">
	/**
	 * WikiPopularGuides — the hub's popular-guides list (§80 Hub UX): rows
	 * with a 56px thumb (or category-tinted icon chip when no image), title,
	 * and the formatGuideMeta line. Whole row is an anchor.
	 */
	import { BookOpen, ChevronRight } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import type { GuideListItem } from '#lib/types/content.js';
	import { formatGuideMeta } from './wikiHub.js';

	let {
		guides,
		viewAllHref = '/guides'
	}: {
		guides: GuideListItem[];
		viewAllHref?: string;
	} = $props();

	// Broken/expired media degrades to the category-tinted icon chip rather
	// than the browser's broken-image glyph.
	let failedThumbs = $state(new Set<string>());
</script>

<section class="space-y-3">
	<div class="flex items-center justify-between gap-3">
		<h2 class="text-sm font-semibold text-[var(--color-text)]">
			{t('wiki.popular_guides', 'Popular guides')}
		</h2>
		<a
			href={viewAllHref}
			class="inline-flex items-center gap-0.5 text-xs font-medium text-[var(--color-primary-text)] hover:underline"
		>
			{t('wiki.view_all_guides', 'View all guides')}
			<ChevronRight size={13} class="rtl:-scale-x-100" />
		</a>
	</div>
	<ul class="divide-y divide-[var(--color-border)] overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
		{#each guides as guide (guide.id)}
			{@const rawThumb = guide.featured_image_url ?? guide.header_image_url ?? ''}
			{@const thumb = rawThumb !== '' && !failedThumbs.has(rawThumb) ? rawThumb : ''}
			{@const meta = formatGuideMeta(guide)}
			<li>
				<a
					href="/guide/{guide.slug}"
					class="flex items-center gap-3 p-3 transition-colors hover:bg-[var(--color-surface-subtle)]"
				>
					{#if thumb}
						<img
							src={thumb}
							alt=""
							width="56"
							height="56"
							loading="lazy"
							decoding="async"
							onerror={() => {
								failedThumbs = new Set(failedThumbs).add(thumb);
							}}
							class="h-14 w-14 shrink-0 rounded-[var(--radius)] object-cover"
						/>
					{:else}
						<span
							class="grid h-14 w-14 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]"
						>
							<BookOpen size={22} />
						</span>
					{/if}
					<span class="min-w-0 flex-1">
						<span class="block truncate text-sm font-medium text-[var(--color-text)]">{guide.title}</span>
						{#if meta}
							<span class="mt-0.5 block truncate text-xs text-[var(--color-muted)]">{meta}</span>
						{/if}
					</span>
					<ChevronRight size={15} class="shrink-0 text-[var(--color-muted)] rtl:-scale-x-100" />
				</a>
			</li>
		{/each}
	</ul>
</section>
