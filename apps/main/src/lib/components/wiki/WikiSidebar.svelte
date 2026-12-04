<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// Route-level right-sidebar bundle for wiki pages (registered via
	// SetSidebar — renders above the global widget rail, ADR-058):
	//   Quick Facts → Need Help? → Related Articles → Popular Cities.
	import { ArrowRight, BookOpen, FileText, HelpCircle, Library, List, MapPin } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import WikiQuickFacts from './WikiQuickFacts.svelte';
	import type { WikiDestination, WikiPageIndex } from '#lib/types/index.js';
	import type { GuideListItem } from '#lib/types/content.js';

	let {
		spaceSlug,
		spaceName,
		spaceId = '',
		spaceLevel = '',
		pages = [],
		guides = [],
		currentPageSlug = '',
		toc = [],
		wikiOnly = false
	}: {
		spaceSlug: string;
		spaceName: string;
		spaceId?: string;
		spaceLevel?: string;
		pages?: WikiPageIndex[];
		/** §80 guide-library blend — small SSR sample of destination guides. */
		guides?: GuideListItem[];
		/** Exclude this page from the related list (detail view). */
		currentPageSlug?: string;
		/** §80 Wiki Topic Pages — ON THIS PAGE anchors: the page's
		 *  fields.sections[] plus rollup/directory panels. Rendered when
		 *  the page has ≥2 sections. */
		toc?: Array<{ id: string; label: string }>;
		/** §80 attractions: wiki-only spaces have no community surface —
		 *  hides the "Need Help? / Join Community" block (the /spaces
		 *  route redirects to the wiki anyway). */
		wikiOnly?: boolean;
	} = $props();

	// Related articles: featured pages first, then the rest in index order.
	const eligible = $derived(pages.filter((p) => p.slug !== currentPageSlug));
	const related = $derived(
		[...eligible]
			.sort((a, b) => Number(b.is_featured) - Number(a.is_featured))
			.slice(0, 5)
	);
	const hasMore = $derived(eligible.length > related.length);

	// Popular places — child destinations that already have wiki pages (the
	// endpoint defaults has_wiki=true), rendered for geo spaces only. The
	// ?within= filter resolves the whole subtree in ONE call — cities of a
	// state, or cities of every state under a country — so there's no
	// per-region fan-out. When no city wikis exist we fall back to the
	// space's direct children (states/regions with pages).
	const isGeoSpace = $derived(spaceLevel === 'country' || spaceLevel === 'state');
	let cities = $state<WikiDestination[]>([]);

	// "Popular" = most wiki content; ties break alphabetically for stability.
	function sortPlaces(list: WikiDestination[]): WikiDestination[] {
		return [...list].sort(
			(a, b) => b.page_count - a.page_count || a.name.localeCompare(b.name)
		);
	}

	$effect(() => {
		// Non-geo spaces have no popular-places rail — clear the previous
		// space's list (this component persists across wiki navigations).
		if (!isGeoSpace) {
			cities = [];
			return;
		}
		let cancelled = false;
		const slug = spaceSlug;

		const fetchDestinations = async (
			params: Record<string, string>
		): Promise<WikiDestination[]> => {
			const res = await api.get<WikiDestination[]>(
				`/wiki/destinations?${new URLSearchParams(params).toString()}`
			);
			return res.data ?? [];
		};

		(async () => {
			try {
				let places = await fetchDestinations({ within: slug, level: 'city' });
				if (places.length === 0) places = await fetchDestinations({ parent: slug });
				if (!cancelled) cities = sortPlaces(places);
			} catch {
				if (!cancelled) cities = [];
			}
		})();

		return () => {
			cancelled = true;
		};
	});

	const placesLabel = $derived(
		cities[0]?.level === 'city'
			? t('wiki.popular_cities', 'Popular Cities')
			: t('wiki.popular_places', 'Popular Places')
	);
	const seeAllLabel = $derived(
		cities[0]?.level === 'city'
			? t('wiki.see_all_cities', 'See all cities')
			: t('wiki.see_all', 'See all')
	);
</script>

