<script lang="ts">
	/**
	 * WikiDestinationCard — photo-first destination card for the wiki
	 * directory + featured carousel (§80 Hub UX). Art fallback chain:
	 * header photo → centered logo on tinted surface → flag cover for geo
	 * levels → globe tile. The flag badge renders top-start only when a
	 * photo is shown (flag accent, owner decision 4).
	 */
	import { Globe } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import { flagUrl } from '#lib/utils/flags.js';
	import { destinationArt } from './wikiHub.js';

	let {
		slug,
		name,
		geoCode = '',
		level = '',
		pageCount,
		headerUrl = '',
		logoUrl = '',
		href,
		class: className = ''
	}: {
		slug: string;
		name: string;
		geoCode?: string;
		level?: string;
		pageCount: number;
		headerUrl?: string;
		logoUrl?: string;
		href: string;
		class?: string;
	} = $props();

	// Broken/expired media descends the fallback chain instead of rendering
	// the browser's broken-image glyph — a failed photo retries as logo,
	// a failed logo as flag, and so on.
	let failedArt = $state(new Set<string>());
	const art = $derived(
		destinationArt({
			headerUrl: headerUrl && !failedArt.has(headerUrl) ? headerUrl : '',
			logoUrl: logoUrl && !failedArt.has(logoUrl) ? logoUrl : '',
			geoCode,
			level
		})
	);

	function artError(url: string) {
		failedArt = new Set(failedArt).add(url);
	}
	const flag = $derived(art.kind !== 'globe' && geoCode ? flagUrl(geoCode) : null);
	const guidesLabel = $derived(
		pageCount === 1
			? t('wiki.guides_count_one', '{count} guide', { count: pageCount })
			: t('wiki.guides_count', '{count} guides', { count: pageCount })
	);
</script>

<a
	{href}
	class="group relative block overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] transition-shadow hover:shadow-md {className}"
	style="content-visibility: auto"
>
	<div class="relative aspect-[4/3] overflow-hidden">
		{#if art.kind === 'photo'}
			{@const photoUrl = art.url}
			<img
				src={photoUrl}
				alt=""
				width="640"
				height="480"
				loading="lazy"
				decoding="async"
				onerror={() => artError(photoUrl)}
				class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
			/>
		{:else if art.kind === 'logo'}
			{@const logoArtUrl = art.url}
			<div class="grid h-full w-full place-items-center bg-[var(--color-surface-subtle)]">
				<img
					src={logoArtUrl}
					alt=""
					width="128"
					height="128"
					loading="lazy"
					decoding="async"
					onerror={() => artError(logoArtUrl)}
					class="h-20 w-20 object-contain transition-transform duration-300 group-hover:scale-105"
				/>
			</div>
		{:else if art.kind === 'flag' && flag}
			<img
				src={flag}
				alt=""
				width="640"
				height="480"
				loading="lazy"
				decoding="async"
				class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
			/>
		{:else}
			<div class="grid h-full w-full place-items-center bg-[var(--color-surface-subtle)] text-[var(--color-muted)]">
				<Globe size={40} strokeWidth={1.5} />
			</div>
		{/if}

		<!-- bottom gradient overlay: name + geo chip + guides count -->
		<div
			class="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/70 via-black/35 to-transparent px-3 pb-2.5 pt-10"
		>
			<div class="flex items-end justify-between gap-2">
				<div class="min-w-0">
					<div class="truncate text-sm font-semibold text-white">{name}</div>
					<div class="text-xs text-white/80">{guidesLabel}</div>
				</div>
				{#if geoCode}
					<span
						class="shrink-0 rounded-full bg-white/15 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-white backdrop-blur-sm"
					>
						{geoCode}
					</span>
				{/if}
			</div>
		</div>

		<!-- flag accent badge — photos only (owner decision 4) -->
		{#if art.kind === 'photo' && flag}
			<img
				src={flag}
				alt=""
				width="20"
				height="14"
				class="absolute start-2.5 top-2.5 h-3.5 w-5 rounded-sm object-cover shadow-sm ring-1 ring-black/20"
			/>
		{/if}
	</div>
</a>
