<script lang="ts">
	// Product review single page at /review/{slug} — canonical route for
	// content_type 'review' (§14 review amendment, ADR-058). The shared article
	// layout renders the provider CTA card with author-attributed click-throughs.
	import ContentArticlePage from '#lib/components/content/ContentArticlePage.svelte';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();
</script>

<ContentArticlePage {data} />
