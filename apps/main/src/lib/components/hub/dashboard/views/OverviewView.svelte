<script lang="ts">
	import { t } from '#lib/i18n/index.js';
	import { i18n } from '#lib/i18n/index.js';
	import DashboardPanel from '#lib/components/hub/DashboardPanel.svelte';
	import MetricCard from '#lib/components/hub/MetricCard.svelte';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import { FileText, Wallet, Bell, Users } from 'lucide-svelte';
	import ReferralWidget from '#lib/components/referral/ReferralWidget.svelte';
	import RadarCard from '#lib/components/RadarCard.svelte';
	import RecommendationsWidget from '#lib/components/hub/dashboard/RecommendationsWidget.svelte';
	import type { MeAnalytics, RecommendationsResponse, WalletSummary } from '#lib/types/index.js';

	interface RecentItem {
		id: string;
		title?: string;
		slug?: string;
		content_type?: string;
		status?: string;
		created_at?: string;
		updated_at?: string;
	}
	interface UnreadSummary {
		count?: number;
	}
	interface OverviewData {
		analytics: MeAnalytics | null;
		recent: RecentItem[];
		wallet: WalletSummary | null;
		unread: UnreadSummary | null;
		recommendations: RecommendationsResponse | null;
	}

	let { data }: { data: unknown } = $props();
	const overview = $derived(data as OverviewData | null);
	const analytics = $derived(overview?.analytics ?? null);
	const recent = $derived(overview?.recent ?? []);
	const wallet = $derived(overview?.wallet ?? null);
	const unread = $derived(overview?.unread ?? null);
	const recommendations = $derived(overview?.recommendations ?? null);

	// Build the canonical URL for a content item — blog posts use /blog/{slug},
	// forum threads use /thread/{slug}, and other content types use /content/{slug}.
	// Falls back to /content/{id}.
	// §50 2026-12-30 amendment — non-published rows (draft/scheduled) have no
	// public URL; they link to the composer restore path instead.
	function contentUrl(item: RecentItem): string {
		if (item.status && item.status !== 'published') {
			return `/studio/create?type=${item.content_type}&draft=${item.id}`;
		}
		const idOrSlug = item.slug ?? item.id;
		if (item.content_type === 'blog_post') return `/blog/${idOrSlug}`;
		if (item.content_type === 'forum_thread') return `/thread/${idOrSlug}`;
		return `/content/${idOrSlug}`;
	}

	function formatDate(iso: string | undefined): string {
		if (!iso) return '';
		const d = new Date(iso);
		return isNaN(d.getTime()) ? '' : d.toLocaleDateString(i18n.locale);
	}
</script>

