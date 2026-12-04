<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { BookOpen, FileText, ArrowLeft } from 'lucide-svelte';
	import { EmptyState } from '#lib/components/ui/index.js';
	import { contentHref } from '#lib/utils/contentLink.js';
	import type { PageData } from './$types';

	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	let { data }: { data: PageData } = $props();

	const series = $derived(data.series);

	const title = $derived(
		t('series_detail.title', '{name} — {site}').replace('{name}', series.title)
	);
	// Section 26 — self-referencing canonical on the clean slug URL (never
	// the query-string form) so filtered/paginated hits consolidate.
	const canonical = $derived(`${siteOrigin}/series/${series.slug}`);
	const description = $derived(
		series.description ??
			t('series_detail.description', 'Posts in the {name} series.').replace(
				'{name}',
				series.title
			)
	);
</script>

<SeoHead title={title} description={description} ogTitle={title} canonical={canonical} ogImage={ogMediaUrl(page.url.origin, series?.cover_image_url) || ogCardUrl(page.url.origin, series?.id ?? 'series')} />

<div class="mx-auto w-full max-w-full">
	<!-- Series header -->
	<div class="border-b border-[var(--color-border)] px-4 py-4" style="margin-inline: max(1rem, calc((100% - 48rem)/2))">
		<a
			href="/series"
			class="mb-2 inline-flex items-center gap-1.5 text-sm text-[var(--color-text-subtle)] transition-colors hover:text-[var(--color-text)]"
		>
			<ArrowLeft class="rtl:-scale-x-100" size={16} /> {t('series_detail.back', 'All series')}
		</a>
		<div class="flex items-center gap-3">
			{#if series.cover_image_url}
				<img
					src={remoteImageUrl(series.cover_image_url)}
					alt=""
					class="h-12 w-12 shrink-0 rounded-[var(--radius)] object-cover"
				/>
			{:else}
				<span
					class="grid h-12 w-12 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-[var(--color-primary-text)]"
				>
					<BookOpen size={24} />
				</span>
			{/if}
			<div class="min-w-0 flex-1">
				<h1 class="truncate text-xl font-semibold text-[var(--color-text)]">{series.title}</h1>
				{#if series.status}
					<span class="text-xs capitalize text-[var(--color-muted)]">{series.status}</span>
				{/if}
			</div>
		</div>
		{#if series.description}
			<p class="mt-3 text-sm text-[var(--color-text-subtle)]">{series.description}</p>
		{/if}
	</div>

	<div class="mx-auto w-full max-w-3xl p-4">
		{#if data.posts.length === 0}
			<EmptyState icon={FileText} title={t('series_detail.empty', 'No posts in this series yet')} />
		{:else}
			<ol class="space-y-2">
				{#each data.posts as post (post.content_id)}
					<li>
						<a
							href={contentHref(post)}
							class="flex items-center gap-3 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:bg-[var(--color-surface-subtle)]"
						>
							<span
								class="grid h-8 w-8 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-sm font-semibold text-[var(--color-text-subtle)]"
							>
								{post.position}
							</span>
							<span class="min-w-0 flex-1">
								<span class="flex items-center gap-1.5 text-sm font-medium text-[var(--color-text)]">
									<FileText size={14} class="shrink-0 text-[var(--color-text-subtle)]" />
									<span class="truncate">{post.title}</span>
								</span>
								<span class="mt-0.5 block text-xs capitalize text-[var(--color-muted)]">
									{post.content_type ? post.content_type.replace(/_/g, ' ') : post.status}
								</span>
							</span>
						</a>
					</li>
				{/each}
			</ol>
		{/if}
	</div>
</div>
