<script lang="ts">
	/**
	 * WikiFeaturedGuide — the hub's featured-guide hero (§80 Hub UX): a
	 * full-bleed cover-photo card with the text stack overlaying on the
	 * left over a deepened scrim, rotating through a randomized slide deck
	 * of wiki guides. Auto-advance pauses on hover/focus and is disabled
	 * entirely under prefers-reduced-motion; slide dots give manual control.
	 *
	 * Theme behaviour: the overlay sits on a photographic scrim that is
	 * dark in BOTH themes (white text is the only legible treatment over
	 * arbitrary photos — validated by the light-theme mock), so the text
	 * colors are overlay constants hardened with a text shadow rather than
	 * theme tokens; the scrim stops deepen slightly in dark mode where the
	 * surrounding UI makes bleed-through more visible. The no-image
	 * fallback card is fully theme-tokened.
	 */
	import { ArrowRight, Clock } from 'lucide-svelte';
	import { fade } from 'svelte/transition';
	import { onMount } from 'svelte';
	import { browser } from '$app/env';
	import { t } from '#lib/i18n/index.js';
	import type { GuideListItem } from '#lib/types/content.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';

	let { guides }: { guides: GuideListItem[] } = $props();

	// Randomized deck order — shuffled client-side only, after mount, so SSR
	// and hydration never mismatch. Reduced-motion viewers get a static hero
	// (the first slide) with no auto-advance.
	const reducedMotion = browser && matchMedia('(prefers-reduced-motion: reduce)').matches;
	let deck = $state<GuideListItem[]>([]);
	let index = $state(0);
	let paused = $state(false);
	let shuffledOnce = false;

	// Track the prop until the client-side shuffle takes over — plain capture
	// would go stale if the parent ever reloaded the pool.
	$effect(() => {
		if (!shuffledOnce) deck = guides;
	});

	// Preload every deck image up front — without it a freshly rotated slide
	// starts blank and pops in when the fetch finishes, reading as a flicker.
	function preloadDeck() {
		for (const g of guides) {
			const url = remoteImageUrl(g.featured_image_url ?? g.header_image_url ?? '');
			if (url) {
				const im = new Image();
				im.src = url;
			}
		}
	}

	// Shuffle + rotation run once on mount — NOT in an $effect: the shuffle
	// writes deck, so an effect reading it would retrigger itself forever.
	onMount(() => {
		preloadDeck();
		if (guides.length < 2) return;
		const shuffled = [...guides];
		for (let i = shuffled.length - 1; i > 0; i--) {
			const j = Math.floor(Math.random() * (i + 1));
			[shuffled[i], shuffled[j]] = [shuffled[j], shuffled[i]];
		}
		deck = shuffled;
		shuffledOnce = true;
		if (reducedMotion) return;
		const timer = setInterval(() => {
			if (!paused && deck.length > 0) index = (index + 1) % deck.length;
		}, 6000);
		return () => clearInterval(timer);
	});

	const guide = $derived(deck[index % Math.max(deck.length, 1)] ?? guides[0]);

	// Brand-cover fallback: slides stay visually consistent even when a guide
	// carries no media — the photographic brand covers are first-party static
	// assets that never fail CSP or expire. The pick is a stable hash of the
	// slug, so the same guide keeps the same cover across loads while the
	// deck as a whole varies.
	const brandCovers = [
		'/brand/study-abroad.jpg',
		'/brand/kigali-airplane-window.jpg',
		'/brand/kigali-skyline.jpg',
		'/brand/diaspora-community.jpg',
		'/brand/opportunity.jpg'
	];
	function brandCoverFor(slug: string): string {
		let h = 0;
		for (let i = 0; i < slug.length; i++) h = (h * 31 + slug.charCodeAt(i)) >>> 0;
		return brandCovers[h % brandCovers.length];
	}

	const primaryUrl = $derived(
		remoteImageUrl(guide?.featured_image_url ?? guide?.header_image_url ?? '')
	);
	const imageUrl = $derived(primaryUrl || brandCoverFor(guide?.slug ?? ''));

	// Broken/expired media descends to the brand cover instead of the glyph —
	// only the brand cover itself failing (essentially impossible) drops the
	// slide to the no-image layout.
	let imgFailed = $state(false);
	let brandFailed = $state(false);
	$effect(() => {
		void imageUrl;
		imgFailed = false;
	});
	const showImage = $derived(imageUrl !== '' && !brandFailed);
	const displayUrl = $derived(imgFailed ? brandCoverFor(guide?.slug ?? '') : imageUrl);

	// SSR hydration race: a broken/expired URL errors BEFORE hydration attaches
	// onerror, so the glyph would stick. Post-mount, a complete-but-empty img
	// is proof the error already happened — descend then. The check is only
	// reliable because the hero is NOT loading=lazy: Chromium reports lazy
	// images as complete before their fetch even starts, which would false-
	// positive every good image — and a hero is the LCP candidate anyway,
	// so it loads eager.
	function catchPreHydrationError(node: HTMLImageElement) {
		if (node.complete && node.naturalWidth === 0) {
			if (imgFailed) brandFailed = true;
			else imgFailed = true;
		}
	}
</script>

