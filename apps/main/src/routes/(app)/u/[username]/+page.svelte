<script lang="ts">
	import { t, i18n } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import { afterNavigate, goto, invalidate, invalidateAll } from '$app/navigation';
	import { FileText, MessageSquare, Image, Heart, Users, BarChart3, Award, Pin, Ban, VolumeX, Compass, Flag, Video, MapPin, Tag, Activity, Calendar, Plane, User, Bookmark, Globe, TriangleAlert, Trash2, Loader2, Bot, Filter } from 'lucide-svelte';
	import { MenuItem, Modal } from '#lib/components/ui/index.js';
	import { Chart, Bars, LineChart, Tooltip } from 'layerchart';
	import SetSidebar from '#lib/components/shell/SetSidebar.svelte';
	import ProfileHeader from '#lib/components/profile/ProfileHeader.svelte';
	import FollowButton from '#lib/components/ui/FollowButton.svelte';
	import { api } from '#lib/api/client.js';
	import ReportDialog from '#lib/components/profile/ReportDialog.svelte';
	import UserProfileSidebar from '#lib/components/profile/UserProfileSidebar.svelte';
	import MessageUserDialog from '#lib/components/profile/MessageUserDialog.svelte';
	import TipButton from '#lib/components/tips/TipButton.svelte';
	import VideoGrid from '#lib/components/profile/VideoGrid.svelte';
	import { EmptyState, LoadingSkeleton, UrlTabs, PaginationControls, SearchInput } from '#lib/components/ui/index.js';
	import VerifiedBadge from '#lib/components/ui/VerifiedBadge.svelte';
	import { openLightbox } from '#lib/lightbox.svelte.js';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import type { UrlTab } from '#lib/components/ui/index.js';
	import type { ProfileAnalytics, ProfilePost, FeedItem, FollowerGrowthItem, TopContentItem, Badge, EarnedBadge, ProfileMedia } from '#lib/types/index.js';
	import FeedCard from '#lib/components/feed/FeedCard.svelte';
	import { formatMetric } from '#lib/components/hub/charts/format.js';
	import { tiptapExcerpt, decodeTipTapDoc, tiptapToText } from '#lib/tiptap/serialize.js';
	import { blockUser, unblockUser, muteUser, unmuteUser } from '#lib/api/hub.js';
	import { getPersona, updatePersona, type PersonaDetail, type UpdatePersonaInput } from '#lib/api/personas.js';
	import { deleteMedia } from '#lib/api/create.js';
	import MediaLibraryModal from '#lib/components/media/MediaLibraryModal.svelte';
	import type { MediaAsset } from '#lib/types/index.js';
	import type { FollowableType } from '#lib/api/hub.js';
	import type { PageData } from './$types';
	import { safeJsonLdScript } from '#lib/utils/safeHtml.js';
	import { journeyIntentKey, journeyPercent } from '#lib/components/profile/journey.js';
	import JourneyTimeline from '#lib/components/profile/JourneyTimeline.svelte';
	import { bookmarkUrl, bookmarkLabel } from '#lib/components/profile/bookmarks.js';
	import { contentHref } from '#lib/utils/contentLink.js';
	import RelativeTime from '#lib/components/ui/RelativeTime.svelte';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';

	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));
	let { data }: { data: PageData } = $props();

	// Map ProfilePost → FeedItem so profile posts render through FeedCard.
	// The posts endpoint already emits per-post author_* fields — prefer
	// them and fall back to the profile user so a null display_name never
	// surfaces as "Unknown" (username is always present).
	function toFeedItem(post: ProfilePost): FeedItem {
		return {
			id: post.id,
			title: post.title,
			slug: post.slug,
			content_type: post.content_type,
			author_id: post.author_id,
			author_name: post.author_name || data.user.display_name || post.author_username || data.user.username,
			author_username: post.author_username || data.user.username,
			author_avatar_url: post.author_avatar_url || data.user.avatar_url,
			author_verified: post.author_verified ?? data.user.verified,
			author_verification_type: post.author_verification_type || data.user.verification_type,
			created_at: post.published_at ?? post.created_at,
			view_count: post.view_count,
			comment_count: post.comment_count,
			reaction_count: post.reaction_count,
			bookmark_count: post.bookmark_count,
			reading_time_minutes: post.read_time_minutes,
			excerpt: post.excerpt,
			space_id: post.space_id,
			space_name: post.space_name,
			space_slug: post.space_slug,
			space_avatar_url: post.space_avatar_url,
			organization: post.organization,
			cover_image_url: post.cover_image_url,
			tags: post.tags,
			journey_stage: post.journey_stage,
			visa_route: post.visa_route,
			source_country: post.source_country,
			target_country: post.target_country,
			guide_category: post.guide_category,
			video_source_id: post.video_source_id,
			// PostCard emits the linked video's length as video_duration_secs —
			// FeedItem.duration_secs is what FeedCard's duration badge reads.
			duration_secs: post.video_duration_secs ?? post.duration_secs
		};
	}

	const user = $derived(data.user);
	const currentUser = $derived(data.currentUser);
	const isOwnProfile = $derived(data.isOwnProfile);
	const isAuthenticated = $derived(data.isAuthenticated);

	// §106 video — own video content posts that should also appear on the
	// profile Videos tab alongside imported/uploaded video_sources.
	const videoPosts = $derived(data.posts.filter((p) => p.content_type === 'video'));
	const initiallyFollowing = $derived(data.initiallyFollowing);

	// Media tab is lazy-loaded on first activation — the SSR load returns
	// null for media so the navigation doesn't pay for a list most viewers
	// never open. Fetching pages 1–2 here mirrors the server-side cap.
	let mediaItems = $state<PageData['media']>(untrack(() => data.media));

	async function loadMediaTab() {
		const all: NonNullable<PageData['media']> = [];
		for (let p = 0; p < 2; p++) {
			const res = await api.get<unknown>(`/users/${user.id}/media?page_size=100&page_offset=${p * 100}`);
			const items = (Array.isArray(res) ? res : (res as { data?: unknown[] })?.data ?? []) as NonNullable<PageData['media']>;
			all.push(...items);
			if (items.length < 100) break;
		}
		mediaItems = all;
	}

	$effect(() => {
		if (activeTab === 'media' && mediaItems === null) void loadMediaTab();
	});
	const followedBy = $derived(data.initiallyFollowedBy ?? false);
	let activeTab = $state(untrack(() => page.url.searchParams.get('tab') ?? 'overview'));
	let reportOpen = $state(false);
	let messageOpen = $state(false);
	let messageRecipient = $state<{ id: string; name: string }>({ id: '', name: '' });
	function openMessage(recipient: { id: string; name: string }) {
		messageRecipient = recipient;
		messageOpen = true;
	}

	// §68 persona affordance — "Edit persona" on a persona-backed profile.
	// user.persona_id is emitted only to viewers holding persona.manage, so
	// its presence IS the permission gate. The detail is fetched on open
	// (profile payload carries only the id); PATCH sends the diff.
	let personaEditOpen = $state(false);
	let personaLoading = $state(false);
	let personaSaving = $state(false);
	let personaError = $state('');
	let personaOriginal = $state<PersonaDetail | null>(null);
	let personaForm = $state<UpdatePersonaInput>({});
	let personaInterestsText = $state('');
	let personaAvatarUrl = $state('');
	let personaCoverUrl = $state('');
	let personaAvatarPickerOpen = $state(false);
	let personaCoverPickerOpen = $state(false);

	// Reset the editor when client-side navigation swaps the profile —
	// personaOriginal/personaForm are bound to the persona the modal was
	// opened for, not the page's current user.
	let personaEditUserId = $state<string | undefined>(untrack(() => data.user?.id));
	$effect(() => {
		if (data.user?.id !== personaEditUserId) {
			personaEditUserId = data.user?.id;
			personaEditOpen = false;
			personaOriginal = null;
			personaForm = {};
			personaError = '';
		}
	});

	async function openPersonaEdit() {
		const personaId = data.user.persona_id;
		if (!personaId) return;
		personaLoading = true;
		personaError = '';
		personaEditOpen = true;
		const p = await getPersona(personaId);
		personaLoading = false;
		if (!p) {
			personaError = t('personas.load_error', 'Could not load persona settings.');
			return;
		}
		personaOriginal = p;
		personaAvatarUrl = p.avatar_url ?? '';
		personaCoverUrl = p.cover_url ?? '';
		personaInterestsText = (p.interests ?? []).join(', ');
		personaForm = {
			name: p.profile_name ?? '',
			username: p.backing_username ?? '',
			tagline: p.profile_tagline ?? '',
			disclosure_mode: p.disclosure_mode,
			avatar_media_id: p.avatar_media_id ?? '',
			header_media_id: p.header_media_id ?? '',
			profession: p.profession ?? '',
			location: p.location ?? '',
			website_url: p.website_url ?? '',
			education: p.education ?? '',
			tips_enabled: p.tips_enabled ?? false
		};
	}

	async function submitPersonaEdit() {
		const orig = personaOriginal;
		if (!orig || personaSaving) return;
		const body: UpdatePersonaInput = { ...personaForm };
		// Send only changed fields — '' clears, omission preserves.
		if (body.name === (orig.profile_name ?? '')) delete body.name;
		if (body.username === (orig.backing_username ?? '')) delete body.username;
		if (body.tagline === (orig.profile_tagline ?? '')) delete body.tagline;
		if (body.disclosure_mode === orig.disclosure_mode) delete body.disclosure_mode;
		if (body.avatar_media_id === (orig.avatar_media_id ?? '')) delete body.avatar_media_id;
		if (body.header_media_id === (orig.header_media_id ?? '')) delete body.header_media_id;
		if (body.avatar_url === (orig.avatar_url ?? '')) delete body.avatar_url;
		if (body.cover_url === (orig.cover_url ?? '')) delete body.cover_url;
		if (body.profession === (orig.profession ?? '')) delete body.profession;
		if (body.location === (orig.location ?? '')) delete body.location;
		if (body.website_url === (orig.website_url ?? '')) delete body.website_url;
		if (body.education === (orig.education ?? '')) delete body.education;
		const interests = personaInterestsText.split(',').map((s) => s.trim()).filter(Boolean);
		if (interests.join(',') !== (orig.interests ?? []).join(',')) body.interests = interests;
		if (body.tips_enabled === (orig.tips_enabled ?? false)) delete body.tips_enabled;
		personaSaving = true;
		personaError = '';
		const res = await updatePersona(orig.id, body);
		personaSaving = false;
		if (!res.ok) {
			personaError = res.error ?? t('personas.update_error', 'Failed to update persona.');
			return;
		}
		personaEditOpen = false;
		personaOriginal = null;
		// The profile header (name/avatar/bio) may have changed — reload.
		await invalidate(`/api/v1/users/${data.user.username}`);
	}

	// Per-tab client-side filter / search / pagination over the SSR-loaded data.
	// NOTE: `currentPage` (not `page`) avoids shadowing SvelteKit's `page` from `$app/state`.
	let filterVal = $state('all');
	let currentPage = $state(1);
	let pageSize = $state(10);
	let q = $state('');
	let sortVal = $state<'newest' | 'oldest'>('newest');
	let filtersModalOpen = $state(false);

	// Reset the filter, search, sort + page whenever the active tab changes.
	// `activeTab` is the only dependency; the writes below must not create
	// reactive deps of their own.
	$effect(() => {
		activeTab;
		filterVal = 'all';
		q = '';
		sortVal = 'newest';
		currentPage = 1;
		filtersModalOpen = false;
	});

	// Unknown or unavailable ?tab= values (e.g. ?tab=bogus, or a conditional
	// tab hidden for this profile) would render no panel at all — normalize
	// to Overview so the page always shows content.
	$effect(() => {
		if (activeTab && !tabs.some((tab) => tab.value === activeTab)) {
			activeTab = 'overview';
		}
	});

	// Keep activeTab in sync when ?tab= changes via real navigation — same-route
	// links (sidebar "View all spaces", browser back/forward, shared deep links)
	// reuse the mounted component, so mount-time init alone leaves a stale tab.
	// afterNavigate (not an $effect on page.url) because UrlTabs syncs tab clicks
	// with replaceState — replaceState does not fire afterNavigate, so this never
	// fights the click handler. Reads location.href rather than to.url/page.url:
	// on popstate to a replaceState-written entry, SvelteKit reports the URL from
	// the entry's original navigation (without the shallow ?tab= param), while
	// the browser location already carries the real URL.
	afterNavigate(({ shallow, type }) => {
		if (shallow && type === 'goto') return;

		const urlTab = new URL(location.href).searchParams.get('tab') ?? 'overview';
		if (urlTab !== activeTab && tabs.some((tab) => tab.value === urlTab)) {
			activeTab = urlTab;
		}
	});

	// BUG-007: Block/unblock toggle for the profile user. Mirrors the
	// FollowButton pattern — local state seeded from SSR, optimistic update,
	// invalidate the blocked-users list on success.
	let isBlocked = $state(false);
	let isBlockedBy = $state(false);
	let blockPending = $state(false);
	let blockConfirmOpen = $state(false);
	let blockError = $state('');

	// Re-seed the block state when the SSR data changes (e.g. navigating to a
	// different user's profile). Using $effect avoids the
	// state_referenced_locally warning and keeps the toggle in sync with the
	// server-side block-status check on navigation.
	$effect(() => {
		isBlocked = data.initiallyBlocked;
		isBlockedBy = data.initiallyBlockedBy ?? false;
	});

	// BLK-009: blocking is destructive (both follows deleted, pending DM
	// requests declined) — confirm first. Unblock stays instant.
	function requestBlockToggle() {
		if (blockPending) return;
		if (isBlocked) {
			toggleBlock();
		} else {
			blockConfirmOpen = true;
		}
	}

	async function toggleBlock() {
		if (blockPending) return;
		blockPending = true;
		blockError = '';
		const wasBlocked = isBlocked;
		isBlocked = !wasBlocked; // optimistic
		try {
			if (wasBlocked) {
				await unblockUser(user.id);
			} else {
				await blockUser(user.id);
			}
			await invalidate(`/api/v1/users/${user.id}/block-status`);
		} catch (e) {
			isBlocked = wasBlocked; // revert on error
			// BLK-010: surface the failure — previously the toggle silently
			// reverted and the user could not tell the action failed.
			blockError = t('profile.block_error', 'The action could not be completed. Please try again.');
			setTimeout(() => blockError = '', 6000);
		} finally {
			blockPending = false;
		}
	}

	// FE-1: Mute/unmute toggle for the profile user. Mirrors the block
	// toggle pattern — local state seeded from SSR, optimistic update,
	// invalidate the muted-users list on success. Ref: Section 52.
	let isMuted = $state(false);
	let mutePending = $state(false);

	$effect(() => {
		isMuted = data.initiallyMuted;
	});

	async function toggleMute() {
		if (mutePending) return;
		mutePending = true;
		const wasMuted = isMuted;
		isMuted = !wasMuted; // optimistic
		try {
			if (wasMuted) {
				await unmuteUser(user.id);
			} else {
				await muteUser(user.id);
			}
			await invalidate(`/api/v1/users/${user.id}/mute-status`);
		} catch (e) {
			isMuted = wasMuted; // revert on error
		} finally {
			mutePending = false;
		}
	}

	// Phase 34.03 — earned + unearned badges. On the own profile we also have
	// the full catalog (data.allBadges); unearned badges surface a "how to earn"
	// hint via their description. Earned badges are always shown (public route).
	const earnedSlugs = $derived(new Set((data.badges ?? []).map((b) => b.slug)));

	// Gamification v2 — rarity accent colors for earned badge chips.
	const rarityColors: Record<string, string> = {
		common: 'var(--chart-2)',
		uncommon: 'var(--chart-4)',
		rare: 'var(--chart-1)',
		epic: 'var(--chart-5)',
		legendary: '#d97706',
		mythic: '#7c3aed'
	};
	function rarityColor(r?: string): string {
		return rarityColors[r ?? ''] ?? 'var(--color-primary)';
	}

	// Custom accent_color (admin-set) wins over rarity palette.
	function badgeAccent(b: { rarity?: string; accent_color?: string | null }): string {
		return b.accent_color || rarityColor(b.rarity);
	}
	const unearnedBadges = $derived(
		isOwnProfile
		? (data.allBadges ?? []).filter((b) => b.is_active && !earnedSlugs.has(b.slug))
			: []
	);

	// Gamification v2 — locked badges grouped by category (matching the
	// /badges achievement centre); earned badges stay in a flat card on top.
	const badgeGroups = $derived.by(() => {
		const order: string[] = [];
		const groups = new Map<string, Badge[]>();
		const ensure = (c?: string) => {
			const k = c || 'general';
			if (!groups.has(k)) {
				groups.set(k, []);
				order.push(k);
			}
			return groups.get(k)!;
		};
		for (const b of unearnedBadges) ensure(b.category).push(b);
		return order.map((category) => ({ category, locked: groups.get(category)! }));
	});

	function badgeCategoryLabel(slug: string): string {
		return t('badges.category.' + slug, slug.replace(/_/g, ' '));
	}

	// Sidebar data — connections are the union of followers + following
	// limited to user entities, deduped by id (a mutual appears once).
	interface Connection {
		id: string;
		username: string;
		display_name: string;
		avatar_url?: string | null;
		verified?: boolean;
		verification_type?: string | null;
		is_following?: boolean;
	}
	const connections = $derived.by(() => {
		const map = new Map<string, Connection>();
		for (const f of data.followers) {
			map.set(f.id, {
				id: f.id,
				username: f.username,
				display_name: f.display_name ?? f.username,
				avatar_url: f.avatar_url,
				verified: f.verified,
				verification_type: f.verification_type,
				is_following: f.is_following
			});
		}
		for (const f of data.following) {
			if (f.entity_type && f.entity_type !== 'user') continue;
			const existing = map.get(f.id);
			if (existing) {
				existing.is_following = existing.is_following || f.is_following;
			} else {
				map.set(f.id, {
					id: f.id,
					username: f.username,
					display_name: f.display_name ?? f.username,
					avatar_url: f.avatar_url,
					verified: f.verified,
					verification_type: f.verification_type,
					is_following: f.is_following
				});
			}
		}
		return [...map.values()];
	});

	// Bookmarks are private — the owner's Saved Items card reads
	// /me/bookmarks; visitors get the public Likes list instead.
	const savedLabel = $derived(
		isOwnProfile ? t('profile.stats.saved', 'Saved') : t('profile.stats.likes', 'Likes')
	);
	const stats = $derived({
		connections: user.follower_count,
		posts: data.posts.length,
		saved: isOwnProfile ? data.bookmarks.length : data.likes.length,
		savedLabel
	});

	// Journey summary card at the top of the sidebar — "{intent} in
	// {destination}" title, stage-position progress, current-stage subtitle.
	const journeyCard = $derived.by(() => {
		const js = data.japaStage;
		if (!js?.stage) return null;
		const dest = js.destination_space_name;
		const title = dest
			? t(`profile.journey.title_${journeyIntentKey(js.intent)}`, 'Move to {dest}').replace(
					'{dest}',
					dest
				)
			: t(`japa_stage.${js.stage}`, js.stage);
		const subtitle =
			js.stage === 'returned'
				? t('japa_stage.returned', 'Returned')
				: `${t('japa_stage.current_stage', 'Current stage')}: ${t(`japa_stage.${js.stage}`, js.stage)}`;
		return { title, subtitle, percent: journeyPercent(js), href: '/japa-stage' };
	});

	// ---- Overview tab (mockup) ------------------------------------------------
	// About Me detail grid — only rows backed by real profile fields render.
	const aboutDetails = $derived.by(() => {
		const js = data.japaStage;
		const rows: { icon: typeof MapPin; label: string; value: string }[] = [];
		if (user.location) {
			rows.push({ icon: MapPin, label: t('profile.from', 'From'), value: user.location });
		}
		if (js?.intent) {
			rows.push({
				icon: Compass,
				label: t('japa_intent.label', 'Journey type'),
				value: t(`japa_intent.${journeyIntentKey(js.intent)}`, js.intent)
			});
		}
		if (js?.destination_space_name) {
			rows.push({
				icon: Plane,
				label: t('japa_stage.dest', 'Destination'),
				value: js.destination_space_name
			});
		}
		rows.push({
			icon: Calendar,
			label: t('profile.joined', 'Joined'),
			value: new Date(user.created_at).toLocaleDateString(i18n.locale, { year: 'numeric', month: 'long' })
		});
		rows.push({ icon: Users, label: t('profile.followers_label', 'Followers'), value: `${user.follower_count}` });
		rows.push({ icon: Users, label: t('profile.following_label', 'Following'), value: `${user.following_count}` });
		// §28 — points only when the member opted into public display.
		if (user.points != null) {
			rows.push({ icon: Award, label: t('profile.points_label', 'Points'), value: user.points.toLocaleString() });
		}
		return rows;
	});

	// Top Interests — the tags the member follows (entity_type 'tag' rows in
	// the public following list). Real data only, no filler chips.
	const interests = $derived(
		data.following
			.filter((f) => f.entity_type === 'tag' && f.username)
			.slice(0, 8)
			.map((f) => ({ label: f.display_name || f.username, href: `/tags/${f.username}` }))
	);

	const chipColors = [
		'bg-blue-500/10 text-blue-600 dark:text-blue-400',
		'bg-red-500/10 text-red-600 dark:text-red-400',
		'bg-green-500/10 text-green-600 dark:text-green-400',
		'bg-purple-500/10 text-purple-600 dark:text-purple-400',
		'bg-orange-500/10 text-orange-600 dark:text-orange-400',
		'bg-teal-500/10 text-teal-600 dark:text-teal-400'
	];
	const chipColor = (i: number) => chipColors[i % chipColors.length];

	// Recent activity — merged public timeline (posts, replies, likes) plus
	// the owner's own bookmarks. Saved entries never render for visitors:
	// bookmarks are private per the Saved tab contract.
	interface ActivityItem {
		kind: 'posted' | 'replied' | 'liked' | 'saved';
		title: string;
		href: string;
		when: string;
	}
	const activityItems = $derived<ActivityItem[]>(
		[
		...data.posts.map((p): ActivityItem => ({
			kind: 'posted',
			title: p.title,
			href: contentHref(p),
			when: p.published_at || p.created_at
		})),
		...data.replies.map((r): ActivityItem => ({
			kind: 'replied',
			title: r.content_title,
			href: `/content/${r.content_slug}`,
			when: r.created_at
		})),
		...data.likes.map((l): ActivityItem => ({
			kind: 'liked',
			title: l.title,
			href: contentHref(l),
			when: l.reacted_at || l.created_at
		})),
		...isOwnProfile
			? data.bookmarks.map((b): ActivityItem => ({
				kind: 'saved',
				title: bookmarkLabel(b),
				href: bookmarkUrl(b),
				when: b.created_at
			}))
			: []
	].filter((a) => a.when).sort((a, b) => new Date(b.when).getTime() - new Date(a.when).getTime()));

	const recentActivity = $derived(activityItems.slice(0, 6));

	const activityIcons = { posted: FileText, replied: MessageSquare, liked: Heart, saved: Bookmark } as const;
	function activityLabel(item: ActivityItem): string {
		switch (item.kind) {
			case 'posted':
				return t('profile.activity.posted', 'Published');
			case 'replied':
				return t('profile.activity.replied', 'Replied to');
			case 'liked':
				return t('profile.activity.liked', 'Liked');
			case 'saved':
				return t('profile.saved_on', 'Saved');
		}
	}

	const tabs = $derived<UrlTab[]>([
		{ value: 'overview', label: t('profile.tab.overview', 'Overview') },
		{ value: 'posts', label: t('profile.tab.posts', 'Posts') },
		{ value: 'replies', label: t('profile.tab.replies', 'Replies') },
		{ value: 'media', label: t('profile.tab.media', 'Media') },
		// §106 video — Videos tab. Always shown for synthetic (imported)
		// channels; for real users only when they have video sources, video
		// posts, or the viewer is the profile owner (so they can see the empty state).
		...user.is_synthetic || data.videos && data.videos.length > 0 || videoPosts.length > 0 || isOwnProfile
			? [
				{ value: 'videos', label: t('profile.tab.videos', 'Videos') }
			]
			: [],
		{ value: 'likes', label: t('profile.tab.likes', 'Likes') },
		{ value: 'spaces', label: t('profile.tab.spaces', 'Spaces') },
		// §31 — Follower/following lists are public and expose an `is_following`
		// boolean for the caller so the FollowButton can be hydrated.
		{ value: 'followers', label: t('profile.tab.followers', 'Followers') },
		{ value: 'following', label: t('profile.tab.following', 'Following') },
		// Phase 34.03 — Badges tab (Section 64, ADR-080). Always visible on the
		// own profile — it's the entry point to the achievement centre —
		// and on public profiles when the member holds earned badges.
		...isOwnProfile || data.badges && data.badges.length > 0 || unearnedBadges.length > 0
			? [
				{ value: 'badges', label: t('profile.tab.badges', 'Badges') }
			]
			: [],

		// Analytics is a self-dashboard — owner-only per JEOS §342 [auth, self].
		// Hidden from guests and from other authenticated users.
		...isOwnProfile
			? [
				{
					value: 'analytics',
					label: t('profile.tab.analytics', 'Analytics')
				}
			]
			: []
	]);

	const analytics = $derived(data.analytics as ProfileAnalytics | null);
	const followerGrowth = $derived((data.followerGrowth ?? []) as FollowerGrowthItem[]);
	const topContent = $derived((data.topContent ?? []) as TopContentItem[]);

	// Follower growth series — LineChart of daily new followers over 30 days.
	// Ref: ADR-059, sections/40-platform-analytics-reports.md
	const followerSeries = $derived(
		followerGrowth.map((item, i) => ({
			x: i,
			y: item.new_followers ?? 0,
			label: item.day
		}))
	);

	// Top posts series — vertical BarChart of view_count per content item.
	// Titles are not rendered on the x-axis (they overlap); they surface in
	// the band tooltip and in the linked list below the chart instead.
	// `data.posts` only carries published+public items, so analytics rows
	// for drafts/unpublished content render without a link. Ref: ADR-059
	const topContentHrefs = $derived(
		new Map(
			data.posts
				.filter((p) => p.slug)
				.map((p) => [p.id, contentHref({ slug: p.slug, content_type: p.content_type })])
		)
	);
	const topPostsSeries = $derived(
		topContent
			.slice(0, 10)
			.map((item, i) => ({
		id: item.id,
		x: i,
		y: item.view_count ?? 0,
		title: item.title || item.id,
		label: item.title?.length > 30 ? item.title.slice(0, 30) + '…' : item.title ?? item.id,
		href: topContentHrefs.get(item.id) ?? null
			}))
	);

	const displayName = $derived(user.display_name ?? user.username);
	const title = $derived(`${displayName} (@${user.username}) — ${t('app.name')}`);
	const description = $derived(user.bio ?? `${displayName} on ${t('app.name')}`);
	// Section 26 — self-referencing canonical on the clean username URL (never
	// the query-string form) so filtered/paginated hits consolidate.
	const canonical = $derived(`${siteOrigin}/u/${user.username}`);
	// JSON-LD: Person schema (Section 14 / Section 26). The backend resolves
	// the admin-managed Person template server-side and returns it in the
	// `json_ld` sidecar. Fall back to a basic schema when absent.
	const jsonLd = $derived(
		data.jsonLd
		? JSON.stringify(data.jsonLd)
		: JSON.stringify({
			'@context': 'https://schema.org',
			'@type': 'Person',
			name: displayName,
			alternateName: user.username ? `@${user.username}` : undefined,
			url: canonical,
			description: user.bio ?? '',
			...user.avatar_url ? { image: user.avatar_url } : {}
		}));

	// ---- Per-tab list controls: filter + search + pagination -----------------
	// Generic, zero-`any` client-side view over an already-loaded list. Filters by
	// `fv` (skipped when 'all') and by `q` (case-insensitive substring over the
	// joined search fields, skipped when empty), then returns the sliced page
	// plus the total and total page count.
	type FilterOption = { value: string; label: string };
	type PagerView = { total: number; totalPages: number };

	function view<T>(items: T[], opts: {
		searchFields: (keyof T)[];
		filter: (item: T, fv: string) => boolean;
		q: string;
		fv: string;
		currentPage: number;
		pageSize: number;
		/** Optional date field to sort by (ISO string). sortDir 'newest' is
		 *  descending, 'oldest' ascending. Absent = preserve server order. */
		sortField?: keyof T;
		sortDir?: 'newest' | 'oldest';
	}): { items: T[]; total: number; totalPages: number; filtered: T[] } {
		const needle = opts.q.trim().toLowerCase();
		let filtered = items.filter((item) => {
			if (opts.fv !== 'all' && !opts.filter(item, opts.fv)) return false;
			if (needle.length > 0) {
				const hay = opts.searchFields.map((f) => item[f] as unknown as string ?? '').join(' ').toLowerCase();

				if (!hay.includes(needle)) return false;
			}
			return true;
		});
		if (opts.sortField) {
			const field = opts.sortField;
			const dir = opts.sortDir === 'oldest' ? 1 : -1;
			const ts = (v: unknown): number => {
				const t = Date.parse(typeof v === 'string' ? v : '');
				return Number.isNaN(t) ? 0 : t;
			};
			filtered = filtered.slice().sort((a, b) => dir * (ts(a[field]) - ts(b[field])));
		}
		const total = filtered.length;
		const totalPages = Math.max(1, Math.ceil(total / opts.pageSize));
		const start = (opts.currentPage - 1) * opts.pageSize;
		return { items: filtered.slice(start, start + opts.pageSize), total, totalPages, filtered };
	}

	const pageSizeOptions: FilterOption[] = [
		{ value: '10', label: '10' },
		{ value: '25', label: '25' },
		{ value: '50', label: '50' },
		{ value: '100', label: '100' }
	];

	// Tab dropdowns use the shared Autocomplete component — the option lists are
	// static, so the fetcher just filters them locally.
	function toAutocompleteItems(options: FilterOption[]): AutocompleteItem[] {
		return options.map((o) => ({ id: o.value, label: o.label }));
	}

	function staticFilterFetcher(items: AutocompleteItem[]) {
		return (query: string) => {
			const needle = query.trim().toLowerCase();
			return Promise.resolve(
				needle ? items.filter((i) => i.label.toLowerCase().includes(needle)) : items
			);
		};
	}

	const pageSizeItems = toAutocompleteItems(pageSizeOptions);

	// Per-tab contextual filter option lists, derived from the loaded data.
	const postsFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_types', 'All types') },
		...Array.from(new Set(data.posts.map((p) => p.content_type).filter(Boolean))).map((ct) => ({
			value: ct,
			label: ct
		}))
	]);

	const repliesFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_replies', 'All replies') },
		{ value: 'top', label: t('profile.filter.top_level', 'Top-level') },
		{ value: 'nested', label: t('profile.filter.nested', 'Nested') }
	]);

	const mediaFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_media', 'All media') },
		{ value: 'image', label: t('profile.filter.images', 'Images') },
		{ value: 'video', label: t('profile.filter.videos', 'Videos') },
		{ value: 'audio', label: t('profile.filter.audio', 'Audio') },
		{ value: 'other', label: t('profile.filter.other', 'Other') }
	]);

	const likesFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_types', 'All types') },
		...Array.from(new Set(data.likes.map((l) => l.content_type).filter(Boolean))).map((ct) => ({
			value: ct,
			label: ct
		}))
	]);

	const spacesFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_roles', 'All roles') },
		...Array.from(new Set(data.spaces.map((s) => s.role).filter((r): r is string => Boolean(r)))).map(
			(r) => ({ value: r, label: r.charAt(0).toUpperCase() + r.slice(1) })
		)
	]);

	const followersFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_users', 'All users') }
	]);

	const followingFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_entity', 'All') },
		{ value: 'user', label: t('profile.filter.users', 'Users') },
		{ value: 'space', label: t('profile.filter.spaces', 'Spaces') },
		{ value: 'tag', label: t('profile.filter.tags', 'Tags') },
		{ value: 'organization', label: t('profile.filter.organizations', 'Organizations') },
		{ value: 'source', label: t('profile.filter.sources', 'Sources') }
	]);

	const videosFilterOptions = $derived<FilterOption[]>([
		{ value: 'all', label: t('profile.filter.all_sources', 'All sources') },
		...Array.from(new Set(data.videos.map((v) => v.source_type).filter(Boolean))).map((st) => ({
			value: st,
			label: st
		}))
	]);

	// Shared newest/oldest ordering for the per-tab list sort control.
	const sortOptions = $derived<FilterOption[]>([
		{ value: 'newest', label: t('profile.sort.newest', 'Newest first') },
		{ value: 'oldest', label: t('profile.sort.oldest', 'Oldest first') }
	]);
	const sortItems = $derived(toAutocompleteItems(sortOptions));

	// One derived, sliced view per tab, sharing the q/filterVal/page/pageSize state.
	const postsView = $derived(
		view(data.posts, {
			searchFields: ['title', 'excerpt', 'content_type'],
			filter: (i, fv) => i.content_type === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize,
			sortField: 'published_at',
			sortDir: sortVal
		})
	);

	// Reply bodies arrive base64-encoded TipTap JSON — searching the raw blob
	// can never match typed text. Decode once into search_text so tab search
	// covers what the user actually sees.
	const repliesDecoded = $derived(
		data.replies.map((r) => ({ ...r, search_text: tiptapToText(decodeTipTapDoc(r.body)) }))
	);

	const repliesView = $derived(
		view(repliesDecoded, {
		searchFields: ['search_text', 'content_title'],
		filter: (i, fv) => fv === 'top' ? i.parent_id === null : i.parent_id !== null,
		q,
		fv: filterVal,
		currentPage,
		pageSize,
		sortField: 'created_at',
		sortDir: sortVal
		})
	);

	const mediaView = $derived(
		view(mediaItems ?? [], {
		searchFields: ['alt_text', 'filename'],
		filter: (i, fv) => {
			const mt = i.mime_type ?? '';
			if (fv === 'image') return mt.startsWith('image/');
			if (fv === 'video') return mt.startsWith('video/');
			if (fv === 'audio') return mt.startsWith('audio/');
				if (fv === 'other')
					return !mt.startsWith('image/') && !mt.startsWith('video/') && !mt.startsWith('audio/');
			return false;
		},
		q,
		fv: filterVal,
		currentPage,
		pageSize,
		sortField: 'created_at',
		sortDir: sortVal
		})
	);

	// Media tab — ownership-scoped delete (DELETE /media/{id}, media.delete_own).
	// The trash affordance only renders on the owner's profile; the backend
	// re-checks uploader scope so the id can never target another user's row.
	let mediaDeleteTarget = $state<ProfileMedia | null>(null);
	let mediaDeleteOpen = $state(false);
	let mediaDeletePending = $state(false);
	let mediaDeleteError = $state('');

	function requestMediaDelete(item: ProfileMedia) {
		mediaDeleteTarget = item;
		mediaDeleteError = '';
		mediaDeletePending = false;
		mediaDeleteOpen = true;
	}

	async function confirmMediaDelete() {
		if (!mediaDeleteTarget || mediaDeletePending) return;
		mediaDeletePending = true;
		mediaDeleteError = '';
		const res = await deleteMedia(mediaDeleteTarget.id);
		if (res.error) {
			mediaDeleteError = res.error.message ?? t('media.library.delete_error', 'Failed to delete media');
			mediaDeletePending = false;
			return;
		}
		mediaDeleteOpen = false;
		mediaDeleteTarget = null;
		mediaDeletePending = false;
		// mediaItems is lazy-loaded — clearing it triggers the tab's $effect
		// refetch so the deleted item drops out of mediaView.
		mediaItems = null;
	}

	const likesView = $derived(
		view(data.likes, {
			searchFields: ['title', 'excerpt', 'author_name', 'content_type'],
			filter: (i, fv) => i.content_type === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize,
			sortField: 'reacted_at',
			sortDir: sortVal
		})
	);

	const videosView = $derived(
		view(data.videos, {
			searchFields: ['title', 'source_type', 'category'],
			filter: (i, fv) => i.source_type === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize,
			sortField: 'created_at',
			sortDir: sortVal
		})
	);

	// Spaces have no date field — sort is name A–Z instead of newest/oldest.
	const spacesView = $derived(
		view(data.spaces, {
			searchFields: ['name', 'slug', 'role'],
			filter: (i, fv) => i.role === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize
		})
	);

	const followersView = $derived(
		view(data.followers, {
			searchFields: ['display_name', 'username'],
			filter: (i, fv) => i.entity_type === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize,
			sortField: 'created_at',
			sortDir: sortVal
		})
	);

	const followingView = $derived(
		view(data.following, {
			searchFields: ['display_name', 'username'],
			filter: (i, fv) => i.entity_type === fv,
			q,
			fv: filterVal,
			currentPage,
			pageSize,
			sortField: 'created_at',
			sortDir: sortVal
		})
	);

	const seoOgImage = $derived(
		ogMediaUrl(page.url.origin, user?.banner_url) || ogMediaUrl(page.url.origin, user?.avatar_url) ||
		ogCardUrl(page.url.origin, `user:${user?.username ?? page.params.username}`)
	);
