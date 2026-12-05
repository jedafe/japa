<script lang="ts">
	/** Generic category tile: tinted icon chip, name, subtitle, optional
	 *  count, trailing chevron. Extracted from the compare landing for reuse
	 *  across directory surfaces (compare, wiki topics, §80 Hub UX). */
	import { Check, ChevronRight } from 'lucide-svelte';
	import type { Component } from 'svelte';

	let {
		icon: Icon,
		tint,
		name,
		subtitle = '',
		description = '',
		count,
		href,
		selected = false,
		layout = 'row',
		class: className = ''
	}: {
		icon: Component;
		tint: string;
		name: string;
		subtitle?: string;
		/** Optional second line under the subtitle (§80 topics index — the
		 *  keyed topic description; the subtitle carries the counts). */
		description?: string;
		count?: number | string;
		href: string;
		selected?: boolean;
		/** 'row' — icon/text/chevron inline (compare, dialogs). 'stacked' —
		 *  the §80 hub tile: icon+name header row, full-width description,
		 *  primary-colored count on its own line, no chevron. */
		layout?: 'row' | 'stacked';
		class?: string;
	} = $props();

	// In the "All categories" dialog the tile for the workspace's current
	// category is marked selected — scroll it into view since the dialog's
	// grid overflows on narrow screens.
	function scrollSelected(node: HTMLElement) {
		if (!selected) return;
		requestAnimationFrame(() => node.scrollIntoView({ block: 'nearest' }));
	}
</script>

{#if layout === 'stacked'}
<a
	{href}
	class="group block rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 transition-colors hover:bg-[var(--color-surface-subtle)] {className}"
>
	<span class="flex items-center gap-3">
		<span
			class="grid h-10 w-10 shrink-0 place-items-center rounded-[var(--radius)]"
			style="background: color-mix(in srgb, {tint} 14%, transparent); color: {tint}"
		>
			<Icon size={20} />
		</span>
		<span class="min-w-0 font-semibold text-[var(--color-text)]">{name}</span>
	</span>
	{#if subtitle}
		<span class="mt-2 block line-clamp-2 text-xs text-[var(--color-muted)] sm:text-sm">{subtitle}</span>
	{/if}
	{#if count !== undefined}
		<span class="mt-1.5 block text-xs font-semibold text-[var(--color-primary-text)]">{count}</span>
	{/if}
</a>
{:else}
<a
	{href}
	aria-current={selected ? 'page' : undefined}
	{@attach scrollSelected}
	class="group flex items-center gap-3 rounded-[var(--radius-card)] border p-4 transition-colors {selected
		? 'border-[var(--color-primary)] bg-[var(--color-primary)]/5'
		: 'border-[var(--color-border)] bg-[var(--color-surface)] hover:bg-[var(--color-surface-subtle)]'} {className}"
>
	<span
		class="grid h-11 w-11 shrink-0 place-items-center rounded-[var(--radius)]"
		style="background: color-mix(in srgb, {tint} 14%, transparent); color: {tint}"
	>
		<Icon size={22} />
	</span>
	<span class="min-w-0 flex-1">
		<span class="block font-semibold text-[var(--color-text)]">
			{name}
			{#if count !== undefined}
				<span class="ms-1 text-xs font-normal text-[var(--color-muted)]">{count}</span>
			{/if}
		</span>
		{#if subtitle}
			<span class="mt-0.5 block truncate text-sm text-[var(--color-muted)]">{subtitle}</span>
		{/if}
		{#if description}
			<span class="mt-0.5 block truncate text-xs text-[var(--color-muted)] opacity-80">{description}</span>
		{/if}
	</span>
	{#if selected}
		<Check size={16} class="shrink-0 text-[var(--color-primary)]" />
	{:else}
		<ChevronRight size={16} class="shrink-0 text-[var(--color-muted)] transition-transform group-hover:translate-x-0.5 rtl:-scale-x-100" />
	{/if}
</a>
{/if}