{#if guide}
<article
	class="overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]"
	onmouseenter={() => (paused = true)}
	onmouseleave={() => (paused = false)}
	onfocusin={() => (paused = true)}
	onfocusout={() => (paused = false)}
>
	{#if showImage}
		<div class="relative flex min-h-[260px] items-center sm:min-h-[300px]">
			{#key guide.id}
				<img
					src={displayUrl}
					alt=""
					width="960"
					height="540"
					decoding="async"
					{@attach catchPreHydrationError}
					onerror={() => (imgFailed ? (brandFailed = true) : (imgFailed = true))}
					class="absolute inset-0 h-full w-full object-cover"
					transition:fade={{ duration: 400 }}
				/>
			{/key}
			<!-- Deepened scrim: near-opaque at the text edge, still present at
			     the trailing edge so bright photos never swallow the layout;
			     dark mode deepens the mid stop where bleed reads stronger. -->
			<div class="absolute inset-0 bg-black/15"></div>
			<div
				class="absolute inset-0 bg-gradient-to-r from-black/90 via-black/60 to-black/25 dark:from-black/95 dark:via-black/70"
			></div>
			{#key guide.id}
				<div
					class="absolute inset-0 z-10 flex max-w-[85%] flex-col justify-center gap-2.5 p-5 sm:max-w-[65%] sm:p-7"
					transition:fade={{ duration: 300 }}
				>
					<p class="text-xs font-semibold uppercase tracking-wide text-emerald-300 [text-shadow:0_1px_2px_rgb(0_0_0/0.6)]">
						{t('wiki.featured_guide', 'Featured guide')}
					</p>
					<h2 class="line-clamp-2 text-xl font-bold text-white [text-shadow:0_1px_3px_rgb(0_0_0/0.7)] sm:text-2xl">
						{guide.title}
					</h2>
					{#if guide.purpose || guide.meta_description}
						<p class="line-clamp-2 text-sm text-white/85 [text-shadow:0_1px_2px_rgb(0_0_0/0.6)]">
							{guide.purpose ?? guide.meta_description}
						</p>
					{/if}
					<div class="mt-1 flex flex-wrap items-center gap-3">
						<a
							href="/guide/{guide.slug}"
							class="inline-flex items-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-semibold text-[var(--color-primary-contrast,white)] transition-opacity hover:opacity-90"
						>
							{t('wiki.explore_guide', 'Explore the guide')}
							<ArrowRight size={15} class="rtl:-scale-x-100" />
						</a>
						{#if guide.read_time_minutes}
							<span class="inline-flex items-center gap-1 text-xs text-white/75 [text-shadow:0_1px_2px_rgb(0_0_0/0.6)]">
								<Clock size={13} />
								{t('wiki.read_minutes', '{count} min read', { count: guide.read_time_minutes })}
							</span>
						{/if}
					</div>
				</div>
			{/key}
			{#if deck.length > 1}
				<div class="absolute bottom-3 right-4 z-10 flex items-center gap-1.5">
					{#each deck as _, i (i)}
						<button
							type="button"
							aria-label={t('wiki.featured_slide', 'Go to slide {n}', { n: i + 1 })}
							aria-current={i === index}
							onclick={() => (index = i)}
							class="h-1.5 rounded-full transition-all {i === index
								? 'w-5 bg-white'
								: 'w-1.5 bg-white/45 hover:bg-white/70'}"
						></button>
					{/each}
				</div>
			{/if}
		</div>
	{:else}
		{#key guide.id}
			<div class="flex min-w-0 flex-col justify-center gap-2.5 p-5 sm:p-6">
				<p class="text-xs font-semibold uppercase tracking-wide text-[var(--color-primary-text)]">
					{t('wiki.featured_guide', 'Featured guide')}
				</p>
				<h2 class="line-clamp-2 text-xl font-bold text-[var(--color-text)] sm:text-2xl">
					{guide.title}
				</h2>
				{#if guide.purpose || guide.meta_description}
					<p class="line-clamp-2 text-sm text-[var(--color-muted)]">
						{guide.purpose ?? guide.meta_description}
					</p>
				{/if}
				<div class="mt-1 flex flex-wrap items-center gap-3">
					<a
						href="/guide/{guide.slug}"
						class="inline-flex items-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-semibold text-[var(--color-primary-contrast,white)] transition-opacity hover:opacity-90"
					>
						{t('wiki.explore_guide', 'Explore the guide')}
						<ArrowRight size={15} class="rtl:-scale-x-100" />
					</a>
					{#if guide.read_time_minutes}
						<span class="inline-flex items-center gap-1 text-xs text-[var(--color-muted)]">
							<Clock size={13} />
							{t('wiki.read_minutes', '{count} min read', { count: guide.read_time_minutes })}
						</span>
					{/if}
				</div>
				{#if deck.length > 1}
					<div class="mt-2 flex items-center gap-1.5">
						{#each deck as _, i (i)}
							<button
								type="button"
								aria-label={t('wiki.featured_slide', 'Go to slide {n}', { n: i + 1 })}
								aria-current={i === index}
								onclick={() => (index = i)}
								class="h-1.5 rounded-full transition-all {i === index
									? 'w-5 bg-[var(--color-primary)]'
									: 'w-1.5 bg-[var(--color-muted)]/40 hover:bg-[var(--color-muted)]/70'}"
							></button>
						{/each}
					</div>
				{/if}
			</div>
		{/key}
	{/if}
</article>
{/if}
