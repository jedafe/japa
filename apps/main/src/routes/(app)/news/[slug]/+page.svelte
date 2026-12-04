<script lang="ts">
	// News single page at /news/{slug} — canonical route for content_type
	// 'news' (§14 news route family, ADR-058). Shares the generic article
	// layout, including the structured news-details card.
	import ContentArticlePage from '#lib/components/content/ContentArticlePage.svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();
</script>

<ContentArticlePage {data} />