</script>

<svelte:head>
	<title>{title}</title>
	<meta name="description" content={description} />
	<meta property="og:title" content={title} />
	<meta property="og:description" content={description} />
	<meta property="og:type" content="profile" />
	<link rel="canonical" href={canonical} />
	<meta property="og:url" content={canonical} />
	<meta property="og:image" content={seoOgImage} />
	<meta name="twitter:card" content="summary_large_image" />
	<meta name="twitter:title" content={title} />
	<meta name="twitter:description" content={description} />
	<meta name="twitter:image" content={seoOgImage} />
	{#if data.user?.indexable === false}
		<meta name="robots" content="noindex,nofollow" />
	{/if}
	<!-- §26 — per-user RSS autodiscovery (proxied to the backend profile feed). -->
	<link
		rel="alternate"
		type="application/rss+xml"
		title={`${displayName} — ${t('app.name')}`}
		href="/u/{user.username}/feed.xml"
	/>
	{@html safeJsonLdScript(jsonLd)}
</svelte:head>

<SetSidebar>
	<UserProfileSidebar
		user={user}
		isOwnProfile={isOwnProfile}
		isAuthenticated={isAuthenticated}
		badges={data.badges ?? []}
		lockedBadges={unearnedBadges}
		posts={data.posts}
		likes={data.likes}
		bookmarks={data.bookmarks}
		connections={connections}
		spaces={data.spaces}
		certificates={data.certificates}
		stats={stats}
		savedLabel={savedLabel}
		journey={journeyCard}
		onMessage={isBlocked || isBlockedBy ? undefined : openMessage}
		onReport={() => reportOpen = true}
		onToggleBlock={requestBlockToggle}
		isBlocked={isBlocked}
		blockPending={blockPending}
	/>
</SetSidebar>

<!-- Centered to the same max-w-3xl column as the tab body so the header's
     left/right margins stay symmetric when the side nav is collapsed. -->
<div class="mx-auto w-full max-w-3xl">
	<ProfileHeader
		user={user}
		isOwnProfile={isOwnProfile}
		followedBy={followedBy}
		followers={data.followers}
		following={data.following}
	>
		{#if !isOwnProfile}
			{#if isBlocked}
				<!-- BLK-011/012: blocked state — replace interaction buttons with
			     an unblock affordance, matching X's "blocked" profile state. -->
				<button
					type="button"
					class="rounded-full border border-[var(--color-danger)] px-4 py-1.5 text-sm font-semibold text-[var(--color-danger)] transition-colors hover:bg-[var(--color-danger)]/10 disabled:opacity-50"
					disabled={blockPending}
					onclick={toggleBlock}
				>{t('profile.blocked_state', 'Blocked')}</button>
			{:else if !isBlockedBy}
				<FollowButton
					entityType="user"
					entityId={user.id}
					initiallyFollowing={initiallyFollowing}
					onChange={() => invalidate(`/api/v1/users/${user.username}`)}
				/>
				{#if data.features?.['tips.enabled']}
				<TipButton recipientType="user" recipientKey={user.username} recipientId={user.id} recipientName={user.display_name ?? user.username} />
				{/if}
			{/if}
		{/if}
		{#snippet menuItems()}
			{#if user.persona_id}
				<!-- §68: persona_id is only emitted to persona.manage holders —
				     the menu item is permission-gated server-side already. -->
				<MenuItem icon={Bot} onSelect={openPersonaEdit}>{t('personas.edit_persona', 'Edit persona')}</MenuItem>
			{/if}
			{#if isAuthenticated && !isOwnProfile}
			<MenuItem icon={VolumeX} disabled={mutePending} onSelect={toggleMute}>
				{isMuted ? t('profile.unmute', 'Unmute') : t('profile.mute', 'Mute')}
				</MenuItem>
			<MenuItem icon={Ban} destructive disabled={blockPending} onSelect={requestBlockToggle}>
				{isBlocked ? t('profile.unblock', 'Unblock') : t('profile.block', 'Block')}
				</MenuItem>

				<MenuItem icon={Flag} onSelect={() => reportOpen = true}>{t('profile.report', 'Report')}</MenuItem>

				{#if data.features?.['scam_alert.enabled']}
					<MenuItem
						icon={TriangleAlert}
					onSelect={() =>
						goto(
							`/scam-alerts/new?platform=internal&subject_type=user&subject_id=${user.id}&subject_label=${encodeURIComponent('@' + user.username)}`
						)}
				>
					{t('scam_alerts.report_button', 'Report a Scam')}
				</MenuItem>
				{/if}
			{/if}
		{/snippet}
	</ProfileHeader>
</div>

<!-- BLK-010: transient error notice for failed block/unblock attempts. -->
{#if blockError}
	<div class="mx-auto mt-2 w-full max-w-3xl px-4" role="alert">
		<div class="rounded-[var(--radius)] border border-[var(--color-danger)]/40 bg-[var(--color-danger)]/10 px-3 py-2 text-sm text-[var(--color-danger)]">{blockError}</div>
	</div>
{/if}

<!-- BLK-012: blocked-state banner — explains why the profile looks empty
     and offers an immediate unblock path. -->
{#if isBlocked}
	<div class="mx-auto mt-3 w-full max-w-3xl px-4">
		<div class="flex items-center justify-between gap-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-4 py-3">
			<p class="text-sm text-[var(--color-muted)]">
				{t('profile.blocked_banner', 'You blocked {name} — they can\'t follow or message you, and their posts are hidden.', { name: user.display_name ?? user.username })}
			</p>
			<button
				type="button"
				class="shrink-0 rounded-full border border-[var(--color-border)] px-3 py-1 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface)] disabled:opacity-50"
				disabled={blockPending}
				onclick={toggleBlock}
			>{t('profile.unblock', 'Unblock')}</button>
		</div>
	</div>
{:else if isBlockedBy}
	<div class="mx-auto mt-3 w-full max-w-3xl px-4">
		<div class="rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-4 py-3 text-sm text-[var(--color-muted)]">
			{t('profile.blocked_by_banner', 'This account has restricted interaction with you.')}
		</div>
	</div>
{/if}

<!-- BLK-009: block confirmation — explains consequences before the
     destructive action runs (unfollows both ways, declines DM requests). -->
<Modal
	bind:open={blockConfirmOpen}
	icon={Ban}
	title={t('profile.block_confirm_title', 'Block {name}?', { name: user.display_name ?? user.username })}
	description={t('profile.block_confirm_body', 'They will no longer be able to follow you or message you, and you will no longer see their posts. They will not be notified.')}
	size="sm"
>
	{#snippet children(close)}
		<div class="flex justify-end gap-2">
			<button
				type="button"
				class="rounded-full border border-[var(--color-border)] px-4 py-1.5 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				onclick={close}
			>{t('common.cancel', 'Cancel')}</button>
			<button
				type="button"
				class="rounded-full bg-[var(--color-danger)] px-4 py-1.5 text-sm font-semibold text-white transition-opacity hover:opacity-90 disabled:opacity-50"
				disabled={blockPending}
				onclick={async () => { close(); await toggleBlock(); }}
			>{t('profile.block', 'Block')}</button>
		</div>
	{/snippet}
</Modal>

<ReportDialog
	bind:open={reportOpen}
	entityType="user"
	entityId={user.id}
	entityName={user.display_name ?? user.username}
/>

<MessageUserDialog
	bind:open={messageOpen}
	recipientId={messageRecipient.id}
	recipientName={messageRecipient.name}
	authed={isAuthenticated}
/>

<!-- §68 persona profile editor — same field set as the admin modal
     (profile fields only; geo/voice/policy editing stays in admin). -->
<Modal
	bind:open={personaEditOpen}
	icon={Bot}
	title={t('personas.edit_title', 'Edit Persona')}
	size="lg"
>
	{#snippet children(close)}
		{#if personaLoading}
			<div class="flex items-center gap-2 py-6 text-sm text-[var(--color-muted)]">
				<Loader2 class="h-4 w-4 animate-spin" />
				{t('common.loading', 'Loading…')}
			</div>
		{:else}
			{#if personaError}
				<div class="mb-3 rounded-[var(--radius)] border border-[var(--color-danger)]/40 bg-[var(--color-danger)]/10 px-3 py-2 text-sm text-[var(--color-danger)]">{personaError}</div>
			{/if}
			<div class="space-y-4">
				<div class="grid gap-3 sm:grid-cols-2">
					<div>
						<label for="pe-name" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.name_label', 'Name')}</label>
						<input id="pe-name" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.name} />
					</div>
					<div>
						<label for="pe-username" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.username', 'Username')}</label>
						<input id="pe-username" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm font-mono text-[var(--color-text)]" bind:value={personaForm.username} />
					</div>
				</div>
				<div>
					<label for="pe-tagline" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.tagline', 'Tagline')}</label>
					<input id="pe-tagline" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.tagline} placeholder={t('personas.tagline_placeholder', 'Short bio / expertise summary')} />
				</div>
				<div class="grid gap-3 sm:grid-cols-2">
					<div>
						<p class="mb-1 text-xs font-medium text-[var(--color-muted)]">{t('personas.avatar', 'Avatar')}</p>
						<div class="flex items-center gap-2">
							{#if personaAvatarUrl}
								<img src={remoteImageUrl(personaAvatarUrl)} alt="" class="h-12 w-12 rounded-full border border-[var(--color-border)] object-cover" />
							{:else}
								<div class="grid h-12 w-12 place-items-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface-subtle)]">
									<Image class="h-5 w-5 text-[var(--color-muted)]" />
								</div>
							{/if}
							<div class="flex flex-col items-start gap-1">
								<button type="button" class="rounded-full border border-[var(--color-border)] px-3 py-1 text-xs font-medium text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]" onclick={() => (personaAvatarPickerOpen = true)}>{t('personas.choose_avatar', 'Choose Avatar')}</button>
								{#if personaForm.avatar_media_id || personaAvatarUrl}
									<button type="button" class="text-[10px] text-[var(--color-danger)] underline" onclick={() => { personaForm.avatar_media_id = ''; personaForm.avatar_url = ''; personaAvatarUrl = ''; }}>{t('common.remove', 'Remove')}</button>
								{/if}
							</div>
						</div>
					</div>
					<div>
						<p class="mb-1 text-xs font-medium text-[var(--color-muted)]">{t('personas.cover_photo', 'Cover Photo')}</p>
						<div class="flex items-center gap-2">
							{#if personaCoverUrl}
								<img src={remoteImageUrl(personaCoverUrl)} alt="" class="h-12 w-20 rounded-[var(--radius)] border border-[var(--color-border)] object-cover" />
							{:else}
								<div class="grid h-12 w-20 place-items-center rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)]">
									<Image class="h-5 w-5 text-[var(--color-muted)]" />
								</div>
							{/if}
							<div class="flex flex-col items-start gap-1">
								<button type="button" class="rounded-full border border-[var(--color-border)] px-3 py-1 text-xs font-medium text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]" onclick={() => (personaCoverPickerOpen = true)}>{t('personas.choose_cover', 'Choose Cover')}</button>
								{#if personaForm.header_media_id || personaCoverUrl}
									<button type="button" class="text-[10px] text-[var(--color-danger)] underline" onclick={() => { personaForm.header_media_id = ''; personaForm.cover_url = ''; personaCoverUrl = ''; }}>{t('common.remove', 'Remove')}</button>
								{/if}
							</div>
						</div>
					</div>
				</div>
				<div class="grid gap-3 sm:grid-cols-2">
					<div>
						<label for="pe-profession" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.profession', 'Profession')}</label>
						<input id="pe-profession" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.profession} placeholder={t('personas.profession_placeholder', 'e.g. Immigration Consultant')} />
					</div>
					<div>
						<label for="pe-location" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.location', 'Location')}</label>
						<input id="pe-location" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.location} placeholder={t('personas.location_placeholder', 'e.g. London, UK')} />
					</div>
					<div>
						<label for="pe-website" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.website_url', 'Website')}</label>
						<input id="pe-website" type="url" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.website_url} placeholder="https://" />
					</div>
					<div>
						<label for="pe-education" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.education', 'Education')}</label>
						<input id="pe-education" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.education} placeholder={t('personas.education_placeholder', 'e.g. MSc, University of Lagos')} />
					</div>
				</div>
				<div>
					<label for="pe-interests" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.interests', 'Interests (comma-separated)')}</label>
					<input id="pe-interests" type="text" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaInterestsText} placeholder={t('personas.interests_placeholder', 'e.g. visas, fintech, community')} />
				</div>
				<div>
					<label for="pe-disclosure" class="mb-1 block text-xs font-medium text-[var(--color-muted)]">{t('personas.disclosure', 'Disclosure Mode')}</label>
					<select id="pe-disclosure" class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)]" bind:value={personaForm.disclosure_mode}>
						<option value="disclosed">{t('personas.disclosure_disclosed', 'Disclosed (shown as AI)')}</option>
						<option value="undisclosed">{t('personas.disclosure_undisclosed', 'Undisclosed')}</option>
					</select>
				</div>
				<label class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
					<input type="checkbox" class="rounded" bind:checked={personaForm.tips_enabled} />
					{t('personas.tips_enabled', 'Accept tips on this persona\'s profile')}
				</label>
				{#if personaOriginal?.points_balance != null}
					<p class="text-xs text-[var(--color-muted)]">{t('personas.points_balance', 'Points')}: <span class="font-semibold text-[var(--color-text)]">{personaOriginal.points_balance.toLocaleString()}</span></p>
				{/if}
				<div class="flex justify-end gap-2 pt-2">
					<button type="button" class="rounded-full border border-[var(--color-border)] px-4 py-1.5 text-sm font-medium text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]" onclick={close}>{t('common.cancel', 'Cancel')}</button>
					<button type="button" class="rounded-full bg-[var(--color-primary)] px-4 py-1.5 text-sm font-semibold text-white transition-opacity hover:opacity-90 disabled:opacity-50" disabled={personaSaving} onclick={submitPersonaEdit}>
						{personaSaving ? t('common.saving', 'Saving…') : t('common.save', 'Save')}
					</button>
				</div>
			</div>
		{/if}
	{/snippet}
</Modal>

{#if personaAvatarPickerOpen}
	<MediaLibraryModal
		allowedType="image"
		uploadContext="avatar"
		onSelect={(asset: MediaAsset) => { personaForm.avatar_media_id = asset.id; personaAvatarUrl = asset.url; personaAvatarPickerOpen = false; }}
		onClose={() => (personaAvatarPickerOpen = false)}
	/>
{/if}
{#if personaCoverPickerOpen}
	<MediaLibraryModal
		allowedType="image"
		onSelect={(asset: MediaAsset) => { personaForm.header_media_id = asset.id; personaCoverUrl = asset.url; personaCoverPickerOpen = false; }}
		onClose={() => (personaCoverPickerOpen = false)}
	/>
{/if}

<!-- Media tab delete confirmation — DELETE /media/{id} is soft-delete and
     ownership-scoped; only reachable on the owner's own profile. -->
<Modal
	bind:open={mediaDeleteOpen}
	icon={Trash2}
	title={t('media.library.delete_title', 'Delete media')}
	description={t('media.library.delete_confirm', 'Delete this media file? This cannot be undone.')}
	size="sm"
>
	{#snippet children(close)}
		{#if mediaDeleteError}
			<p class="mb-3 text-xs text-[var(--color-danger)]">{mediaDeleteError}</p>
		{/if}
		<div class="flex justify-end gap-2">
			<button
				type="button"
				class="rounded-full border border-[var(--color-border)] px-4 py-1.5 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				onclick={close}
			>{t('common.cancel', 'Cancel')}</button>
			<button
				type="button"
				class="inline-flex items-center gap-1.5 rounded-full bg-[var(--color-danger)] px-4 py-1.5 text-sm font-semibold text-white transition-opacity hover:opacity-90 disabled:opacity-50"
				disabled={mediaDeletePending}
				onclick={confirmMediaDelete}
			>
				{#if mediaDeletePending}<Loader2 size={14} class="animate-spin" />{/if}
				{t('media.library.delete', 'Delete')}
			</button>
		</div>
	{/snippet}
</Modal>


<!-- §87 — Japa Stage badge. Shown when the profile user has a public stage
set. Best-effort: data.japaStage is null when the feature flag is off, the
profile is private, or no stage is set. -->
{#if data.japaStage?.stage}
	<div class="mx-auto w-full max-w-3xl px-4 pt-3">
		<a
			href={`/japa-stage?stage=${data.japaStage.stage}`}
			class="inline-flex items-center gap-2 rounded-full border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm transition-colors hover:bg-[var(--color-surface-subtle)]"
		>
			<Compass class="h-4 w-4 text-[var(--color-primary-text)]" />
			<span class="font-medium text-[var(--color-text)]">
				{t(`japa_stage.${data.japaStage.stage}`, data.japaStage.stage)}
			</span>
			{#if data.japaStage.destination_space_name}
				<span class="text-[var(--color-text-subtle)]">
					{t('japa_stage.dest', 'Destination')}: {data.japaStage.destination_space_name}
				</span>
			{/if}
		</a>
	</div>
{/if}

<div class="sticky top-0 z-[15] mx-auto w-full max-w-3xl"><UrlTabs tabs={tabs} bind:value={activeTab} autoOverflow /></div>

<!-- isolate: content z-indexes (journey dots, badges, media buttons) must
     stay below the sticky tab bar — contain them in a stacking context. -->
<div class="isolate mx-auto w-full max-w-full" style="--page-gutter: 1rem">
	{#snippet toolbar(options: FilterOption[], count: number, sortable = false)}
		<!-- Search + filter are only useful past one default page of items.
		     A single-option filter dropdown (e.g. followers = "All users")
		     adds no value, so it renders only when a real choice exists. -->
		{#if count > 10}
			{@const items = toAutocompleteItems(options)}
		<div class="flex flex-wrap items-center justify-between gap-3 mb-4">
				<div class="flex flex-wrap items-center gap-2">
					{#if options.length > 1}
						<button
							type="button"
							onclick={() => (filtersModalOpen = true)}
							class="inline-flex shrink-0 items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
						>
							{t('common.filters', 'Filters')}
							{#if filterVal !== 'all'}
								<span class="ms-0.5 h-2 w-2 rounded-full bg-[var(--color-primary)]" aria-hidden="true"></span>
							{/if}
							<Filter size={16} />
						</button>
						<Modal bind:open={filtersModalOpen} title={t('common.filters', 'Filters')} icon={Filter} size="lg">
							{#snippet children()}
								<Autocomplete
									placeholder={t('profile.filter.label', 'Filter')}
									ariaLabel={t('profile.filter.label', 'Filter')}
									emptyMessage={t('profile.empty.no_results', 'No results')}
									fetcher={staticFilterFetcher(items)}
									initialFetcher={() => Promise.resolve(items)}
									selectedId={filterVal}
									selectedLabel={options.find((o) => o.value === filterVal)?.label}
									onSelect={(item) => {
										filterVal = item.id;
										currentPage = 1;
									}}
									onClear={() => {
										filterVal = 'all';
										currentPage = 1;
									}}
								/>
							{/snippet}
						</Modal>
					{/if}
					{#if sortable}
						<div class="w-full sm:w-40">
							<Autocomplete
								placeholder={t('profile.sort.label', 'Sort')}
								ariaLabel={t('profile.sort.label', 'Sort')}
								emptyMessage={t('profile.empty.no_results', 'No results')}
								fetcher={staticFilterFetcher(sortItems)}
								initialFetcher={() => Promise.resolve(sortItems)}
								selectedId={sortVal}
								selectedLabel={sortOptions.find((o) => o.value === sortVal)?.label}
								onSelect={(item) => {
									sortVal = item.id === 'oldest' ? 'oldest' : 'newest';
									currentPage = 1;
								}}
								onClear={() => {
									sortVal = 'newest';
									currentPage = 1;
								}}
							/>
						</div>
					{/if}
				</div>
				<div class="w-full sm:w-64">
					<SearchInput
						bind:value={q}
						onInput={() => {
							currentPage = 1;
						}}
						fetcher={() => Promise.resolve([])}
						placeholder={t('profile.search.placeholder', 'Search')}
						ariaLabel={t('profile.search.placeholder', 'Search')}
					/>
				</div>
			</div>
		{/if}
	{/snippet}

	{#snippet pager(v: PagerView)}
		{#if v.total > 10}
			<div class="mt-4 flex flex-wrap items-center justify-between gap-3">
				<div class="flex items-center gap-2">
					<div class="w-24 shrink-0">
						<Autocomplete
							placeholder={t('profile.pager.page_size', 'Per page')}
							emptyMessage={t('profile.empty.no_results', 'No results')}
							fetcher={staticFilterFetcher(pageSizeItems)}
							initialFetcher={() => Promise.resolve(pageSizeItems)}
							selectedId={String(pageSize)}
							selectedLabel={String(pageSize)}
							onSelect={(item) => {
								pageSize = Number(item.id);
								currentPage = 1;
							}}
							onClear={() => {
								pageSize = 10;
								currentPage = 1;
							}}
						/>
					</div>
					<span class="text-xs text-[var(--color-muted)]">
						{t('profile.pager.showing', 'Showing {start}–{end} of {total}')
							.replace('{start}', String((currentPage - 1) * pageSize + 1))
							.replace('{end}', String(Math.min(currentPage * pageSize, v.total)))
							.replace('{total}', String(v.total))}
					</span>
				</div>
				<PaginationControls page={currentPage} totalPages={v.totalPages} onPageChange={(p) => { currentPage = p; }} />
			</div>
		{/if}
	{/snippet}

	<div class="mx-auto w-full max-w-3xl p-4">
		{#if activeTab === 'posts'}
			{@render toolbar(postsFilterOptions, data.posts.length, true)}
			{#if data.posts.length === 0}
				<EmptyState icon={FileText} title={t('profile.posts_empty', 'No posts yet')} />
			{:else if postsView.total === 0}
				<EmptyState icon={FileText} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<div class="flex flex-col gap-3">
					{#each postsView.items as post (post.id)}
						<div class="group relative block">
							<FeedCard
								item={toFeedItem(post)}
								style="daily"
								layout="stream"
							/>
							{#if post.is_pinned}
								<span class="pointer-events-none absolute start-2 top-2 z-10 flex items-center gap-0.5 rounded-full bg-[var(--color-primary)]/10 px-2 py-0.5 text-[10px] font-medium text-[var(--color-primary-text)]">
									<Pin size={10} /> {t('profile.pinned', 'Pinned')}
								</span>
							{/if}
						</div>
					{/each}
				</div>
				{@render pager(postsView)}
			{/if}
		{:else if activeTab === 'overview'}
			<!-- Overview tab (mockup) — About Me, Japa Journey, Top Interests,
			     Recent Activity cards. -->
			<div class="flex flex-col gap-4">
				<!-- About Me — bio + public detail grid -->
				<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
					<div class="mb-3 flex items-center justify-between gap-2">
						<h2 class="flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
							<User size={15} class="text-[var(--color-primary-text)]" />
							{t('profile.about_me', 'About Me')}
						</h2>
						{#if isOwnProfile}
							<a href="/settings/profile" class="text-xs font-medium text-[var(--color-primary-text)] hover:underline">
								{t('profile.edit', 'Edit')}
							</a>
						{/if}
					</div>
					{#if user.bio}
						<p class="text-sm leading-relaxed text-[var(--color-text)]">{user.bio}</p>
					{:else}
						<p class="text-sm text-[var(--color-muted)]">{t('profile.no_about', 'No bio yet')}</p>
					{/if}
					{#if user.website_url}
						<a
							href={user.website_url}
							target="_blank"
							rel="noopener noreferrer nofollow"
							class="mt-1 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline"
						>
							<Globe size={13} /> {user.website_url.replace(/^https?:\/\//, '')}
						</a>
					{/if}
					<div class="mt-4 grid grid-cols-2 gap-x-4 gap-y-3 border-t border-[var(--color-border)] pt-4 sm:grid-cols-4">
						{#each aboutDetails as d (d.label)}
							{@const Icon = d.icon}
							<div>
								<span class="flex items-center gap-1 text-xs text-[var(--color-muted)]">
									<Icon size={12} /> {d.label}
								</span>
								<span class="mt-0.5 block truncate text-sm font-medium text-[var(--color-text)]" title={d.value}>
									{d.value}
								</span>
							</div>
						{/each}
					</div>
				</section>

				<!-- My Japa Journey — §87 milestone timeline; only when the member
				     has published a public stage. -->
				{#if data.japaStage?.stage}
					<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<div class="mb-4 flex items-center justify-between gap-2">
							<h2 class="flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
								<Plane size={15} class="text-[var(--color-primary-text)]" />
								{isOwnProfile ? t('profile.journey.title', 'My Japa Journey') : t('profile.journey.label', 'Japa Journey')}
							</h2>
							<a href="/japa-stage" class="text-xs font-medium text-[var(--color-primary-text)] hover:underline">
								{t('profile.view_all', 'View all')}
							</a>
						</div>
						<JourneyTimeline japaStage={data.japaStage} />
					</section>
				{/if}

				<!-- Top Interests — followed tags -->
				{#if interests.length > 0}
					<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<div class="mb-3 flex items-center justify-between gap-2">
							<h2 class="flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
								<Tag size={15} class="text-[var(--color-primary-text)]" />
								{t('profile.interests', 'Top Interests')}
							</h2>
							{#if isOwnProfile}
								<a href="/tags?sort=popular" class="text-xs font-medium text-[var(--color-primary-text)] hover:underline">
									{t('profile.edit_interests', 'Edit Interests')}
								</a>
							{/if}
						</div>
						<div class="flex flex-wrap gap-2">
							{#each interests as interest, i (interest.label)}
								<a
									href={interest.href}
									class="inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-xs font-medium transition-opacity hover:opacity-80 {chipColor(i)}"
								>
									<Tag size={11} /> {interest.label}
								</a>
							{/each}
						</div>
					</section>
				{/if}

				<!-- Earned Badges (gamification v2) — rarity-accented chips linking
				     to the badges tab (or /badges on own profile). -->
				{#if data.badges && data.badges.length > 0}
					<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<div class="mb-3 flex items-center justify-between gap-2">
							<h2 class="flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
								<Award size={15} class="text-[var(--color-primary-text)]" />
								{t('profile.earned_badges', 'Earned Badges')}
							</h2>
							<button
								onclick={() => activeTab = 'badges'}
								class="text-xs font-semibold text-[var(--color-primary-text)] hover:underline"
							>
								{t('profile.view_all', 'View all')} ({data.badges.length})
							</button>
						</div>
						<div class="flex flex-wrap gap-2">
							{#each data.badges.slice(0, 8) as badge (badge.id)}
								{@const c = badgeAccent(badge)}
								<span
									class="inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium"
									style="border-color: color-mix(in srgb, {c} 40%, var(--color-border)); color: {c}; background: color-mix(in srgb, {c} 8%, transparent)"
									title={badge.description}
								>
									{#if badge.icon_url}
										<img src={remoteImageUrl(badge.icon_url)} alt="" class="h-4 w-4 object-contain" />
									{:else}
										<Award size={11} />
									{/if}
									{badge.name}
								</span>
							{/each}
							{#if data.badges.length > 8}
								<button
									onclick={() => activeTab = 'badges'}
									class="inline-flex items-center rounded-full border border-[var(--color-border)] px-2.5 py-1 text-xs font-medium text-[var(--color-muted)] hover:bg-[var(--color-surface-subtle)]"
								>+{data.badges.length - 8}</button>
							{/if}
						</div>
					</section>
				{/if}

				<!-- Recent Activity — merged posts/replies/likes (+ owner Saved) -->
				<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
					<div class="mb-3 flex items-center justify-between gap-2">
						<h2 class="flex items-center gap-1.5 text-sm font-semibold text-[var(--color-text)]">
							<Activity size={15} class="text-[var(--color-primary-text)]" />
							{t('profile.recent_activity', 'Recent Activity')}
						</h2>
					</div>
					{#if recentActivity.length === 0}
						<p class="py-4 text-center text-sm text-[var(--color-muted)]">{t('profile.activity_empty', 'No activity yet')}</p>
					{:else}
						<ul class="space-y-3">
							{#each recentActivity as item (`${item.kind}-${item.href}-${item.when}`)}
								{@const Icon = activityIcons[item.kind]}
								<li class="flex items-start gap-3">
									<span class="mt-0.5 grid h-8 w-8 shrink-0 place-items-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
										<Icon size={14} />
									</span>
									<div class="min-w-0 flex-1">
										<p class="text-sm text-[var(--color-text)]">
											{activityLabel(item)}
											<a href={item.href} class="font-medium hover:text-[var(--color-primary-text)] hover:underline">{item.title}</a>
										</p>
									</div>
									<span class="shrink-0 text-xs text-[var(--color-muted)]"><RelativeTime iso={item.when} /></span>
								</li>
							{/each}
						</ul>
					{/if}
				</section>
			</div>
		{:else if activeTab === 'replies'}
			{@render toolbar(repliesFilterOptions, data.replies.length, true)}
			{#if data.replies.length === 0}
				<EmptyState icon={MessageSquare} title={t('profile.replies_empty', 'No replies yet')} />
			{:else if repliesView.total === 0}
				<EmptyState icon={MessageSquare} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<ul class="space-y-2">
					{#each repliesView.items as reply (reply.id)}
						<li class="rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<p class="text-sm text-[var(--color-text)]">{tiptapExcerpt(reply.body)}</p>
							<a href="/content/{reply.content_slug}" class="mt-2 block text-xs text-[var(--color-primary-text)] hover:underline">
								{t('profile.in_reply_to', 'In reply to')}: {reply.content_title}
							</a>
						</li>
					{/each}
				</ul>
				{@render pager(repliesView)}
			{/if}
		{:else if activeTab === 'media'}
			{@render toolbar(mediaFilterOptions, (mediaItems ?? []).length, true)}
			{#if mediaItems === null}
				<p class="px-4 py-8 text-center text-sm text-[var(--color-muted)]">{t('common.loading', 'Loading…')}</p>
			{:else if mediaItems.length === 0}
				<EmptyState icon={Image} title={t('profile.media_empty', 'No media yet')} />
			{:else if mediaView.total === 0}
				<EmptyState icon={Image} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<div class="grid grid-cols-2 gap-2 sm:grid-cols-3">
					{#each mediaView.items as item (item.id)}
						<div class="group relative aspect-square overflow-hidden rounded-[var(--radius)] border border-[var(--color-border)]">
							<button
								type="button"
								class="block h-full w-full cursor-zoom-in"
								onclick={() => openLightbox(mediaView.filtered, mediaView.filtered.indexOf(item))}
							>
								<img src={remoteImageUrl(item.url)} alt={item.alt_text ?? ''} class="h-full w-full object-cover" loading="lazy" />
							</button>
							{#if isOwnProfile}
								<button
									type="button"
									class="absolute end-1.5 top-1.5 z-10 grid h-7 w-7 place-items-center rounded-full bg-black/55 text-white opacity-0 transition-opacity hover:bg-[var(--color-danger)] focus-visible:opacity-100 group-hover:opacity-100"
									onclick={() => requestMediaDelete(item)}
									aria-label={t('media.library.delete', 'Delete')}
								>
									<Trash2 size={13} />
								</button>
							{/if}
						</div>
					{/each}
				</div>
				{@render pager(mediaView)}
			{/if}
		{:else if activeTab === 'videos'}
			<!-- §106 video — Videos tab. Synthetic channels surface their banner
			and location metadata above the grid when present. -->
			{#if user.is_synthetic && (user.banner_url || user.location)}
				<div class="mb-4 overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
					{#if user.banner_url}
						<div class="h-28 overflow-hidden sm:h-36">
							<img src={remoteImageUrl(user.banner_url)} alt="" class="h-full w-full object-cover" loading="lazy" />
						</div>
					{/if}
					<div class="flex flex-wrap items-center gap-3 p-3 text-sm text-[var(--color-muted)]">
						{#if user.synthetic_source}
							<span class="inline-flex items-center gap-1 rounded border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wide text-[var(--color-text-subtle)]">
								<Video size={12} /> {user.synthetic_source}
							</span>
						{/if}
						{#if user.location}
							<span class="inline-flex items-center gap-1"><MapPin size={14} /> {user.location}</span>
						{/if}
					</div>
				</div>
			{/if}
			{#if user.is_synthetic && isAuthenticated && !isOwnProfile}
				<!-- §106 — imported channels can be claimed or reported by their
				real owner. This is the only entry point to /u/[username]/claim. -->
				<a
					href="/u/{user.username}/claim"
					class="mb-4 inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-muted)] transition-colors hover:text-[var(--color-text)] hover:border-[var(--color-border-strong)]"
				>
					<Flag size={14} />
					{t('profile.claim_channel', 'Is this your channel? Claim or report it')}
				</a>
			{/if}
			{#if data.videos.length === 0 && videoPosts.length === 0}
				<EmptyState icon={Video} title={t('profile.videos_empty', 'No videos yet')} />
			{:else}
				{#if data.videos.length > 0}
					{@render toolbar(videosFilterOptions, data.videos.length, true)}
					{#if videosView.total === 0}
						<EmptyState icon={Video} title={t('profile.empty.no_results', 'No results')} />
					{:else}
						<VideoGrid videos={videosView.items} isChannel={user.is_synthetic ?? false} />
						{@render pager(videosView)}
					{/if}
				{/if}

				<!-- §106 video — real users' own video content posts (content_type='video')
				     are also listed on the Videos tab. They link to /video/{slug}. -->
				{#if videoPosts.length > 0}
					{#if data.videos.length > 0}
						<h2 class="mb-3 mt-6 text-sm font-semibold text-[var(--color-text)]">
							{t('profile.video_posts', 'Video posts')}
						</h2>
					{/if}
					<div class="flex flex-col gap-3">
						{#each videoPosts as post (post.id)}
							<FeedCard
								item={toFeedItem(post)}
								style="daily"
								layout="stream"
							/>
						{/each}
					</div>
				{/if}
			{/if}
		{:else if activeTab === 'likes'}
			{@render toolbar(likesFilterOptions, data.likes.length, true)}
			{#if data.likes.length === 0}
				<EmptyState icon={Heart} title={t('profile.likes_empty', 'No liked posts yet')} />
			{:else if likesView.total === 0}
				<EmptyState icon={Heart} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<ul class="space-y-2">
					{#each likesView.items as item (item.id)}
						<li>
							<a href="/content/{item.slug}" class="block rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3 transition-colors hover:bg-[var(--color-surface-subtle)]">
								<span class="text-xs text-[var(--color-muted)]">{item.content_type}</span>
								<h3 class="mt-1 text-sm font-medium text-[var(--color-text)]">{item.title}</h3>
								{#if item.excerpt}
									<p class="mt-1 line-clamp-2 text-xs text-[var(--color-muted)]">{item.excerpt}</p>
								{/if}
								<div class="mt-1.5 flex items-center gap-2 text-xs text-[var(--color-muted)]">
									{#if item.author_name}<span class="flex items-center gap-1"><span class="truncate">{item.author_name}</span><VerifiedBadge verified={item.author_verified} type={item.author_verification_type} size={12} /></span>{/if}
									<span>· {item.view_count} views</span>
								</div>
							</a>
						</li>
					{/each}
				</ul>
				{@render pager(likesView)}
			{/if}
		{:else if activeTab === 'spaces'}
			{@render toolbar(spacesFilterOptions, data.spaces.length, false)}
			{#if data.spaces.length === 0}
				<EmptyState icon={Users} title={t('profile.spaces_empty', 'No spaces yet')} />
			{:else if spacesView.total === 0}
				<EmptyState icon={Users} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<ul class="grid grid-cols-1 gap-2 sm:grid-cols-2">
					{#each spacesView.items as space (space.id)}
						<li>
							<a
								href={`/spaces/${space.slug}`}
								class="flex items-center gap-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3 transition-colors hover:bg-[var(--color-surface-subtle)]"
							>
								<span class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-sm font-medium text-[var(--color-text-subtle)]">{space.name.charAt(0).toUpperCase()}</span>
								<span class="min-w-0 flex-1">
									<span class="block truncate text-sm font-medium text-[var(--color-text)]">{space.name}</span>
									{#if space.role}
										<span class="block text-xs capitalize text-[var(--color-muted)]">{space.role}</span>
									{/if}
								</span>
							</a>
						</li>
					{/each}
				</ul>
				{@render pager(spacesView)}
			{/if}
		{:else if activeTab === 'followers' || activeTab === 'following'}
			{@const isFollowers = activeTab === 'followers'}
			{@const list = isFollowers ? data.followers : data.following}
			{@const tabView = isFollowers ? followersView : followingView}
			{@const emptyTitle = isFollowers ? t('profile.followers_empty', 'No followers yet') : t('profile.following_empty', 'Not following anyone yet')}
			{@render toolbar(isFollowers ? followersFilterOptions : followingFilterOptions, list.length, true)}
			{#if list.length === 0}
				<EmptyState icon={Users} title={emptyTitle} />
			{:else if tabView.total === 0}
				<EmptyState icon={Users} title={t('profile.empty.no_results', 'No results')} />
			{:else}
				<ul class="grid grid-cols-1 gap-2 sm:grid-cols-2">
					{#each tabView.items as u (u.id)}
						{@const et = u.entity_type ?? 'user'}
						{@const followType = et as FollowableType}
						{@const href =
							et === 'space' ? `/spaces/${u.username}` :
							et === 'tag' ? `/tags/${u.username}` :
							et === 'organization' ? `/org/${u.username}` :
							et === 'source' ? `/sources/${u.username}` :
							`/u/${u.username}`}
						{@const handle =
							et === 'user' ? `@${u.username}` :
							et === 'space' ? t('profile.type.space', 'Space') :
							et === 'tag' ? t('profile.type.tag', 'Tag') :
							et === 'organization' ? t('profile.type.organization', 'Organization') :
							et === 'source' ? t('profile.type.source', 'Source') :
							t('profile.type.user', 'User')}
						<li class="flex items-center gap-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3">
							<a href={href} class="flex min-w-0 flex-1 items-center gap-3">
								{#if u.avatar_url}
									<img src={remoteImageUrl(u.avatar_url)} alt={u.display_name ?? u.username} class="h-10 w-10 rounded-full object-cover" />
								{:else}
									<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-sm font-medium text-[var(--color-text-subtle)]">
										{(u.display_name?.charAt(0) ?? u.username?.charAt(0) ?? '?').toUpperCase()}
									</span>
								{/if}
								<span class="min-w-0 flex-1">
									<span class="flex items-center gap-1 truncate text-sm font-medium text-[var(--color-text)]"><span class="truncate">{u.display_name ?? u.username}</span>{#if et === 'user'}<VerifiedBadge verified={u.verified} type={u.verification_type} size={14} />{/if}</span>
									<span class="block text-xs text-[var(--color-muted)]">{handle}</span>
								</span>
							</a>
							{#if !isOwnProfile && u.id !== currentUser?.id && isAuthenticated}
								<FollowButton entityType={followType} entityId={u.id} entitySlug={u.username} initiallyFollowing={u.is_following ?? false} />
							{/if}
						</li>
					{/each}
				</ul>
				{@render pager(tabView)}
			{/if}
		{:else if activeTab === 'badges'}
			<!-- Phase 34.03 — Badges tab (Section 64, ADR-080). Earned badges
			are public; unearned badges with "how to earn" hints are shown only
			on the own profile (data.allBadges is owner-only). -->
			{#if isOwnProfile}
				<div class="mb-3 flex justify-end">
					<a
						href="/badges"
						class="inline-flex items-center gap-1 text-xs font-semibold text-[var(--color-primary-text)] hover:underline"
					>
						<Award size={12} /> {t('profile.view_badge_collection', 'View badge collection')}
					</a>
				</div>
			{/if}
			{#if data.badges && data.badges.length > 0 || unearnedBadges.length > 0}
				<div class="space-y-4">
					{#if data.badges && data.badges.length > 0}
						<div>
							<h3 class="mb-2 flex items-center gap-1.5 text-xs font-medium uppercase tracking-wide text-[var(--color-muted)]">
								<Award size={12} /> {t('profile.earned', 'Earned')}
							</h3>
							<div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
								{#each data.badges as badge (badge.id)}
									<div
										class="flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2.5 py-2"
										title={badge.description}
									>
										<span
											class="grid h-7 w-7 shrink-0 place-items-center overflow-hidden rounded-full"
											style="background: color-mix(in srgb, {badgeAccent(badge)} 14%, transparent); color: {badgeAccent(badge)}"
										>
											{#if badge.icon_url}
												<img src={remoteImageUrl(badge.icon_url)} alt="" class="h-3/4 w-3/4 object-contain" />
											{:else}
												<Award size={14} />
											{/if}
										</span>
										<span class="min-w-0 flex-1">
											<span class="block truncate text-xs font-medium" style="color: {badgeAccent(badge)}">{badge.name}</span>
											<span class="block text-[10px] text-[var(--color-muted)]">
												{t('profile.earned', 'Earned')} {new Date(badge.awarded_at).toLocaleDateString(i18n.locale, { year: 'numeric', month: 'short' })}
											</span>
										</span>
									</div>
								{/each}
							</div>
						</div>
					{/if}
					{#each badgeGroups as cat (cat.category)}
						<div>
							<h3 class="mb-2 flex items-center justify-between text-xs font-medium tracking-wide uppercase text-[var(--color-muted)]">
								<span class="flex items-center gap-1.5">
									<Award size={12} /> {badgeCategoryLabel(cat.category)}
								</span>
								<span class="normal-case">{cat.locked.length}</span>
							</h3>
							<div class="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
								{#each cat.locked as badge (badge.id)}
									<div
										class="flex items-center gap-2 rounded-[var(--radius)] border border-dashed border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-2.5 py-2 opacity-70"
										title={t('profile.how_to_earn', 'How to earn') + ': ' + badge.description}
									>
										<span class="grid h-7 w-7 shrink-0 place-items-center overflow-hidden rounded-full bg-[var(--color-surface)] text-[var(--color-muted)]">
											{#if badge.icon_url}
												<img src={remoteImageUrl(badge.icon_url)} alt="" class="h-3/4 w-3/4 object-contain opacity-50 grayscale" />
											{:else}
												<Award size={14} />
											{/if}
										</span>
										<span class="min-w-0 flex-1">
											<span class="block truncate text-xs font-medium text-[var(--color-muted)]">{badge.name}</span>
											<span class="block text-[10px] text-[var(--color-muted)]">{t('profile.locked', 'Locked')}</span>
										</span>
									</div>
								{/each}
							</div>
						</div>
					{/each}
				</div>
			{:else}
				<EmptyState
					icon={Award}
					title={t('profile.badges', 'Badges')}
					body={isOwnProfile ? t('profile.no_badges_own', 'Start engaging to earn your first badge — explore, learn, and connect.') : t('profile.no_badges', 'No badges yet')}
					action={isOwnProfile ? { label: t('profile.view_badge_collection', 'View badge collection'), href: '/badges' } : undefined}
				/>
			{/if}
		{:else if activeTab === 'analytics'}
			<!-- Phase 11.07 — Analytics tab with LayerChart visualizations (ADR-059) -->
			{#if analytics}
				<div class="profile-analytics space-y-4">
					<!-- Follower growth — LineChart (ADR-059) -->
					<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<h3 class="mb-3 flex items-center gap-1.5 text-sm font-medium text-[var(--color-text)]">
							<BarChart3 size={14} /> {t('dashboard.analytics.follower_growth', 'Follower growth')}
						</h3>
						{#if followerSeries.length > 0}
							<div class="h-56">
								<LineChart
									data={followerSeries}
									x="x"
									y="y"
									props={{
										line: { class: 'stroke-[var(--chart-2,var(--color-primary))]' },
										area: { class: 'fill-[var(--chart-2,var(--color-primary))]/10' }
									}}
								/>
							</div>
							<p class="mt-2 text-xs text-[var(--color-muted)]">
								{t('dashboard.analytics.last_30_days', 'Last 30 days')} ·
								{followerSeries.reduce((sum, d) => sum + d.y, 0)}
								{t('dashboard.analytics.new_followers', 'new followers')}
							</p>
						{:else}
							<p class="py-8 text-center text-sm text-[var(--color-muted)]">
								{t('dashboard.analytics.no_growth_data', 'No follower growth data yet.')}
							</p>
						{/if}
					</div>

					<!-- Top posts — vertical BarChart (ADR-059) -->
					<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<h3 class="mb-3 flex items-center gap-1.5 text-sm font-medium text-[var(--color-text)]">
							<FileText size={14} /> {t('dashboard.analytics.top_posts', 'Top posts')}
						</h3>
						{#if topPostsSeries.length > 0}
							<div class="h-64">
								<Chart
									data={topPostsSeries}
									x="x"
									y="y"
									bandPadding={0.3}
									padding={{ left: 48 }}
									axis="y"
									grid
									rule
									tooltipContext={{ mode: 'band' }}
									props={{ yAxis: { ticks: 4 } }}
								>
									{#snippet tooltip({ context })}
										{@const d = context.tooltip.data as { title: string; y: number } | null}
										{#if d}
											<Tooltip.Root>
												<Tooltip.Header value={d.title} />
												<Tooltip.List>
													<Tooltip.Item
														label={t('profile.views', 'views')}
														value={d.y}
														color="var(--chart-1, var(--color-primary))"
													/>
												</Tooltip.List>
											</Tooltip.Root>
										{/if}
									{/snippet}
									{#snippet marks()}
										<Bars
											fill="var(--chart-1, var(--color-primary))"
											stroke="var(--color-surface)"
											strokeWidth={1}
											radius={4}
										/>
									{/snippet}
								</Chart>
							</div>
							<div class="mt-2 space-y-1 text-xs text-[var(--color-muted)]">
								{#each topPostsSeries as point (point.id)}
									<div class="flex items-center justify-between">
										{#if point.href}
											<a href={point.href} title={point.title} class="truncate hover:text-[var(--color-primary-text)] hover:underline">{point.label}</a>
										{:else}
											<span class="truncate" title={point.title}>{point.label}</span>
										{/if}
										<span class="shrink-0 ps-2">{formatMetric(point.y)} {t('profile.views', 'views')}</span>
									</div>
								{/each}
							</div>
						{:else}
							<p class="py-8 text-center text-sm text-[var(--color-muted)]">
								{t('dashboard.analytics.no_content', 'No published content yet.')}
							</p>
						{/if}
					</div>

					<!-- Stat cards — summary metrics -->
					<div class="grid grid-cols-2 gap-3 sm:grid-cols-3">
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<BarChart3 size={14} /> {t('profile.analytics.views', 'Total views')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_views ?? 0)}</p>
						</div>
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<Heart size={14} /> {t('profile.analytics.likes', 'Total likes')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_likes ?? 0)}</p>
						</div>
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<FileText size={14} /> {t('profile.analytics.posts', 'Total posts')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_posts ?? 0)}</p>
						</div>
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<Users size={14} /> {t('profile.analytics.followers', 'Followers')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_followers ?? 0)}</p>
						</div>
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<Users size={14} /> {t('profile.analytics.following', 'Following')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_following ?? 0)}</p>
						</div>
						<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
							<div class="flex items-center gap-2 text-xs text-[var(--color-muted)]">
								<FileText size={14} /> {t('profile.analytics.shares', 'Total shares')}
							</div>
							<p class="mt-1 text-lg font-semibold text-[var(--color-text)]">{formatMetric(analytics.total_shares ?? 0)}</p>
						</div>
					</div>
				</div>
			{:else}
				<EmptyState icon={BarChart3} title={t('profile.analytics.unavailable', 'Analytics unavailable')} />
			{/if}
		{/if}
	</div>
</div>

<style>
	/* LayerChart defaults axis labels to a --color-surface-100 halo stroke;
	   that var is not set in this app so the light-dark() fallback paints a
	   light halo around light text (labels look bold/blobby). Same override
	   as hub/dashboard AnalyticsView. */
	.profile-analytics :global(.lc-axis-tick-label),
	.profile-analytics :global(.lc-axis-label) {
		font-size: 12px;
		font-weight: 500;
		fill: var(--color-text);
		stroke: none;
	}
</style>
