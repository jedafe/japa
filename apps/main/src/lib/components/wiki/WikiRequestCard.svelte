<script lang="ts">
	/**
	 * WikiRequestCard — the request-a-guide/destination strip (§80 Hub UX).
	 * Extracted from the /wiki landing verbatim and parameterized so the
	 * directory can ask for destinations over the SAME feedback mechanism.
	 */
	import { MessageSquarePlus } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';

	let { kind = 'guide' }: { kind?: 'guide' | 'destination' } = $props();

	const titleKey = $derived(kind === 'destination' ? 'wiki.request_destination_title' : 'wiki.request_guide_title');
	const bodyKey = $derived(kind === 'destination' ? 'wiki.request_destination_body' : 'wiki.request_guide_body');
	const ctaKey = $derived(kind === 'destination' ? 'wiki.request_destination_cta' : 'wiki.request_guide_cta');
</script>

<div
	class="flex items-center justify-between gap-3 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4"
>
	<div>
		<p class="text-xs font-medium text-[var(--color-text)] sm:text-sm">
			{t(titleKey, "Can't find what you need?")}
		</p>
		<p class="mt-0.5 text-[11px] text-[var(--color-muted)] sm:text-xs">
			{#if kind === 'destination'}
				{t(bodyKey, 'Tell us which destination to cover next.')}
			{:else}
				{t(bodyKey, 'Tell us which destination or topic to cover next.')}
			{/if}
		</p>
	</div>
	<a
		href="/feedback"
		class="inline-flex shrink-0 items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-1.5 text-sm text-[var(--color-text)] transition-colors hover:border-[var(--color-primary)] hover:text-[var(--color-primary-text)]"
	>
		<MessageSquarePlus size={15} />
		{#if kind === 'destination'}
			{t(ctaKey, 'Request a destination')}
		{:else}
			{t(ctaKey, 'Request a guide')}
		{/if}
	</a>
</div>
