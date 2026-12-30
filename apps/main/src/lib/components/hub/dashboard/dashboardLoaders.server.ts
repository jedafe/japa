import { apiGet, apiList, type ApiContext } from '#lib/server/api.js';
import type {
	MeAnalytics,
	FollowerGrowthItem,
	RecommendationsResponse,
	WalletSummary,
	AcademyEnrollment,
	Certificate,
	UserDashboard
} from '#lib/types/index.js';

/**
 * Server-only loader registry for the dashboard family. Mirrors the settings
 * two-registry split — server fetch code stays out of the browser bundle.
 *
 * Ref: japaconnect-engineering/sections/23-main-site-frontend.md (Dashboard hub)
 */
export type DashboardLoaderParams = Record<string, string | undefined>;

type AnalyticsPeriod = '7d' | '30d' | '90d' | 'custom';

const VALID_PERIODS: AnalyticsPeriod[] = ['7d', '30d', '90d', 'custom'];

function nowISO(): string {
	return new Date().toISOString();
}

function daysAgoISO(days: number): string {
	return new Date(Date.now() - days * 24 * 60 * 60 * 1000).toISOString();
}

export interface RecentMergeItem {
	updated_at?: string;
	created_at?: string;
}

/**
 * Pure recency merge — exported for tests. Sorts by `updated_at ?? created_at`
 * descending and caps at `cap`; missing/unparseable timestamps sort oldest.
 */
export function mergeRecentByRecency<T extends RecentMergeItem>(cap: number, ...lists: T[][]): T[] {
	const recency = (item: RecentMergeItem): number => {
		const iso = item.updated_at ?? item.created_at;
		const ts = iso ? Date.parse(iso) : 0;
		return Number.isNaN(ts) ? 0 : ts;
	};

	return lists
		.flat()
		.sort((a, b) => recency(b) - recency(a))
		.slice(0, cap);
}

/**
 * §50 2026-12-30 amendment — merge the three publication-state endpoints into
 * one recency-ordered list capped at 5. Each endpoint is independent-best-
 * effort: a failing one degrades to empty rather than sinking the panel.
 */
async function fetchRecentMerged(ctx: ApiContext): Promise<unknown[]> {
	const empty = { items: [] };
	const [published, drafts, scheduled] = await Promise.all([
		apiList<RecentMergeItem>(ctx, '/me/content?page_size=5').catch(() => empty),
		apiList<RecentMergeItem>(ctx, '/me/drafts?page_size=5').catch(() => empty),
		apiList<RecentMergeItem>(ctx, '/me/scheduled?page_size=5').catch(() => empty)
	]);

	return mergeRecentByRecency(5, published.items, drafts.items, scheduled.items);
}

function periodBounds(
	period: AnalyticsPeriod,
	start?: string,
	end?: string
): { from: string; to: string } {
	if (period === 'custom' && start && end) {
		return { from: start, to: end };
	}
	const days = period === '7d' ? 7 : period === '90d' ? 90 : 30;
	return { from: daysAgoISO(days), to: nowISO() };
}

function previousPeriodBounds(
	period: AnalyticsPeriod,
	start?: string,
	end?: string
): { from: string; to: string } {
	if (period === 'custom' && start && end) {
		const startMs = new Date(start).getTime();
		const endMs = new Date(end).getTime();
		const duration = endMs - startMs;
		const prevFrom = new Date(startMs - duration).toISOString();
		return { from: prevFrom, to: start };
	}
	const days = period === '7d' ? 7 : period === '90d' ? 90 : 30;
	const now = Date.now();
	return {
		from: new Date(now - days * 2 * 24 * 60 * 60 * 1000).toISOString(),
		to: new Date(now - days * 24 * 60 * 60 * 1000).toISOString()
	};
}

function periodDays(period: AnalyticsPeriod, start?: string, end?: string): number {
	if (period === 'custom' && start && end) {
		const days = Math.ceil(
			(new Date(end).getTime() - new Date(start).getTime()) / (24 * 60 * 60 * 1000)
		);
		return Math.max(1, Math.min(365, days));
	}
	return period === '7d' ? 7 : period === '90d' ? 90 : 30;
}

function analyticsQuery(period: AnalyticsPeriod, start?: string, end?: string): string {
	const { from, to } = periodBounds(period, start, end);
	if (period === 'custom') {
		return `/me/analytics?period=custom&start=${encodeURIComponent(from)}&end=${encodeURIComponent(to)}`;
	}
	return `/me/analytics?period=${period}`;
}

function previousAnalyticsQuery(period: AnalyticsPeriod, start?: string, end?: string): string {
	const { from, to } = previousPeriodBounds(period, start, end);
	return `/me/analytics?period=custom&start=${encodeURIComponent(from)}&end=${encodeURIComponent(to)}`;
}

