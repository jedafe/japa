<script lang="ts">
	// Ref: japaconnect-engineering/sections/80-destination-wiki.md
	// Guide-style destination landing: breadcrumb + save/share, flag + title +
	// tagline, category tab strip, hero image, intro, and section cards — with
	// a wiki-specific right sidebar (quick facts, related, popular cities)
	// registered on the shared rail via SetSidebar (ADR-058).
	import { page } from '$app/state';
	import { i18n, t, siteName} from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { requireAuthOrRedirect } from '#lib/auth/guest.js';
	import EmptyState from '#lib/components/ui/EmptyState.svelte';
	import ShareButton from '#lib/components/ui/ShareButton.svelte';
	import SetSidebar from '#lib/components/shell/SetSidebar.svelte';
	import EntityFieldsPanel from '#lib/components/wiki/EntityFieldsPanel.svelte';
	import WikiGalleryStrip from '#lib/components/wiki/WikiGalleryStrip.svelte';
	import WikiTabs from '#lib/components/wiki/WikiTabs.svelte';
	import { browser } from '$app/env';
	import { apiBaseUrl } from '#lib/api/client.js';
	import WikiSidebar from '#lib/components/wiki/WikiSidebar.svelte';
	import WikiMobileRail from '#lib/components/wiki/WikiMobileRail.svelte';
	import WikiQuickFacts from '#lib/components/wiki/WikiQuickFacts.svelte';
	import { categoryIconResolved, categoryTint } from '#lib/components/wiki/icons.js';
	import ContentGridCard from '#lib/components/feed/ContentGridCard.svelte';
	import { guideToFeedItem } from '#lib/utils/guide.js';
	import { decodeBase64Text } from '#lib/tiptap/serialize.js';
	import { flagUrl } from '#lib/utils/flags.js';
	import { compareTypeForLevel } from '#lib/components/wiki/wikiHub.js';
	import WikiAssessmentCta from '#lib/components/wiki/WikiAssessmentCta.svelte';
	import { openLightbox } from '#lib/lightbox.svelte.js';
	import {
		ArrowRight,
		BookOpen,
		Bookmark,
		BookmarkCheck,
		Building2,
		ChevronRight,
		CircleHelp,
		FileText,
		GraduationCap,
		Landmark,
		Lock,
		Maximize2,
		Plane,
		Plus,
		Star,
		Table2,
		X
	} from 'lucide-svelte';
	import type { WikiPageIndex } from '#lib/types/index.js';
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { ogCardUrl, ogMediaUrl } from '#lib/seo/og.js';
	import { breadcrumbJsonLd } from '#lib/seo/breadcrumbs.js';
	import type { PageData } from './$types';
	import { canonicalOrigin } from '#lib/utils/siteUrl.js';

	// Stable canonical origin — the backend-configured public site origin wins over
	// the request host so canonicals/og:url/JSON-LD URLs don't split across aliases.
	const siteOrigin = $derived(canonicalOrigin(page.data.siteSettings, page.url.origin));

	let { data }: { data: PageData } = $props();

	// §16/§80 — the explore map pulls ~3MB of generated world-geo data
	// (city shapes/positions/centroids) via @japaconnect/landing-blocks.
	// Lazy-import it below the fold so the route's initial JS stays lean.
	let ExploreMapComp = $state<any>(null);
	$effect(() => {
		if (browser && !ExploreMapComp && data.spaceDetail?.space?.geo_code) {
			import('#lib/components/wiki/WikiExploreMap.svelte').then((m) => (ExploreMapComp = m.default));
		}
	});

	// Entity-bound wiki children grouped by type slug (JCE ↔ wiki mapping).
	const entityChildGroups = $derived(
		Object.entries(data.entityChildren ?? {}).filter(([, items]) => items.length > 0)
	);

	// Entity-type presentation for the Related entities cards — icon + label
	// per bound kind (JCE ↔ wiki mapping); FileText is the fallback.
	const ENTITY_TYPE_META: Record<string, { icon: typeof FileText; label: string }> = {
		embassy: { icon: Landmark, label: 'Embassies' },
		visa_route: { icon: Plane, label: 'Visa Routes' },
		organization: { icon: Building2, label: 'Organizations' },
		bank: { icon: Landmark, label: 'Banks' },
		scholarship: { icon: GraduationCap, label: 'Scholarships' },
		course: { icon: BookOpen, label: 'Courses' },
		program: { icon: BookOpen, label: 'Programs' },
		university: { icon: GraduationCap, label: 'Universities' }
	};
	const entityTypeMeta = (slug: string) =>
		ENTITY_TYPE_META[slug] ?? {
		icon: FileText,
		label: slug.replaceAll('_', ' ').replace(/\b\w/g, (ch) => ch.toUpperCase())
	};

	// The canonical category list is scoped to the space type server-side:
	// university spaces get the university set (§80 amendment). These must
	// stay reactive — SvelteKit reuses this component instance across
	// /wiki/{space} navigations, so const snapshots would keep the previous
	// space's categories/templates on screen until a hard refresh.
	type ApiCategory = {
		slug: string;
		label_key: string;
		label: string;
		/** §80 lazy template pages — declared sibling page links under the
		 *  category ({name} substituted server-side). Present only on
		 *  ?space= requests. Nested topic templates carry parent_template_id
		 *  and stay off top-level cards (§80 Wiki Topic Pages). */
		page_templates?: { slug: string; label: string; position: number; parent_template_id?: string }[];
		/** Stub page slug for /wiki/{space}/{page_slug} links. */
		page_slug?: string;
		/** §80 directories — the stub page is the child-space listing. */
		directory?: boolean;
		/** §80 directories — true when the space has no matching
		 *  descendants; the card/tab is hidden. */
		empty?: boolean;
		/** §80 category icon — admin-configured lucide name. */
		icon?: string;
		/** §80 Wiki Types — the category's bound field group. The index
		 *  surface is the overview tab, so the panel/modal scope to the
		 *  overview category's group rather than every class-wide group. */
		field_group_id?: string;
		field_group_slug?: string;
	};
	const apiCategories = $derived<ApiCategory[]>(data.apiCategories ?? []);
	const isUniversityWiki = $derived(data.wikiScope === 'university');
	const isAttractionWiki = $derived(data.wikiScope === 'attraction');

	function categoryDesc(cat: string): string {
		return t(`wiki.category_desc_${cat}`, t('wiki.category_desc_other', 'Guides and resources.'), { name: spaceName });
	}

	function categoryLabel(slug: string): string {
		const c = apiCategories.find((x) => x.slug === slug);
		return t(c?.label_key ?? `wiki.category_${slug}`, c?.label ?? slug.replace(/_/g, ' '));
	}

	const space = $derived(data.spaceDetail?.space ?? null);
	// fetchCtx is browser-only — the block calls the API during init and
	// SvelteKit forbids relative fetch() during SSR.
	const fetchCtx = $derived(
		browser ? { fetch, apiBase: apiBaseUrl, surface: 'main' as const } : undefined
	);
	const spaceName = $derived(
		data.spaceDetail?.space?.name ?? data.index[0]?.space_name ?? data.spaceSlug
	);
	const spaceLevel = $derived(data.spaceDetail?.space?.level ?? '');
	const spaceId = $derived(data.spaceDetail?.space?.id ?? data.index[0]?.space_id ?? '');
	const logoUrl = $derived(data.spaceDetail?.logo_url ?? data.spaceDetail?.space?.logo_url ?? '');
	// Country spaces use the bundled flag as identity artwork — logo_url
	// remains for other space types and unresolvable codes.
	const displayLogo = $derived(spaceLevel === 'country' ? flagUrl(space?.geo_code) ?? logoUrl : logoUrl);

	// §80 Wiki Types — the index is the overview tab (WikiTabs
	// active="overview"), so its fields panel and SuggestEdit scope to the
	// overview category's bound group. Space types without an overview
	// category keep the full entity schema.
	const indexGroup = $derived(apiCategories.find((c) => c.slug === 'overview'));

	// Wiki-content JSON (base64-encoded in the API response) carries the
	// auto-populated {title, extract, description, thumbnail, content_url}.
	const wikiData = $derived.by(() => {
		const raw = space?.wiki_content;
		if (!raw) return null;
		try {
			return typeof raw === 'string' ? JSON.parse(decodeBase64Text(raw)) : raw;
		} catch {
			return null;
		}
	});

	// Only the platform-stored header is rendered here — the auto-populated
	// thumbnail URL points at Wikimedia and would hotlink on every view.
	const heroUrl = $derived(data.spaceDetail?.header_url || '');
	// §80 attractions — the `kind` select value humanized for the hero
	// chip ("historic-site" → "Historic Site"); empty when unset.
	const kindLabel = $derived(
		(data.spaceKind ?? '')
			.replace(/[-_]+/g, ' ')
			.replace(/\b\w/g, (c) => c.toUpperCase())
	);
	const intro = $derived.by(() => {
		const desc = space?.description?.trim();
		if (desc) return desc;
		const raw = wikiData?.extract;
		const extract = typeof raw === 'string' ? raw.trim() : '';
		if (!extract) return '';
		const cut = extract.slice(0, 400);
		const stop = cut.lastIndexOf('. ');
		return (stop > 80 ? cut.slice(0, stop + 1) : cut) + (extract.length > cut.length ? '…' : '');
	});
	const tagline = $derived(
		isUniversityWiki
			? t('wiki.guide_tagline_university', 'Your complete guide to {name} — admissions, programs, tuition, and campus life.', { name: spaceName })
			: isAttractionWiki
				? t('wiki.guide_tagline_attraction', 'Your complete guide to {name} — what to see, hours, entry fees, and how to plan your visit.', { name: spaceName })
				: t('wiki.guide_tagline', 'Your complete guide to living, studying, and building a successful life in {name}.', { name: spaceName })
	);
	// crumbKind — region pages show none: the space is already the top of
	// the declared hierarchy, so a "Region Guides" middle crumb adds noise
	// the geo levels don't have (they label a collection the page sits in).
	const crumbKind = $derived(
		isUniversityWiki
			? t('wiki.breadcrumb_university_guides', 'University Guides')
			: isAttractionWiki
				? t('wiki.breadcrumb_attractions', 'Attractions')
				: spaceLevel === 'region'
					? ''
					: spaceLevel === 'city'
						? t('wiki.breadcrumb_city_guides', 'City Guides')
						: spaceLevel === 'state'
							? t('wiki.breadcrumb_state_guides', 'State Guides')
							: t('wiki.breadcrumb_country_guides', 'Country Guides')
	);

	// Section cards — one card per category (matching the guide design),
	// ordered by the canonical category order; sibling pages within a
	// category surface as sub-links so every page stays reachable.
	interface CardGroup {
		category: string;
		label: string;
		pages: WikiPageIndex[];
		/** §80 lazy template pages — declared slugs with no materialized
		 *  page yet, rendered as discoverable sub-links. */
		templates: { slug: string; label: string }[];
		/** §80 lazy categories — the stub page slug, when the canonical
		 *  category declares one. */
		pageSlug?: string;
		/** §80 directories — the stub is the child listing; the card links
		 *  it rather than a sibling page. */
		directory: boolean;
		/** §80 category icon — admin-configured lucide name override. */
		icon?: string;
	}
	// §80 directories: a directory-mode category with zero matching
	// descendants (empty:true) earns no card — the stub lists nothing.
	const hiddenDirCats = $derived(
		new Set(apiCategories.filter((c) => c.directory && c.empty).map((c) => c.slug))
	);
	// Sidebar related-articles: same empty-directory exclusion — a stub in a
	// hidden category links to a page that can only show "no content yet".
	const sidebarPages = $derived(data.index.filter((p) => !hiddenDirCats.has(p.category)));
	const cardGroups = $derived.by<CardGroup[]>(() => {
		const order = new Map(apiCategories.map((c, i) => [c.slug, i]));
		const groups = new Map<string, WikiPageIndex[]>();
		for (const p of data.index) {
			if (hiddenDirCats.has(p.category)) continue;
			const arr = groups.get(p.category);
			if (arr) arr.push(p);
			else groups.set(p.category, [p]);
		}
		// Every declared category is lazy-resolvable now — a stub-only
		// category still gets a card so its listing/links stay reachable.
		const cats = new Set(groups.keys());
		for (const c of apiCategories) {
			if (c.page_slug && !hiddenDirCats.has(c.slug)) cats.add(c.slug);
		}

		return [...cats].map((category) => {
			const pages = [...groups.get(category) ?? []].sort((a, b) => Number(b.is_featured) - Number(a.is_featured));
			const materialized = new Set(pages.map((p) => p.slug));
			const apiCat = apiCategories.find((c) => c.slug === category);

			const templates = (apiCat?.page_templates ?? []).// §80 Wiki Topic Pages: nested topics are reached through
			// their parent page's composite sections, not the index.
			filter((tm) => !materialized.has(tm.slug) && !tm.parent_template_id).map((tm) => ({ slug: tm.slug, label: tm.label }));

			return {
				category,
				label: categoryLabel(category),
				pages,
				templates,
				pageSlug: apiCat?.page_slug,
				directory: apiCat?.directory ?? false,
				icon: apiCat?.icon
			};
			})
			.sort((a, b) => {
			const ca = order.get(a.category) ?? Number.MAX_SAFE_INTEGER;
			const cb = order.get(b.category) ?? Number.MAX_SAFE_INTEGER;
			return ca !== cb ? ca - cb : a.label.localeCompare(b.label);
		});
	});

	// §80 Hub UX — compare cross-link type: geo levels map directly;
	// universities report level 'custom' so the wiki scope decides.
	const compareType = $derived(compareTypeForLevel(isUniversityWiki ? 'university' : spaceLevel));

	const lastUpdated = $derived.by(() => {
		const ts = data.index
			.map((p) => Date.parse(p.updated_at))
			.filter((v) => Number.isFinite(v));
		if (ts.length === 0) return '';
		// i18n.locale is request-scoped (page.data.locale) so the SSR and
		// hydrated renders agree — `undefined` would use server vs browser
		// default locales and trigger a hydration text mismatch.
		return new Date(Math.max(...ts)).toLocaleDateString(i18n.locale, {
			year: 'numeric',
			month: 'long',
			day: 'numeric'
		});
	});

	const title = $derived(`${spaceName} ${t('wiki.heading')} — ${siteName()}`);
	const description = $derived(intro || t('wiki.index_description'));
	const ogImage = $derived(
		ogMediaUrl(page.url.origin, heroUrl) || ogCardUrl(page.url.origin, `wiki-space:${data.spaceSlug}`)
	);
	const canonicalUrl = $derived(siteOrigin + page.url.pathname);
	// CollectionPage + BreadcrumbList JSON-LD (Section 26 — the space
	// index lists that destination's wiki articles).
	const wikiIndexJsonLd = $derived({
		'@context': 'https://schema.org',
		'@type': 'CollectionPage',
		name: title,
		description,
		url: canonicalUrl
	});
	// BreadcrumbList mirrors the visual chain — Wiki / ancestors… / space —
	// so crawlers see the full geo lineage (region → country → state → city)
	// rather than a flat Home → space pair.
	const wikiIndexBreadcrumbJsonLd = $derived(
		breadcrumbJsonLd([
			{ name: 'Home', path: siteOrigin },
			{ name: t('wiki.heading', 'Wiki'), path: `${siteOrigin}/wiki` },
			{ name: t('wiki.destinations_crumb', 'Destinations'), path: `${siteOrigin}/wiki/destinations` },
			...(data.ancestors ?? []).map((anc) => ({
				name: anc.name,
				path: `${siteOrigin}/wiki/${encodeURIComponent(anc.slug)}`
			})),
			{ name: spaceName, path: canonicalUrl }
		])
	);
	const wikiEnabled = $derived(data.features?.['wiki.enabled'] !== false);
	// §80 Super-Admin Direct Publish — `*` wildcard counts as wiki.edit.
	const canCreate = $derived(
		data.authed &&
			(data.userPermissions?.includes('wiki.edit') === true ||
				data.userPermissions?.includes('*') === true)
	);

	// §80 community field ops — the space itself is a community-editable
	// entity; its field groups render as a data panel below the guide cards.
	const structuredEditsOn = $derived(
		wikiEnabled && data.features?.['wiki.structured_edits'] === true
	);

	// "Save" follows the destination space (POST/DELETE /spaces/{slug}/follow)
	// with optimistic UI + rollback — same toggle as the space page header.
	let saved = $state(false);
	let savePending = $state(false);
	// Wiki-only explainer after a /spaces/[slug] redirect — dismissible,
	// client-side only.
	let showWikiOnlyBanner = $state(true);

	// Re-seed viewer-scoped state when the loaded space changes — the same
	// component instance is reused on /wiki/{a} → /wiki/{b} navigations.
	$effect(() => {
		void data.spaceSlug;
		saved = data.spaceDetail?.is_following ?? false;
		showWikiOnlyBanner = true;
	});

	async function toggleSave() {
		if (savePending || !space) return;
		if (!await requireAuthOrRedirect()) return;
		const was = saved;
		saved = !was;
		savePending = true;
		const res = was
			? await api.delete<{ following: boolean }>(`/spaces/${encodeURIComponent(space.slug)}/follow`)
			: await api.post<{ following: boolean }>(`/spaces/${encodeURIComponent(space.slug)}/follow`);
		if (res.error) {
			saved = was;
		} else if (typeof res.data?.following === 'boolean') {
			saved = res.data.following;
		}
		savePending = false;
	}
