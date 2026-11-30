<script lang="ts">
	import { type Snippet, onMount, untrack } from 'svelte';
	import { page } from '$app/state';
	import { Menu as MenuIcon, Sun, Moon } from 'lucide-svelte';
	import LeftNav from './LeftNav.svelte';
	import RightSidebar from './RightSidebar.svelte';
	import LeftRail from './LeftRail.svelte';
	import { routeSidebar } from './routeSidebar.svelte';
	// ComposeModal is only mounted for signed-in users; keeping it a dynamic
	// import keeps the tiptap/prosemirror stack (~240KB) out of the guest
	// landing bundle (PageSpeed TBT).
	// eslint-disable-next-line @typescript-eslint/no-unused-vars
	const loadComposeModal = () => import('./ComposeModal.svelte');
	// BadgeCelebration watches /me/badges and pops the congrats modal on a
	// fresh award — dynamic import keeps it out of the guest bundle.
	const loadBadgeCelebration = () => import('../badges/BadgeCelebration.svelte');
	import ThemeLogo from '#lib/components/branding/ThemeLogo.svelte';
	import { t } from '#lib/i18n/index.js';
	import { theme } from '#lib/stores/theme.svelte.js';
	import { createScrollHide } from '#lib/stores/scrollDirection.svelte.js';
	import type { Menu, SessionUser, TrendingTag, SpaceSuggestion, UserSpaceRef } from '#lib/types/index.js';

	interface Props {
		menu: Menu | null;
		/** main_footer menu — rendered at the bottom of the right rail. */
		footerMenu?: Menu | null;
		user: SessionUser | null;
		collapsed: boolean;
		onToggleCollapse: () => void;
		trendingTags?: TrendingTag[];
		suggestedSpaces?: SpaceSuggestion[];
		userSpaces?: UserSpaceRef[];
		/** Platform logo URL from appearance.logo_url (control panel). */
		logoUrl?: string;
		/** Platform dark-theme logo URL from appearance.logo_url_dark (control panel). */
		logoDarkUrl?: string;
		logoWidth?: number;
		logoHeight?: number;
		logoDarkWidth?: number;
		logoDarkHeight?: number;
		/** Comma-separated enabled languages from i18n.enabled_languages. */
		enabledLanguages?: string;
		children: Snippet;
		/** ADR-058 Exception routes suppress the right sidebar entirely. */
		hideRightSidebar?: boolean;
		/** Page Builder blocks for the right sidebar (sitewide). */
		rightSidebarWidgets?: unknown[];
		/** Admin-managed left-position widgets (Section 59) — rendered as a
		 *  rail that only appears while the side nav is collapsed. */
		leftSidebarWidgets?: unknown[];
		/** Whether the global Compose bottom-sheet is available on this route. */
		composeEnabled?: boolean;
		/** Feature flags from /feature-flags — passed to LeftNav to hide
		 *  nav items for disabled features. */
		features?: Record<string, boolean>;
		/** Server viewport-class flags (UA + Sec-CH-UA-Mobile): true when the
		 *  device can never show the corresponding rail — the subtree is not
		 *  mounted at all (no hydration, no widget fetches). A matchMedia flip
		 *  mounts it if the viewport ever crosses up, so misdetected UAs and
		 *  resizes self-heal. See (app)/+layout.server.ts. */
		shellHideNav?: boolean;
		shellHideSidebar?: boolean;
		/** Route-level suppression of the desktop nav rail. */
		hideLeftNav?: boolean;
	}

	let {
		menu,
		footerMenu = null,
		user,
		collapsed,
		onToggleCollapse,
		trendingTags = [],
		suggestedSpaces = [],
		userSpaces = [],
		logoUrl = '',
	logoDarkUrl = '',
		logoWidth = 0,
		logoHeight = 0,
		logoDarkWidth = 0,
		logoDarkHeight = 0,
		enabledLanguages = 'en,fr',
		children,
		hideRightSidebar = false,
		rightSidebarWidgets = [],
		leftSidebarWidgets = [],
		composeEnabled = false,
		features = {},
		shellHideNav = false,
		shellHideSidebar = false,
		hideLeftNav = false
	}: Props = $props();

	let mobileNavOpen = $state(false);
	// Mobile top bar slides away while scrolling down so page-level sticky
	// bars (filter chips, sort bars) own the top edge; it slides back on
	// scroll up. See lib/stores/scrollDirection.svelte.ts.
	const topbar = createScrollHide();
	// Hover behavior on the collapsed rail: default = expand in place
	// (grid column grows, content shifts — same as clicking expand). On the
	// excepted utility surfaces it renders an overlay peek instead — no
	// layout reflow on jump-heavy pages. The persisted nav_collapsed
	// preference is untouched either way.
	let navHoverExpand = $state(false);
	let navHoverPeek = $state(false);
	const overlayRoutes = ['/ai', '/settings', '/dashboard', '/services', '/studio'];
	const overlayAllowed = $derived(
		overlayRoutes.some(
			(r) => page.url.pathname === r || page.url.pathname.startsWith(`${r}/`)
		)
	);
	$effect(() => {
		// Reset transient hover state on navigation and when the nav is
		// pinned open — otherwise a stale peek could re-render when
		// returning to an overlay route without touching the rail.
		page.url.pathname;
		if (!collapsed || !overlayAllowed) navHoverPeek = false;
		if (!collapsed) navHoverExpand = false;
		// Any navigation also dismisses the mobile drawer — covers links in
		// portaled dropdowns (space switcher, notification items) that the
		// delegated click handler on .drawer can't see.
		mobileNavOpen = false;
	});
	const effectiveCollapsed = $derived(collapsed && !navHoverExpand);

	// Column width follows the PINNED state only: pinning the nav open grows
	// the column and reflows the page (classic behavior), while hover-expand
	// renders as an overlay so the center column never jitters on a peek.
	// hideLeftNav collapses the column entirely so exception surfaces
	// (/studio) keep no dead gutter where the rail would sit.
	const columnNavWidth = $derived(
		hideLeftNav ? '0px' : collapsed ? 'var(--nav-width-collapsed)' : 'var(--nav-width-expanded)'
	);

	// Left rail (Section 59, ADR-066): an ad-only 160px column between the
	// collapsed nav and the content. It opens only while the nav is collapsed
	// AND at least one resolved left widget is an ad_slot — other widget
	// types assigned to the left position do not render here.
	const showLeftRail = $derived(
		collapsed &&
			(leftSidebarWidgets as { widget_type?: string }[]).some(
				(w) => w?.widget_type === 'ad_slot'
			)
	);

	// ADR-058: route-specific sidebar snippet is provided by child routes via
	// SetSidebar writing to the shared routeSidebar registry. Reset it at init —
	// AppShell initializes before children render on every SSR pass, so a stale
	// registration can never leak into a route that mounts no SetSidebar.
	routeSidebar.owner = null;
	routeSidebar.snippet = null;

	// Rail mount gating — mount-on-first-visible. The initial values mirror
	// SSR exactly (same props → same branch, no hydration mismatch), then
	// matchMedia listeners flip them on if the viewport ever crosses the
	// rail's breakpoint. railMounted/leftRailMounted/navMounted are one-way:
	// once mounted a rail stays mounted so /ai toggles and exception-route
	// returns don't replay widget fetches + empty-state flashes. railViewport
	// is the live two-way media state — it drives the route-hide → show
	// effect below, which is why a UA-compact device docked to a big display
	// still self-heals even though shellHideSidebar stays true for the
	// session.
	let navMounted = $state(untrack(() => !shellHideNav));
	let railMounted = $state(untrack(() => !shellHideSidebar && !hideRightSidebar));
	let leftRailMounted = $state(untrack(() => !shellHideSidebar));
	let railViewport = $state(false);
	onMount(() => {
		const mqNav = window.matchMedia('(min-width: 768px)');
		const mqRail = window.matchMedia('(min-width: 1280px)');
		railViewport = mqRail.matches;
		if (mqNav.matches) navMounted = true;
		if (mqRail.matches) leftRailMounted = true;
		const onNav = (e: MediaQueryListEvent) => {
			if (e.matches) navMounted = true;
		};
		const onRail = (e: MediaQueryListEvent) => {
			railViewport = e.matches;
			if (e.matches) leftRailMounted = true;
		};
		mqNav.addEventListener('change', onNav);
		mqRail.addEventListener('change', onRail);
		return () => {
			mqNav.removeEventListener('change', onNav);
			mqRail.removeEventListener('change', onRail);
		};
	});
	// Route hide → show flips mount the right rail once. Visibility itself is
	// the `hidden` class — this flag only decides whether the subtree exists.
	$effect(() => {
		if (railViewport && !hideRightSidebar) railMounted = true;
	});