function dashboardQuery(period: AnalyticsPeriod, start?: string, end?: string): string {
	// GET /analytics/dashboard supports the same period presets as /me/analytics
	// plus explicit from/to timestamps for custom ranges.
	if (period === 'custom' && start && end) {
		return `/analytics/dashboard?from=${encodeURIComponent(start)}&to=${encodeURIComponent(end)}`;
	}
	return `/analytics/dashboard?period=${period}`;
}

function computeDeltas(current: MeAnalytics | null, previous: MeAnalytics | null) {
	const c = current ?? ({} as Partial<MeAnalytics>);
	const p = previous ?? ({} as Partial<MeAnalytics>);
	const cCreated = c.content_created ?? { published_count: 0 };
	const pCreated = p.content_created ?? { published_count: 0 };
	return {
		impressions: (c.total_views ?? 0) - (p.total_views ?? 0),
		reactions: (c.total_reactions ?? 0) - (p.total_reactions ?? 0),
		comments: (c.total_comments ?? 0) - (p.total_comments ?? 0),
		followers_gained: (c.total_followers_gained ?? 0) - (p.total_followers_gained ?? 0),
		posts: (cCreated.published_count ?? 0) - (pCreated.published_count ?? 0),
		bookmarks: (c.total_bookmarks ?? 0) - (p.total_bookmarks ?? 0),
		points: (c.total_points_earned ?? 0) - (p.total_points_earned ?? 0)
	};
}

