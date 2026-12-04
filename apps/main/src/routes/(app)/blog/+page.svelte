<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { t } from '#lib/i18n/index.js';
	import { BookOpen, ArrowRight, Filter, Loader2 } from 'lucide-svelte';
	import { EmptyState, ListPageBar, Modal, UrlTabs, type UrlTab } from '#lib/components/ui/index.js';
	import type { FeedItem, BlogSeries } from '#lib/types/index.js';
	import ContentGridCard from '#lib/components/feed/ContentGridCard.svelte';
	import Autocomplete, { type AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import { api } from '#lib/api/client.js';
	import type { PageData } from './$types';

	import { untrack } from 'svelte';
	import type { ContentArticle } from '#lib/types/content.js';
	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	let { data }: { data: PageData } = $props();

	

	interface SpaceOption {
		id: string;
		name: string;
		slug: string;
	}

	interface TagOption {
		id: string;
		name: string;
		slug: string;
	}

	interface UserOption {
		id: string;
		username: string;
		display_name?: string;
	}

	let spaces = $state<SpaceOption[]>([]);
	let tags = $state<TagOption[]>([]);
	let users = $state<UserOption[]>([]);
	let series = $state<BlogSeries[]>([]);
	let filterTag = $state('');
	let filterSpaceId = $state('');
	let filterAuthorId = $state('');
	let filterSeriesId = $state('');
	let filtersModalOpen = $state(false);
	// A modal left open across a switch to a tab without filters must not linger.
	$effect(() => {
		if (data.tab !== 'latest' && data.tab !== 'top') filtersModalOpen = false;
	});

	// Sync local filter state with the URL-driven server data on navigation.
	$effect(() => {
		filterTag = data.tag ?? '';
		filterSpaceId = data.spaceId ?? '';
		filterAuthorId = data.authorId ?? '';
		filterSeriesId = data.seriesId ?? '';
	});

	// Load a small set of initial filter suggestions once on client mount
	// (Rule 16 — all data from API). The full live search is handled by each
	// Autocomplete fetcher below.
	$effect(() => {
		(async () => {
			const [sRes, tRes, uRes, serRes] = await Promise.all([
				api.get<SpaceOption[]>('/spaces?page_size=20&sort=name'),
				api.get<TagOption[]>('/tags?page_size=20&sort=name'),
				api.get<UserOption[]>('/users?page_size=20'),
				api.get<BlogSeries[]>('/series?page_size=20&sort=title')
			]);
			if (sRes.data) spaces = sRes.data;
			if (tRes.data) tags = tRes.data;
			if (uRes.data) users = uRes.data;
			if (serRes.data) series = serRes.data;
		})();
	});

	function uniqueBy<T, K>(list: T[], getKey: (x: T) => K): T[] {
		const seen = new Set<K>();
		return list.filter((x) => {
			const key = getKey(x);
			if (seen.has(key)) return false;
			seen.add(key);
			return true;
		});
	}

	function toTagItems(list: TagOption[]): AutocompleteItem[] {
		return list.map((t) => ({ id: t.slug, label: t.name, sublabel: `#${t.slug}` }));
	}
	function toSpaceItems(list: SpaceOption[]): AutocompleteItem[] {
		return list.map((s) => ({ id: s.id, label: s.name }));
	}
	function toUserItems(list: UserOption[]): AutocompleteItem[] {
		return list.map((u) => ({
			id: u.id,
			label: u.display_name || u.username,
			...(u.username ? { sublabel: `@${u.username}` } : {})
		}));
	}
	function toSeriesItems(list: BlogSeries[]): AutocompleteItem[] {
		return list.map((s) => ({ id: s.id, label: s.title, sublabel: s.slug }));
	}

	const tagFetcher = async (q: string) => {
		const res = await api.get<TagOption[]>(`/tags?q=${encodeURIComponent(q)}&page_size=20&sort=name`);
		const data = res.data ?? [];
		tags = uniqueBy([...tags, ...data], (t) => t.slug);
		return toTagItems(data);
	};
	const spaceFetcher = async (q: string) => {
		const res = await api.get<SpaceOption[]>(`/spaces?q=${encodeURIComponent(q)}&page_size=20&sort=name`);
		const data = res.data ?? [];
		spaces = uniqueBy([...spaces, ...data], (s) => s.id);
		return toSpaceItems(data);
	};
	const authorFetcher = async (q: string) => {
		const res = await api.get<UserOption[]>(`/users?q=${encodeURIComponent(q)}&page_size=20`);
		const data = res.data ?? [];
		users = uniqueBy([...users, ...data], (u) => u.id);
		return toUserItems(data);
	};
	const seriesFetcher = async (q: string) => {
		const res = await api.get<BlogSeries[]>(`/series?q=${encodeURIComponent(q)}&page_size=20&sort=title`);
		const data = res.data ?? [];
		series = uniqueBy([...series, ...data], (s) => s.id);
		return toSeriesItems(data);
	};

	// Accumulated items for offset-based "load more" pagination (same pattern
	// as /stories and /guides). pagination.total is authoritative when present.
	const computeHasMore = (count: number, total: number | undefined): boolean =>
		total !== undefined ? count < total : count >= data.pageSize;

	let items = $state<ContentArticle[]>(untrack(() => data.items));
	let seriesItems = $state<BlogSeries[]>(untrack(() => data.series));
	let loadingMore = $state(false);
	let hasMoreItems = $state(untrack(() => computeHasMore(data.items.length, data.meta?.total ?? undefined)));
	let hasMoreSeries = $state(untrack(() => computeHasMore(data.series.length, data.meta?.total ?? undefined)));

	// Reset accumulators when navigation re-runs load (tab/filter changes).
	$effect(() => {
		items = data.items;
		seriesItems = data.series;
		hasMoreItems = computeHasMore(data.items.length, data.meta?.total ?? undefined);
		hasMoreSeries = computeHasMore(data.series.length, data.meta?.total ?? undefined);
	});

	interface ListEnvelope<T> {
		data?: T;
		envelope?: { pagination?: { total?: number } };
	}

	async function loadMore() {
		if (loadingMore || !hasMoreItems) return;
		loadingMore = true;
		const params = new URLSearchParams();
		params.set('page_size', String(data.pageSize));
		params.set('page_offset', String(items.length));
		params.set('sort', data.sort);
		let path: string;
		if (data.tab === 'featured') {
			path = `/blog/featured?${params.toString()}`;
		} else {
			if (data.tag) params.set('tag', data.tag);
			if (data.spaceId) params.set('space_id', data.spaceId);
			if (data.authorId) params.set('author_id', data.authorId);
			if (data.seriesId) params.set('series_id', data.seriesId);
			path = `/blog?${params.toString()}`;
		}
		const res = (await api.getEnvelope(path)) as ListEnvelope<ContentArticle[]>;
		loadingMore = false;
		if (res.data) {
			items = [...items, ...res.data];
			const total = res.envelope?.pagination?.total;
			hasMoreItems = computeHasMore(items.length, total ?? data.meta?.total ?? undefined);
		}
	}

	async function loadMoreSeries() {
		if (loadingMore || !hasMoreSeries) return;
		loadingMore = true;
		const params = new URLSearchParams();
		if (data.q) params.set('q', data.q);
		params.set('content_type', 'blog_post');
		params.set('page_size', String(data.pageSize));
		params.set('page_offset', String(seriesItems.length));
		const res = (await api.getEnvelope(`/series?${params.toString()}`)) as ListEnvelope<BlogSeries[]>;
		loadingMore = false;
		if (res.data) {
			seriesItems = [...seriesItems, ...res.data];
			const total = res.envelope?.pagination?.total;
			hasMoreSeries = computeHasMore(seriesItems.length, total ?? data.meta?.total ?? undefined);
		}
	}

	function toFeedItem(post: (typeof data.items)[number]): FeedItem {
		return {
			id: post.id,
			title: post.title,
			slug: post.slug,
			content_type: 'blog_post',
			author_id: post.author_id ?? '',
			author_name: post.author_name,
			author_username: post.author_username,
			author_avatar_url: post.author_avatar_url,
			author_verified: post.author_verified,
			author_verification_type: post.author_verification_type,
			space_id: post.space_id,
			space_name: post.space_name,
			space_slug: post.space_slug,
			excerpt: post.excerpt,
			created_at: post.created_at,
			published_at: post.published_at,
			view_count: post.view_count,
			comment_count: post.comment_count,
			reading_time_minutes: post.read_time_minutes,
			cover_image_url: post.featured_image_url,
			reaction_count: post.reaction_count,
			bookmark_count: post.bookmark_count,
			vote_score: post.reaction_count ?? post.share_count ?? 0,
			tags: post.tags
		};
	}

	const feedItems = $derived(items.map(toFeedItem));

	// Labels for the currently selected filters, looked up from the suggestion
	// lists (which are back-filled by the live search fetchers) or the feed.
	const tagSelectedLabel = $derived(
		tags.find((t) => t.slug === filterTag)?.name ?? (filterTag ? `#${filterTag}` : '')
	);
	const spaceSelectedLabel = $derived(
		spaces.find((s) => s.id === filterSpaceId)?.name ??
			feedItems.find((i) => i.space_id === filterSpaceId)?.space_name ??
			''
	);
	const authorSelectedLabel = $derived(
		users.find((u) => u.id === filterAuthorId)?.display_name ??
			users.find((u) => u.id === filterAuthorId)?.username ??
			feedItems.find((i) => i.author_id === filterAuthorId)?.author_name ??
			''
	);
	const seriesSelectedLabel = $derived(
		series.find((s) => s.id === filterSeriesId)?.title ?? ''
	);

	const tabs = $derived<UrlTab[]>([
		{ value: 'latest', label: t('blog.tab_latest', 'Latest') },
		{ value: 'top', label: t('blog.tab_top', 'Top') },
		{ value: 'featured', label: t('blog.tab_featured', 'Featured') },
		{ value: 'series', label: t('blog.tab_series', 'Series') }
	]);

	const title = $derived(t('blog.list_title', 'Blog — {site}'));
	const description = $derived(
		t('blog.list_description', 'Stories, guides, and insights from the diaspora community.')
	);

	const activeFilters = $derived(
		[filterTag, filterSpaceId, filterAuthorId, filterSeriesId].some((v) => v !== '')
	);

	function switchTab(tab: string) {
		// Filters only apply to the main blog list; clear them for
		// featured and series to avoid misleading URLs.
		if (tab === 'latest' || tab === 'top') {
			goto(buildUrl({ tab }));
		} else {
			filterTag = '';
			filterSpaceId = '';
			filterAuthorId = '';
			filterSeriesId = '';
			goto(buildUrl({ tab, tag: '', space_id: '', author_id: '', series_id: '' }));
		}
	}

	function buildUrl(next: Partial<{ tab: string; page: number; tag: string; space_id: string; author_id: string; series_id: string }>): string {
		const params = new URLSearchParams(page.url.search);
		if (next.tab != null) params.set('tab', next.tab);
		if (next.page != null) {
			if (next.page <= 1) params.delete('page');
			else params.set('page', String(next.page));
		} else {
			params.delete('page');
		}
		if (next.tag != null) {
			if (next.tag === '') params.delete('tag');
			else params.set('tag', next.tag);
		}
		if (next.space_id != null) {
			if (next.space_id === '') params.delete('space_id');
			else params.set('space_id', next.space_id);
		}
		if (next.author_id != null) {
			if (next.author_id === '') params.delete('author_id');
			else params.set('author_id', next.author_id);
		}
		if (next.series_id != null) {
			if (next.series_id === '') params.delete('series_id');
			else params.set('series_id', next.series_id);
		}
		return `?${params.toString()}`;
	}

	function applyFilters() {
		goto(buildUrl({ tag: filterTag, space_id: filterSpaceId, author_id: filterAuthorId, series_id: filterSeriesId }));
	}

	function clearFilters() {
		filterTag = '';
		filterSpaceId = '';
		filterAuthorId = '';
		filterSeriesId = '';
		goto(buildUrl({ tag: '', space_id: '', author_id: '', series_id: '' }));
	}

	const seoOgImage = $derived(
		ogCardUrl(page.url.origin, 'blog')
	);
</script>

<svelte:head>
	<title>{title}</title>
	<meta name="description" content={description} />
	<meta property="og:title" content={title} />
	<meta property="og:description" content={description} />
	<meta property="og:type" content="website" />
	<link rel="canonical" href={`${siteOrigin}${page.url.pathname}`} />
	<meta property="og:url" content={`${siteOrigin}${page.url.pathname}`} />
	<meta property="og:image" content={seoOgImage} />
	<meta name="twitter:card" content="summary_large_image" />
	<meta name="twitter:title" content={title} />
	<meta name="twitter:description" content={description} />
	<meta name="twitter:image" content={seoOgImage} />
</svelte:head>

<div class="mx-auto w-full max-w-full" style="--page-gutter: max(1rem, calc((100% - 48rem)/2))">
	<h1 class="sr-only">{t('blog.heading', 'Blog')}</h1>
	<ListPageBar>
		<UrlTabs
			{tabs}
			value={data.tab}
			onValueChange={(v) => switchTab(v)}
			class="!border-b-0 !bg-transparent"
		/>
		{#snippet actions()}
			{#if data.tab === 'latest' || data.tab === 'top'}
				<button
					type="button"
					onclick={() => (filtersModalOpen = true)}
					class="inline-flex shrink-0 items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				>
					{t('common.filters', 'Filters')}
					{#if activeFilters}
						<span class="ms-0.5 h-2 w-2 rounded-full bg-[var(--color-primary)]" aria-hidden="true"></span>
					{/if}
					<Filter size={16} />
				</button>
			{/if}
		{/snippet}
	</ListPageBar>

	{#if data.tab === 'latest' || data.tab === 'top'}
		<Modal bind:open={filtersModalOpen} title={t('common.filters', 'Filters')} icon={Filter} size="lg">
			{#snippet children()}
				<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
					<Autocomplete
						id="blog-filter-tag"
						placeholder={t('blog.filter.tag_placeholder', 'All tags')}
						ariaLabel={t('blog.filter.tag', 'Tag')}
						emptyMessage={t('blog.filter.no_tags', 'No tags found')}
						fetcher={tagFetcher}
						initialFetcher={async () => toTagItems(tags)}
						selectedId={filterTag || null}
						selectedLabel={tagSelectedLabel}
						onSelect={(item) => { filterTag = item.id; applyFilters(); }}
						onClear={() => { filterTag = ''; applyFilters(); }}
					/>
					<Autocomplete
						id="blog-filter-space"
						placeholder={t('blog.filter.space_placeholder', 'All spaces')}
						ariaLabel={t('blog.filter.space', 'Space')}
						emptyMessage={t('blog.filter.no_spaces', 'No spaces found')}
						fetcher={spaceFetcher}
						initialFetcher={async () => toSpaceItems(spaces)}
						selectedId={filterSpaceId || null}
						selectedLabel={spaceSelectedLabel}
						onSelect={(item) => { filterSpaceId = item.id; applyFilters(); }}
						onClear={() => { filterSpaceId = ''; applyFilters(); }}
					/>
					<Autocomplete
						id="blog-filter-author"
						placeholder={t('blog.filter.author_placeholder', 'All authors')}
						ariaLabel={t('blog.filter.author', 'Author')}
						emptyMessage={t('blog.filter.no_authors', 'No authors found')}
						fetcher={authorFetcher}
						initialFetcher={async () => toUserItems(users)}
						selectedId={filterAuthorId || null}
						selectedLabel={authorSelectedLabel}
						onSelect={(item) => { filterAuthorId = item.id; applyFilters(); }}
						onClear={() => { filterAuthorId = ''; applyFilters(); }}
					/>
					<Autocomplete
						id="blog-filter-series"
						placeholder={t('blog.filter.series_placeholder', 'All series')}
						ariaLabel={t('blog.filter.series', 'Series')}
						emptyMessage={t('blog.filter.no_series', 'No series found')}
						fetcher={seriesFetcher}
						initialFetcher={async () => toSeriesItems(series)}
						selectedId={filterSeriesId || null}
						selectedLabel={seriesSelectedLabel}
						onSelect={(item) => { filterSeriesId = item.id; applyFilters(); }}
						onClear={() => { filterSeriesId = ''; applyFilters(); }}
					/>
				</div>
				{#if activeFilters}
					<button
						type="button"
						onclick={clearFilters}
						class="mt-3 text-xs text-[var(--color-muted)] underline hover:text-[var(--color-text)]"
					>
						{t('common.clear_filters', 'Clear filters')}
					</button>
				{/if}
			{/snippet}
		</Modal>
	{/if}

	<div class="mx-auto w-full max-w-3xl p-4">
		{#if data.tab === 'series'}
			{#if data.loadError}
				<p class="py-12 text-center text-[var(--color-text-subtle)]">{t('blog.load_error', 'Failed to load posts. Please try again later.')}</p>
			{:else if data.series.length === 0}
				<EmptyState icon={BookOpen} title={t('blog_series.empty', 'No series yet')} />
			{:else}
				<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
					{#each seriesItems as series (series.id)}
						<a
							href="/series/{series.slug}"
							class="group flex flex-col rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:bg-[var(--color-surface-subtle)]"
						>
							<div class="flex items-start gap-3">
								{#if series.cover_image_url}
									<img
										src={remoteImageUrl(series.cover_image_url)}
										alt=""
										class="h-10 w-10 shrink-0 rounded-[var(--radius)] object-cover"
									/>
								{:else}
									<span
										class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-[var(--color-primary-text)]"
									>
										<BookOpen size={20} />
									</span>
								{/if}
								<div class="min-w-0 flex-1">
									<h2 class="truncate text-sm font-medium text-[var(--color-text)] group-hover:text-[var(--color-primary-text)]">
										{series.title}
									</h2>
									{#if series.status}
										<span class="mt-0.5 inline-block text-xs capitalize text-[var(--color-muted)]">
											{series.status}
										</span>
									{/if}
								</div>
							</div>
							{#if series.description}
								<p class="mt-3 line-clamp-2 flex-1 text-sm text-[var(--color-text-subtle)]">
									{series.description}
								</p>
							{/if}
							<div class="mt-3 flex items-center justify-end text-xs text-[var(--color-text-subtle)]">
								<span class="flex items-center gap-1 group-hover:text-[var(--color-primary-text)]">
									{t('blog_series.view', 'View series')} <ArrowRight class="rtl:-scale-x-100" size={14} />
								</span>
							</div>
						</a>
					{/each}
				</div>

				{#if hasMoreSeries}
					<div class="mt-4 flex items-center justify-center">
						<button
							type="button"
							onclick={loadMoreSeries}
							disabled={loadingMore}
							class="inline-flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-50"
						>
							{#if loadingMore}
								<Loader2 size={16} class="animate-spin" />
								{t('common.loading', 'Loading…')}
							{:else}
								{t('blog.load_more', 'Load more')}
							{/if}
						</button>
					</div>
				{/if}
			{/if}
		{:else}
			{#if data.loadError}
				<p class="py-12 text-center text-[var(--color-text-subtle)]">{t('blog.load_error', 'Failed to load posts. Please try again later.')}</p>
			{:else if data.items.length === 0}
				<p class="py-12 text-center text-[var(--color-text-subtle)]">{t('blog.empty', 'No posts yet. Check back soon.')}</p>
			{:else}
				<div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
					{#each feedItems as item (item.id)}
						<ContentGridCard {item} />
					{/each}
				</div>

				{#if data.meta?.total != null && data.meta.total > 0}
					<p class="mt-6 text-center text-xs text-[var(--color-muted)]">
						{t('common.showing', 'Showing {start}-{end} of {total}')
							.replace('{start}', '1')
							.replace('{end}', String(Math.min(items.length, data.meta.total)))
							.replace('{total}', String(data.meta.total))}
					</p>
				{/if}
				{#if hasMoreItems}
					<div class="mt-2 flex items-center justify-center">
						<button
							type="button"
							onclick={loadMore}
							disabled={loadingMore}
							class="inline-flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-50"
						>
							{#if loadingMore}
								<Loader2 size={16} class="animate-spin" />
								{t('common.loading', 'Loading…')}
							{:else}
								{t('blog.load_more', 'Load more')}
							{/if}
						</button>
					</div>
				{/if}
			{/if}
		{/if}
	</div>
</div>