{#if toc.length > 0}
	<!-- §80 Wiki Topic Pages — ON THIS PAGE anchor list: the page's
	     field-table sections plus rollup/directory panels. -->
	<nav
		class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4"
		aria-label={t('wiki.on_this_page', 'On this page')}
	>
		<h2 class="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
			<List size={14} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.on_this_page', 'On this page')}
		</h2>
		<ul class="space-y-1.5">
			{#each toc as item (item.id)}
				<li>
					<a
						href="#{item.id}"
						class="block truncate text-sm text-[var(--color-text)] transition-colors hover:text-[var(--color-primary-text)]"
					>
						{item.label}
					</a>
				</li>
			{/each}
		</ul>
	</nav>
{/if}

{#if spaceId}
	<WikiQuickFacts entityType="space" entityId={spaceId} />
{/if}

<!-- Need Help? — routes readers to the destination's community space.
     Hidden for wiki-only spaces (§80 attractions) — they have no community. -->
{#if !wikiOnly}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-1.5 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<HelpCircle size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.need_help', 'Need Help?')}
		</h2>
		<p class="mb-3 text-xs leading-relaxed text-[var(--color-muted)]">
			{t('wiki.need_help_body', 'Ask questions, get advice, and connect with people already in {name}.', { name: spaceName })}
		</p>
		<a
			href="/spaces/{encodeURIComponent(spaceSlug)}"
			class="inline-flex w-full items-center justify-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-success)] px-3 py-2 text-sm font-medium text-white transition-opacity hover:opacity-90"
		>
			{t('wiki.join_community', 'Join Community')}
			<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
		</a>
	</section>
{/if}

{#if guides.length > 0}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-1.5 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<BookOpen size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{t('wiki.step_by_step_guides', 'Step-by-step guides')}
		</h2>
		<p class="mb-2 text-xs leading-relaxed text-[var(--color-muted)]">
			{t('wiki.step_by_step_guides_body', 'Practical playbooks for what to do next in {name}.', { name: spaceName })}
		</p>
		<ul class="divide-y divide-[var(--color-border)]">
			{#each guides as guide (guide.id)}
				<li>
					<a href="/guide/{encodeURIComponent(guide.slug)}" class="group block py-2.5">
						<span class="line-clamp-2 text-sm font-medium text-[var(--color-text)] transition-colors group-hover:text-[var(--color-primary-text)]">{guide.title}</span>
						<span class="mt-1 flex items-center gap-2 text-xs text-[var(--color-muted)]">
							{#if guide.guide_category}<span class="capitalize">{guide.guide_category.replaceAll('_', ' ')}</span>{/if}
							{#if guide.read_time_minutes}<span>{t('content.read_time', '{n} min read', { n: String(guide.read_time_minutes) })}</span>{/if}
						</span>
					</a>
				</li>
			{/each}
		</ul>
		<a href="/wiki/{encodeURIComponent(spaceSlug)}/guides" class="mt-2 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline">
			{t('wiki.view_all_guides', 'View all guides')}
			<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
		</a>
	</section>
{/if}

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

{#if cities.length > 0}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-2 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<MapPin size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{placesLabel}
		</h2>
		<ul class="divide-y divide-[var(--color-border)]">
			{#each cities.slice(0, 5) as city (city.slug)}
				<li>
					<a
						href="/wiki/{encodeURIComponent(city.slug)}"
						class="flex items-center gap-2.5 py-2 transition-colors"
					>
						<span
							class="grid h-8 w-8 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)]"
						>
							<MapPin size={14} class="text-[var(--color-muted)]" aria-hidden="true" />
						</span>
						<span class="min-w-0">
							<span class="block truncate text-sm font-medium text-[var(--color-text)]">
								{city.name}
							</span>
							{#if city.geo_code}
								<span class="block truncate text-xs text-[var(--color-muted)]">{city.geo_code}</span>
							{/if}
						</span>
					</a>
				</li>
			{/each}
		</ul>
		{#if cities.length > 5}
			<a
				href="/wiki"
				class="mt-2 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline"
			>
				{seeAllLabel}
				<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
			</a>
		{/if}
	</section>
{/if}