export const DASHBOARD_LOADERS: Record<string, (ctx: ApiContext, params?: DashboardLoaderParams) => Promise<unknown>> = {
	overview: async (ctx) => ({
		analytics: await apiGet<MeAnalytics>(ctx, '/me/analytics').catch(() => null),
		// §50 2026-12-30 amendment — the recent panel merges publication states
		// (published + drafts + scheduled) so work in progress is resumable
		// from the dashboard; a published-only panel renders empty for users
		// whose entire recent activity is uncompleted drafts.
		recent: await fetchRecentMerged(ctx),
		// Phase 18.01 — wallet + unread summary cards. Follower/following
		// counts come from /me/analytics (total_followers/total_following),
		// not a separate /me/followers/summary endpoint.
		wallet: await apiGet<WalletSummary>(ctx, '/me/wallet').catch(() => null),
		unread: await apiGet<unknown>(ctx, '/me/notifications/unread-count').catch(() => null),
		// ADR-064a — geo-aware tool/feature/content/space recommendations.
		// Best-effort: degrades to null when the endpoint is unavailable.
		recommendations: await apiGet<RecommendationsResponse>(ctx, '/recommendations?limit=6').catch(() => null)
	}),
	analytics: async (ctx, params) => {
		const rawPeriod = params?.period ?? '30d';
		const period = (VALID_PERIODS.includes(rawPeriod as AnalyticsPeriod)
			? rawPeriod
			: '30d') as AnalyticsPeriod;
		const start = params?.start;
		const end = params?.end;

		// Fetch current and previous period analytics, the Section 40 user
		// dashboard, and follower growth in parallel so the page is not blocked
		// on sequential API round trips. Missing previous data is treated as
		// zero, not a failure.
		const days = periodDays(period, start, end);
		const [analytics, previous, userDashboard, followerGrowth] = await Promise.all([
			apiGet<MeAnalytics>(ctx, analyticsQuery(period, start, end)).catch(() => null),
			apiGet<MeAnalytics>(ctx, previousAnalyticsQuery(period, start, end)).catch(() => null),
			apiGet<UserDashboard>(ctx, dashboardQuery(period, start, end)).catch(() => null),
			apiList<FollowerGrowthItem>(ctx, `/me/analytics/followers?days=${days}`).catch(
				() => ({ items: [] })
			)
		]);

		return {
			period,
			start,
			end,
			analytics,
			previous,
			deltas: computeDeltas(analytics, previous),
			followerGrowth: followerGrowth.items,
			userDashboard
		};
	},
	relationships: async (ctx, params = {}) => {
		const page = Math.max(1, parseInt(params.page ?? '1', 10) || 1);
		// ?page_size= is user-controllable via the view's page-size selector;
		// clamp to the backend's accepted range (MaxPageSize = 100).
		const pageSize = Math.min(100, Math.max(1, parseInt(params.page_size ?? '25', 10) || 25));
		// +1 lookahead drives hasMore without a meta total; capped at the
		// backend's MaxPageSize — at pageSize=100 a full page means "maybe more".
		const fetchSize = Math.min(100, pageSize + 1);
		const offset = (page - 1) * pageSize;
		const type = params.type ?? '';
		const q = (params.q ?? '').trim();
		const spaceType = params.space_type ?? '';
		const level = params.level ?? '';

		const listParams = new URLSearchParams();
		listParams.set('page_size', String(fetchSize));
		listParams.set('page_offset', String(offset));
		if (type) listParams.set('type', type);

		// Spaces and muted spaces support server-side search, space type and level filters.
		const spaceParams = new URLSearchParams();
		spaceParams.set('page_size', String(fetchSize));
		spaceParams.set('page_offset', String(offset));
		if (q) spaceParams.set('q', q);
		if (spaceType) spaceParams.set('space_type', spaceType);
		if (level) spaceParams.set('level', level);
		// member_only forces the membership listing even for super admins, whose
		// /me/spaces response otherwise returns every space on the platform.
		const memberSpaceParams = new URLSearchParams(spaceParams);
		memberSpaceParams.set('member_only', '1');

		const list = (path: string, search = listParams) =>
			apiList<unknown>(ctx, `${path}?${search.toString()}`).catch(() => ({ items: [] }));

		// Follows audit BUG-024: client-side search filters only apply to the
		// loaded page — matches on later pages are invisible. These five tabs
		// have no server-side ?q= support, so fetch every page (bounded) and
		// let the view search the complete set.
		const LIST_ALL_CAP = 500;
		const listAll = async (path: string) => {
			const items: unknown[] = [];
			for (let offset = 0; offset < LIST_ALL_CAP; offset += pageSize) {
				const p = new URLSearchParams(listParams);
				p.set('page_size', String(pageSize));
				p.set('page_offset', String(offset));
				const res = await apiList<unknown>(ctx, `${path}?${p.toString()}`).catch(() => ({ items: [] }));
				items.push(...(res.items ?? []));
				if ((res.items ?? []).length < pageSize) break;
			}
			return { items, capped: items.length >= LIST_ALL_CAP };
		};

		const analytics = await apiGet<MeAnalytics>(ctx, '/me/analytics').catch(() => null);

		const [
			followingRes,
			followersRes,
			spacesRes,
			tagsRes,
			blockedRes,
			mutedUsersRes,
			mutedSpacesRes
		] = await Promise.all([
			listAll('/me/following'),
			listAll('/me/followers'),
			list('/me/spaces', memberSpaceParams),
			listAll('/me/followed-tags'),
			listAll('/me/blocked-users'),
			listAll('/me/muted-users'),
			list('/me/muted-spaces', spaceParams)
		]);

		function paginated(items: unknown[]) {
			const hasMore = items.length >= fetchSize;
			return { items: items.slice(0, pageSize), hasMore };
		}

		// Full-set tabs return every fetched item (search is client-side);
		// hasMore only when the 500-item cap was hit.
		const following = { items: followingRes.items, hasMore: followingRes.capped };
		const followers = { items: followersRes.items, hasMore: followersRes.capped };
		const spaces = paginated(spacesRes.items);
		const tags = { items: tagsRes.items, hasMore: tagsRes.capped };
		const blocked = { items: blockedRes.items, hasMore: blockedRes.capped };
		const mutedUsers = { items: mutedUsersRes.items, hasMore: mutedUsersRes.capped };
		const mutedSpaces = paginated(mutedSpacesRes.items);

		return {
			following: following.items,
			followers: followers.items,
			spaces: spaces.items,
			tags: tags.items,
			blocked: blocked.items,
			mutedUsers: mutedUsers.items,
			mutedSpaces: mutedSpaces.items,
			counts: {
				following: analytics?.total_following,
				followers: analytics?.total_followers
			},
			hasMore: {
				following: following.hasMore,
				followers: followers.hasMore,
				spaces: spaces.hasMore,
				tags: tags.hasMore,
				blocked: blocked.hasMore,
				'muted-users': mutedUsers.hasMore,
				'muted-spaces': mutedSpaces.hasMore
			},
			page,
			pageSize,
			q,
			type,
			spaceType,
			level
		};
	},
	academy: async (ctx) => (await apiList<AcademyEnrollment>(ctx, '/me/enrollments').catch(() => ({ items: [] }))).items,
	certificates: async (ctx) => (await apiList<Certificate>(ctx, '/me/certificates').catch(() => ({ items: [] }))).items,
	'knowledge-base': async (ctx) =>
		// page_size=100 — the endpoint default is 20 and it returns no meta total,
		// so without this the view silently truncates the doc-page bookmarks.
		(
			await apiList<unknown>(ctx, '/me/bookmarks?entity_type=doc_page&page_size=100').catch(() => ({
				items: []
			}))
		).items
};
