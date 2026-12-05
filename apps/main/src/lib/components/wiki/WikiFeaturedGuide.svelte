<script lang="ts">
	/**
	 * WikiFeaturedGuide — the hub's featured-guide hero card (§80 Hub UX):
	 * eyebrow, clamped title, purpose excerpt, read-time chip, primary CTA,
	 * right-side cover image (stacked on top at mobile). Falls back to a
	 * no-image layout when the payload carries no featured media.
	 */
	import { ArrowRight, Clock } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import type { GuideListItem } from '#lib/types/content.js';

	let { guide }: { guide: GuideListItem } = $props();

	const imageUrl = $derived(guide.featured_image_url ?? guide.header_image_url ?? '');
	// Broken/expired media must not render the browser's broken-image glyph —
	// an errored cover degrades to the no-image layout instead.
	let imgFailed = $state(false);
	$effect(() => {
		void imageUrl;
		imgFailed = false;
	});
	const showImage = $derived(imageUrl !== '' && !imgFailed);

	// SSR hydration race: a broken/expired URL errors BEFORE hydration attaches
	// onerror, so the glyph would stick. Post-mount, a complete-but-empty img
	// is proof the error already happened — descend then.
	function catchPreHydrationError(node: HTMLImageElement) {
		if (node.complete && node.naturalWidth === 0) imgFailed = true;
	}
</script>

<article
	class="overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]"
>
	<div class="flex flex-col {showImage ? 'sm:flex-row' : ''}">
		{#if showImage}
			<div class="aspect-video shrink-0 overflow-hidden sm:aspect-auto sm:w-2/5">
				<img
					src={imageUrl}
					alt=""
					width="640"
					height="360"
					loading="lazy"
					decoding="async"
					{@attach catchPreHydrationError}
					onerror={() => (imgFailed = true)}
					class="h-full w-full object-cover"
				/>
			</div>
		{/if}
		<div class="flex min-w-0 flex-1 flex-col justify-center gap-2.5 p-5 sm:p-6">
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
					{t('wiki.read_guide', 'Read guide')}
					<ArrowRight size={15} class="rtl:-scale-x-100" />
				</a>
				{#if guide.read_time_minutes}
					<span class="inline-flex items-center gap-1 text-xs text-[var(--color-muted)]">
						<Clock size={13} />
						{t('wiki.read_minutes', '{count} min read', { count: guide.read_time_minutes })}
					</span>
				{/if}
			</div>
		</div>
	</div>
</article>
