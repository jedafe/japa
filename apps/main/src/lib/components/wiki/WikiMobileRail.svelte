<script lang="ts">
	/**
	 * WikiMobileRail — inline fallbacks for the right-rail cards the app
	 * shell hides below 1280px (§80 Hub UX mobile rail rescue). Rendered
	 * once at the end of the content column inside an xl:hidden wrapper.
	 *
	 * Visibility is pure CSS and fetches are cache-deduped (quick facts via
	 * getEntityFields' browser cache, popular places via the card's
	 * slug-keyed promise cache; guides/related are prop-driven), so both
	 * instances may mount with zero extra network cost versus the rail
	 * alone — no JS gating to go stale across resizes.
	 */
	import WikiQuickFacts from './WikiQuickFacts.svelte';
	import WikiGuidesCard from './WikiGuidesCard.svelte';
	import WikiRelatedCard from './WikiRelatedCard.svelte';
	import WikiPopularPlacesCard from './WikiPopularPlacesCard.svelte';
	import type { WikiPageIndex } from '#lib/types/index.js';
	import type { GuideListItem } from '#lib/types/content.js';

	let {
		spaceSlug,
		spaceName,
		spaceId = '',
		spaceLevel = '',
		pages = [],
		guides = [],
		currentPageSlug = '',
		includeQuickFacts = true
	}: {
		spaceSlug: string;
		spaceName: string;
		spaceId?: string;
		spaceLevel?: string;
		pages?: WikiPageIndex[];
		guides?: GuideListItem[];
		currentPageSlug?: string;
		/** False on the space index — quick facts already render once right
		 *  after the intro there (§80 Hub UX), so the bottom rail carries
		 *  only the remaining cards. */
		includeQuickFacts?: boolean;
	} = $props();
</script>

<div class="mt-6 space-y-4 xl:hidden">
	{#if spaceId && includeQuickFacts}
		<WikiQuickFacts entityType="space" entityId={spaceId} />
	{/if}
	<WikiGuidesCard {spaceSlug} {spaceName} {guides} />
	<WikiRelatedCard {spaceSlug} {pages} {currentPageSlug} />
	<WikiPopularPlacesCard {spaceSlug} {spaceLevel} />
</div>
