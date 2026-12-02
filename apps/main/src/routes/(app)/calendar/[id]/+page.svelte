<script lang="ts">
	// Ref: japaconnect-engineering/sections/86-community-calendar.md
	import { t, i18n } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { api } from '#lib/api/client.js';
	import {
		ArrowLeft,
		CalendarDays,
		Repeat,
		ExternalLink,
		Bookmark,
		BookmarkCheck,
		AlertTriangle,
		BadgeCheck,
		Loader2,
		MapPin,
		Pencil
	} from 'lucide-svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import { calendarCategoryLabel } from '#lib/enumOptions.js';
	import type { CalendarEntry, CalendarCategory } from '#lib/types/index.js';
	import type { PageData } from './$types';
	import { safeJsonLdScript } from '#lib/utils/safeHtml.js';

	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	let { data }: { data: PageData } = $props();

	const entry = $derived(data.entry);
	const authed = $derived(data.authed);

	const title = $derived(
		entry ? `${entry.title} — ${t('calendar.heading', 'Community Calendar')}` : t('calendar.heading', 'Community Calendar')
	);
	const description = $derived(entry?.description ?? entry?.title ?? '');
	// Section 26 — self-referencing canonical on the clean ID URL (never
	// the query-string form) so filtered/paginated hits consolidate.
	const canonical = $derived(`${siteOrigin}/calendar/${entry?.id ?? ''}`);

	const categories: { value: string; label: string }[] = $derived(data.categories ?? []);

	function categoryLabel(cat: CalendarCategory): string {
		return categories.find((c) => c.value === cat)?.label ?? calendarCategoryLabel(t, cat);
	}

	const statusLabels = $derived<Record<string, string>>({
		pending: t('calendar.status_pending', 'Pending'),
		published: t('calendar.status_published', 'Published'),
		unverified: t('calendar.status_unverified', 'Unverified'),
		archived: t('calendar.status_archived', 'Archived')
	});

	function statusColor(status: string): string {
		if (status === 'published') return 'bg-[var(--color-success)]/10 text-[var(--color-success)]';
		if (status === 'unverified') return 'bg-amber-500/10 text-amber-600';
		if (status === 'archived') return 'bg-[var(--color-surface-subtle)] text-[var(--color-text-subtle)]';
		return 'bg-amber-500/10 text-amber-600';
	}

	function fmtDate(iso: string, tz?: string): string {
		try {
			// §86/ADR-094 destination-tz modeling: render in the entry's zone.
			return new Date(iso).toLocaleString(i18n.locale, {
				year: 'numeric',
				month: 'short',
				day: 'numeric',
				hour: '2-digit',
				minute: '2-digit',
				timeZone: tz || 'UTC'
			});
		} catch {
			return iso;
		}
	}

	// BUG-007: check staleness via status === 'unverified' (§86).
	function isStale(e: CalendarEntry): boolean {
		return e.status === 'unverified';
	}

	const baseSaved = $derived(!!entry?.is_saved);
	let savedOverride = $state<boolean | null>(null);
	const saved = $derived(savedOverride ?? baseSaved);
	let saving = $state(false);

	$effect(() => {
		entry?.id;
		savedOverride = null;
	});

	async function toggleSave() {
		if (!authed || !entry) return;
		saving = true;
		try {
			// The api client never throws — res.error must be checked before
			// applying the optimistic state, or a failed save renders as saved
			// (Rule 16/§27: no local-only state mutation for server data).
			const res = saved
				? await api.delete(`/calendar/${entry.id}/save`)
				: await api.post(`/calendar/${entry.id}/save`);
			if (!res.error) {
				savedOverride = !saved;
			}
		} finally {
			saving = false;
		}
	}

	const jsonLd = $derived(
		entry
			? JSON.stringify({
					'@context': 'https://schema.org',
					'@type': 'Event',
					name: entry.title,
					description: entry.description ?? undefined,
					startDate: entry.occurs_at,
					...(entry.ends_at ? { endDate: entry.ends_at } : {}),
					url: canonical
				})
			: ''
	);

	const seoOgImage = $derived(
		ogCardUrl(page.url.origin, `event:${page.params.id}`)
	);
</script>

