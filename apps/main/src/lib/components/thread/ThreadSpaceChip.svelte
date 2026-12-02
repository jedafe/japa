<script lang="ts">
	import EntityHoverChip from '#lib/components/ui/EntityHoverChip.svelte';

	interface Props {
		id?: string | null;
		slug?: string | null;
		name: string;
	}

	let { id, slug, name }: Props = $props();
</script>

<div class="mb-3 sm:hidden">
	{#if slug && id}
		<EntityHoverChip type="space" {id} {slug} {name} />
	{:else}
		<span class="inline-flex max-w-full items-center gap-1.5 rounded-full bg-[var(--color-surface-subtle)] px-2 py-1 text-xs font-medium text-[var(--color-text-subtle)]">
			<span class="grid h-4 w-4 shrink-0 place-items-center rounded-full bg-[var(--color-primary)] text-[8px] font-semibold text-[var(--color-primary-contrast)]">
				{name.slice(0, 1).toUpperCase()}
			</span>
			<span class="truncate">{name}</span>
		</span>
	{/if}
</div>
