<script module lang="ts">
	import { api as moduleApi } from '#lib/api/client.js';
	type ApiGetResult<T> = Awaited<ReturnType<typeof moduleApi.get<T>>>;
	// Deduplicate identical in-flight GETs across widget instances — two
	// widgets of the same type resolving to the same URL share one request.
	const inflightGets = new Map<string, Promise<ApiGetResult<unknown>>>();
	function dedupedGet<T>(url: string): Promise<ApiGetResult<T>> {
		const hit = inflightGets.get(url);
		if (hit) return hit as Promise<ApiGetResult<T>>;
		const p = moduleApi.get<T>(url);
		inflightGets.set(url, p as Promise<ApiGetResult<unknown>>);
		void p.finally(() => inflightGets.delete(url));
		return p;
	}
</script>

<script lang="ts">
	// Ref: Section 59 (Sidebar Management System), ADR-066.
	// Renders a single sidebar widget based on its widget_type. Each widget type
	// maps to a specific UI component. Widget props configure behavior (limit,
	// title, slot, format, etc.). Data-fetching widgets (trending_tags,
	// suggested_spaces) receive their data from the parent RightSidebar via
	// props, since the data is already fetched SSR in +layout.server.ts.

	import { Sun, Moon, Languages, Check, Bell, Mail, Share2, Calendar, Trophy, Hash, Star, Bookmark, BarChart3, MousePointerClick, UserCircle, FolderTree, MessageSquare, PlayCircle, GraduationCap, BookOpen, AtSign, Globe, Link, Rss, Users, TrendingUp, Activity, Newspaper, Sparkles, Compass, Puzzle, Target, TriangleAlert } from 'lucide-svelte';
	import { theme } from '#lib/stores/theme.svelte.js';
	import { t, i18n } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { trackNextAction, dismissNextAction, getNextActions, claimNextAction, releaseNextAction, isNextActionClaimed, markNextActionPending, nextActionsViewer, nextActionsSurface } from '#lib/api/nextActions.js';
	import { page } from '$app/state';
	import { Menu, MenuItem } from '#lib/components/ui/index.js';
	import VerifiedBadge from '#lib/components/ui/VerifiedBadge.svelte';
	import { untrack } from 'svelte';
	import SearchLauncher from './SearchLauncher.svelte';
	// Self-import enables configured_widget delegation: a sidebar-typed
	// widget_configuration re-renders this component with its native
	// widget_type and the echoed config as props.
	import SidebarWidgetRenderer from './SidebarWidgetRenderer.svelte';
	import UserDropdown from './UserDropdown.svelte';
	import NotificationCentre from './NotificationCentre.svelte';
	import { AdSlot } from '#lib/components/ui/index.js';
	import ProgressRing from '#lib/components/shell/ProgressRing.svelte';
	import { sanitizeSidebarHtml, safeHref } from '#lib/utils/safeHtml.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { routeFeatureGateVisible } from './routeFeatureFlags';
	import { railGate } from './railVisibility.svelte';
	import { contentHref } from '#lib/utils/contentLink.js';
	import { academyUrl } from '#lib/appOrigins.js';
	import type { SessionUser, TrendingTag, SpaceSuggestion, AcademyEnrollment, CatalogTrack } from '#lib/types/index.js';

	interface SidebarWidget {
		id: string;
		widget_type: string;
		label: string;
		props: Record<string, unknown>;
		sort_order: number;
	}

	interface Props {
		widget: SidebarWidget;
		user: SessionUser | null;
		trendingTags?: TrendingTag[];
		suggestedSpaces?: SpaceSuggestion[];
		enabledLanguages?: string;
		isDashboard?: boolean;
		/** §09 Product Tour: true only for the first search-typed widget in
		 *  DOM order (set by RightSidebar) — keeps a single search data-tour
		 *  target even when multiple search widgets exist. */
		searchTourTarget?: boolean;
	}

	let {
		widget,
		user,
		trendingTags = [],
		suggestedSpaces = [],
		enabledLanguages = 'en,fr',
		isDashboard = false,
		searchTourTarget = false
	}: Props = $props();

	const widgetProps = $derived(widget.props ?? {});
	// The widget form may store limit as a JSON string — coerce so a numeric
	// string still applies instead of silently falling back to 8.
	const limitNum = $derived(Number(widgetProps.limit));
	const limit = $derived(Number.isFinite(limitNum) && limitNum > 0 ? Math.floor(limitNum) : 8);
	const title = $derived(typeof widgetProps.title === 'string' ? widgetProps.title : '');
	// Canonical slot name per §25/migration 000815 — 'sidebar_top' never
	// existed in ad_slot_types, so widgets without a slot prop must fall
	// back to 'sidebar' to actually serve.
	const adSlot = $derived(typeof widgetProps.slot === 'string' ? widgetProps.slot : 'sidebar');
	// §25: the sidebar_sticky slot (or an explicit `sticky: true` prop) keeps
	// the ad visible while the widget column scrolls.
	const adSticky = $derived(adSlot === 'sidebar_sticky' || widgetProps.sticky === true);
	const adFormat = $derived(
		(typeof widgetProps.format === 'string' && ['square', 'banner', 'inline'].includes(widgetProps.format))
			? widgetProps.format as 'square' | 'banner' | 'inline'
			: 'square' as const
	);

	// Site-enabled locales (from the layout prop). The language_toggle widget's
	// `languages` prop restricts the offered locales to a subset of this list —
	// empty means all enabled languages.
	const siteLanguages = $derived(
		enabledLanguages.split(',').map((l) => l.trim()).filter(Boolean)
	);
	const configuredLanguages = $derived(
		(typeof widgetProps.languages === 'string' ? widgetProps.languages : '')
			.split(',').map((l) => l.trim()).filter(Boolean)
	);
	const langList = $derived(
		configuredLanguages.length > 0
			? siteLanguages.filter((l) => configuredLanguages.includes(l))
			: siteLanguages
	);
	const showLanguageToggle = $derived(langList.length > 1);

	// Default language from site settings (for unprefixed URL generation).
	// Ref: §18 — English unprefixed at root, other languages prefixed.
	const defaultLanguage = $derived(
		(page.data?.siteSettings?.['i18n.default_language'] as string | undefined) ?? 'en'
	);

	// Locale-stripped path segments for context detection. Main's `reroute`
	// hook (hooks.ts) maps /fr/... onto the unprefixed route tree but leaves
	// the prefix in page.url.pathname, so path-based widget context must strip
	// a leading enabled-locale segment itself.
	const pagePathParts = $derived.by(() => {
		const parts = page.url.pathname.split('/').filter(Boolean);
		return parts.length > 0 && siteLanguages.includes(parts[0]) ? parts.slice(1) : parts;
	});

	// Resolve locale codes to display names via Intl.DisplayNames (platform
	// API, not app data — Rule 16 safe). Falls back to the code itself.
	// Localize in the ACTIVE app locale — `undefined` would resolve the
	// runtime's default locale, so SSR (server locale) and hydration
	// (browser locale) can produce different labels → hydration mismatch.
	let displayNames: Intl.DisplayNames | null = null;
	let displayNamesLocale = '';
	function localeLabel(code: string): string {
		// Recreate when the active locale changes so labels follow a live
		// locale switch instead of the locale captured at component init.
		if (displayNamesLocale !== i18n.locale) {
			displayNamesLocale = i18n.locale;
			try { displayNames = new Intl.DisplayNames([i18n.locale], { type: 'language' }); }
			catch { displayNames = null; }
		}
		return displayNames?.of(code) ?? code;
	}

	// Build the switch URL for a given language: unprefixed for the default
	// language, prefixed for all others. Ref: §18. Strip an existing locale
	// prefix first — on prefixed URLs page.url.pathname can retain the prefix,
	// which would otherwise produce /fr/fr/... double-prefixed links.
	function localeHref(lang: string): string {
		let path = currentPath || '';
		const firstSeg = path.split('/')[0];
		if (siteLanguages.includes(firstSeg)) path = path.slice(firstSeg.length).replace(/^\//, '');
		return lang === defaultLanguage ? `/${path}` : `/${lang}${path ? `/${path}` : ''}`;
	}

	// Switch locale: persist the choice in the jc_locale cookie AND navigate
	// to the locale-prefixed URL. The cookie write is required — the hooks
	// fall back to the cookie when the URL has no prefix, so without it,
	// switching to the default language keeps rendering the previous locale.
	function switchLanguage(lang: string) {
		document.cookie = `jc_locale=${lang}; path=/; max-age=${60 * 60 * 24 * 365}; samesite=lax`;
		window.location.href = localeHref(lang);
	}

	// SSR-safe current path for locale-switch links. Uses $app/state's page
	// store (available during SSR) instead of window.location to avoid
	// hydration mismatches (Guide §16).
	const currentPath = $derived(page.url.pathname.replace(/^\//, ''));

	// academyUrl throws when the cross-app origin env vars are unset — a
	// throwing href expression would crash the whole renderer, so all
	// learning-widget links go through this guard (returns '' → the
	// template falls back to '#').
	function safeAcademyUrl(path: string): string {
		try { return academyUrl(path); } catch { return ''; }
	}

	// lucide icon lookup for admin-configured icon names (metric_card.icon,
	// social_links.platform). Unknown names fall back to a neutral icon so a
	// typo in the admin panel never crashes the renderer.
	const iconByName: Record<string, typeof BarChart3> = {
		'bar-chart-3': BarChart3, bar_chart_3: BarChart3, barchart3: BarChart3,
		users: Users, 'trending-up': TrendingUp, trending_up: TrendingUp,
		activity: Activity, globe: Globe, star: Star, trophy: Trophy,
		calendar: Calendar, 'message-square': MessageSquare, message_square: MessageSquare,
		'book-open': BookOpen, book_open: BookOpen, bookmark: Bookmark, bell: Bell, mail: Mail,
		hash: Hash,
	};
	// lucide 1.x removed brand icons — map platforms to generic icons:
	// social handles → AtSign, web/blog → Globe, email → Mail, feeds → Rss.
	const socialIconByPlatform: Record<string, typeof Share2> = {
		website: Globe, web: Globe, blog: Globe, url: Globe,
		email: Mail, mail: Mail, newsletter: Mail,
		rss: Rss, feed: Rss,
		twitter: AtSign, x: AtSign, instagram: AtSign, facebook: AtSign,
		youtube: AtSign, github: AtSign, linkedin: AtSign, tiktok: AtSign,
		mastodon: AtSign, threads: AtSign, bluesky: AtSign,
		link: Link,
	};

	// --- Client-side data fetching for data-driven widgets (Rule 16: API-only) ---
	// Each fetchable widget type has its own $state + $effect. Widgets without a
	// backend endpoint render an empty state instead of a permanent "Loading…".

	// Rail context: set when this renderer lives inside RightSidebar/LeftRail
	// (display:none below 1280px); undefined for in-page renderers.
	const gate = railGate();

	interface FeaturedPost { id: string; title: string; slug: string; content_type?: string; }
	interface SpaceItem { id: string; name: string; slug: string; member_count: number; }
	interface SpaceTypeItem { id: string; name: string; slug: string; icon?: string | null; }
	interface RecentContentItem {
		id: string;
		title: string;
		slug: string;
		content_type: string;
		author_username?: string;
		author_display_name?: string | null;
		author_avatar_url?: string | null;
	}
	interface BookmarkFolderItem { id: string; name: string; bookmark_count?: number; }
	interface LeaderboardUser { id: string; username: string; display_name?: string; avatar_url?: string; score: number; }
	interface EventItem { id: string; title: string; starts_at?: string; url?: string; status?: string; timezone?: string; }
	// GET /tags item — a subset of TagDetail; the tag_cloud widget only needs
	// id/name/slug for its links.
	interface PopularTagItem { id: string; name: string; slug: string; follower_count?: number; }

	let featuredPosts = $state<FeaturedPost[]>([]);
	let spaces = $state<SpaceItem[]>([]);
	let recentContent = $state<RecentContentItem[]>([]);
	let suggestedContent = $state<RecentContentItem[]>([]);
	let nextActions = $state<import('#lib/types/index.js').NextAction[]>([]);
	let bookmarkFolders = $state<BookmarkFolderItem[]>([]);
	// Match the dashboard bookmarks page: empty folders stay hidden — a
	// folder only surfaces here once it holds at least one bookmark.
	const nonEmptyBookmarkFolders = $derived(
		bookmarkFolders.filter((f) => (f.bookmark_count ?? 0) > 0)
	);
	let academy_enrollments = $state<AcademyEnrollment[]>([]);
	let leaderboard = $state<LeaderboardUser[]>([]);
	let events = $state<EventItem[]>([]);
	let spaceTypes = $state<SpaceTypeItem[]>([]);
	let popularTags = $state<PopularTagItem[]>([]);
	// Last URL for which the context widgets resolved, so they recompute on
	// client navigation without depending on this state directly. Includes the
	// query string — upcoming_events reads ?dest= from search params.
	let resolvedForUrl = $state(page.url.pathname + page.url.search);
	// Last props fingerprint the widget's fetch resolved against — sees admin
	// config edits that arrive with the same widget id on the same route.
	let resolvedPropsKey = $state(untrack(() => JSON.stringify(widget.props ?? {})));
	// Last ?dest= the upcoming_events fetch resolved against — that widget's
	// data depends on the param alone, not the whole URL.
	let resolvedDest = $state(page.url.searchParams.get('dest') ?? '');
	// Last viewer identity the next_action widget fetched for — login/logout
	// must drop the previous identity's suggestion and re-pick.
	let resolvedNaViewer = $state(untrack(() => nextActionsViewer()));

	// --- Learning widgets state ---
	let featuredTrack = $state<CatalogTrack | null>(null);
	let featuredTrackLoading = $state(false);

	// --- configured_widget: Section 59 bridge to Section 16 ---
	// Embeds a widget_configurations row by ID — fetches the public
	// GET /widgets/{id} render endpoint (Valkey-cached server-side per the
	// widget's cache_ttl_secs). `data` is an items array for data-source
	// widgets and {html} for custom_html.
	interface RenderedWidgetPayload {
		widget_id: string;
		widget_type: string;
		card_type?: string;
		data: unknown;
	}
	let configuredWidget = $state<RenderedWidgetPayload | null>(null);

	// Sidebar-native types a configured_widget can delegate to — every
	// registry type except configured_widget itself (a configuration cannot
	// self-nest; the backend rejects creating one anyway). When the resolved
	// widget_type is in this set AND the render data is a config echo (a
	// non-array object), this component re-renders itself with props=data so
	// the type's native UI — including its own fetches — runs unchanged.
	const SIDEBAR_NATIVE_TYPES = new Set([
		'search', 'search_launcher', 'theme_toggle', 'language_toggle',
		'user_dropdown', 'notification_centre', 'trending_tags',
		'suggested_spaces', 'suggested_content', 'ad_slot', 'rich_text',
		'custom_html', 'recent_content', 'space_list', 'continue_learning',
		'academy_enrollments', 'progress_ring', 'track_card',
		'related_discussions', 'leaderboard', 'helpful_widget', 'tag_cloud',
		'metric_card', 'featured_content', 'bookmark_folders',
		'upcoming_events', 'user_card', 'space_categories',
		'newsletter_signup', 'social_links', 'cta_button'
	]);

	// delegatedProps returns the echoed config normalized for the target
	// sidebar type, or null when the referenced widget is a Section 16
	// data-source type (array data → rendered as the compact item list).
	const delegatedProps = $derived.by((): Record<string, unknown> | null => {
		const wt = configuredWidget?.widget_type;
		if (!wt || !SIDEBAR_NATIVE_TYPES.has(wt)) return null;
		const d = configuredWidget?.data;
		if (!d || typeof d !== 'object' || Array.isArray(d)) return null;
		const obj = d as Record<string, unknown>;
		// Section 16 newsletter_signup uses heading/subtext config keys; the
		// sidebar variant's props are title/description.
		if (wt === 'newsletter_signup') {
			return {
				...obj,
				title: obj.title ?? obj.heading,
				description: obj.description ?? obj.subtext
			};
		}
		// social_links stores [{platform,url}] — the /widgets config form
		// edits it as a JSON textarea, so tolerate a JSON string here.
		if (wt === 'social_links' && typeof obj.links === 'string') {
			try {
				return { ...obj, links: JSON.parse(obj.links) };
			} catch {
				return obj;
			}
		}
		return obj;
	});

	const configuredItems = $derived.by((): Record<string, unknown>[] => {
		const d = configuredWidget?.data;
		if (Array.isArray(d)) return d as Record<string, unknown>[];
		if (d && typeof d === 'object' && Array.isArray((d as Record<string, unknown>).items)) {
			return (d as Record<string, unknown>).items as Record<string, unknown>[];
		}
		return [];
	});
	const configuredHtml = $derived(
		configuredWidget?.data && typeof configuredWidget.data === 'object' && !Array.isArray(configuredWidget.data)
			? (((configuredWidget.data as Record<string, unknown>).html as string | undefined) ?? '')
			: ''
	);

	// Deep-link resolution for rendered widget items — mirrors the page
	// builder's WidgetBlock.itemHref: content_type wins for mixed-content
	// widgets, otherwise the resolved widget_type picks the route.
	function configuredItemHref(item: Record<string, unknown>): string {
		const slug = item.slug as string | undefined;
		const id = item.id as string | undefined;
		const username = item.username as string | undefined;
		const ct = item.content_type as string | undefined;
		if (ct) {
			switch (ct) {
				case 'blog_post': return slug ? `/blog/${slug}` : '#';
				case 'discussion': return slug ? `/thread/${slug}` : '#'; // §49 contents-typed discussion — no forum_threads row
				case 'forum_thread': return slug ? `/thread/${slug}` : '#';
				case 'comparison': return slug ? (item.depth === 'quick' ? `/compare/${slug}` : `/comparisons/${slug}`) : '#';
				case 'guide': return slug ? `/content/${slug}` : '#';
				default: return slug ? `/content/${slug}` : '#';
			}
		}
		switch (configuredWidget?.widget_type) {
			case 'blog_posts': return slug ? `/blog/${slug}` : '#';
			case 'forum_threads': return slug ? `/thread/${slug}` : '#';
			case 'job_listings': return slug ? `/jobs/${slug}` : '#';
			case 'achievements': return slug ? `/achievements/${slug}` : '#';
			case 'academy_tracks': return slug ? safeAcademyUrl(`/tracks/${encodeURIComponent(slug)}`) || '#' : '#';
			case 'featured_spaces': return slug ? `/spaces/${slug}` : '#';
			case 'professional_profiles': return slug ? `/profiles/${slug}` : '#';
			case 'community_organisations': return slug ? `/org/${slug}` : '#';
			case 'trending_tags': return slug ? `/tags/${slug}` : '#';
			case 'upcoming_events': return id ? `/calendar/${id}` : '#';
			case 'user_leaderboard': return username ? `/u/${username}` : '#';
			case 'mentor_spotlight': return username ? `/services/mentor-${encodeURIComponent(username)}` : '#';
			case 'community_digest': return id ? `/digest/${id}` : '#';
			case 'space_members': return username ? `/u/${username}` : '#';
			default: return slug ? `/content/${slug}` : '#';
		}
	}

	// --- Context widgets (user_card, related_discussions on /org/* and /u/* pages) ---
	interface UserCardData { id: string; username: string; display_name?: string; avatar_url?: string; bio?: string; verified?: boolean; verification_type?: string | null; }
	interface RelatedDiscussion { id: string; title: string; slug: string; reply_count?: number; }

	// Resolve context widgets from the already-loaded page data where possible.
	// Returns `undefined` when the data is not present and a network call is needed.
	// CPT single routes share one page context (ADR-058 Exception #1):
	// /content/[slug] and /blog/[slug] expose `article`; /story/[slug]
	// exposes `story`. Both carry {id, author_id, author_name, avatar}.
	function isContentSingleRoute(): boolean {
		const id = page.route.id ?? '';
		return (
			id.endsWith('/content/[slug]') ||
			id.endsWith('/blog/[slug]') ||
			id.endsWith('/guide/[slug]') ||
			id.endsWith('/story/[slug]')
		);
	}

	interface ContentArticleContext {
		id?: string;
		author_id?: string;
		author_username?: string;
		author_name?: string;
		author_avatar_url?: string | null;
		author_avatar?: string | null;
	}

	function contentArticle(): ContentArticleContext | undefined {
		const d = page.data as Record<string, unknown>;
		return (d.article ?? d.story) as ContentArticleContext | undefined;
	}

	// A configured username prop wins over page context on every route.
	// `user_id` is a legacy alias read as a username (the public lookup is
	// /users/{username}) — kept for rows written before `username` existed.
	function configuredUsername(): string {
		return (
			(typeof widgetProps.username === 'string' && widgetProps.username.trim()) ||
			(typeof widgetProps.user_id === 'string' && widgetProps.user_id.trim()) ||
			''
		);
	}

	function resolveUserCardFromPageData(): UserCardData | null | undefined {
		// Configured username → always a fetch, on any route.
		if (configuredUsername()) return undefined;

		const source = widgetProps.source;
		const pathParts = pagePathParts;

		if (source === 'org_owner') {
			// Only resolve on org-scoped routes (/org/[slug] and its nested
			// pages such as /org/[slug]/jobs/[jobId]). Reserved static
			// segments under /org (e.g. /org/new, /org/invite/[token]) are not
			// org slugs — treating them as such causes 404 fetch noise.
			if (!page.route.id?.includes('/org/[slug]')) return null;
			const orgSlug = pathParts[0] === 'org' ? pathParts[1] : null;
			if (!orgSlug) return null;
			const pageData = page.data as Record<string, unknown>;
			// /org/[slug] load returns the org under `data.org` (not
			// `data.organization`) — reading the right key avoids a redundant
			// client-side fetch of the same endpoint. Distinguish "org data
			// absent" (fetch needed) from "owner absent" (null → no fetch).
			const orgData = pageData.org as { owner?: UserCardData | null } | undefined;
			if (orgData === undefined) return undefined;
			return orgData.owner ?? null;
		}

		if (pathParts[0] === 'u' && pathParts[1]) {
			const pageData = page.data as Record<string, unknown>;
			const profileUser = pageData.user as
				| { id: string; username: string; display_name?: string; avatar_url?: string | null; bio?: string | null }
				| undefined;
			if (profileUser?.username === pathParts[1]) {
				return {
					id: profileUser.id,
					username: profileUser.username,
					display_name: profileUser.display_name,
					avatar_url: profileUser.avatar_url ?? undefined,
					bio: profileUser.bio ?? undefined
				};
			}
			// On a profile route but the page data is not the profile user — may still be loading.
			return undefined;
		}

		// Content single pages (/content/[slug], /blog/[slug], /story/[slug]):
		// the widget's natural context is the article author.
		if (isContentSingleRoute()) {
			const article = contentArticle();
			if (!article?.author_id) return null;
			return {
				id: article.author_id,
				username: article.author_username ?? '',
				display_name: article.author_name,
				avatar_url: article.author_avatar_url ?? article.author_avatar ?? undefined
			};
		}

		// Not a context page that has a user card.
		return null;
	}

	function resolveRelatedDiscussionsFromPageData(): RelatedDiscussion[] | undefined {
		const pathParts = pagePathParts;
		const orgSlug = pathParts[0] === 'org' ? pathParts[1] : null;
		const profileUsername = pathParts[0] === 'u' ? pathParts[1] : null;

		if (orgSlug) {
			// Org pages do not load the org's discussion list into page data; fetch it.
			return undefined;
		}

		if (profileUsername) {
			const pageData = page.data as Record<string, unknown>;
			const profileUser = pageData.user as { id: string; username: string } | undefined;
			const posts = pageData.posts as
				| Array<{ id: string; content_type: string; title: string; slug: string; comment_count?: number }>
				| undefined;
			if (profileUser?.username === profileUsername && posts) {
				return posts
					.filter((item) => item.content_type === 'discussion')
					.slice(0, limit)
					.map((item) => ({
						id: item.id,
						title: item.title,
						slug: item.slug,
						reply_count: item.comment_count
					}));
			}
			return undefined;
		}

		// Content single pages (/content/[slug], /blog/[slug], /story/[slug]):
		// linked discussion threads come from GET /content/{id}/discussions
		// (§49) — not present in page data, so a fetch is required.
		if (isContentSingleRoute()) {
			return undefined;
		}

		// Not a context page with related discussions.
		return [];
	}

	const initialUserCard = resolveUserCardFromPageData();
	const initialRelatedDiscussions = resolveRelatedDiscussionsFromPageData();

	let userCardData = $state<UserCardData | null>(initialUserCard ?? null);
	let relatedDiscussions = $state<RelatedDiscussion[]>(initialRelatedDiscussions ?? []);
	let dataLoaded = $state<Record<string, boolean>>({
		...(initialUserCard !== undefined ? { user_card: true } : {}),
		...(initialRelatedDiscussions !== undefined ? { related_discussions: true } : {})
	});
	// Non-reactive in-flight guard. The fetch effect below re-runs when
	// tracked deps change post-hydration (page.url identity swap) while the
	// first request is still in flight — dataLoaded only flips on completion,
	// so without this set every data widget would issue its request twice.
	const inflight = new Set<string>();

	// Newsletter subscribe form state (Rule 16: calls POST /newsletter/subscribe).
	// The endpoint is gated behind the feature.newsletter flag — when the
	// feature is off the widget hides entirely instead of 404ing on submit.
	const newsletterEnabled = $derived(
		(page.data?.features as Record<string, boolean> | undefined)?.['feature.newsletter'] !== false
	);
	let newsletterEmail = $state('');
	let newsletterSubmitting = $state(false);
	let newsletterMessage = $state<{ kind: 'success' | 'error' | 'info'; text: string } | null>(null);

	async function handleNewsletterSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (newsletterSubmitting) return;
		const email = newsletterEmail.trim();
		if (!email || !email.includes('@') || !email.includes('.')) {
			newsletterMessage = { kind: 'error', text: t('sidebar.newsletter_invalid') };
			return;
		}
		newsletterSubmitting = true;
		newsletterMessage = null;
		const res = await api.post<{ status?: string; double_opt_in?: boolean }>('/newsletter/subscribe', { email });
		newsletterSubmitting = false;
		if (res.error) {
			newsletterMessage = { kind: 'error', text: t('sidebar.newsletter_error') };
			return;
		}
		// The API returns a uniform anti-enumeration response — per-email
		// state is never reflected, so the copy keys off the site-level
		// double_opt_in flag (migration 001170): on → the signup completes
		// via the emailed confirm link; off → subscribed immediately (§62).
		if (res.data?.double_opt_in === true) {
			newsletterMessage = { kind: 'info', text: t('sidebar.newsletter_confirm_sent', 'Check your inbox — confirm your subscription via the link we just sent.') };
		} else {
			newsletterMessage = { kind: 'success', text: t('sidebar.newsletter_success') };
		}
		newsletterEmail = '';
	}

	// Widgets whose data depends on the current URL must re-resolve on client
	// navigation — featured_content switches endpoints (/blog/featured vs
	// /content?type=forum_thread), upcoming_events reads ?dest=, and the
	// context widgets key off the route path.
	const PATH_DEPENDENT_WIDGETS = new Set([
		'user_card', 'related_discussions', 'featured_content', 'upcoming_events'
	]);

	// Clear the rendered data for a path-dependent widget so the previous
	// route's context (user card, discussions, featured list, events) never
	// lingers while the new route resolves.
	function clearWidgetData(wt: string) {
		if (wt === 'user_card') userCardData = null;
		else if (wt === 'related_discussions') relatedDiscussions = [];
		else if (wt === 'featured_content') featuredPosts = [];
		else if (wt === 'upcoming_events') events = [];
	}

	$effect(() => {
		// Inside a rail that is display:none (<1280px) the widget can never be
		// visible — skip the fetch until the viewport crosses up. The gate()
		// read is tracked, so the effect re-runs on the hidden→visible flip;
		// in-page renderers get no context and fetch unconditionally.
		if (gate && !gate()) return;
		const wt = widget.widget_type;
		const currentUrl = page.url.pathname + page.url.search;
		const currentDest = page.url.searchParams.get('dest') ?? '';
		if (untrack(() => resolvedForUrl) !== currentUrl) {
			resolvedForUrl = currentUrl;
			if (PATH_DEPENDENT_WIDGETS.has(wt)) {
				// upcoming_events only reads the ?dest= param — skip the refetch
				// when unrelated path/search changes happen.
				if (wt !== 'upcoming_events' || untrack(() => resolvedDest) !== currentDest) {
					if (wt === 'upcoming_events') resolvedDest = currentDest;
					dataLoaded = { ...dataLoaded, [wt]: false };
					clearWidgetData(wt);
				}
			}
		}
		// Refetch when the widget's own config changes (admin edit → same
		// widget id, new props) — dataLoaded alone would keep stale data.
		const propsKey = JSON.stringify(widget.props ?? {});
		if (untrack(() => resolvedPropsKey) !== propsKey) {
			resolvedPropsKey = propsKey;
			if (dataLoaded[wt]) {
				dataLoaded = { ...dataLoaded, [wt]: false };
				clearWidgetData(wt);
			}
		}
		// §122 next_action is identity-scoped — an in-app login/logout must
		// drop the previous viewer's suggestion and re-pick.
		const viewer = nextActionsViewer();
		if (untrack(() => resolvedNaViewer) !== viewer) {
			resolvedNaViewer = viewer;
			if (wt === 'next_action' && dataLoaded[wt]) {
				for (const a of nextActions) releaseNextAction(a.id);
				nextActions = [];
				dataLoaded = { ...dataLoaded, next_action: false };
			}
		}
		if (dataLoaded[wt] || inflight.has(wt)) return;
		inflight.add(wt);
		// `forUrl` pins the URL this request was issued for. If a navigation
		// lands while the fetch is in flight, resolvedForUrl has already moved
		// on and the effect's early return prevents a new request — mark the
		// widget unloaded (and drop the stale payload) on settle so the effect
		// re-fires for the current route instead of keeping the previous
		// page's data permanently.
		const forUrl = currentUrl;
		const forDest = page.url.searchParams.get('dest') ?? '';
		const settled = () => {
			inflight.delete(wt);
			const stale = wt === 'upcoming_events'
				? untrack(() => resolvedDest) !== forDest
				: untrack(() => resolvedForUrl) !== forUrl;
			if (stale && PATH_DEPENDENT_WIDGETS.has(wt)) {
				if (wt === 'upcoming_events') resolvedDest = page.url.searchParams.get('dest') ?? '';
				dataLoaded = { ...dataLoaded, [wt]: false };
				clearWidgetData(wt);
			}
		};

		async function fetchFeatured() {
			// Locale prefixes stay in page.url.pathname (reroute only rewrites
			// route matching) — use the stripped segments for context checks.
			const isForum = pagePathParts[0] === 'forum';
			const endpoint = isForum
				? `/content?type=forum_thread&featured=1&page_size=${limit}`
				: '/blog/featured';
			const res = await dedupedGet<FeaturedPost[]>(endpoint);
			// /blog/featured cards carry no content_type — default it so
			// contentHref links straight to /blog/{slug} instead of 301ing
			// through /content/{slug}.
			featuredPosts = (res.data ?? []).map((p) => ({
				...p,
				content_type: p.content_type ?? 'blog_post'
			}));
			dataLoaded = { ...dataLoaded, featured_content: true };
		}
		async function fetchSpaces() {
			// The registry advertises an optional `level` prop — /spaces accepts
			// a level filter (e.g. country, city) so it must be forwarded.
			const levelFilter = typeof widgetProps.level === 'string' ? widgetProps.level.trim() : '';
			const res = await dedupedGet<SpaceItem[]>(`/spaces?page_size=${limit}${levelFilter ? `&level=${encodeURIComponent(levelFilter)}` : ''}`);
			spaces = res.data ?? [];
			dataLoaded = { ...dataLoaded, space_list: true };
		}
		async function fetchRecent() {
			if (!user) { dataLoaded = { ...dataLoaded, recent_content: true }; return; }
			// GET /content has no sort param — it always returns newest-first
			// (ORDER BY created_at DESC), which is what this widget wants. The
			// registry's optional space_id prop scopes the list to one space.
			const spaceID = typeof widgetProps.space_id === 'string' ? widgetProps.space_id.trim() : '';
			const res = await dedupedGet<RecentContentItem[]>(`/content?page_size=${limit}${spaceID ? `&space_id=${encodeURIComponent(spaceID)}` : ''}`);
			recentContent = res.data ?? [];
			dataLoaded = { ...dataLoaded, recent_content: true };
		}
		async function fetchSuggestedContent() {
			if (!user) { dataLoaded = { ...dataLoaded, suggested_content: true }; return; }
			const res = await dedupedGet<RecentContentItem[]>(`/suggestions/content?limit=${limit}`);
			suggestedContent = res.data ?? [];
			dataLoaded = { ...dataLoaded, suggested_content: true };
		}
		async function fetchNextActions() {
			// §122 — guests get sidebar-channel suggestions too (no user gate).
			// Shares the memoized fetch with the bar/popup/inline renderers so
			// one page view issues one request; a suggestion already claimed by
			// another channel is skipped.
			const list = await getNextActions(nextActionsSurface());
			const prev = nextActions;
			nextActions = list.filter((a) => a.channels.includes('sidebar') && !isNextActionClaimed(a.id));
			for (const p of prev) if (!nextActions.some((a) => a.id === p.id)) releaseNextAction(p.id);
			if (nextActions[0]) claimNextAction(nextActions[0].id);
			/* server records the impression */
			dataLoaded = { ...dataLoaded, next_action: true };
		}
		async function fetchBookmarks() {
			if (!user) { dataLoaded = { ...dataLoaded, bookmark_folders: true }; return; }
			const res = await dedupedGet<BookmarkFolderItem[]>('/me/bookmark-folders');
			bookmarkFolders = res.data ?? [];
			dataLoaded = { ...dataLoaded, bookmark_folders: true };
		}
		async function fetchEnrollments() {
			// academy_enrollments, continue_learning and progress_ring all share
			// the same /me/enrollments payload — every variant key must be marked
			// loaded, otherwise dataLoaded[wt] stays falsy and the effect
			// re-fetches in an infinite loop with a stuck "Loading…" state.
			const loaded = {
				...dataLoaded,
				academy_enrollments: true,
				continue_learning: true,
				progress_ring: true
			};
			if (!user) { dataLoaded = loaded; return; }
			const res = await dedupedGet<AcademyEnrollment[]>('/me/enrollments');
			academy_enrollments = res.data ?? [];
			dataLoaded = loaded;
		}
		async function fetchFeaturedTrack() {
			const configuredSlug = typeof widgetProps.track_slug === 'string' ? widgetProps.track_slug : '';
			featuredTrackLoading = true;
			try {
				if (configuredSlug) {
					// /academy/tracks/{slug} returns the flat TrackDetail
					// DTO (enrolled_count, not the catalog's total_enrolled) — the
					// render reads both so either shape works.
					const res = await dedupedGet<CatalogTrack>(`/academy/tracks/${encodeURIComponent(configuredSlug)}`);
					featuredTrack = res.data ?? null;
				} else {
					const res = await dedupedGet<CatalogTrack[]>('/academy/catalog?limit=1');
					featuredTrack = (res.data ?? [])[0] ?? null;
				}
			} catch {
				featuredTrack = null;
			} finally {
				featuredTrackLoading = false;
				dataLoaded = { ...dataLoaded, track_card: true };
			}
		}
		async function fetchLeaderboard() {
			// Gamification leaderboard (Section 64) — the same points ranking the
			// /leaderboard page renders. The endpoint is gated behind the
			// gamification.enabled feature flag — skip the request when the
			// feature is off so the widget doesn't render a misleading
			// "No leaderboard data" empty state (consistent with
			// upcoming_events / calendar.enabled).
			const gamificationEnabled =
				(page.data?.features as Record<string, boolean> | undefined)?.['gamification.enabled'] === true;
			if (!gamificationEnabled) {
				leaderboard = [];
				dataLoaded = { ...dataLoaded, leaderboard: true };
				return;
			}
			// The response uses `points`/`user_id`; map into the widget's
			// LeaderboardUser shape (score/id).
			const res = await dedupedGet<Array<{
				user_id: string;
				username: string;
				display_name?: string;
				avatar_url?: string | null;
				points: number;
			}>>(`/gamification/leaderboard?period=all_time&limit=${limit}`);
			leaderboard = (res.data ?? []).map((e) => ({
				id: e.user_id,
				username: e.username,
				display_name: e.display_name,
				avatar_url: e.avatar_url ?? undefined,
				score: e.points
			}));
			dataLoaded = { ...dataLoaded, leaderboard: true };
		}
		async function fetchEvents() {
			// Community Calendar (§86) supplies upcoming events via GET /calendar.
			// The endpoint is gated behind the calendar.enabled feature flag —
			// skip the request entirely when the feature is off so guests/users
			// don't generate console 404s.
			const calendarEnabled =
				(page.data?.features as Record<string, boolean> | undefined)?.['calendar.enabled'] === true;
			if (!calendarEnabled) {
				events = [];
				dataLoaded = { ...dataLoaded, upcoming_events: true };
				return;
			}
			interface CalendarEntryLite { id: string; title: string; occurs_at?: string; status?: string; timezone?: string; }
			// Floating wall time (ADR-094): "upcoming" means wall-today-or-later,
			// so same-day entries stay visible all day instead of vanishing the
			// instant their wall time passes.
			const nowD = new Date();
			const from = new Date(Date.UTC(nowD.getUTCFullYear(), nowD.getUTCMonth(), nowD.getUTCDate())).toISOString();
			// `dest` is overloaded across the app: geo-aware pages (/radar,
			// /scam-alerts) use it as a country code, but /calendar expects a
			// space UUID and 400s on anything else — forward the param only when
			// it is actually a UUID.
			const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
			const destParamRaw = page.url.searchParams.get('dest');
			const dest = (destParamRaw && UUID_RE.test(destParamRaw) ? destParamRaw : '')
				|| user?.current_geo_space_id
				|| user?.primary_space?.id
				|| '';
			const destParam = dest ? `&dest=${encodeURIComponent(dest)}` : '';
			const res = await dedupedGet<CalendarEntryLite[]>(
				`/calendar?view=list&from=${encodeURIComponent(from)}${destParam}&page_size=${limit}`
			);
			events = (res.data ?? []).map((e) => ({
				id: e.id,
				title: e.title,
				starts_at: e.occurs_at,
				url: `/calendar/${e.id}`,
				status: e.status,
				timezone: e.timezone
			}));
			dataLoaded = { ...dataLoaded, upcoming_events: true };
		}
		// tag_cloud ("Popular Tags") fetches the most-followed tags from
		// GET /tags?sort=popular — a different data source than trending_tags,
		// which renders the /trending/tags snapshot feed passed via the
		// trendingTags prop. Before this split both widgets showed the same
		// list.
		async function fetchPopularTags() {
			const res = await dedupedGet<PopularTagItem[]>(`/tags?sort=popular&page_size=${limit}`);
			popularTags = res.data ?? [];
			dataLoaded = { ...dataLoaded, tag_cloud: true };
		}
		// space_categories fetches the platform's space types (Section 05/39) —
		// the widget links each type to the filtered /spaces directory.
		async function fetchSpaceCategories() {
			const res = await dedupedGet<SpaceTypeItem[]>('/space-types');
			spaceTypes = res.data ?? [];
			dataLoaded = { ...dataLoaded, space_categories: true };
		}
		// fetchConfiguredWidget resolves the Section 16 widget referenced by
		// props.widget_id via the public render endpoint. An empty widget_id
		// means the admin hasn't picked one — mark loaded and render nothing.
		async function fetchConfiguredWidget() {
			const widgetId = typeof widgetProps.widget_id === 'string' ? widgetProps.widget_id.trim() : '';
			if (!widgetId) {
				configuredWidget = null;
				dataLoaded = { ...dataLoaded, configured_widget: true };
				return;
			}
			const res = await dedupedGet<RenderedWidgetPayload>(`/widgets/${encodeURIComponent(widgetId)}`);
			configuredWidget = res.data ?? null;
			dataLoaded = { ...dataLoaded, configured_widget: true };
		}
		// fetchUserCard resolves the user to display in the user_card widget.
		// Two contexts:
		//   1. source=org_owner on /org/[slug] — reads the owner from the org API.
		//   2. /u/[username] profile page — fetches the profile user by username.
		async function fetchUserCard() {
			const pathParts = pagePathParts;
			// A configured username prop wins on every route — previously it was
			// only honored on content-single pages, so the widget silently
			// rendered "No user to display" everywhere else.
			const configured = configuredUsername();
			if (configured) {
				const res = await dedupedGet<UserCardData>(`/users/${encodeURIComponent(configured)}`);
				userCardData = res.data ?? null;
				dataLoaded = { ...dataLoaded, user_card: true };
				return;
			}
			const source = widgetProps.source;
			if (source === 'org_owner') {
				// Only fetch on org-scoped routes — reserved static segments
				// under /org (e.g. /org/new, /org/invite/[token]) are not slugs.
				// `includes` matches nested org routes (/org/[slug]/jobs/[jobId]),
				// consistent with the SSR-side resolver.
				const orgSlug =
					page.route.id?.includes('/org/[slug]') && pathParts[0] === 'org'
						? pathParts[1]
						: null;
				if (!orgSlug) {
					dataLoaded = { ...dataLoaded, user_card: true };
					return;
				}
				const orgRes = await dedupedGet<{ owner?: UserCardData }>(`/organizations/${encodeURIComponent(orgSlug)}`);
				userCardData = orgRes.data?.owner ?? null;
				dataLoaded = { ...dataLoaded, user_card: true };
				return;
			}
			// Profile page: /u/[username]
			if (pathParts[0] === 'u' && pathParts[1]) {
				const pageData = page.data as Record<string, unknown>;
				const profileUser = pageData.user as
					| { id: string; username: string; display_name?: string; avatar_url?: string | null; bio?: string | null }
					| undefined;
				if (profileUser?.username === pathParts[1]) {
					userCardData = {
						id: profileUser.id,
						username: profileUser.username,
						display_name: profileUser.display_name,
						avatar_url: profileUser.avatar_url ?? undefined,
						bio: profileUser.bio ?? undefined
					};
				} else {
					const res = await dedupedGet<UserCardData>(`/users/${encodeURIComponent(pathParts[1])}`);
					userCardData = res.data ?? null;
				}
				dataLoaded = { ...dataLoaded, user_card: true };
				return;
			}
			// Content single pages (/content/[slug], /blog/[slug],
			// /story/[slug]): the widget shows the article author already
			// present in page data.
			if (isContentSingleRoute()) {
				userCardData = resolveUserCardFromPageData() ?? null;
				dataLoaded = { ...dataLoaded, user_card: true };
				return;
			}
			dataLoaded = { ...dataLoaded, user_card: true };
		}
		// fetchRelatedDiscussions fetches forum threads related to the current
		// page context. On /org/[slug] it fetches the org's discussions; on
		// /u/[username] it fetches the user's discussion-type content.
		async function fetchRelatedDiscussions() {
			const pathParts = pagePathParts;
			// Only treat the second segment as an org slug on the actual
			// /org/[slug] route — /org/new and /org/invite/[token] are static
			// routes, not org profiles.
			const orgSlug = page.route.id?.endsWith('/org/[slug]') && pathParts[0] === 'org' ? pathParts[1] : null;
			const profileUsername = pathParts[0] === 'u' ? pathParts[1] : null;
			if (orgSlug) {
				try {
					const orgRes = await dedupedGet<{ id: string }>(`/organizations/${orgSlug}`);
					if (!orgRes.data?.id) { dataLoaded = { ...dataLoaded, related_discussions: true }; return; }
					const res = await dedupedGet<RelatedDiscussion[]>(`/organizations/${orgRes.data.id}/content`);
					relatedDiscussions = (res.data ?? [])
						.filter((item) => (item as unknown as Record<string, unknown>).content_type === 'discussion')
						.slice(0, limit);
				} catch {
					relatedDiscussions = [];
				}
				dataLoaded = { ...dataLoaded, related_discussions: true };
				return;
			}
			if (profileUsername) {
				const pageData = page.data as Record<string, unknown>;
				const profileUser = pageData.user as { id: string; username: string } | undefined;
				const posts = pageData.posts as Array<{ id: string; content_type: string; title: string; slug: string; comment_count?: number }> | undefined;
				if (profileUser?.id && posts && profileUser.username === profileUsername) {
					relatedDiscussions = posts
						.filter((item) => item.content_type === 'discussion')
						.slice(0, limit)
						.map((item) => ({
							id: item.id,
							title: item.title,
							slug: item.slug,
							reply_count: item.comment_count
						}));
				} else {
					try {
						const userRes = await dedupedGet<{ id: string }>(`/users/${profileUsername}`);
						if (!userRes.data?.id) { dataLoaded = { ...dataLoaded, related_discussions: true }; return; }
						const res = await dedupedGet<RelatedDiscussion[]>(`/users/${userRes.data.id}/content`);
						relatedDiscussions = (res.data ?? [])
							.filter((item) => (item as unknown as Record<string, unknown>).content_type === 'discussion')
							.slice(0, limit);
					} catch {
						relatedDiscussions = [];
					}
				}
				dataLoaded = { ...dataLoaded, related_discussions: true };
				return;
			}
			// Content single pages (/content/[slug], /blog/[slug],
			// /story/[slug]): §49 thread links — GET /content/{id}/discussions
			// returns the discussion threads cross-linked to this article.
			if (isContentSingleRoute()) {
				const article = contentArticle();
				if (article?.id) {
					interface LinkedDiscussion {
						thread_id: string;
						thread_title: string;
						thread_slug: string;
						thread_comment_count?: number;
					}
					try {
						const res = await dedupedGet<LinkedDiscussion[]>(`/content/${article.id}/discussions?page_size=${limit}`);
						relatedDiscussions = (res.data ?? []).map((d) => ({
							id: d.thread_id,
							title: d.thread_title,
							slug: d.thread_slug,
							reply_count: d.thread_comment_count
						}));
					} catch {
						relatedDiscussions = [];
					}
				}
				dataLoaded = { ...dataLoaded, related_discussions: true };
				return;
			}
			dataLoaded = { ...dataLoaded, related_discussions: true };
		}

		if (wt === 'featured_content') void fetchFeatured().finally(settled);
		else if (wt === 'space_list') void fetchSpaces().finally(settled);
		else if (wt === 'recent_content') void fetchRecent().finally(settled);
		else if (wt === 'suggested_content') void fetchSuggestedContent().finally(settled);
		else if (wt === 'next_action') void fetchNextActions().finally(settled);
		else if (wt === 'bookmark_folders') void fetchBookmarks().finally(settled);
		else if (wt === 'academy_enrollments' || wt === 'continue_learning' || wt === 'progress_ring') void fetchEnrollments().finally(settled);
		else if (wt === 'track_card') void fetchFeaturedTrack().finally(settled);
		else if (wt === 'leaderboard') void fetchLeaderboard().finally(settled);
		else if (wt === 'upcoming_events') void fetchEvents().finally(settled);
		else if (wt === 'user_card') void fetchUserCard().finally(settled);
		else if (wt === 'related_discussions') void fetchRelatedDiscussions().finally(settled);
		else if (wt === 'space_categories') void fetchSpaceCategories().finally(settled);
		else if (wt === 'tag_cloud') void fetchPopularTags().finally(settled);
		else if (wt === 'configured_widget') void fetchConfiguredWidget().finally(settled);
		else settled();
	});
</script>

{#if widget.widget_type === 'search'}
	<!-- data-tour hook: product tour (§09) highlights site search when the
	     admin-managed search widget is configured. RightSidebar tags only the
	     first search widget via searchTourTarget. -->
	<div class="min-w-0 flex-1" data-tour={searchTourTarget ? 'search' : undefined}>
		<SearchLauncher placeholder={typeof widgetProps.placeholder === 'string' ? widgetProps.placeholder : ''} />
	</div>
{:else if widget.widget_type === 'theme_toggle'}
	<button
		type="button"
		onclick={() => theme.toggle()}
		class="grid h-9 w-9 shrink-0 place-items-center rounded-full text-[var(--color-muted)] hover:bg-[var(--color-surface-subtle)]"
		aria-label={theme.resolved === 'dark' ? t('theme.toggle_light') : t('theme.toggle_dark')}
	>
		{#if theme.resolved === 'dark'}<Sun size={18} />{:else}<Moon size={18} />{/if}
	</button>
{:else if widget.widget_type === 'language_toggle'}
	{#if showLanguageToggle}
		<Menu contentClass="max-h-60 overflow-y-auto">
			{#snippet trigger(props)}
				<button
					type="button"
					{...props}
					class="grid h-9 w-9 shrink-0 place-items-center rounded-full text-[var(--color-muted)] hover:bg-[var(--color-surface-subtle)]"
					aria-label={t('locale.switch_language', 'Switch language')}
					title={localeLabel(i18n.locale)}
				>
					<Languages size={18} />
				</button>
			{/snippet}
			{#each langList as lang (lang)}
				<MenuItem onSelect={() => switchLanguage(lang)}>
					<span class="flex-1">{localeLabel(lang)}</span>
					{#if lang === i18n.locale}<Check size={14} class="text-[var(--color-primary-text)]" />{/if}
				</MenuItem>
			{/each}
		</Menu>
	{/if}
{:else if widget.widget_type === 'user_dropdown'}
	<!-- data-tour="account" keeps the §09 Product Tour account step pointed
	     at the avatar menu — it moved here from the left-nav account block. -->
	<div class="shrink-0" data-tour="account">
		<UserDropdown {user} />
	</div>
{:else if widget.widget_type === 'ad_slot'}
	{#if !isDashboard}
		{#if adSticky}
			<div class="sticky top-4 z-10">
				<AdSlot slot={adSlot} format={adFormat} />
			</div>
		{:else}
			<AdSlot slot={adSlot} format={adFormat} />
		{/if}
	{/if}
{:else if widget.widget_type === 'trending_tags'}
	{#if trendingTags.length > 0}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<TrendingUp size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.trending_tags')}</h2>
			</div>
			<ul class="flex flex-wrap gap-2">
				{#each trendingTags.slice(0, limit) as tag (tag.id)}
					<li>
						<a
							href={`/tags/${tag.slug}`}
							class="inline-block rounded-full bg-[var(--color-surface-subtle)] px-3 py-1 text-xs text-[var(--color-text-subtle)] hover:text-[var(--color-primary-text)]"
							>#{tag.name}</a
						>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
{:else if widget.widget_type === 'suggested_spaces'}
	{#if suggestedSpaces.length > 0}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<Users size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.suggested_spaces')}</h2>
			</div>
			<ul class="space-y-2">
				{#each suggestedSpaces.slice(0, limit) as space (space.id)}
					<li>
						<a href={`/spaces/${space.slug}`} class="flex items-center gap-2 rounded-[var(--radius)] p-1.5 hover:bg-[var(--color-surface-subtle)]">
							<span class="grid h-8 w-8 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-xs font-medium text-[var(--color-text-subtle)]">{space.name.charAt(0).toUpperCase()}</span>
							<span class="min-w-0 flex-1">
								<span class="block truncate text-sm text-[var(--color-text)]">{space.name}</span>
								{#if space.member_count != null}
									<span class="block text-xs text-[var(--color-muted)]">{t('meta.members', '{n} members').replace('{n}', String(space.member_count))}</span>
								{/if}
							</span>
						</a>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
{:else if widget.widget_type === 'rich_text'}
	<!-- Rich text widget — renders admin-authored HTML. Sanitized server-side
	     via internal/content.SanitizeHTML (BE-4) and client-side via
	     sanitizeSidebarHtml as defense in depth. Ref: §5.1, Section 59. -->
	{#if typeof widgetProps.content === 'string' && widgetProps.content.trim()}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 prose prose-sm max-w-none">
			{@html sanitizeSidebarHtml(widgetProps.content)}
		</section>
	{/if}
{:else if widget.widget_type === 'custom_html'}
	<!-- Custom HTML widget — admin-authored HTML rendered in a sandboxed
	     iframe (no allow-scripts) so any injected script cannot run. Also
	     sanitized server-side (BE-4) and via sanitizeSidebarHtml as defense
	     in depth. Ref: §5.1, Section 59. -->
	{#if typeof widgetProps.html === 'string' && widgetProps.html.trim()}
		<iframe
			class="sidebar-widget-custom-html w-full rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]"
			sandbox="allow-same-origin"
			srcdoc={sanitizeSidebarHtml(widgetProps.html)}
			title={widget.label || 'Custom HTML'}
			onload={(e) => {
				// srcdoc + allow-same-origin → the document is same-origin
				// readable; auto-size to content so admin HTML isn't clipped
				// at the iframe's 150px default height.
				try {
					const frame = e.currentTarget as HTMLIFrameElement;
					const doc = frame.contentDocument;
					if (doc) frame.style.height = `${doc.documentElement.scrollHeight}px`;
				} catch { /* safety net — keep the default height */ }
			}}
		></iframe>
	{/if}
{:else if widget.widget_type === 'recent_content'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Newspaper size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.recent_posts', 'Recent Posts')}</h2>
		</div>
		{#if !user}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.sign_in_to_see', 'Sign in to see recent posts')}</p>
		{:else if !dataLoaded['recent_content']}
			<!-- Skeleton while the client fetch resolves — the empty state must
			     not flash before real data lands. -->
			<div class="space-y-2">
				{#each Array(3) as _}
					<div class="flex items-center gap-2.5">
						<div class="jc-skeleton h-9 w-9 shrink-0 rounded-full"></div>
						<div class="min-w-0 flex-1 space-y-1.5">
							<div class="jc-skeleton h-4 w-full rounded"></div>
							<div class="jc-skeleton h-3 w-1/2 rounded"></div>
						</div>
					</div>
				{/each}
			</div>
		{:else if recentContent.length === 0}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_content', 'No recent posts')}</p>
		{:else}
			<ul class="space-y-1">
				{#each recentContent.slice(0, limit) as item (item.id)}
					{@const authorName = item.author_display_name || item.author_username || ''}
					<li>
						<a href={contentHref(item)} class="flex items-start gap-2.5 rounded-[var(--radius)] p-1.5 hover:bg-[var(--color-surface-subtle)]">
							{#if item.author_avatar_url}
								<img src={remoteImageUrl(item.author_avatar_url)} alt={authorName} class="h-9 w-9 shrink-0 rounded-full object-cover" />
							{:else}
								<span class="grid h-9 w-9 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-xs font-medium text-[var(--color-text-subtle)]">{(authorName || '?').charAt(0).toUpperCase()}</span>
							{/if}
							<span class="min-w-0 flex-1">
								<span class="line-clamp-2 text-sm leading-snug text-[var(--color-text)]">{item.title}</span>
								{#if authorName}
									<span class="mt-0.5 block truncate text-xs text-[var(--color-muted)]">{authorName}</span>
								{/if}
							</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{:else if widget.widget_type === 'suggested_content'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Sparkles size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.suggested_content', 'Suggested for you')}</h2>
		</div>
		{#if !user}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.sign_in_for_suggestions', 'Sign in to see suggestions')}</p>
		{:else if !dataLoaded['suggested_content']}
			<div class="space-y-2">
				<div class="jc-skeleton h-4 w-full rounded"></div>
				<div class="jc-skeleton h-4 w-3/4 rounded"></div>
				<div class="jc-skeleton h-4 w-1/2 rounded"></div>
			</div>
		{:else if suggestedContent.length === 0}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_suggestions', 'No suggestions right now')}</p>
		{:else}
			<ul class="space-y-2">
				{#each suggestedContent.slice(0, limit) as item (item.id)}
					<li>
						<a href={contentHref(item)} class="block truncate text-sm text-[var(--color-text)] hover:text-[var(--color-primary-text)]">{item.title}</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{:else if widget.widget_type === 'next_action'}
	<!-- §122 — render only when a sidebar-channel suggestion exists;
	     guests and members alike, hidden while empty. -->
	{#if !dataLoaded['next_action']}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="space-y-2">
				<div class="jc-skeleton h-4 w-full rounded"></div>
				<div class="jc-skeleton h-4 w-2/3 rounded"></div>
			</div>
		</section>
	{:else if nextActions.length > 0}
		{@const na = nextActions[0]}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-2 flex items-center gap-2">
				<Compass size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.next_action', 'Your next step')}</h2>
			</div>
			<p class="text-sm font-medium text-[var(--color-text)]">{na.title}</p>
			{#if na.body}<p class="mt-1 text-xs text-[var(--color-muted)]">{na.body}</p>{/if}
			<div class="mt-3 flex items-center gap-2">
				<a
					href={na.cta_url}
					onclick={() => { trackNextAction(na.id, 'clicked'); markNextActionPending(na.id); }}
					class="rounded-full bg-[var(--color-primary)] px-3 py-1 text-xs font-medium text-white transition hover:bg-[var(--color-primary-hover)]"
				>{na.cta_label}</a>
				<button
					onclick={() => { void dismissNextAction(na.id); nextActions = nextActions.slice(1); if (nextActions[0]) claimNextAction(nextActions[0].id); }}
					class="text-xs text-[var(--color-muted)] hover:text-[var(--color-text)]"
				>{t('nextaction.dismiss', 'Dismiss')}</button>
			</div>
		</section>
	{/if}
{:else if widget.widget_type === 'space_list'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Globe size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.spaces', 'Spaces')}</h2>
		</div>
		{#if !dataLoaded['space_list']}
			<div class="space-y-2">
				<div class="jc-skeleton h-9 w-full rounded"></div>
				<div class="jc-skeleton h-9 w-full rounded"></div>
				<div class="jc-skeleton h-9 w-2/3 rounded"></div>
			</div>
		{:else if spaces.length === 0}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_spaces', 'No spaces available')}</p>
		{:else}
			<ul class="space-y-2">
				{#each spaces.slice(0, limit) as space (space.id)}
					<li>
						<a href={`/spaces/${space.slug}`} class="flex items-center gap-2 rounded-[var(--radius)] p-1.5 hover:bg-[var(--color-surface-subtle)]">
							<span class="grid h-8 w-8 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)] text-xs font-medium text-[var(--color-text-subtle)]">{space.name.charAt(0).toUpperCase()}</span>
							<span class="min-w-0 flex-1">
								<span class="block truncate text-sm text-[var(--color-text)]">{space.name}</span>
								<span class="block text-xs text-[var(--color-muted)]">{t('meta.members', '{n} members').replace('{n}', String(space.member_count))}</span>
							</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{:else if widget.widget_type === 'notification_centre'}
	{#if user}
		<NotificationCentre side="bottom" align="end" />
	{/if}
{:else if widget.widget_type === 'metric_card'}
	{@const MetricIcon = iconByName[String(widgetProps.icon ?? '').toLowerCase().replace(/[\s]+/g, '-')] ?? BarChart3}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="flex items-center gap-2 text-[var(--color-text-subtle)]">
			<MetricIcon size={16} />
			<span class="text-xs font-medium">{typeof widgetProps.label === 'string' ? widgetProps.label : t('sidebar.metric')}</span>
		</div>
		<p class="mt-2 text-2xl font-bold text-[var(--color-text)]">{typeof widgetProps.value === 'string' ? widgetProps.value : '—'}</p>
		{#if typeof widgetProps.delta === 'string' && widgetProps.delta}
			<p class="mt-1 text-xs text-[var(--color-text-subtle)]">{widgetProps.delta}</p>
		{/if}
	</section>
{:else if widget.widget_type === 'newsletter_signup'}
	{#if newsletterEnabled}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Mail size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.newsletter')}</h2>
		</div>
		{#if typeof widgetProps.description === 'string' && widgetProps.description}
			<p class="mb-3 text-xs text-[var(--color-muted)]">{widgetProps.description}</p>
		{/if}
		<form class="space-y-2" onsubmit={handleNewsletterSubmit}>
			<input
				type="email"
				bind:value={newsletterEmail}
				placeholder={typeof widgetProps.placeholder === 'string' ? widgetProps.placeholder : t('sidebar.email_placeholder')}
				disabled={newsletterSubmitting}
				class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-bg)] px-3 py-2 text-sm text-[var(--color-text)] focus:border-[var(--color-primary)] focus:outline-none disabled:opacity-60"
			/>
			<button
				type="submit"
				disabled={newsletterSubmitting}
				class="w-full rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-[var(--color-primary-contrast)] transition-colors hover:bg-[var(--color-primary-hover)] disabled:opacity-60"
			>
				{typeof widgetProps.button_text === 'string' ? widgetProps.button_text : t('sidebar.subscribe')}
			</button>
		</form>
		{#if newsletterMessage}
			<p
				class="mt-2 text-xs {newsletterMessage.kind === 'error'
					? 'text-[var(--color-danger)]'
					: newsletterMessage.kind === 'success'
						? 'text-[var(--color-success)]'
						: 'text-[var(--color-muted)]'}"
			>
				{newsletterMessage.text}
			</p>
		{/if}
	</section>
	{/if}
{:else if widget.widget_type === 'social_links'}
	<!-- Only render when at least one configured link has a URL — an empty
	     "Follow Us" card is dead space on every page otherwise. -->
	{@const validLinks = (Array.isArray(widgetProps.links) ? widgetProps.links : []).filter(
		(l) => typeof l === 'object' && l !== null && typeof (l as { url?: unknown }).url === 'string' && ((l as { url: string }).url).trim() !== ''
	)}
	{#if validLinks.length > 0}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			{#if title}
				<div class="mb-3 flex items-center gap-2">
					<Share2 size={18} class="text-[var(--color-primary-text)]" />
					<h2 class="text-sm font-medium text-[var(--color-text)]">{title}</h2>
				</div>
			{/if}
			<div class="flex flex-wrap gap-2">
				{#each validLinks as link, i (String(link.platform ?? '') + '-' + i)}
					{@const SocialIcon = socialIconByPlatform[String(link.platform ?? '').toLowerCase().trim()] ?? Share2}
					<a
						href={safeHref(link.url)}
						target="_blank"
						rel="noopener noreferrer"
						class="grid h-9 w-9 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-[var(--color-text-subtle)] hover:bg-[var(--color-primary)] hover:text-[var(--color-primary-contrast)]"
						aria-label={link.platform}
					>
						<SocialIcon size={16} />
					</a>
				{/each}
			</div>
		</section>
	{/if}
{:else if widget.widget_type === 'cta_button'}
	{@const ctaVariant = String(widgetProps.variant ?? 'primary').toLowerCase()}
	{@const ctaUrl = safeHref(typeof widgetProps.url === 'string' ? widgetProps.url : '/signup') || '/signup'}
	<!-- §42: a CTA pointing at a feature-gated route hides with the flag. -->
	{#if routeFeatureGateVisible(ctaUrl, (page.data?.features as Record<string, boolean> | undefined) ?? {})}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<a
			href={ctaUrl}
			class="flex w-full items-center justify-center gap-2 rounded-[var(--radius)] px-4 py-2.5 text-sm font-semibold transition-colors {ctaVariant === 'secondary'
				? 'bg-[var(--color-surface-subtle)] text-[var(--color-text)] hover:bg-[var(--color-border)]'
				: ctaVariant === 'outline'
					? 'border border-[var(--color-primary)] text-[var(--color-primary-text)] hover:bg-[var(--color-primary)] hover:text-[var(--color-primary-contrast)]'
					: 'bg-[var(--color-primary)] text-[var(--color-primary-contrast)] hover:bg-[var(--color-primary-hover)]'}"
		>
			<MousePointerClick size={16} />
			{typeof widgetProps.label === 'string' ? widgetProps.label : t('sidebar.get_started')}
		</a>
	</section>
	{/if}
{:else if widget.widget_type === 'tag_cloud'}
	{#if popularTags.length > 0}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<Hash size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.popular_tags')}</h2>
			</div>
			<div class="flex flex-wrap gap-1.5">
				{#each popularTags.slice(0, limit) as tag, i (tag.id)}
					<a
						href={`/tags/${tag.slug}`}
						class="inline-block rounded-full bg-[var(--color-surface-subtle)] px-2.5 py-1 text-[var(--color-text-subtle)] hover:text-[var(--color-primary-text)]"
						style="font-size: {0.7 + (i < 5 ? 0.3 : 0)}rem"
					>#{tag.name}</a>
				{/each}
			</div>
		</section>
	{/if}
{:else if widget.widget_type === 'leaderboard'}
	<!-- Hidden while empty — when gamification.enabled is off or nobody has
	     points yet, a permanent "No leaderboard data" card is dead space on
	     every page (consistent with upcoming_events hide-when-empty). -->
	{#if leaderboard.length > 0}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Trophy size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.top_contributors')}</h2>
		</div>
		<ul class="space-y-2">
			{#each leaderboard.slice(0, limit) as entry, i (entry.id)}
				<li>
					<a href={`/u/${entry.username}`} class="flex items-center gap-2 rounded-[var(--radius)] p-1.5 hover:bg-[var(--color-surface-subtle)]">
						<span class="grid h-6 w-6 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-xs font-semibold text-[var(--color-text-subtle)]">{i + 1}</span>
						{#if entry.avatar_url}
							<img src={remoteImageUrl(entry.avatar_url)} alt={entry.display_name ?? entry.username} class="h-8 w-8 shrink-0 rounded-full object-cover" />
						{:else}
							<span class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-xs font-medium text-[var(--color-text-subtle)]">{(entry.display_name ?? entry.username).charAt(0).toUpperCase()}</span>
						{/if}
						<span class="min-w-0 flex-1">
							<span class="block truncate text-sm text-[var(--color-text)]">{entry.display_name ?? entry.username}</span>
							<span class="block text-xs text-[var(--color-muted)]">@{entry.username}</span>
						</span>
						<span class="shrink-0 text-xs font-medium text-[var(--color-muted)]">
							{entry.score.toLocaleString()} {t('gamification.points', 'pts')}
						</span>
					</a>
				</li>
			{/each}
		</ul>
	</section>
	{/if}
{:else if widget.widget_type === 'featured_content'}
	<!-- Hidden while empty — a permanent "No featured content" card is dead
	     space (consistent with tag_cloud/upcoming_events hide-when-empty). -->
	{#if featuredPosts.length > 0}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<Star size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.featured', 'Featured')}</h2>
		</div>
		<ul class="space-y-2">
			{#each featuredPosts.slice(0, limit) as post (post.id)}
				<li>
					<a href={contentHref(post)} class="block truncate text-sm text-[var(--color-text)] hover:text-[var(--color-primary-text)]">{post.title}</a>
				</li>
			{/each}
		</ul>
	</section>
	{/if}
{:else if widget.widget_type === 'related_discussions'}
	<!-- Hidden while empty — routes with no matching discussions should not
	     render a permanent "No related discussions" card (consistent with
	     upcoming_events hide-when-empty). -->
	{#if relatedDiscussions.length > 0}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<MessageSquare size={18} class="text-[var(--color-text-subtle)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.related_discussions', 'Related Discussions')}</h2>
		</div>
		<ul class="space-y-2">
			{#each relatedDiscussions as disc (disc.id)}
				<li>
					<a href={`/thread/${disc.slug}`} class="block truncate text-sm text-[var(--color-text)] hover:text-[var(--color-primary-text)]">{disc.title}</a>
				</li>
			{/each}
		</ul>
	</section>
	{/if}
{:else if widget.widget_type === 'upcoming_events'}
	<!-- Hidden while empty — there is no /events backend route yet, so this
	     widget must not render a permanent "No upcoming events" card on every
	     page (consistent with trending_tags/suggested_spaces hide-when-empty). -->
	{#if events.length > 0}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<Calendar size={18} class="text-[var(--color-text-subtle)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.upcoming_events')}</h2>
			</div>
			<ul class="space-y-2">
				{#each events.slice(0, limit) as event (event.id)}
					<li>
						<a href={safeHref(event.url) || '#'} class="block text-sm text-[var(--color-text)] hover:text-[var(--color-primary-text)]">
							<span class="block truncate">{event.title}</span>
							<span class="mt-0.5 flex items-center gap-1 text-xs text-[var(--color-muted)]">
								{#if event.starts_at}
									{new Date(event.starts_at).toLocaleDateString(i18n.locale, { timeZone: event.timezone || 'UTC' })}
								{/if}
								{#if event.status === 'unverified'}
									<span class="inline-flex items-center gap-0.5 text-amber-600" title={t('calendar.unverified_warning', 'Unverified — confirm with the official source.')}>
										<TriangleAlert size={11} /> {t('calendar.status_unverified', 'Unverified')}
									</span>
								{/if}
							</span>
						</a>
					</li>
				{/each}
			</ul>
		</section>
	{/if}
{:else if widget.widget_type === 'bookmark_folders'}
	{#if user}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<Bookmark size={18} class="text-[var(--color-text-subtle)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.bookmarks', 'Bookmarks')}</h2>
			</div>
			{#if !dataLoaded['bookmark_folders']}
				<div class="space-y-2">
					<div class="jc-skeleton h-4 w-full rounded"></div>
					<div class="jc-skeleton h-4 w-3/4 rounded"></div>
				</div>
			{:else if nonEmptyBookmarkFolders.length === 0}
				<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_bookmarks', 'No bookmark folders')}</p>
			{:else}
				<ul class="space-y-1.5">
					{#each nonEmptyBookmarkFolders.slice(0, limit) as folder (folder.id)}
						<li>
							<a href={`/dashboard/bookmarks?folder=${folder.id}`} class="flex items-center justify-between text-sm text-[var(--color-text)] hover:text-[var(--color-primary-text)]">
								<span class="truncate">{folder.name}</span>
								{#if folder.bookmark_count != null}
									<span class="text-xs text-[var(--color-muted)]">{folder.bookmark_count}</span>
								{/if}
							</a>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}
{:else if widget.widget_type === 'user_card'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<UserCircle size={18} class="text-[var(--color-text-subtle)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.featured_user', 'Featured User')}</h2>
		</div>
		{#if !dataLoaded['user_card']}
			<div class="flex items-center gap-3">
				<div class="jc-skeleton h-10 w-10 shrink-0 rounded-full"></div>
				<div class="min-w-0 flex-1 space-y-2">
					<div class="jc-skeleton h-4 w-2/3 rounded"></div>
					<div class="jc-skeleton h-3 w-1/3 rounded"></div>
				</div>
			</div>
		{:else if userCardData}
			<!-- Article authors may lack a username in the DTO — render without
			     the /u/ link rather than linking to /u/ (empty). -->
			<svelte:element
				this={userCardData.username ? 'a' : 'div'}
				href={userCardData.username ? `/u/${userCardData.username}` : undefined}
				class="flex items-center gap-3 rounded-[var(--radius)] p-1.5 {userCardData.username ? 'hover:bg-[var(--color-surface-subtle)]' : ''}"
			>
				{#if userCardData.avatar_url}
					<img src={remoteImageUrl(userCardData.avatar_url)} alt={userCardData.display_name ?? userCardData.username} class="h-10 w-10 rounded-full object-cover" />
				{:else}
					<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-sm font-medium text-[var(--color-text-subtle)]">
						{(userCardData.display_name?.charAt(0) ?? userCardData.username?.charAt(0) ?? '?').toUpperCase()}
					</span>
				{/if}
				<span class="min-w-0 flex-1">
					<span class="flex min-w-0 items-center gap-1 truncate text-sm font-medium text-[var(--color-text)]"><span class="truncate">{userCardData.display_name ?? userCardData.username}</span><VerifiedBadge verified={userCardData.verified} type={userCardData.verification_type} size={14} /></span>
					{#if userCardData.username}
						<span class="block text-xs text-[var(--color-muted)]">@{userCardData.username}</span>
					{/if}
				</span>
			</svelte:element>
		{:else}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_user', 'No user to display')}</p>
		{/if}
	</section>
{:else if widget.widget_type === 'space_categories'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<FolderTree size={18} class="text-[var(--color-text-subtle)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.browse_spaces', 'Browse Spaces')}</h2>
		</div>
		{#if !dataLoaded['space_categories']}
			<div class="flex flex-wrap gap-2">
				<div class="jc-skeleton h-6 w-16 rounded-full"></div>
				<div class="jc-skeleton h-6 w-20 rounded-full"></div>
				<div class="jc-skeleton h-6 w-14 rounded-full"></div>
			</div>
		{:else if spaceTypes.length > 0}
			<ul class="flex flex-wrap gap-2">
				{#each spaceTypes.slice(0, limit) as st (st.id)}
					<li>
						<a
							href={`/spaces?type=${st.slug}`}
							class="inline-block rounded-full bg-[var(--color-surface-subtle)] px-3 py-1 text-xs text-[var(--color-text-subtle)] hover:text-[var(--color-primary-text)]"
						>
							{st.name}
						</a>
					</li>
				{/each}
			</ul>
		{:else}
			<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_categories', 'No categories available')}</p>
		{/if}
	</section>
{:else if widget.widget_type === 'continue_learning' || widget.widget_type === 'academy_enrollments'}
	{#if user}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				{#if widget.widget_type === 'continue_learning'}
					<PlayCircle size={18} class="text-[var(--color-primary-text)]" />
				{:else}
					<GraduationCap size={18} class="text-[var(--color-primary-text)]" />
				{/if}
				<h2 class="text-sm font-medium text-[var(--color-text)]">
					{title || t(widget.widget_type === 'continue_learning' ? 'sidebar.continue_learning' : 'sidebar.my_learning')}
				</h2>
			</div>
			{#if !dataLoaded[widget.widget_type]}
				<p class="text-xs text-[var(--color-muted)]">{t('common.loading', 'Loading…')}</p>
			{:else if academy_enrollments.length === 0}
				<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_enrollments', 'No active academy_enrollments')}</p>
			{:else}
				<!-- continue_learning shows only the most recent enrollment per
				     its registry contract; academy_enrollments shows the full list. -->
				<ul class="space-y-2">
					{#each academy_enrollments.slice(0, widget.widget_type === 'continue_learning' ? 1 : limit) as enr (enr.id)}
						{@const enrHref = safeAcademyUrl(`/tracks/${encodeURIComponent(enr.track_slug)}`)}
						<li>
							<!-- academyUrl unset → render non-link rather than a dead '#'. -->
							<svelte:element this={enrHref ? 'a' : 'div'} href={enrHref || undefined} class="block text-sm text-[var(--color-text)] {enrHref ? 'hover:text-[var(--color-primary-text)]' : ''}">
								<span class="block truncate">{enr.track_title}</span>
								{#if (enr.lessons_total ?? 0) > 0}
									<span class="mt-0.5 block text-xs text-[var(--color-muted)]">
										{Math.round(enr.progress_pct ?? 0)}% · {enr.lessons_completed ?? 0}/{enr.lessons_total ?? 0} {t('academy.lessons', 'lessons')}
									</span>
								{:else}
									<span class="mt-0.5 block text-xs text-[var(--color-muted)]">{Math.round(enr.progress_pct ?? 0)}%</span>
								{/if}
							</svelte:element>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}
{:else if widget.widget_type === 'progress_ring'}
	{#if user}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 text-center">
			<div class="mb-3 flex items-center justify-center gap-2">
				<Target size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.my_progress', 'My Progress')}</h2>
			</div>
			{#if !dataLoaded['progress_ring']}
				<div class="mx-auto grid h-20 w-20 place-items-center">
					<div class="jc-skeleton h-16 w-16 rounded-full"></div>
				</div>
				<p class="mt-2 text-xs text-[var(--color-muted)]">{t('common.loading', 'Loading…')}</p>
			{:else if academy_enrollments.length === 0}
				<div class="mx-auto grid h-20 w-20 place-items-center">
					<ProgressRing value={0} />
				</div>
				<p class="mt-2 text-xs text-[var(--color-muted)]">{t('academy.empty', 'No learning tracks yet.')}</p>
				{#if safeAcademyUrl('/tracks')}
					<a
						href={safeAcademyUrl('/tracks')}
						class="mt-2 inline-block rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-1.5 text-sm font-medium text-[var(--color-primary-contrast)] hover:bg-[var(--color-primary-hover)]"
					>
						{t('academy.view_track', 'View track')}
					</a>
				{/if}
			{:else}
				{@const totalCompleted = academy_enrollments.reduce((sum, e) => sum + (e.lessons_completed ?? 0), 0)}
				{@const totalLessons = academy_enrollments.reduce((sum, e) => sum + (e.lessons_total ?? 0), 0)}
				{@const avgPct = totalLessons > 0 ? Math.round((totalCompleted / totalLessons) * 100) : 0}
				<div class="mx-auto grid h-20 w-20 place-items-center">
					<ProgressRing value={avgPct} />
				</div>
				<p class="mt-2 text-sm font-medium text-[var(--color-text)]">{avgPct}%</p>
				<p class="text-xs text-[var(--color-muted)]">{totalCompleted}/{totalLessons} {t('academy.lessons', 'lessons')}</p>
			{/if}
		</section>
	{/if}
{:else if widget.widget_type === 'track_card'}
	<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<div class="mb-3 flex items-center gap-2">
			<BookOpen size={18} class="text-[var(--color-primary-text)]" />
			<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.featured_track', 'Featured Track')}</h2>
		</div>
		{#if !dataLoaded['track_card'] || featuredTrackLoading}
			<div class="space-y-2">
				<div class="jc-skeleton h-20 w-full rounded"></div>
				<div class="jc-skeleton h-4 w-3/4 rounded"></div>
				<div class="jc-skeleton h-3 w-1/2 rounded"></div>
			</div>
		{:else if featuredTrack}
			{@const enrolledCount = featuredTrack.total_enrolled ?? (featuredTrack as unknown as { enrolled_count?: number }).enrolled_count}
			{@const trackHref = safeAcademyUrl(`/tracks/${encodeURIComponent(featuredTrack.slug)}`)}
			<svelte:element
				this={trackHref ? 'a' : 'div'}
				href={trackHref || undefined}
				class="block rounded-[var(--radius)] p-2 {trackHref ? 'hover:bg-[var(--color-surface-subtle)]' : ''}"
			>
				{#if featuredTrack.thumbnail_url}
					<img
						src={remoteImageUrl(featuredTrack.thumbnail_url)}
						alt={featuredTrack.title}
						class="mb-2 h-20 w-full rounded-[var(--radius)] object-cover"
					/>
				{/if}
				<p class="truncate text-sm font-medium text-[var(--color-text)]">{featuredTrack.title}</p>
				<div class="mt-1.5 flex items-center gap-2 text-xs text-[var(--color-muted)]">
					{#if featuredTrack.level}
						<span class="rounded border border-[var(--color-border)] px-1.5 py-0.5 text-[10px] font-semibold uppercase">{featuredTrack.level}</span>
					{/if}
					{#if enrolledCount != null}
						<span>{enrolledCount} {t('academy.enrolled', 'enrolled')}</span>
					{/if}
				</div>
				{#if featuredTrack.description}
					<p class="mt-2 line-clamp-2 text-xs text-[var(--color-text-subtle)]">{featuredTrack.description}</p>
				{/if}
			</svelte:element>
		{:else}
			<p class="text-xs text-[var(--color-muted)]">{t('academy.empty', 'No learning tracks yet.')}</p>
		{/if}
	</section>
{:else if widget.widget_type === 'configured_widget'}
	<!-- Configured Widget — Section 59 bridge to Section 16
	     widget_configurations. Fetches GET /api/v1/widgets/{widget_id}
	     (Valkey-cached) and renders the item list as compact sidebar links;
	     custom_html widgets render their sanitized HTML instead. Renders
	     nothing until the admin picks a widget. -->
	{@const cwWidgetId = typeof widgetProps.widget_id === 'string' ? widgetProps.widget_id.trim() : ''}
	{#if cwWidgetId}
		{#if delegatedProps && configuredWidget}
			<!-- Referenced configuration is a sidebar-typed preset — delegate to
			     the type's native branch (recursive self-render) with the echoed
			     config as props. Data fetching runs inside the delegated render. -->
			<SidebarWidgetRenderer
				{searchTourTarget}
				widget={{ ...widget, widget_type: configuredWidget.widget_type, props: delegatedProps }}
				{user}
				{trendingTags}
				{suggestedSpaces}
				{enabledLanguages}
				{isDashboard}
			/>
		{:else}
		<section class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
			<div class="mb-3 flex items-center gap-2">
				<Puzzle size={18} class="text-[var(--color-primary-text)]" />
				<h2 class="text-sm font-medium text-[var(--color-text)]">{title || t('sidebar.widget', 'Widget')}</h2>
			</div>
			{#if !dataLoaded['configured_widget']}
				<div class="space-y-2">
					<div class="jc-skeleton h-4 w-full rounded"></div>
					<div class="jc-skeleton h-4 w-3/4 rounded"></div>
					<div class="jc-skeleton h-4 w-1/2 rounded"></div>
				</div>
			{:else if configuredHtml.trim()}
				<div class="prose prose-sm max-w-none text-[var(--color-text)]">{@html sanitizeSidebarHtml(configuredHtml)}</div>
			{:else if configuredItems.length === 0}
				<p class="text-xs text-[var(--color-muted)]">{t('sidebar.no_content', 'No content to display')}</p>
			{:else}
				<ul class="space-y-2">
					{#each configuredItems as item, i (String(item.id ?? item.slug ?? item.username ?? i))}
						{@const itemHref = configuredItemHref(item)}
						<li>
							<svelte:element this={itemHref ? 'a' : 'div'} href={itemHref || undefined} class="block truncate text-sm text-[var(--color-text)] {itemHref ? 'hover:text-[var(--color-primary-text)]' : ''}">
								{(item.title ?? item.name ?? item.tag ?? item.username) as string}
							</svelte:element>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
		{/if}
	{/if}
{:else if widget.widget_type === 'search_launcher'}
	<SearchLauncher placeholder={typeof widgetProps.placeholder === 'string' ? widgetProps.placeholder : ''} />
{:else if widget.widget_type === 'helpful_widget'}
	<!-- Helpful widget — rendered by the Docs app; no-op in Main app. -->
{:else}
	<!-- Unknown widget type — render nothing rather than crashing. -->
{/if}
