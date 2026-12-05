<script module lang="ts">
	import { api } from '#lib/api/client.js';
	import type { WikiDestination } from '#lib/types/index.js';

	// Truly module-level promise cache — keyed by slug, shared across every
	// mounted instance (the rail copy and the xl:hidden inline copy both
	// mount on desktop, so a per-instance map double-fetches exactly what
	// this cache exists to prevent). Entries expire after the TTL — wiki
	// page counts drift as revisions are approved, so an immortal cache
	// would serve stale rankings for the whole tab session (the
	// getEntityFields TTL pattern). Failures are evicted so a later mount
	// can retry.
	const PLACES_CACHE_TTL_MS = 300_000;
	const placesCache = new Map<string, { promise: Promise<WikiDestination[]>; ts: number }>();

	async function fetchDestinations(params: Record<string, string>): Promise<WikiDestination[]> {
		const res = await api.get<WikiDestination[]>(
			`/wiki/destinations?${new URLSearchParams(params).toString()}`
		);
		return res.data ?? [];
	}

	// "Popular" = most wiki content; ties break alphabetically for stability.
	function sortPlaces(list: WikiDestination[]): WikiDestination[] {
		return [...list].sort(
			(a, b) => b.page_count - a.page_count || a.name.localeCompare(b.name)
		);
	}

	function fetchPlaces(slug: string): Promise<WikiDestination[]> {
		const hit = placesCache.get(slug);
		if (hit && Date.now() - hit.ts < PLACES_CACHE_TTL_MS) {
			return hit.promise;
		}
		const promise = (async () => {
			// The ?within= filter resolves the whole subtree in ONE call —
			// cities of a state, or cities of every state under a country.
			// When no city wikis exist we fall back to the space's direct
			// children (states/regions with pages).
			let places = await fetchDestinations({ within: slug, level: 'city' });
			if (places.length === 0) places = await fetchDestinations({ parent: slug });
			return sortPlaces(places);
		})();
		placesCache.set(slug, { promise, ts: Date.now() });
		// Never cache failures — but only evict when THIS promise is still the
		// cached one, or a slow failure could clobber a newer retry's entry.
		promise.catch(() => {
			if (placesCache.get(slug)?.promise === promise) placesCache.delete(slug);
		});
		return promise;
	}
</script>

<script lang="ts">
	/**
	 * WikiPopularPlacesCard — popular-cities rail card extracted from
	 * WikiSidebar (§80 Hub UX mobile rail rescue). Owns the client fetch
	 * (?within= then ?parent= fallback) behind a module-level slug-keyed
	 * promise cache so the rail instance and the inline mobile instance
	 * never double-fetch. Self-hides when empty or non-geo.
	 */
	import { ArrowRight, MapPin } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';

	let {
		spaceSlug,
		spaceLevel = ''
	}: {
		spaceSlug: string;
		spaceLevel?: string;
	} = $props();

	const isGeoSpace = $derived(spaceLevel === 'country' || spaceLevel === 'state');
	let cities = $state<WikiDestination[]>([]);

	$effect(() => {
		// Non-geo spaces have no popular-places rail — clear the previous
		// space's list (this component persists across wiki navigations).
		if (!isGeoSpace) {
			cities = [];
			return;
		}
		let cancelled = false;
		const slug = spaceSlug;

		fetchPlaces(slug)
			.then((places) => {
				if (!cancelled) cities = places;
			})
			.catch(() => {
				if (!cancelled) cities = [];
			});

		return () => {
			cancelled = true;
		};
	});

	const placesLabel = $derived(
		cities[0]?.level === 'city'
			? t('wiki.popular_cities', 'Popular Cities')
			: t('wiki.popular_places', 'Popular Places')
	);
	const seeAllLabel = $derived(
		cities[0]?.level === 'city'
			? t('wiki.see_all_cities', 'See all cities')
			: t('wiki.see_all', 'See all')
	);
</script>

{#if cities.length > 0}
	<section class="rounded-[12px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
		<h2 class="mb-2 flex items-center gap-2 text-sm font-semibold text-[var(--color-text)]">
			<MapPin size={18} class="text-[var(--color-primary-text)]" aria-hidden="true" />
			{placesLabel}
		</h2>
		<ul class="divide-y divide-[var(--color-border)]">
			{#each cities.slice(0, 5) as city (city.slug)}
				<li>
					<a
						href="/wiki/{encodeURIComponent(city.slug)}"
						class="flex items-center gap-2.5 py-2 transition-colors"
					>
						<span
							class="grid h-8 w-8 shrink-0 place-items-center rounded-[var(--radius)] bg-[var(--color-surface-subtle)]"
						>
							<MapPin size={14} class="text-[var(--color-muted)]" aria-hidden="true" />
						</span>
						<span class="min-w-0">
							<span class="block truncate text-sm font-medium text-[var(--color-text)]">
								{city.name}
							</span>
							{#if city.geo_code}
								<span class="block truncate text-xs text-[var(--color-muted)]">{city.geo_code}</span>
							{/if}
						</span>
					</a>
				</li>
			{/each}
		</ul>
		{#if cities.length > 5}
			<a
				href="/wiki/destinations"
				class="mt-2 inline-flex items-center gap-1 text-sm font-medium text-[var(--color-primary-text)] hover:underline"
			>
				{seeAllLabel}
				<ArrowRight class="rtl:-scale-x-100" size={14} aria-hidden="true" />
			</a>
		{/if}
	</section>
{/if}
