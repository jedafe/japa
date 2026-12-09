import { error, redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet, apiGetEnvelope, apiList } from '#lib/server/api.js';
import type {
	PublicUser,
	ProfilePost,
	ProfileReply,
	ProfileSpace,
	ProfileCertificate,
	ProfileMedia,
	ProfileLike,
	ProfileAnalytics,
	EarnedBadge,
	Badge,
	FollowerGrowthItem,
	TopContentItem,
	PublicJapaStage,
	ProfileFollower,
	ProfileFollowing,
	VideoSource,
	Bookmark
} from '#lib/types/index.js';

// Raw shape returned by GET /users/{id}/following (FollowingInfo). The backend
// emits entity-scoped fields rather than a PublicUser, so we map it into the
// PublicUser shape the template expects below.
type RawFollowing = {
	entity_id: string;
	entity_slug: string;
	entity_name: string;
	entity_display_name?: string;
	entity_avatar_url?: string;
	entity_verified?: boolean;
	entity_verification_type?: string | null;
	is_following?: boolean;
	entity_type?: string;
	created_at?: string;
};

// Raw shape returned by GET /users/{id}/followers (FollowerInfo). `id` is the
// follow row's id — `follower_id` is the actual user id the FollowButton and
// each-key need.
type RawFollower = PublicUser & { follower_id?: string; is_following?: boolean };

/**
 * Public user profile at /u/[username] — SSR, indexable.
 *
 * Fetches the lean profile header plus the data for every center-column tab
 * (Posts, Replies, Media, Likes, Spaces) and the profile timeline feed in a
 * single load pass. Right-sidebar data (certificates, spaces) is also resolved
 * here so the sidebar renders in SSR.
 *
 * Ref: docs/superpowers/specs/2026-09-03-unified-user-tiers-and-professional-profile-removal-design.md
 *      japaconnect-engineering/sections/23-main-site-frontend.md (Profile tabs)
 *      japaconnect-engineering/sections/32-activity-feed-timeline.md (Profile feed)
 */