</script>

<SeoHead
	{title}
	{description}
	canonical={canonicalUrl}
	{ogImage}
	robots={data.loadError ? 'noindex,nofollow' : data.indexable === false ? 'noindex,follow' : ''}
	jsonLd={[wikiIndexJsonLd, wikiIndexBreadcrumbJsonLd]}
/>

<SetSidebar>
	<WikiSidebar
		spaceSlug={data.spaceSlug}
		spaceName={spaceName}
		spaceId={spaceId}
		spaceLevel={spaceLevel}
		pages={sidebarPages}
		wikiOnly={data.spaceDetail?.wiki_only ?? false}
	/>
</SetSidebar>

<div class="mx-auto w-full max-w-full">
	<!-- Breadcrumb + actions -->
	<div class="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--color-border)] px-4 py-2.5 sm:px-6" style="margin-inline: max(1rem, calc((100% - 48rem)/2))">
		<nav aria-label={t('a11y.breadcrumb', 'Breadcrumb')} class="min-w-0 text-xs text-[var(--color-muted)]">
			<ol class="flex items-center gap-1.5">
				<li>
					<a href="/wiki" class="transition-colors hover:text-[var(--color-text)]">
						{t('wiki.heading', 'Wiki')}
					</a>
				</li>
				<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
				<li>
					<a href="/wiki/destinations" class="transition-colors hover:text-[var(--color-text)]">
						{t('wiki.destinations_crumb', 'Destinations')}
					</a>
				</li>
				{#if data.ancestors?.length}
					{#each data.ancestors as anc (anc.slug)}
						<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
						<li>
							<a
								href="/wiki/{encodeURIComponent(anc.slug)}"
								class="truncate transition-colors hover:text-[var(--color-text)]"
							>
								{anc.name}
							</a>
						</li>
					{/each}
				{:else if crumbKind}
					<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
					<li>{crumbKind}</li>
				{/if}
				<li aria-hidden="true"><ChevronRight class="rtl:-scale-x-100" size={12} /></li>
				<li class="truncate font-medium text-[var(--color-text)]">{spaceName}</li>
			</ol>
		</nav>
		{#if data.ancestorsAlt?.length}
			<!-- §80 multi-parent spaces: the alternate parent links not picked
			     into the breadcrumb chain ("also under X"). -->
			<p class="min-w-0 text-xs text-[var(--color-muted)]">
				{t('wiki.also_under', 'Also under:')}
				{#each data.ancestorsAlt as alt, i (alt.slug)}
					{#if i > 0},
					{/if}<a
						href="/wiki/{encodeURIComponent(alt.slug)}"
						class="transition-colors hover:text-[var(--color-text)]"
					>{alt.name}</a>
				{/each}
			</p>
		{/if}
		<div class="flex shrink-0 items-center gap-2">
			{#if canCreate && data.index.length > 0}
				<a
					href="/wiki/{encodeURIComponent(data.spaceSlug)}/create"
					class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-1.5 text-xs font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				>
					<Plus size={14} /> {t('wiki.create_page', 'New page')}
				</a>
			{/if}
			<button
				type="button"
				onclick={toggleSave}
				disabled={savePending || !space}
				aria-pressed={saved}
				class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-1.5 text-xs font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)] disabled:opacity-50"
			>
				{#if saved}
					<BookmarkCheck size={14} class="text-[var(--color-primary-text)]" />
					{t('wiki.saved', 'Saved')}
				{:else}
					<Bookmark size={14} />
					{t('wiki.save', 'Save')}
				{/if}
			</button>
			<ShareButton
				url={page.url.href}
				title={spaceName}
				class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-1.5 text-xs font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				size={14}
			/>
		</div>
	</div>

	<!-- Title block: flag/logo + name + tagline -->
	{#if data.fromSpace && data.spaceDetail?.wiki_only && showWikiOnlyBanner}
		<div class="mt-4 flex items-start gap-3 rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4" style="margin-inline: max(1rem, calc((100% - 48rem)/2))">
			<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)]">
				<BookOpen size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			</span>
			<span class="min-w-0 flex-1">
				<span class="block text-sm font-semibold text-[var(--color-text)]">
					{t('wiki.wiki_only_banner_title', 'This place lives on the wiki')}
				</span>
				<span class="block text-xs text-[var(--color-muted)]">
					{t('wiki.wiki_only_banner_body', '{name} is a wiki-only place — guides and facts live here instead of a community feed.', { name: spaceName })}
				</span>
			</span>
			<button
				type="button"
				onclick={() => showWikiOnlyBanner = false}
				aria-label={t('common.dismiss', 'Dismiss')}
				class="inline-flex shrink-0 items-center rounded-[var(--radius)] border border-[var(--color-border)] p-1.5 text-[var(--color-muted)] transition-colors hover:bg-[var(--color-surface-subtle)] hover:text-[var(--color-text)]"
			>
				<X size={14} aria-hidden="true" />
			</button>
		</div>
	{/if}
	<!-- §16/§80 — hero slot leads the page: the contextual explore map
	     replaces the static cover photo when the space's geo resolves
	     (never stacked); the badge/title block overlaps whichever renders. -->
	{#if space && wikiEnabled && !data.loadError && (heroUrl || (space.geo_code && ExploreMapComp))}
		<div class="mx-auto w-full max-w-3xl px-4 pt-4">
			{#if space.geo_code && ExploreMapComp}
				<ExploreMapComp
					space={space}
					fetchCtx={fetchCtx}
					countryCode={data.countryGeoCode}
					stateCode={data.stateGeoCode}
				/>
			{:else if heroUrl}
				<button
					type="button"
					class="group relative block w-full cursor-zoom-in overflow-hidden rounded-2xl border border-[var(--color-border)]"
					onclick={() => openLightbox([{ id: `wiki-hero-${spaceId}`, url: heroUrl, alt_text: spaceName }])}
					aria-label={t('lightbox.view_image', 'View image')}
				>
					<img
						src={heroUrl}
						alt={spaceName}
						class="h-44 w-full object-cover sm:h-64"
					/>
					<span class="pointer-events-none absolute inset-0 bg-gradient-to-t from-black/45 via-transparent to-transparent" aria-hidden="true"></span>
					<span
						class="absolute end-3 top-3 grid h-8 w-8 place-items-center rounded-full bg-black/55 text-white opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100"
					>
						<Maximize2 size={15} />
					</span>
				</button>
			{/if}
		</div>
	{/if}

	<div class="mx-auto flex w-full max-w-3xl items-start gap-3 px-4 pt-5">
		{#if displayLogo}
			{@const heroPresent = !!(space && wikiEnabled && !data.loadError && (heroUrl || (space.geo_code && ExploreMapComp)))}
			<img
				src={displayLogo}
				alt=""
				class="shrink-0 rounded-[var(--radius)] border border-[var(--color-border)] object-cover {heroPresent
					? 'relative z-[1] -mt-9 ms-1 h-14 w-14 ring-2 ring-[var(--color-surface)]'
					: 'h-11 w-11'}"
			/>
		{/if}
		<div class="min-w-0">
			<div class="flex flex-wrap items-center gap-2">
				<h1 class="text-2xl font-semibold text-[var(--color-text)]">{spaceName}</h1>
				{#if kindLabel}
					<span
						class="inline-flex items-center rounded-full border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-2 py-0.5 text-[11px] font-medium text-[var(--color-muted)]"
					>
						{kindLabel}
					</span>
				{/if}
			</div>
			<p class="mt-0.5 text-sm text-[var(--color-muted)]">{tagline}</p>
			{#if data.index.length > 0}
				<p class="mt-1 text-xs text-[var(--color-muted)]">
					{t(data.index.length === 1 ? 'wiki.guides_count_one' : 'wiki.guides_count', data.index.length === 1 ? '{count} guide' : '{count} guides', { count: data.index.length })}{#if lastUpdated} · {t('wiki.updated_on', 'Updated {date}', { date: lastUpdated })}{/if}
				</p>
			{/if}
		</div>
	</div>

	<!-- Category tab strip -->
	<div class="sticky top-0 z-[15] mx-auto w-full max-w-3xl px-1 sm:px-3">
		<WikiTabs spaceSlug={data.spaceSlug} categories={apiCategories} pages={data.index} active="overview" />
	</div>

	<div class="isolate mx-auto w-full max-w-3xl px-4 pb-8">
		<!-- §80 attractions — full-width gallery strip under the hero when a
		     media field (e.g. the overview group's "gallery") has values. -->
		{#if structuredEditsOn && spaceId && !data.loadError}
			<WikiGalleryStrip entityId={spaceId} />
		{/if}

		{#if !wikiEnabled && data.loadError}
			<div class="mt-6">
				<EmptyState
					icon={BookOpen}
					title={t('wiki.coming_soon', 'Wiki is not enabled for this destination')}
					body={t('wiki.coming_soon_body', 'Wiki is currently disabled. Please check back later.')}
					action={{ label: t('wiki.back_to_index', 'Back'), href: '/wiki' }}
				/>
			</div>
		{:else if data.loadError}
			<div class="mt-6 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-4 py-3 text-sm text-[var(--color-text-subtle)]">
				{t('wiki.load_error', 'Wiki could not be loaded.')}
			</div>
		{:else if cardGroups.length === 0}
			<div class="mt-6">
				<EmptyState
					icon={BookOpen}
					title={t('wiki.empty_title', 'No wiki pages yet')}
					body={t('wiki.empty_body', "This space doesn't have any wiki pages yet.")}
					action={canCreate ? { label: t('wiki.create_first_page', 'Create the first page'), href: `/wiki/${encodeURIComponent(data.spaceSlug)}/create` } : undefined}
				/>
			</div>
		{:else}
			{#if intro}
				<p class="mt-4 max-w-3xl text-sm leading-relaxed text-[var(--color-text)]">{intro}</p>
			{/if}

			{#if spaceId}
				<!-- §80 Hub UX — quick facts once right after the intro on
				     mobile (the rail hides below 1280px); the rest of the rail
				     cards render at the bottom via WikiMobileRail. The
				     getEntityFields browser cache makes the double mount free. -->
				<div class="mt-4 xl:hidden">
					<WikiQuickFacts entityType="space" entityId={spaceId} />
				</div>
			{/if}

			<!-- Guest surface: nothing published → friendly empty state,
			     not a 404. -->
			{#if data.guestEmpty}
				<div class="mt-5">
					<EmptyState
						icon={BookOpen}
						title={t('wiki.guest_empty_title', 'Guides are coming soon')}
						body={t('wiki.guest_empty_body', 'Community guides for {name} are being written. Check back soon, or sign in to contribute.', { name: spaceName })}
					/>
				</div>
			{:else}
			{#if data.guideSample.length > 0}
				<section class="mt-5 rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
					<div class="mb-3 flex items-center justify-between gap-3">
						<div>
							<h2 class="flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
								<BookOpen size={17} class="text-[var(--color-primary-text)]" aria-hidden="true" />
								{t('wiki.step_by_step_guides', 'Step-by-step guides')}
							</h2>
							<p class="mt-0.5 text-xs text-[var(--color-muted)]">{t('wiki.step_by_step_guides_body', 'Practical playbooks for what to do next in {name}.', { name: spaceName })}</p>
						</div>
						<a href="/wiki/{encodeURIComponent(data.spaceSlug)}/guides" class="inline-flex shrink-0 items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline">
							{t('wiki.view_all_guides', 'View all guides')}
							<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
						</a>
					</div>
					<div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
						{#each data.guideSample as guide (guide.id)}
							<ContentGridCard item={guideToFeedItem(guide)} />
						{/each}
					</div>
				</section>
			{/if}

			<!-- §80 Hub UX — readiness cross-link after the guides sample. -->
			{#if data.guideSample.length > 0}
				<div class="mt-5">
					<WikiAssessmentCta variant="card" />
				</div>
			{/if}

			<!-- Section cards — one per category; sibling pages as sub-links -->
			<div class="mt-5 divide-y divide-[var(--color-border)] rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)]">
				{#each cardGroups as group (group.category)}
					<!-- Guest surface: a prose-category card whose links all
					     dead-end at stub pages is hidden entirely; directory cards
					     stay (the listing page is public content). -->
					{#if !data.isGuest || group.directory || group.pages.length > 0}
					{@const Icon = categoryIconResolved(group.category, group.icon)}
					{@const tint = categoryTint(group.category)}
					{@const first = group.pages[0]}
					<!-- Directory cards link the stub (the child listing); others
					     prefer a materialized page, then the first lazy template. -->
					{@const firstSlug = group.directory && group.pageSlug
						? group.pageSlug
						: first?.slug ?? group.templates[0]?.slug ?? group.pageSlug ?? ''}
					<!-- §43 crawl gate — nofollow when the card target has no
					     materialized page (directory stub, lazy template) or is a
					     thin page under the word floor; a stub slug that was since
					     materialized keeps its own indexable flag. -->
							{@const linkedPage = group.pages.find((pg) => pg.slug === firstSlug)}
							{@const firstNofollow = linkedPage ? linkedPage.indexable === false : true}
							<div>
								<a
									href="/wiki/{encodeURIComponent(data.spaceSlug)}/{encodeURIComponent(firstSlug)}"
									rel={firstNofollow ? 'nofollow' : undefined}
									class="flex items-center gap-3.5 px-4 py-4 transition-colors hover:bg-[var(--color-surface-subtle)] active:scale-[0.99]"
								>
									<span
										class="grid h-10 w-10 shrink-0 place-items-center rounded-full"
										style="background: {tint.bg}; color: {tint.fg}"
							>
								<Icon size={18} aria-hidden="true" />
							</span>
									<span class="min-w-0 flex-1">
								<span class="flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
											{group.label}
											<span class="rounded-full bg-[var(--color-surface-subtle)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--color-muted)]">{group.pages.length + group.templates.length}</span>
											{#if first?.is_featured}
										<Star size={12} class="shrink-0 text-[var(--color-warning)]" role="img" aria-label={t('wiki.featured', 'Featured')} />
											{/if}
											{#if first?.is_locked}
										<Lock size={12} class="shrink-0 text-[var(--color-muted)]" role="img" aria-label={t('wiki.locked', 'Locked')} />
											{/if}
											{#if structuredEditsOn && group.pages.some((p) => p.data_entity_type)}
												<span
													class="inline-flex items-center gap-1 rounded bg-[var(--color-surface-subtle)] px-1.5 py-0.5 text-[10px] font-medium uppercase text-[var(--color-muted)]"
													title={t('wiki.data_badge_hint', 'Includes community-editable data')}
												>
											<Table2 size={10} /> {t('wiki.data_badge', 'Data')}
												</span>
											{/if}
										</span>

										<span
											class="mt-0.5 line-clamp-2 block text-xs text-[var(--color-muted)]"
										>{categoryDesc(group.category)}</span>
									</span>

									<ChevronRight
										size={18}
										class="shrink-0 text-[var(--color-muted)] rtl:-scale-x-100"
										aria-hidden="true"
									/>
								</a>
								{#if group.pages.length > 1 || group.templates.length > 0}
							<div class="flex flex-wrap items-center gap-1.5 border-t border-[var(--color-border)] px-4 py-2.5 ps-[4.25rem]">
										{#each group.pages.slice(1) as p (p.id)}
											<a
												href="/wiki/{encodeURIComponent(data.spaceSlug)}/{encodeURIComponent(p.slug)}"
												rel={p.indexable === false ? 'nofollow' : undefined}
												class="inline-flex items-center gap-1 rounded-full bg-[var(--color-surface-subtle)] px-2.5 py-1 text-xs text-[var(--color-text)] transition-colors hover:text-[var(--color-primary-text)]"
											>
												{p.title} 
												{#if p.is_locked}
											<Lock size={10} class="shrink-0 text-[var(--color-muted)]" role="img" aria-label={t('wiki.locked', 'Locked')} />
												{/if}
											</a>
										{/each}
										{#each group.templates as tm (tm.slug)}
											{#if !data.isGuest}
												<a
													href="/wiki/{encodeURIComponent(data.spaceSlug)}/{encodeURIComponent(tm.slug)}"
													rel="nofollow"
													class="inline-flex items-center gap-1 rounded-full border border-dashed border-[var(--color-border)] px-2.5 py-1 text-xs text-[var(--color-muted)] transition-colors hover:text-[var(--color-primary-text)]"
									>
										{tm.label}
									</a>
											{/if}
										{/each}
									</div>
								{/if}
							</div>
						{/if}
					{/each}
				</div>
			{/if}

			<!-- Community CTA — hidden on wiki-only spaces (attractions):
			     "Ask a Question" opens a question-type thread composer
			     pre-scoped to this destination's space. -->
			{#if !data.spaceDetail?.wiki_only}
			<div class="mt-6 flex flex-wrap items-center gap-3 rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
				<span class="grid h-10 w-10 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)]">
					<CircleHelp size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
					</span>
					<span class="min-w-0 flex-1">
						<span
							class="block text-sm font-semibold text-[var(--color-text)]"
						>{t('wiki.still_have_questions', 'Still have questions about {name}?', { name: spaceName })}</span>

						<span class="block text-xs text-[var(--color-muted)]">{t('wiki.community_help', 'Our community and expert advisors are here to help.')}</span>
					</span>

					<a
						href="/thread/{encodeURIComponent(data.spaceSlug)}/new?type=question"
						class="inline-flex shrink-0 items-center rounded-[var(--radius)] border border-[var(--color-border)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
				>
					{t('wiki.ask_a_question', 'Ask a Question')}
				</a>
				</div>
			{/if}
		{/if}

		{#if lastUpdated}
			<p class="mt-4 text-xs text-[var(--color-muted)]">
				{t('wiki.last_updated', 'Last updated: {date}', { date: lastUpdated })}
			</p>
		{/if}

		{#if structuredEditsOn && spaceId && !data.loadError}
			<EntityFieldsPanel
				entityType="space"
				entityId={spaceId}
				title={t('wiki.space_data_title', '{name} data', { name: spaceName })}
				groupId={indexGroup?.field_group_id}
				groupSlug={indexGroup?.field_group_slug}
			/>
		{/if}

		<!-- §80 Hub UX — compare cross-link matching the mockups; only when
		     the space's level maps to a compare workspace type. -->
		{#if compareType && spaceId}
			<a
				href="/compare?type={compareType}&preselect={spaceId}"
				class="mt-3 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] transition-colors hover:underline"
			>
				{t('wiki.compare_crosslink', 'Compare with other {type} ›', { type: t(`wiki.compare_type_${compareType}`, compareType) })}
			</a>
		{/if}
	
		{#if entityChildGroups.length > 0}
			<section class="mt-6 space-y-4">
				<h2 class="text-sm font-semibold uppercase tracking-wide text-[var(--color-muted)]">{t('wiki.related_entities', 'Related entities')}</h2>
				{#each entityChildGroups as [typeSlug, items] (typeSlug)}
					{@const meta = entityTypeMeta(typeSlug)}
					<div class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
						<h3 class="mb-3 flex items-center gap-2 text-xs font-semibold uppercase tracking-wide text-[var(--color-muted)]">
							<meta.icon size={14} class="text-[var(--color-primary-text)]" />
							{t(`wiki.related_${typeSlug}`, meta.label)}
							<span class="rounded-full bg-[var(--color-surface-subtle)] px-1.5 py-0.5 text-[10px] font-medium normal-case text-[var(--color-muted)]">{items.length}</span>
						</h3>
						<ul class="grid gap-2 sm:grid-cols-2">
							{#each items as child (child.id)}
								<li>
									<a
										href="/wiki/e/{typeSlug}/{child.slug}/overview"
										rel={child.indexable === false ? 'nofollow' : undefined}
										class="group flex items-center gap-3 rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2.5 transition-colors hover:border-[var(--color-primary)]/40 hover:bg-[var(--color-surface-subtle)]"
									>
										<span class="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-[var(--color-primary)]/10 text-[var(--color-primary-text)]">
											<meta.icon size={15} />
										</span>
										<span class="min-w-0 flex-1">
											<span class="block truncate text-sm font-medium text-[var(--color-text)]">{child.name}</span>
											{#if child.discriminator}
												<span class="block truncate text-xs capitalize text-[var(--color-muted)]">{child.discriminator.replaceAll('_', ' ')}</span>
											{/if}
										</span>
										<ArrowRight size={14} class="shrink-0 text-[var(--color-muted)] transition-transform group-hover:translate-x-0.5 group-hover:text-[var(--color-primary-text)] rtl:-scale-x-100 rtl:group-hover:-translate-x-0.5" />
									</a>
								</li>
							{/each}
						</ul>
					</div>
				{/each}
			</section>
		{/if}

		<!-- §80 Hub UX mobile rail rescue — inline card fallbacks for the
		     rail the shell hides below 1280px. Pure-CSS visibility; the
		     fetch caches make double-mounting free. Rendered bare inside
		     the content column — a centered/padded wrapper here double-
		     insets the cards against the content above them. -->
		<WikiMobileRail
			spaceSlug={data.spaceSlug}
			spaceName={spaceName}
			spaceId={spaceId}
			spaceLevel={spaceLevel}
			pages={sidebarPages}
			guides={data.guideSample ?? []}
			includeQuickFacts={false}
		/>
</div>
</div>