<section class="space-y-6">
	<!-- Content metrics -->
	<div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
		<MetricCard labelKey="dashboard.overview.content_count" value={analytics?.total_content ?? 0} />
		<MetricCard labelKey="dashboard.overview.draft_count" value={analytics?.draft_content ?? 0} />
		<MetricCard labelKey="dashboard.overview.published_count" value={analytics?.published_content ?? 0} />
		<MetricCard labelKey="dashboard.overview.bookmark_count" value={analytics?.total_bookmarks ?? 0} />
	</div>

	<!-- Phase 18.01 — wallet / unread / follower / following summary cards -->
	<div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
		<a
			href="/settings/wallet"
			class="flex items-center gap-3 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:border-[var(--color-primary)]/40"
		>
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<Wallet size={18} />
			</span>
			<span class="min-w-0 flex-1">
				<span class="block text-xs text-[var(--color-muted)]">{t('dashboard.overview.wallet', 'Wallet')}</span>
				<span class="block text-sm font-medium text-[var(--color-text)]">
					{#if wallet}
						{wallet.credits_balance ?? 0} {t('dashboard.overview.credits', 'credits')}
					{:else}
						—
					{/if}
				</span>
				{#if wallet}
					<span class="block text-xs text-[var(--color-muted)]">
						{wallet.points_balance ?? 0} {t('dashboard.overview.points', 'points')} · {wallet.lifetime_points ?? 0} {t('dashboard.overview.lifetime_points', 'lifetime')}
					</span>
				{/if}
			</span>
		</a>

		<a
			href="/notifications"
			class="flex items-center gap-3 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:border-[var(--color-primary)]/40"
		>
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<Bell size={18} />
			</span>
			<span class="min-w-0 flex-1">
				<span class="block text-xs text-[var(--color-muted)]">{t('dashboard.overview.unread', 'Unread')}</span>
				<span class="block text-sm font-medium text-[var(--color-text)]">
					{unread?.count ?? 0}
				</span>
			</span>
		</a>

		<a
			href="/dashboard/relationships"
			class="flex items-center gap-3 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:border-[var(--color-primary)]/40"
		>
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<Users size={18} />
			</span>
			<span class="min-w-0 flex-1">
				<span class="block text-xs text-[var(--color-muted)]">{t('dashboard.overview.followers', 'Followers')}</span>
				<span class="block text-sm font-medium text-[var(--color-text)]">
					{analytics?.total_followers ?? 0}
				</span>
			</span>
		</a>

		<a
			href="/dashboard/relationships"
			class="flex items-center gap-3 rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:border-[var(--color-primary)]/40"
		>
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
				<Users size={18} />
			</span>
			<span class="min-w-0 flex-1">
				<span class="block text-xs text-[var(--color-muted)]">{t('dashboard.overview.following', 'Following')}</span>
				<span class="block text-sm font-medium text-[var(--color-text)]">
					{analytics?.total_following ?? 0}
				</span>
			</span>
		</a>
	</div>

	<!-- Engagement metrics from /me/analytics (period-scoped; default 30d) -->
	<DashboardPanel titleKey="dashboard.overview.engagement">
		{#snippet actions()}
			<span class="text-xs text-[var(--color-muted)]">{t('dashboard.analytics.last_30_days')}</span>
		{/snippet}
		<div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
			<MetricCard labelKey="dashboard.overview.views" value={analytics?.total_views ?? 0} />
			<MetricCard labelKey="dashboard.overview.reactions" value={analytics?.total_reactions ?? 0} />
			<MetricCard labelKey="dashboard.overview.comments" value={analytics?.total_comments ?? 0} />
			<MetricCard labelKey="dashboard.overview.points_earned" value={analytics?.total_points_earned ?? 0} />
		</div>
	</DashboardPanel>

	<!-- Japa Radar widget (Intelligence System §7) — followed-country opportunities -->
	<RadarCard />

	<!-- ADR-064a — geo-aware tool/feature/content/space recommendations -->
	<RecommendationsWidget data={recommendations} />

	<DashboardPanel titleKey="dashboard.overview.recent">
		{#if recent.length === 0}
			<EmptyState icon={FileText} title={t('dashboard.overview.recent_empty')} />
		{:else}
			<ul class="space-y-2">
				{#each recent as item (item.id)}
					<li class="flex items-center justify-between rounded-[var(--radius)] bg-[var(--color-surface-subtle)] px-3 py-2">
						<a href={contentUrl(item)} class="min-w-0 flex-1 truncate text-sm font-medium text-[var(--color-text)] hover:underline">
							{item.title ?? t('dashboard.overview.untitled')}
						</a>
						{#if item.status && item.status !== 'published'}
							<span class="ms-3 shrink-0 rounded-[var(--radius)] bg-[var(--color-surface)] px-2 py-0.5 text-xs text-[var(--color-muted)]">
								{t(`create.status.${item.status}`)}
							</span>
						{/if}
						<span class="ms-3 shrink-0 text-xs text-[var(--color-muted)]">{formatDate(item.updated_at ?? item.created_at)}</span>
					</li>
				{/each}
			</ul>
		{/if}
	</DashboardPanel>

	<!-- Phase 34.06 — Referral share widget (Section 60, ADR-078) -->
	<ReferralWidget />

	<div class="flex flex-wrap gap-3">
		<a href="/studio/contents" class="rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]">
			{t('dashboard.nav.content')}
		</a>
		<a href="/dashboard/relationships" class="rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]">
			{t('dashboard.nav.relationships')}
		</a>
		<a href="/dashboard/academy" class="rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]">
			{t('dashboard.nav.academy')}
		</a>
		<a href="/dashboard/knowledge-base" class="rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]">
			{t('dashboard.nav.knowledge_base')}
		</a>
	</div>
</section>
