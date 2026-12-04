import type { LayoutServerLoad } from './$types';
import { isRedirect, redirect } from '@sveltejs/kit';
import { apiContext, apiGet } from '#lib/server/api.js';
import { academyUrl } from '#lib/appOrigins.js';

/**
 * App-shell scoped data for every `(app)` route. This layout is re-run on
 * every SPA navigation because the right-sidebar widgets are path-dependent
 * (`/sidebars/resolve` needs the current pathname). Keeping the path-dependent
 * fetch here — instead of in the root `+layout.server.ts` — means the root
 * shell (user, menus, spaces, notifications, settings, flags) is fetched once
 * and reused across navigations, making route switches feel instant.
 */
export const load: LayoutServerLoad = async (event) => {
	if (event.locals.isAcademyHost) {
		throw redirect(302, academyUrl(`${event.url.pathname}${event.url.search}`), { external: true });
	}

	// ADR-127: the roadmap host serves only the public roadmap surface.
	// Allowlist /roadmap/* plus /login (vote/submit auth flow) and /api/* —
	// every other path redirects to the board. Locale-prefixed paths
	// (/fr/roadmap) are checked against their unprefixed form; the locale
	// cookie keeps the session language across the redirect.
	if (event.locals.isRoadmapHost) {
		const pathname = event.url.pathname;
		const unprefixed =
			event.locals.locale && pathname.startsWith(`/${event.locals.locale}/`)
				? pathname.slice(event.locals.locale.length + 1)
				: pathname;
		const allowed =
			unprefixed === '/roadmap' || unprefixed.startsWith('/roadmap/') ||
			unprefixed === '/login' || unprefixed.startsWith('/login/') ||
			unprefixed.startsWith('/api/');
		if (!allowed) {
			throw redirect(302, '/roadmap');
		}
	}

	const ctx = apiContext(event);

	// Sidebar widgets — path-dependent, always fetched per route. Both
	// positions resolve in parallel: the left rail renders when the side nav
	// is collapsed (Section 59, ADR-066).
	// Locale-prefixed URLs (/fr/studio) share the unprefixed route's sidebar
	// config — strip the active locale prefix before resolving (§18, ADR-013).
	const localePrefix =
		event.locals.locale && event.url.pathname.startsWith(`/${event.locals.locale}/`)
			? event.locals.locale.length + 1
			: 0;
	const sidebarPath = encodeURIComponent(
		localePrefix ? event.url.pathname.slice(localePrefix) : event.url.pathname
	);
	// ADR-058: /studio and /create render no right sidebar at all, so their
	// resolve call is skipped. The Exception #1 singles (blog, content,
	// guide, story, comparisons, video) hide the shell's sidebar but render
	// their own in-page <aside> fed by rightSidebarWidgets — skipping the
	// resolve left those permanently empty. (/video/[slug]'s lean
	// sourceOnly player page has no aside and simply ignores the data.)
	// /roadmap is a wide board surface: the §113 kanban columns cannot fit
	// the ~600px center column, so the board index reclaims the sidebar
	// column (same hideRightSidebar path as /studio) instead of fetching
	// widgets that would never render. Roadmap subpages (item detail,
	// changelog, submit) keep the normal shell.
	const rid = event.route.id ?? '';
	const hideRight =
		rid.startsWith('/(app)/studio') ||
		rid === '/(app)/create' ||
		rid === '/(app)/roadmap' ||
		// /tools/travel renders its discovery rails in-page (§67 mockups) —
		// same reclaim-the-column path as /roadmap, so skip the resolve.
		rid === '/(app)/tools/travel' ||
		// /messages — the Communications Hub's details rail owns the right
		// edge (reference mockup); skip the global sidebar resolve. The
		// bookings/mentorship workbench sub-routes get the same treatment.
		rid === '/(app)/messages' ||
		rid === '/(app)/messages/bookings' ||
		rid === '/(app)/messages/mentorship' ||
		rid === '/(app)/messages/requests' ||
		rid === '/(app)/messages/support';
	const hideLeft =
		rid.startsWith('/(app)/studio') ||
		rid === '/(app)/create' ||
		rid.startsWith('/(app)/settings') ||
		rid.startsWith('/(app)/dashboard') ||
		rid === '/(app)/roadmap';

	// Viewport-class flags for rail mount gating. Both rails are display:none
	// below 1280px and the side nav below 768px — on devices that can never
	// show them, the shell skips mounting those subtrees entirely (no widget
	// hydration, no mount-time fetches). A client-side matchMedia flip mounts
	// them if the viewport ever crosses up, so a UA-misdetected or resized
	// device self-heals. Crawlers are exempted so bot-rendered HTML keeps the
	// nav/footer/trending internal links.
	// Phone-class UA hides both rails; tablet-class hides only the 1280px
	// sidebar (nav is visible at >=768px).
	const ua = event.request.headers.get('user-agent') ?? '';
	const chMobile = event.request.headers.get('sec-ch-ua-mobile') === '?1';
	const isBot = /bot|crawl|spider|slurp|facebookexternal|twitterbot|linkedinbot|whatsapp|discordbot|embedly|preview/i.test(ua);
	// Tablet first: iPad UA carries a `Mobile/15E148` build token that would
	// otherwise match the phone regex; Android tablets send `Android` without
	// `Mobile` (phones send both).
	const isTablet =
		!isBot &&
		(/iPad|Tablet/i.test(ua) || ((/Android/i.test(ua) || chMobile) && !/Mobile/i.test(ua)));
	const isPhone =
		!isBot &&
		!isTablet &&
		(/Mobi|iPhone|iPod|IEMobile|BlackBerry|Opera Mini/i.test(ua) || chMobile);
	const shellHideNav = isPhone;
	const shellHideSidebar = isPhone || isTablet;
	// Exception #1 singles render rightSidebarWidgets in-page (visible on
	// mobile), so their resolve call must stay; every other route's rail data
	// is unreachable on small viewports — skip both resolves outright.
	const inPageAsideRoute =
		rid === '/(app)/blog/[slug]' ||
		rid === '/(app)/content/[slug]' ||
		rid === '/(app)/guide/[slug]' ||
		rid === '/(app)/story/[slug]' ||
		rid === '/(app)/comparisons/[slug]' ||
		rid === '/(app)/video/[slug]' ||
		rid === '/(app)/list/[slug]' ||
		rid === '/(app)/news/[slug]';
	const skipRightResolve = hideRight || (shellHideSidebar && !inPageAsideRoute);
	const skipLeftResolve = hideLeft || shellHideSidebar;

	const [sidebarData, leftSidebarData] = await Promise.all([
		skipRightResolve
			? null
			: apiGet<{ sidebar?: { id?: string } | null; widgets?: unknown[] }>(
					ctx,
					`/sidebars/resolve?app=main&position=right&path=${sidebarPath}`
				).catch((err) => {
					// A thrown redirect (e.g. banned session → /dashboard/appeals)
					// is not a sidebar failure — degrade quietly so the appeals
					// page still renders; the page's own load throws it.
					if (!isRedirect(err)) {
						console.error('sidebar: right sidebar resolution failed', { path: event.url.pathname, err });
					}
					return null;
				}),
		skipLeftResolve
			? null
			: apiGet<{ sidebar?: { id?: string } | null; widgets?: unknown[] }>(
					ctx,
					`/sidebars/resolve?app=main&position=left&path=${sidebarPath}`
				).catch((err) => {
					if (!isRedirect(err)) {
						console.error('sidebar: left sidebar resolution failed', { path: event.url.pathname, err });
					}
					return null;
				})
	]);

	return {
		shellHideNav,
		shellHideSidebar,
		rightSidebarWidgets: sidebarData?.widgets ?? [],
		rightSidebarEnabled: sidebarData?.sidebar != null,
		leftSidebarWidgets: leftSidebarData?.widgets ?? [],
		// User's explicit pin on forced-collapse (exception) routes — stored in
		// a cookie (not localStorage) so SSR renders the same nav width as the
		// client; localStorage reads post-mount caused a post-hydration reflow.
		navPinOverride: event.cookies.get('nav_pin_override') === '1',
		// Server-render timestamp — client components render time-dependent
		// values (footers, relative times) from this so SSR and hydration
		// produce identical output instead of tick-over mismatches.
		serverNow: Date.now()
	};
};
