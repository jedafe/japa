<script lang="ts">
	import { ChevronLeft, ChevronRight } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';

	interface Props {
		page: number;
		totalPages?: number;
		hasMore?: boolean;
		onPageChange: (page: number) => void;
		/** When set, enabled controls render as real anchors to these URLs —
		 *  crawlers reach every page through plain links (the SEO reason
		 *  numbered pagination exists) while SvelteKit still client-
		 *  navigates clicks. Disabled controls render as inert spans. */
		hrefForPage?: (page: number) => string;
	}

	let { page, totalPages, hasMore, onPageChange, hrefForPage }: Props = $props();

	let canPrev = $derived(page > 1);
	let canNext = $derived(
		totalPages !== undefined ? page < totalPages : hasMore === true
	);

	const controlClass =
		'inline-flex h-9 w-9 items-center justify-center rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:cursor-not-allowed disabled:opacity-40';
	const disabledClass = 'cursor-not-allowed opacity-40';
</script>

<nav class="flex items-center gap-2" aria-label={t('pagination.label', 'Pagination')}>
	{#if hrefForPage}
		{#if canPrev}
			<a href={hrefForPage(page - 1)} class={controlClass} aria-label={t('pagination.prev', 'Previous page')}>
				<ChevronLeft class="rtl:-scale-x-100" size={16} />
			</a>
		{:else}
			<span class="{controlClass} {disabledClass}" aria-disabled="true">
				<ChevronLeft class="rtl:-scale-x-100" size={16} />
			</span>
		{/if}
	{:else}
		<button
			type="button"
			onclick={() => canPrev && onPageChange(page - 1)}
			disabled={!canPrev}
			class={controlClass}
			aria-label={t('pagination.prev', 'Previous page')}
		>
			<ChevronLeft class="rtl:-scale-x-100" size={16} />
		</button>
	{/if}

	<span class="text-sm text-[var(--color-text-subtle)]">
		{#if totalPages !== undefined}
			{page} / {totalPages}
		{:else}
			{t('pagination.page', 'Page')} {page}
		{/if}
	</span>

	{#if hrefForPage}
		{#if canNext}
			<a href={hrefForPage(page + 1)} class={controlClass} aria-label={t('pagination.next', 'Next page')}>
				<ChevronRight class="rtl:-scale-x-100" size={16} />
			</a>
		{:else}
			<span class="{controlClass} {disabledClass}" aria-disabled="true">
				<ChevronRight class="rtl:-scale-x-100" size={16} />
			</span>
		{/if}
	{:else}
		<button
			type="button"
			onclick={() => canNext && onPageChange(page + 1)}
			disabled={!canNext}
			class={controlClass}
			aria-label={t('pagination.next', 'Next page')}
		>
			<ChevronRight class="rtl:-scale-x-100" size={16} />
		</button>
	{/if}
</nav>
