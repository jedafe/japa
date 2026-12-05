<script lang="ts" generics="T">
	/**
	 * CardRail — generic one-row slider generalized from ComparisonCardRail
	 * (§80 Hub UX). Header row carries the section title + ‹ › arrows; the
	 * snap-x scroller stretches slides so every card shares the tallest
	 * card's height. Ports the RTL-normalized edge detection, ResizeObserver
	 * re-measure, and edge-gated buttons verbatim; adds opt-in dot
	 * indicators and reduced-motion-aware scrolling.
	 */
	import { ChevronLeft, ChevronRight } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import type { Snippet } from 'svelte';

	let {
		heading,
		ariaLabel,
		keyedItems,
		dots = false,
		slideClass = 'w-72 sm:w-[19rem]',
		item
	}: {
		heading?: string;
		ariaLabel: string;
		keyedItems: T[];
		dots?: boolean;
		slideClass?: string;
		item: Snippet<[T, number]>;
	} = $props();

	let scroller = $state<HTMLDivElement>();
	let canPrev = $state(false);
	let canNext = $state(false);
	let activeDot = $state(0);
	let dotCount = $state(1);
	let rtl = false;

	// scrollLeft is direction-dependent: negative in RTL on Chrome/Firefox,
	// positive-reversed on legacy Safari. Normalize to distance-from-start so
	// the edge gates work in either convention. (raw === 0 alone can't tell
	// negative-start from reverse-end; treated as start — the common case.)
	function update() {
		if (!scroller) return;
		const max = scroller.scrollWidth - scroller.clientWidth;
		const raw = scroller.scrollLeft;
		const fromStart = !rtl ? raw : raw <= 0 ? -raw : max - raw;
		canPrev = fromStart > 4;
		canNext = fromStart < max - 4;
		if (dots && scroller.clientWidth > 0) {
			dotCount = Math.max(1, Math.ceil(scroller.scrollWidth / scroller.clientWidth));
			activeDot = Math.min(dotCount - 1, Math.round(fromStart / scroller.clientWidth));
		}
	}

	// Both RTL conventions move *toward* the visual end on a negative delta,
	// so a single sign flip covers prev/next in either one. Smooth scrolling
	// yields to prefers-reduced-motion — the jump cut is the accessible default.
	function scrollBy(dir: 1 | -1) {
		const reduced = typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
		scroller?.scrollBy({
			left: dir * (rtl ? -1 : 1) * scroller.clientWidth * 0.8,
			behavior: reduced ? 'auto' : 'smooth'
		});
	}

	// Re-measure when the item set or the scroller's size changes.
	$effect(() => {
		keyedItems;
		rtl = getComputedStyle(scroller!).direction === 'rtl';
		update();
		const ro = new ResizeObserver(update);
		if (scroller) ro.observe(scroller);
		return () => ro.disconnect();
	});
</script>

<section class="space-y-3" aria-label={ariaLabel}>
	{#if heading}
		<div class="flex items-center justify-between gap-3">
			<h2 class="text-sm font-semibold text-[var(--color-text)]">{heading}</h2>
			<div class="flex items-center gap-1.5">
				<button
					type="button"
					onclick={() => scrollBy(-1)}
					disabled={!canPrev}
					aria-label={t('landing.home.carousel_prev', 'Previous')}
					class="grid h-8 w-8 place-items-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-40 disabled:hover:bg-[var(--color-surface)]"
				>
					<ChevronLeft class="rtl:-scale-x-100" size={16} />
				</button>
				<button
					type="button"
					onclick={() => scrollBy(1)}
					disabled={!canNext}
					aria-label={t('landing.home.carousel_next', 'Next')}
					class="grid h-8 w-8 place-items-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-40 disabled:hover:bg-[var(--color-surface)]"
				>
					<ChevronRight class="rtl:-scale-x-100" size={16} />
				</button>
			</div>
		</div>
	{/if}

	<div
		bind:this={scroller}
		onscroll={update}
		class="flex snap-x snap-mandatory items-stretch gap-3.5 overflow-x-auto pb-2 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
	>
		{#each keyedItems as entry, i ((entry as { id?: unknown }).id ?? i)}
			<div class="flex shrink-0 snap-start {slideClass}">
				{@render item(entry, i)}
			</div>
		{/each}
	</div>

	{#if dots && dotCount > 1}
		<div class="flex items-center justify-center gap-1.5" aria-hidden="true">
			{#each Array.from({ length: dotCount }) as _, d (d)}
				<span
					class="h-1.5 rounded-full transition-all {d === activeDot
						? 'w-4 bg-[var(--color-primary)]'
						: 'w-1.5 bg-[var(--color-border)]'}"
				></span>
			{/each}
		</div>
	{/if}
</section>
