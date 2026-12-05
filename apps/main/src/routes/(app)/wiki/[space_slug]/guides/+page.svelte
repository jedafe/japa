<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// Destination Guide Library Blend — a scoped version of the /guides
	// library inside the destination wiki's knowledge-hub chrome.
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { t, siteName } from '#lib/i18n/index.js';
	import { BookOpen, ChevronDown, ChevronRight, Filter, Loader2, PenSquare, Pin, PinOff, X } from 'lucide-svelte';
	import { EmptyState, ListPageBar, Modal, PageAction, UrlTabs, type UrlTab } from '#lib/components/ui/index.js';
	import Autocomplete, { type AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import { staticAutocompleteFetcher } from '#lib/autocomplete.js';
	import ContentGridCard from '#lib/components/feed/ContentGridCard.svelte';
	import SetSidebar from '#lib/components/shell/SetSidebar.svelte';
	import WikiSidebar from '#lib/components/wiki/WikiSidebar.svelte';
	import WikiTabs from '#lib/components/wiki/WikiTabs.svelte';
	import WikiMobileRail from '#lib/components/wiki/WikiMobileRail.svelte';
	import { guideToFeedItem } from '#lib/utils/guide.js';
	import { flagUrl } from '#lib/utils/flags.js';
	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { breadcrumbJsonLd } from '#lib/seo/breadcrumbs.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';
	import { api } from '#lib/api/client.js';
	import type { GuideListItem } from '#lib/types/content.js';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	// SSR seeds the first page; query-param navigations reseed through the
	// effect because SvelteKit reuses this component instance.
	// svelte-ignore state_referenced_locally
	let items = $state<GuideListItem[]>(data.items);
	// svelte-ignore state_referenced_locally
	let nextOffset = $state<number | null>(data.nextOffset);
	let loadingMore = $state(false);
	let moreError = $state(false);
	let filtersModalOpen = $state(false);

	$effect(() => {
		items = data.items;
		nextOffset = data.nextOffset;
		moreError = false;
	});

	const space = $derived(data.spaceDetail?.space ?? null);
	const spaceName = $derived(data.spaceDetail?.space?.name ?? data.index[0]?.space_name ?? data.spaceSlug);
	// The composer pre-selects the space from ?space=<slug> when the author
	// has joined it; non-members fall back to manual selection there.
	const createHref = $derived(
		`/studio/create?type=guide&space=${encodeURIComponent(data.spaceSlug)}`
	);
	const loginHref = $derived(`/login?redirect=${encodeURIComponent(createHref)}`);
	const spaceLevel = $derived(data.spaceDetail?.space?.level ?? '');
	const spaceId = $derived(data.spaceDetail?.space?.id ?? data.index[0]?.space_id ?? '');
	const logoUrl = $derived(data.spaceDetail?.logo_url ?? data.spaceDetail?.space?.logo_url ?? '');
	const displayLogo = $derived(spaceLevel === 'country' ? flagUrl(space?.geo_code) ?? logoUrl : logoUrl);
	const feedItems = $derived(items.map(guideToFeedItem));
	const title = $derived(t('wiki.guides_meta_title', '{name} Guides — {site}', { name: spaceName, site: siteName() }));
	// §80 type-aware wording — the relocation verb chain fits geo destinations
	// but is meaningless for institutions/entities, so non-geo libraries use a
	// plain institutional template with the space name.
	const description = $derived(
		data.wikiScope === 'geo'
			? t('wiki.guides_meta_description', 'Step-by-step playbooks for studying, working, moving, and settling in {name}.', { name: spaceName })
			: t('wiki.guides_meta_description_entity', 'Step-by-step playbooks and practical guides for {name}.', { name: spaceName })
	);
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	const canonicalUrl = $derived(siteOrigin + page.url.pathname);
	const heroUrl = $derived(data.spaceDetail?.header_url || '');
	const ogImage = $derived(ogMediaUrl(page.url.origin, heroUrl) || ogCardUrl(page.url.origin, `wiki-guides:${data.spaceSlug}`));
	const breadcrumbLd = $derived(
		breadcrumbJsonLd([
			{ name: 'Home', path: siteOrigin },
			{ name: t('wiki.heading', 'Wiki'), path: `${siteOrigin}/wiki` },
			{ name: t('wiki.destinations_crumb', 'Destinations'), path: `${siteOrigin}/wiki/destinations` },
			...(data.ancestors ?? []).map((anc) => ({
				name: anc.name,
				path: `${siteOrigin}/wiki/${encodeURIComponent(anc.slug)}`
			})),
			{ name: spaceName, path: `${siteOrigin}/wiki/${encodeURIComponent(data.spaceSlug)}` },
			{ name: t('wiki.guides_tab', 'Guides'), path: canonicalUrl }
		])
	);
	const collectionLd = $derived({
		'@context': 'https://schema.org',
		'@type': 'CollectionPage',
		name: title,
		description,
		url: canonicalUrl
	});

	const tabs = $derived<UrlTab[]>([
		{ value: 'latest', label: t('guides.tab_latest', 'Latest') },
		{ value: 'popular', label: t('guides.tab_popular', 'Popular') },
		{ value: 'featured', label: t('guides.tab_featured', 'Featured') },
		{ value: 'roadmap', label: t('guides.tab_roadmap', 'Roadmap') }
	]);
	const basePath = $derived(`/wiki/${encodeURIComponent(data.spaceSlug)}/guides`);

	function queryFor(tab: string, category = data.category, stage = ''): string {
		const params = new URLSearchParams();
		if (tab !== 'latest') params.set('tab', tab);
		if (category) params.set('category', category);
		if (tab === 'roadmap' && stage) params.set('stage', stage);
		const qs = params.toString();
		return qs ? `${basePath}?${qs}` : basePath;
	}
	function switchTab(tab: string) { goto(queryFor(tab)); }
	function applyCategory(slug: string) { goto(queryFor(data.tab, slug, data.stage)); }
	function applyStage(stage: string) { goto(queryFor('roadmap', data.category, stage === 'all' ? '' : stage)); }

	const categoryOptions = $derived<AutocompleteItem[]>(data.categories.map((c) => ({ id: c.Slug, label: c.Label })));
	const categoryFetcher = $derived(staticAutocompleteFetcher(categoryOptions));
	const selectedCategoryLabel = $derived(data.categories.find((c) => c.Slug === data.category)?.Label ?? null);
	const hasActiveFilters = $derived(!!data.category);

	const JOURNEY_STAGE_ORDER = ['considering','planning','preparing','applied','approved','relocated','settled'] as const;
	function humanizeKey(key: string): string {
		return key.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
	}
	const roadmapGroups = $derived.by(() => {
		const groups: { stage: string; label: string; items: ReturnType<typeof guideToFeedItem>[] }[] = [];
		const byStage = new Map<string, GuideListItem[]>();
		for (const g of items) {
			const stage = (g.journey_stage ?? '').trim() || 'general';
			const list = byStage.get(stage) ?? [];
			list.push(g);
			byStage.set(stage, list);
		}
		for (const stage of JOURNEY_STAGE_ORDER) {
			const list = byStage.get(stage);
			if (list?.length) {
				groups.push({ stage, label: t(`japa_stage.${stage}`, humanizeKey(stage)), items: list.map(guideToFeedItem) });
				byStage.delete(stage);
			}
		}
		for (const [stage, list] of byStage) {
			groups.push({
				stage,
				label: stage === 'general' ? t('guides.journey_stage.general', 'General') : humanizeKey(stage),
				items: list.map(guideToFeedItem)
			});
		}
		return groups;
	});
	const selectedStage = $derived(data.stage || 'all');
	const stageFilters = $derived([
		{ stage: 'all', label: t('common.all', 'All'), count: items.length },
		...roadmapGroups.map((g) => ({ stage: g.stage, label: g.label, count: g.items.length }))
	]);
	const visibleGroups = $derived(selectedStage === 'all' ? roadmapGroups : roadmapGroups.filter((g) => g.stage === selectedStage));

	async function loadMore() {
		if (!nextOffset || loadingMore) return;
		loadingMore = true;
		moreError = false;
		try {
			const params = new URLSearchParams({
				sort: data.tab,
				page_size: String(data.pageSize),
				page_offset: String(nextOffset)
			});
			if (data.category) params.set('guide_category', data.category);
			const res = await api.getEnvelope<GuideListItem[]>(`/wiki/${encodeURIComponent(data.spaceSlug)}/guides?${params.toString()}`);
			const rows = res.data ?? [];
			const seen = new Set(items.map((i) => i.id));
			items = [...items, ...rows.filter((r) => !seen.has(r.id) && !!seen.add(r.id))];
			const envelopeHasMore = res.envelope?.has_more === true;
			nextOffset = envelopeHasMore ? nextOffset + rows.length : null;
		} catch {
			moreError = true;
		} finally {
			loadingMore = false;
		}
	}

	// --- §80 per-destination curation — pin management in place -----------
	// Owner/moderators of the wiki-bearing space curate its library directly
	// from the cards. The gate mirrors the router's RequireSpacePermission
	// semantics: space owner/assigned moderator, a static spaces.moderate
	// node holder, or the wildcard — anything less would 403 on click.
	// Pinning auto-assigns additively server-side (a geo-scoped row needs no
	// prior direct assignment); position 0 means append after the current
	// maximum, so no pin-list read is needed.
	const canCurate = $derived(
		!!(data.spaceDetail?.is_owner || data.spaceDetail?.is_moderator) ||
		data.userPermissions.includes('spaces.moderate') ||
		data.userPermissions.includes('*')
	);
	const pinStateById = $derived(new Map(items.map((g) => [g.id, g.pinned === true])));
	let pinningId = $state<string | null>(null);

	async function togglePin(itemId: string) {
		if (pinningId) return;
		pinningId = itemId;
		const was = pinStateById.get(itemId) === true;
		// Optimistic — rollback restores the prior state on failure.
		items = items.map((g) => (g.id === itemId ? { ...g, pinned: !was } : g));
		try {
			const res = was
				? await api.delete<{ unpinned: boolean }>(`/spaces/${encodeURIComponent(data.spaceSlug)}/pinned/${itemId}`)
				: await api.post<{ id: string }>(`/spaces/${encodeURIComponent(data.spaceSlug)}/pinned`, {
						content_id: itemId,
						position: 0
					});
			if (res.error) throw new Error(res.error.message);
		} catch {
			items = items.map((g) => (g.id === itemId ? { ...g, pinned: was } : g));
		}
		pinningId = null;
	}
</script>

<SeoHead
	{title}
	{description}
	canonical={canonicalUrl}
	{ogImage}
	robots={data.loadError || items.length === 0 ? 'noindex,follow' : ''}
	jsonLd={[collectionLd, breadcrumbLd]}
/>

{#snippet guideCard(item: ReturnType<typeof guideToFeedItem>)}
	{@const pinned = pinStateById.get(item.id) === true}
	<div class="group relative block">
		<ContentGridCard {item} />
		{#if pinned}
			<span class="pointer-events-none absolute start-2 top-2 z-10 flex items-center gap-0.5 rounded-full bg-[var(--color-primary)]/10 px-2 py-0.5 text-[10px] font-medium text-[var(--color-primary-text)]">
				<Pin size={10} /> {t('space.pinned', 'Pinned')}
			</span>
		{/if}
		{#if canCurate}
			<div class="absolute end-2 top-2 z-10 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
				<button
					type="button"
					disabled={pinningId === item.id}
					onclick={() => togglePin(item.id)}
					class="grid h-7 w-7 place-items-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface)]/90 shadow-sm backdrop-blur-sm transition-colors {pinned ? 'text-[var(--color-primary-text)]' : 'text-[var(--color-muted)] hover:text-[var(--color-text)]'} disabled:opacity-50"
					title={pinned ? t('space.unpin', 'Unpin') : t('space.pin', 'Pin')}
					aria-label={pinned ? t('space.unpin', 'Unpin') : t('space.pin', 'Pin')}
					aria-pressed={pinned}
				>
					{#if pinningId === item.id}
						<Loader2 size={13} class="animate-spin" />
					{:else if pinned}
						<PinOff size={13} />
					{:else}
						<Pin size={13} />
					{/if}
				</button>
			</div>
		{/if}
	</div>
{/snippet}

<SetSidebar>
	<WikiSidebar
		spaceSlug={data.spaceSlug}
		spaceName={spaceName}
		spaceId={spaceId}
		spaceLevel={spaceLevel}
		pages={data.index}
		wikiOnly={data.spaceDetail?.wiki_only ?? false}
	/>
</SetSidebar>

<div class="mx-auto w-full max-w-full">
	<div class="border-b border-[var(--color-border)] px-4 py-2.5 sm:px-6" style="margin-inline: max(1rem, calc((100% - 48rem)/2))">
		<nav aria-label={t('a11y.breadcrumb', 'Breadcrumb')} class="min-w-0 text-xs text-[var(--color-muted)]">
			<ol class="flex items-center gap-1.5">
				<li><a href="/wiki" class="transition-colors hover:text-[var(--color-text)]">{t('wiki.heading', 'Wiki')}</a></li>
				<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
				<li><a href="/wiki/destinations" class="transition-colors hover:text-[var(--color-text)]">{t('wiki.destinations_crumb', 'Destinations')}</a></li>
				{#each data.ancestors ?? [] as anc (anc.slug)}
					<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
					<li><a href="/wiki/{encodeURIComponent(anc.slug)}" class="truncate transition-colors hover:text-[var(--color-text)]">{anc.name}</a></li>
				{/each}
				<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
				<li><a href="/wiki/{encodeURIComponent(data.spaceSlug)}" class="truncate transition-colors hover:text-[var(--color-text)]">{spaceName}</a></li>
				<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
				<li class="truncate font-medium text-[var(--color-text)]">{t('wiki.guides_tab', 'Guides')}</li>
			</ol>
		</nav>
	</div>

	<div class="mx-auto flex w-full max-w-3xl items-start gap-3 px-4 pt-5">
		{#if displayLogo}
			<img src={displayLogo} alt="" class="h-11 w-11 shrink-0 rounded-[var(--radius)] border border-[var(--color-border)] object-cover" />
		{/if}
		<div class="min-w-0 flex-1">
			<h1 class="text-2xl font-semibold text-[var(--color-text)]">{t('wiki.guides_title', '{name} Guides', { name: spaceName })}</h1>
			<p class="mt-0.5 text-sm text-[var(--color-muted)]">{description}</p>
		</div>
	</div>

	<div class="sticky top-0 z-[15] mx-auto w-full max-w-3xl px-1 sm:px-3">
		<WikiTabs spaceSlug={data.spaceSlug} categories={data.apiCategories} pages={data.index} active="guides" />
	</div>

	<div class="mx-auto w-full max-w-3xl px-4 pb-8">
		<ListPageBar>
			<UrlTabs {tabs} value={data.tab} onValueChange={(v) => switchTab(v)} class="!border-b-0 !bg-transparent" />
			{#snippet actions()}
				<button
					type="button"
					onclick={() => (filtersModalOpen = true)}
					class="inline-flex shrink-0 items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				>
					{t('common.filters', 'Filters')}
					{#if hasActiveFilters}<span class="ms-0.5 h-2 w-2 rounded-full bg-[var(--color-primary)]" aria-hidden="true"></span>{/if}
					<Filter size={16} />
				</button>
				{#if data.authed}
					<PageAction href={createHref} icon={PenSquare} label={t('guides.new_guide', 'New guide')} />
				{:else}
					<PageAction href={loginHref} icon={PenSquare} label={t('guides.new_guide', 'New guide')} />
				{/if}
			{/snippet}
		</ListPageBar>

		<Modal bind:open={filtersModalOpen} title={t('common.filters', 'Filters')} icon={Filter} size="lg">
			{#snippet children()}
				<div class="flex flex-wrap items-center gap-3">
					<div class="w-56">
						<Autocomplete
							id="wiki-guides-category"
							placeholder={t('guides.filter_category_all', 'All categories')}
							ariaLabel={t('guides.filter_category', 'Category')}
							emptyMessage={t('common.no_results', 'No results found')}
							fetcher={categoryFetcher}
							initialFetcher={categoryFetcher}
							selectedId={data.category || null}
							selectedLabel={selectedCategoryLabel}
							onSelect={(item) => applyCategory(item.id)}
							onClear={() => applyCategory('')}
						/>
					</div>
					{#if hasActiveFilters}
						<button type="button" onclick={() => applyCategory('')} class="inline-flex items-center gap-1 text-xs text-[var(--color-muted)] underline hover:text-[var(--color-text)]">
							<X size={12} /> {t('common.clear_filters', 'Clear filters')}
						</button>
					{/if}
				</div>
			{/snippet}
		</Modal>

		{#if data.loadError}
			<p class="py-12 text-center text-[var(--color-text-subtle)]">{t('guides.load_error', 'Failed to load guides. Please try again later.')}</p>
		{:else if data.tab === 'roadmap'}
			{#if roadmapGroups.length === 0}
				<EmptyState icon={BookOpen} title={t('wiki.guides_empty_title', 'No guides yet')} body={t('wiki.guides_empty_body', 'Step-by-step playbooks for {name} will appear here as they are published.', { name: spaceName })} />
			{:else}
				{#if data.roadmapTruncated}
					<p class="mb-3 text-center text-xs text-[var(--color-muted)]">{t('guides.roadmap_truncated', 'Showing the first {n} guides — use the category filter to narrow down.', { n: String(items.length) })}</p>
				{/if}
				<div class="mb-4 flex items-center gap-1 overflow-x-auto" role="tablist" aria-label={t('guides.filter_stage', 'Filter by journey stage')}>
					{#each stageFilters as filter (filter.stage)}
						<button type="button" role="tab" aria-selected={selectedStage === filter.stage} onclick={() => applyStage(filter.stage)} class="inline-flex shrink-0 items-center gap-1 rounded-full px-2.5 py-1.5 text-xs font-medium transition-colors {selectedStage === filter.stage ? 'bg-[var(--color-primary)] text-[var(--color-primary-contrast)]' : 'text-[var(--color-text-subtle)] hover:bg-[var(--color-surface-subtle)]'}">
							{filter.label} <span class={selectedStage === filter.stage ? 'opacity-80' : 'text-[var(--color-muted)]'}>{filter.count}</span>
						</button>
					{/each}
				</div>
				<div class="space-y-6">
					{#each visibleGroups as group, i (group.stage)}
						<section>
							<div class="mb-2 flex items-center gap-2">
								<span class="grid h-6 w-6 place-items-center rounded-full bg-[var(--color-primary)]/10 text-xs font-semibold text-[var(--color-primary-text)]">{i + 1}</span>
								<h2 class="text-sm font-semibold text-[var(--color-text)]">{group.label}</h2>
								<span class="text-xs text-[var(--color-muted)]">{group.items.length}</span>
							</div>
							<div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
								{#each group.items as item (item.id)}{@render guideCard(item)}{/each}
							</div>
						</section>
					{/each}
				</div>
			{/if}
		{:else if feedItems.length === 0}
			<EmptyState icon={BookOpen} title={t('wiki.guides_empty_title', 'No guides yet')} body={t('wiki.guides_empty_body', 'Step-by-step playbooks for {name} will appear here as they are published.', { name: spaceName })} />
		{:else}
			<div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
				{#each feedItems as item (item.id)}{@render guideCard(item)}{/each}
			</div>
			{#if moreError}<p class="mt-4 text-center text-sm text-[var(--color-text-subtle)]">{t('guides.load_error', 'Failed to load guides. Please try again later.')}</p>{/if}
			{#if nextOffset}
				<div class="mt-4 flex justify-center">
					<button type="button" onclick={loadMore} disabled={loadingMore} class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-50">
						{loadingMore ? t('common.loading', 'Loading…') : t('guides.load_more', 'Load more')} <ChevronDown size={14} />
					</button>
				</div>
			{/if}
		{/if}

		<!-- §80 Hub UX — inline fallbacks for the rail cards the shell hides
		     below 1280px. The guides card is excluded here (this IS the
		     guides surface); the empty default keeps it unrendered. -->
		<WikiMobileRail
			spaceSlug={data.spaceSlug}
			spaceName={spaceName}
			spaceId={spaceId}
			spaceLevel={spaceLevel}
			pages={data.index}
		/>
	</div>
</div>
