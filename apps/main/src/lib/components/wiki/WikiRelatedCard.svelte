<script lang="ts">
	/**
	 * WikiRelatedCard — related-articles rail card extracted from
	 * WikiSidebar (§80 Hub UX mobile rail rescue). Featured pages first,
	 * then index order; self-hides when empty.
	 */
	import { ArrowRight, FileText, Library } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import type { WikiPageIndex } from '#lib/types/index.js';

	let {
		spaceSlug,
		pages = [],
		currentPageSlug = ''
	}: {
		spaceSlug: string;
		pages?: WikiPageIndex[];
		/** Exclude this page from the related list (detail view). */
		currentPageSlug?: string;
	} = $props();

	const eligible = $derived(pages.filter((p) => p.slug !== currentPageSlug));
	const related = $derived(
		[...eligible]
			.sort((a, b) => Number(b.is_featured) - Number(a.is_featured))
			.slice(0, 5)
	);
	const hasMore = $derived(eligible.length > related.length);
</script>

{#if related.length > 0}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-2 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<Library size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.related_articles', 'Related Articles')}
		</h2>
		<ul class="divide-y divide-[var(--color-border)]">
			{#each related as p (p.id)}
				<li>
					<a
						href="/wiki/{encodeURIComponent(spaceSlug)}/{encodeURIComponent(p.slug)}"
						rel={p.indexable === false ? 'nofollow' : undefined}
						class="flex items-center gap-2 py-2 text-sm text-[var(--color-text)] transition-colors hover:text-[var(--color-primary-text)]"
					>
						<FileText size={14} class="shrink-0 text-[var(--color-muted)]" aria-hidden="true" />
						<span class="min-w-0 truncate">{p.title}</span>
					</a>
				</li>
			{/each}
		</ul>
		{#if hasMore}
			<a
				href="/wiki/{encodeURIComponent(spaceSlug)}"
				class="mt-2 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline"
			>
				{t('wiki.view_all_articles', 'View all articles')}
				<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
			</a>
		{/if}
	</section>
{/if}
