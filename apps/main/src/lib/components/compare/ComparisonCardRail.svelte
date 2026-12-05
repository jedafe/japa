<script lang="ts">
	/**
	 * ComparisonCardRail — /comparisons section rail (Trending, Popular).
	 * Thin wrapper over the shared CardRail: the public API is unchanged,
	 * the scroller mechanics (RTL, edge gates, snap) live in ui/CardRail.
	 */
	import CardRail from '../ui/CardRail.svelte';
	import ComparisonVsCard from './ComparisonVsCard.svelte';
	import { badgeFor, type CompareBadgeKind } from './compareBadge.js';
	import type { JCEComparisonSummary } from '#lib/types/jce.js';

	let {
		heading,
		items,
		authed = false,
		badgeOf = (item: JCEComparisonSummary) => badgeFor(item)
	}: {
		heading: string;
		items: JCEComparisonSummary[];
		authed?: boolean;
		badgeOf?: (item: JCEComparisonSummary, index: number) => CompareBadgeKind;
	} = $props();
</script>

<CardRail {heading} keyedItems={items} ariaLabel={heading}>
	{#snippet item(comparison: JCEComparisonSummary, i: number)}
		<ComparisonVsCard summary={comparison} badge={badgeOf(comparison, i)} {authed} class="w-full" />
	{/snippet}
</CardRail>
