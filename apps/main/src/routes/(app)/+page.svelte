<script lang="ts">
	import { page } from '$app/state';
	import { browser } from '$app/env';
	import type { UrlTab } from '#lib/components/ui/index.js';
	import { LandingRenderer, type Block } from '@japaconnect/landing-blocks';
	import { t } from '#lib/i18n/index.js';
	import type { CardStyleConfig } from '#lib/feed/cardStyle.js';
	import type { PageData } from './$types';
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { ogCardUrl } from '#lib/seo/og.js';
	import { apiBaseUrl } from '#lib/api/client.js';
	import { getCsrfToken } from '#lib/api/csrf.svelte.js';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));

	let { data }: { data: PageData } = $props();

	// Tab bar values — labels match the old FeedTabs component. The active tab
	// comes from the server load (data.tab); switching calls goto() so SvelteKit
	// re-runs the load function for the new tab's per-tab feed data.
	// The Thread tab is a link, not a feed — its href renders a real <a> to
	// the /thread index (client-side nav + hover prefetch, never a reload).
	// It only shows when feature.forum (the /thread route gate) is on. The
	// Global tab (§126 M5 remote timeline) likewise only shows when the
	// feature.federation flag is on — the backend 404s its surface otherwise.
	const tabs = $derived<UrlTab[]>(
		data.authed
			? [
					{ value: 'for_you', label: t('feed.tab.for_you') },
					{ value: 'following', label: t('feed.tab.following') },
					...(page.data.features?.['feature.forum']
						? [{ value: 'thread', label: t('feed.tab.thread', 'Thread'), href: '/thread' }]
						: []),
					...(page.data.features?.['feature.federation']
						? [{ value: 'global', label: t('feed.tab.global', 'Global') }]
						: [])
				]
			: [{ value: 'explore', label: t('feed.tab.explore', 'Explore') }]
	);

	// cardStyleConfig comes from the (app) layout loader (shared shell data).
	const config = $derived(page.data.cardStyleConfig as CardStyleConfig ?? { default: 'reddit', byType: {} });

	// SEO: title/description differ for the landing page vs the authed feed.
	const isLanding = $derived(!!data.landing);

	const title = $derived(isLanding
		? data.landing?.title ?? t('app.name')
		: t('home.title', '{site} — Explore'));

	const description = $derived(isLanding
		? data.landing?.description ?? t('landing.description', 'Stories, discussions, and guides for Nigerians abroad.')
		: t('home.description', 'Explore the Nigerian diaspora community: stories, discussions, comparisons, and guides.'));

	const jsonLd = $derived({
		'@context': 'https://schema.org',
		'@type': 'WebSite',
		name: t('app.name'),
		url: siteOrigin
	});

	// Fetch context for Page Builder blocks (newsletter, widgets, etc.).
	// Only pass in the browser — blocks like MapBlock call fetch during
	// component init, and SvelteKit forbids relative fetch() during SSR.
	const fetchCtx = $derived(
		browser
			? {
					fetch,
					apiBase: apiBaseUrl,
					csrfToken: data.csrfToken ?? getCsrfToken() ?? null,
					// X-JC-Surface for scoped feature-flag resolution on
					// block-level backend fetches.
					surface: 'main',
					// Resolved flags so flag-gated blocks (newsletter signup)
					// hide instead of rendering a form that 404s on submit.
					features: (page.data.features ?? {}) as Record<string, boolean>
			  }
			: undefined
	);

	// Fallback guest homepage is a single native Page Builder block.
	const fallbackBlocks = $derived<Block[]>([
		{
			id: 'guest-home-fallback',
			type: 'guest_home',
			visible: true,
			label: 'Guest Home',
			props: {}
		}
	]);
</script>

<SeoHead {title} {description} ogImage={ogCardUrl(page.url.origin, 'home')} {jsonLd} />

{#if data.guestHome}
	<!-- ADR-058 §5 Exception #3: new default guest homepage -->

	<LandingRenderer
		blocks={fallbackBlocks}
		fetchCtx={fetchCtx}
		geoCountry={data.contentCountry}
		guestHome={data.home}
		features={(page.data.features ?? {}) as Record<string, boolean>}
	/>
{:else if data.landing}
	<!-- ADR-058 §5 Exception #3: guest Page Builder landing page (or default seed) -->

	<LandingRenderer
		blocks={data.landing.blocks}
		fetchCtx={fetchCtx}
		geoCountry={data.contentCountry}
		guestHome={data.home}
		features={(page.data.features ?? {}) as Record<string, boolean>}
	/>
{:else}
	<!-- Authenticated home timeline — dynamic import keeps the feed stack out
	     of the guest landing bundle (PageSpeed). SSR still renders it. -->
	{#await import('#lib/components/home/AuthedHomeView.svelte') then { default: AuthedHomeView }}
		<AuthedHomeView data={data} tabs={tabs} config={config} />
	{/await}
{/if}