export const load: PageServerLoad = async (event) => {
	const ctx = apiContext(event);
	const username = event.params.username;

	// Declare an explicit invalidation dependency so follow/unfollow toggles
	// on the client can refresh the profile header counts with
	// invalidate('/api/v1/users/{username}').
	event.depends(`/api/v1/users/${username}`);

	// apiGet/apiList go through ctx.fetch with an absolute backend URL, so
	// SvelteKit never matches client-side invalidate() calls that use the
	// relative /api/v1/... path. Declaring the dependency keys here makes the
	// block/mute toggles' invalidate() calls actually re-run this load and
	// refresh initiallyBlocked/initiallyMuted authoritatively.
	event.depends('/api/v1/me/blocked-users');

	// Profile header — 404 propagates as a SvelteKit error (banned/suspended/deleted).
	let user: PublicUser;
	let jsonLd: unknown = null;
	// Relationship bundle (follow + block + mute in one sidecar) — the
	// backend emits it for authenticated non-owner viewers, replacing the
	// three separate status calls this load used to fan out to.
	type ProfileRelationship = {
		following?: boolean;
		followed_by?: boolean;
		blocked?: boolean;
		blocked_by?: boolean;
		muted?: boolean;
	};
	let relationship: ProfileRelationship | null = null;
	try {
		const envelope = await apiGetEnvelope<PublicUser>(ctx, `/users/${username}`);
		user = envelope.data;
		// §43 crawl gate — profiles below the sitemap quality gate carry
		// noindex,nofollow.
		if (user.indexable === false) {
			event.setHeaders({ 'x-robots-tag': 'noindex, nofollow' });
		}
		relationship =
			(envelope as unknown as { relationship?: ProfileRelationship }).relationship ?? null;
		jsonLd = envelope.json_ld ?? null;
	} catch (e) {
		const status = e instanceof Error && 'status' in e ? (e as { status: number }).status : 500;
		const apiCode = e instanceof Error && 'code' in e ? (e as { code: string }).code : '';
		// 403 splits two ways: §41 strict block (viewer blocked by the owner)
		// and §19/§50 profile_visibility (members/followers-only profile).
		const code =
			status === 404 ? 'not_found'
			: status === 403 ? (apiCode === 'profile_private' ? 'profile_private' : 'user_blocked')
			: 'server_error';
		const message =
			status === 404 ? 'User not found'
			: status === 403 && apiCode === 'profile_private' ? 'This profile is private'
			: status === 403 ? 'This account is unavailable'
			: 'Failed to load profile';
		throw error(status === 404 || status === 403 ? status : 500, { code, message });
	}

	// §50 former-username amendment: the API resolved a former handle (or the
	// alias-preferred projection differs from the URL) — consolidate on the
	// live handle so SEO and shared links follow the rename. The comparison is
	// case-insensitive: usernames resolve case-insensitively (§50 case
	// amendment) while the edge force-lowercases request paths, so an exact-case
	// comparison here would 301 mixed-case handles into a redirect loop.
	if (user.username && user.username.toLowerCase() !== username.toLowerCase()) {
		throw redirect(301, `/u/${encodeURIComponent(user.username)}${event.url.search}`);
	}

	// §106: video-channel synthetic users have no public profile — the
	// canonical surface is their /sources/{slug} directory page (a source,
	// not a profile, per the sources-directory model). Resolve one of the
	// channel's videos → its intel source → the canonical slug.
	if (user.is_synthetic) {
		const channelSourceId = await apiList<VideoSource>(ctx, `/u/${username}/videos?limit=1`)
			.then((r) => r.items[0]?.source_id ?? null)
			.catch(() => null);
		let channelSlug: string | null = null;
		if (channelSourceId) {
			channelSlug = await apiGet<{ slug: string }>(ctx, `/sources/${channelSourceId}`)
				.then((s) => s.slug ?? null)
				.catch(() => null);
		}
		if (channelSlug) {
			throw redirect(301, `/sources/${channelSlug}`);
		}
	}

	const userId = user.id;
	const isOwnProfile = !!event.locals.user && event.locals.user.id === userId;

	// See the depends comment above — the mute toggle invalidates
	// /api/v1/users/{id}/mute-status, which must be declared here for the
	// relative-path invalidate to match this load.
	event.depends(`/api/v1/users/${userId}/mute-status`);

	// The block toggle's invalidate() targets the block-status key — declare
	// it here so the relative-path invalidate re-runs this load and refreshes
	// initiallyBlocked/initiallyBlockedBy authoritatively.
	if (event.locals.user) {
		event.depends(`/api/v1/users/${userId}/block-status`);
	}

	// C2: hydrate the follow button's initial state on SSR. Only fetch when
	// the viewer is authenticated and viewing someone else's profile — own
	// profile has no follow button, and guests can't follow. Best-effort:
	// a failure degrades to `false` (not following).
	// BUG-026 (follows audit): single follow-status call feeds both the
	// follow button state (following) and the "Follows you" badge
	// (followed_by) already returned by the endpoint contract.
	const initiallyFollowing = Promise.resolve(relationship?.following ?? false);
	const initiallyFollowedBy = Promise.resolve(relationship?.followed_by ?? false);

	// BUG-007: hydrate the block button's initial state on SSR via the
	// directional block-status endpoint (BLK-005). Previously this fetched
	// the first page of /me/blocked-users, so viewers with >20 blocked users
	// got a wrong "not blocked" state for profiles beyond the first page.
	// blocked_by additionally tells the page the target has blocked the
	// viewer (interaction gating). Best-effort: a failure degrades to
	// {blocked:false, blocked_by:false}.
	const blockStatus = Promise.resolve({
		blocked: relationship?.blocked ?? false,
		blocked_by: relationship?.blocked_by ?? false
	});

	// FE-1: hydrate the mute button's initial state on SSR. Fetches the
	// per-user mute-status endpoint. Only fetch when the viewer is
	// authenticated and viewing someone else's profile. Best-effort: a
	// failure degrades to `false` (not muted). Ref: Section 52.
	const initiallyMuted = Promise.resolve(relationship?.muted ?? false);

	// Tab data — each degrades to an empty list on failure (a missing tab must
	// never blank the whole profile). Each tab fetches its dedicated
	// /users/{id}/<tab> endpoint (JEOS api-routes-catalog §334–340).
	// Phase 18.01a — analytics time-series (follower growth + top content) for
	// the LayerChart visualizations on the owner-only analytics tab. Ref: ADR-059.
	// §31 — Follower and following lists are public (the endpoint includes an
	// `is_following` boolean for the caller). Degrade to empty on failure.
	const FOLLOW_LIST_PAGE_SIZE = 100;
	// Tabs filter/search/paginate client-side, so they need the full list —
	// not just the first page. Loop pages (page_size=100 is the backend cap)
	// until a short page or the reported total is reached. Max 5 pages
	// (500 items) bounds worst-case load time for prolific users.
	const MAX_LIST_PAGES = 2;

	async function listAllPages<T>(
		path: string,
		opts: { sizeParam?: string; offsetParam?: string } = {}
	): Promise<T[]> {
		const sizeParam = opts.sizeParam ?? 'page_size';
		const offsetParam = opts.offsetParam ?? 'page_offset';
		const sep = path.includes('?') ? '&' : '?';
		const all: T[] = [];
		const seen = new Set<string>();
		for (let p = 0; p < MAX_LIST_PAGES; p++) {
			const url = `${path}${sep}${sizeParam}=${FOLLOW_LIST_PAGE_SIZE}&${offsetParam}=${p * FOLLOW_LIST_PAGE_SIZE}`;
			const r = await apiList<T>(ctx, url);
			let added = 0;
			for (const item of r.items) {
				const rec = item as { id?: string; entity_id?: string };
				const key = rec.id ?? rec.entity_id ?? JSON.stringify(item);
				if (!seen.has(key)) {
					seen.add(key);
					all.push(item);
					added++;
				}
			}
			// Nothing new — the list is exhausted or the endpoint ignores
			// pagination params (e.g. certificates return all rows).
			if (added === 0) break;
			if (r.items.length < FOLLOW_LIST_PAGE_SIZE) break; // short page = end
			if (r.meta?.total !== undefined && all.length >= r.meta.total) break;
		}
		return all;
	}

	// Best-effort loaders log failures before degrading, so transient API
	// errors do not silently hide content from the profile sidebar or tabs.
	function logLoadError(label: string) {
		return (err: unknown) => {
			console.error(`[profile /u/${username}] ${label} load failed:`, err);
		};
	}
	function catchEmpty<T>(label: string) {
		return (err: unknown): T[] => {
			logLoadError(label)(err);
			return [] as T[];
		};
	}
	function catchNull<T>(label: string) {
		return (err: unknown): T | null => {
			logLoadError(label)(err);
			return null;
		};
	}
	const [posts, replies, media, spaces, certificates, likes, analytics, isFollowing, followedBy, badges, allBadges, followerGrowth, topContent, isBlocked, isMuted, japaStage, followers, following, videos, bookmarks] = await Promise.all([
		// Tabs paginate client-side over the loaded list — fetch every page so
		// totals, search, and paging reflect the whole dataset (capped at
		// MAX_LIST_PAGES × 100).
		listAllPages<ProfilePost>(`/users/${userId}/content`).catch(catchEmpty<ProfilePost>('posts')),
		listAllPages<ProfileReply>(`/users/${userId}/replies`).catch(catchEmpty<ProfileReply>('replies')),
		// Media tab is lazy-loaded client-side on first activation — it is the
		// only list rendered exclusively inside its own tab, so SSR skips the
		// fetch entirely (fewer API calls per navigation).
		Promise.resolve(null as ProfileMedia[] | null),
		listAllPages<ProfileSpace>(`/users/${userId}/spaces`).catch(catchEmpty<ProfileSpace>('spaces')),
		listAllPages<ProfileCertificate>(`/users/${userId}/certificates`).catch(catchEmpty<ProfileCertificate>('certificates')),
		listAllPages<ProfileLike>(`/users/${userId}/likes`).catch(catchEmpty<ProfileLike>('likes')),
		// Phase 11.07 — analytics dashboard, owner-only per JEOS §342 [auth,
		// self]. Only fetch for the profile owner; for guests and other users
		// the tab is hidden and the route would 403, so skip the request.
		isOwnProfile
			? apiGet<ProfileAnalytics>(ctx, `/users/${userId}/analytics`).catch(catchNull<ProfileAnalytics>('analytics'))
			: Promise.resolve(null),
		initiallyFollowing,
		initiallyFollowedBy,
		// Phase 34.03 — earned badges (Section 64, ADR-080). Own profile uses the
		// authenticated /me/badges endpoint; other profiles use the public
		// username-scoped route. Both return the same BadgeWithDetails shape.
		isOwnProfile
			? apiList<EarnedBadge>(ctx, '/me/badges').then((r) => r.items).catch(catchEmpty<EarnedBadge>('badges'))
			: apiList<EarnedBadge>(ctx, `/users/${username}/badges`).then((r) => r.items).catch(catchEmpty<EarnedBadge>('badges')),
		// Phase 34.03 — full badge catalog, owner-only. Used to surface
		// unearned badges with "how to earn" hints on the own profile.
		isOwnProfile
			? apiList<Badge>(ctx, '/gamification/badges').then((r) => r.items).catch(catchEmpty<Badge>('all-badges'))
			: Promise.resolve([] as Badge[]),
		// Follower growth time-series for the analytics LineChart (owner-only).
		isOwnProfile
			? apiList<FollowerGrowthItem>(ctx, '/me/analytics/followers?days=30').then((r) => r.items).catch(catchEmpty<FollowerGrowthItem>('follower-growth'))
			: Promise.resolve([] as FollowerGrowthItem[]),
		// Top content by views for the analytics BarChart (owner-only).
		isOwnProfile
			? apiList<TopContentItem>(ctx, '/me/analytics/content?page_size=10').then((r) => r.items).catch(catchEmpty<TopContentItem>('top-content'))
			: Promise.resolve([] as TopContentItem[]),
		blockStatus,
		initiallyMuted,
		// §87 — public japa stage. Best-effort: degrades to null when the
		// feature flag is off, the profile is private, or the user has no
		// stage set. The route returns an empty DTO (no stage field) when
		// is_public is false, so we treat a missing stage as "no badge".
		apiGet<PublicJapaStage>(ctx, `/users/${username}/japa-stage`).catch(catchNull<PublicJapaStage>('japa-stage')),
		listAllPages<RawFollower>(`/users/${userId}/followers`)
			.then((items) => items.map((u) => ({ ...u, id: u.follower_id ?? u.id, entity_type: 'user' as const })))
			.catch(catchEmpty<ProfileFollower>('followers')),
		listAllPages<RawFollowing>(`/users/${userId}/following`)
			.then((items) =>
				items.map((f) => ({
					id: f.entity_id, // real followed entity id (fixes /u/ link + FollowButton target)
					username: f.entity_slug, // user-type: == username; else slug
					display_name: f.entity_display_name || f.entity_name,
					avatar_url: f.entity_avatar_url || null,
					verified: f.entity_verified,
					verification_type: f.entity_verification_type,
					is_following: f.is_following,
					entity_type: f.entity_type, // tells the template how to link + which FollowButton entityType to use
					created_at: f.created_at
				}))
			)
			.catch(catchEmpty<ProfileFollowing>('following')),
		// §106 video — channel/uploaded video sources for the profile Videos
		// tab (GET /u/{username}/videos returns VideoSource rows; it paginates
		// with limit/offset rather than page_size/page_offset). Best-effort:
		// a failure degrades to an empty list so the tab never blanks the page.
		listAllPages<VideoSource>(`/u/${username}/videos`, { sizeParam: 'limit', offsetParam: 'offset' }).catch(catchEmpty<VideoSource>('videos')),
		// Saved tab + sidebar — bookmarks are private, so only the profile
		// owner's list is fetched. Visitors see the public Likes list instead.
		isOwnProfile
			? listAllPages<Bookmark>('/me/bookmarks').catch(catchEmpty<Bookmark>('bookmarks'))
			: Promise.resolve([] as Bookmark[])
	]);

	return {
		user,
		isOwnProfile,
		isAuthenticated: !!event.locals.user,
		currentUser: event.locals.user ?? null,
		initiallyFollowing: isFollowing,
		initiallyFollowedBy: followedBy,
		initiallyBlocked: isBlocked?.blocked ?? false,
		initiallyBlockedBy: isBlocked?.blocked_by ?? false,
		initiallyMuted: isMuted,
		posts,
		replies,
		media,
		spaces,
		certificates,
		likes,
		analytics,
		badges,
		allBadges,
		followerGrowth,
		topContent,
		japaStage,
		followers,
		following,
		videos,
		bookmarks,
		jsonLd
	};
};
