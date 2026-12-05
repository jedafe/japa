<script lang="ts">
	/**
	 * WikiPopularGuides — the hub's popular-guides list (§80 Hub UX): rows
	 * with a 56px thumb (or category-tinted icon chip when no image), title,
	 * and the formatGuideMeta line. Whole row is an anchor.
	 */
	import { BookOpen, Bookmark, ChevronRight } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { browser } from '$app/env';
	import { isAuthed, requireAuthOrRedirect } from '#lib/auth/guest.js';
	import type { Bookmark as BookmarkRow } from '#lib/types/index.js';
	import type { GuideListItem } from '#lib/types/content.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { formatGuideMeta } from './wikiHub.js';

	let {
		guides,
		viewAllHref = '/guides'
	}: {
		guides: GuideListItem[];
		viewAllHref?: string;
	} = $props();

	// Broken/expired media degrades to the category-tinted icon chip rather
	// than the browser's broken-image glyph.
	let failedThumbs = $state(new Set<string>());

	// Guide saves (the mock's trailing bookmark affordance) — real /me/bookmarks
	// rows keyed content id → bookmark row id (the delete path needs the row
	// id). Hydrated once on mount for authed viewers; guests hit the login
	// redirect guard on click. Toggles are optimistic with rollback on error.
	let savedMap = $state<Record<string, string>>({});
	let busyIds = $state(new Set<string>());

	$effect(() => {
		if (!browser || !isAuthed() || guides.length === 0) return;
		const ids = new Set(guides.map((g) => g.id));
		api
			.get<{ data?: BookmarkRow[] } | BookmarkRow[]>('/me/bookmarks?entity_types=content&limit=200')
			.then((res) => {
				const rows = Array.isArray(res.data) ? res.data : (res.data as { data?: BookmarkRow[] })?.data ?? [];
				const next: Record<string, string> = {};
				for (const row of rows ?? []) {
					if (ids.has(row.entity_id)) next[row.entity_id] = row.id;
				}
				savedMap = next;
			})
			.catch(() => undefined);
	});

	async function toggleSave(guide: GuideListItem) {
		if (!(await requireAuthOrRedirect())) return;
		if (busyIds.has(guide.id)) return;
		busyIds = new Set(busyIds).add(guide.id);
		const existing = savedMap[guide.id];
		const next = { ...savedMap };
		try {
			if (existing) {
				delete next[guide.id];
				savedMap = next;
				await api.delete(`/me/bookmarks/${existing}`);
			} else {
				next[guide.id] = 'pending';
				savedMap = next;
				const res = await api.post<{ data?: BookmarkRow }>('/me/bookmarks', {
					entity_type: 'content',
					entity_id: guide.id
				});
				const row = res.data?.data ?? (res.data as unknown as BookmarkRow);
				if (row?.id) savedMap = { ...savedMap, [guide.id]: row.id };
			}
		} catch {
			// Roll back the optimistic flip — the truth is whatever the server holds.
			const rollback = { ...savedMap };
			if (existing) rollback[guide.id] = existing;
			else delete rollback[guide.id];
			savedMap = rollback;
		} finally {
			const b = new Set(busyIds);
			b.delete(guide.id);
			busyIds = b;
		}
	}
</script>

<section class="space-y-3">
	<div class="flex items-center justify-between gap-3">
		<h2 class="text-sm font-semibold text-[var(--color-text)]">
			{t('wiki.popular_guides', 'Popular guides')}
		</h2>
		<a
			href={viewAllHref}
			class="inline-flex items-center gap-0.5 text-xs font-medium text-[var(--color-primary-text)] hover:underline"
		>
			{t('wiki.view_all_guides', 'View all guides')}
			<ChevronRight size={13} class="rtl:-scale-x-100" />
		</a>
	</div>
	<ul class="divide-y divide-[var(--color-border)] overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
		{#each guides as guide (guide.id)}
			{@const rawThumb = remoteImageUrl(guide.featured_image_url ?? guide.header_image_url ?? '')}
			{@const thumb = rawThumb !== '' && !failedThumbs.has(rawThumb) ? rawThumb : ''}
			{@const meta = formatGuideMeta(guide)}
			{@const saved = Boolean(savedMap[guide.id])}
			<li class="flex items-center transition-colors hover:bg-[var(--color-surface-subtle)]">
				<a
					href="/guide/{guide.slug}"
					class="flex min-w-0 flex-1 items-center gap-3 p-3"
				>
					{#if thumb}
						<img
							src={thumb}
							alt=""
							width="56"
							height="56"
							loading="lazy"
							decoding="async"
							onerror={() => {
								failedThumbs = new Set(failedThumbs).add(thumb);
							}}
							class="h-14 w-14 shrink-0 rounded-[var(--radius)] object-cover"
						/>
					{:else}
						<span
							class="grid h-14 w-14 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]"
						>
							<BookOpen size={22} />
						</span>
					{/if}
					<span class="min-w-0 flex-1">
						<span class="block truncate text-sm font-medium text-[var(--color-text)]">{guide.title}</span>
						{#if meta}
							<span class="mt-0.5 block truncate text-xs text-[var(--color-muted)]">{meta}</span>
						{/if}
					</span>
				</a>
				<button
					type="button"
					aria-label={saved
						? t('wiki.unsave_guide', 'Remove from saved guides')
						: t('wiki.save_guide', 'Save guide')}
					aria-pressed={saved}
					disabled={busyIds.has(guide.id)}
					onclick={() => toggleSave(guide)}
					class="me-2 grid h-9 w-9 shrink-0 place-items-center rounded-full text-[var(--color-muted)] transition-colors hover:bg-[var(--color-surface)] hover:text-[var(--color-primary-text)] disabled:opacity-50"
				>
					<Bookmark size={17} class={saved ? 'fill-[var(--color-primary)] text-[var(--color-primary)]' : ''} />
				</button>
			</li>
		{/each}
	</ul>
</section>