</script>

<div class="shell" class:hide-sidebar={hideRightSidebar} class:show-left-rail={showLeftRail} style="--current-nav-width: {columnNavWidth}" data-nav-collapsed={effectiveCollapsed}>
	<div
		class="shell-nav"
		role="presentation"
		onmouseenter={() => {
			if (!collapsed) return;
			if (overlayAllowed) navHoverPeek = true;
			else navHoverExpand = true;
		}}
		onmouseleave={() => (navHoverExpand = false)}
	>
		<!-- Fixed inner: the nav stays viewport-pinned over whatever follows
		     the shell (e.g. the published-page footer band), instead of
		     stopping at the grid's bottom edge. -->
		{#if navMounted && !hideLeftNav}
			<div class="shell-nav-fixed">
				<LeftNav {menu} {user} collapsed={effectiveCollapsed} pinned={!collapsed} {userSpaces} {logoUrl} {logoDarkUrl} {logoWidth} {logoHeight} {logoDarkWidth} {logoDarkHeight} {features} shellRail onToggle={onToggleCollapse} />
			</div>
		{/if}
	</div>

	{#if collapsed && navHoverPeek && overlayAllowed && !hideLeftNav}
		<!-- Expanded overlay nav — covers the rail; closes on mouseleave. The
		     LeftNav toggle inside calls onToggleCollapse, pinning it open. -->
		<div class="nav-hover-peek" role="presentation" onmouseleave={() => (navHoverPeek = false)}>
			<LeftNav {menu} {user} collapsed={false} pinned={false} {userSpaces} {logoUrl} {logoDarkUrl} {logoWidth} {logoHeight} {logoDarkWidth} {logoDarkHeight} {features} onToggle={onToggleCollapse} />
		</div>
	{/if}

	{#if showLeftRail && leftRailMounted}
		<LeftRail widgets={leftSidebarWidgets} />
	{/if}

	<main class="shell-center">
		<div class="mobile-topbar" class:topbar-hidden={topbar.hidden}>
			<a href="/" class="flex min-h-11 min-w-11 items-center justify-center gap-2 font-medium text-[var(--color-text)]">
				<ThemeLogo {logoUrl} {logoDarkUrl} {logoWidth} {logoHeight} {logoDarkWidth} {logoDarkHeight} alt={t('app.name')} class="h-9 w-auto max-w-[120px] object-contain" />
			<span class="hidden">{t('app.name')}</span>
			</a>
			<div class="flex items-center gap-1">
				<button
					type="button"
					onclick={() => theme.toggle()}
					class="grid h-11 w-11 place-items-center rounded-[var(--radius)] text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]"
					aria-label={theme.resolved === 'dark' ? t('theme.toggle_light', 'Switch to light') : t('theme.toggle_dark', 'Switch to dark')}
				>
					{#if theme.resolved === 'dark'}<Sun size={18} />{:else}<Moon size={18} />{/if}
				</button>
				<button
					type="button"
					onclick={() => (mobileNavOpen = true)}
				class="grid h-11 w-11 place-items-center rounded-[var(--radius)] text-[var(--color-text)] hover:bg-[var(--color-surface-subtle)]"
				aria-label={t('a11y.open_menu')}
			>
				<MenuIcon size={20} />
			</button>
		</div>
	</div>
		{@render children()}
		{#if composeEnabled && user}
			{#await loadComposeModal() then { default: ComposeModal }}
				<ComposeModal />
			{/await}
		{/if}
		{#if user}
			{#await loadBadgeCelebration() then { default: BadgeCelebration }}
				<BadgeCelebration />
			{/await}
		{/if}
	</main>

	<!-- Once mounted the rail stays mounted while hidden (hide-sidebar
	     collapses the grid column) — unmounting on /ai rail toggles or
	     exception routes would destroy every widget's loaded state and
	     replay fetch + empty-state flashes on the way back. Before first
	     visibility it is not mounted at all (railMounted gate): routes and
	     viewports that can never show it never pay its hydration/fetch
	     cost. -->
	<div class="shell-sidebar" class:hidden={hideRightSidebar} data-tour="sidebar" aria-hidden={hideRightSidebar || undefined}>
		{#if railMounted}
			<RightSidebar {user} {trendingTags} {suggestedSpaces} {enabledLanguages} {rightSidebarWidgets} {footerMenu} {features} />
		{/if}
	</div>
</div>

{#if mobileNavOpen}
	<button
		type="button"
		class="drawer-backdrop"
		aria-label={t('a11y.close_menu')}
		onclick={() => (mobileNavOpen = false)}
	></button>
	<!-- Delegated close: any anchor tap inside the drawer dismisses it
	     (including re-taps of the current route, which don't change the
	     pathname). [data-tour="compose"] is included because the compose
	     sheet renders at the same z-50 layer and would open behind the
	     drawer. -->
	<div
		class="drawer"
		role="presentation"
		onclick={(e) => {
			if ((e.target as HTMLElement).closest('a[href], [data-tour="compose"]')) mobileNavOpen = false;
		}}
	>
		<!-- Drawer nav is transient (dismissed via backdrop/button), so the
		     toggle shows the unpinned outline state. -->
		<LeftNav {menu} {user} collapsed={false} pinned={false} {userSpaces} {logoUrl} {logoDarkUrl} {logoWidth} {logoHeight} {logoDarkWidth} {logoDarkHeight} {features} onToggle={() => (mobileNavOpen = false)} />
	</div>
{/if}

<style>
	.shell {
		display: grid;
		grid-template-columns: var(--current-nav-width) 1fr var(--sidebar-width);
		min-height: 100vh;
		background-color: var(--color-bg);
	}

	/* ADR-058 Exception routes: drop the right sidebar column entirely. */
	.shell.hide-sidebar {
		grid-template-columns: var(--current-nav-width) 1fr;
	}

	/* Left rail (Section 59): extra column between the collapsed nav and the
	   content, only while the side nav is collapsed. */
	.shell.show-left-rail {
		grid-template-columns: var(--current-nav-width) var(--left-rail-width) 1fr var(--sidebar-width);
	}
	.shell.show-left-rail.hide-sidebar {
		grid-template-columns: var(--current-nav-width) var(--left-rail-width) 1fr;
	}

	/* In-flow grid placeholder — reserves the nav column only. */
	.shell-nav {
		height: 100vh;
	}

	/* The nav itself: viewport-fixed so it keeps full height over content
	   rendered after the shell (published-page footer). Fixed removes it
	   from the grid; the placeholder above holds the column. z-index keeps
	   the rail — and collapsed-rail item-label flyouts — above the center
	   column and footer band. */
	.shell-nav-fixed {
		position: fixed;
		top: 0;
		bottom: 0;
		inset-inline-start: 0;
		width: var(--nav-width-collapsed);
		z-index: 30;
	}

	/* The fixed nav's width tracks the expanded state, not the column —
	   the column is always rail width, so the expanded nav overlays the
	   center column instead of pushing it. */
	.shell[data-nav-collapsed='false'] .shell-nav-fixed {
		width: var(--nav-width-expanded);
	}

	.shell-center {
		min-width: 0;
	}

	.shell-sidebar {
		position: sticky;
		top: 0;
		height: 100vh;
		padding-inline-end: 1rem;
	}

	.mobile-topbar {
		display: none;
		position: sticky;
		top: 0;
		z-index: 20;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		min-height: 3.5rem;
		padding: calc(env(safe-area-inset-top) + 0.5rem) 0.75rem 0.5rem;
		border-bottom: 1px solid var(--color-border);
		background-color: var(--color-surface);
		transition: transform 0.25s ease;
		will-change: transform;
	}
	.mobile-topbar.topbar-hidden {
		transform: translateY(-100%);
	}


	.drawer-backdrop {
		position: fixed;
		inset: 0;
		z-index: 40;
		background-color: rgb(0 0 0 / 0.4);
	}

	.drawer {
		position: fixed;
		top: 0;
		inset-inline-start: 0;
		z-index: 50;
		width: var(--nav-width-expanded);
		height: 100vh;
		box-shadow: 0 0 40px rgb(0 0 0 / 0.25);
	}

	/* Hover-peek overlay for the collapsed rail on the excepted utility
	   routes — slides over the content without a layout shift. */
	.nav-hover-peek {
		position: fixed;
		top: 0;
		inset-inline-start: 0;
		z-index: 50;
		width: var(--nav-width-expanded);
		height: 100vh;
		box-shadow: 8px 0 24px rgb(0 0 0 / 0.12);
		animation: nav-hover-peek-in 0.15s ease-out;
	}

	@keyframes nav-hover-peek-in {
		from {
			opacity: 0.4;
			transform: translateX(-8px);
		}
		to {
			opacity: 1;
			transform: translateX(0);
		}
	}

	/* No hover state on touch — the rail stays tap-to-expand there. */
	@media (max-width: 767px) {
		.nav-hover-peek {
			display: none;
		}
	}

	/* Below 1280px: drop the right sidebar and the left rail. */
	@media (max-width: 1279px) {
		.shell,
		.shell.hide-sidebar,
		.shell.show-left-rail,
		.shell.show-left-rail.hide-sidebar {
			grid-template-columns: var(--current-nav-width) 1fr;
		}
		.shell-sidebar {
			display: none;
		}
		.shell :global(.left-rail) {
			display: none;
		}
	}

	/* Below 768px: single column, nav becomes a drawer via the mobile top bar. */
	@media (max-width: 767px) {
		.shell,
		.shell.hide-sidebar,
		.shell.show-left-rail,
		.shell.show-left-rail.hide-sidebar {
			grid-template-columns: 1fr;
		}
		.shell-nav {
			display: none;
		}
		.mobile-topbar {
			display: flex;
		}
	}
</style>