<svelte:head>
	<title>{title}</title>
	<meta name="description" content={description} />
	<meta property="og:title" content={entry?.title ?? title} />
	<meta property="og:description" content={description} />
	<meta property="og:type" content="article" />
	<link rel="canonical" href={canonical} />
	<meta property="og:url" content={canonical} />
	<meta property="og:image" content={seoOgImage} />
	<meta name="twitter:card" content="summary_large_image" />
	<meta name="twitter:title" content={entry?.title ?? title} />
	<meta name="twitter:description" content={description} />
	<meta name="twitter:image" content={seoOgImage} />
	{#if jsonLd}
		{@html safeJsonLdScript(jsonLd)}
	{/if}
	{#if entry && entry.status !== 'published'}
		<meta name="robots" content="noindex,nofollow" />
	{/if}
</svelte:head>

<div class="mx-auto w-full max-w-3xl">
	{#if data.loadError || !entry}
		<div class="p-4">
			<EmptyState
				icon={CalendarDays}
				title={t('calendar.load_error', 'Could not load calendar entry')}
				body={t('calendar.load_error_body', 'Please try again later.')}
				action={{ label: t('calendar.back', 'Back to calendar'), href: '/calendar' }}
			/>
		</div>
	{:else}
		<div class="p-4">
			<a
				href="/calendar"
				class="inline-flex items-center gap-1 text-sm text-[var(--color-muted)] transition-colors hover:text-[var(--color-text)]"
			>
				<ArrowLeft class="rtl:-scale-x-100" size={16} /> {t('calendar.back', 'Back to calendar')}
			</a>
		</div>

		<article class="px-4 pb-8">
			<!-- Title + badges -->
			<div class="flex items-start gap-2">
				<h1 class="text-2xl font-bold text-[var(--color-text)]">{entry.title}</h1>
				{#if entry.status === 'published'}
					<BadgeCheck size={22} class="mt-1 shrink-0 text-[var(--color-primary-text)]" />
				{/if}
			</div>

			<div class="mt-3 flex flex-wrap items-center gap-2">
				<span class="rounded-full bg-[var(--color-surface-subtle)] px-2 py-0.5 text-xs font-medium text-[var(--color-text-subtle)]">
					{categoryLabel(entry.category as CalendarCategory)}
				</span>
				<span class="rounded-full px-2 py-0.5 text-xs font-medium {statusColor(entry.status ?? 'pending')}">
					{statusLabels[entry.status ?? 'pending'] ?? entry.status}
				</span>
				{#if entry.is_recurring}
					<span class="inline-flex items-center gap-1 rounded-full bg-[var(--color-primary)]/10 px-2 py-0.5 text-xs font-medium text-[var(--color-primary-text)]">
						<Repeat size={12} />
						{entry.recurrence_pattern ?? t('calendar.recurring', 'Recurring')}
					</span>
				{/if}
			</div>

			{#if isStale(entry) || entry.status === 'pending'}
				<p class="mt-3 inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-sm text-amber-600">
					<AlertTriangle size={14} />
					{isStale(entry)
						? t('calendar.stale_warning', 'Entry may be stale — verify with the official source.')
						: t('calendar.unverified_warning', 'Unverified — confirm with the official source.')}
				</p>
			{/if}

			<!-- Meta grid -->
			<dl class="mt-6 grid grid-cols-1 gap-3 sm:grid-cols-2">
				<div class="flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2">
					<CalendarDays size={16} class="shrink-0 text-[var(--color-muted)]" />
					<div class="min-w-0">
						<dt class="text-xs text-[var(--color-muted)]">{t('calendar.occurs_at', 'Starts')}</dt>
						<dd class="truncate text-sm font-medium text-[var(--color-text)]">{fmtDate(entry.occurs_at, entry.timezone)}</dd>
					</div>
				</div>
				{#if entry.destination_space_name}
					<div class="flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2">
						<MapPin size={16} class="shrink-0 text-[var(--color-muted)]" />
						<div class="min-w-0">
							<dt class="text-xs text-[var(--color-muted)]">{t('calendar.destination', 'Destination')}</dt>
							<dd class="truncate text-sm font-medium text-[var(--color-text)]">
								{entry.destination_space_name}{#if entry.origin_space_name} · {t('calendar.origin', 'Origin')}: {entry.origin_space_name}{/if}
							</dd>
						</div>
					</div>
				{/if}
				{#if entry.ends_at}
					<div class="flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2">
						<CalendarDays size={16} class="shrink-0 text-[var(--color-muted)]" />
						<div class="min-w-0">
							<dt class="text-xs text-[var(--color-muted)]">{t('calendar.ends_at', 'Ends')}</dt>
							<dd class="truncate text-sm font-medium text-[var(--color-text)]">{fmtDate(entry.ends_at, entry.timezone)}</dd>
						</div>
					</div>
				{/if}

			</dl>

			<!-- Description -->
			{#if entry.description}
				<div class="mt-6 whitespace-pre-wrap text-sm leading-relaxed text-[var(--color-text)]">
					{entry.description}
				</div>
			{/if}

			<!-- Actions -->
			<div class="mt-6 flex flex-wrap items-center gap-3 border-t border-[var(--color-border)] pt-4">
				<a
					href={entry.source_url}
					target="_blank"
					rel="noopener noreferrer nofollow"
					class="inline-flex items-center gap-2 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-[var(--color-primary-contrast)] transition-colors hover:bg-[var(--color-primary-hover)]"
				>
					<ExternalLink class="rtl:-scale-x-100" size={16} />
					{t('calendar.view_source', 'View official source')}
				</a>
				{#if authed}
					<button
						type="button"
						onclick={toggleSave}
						disabled={saving}
						class="inline-flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-50"
					>
						{#if saving}
							<Loader2 size={16} class="animate-spin" />
						{:else if saved}
							<BookmarkCheck size={16} class="text-[var(--color-primary-text)]" />
						{:else}
							<Bookmark size={16} />
						{/if}
						{saved ? t('common.saved', 'Saved') : t('common.save', 'Save')}
					</button>
				{/if}
				{#if data.canEdit}
					<a
						href="/calendar/{entry.id}/edit"
						class="inline-flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
					>
						<Pencil size={16} />
						{t('calendar.edit', 'Edit')}
					</a>
				{/if}
			</div>
		</article>
	{/if}
</div>
