<script lang="ts">
	/**
	 * Ownership-scoped AI privacy inventory rows. Toggling a row calls the
	 * existing PUT /me/ai-privacy endpoint immediately (independent of the
	 * profile-level DirtyForm save button).
	 *
	 * Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Privacy Exemption)
	 */
	import { t } from '#lib/i18n/index.js';
	import { Search } from 'lucide-svelte';
	import type { AIPrivacyContentItem, AIPrivacyCustomFieldValueItem } from '#lib/ai/agentTypes.js';

	type Item = AIPrivacyContentItem | AIPrivacyCustomFieldValueItem;

	let {
		kind,
		items,
		hasMore,
		loading = false,
		loadingMore = false,
		busyId = '',
		error = '',
		onsearch,
		onloadmore,
		onretry,
		ontoggle
	}: {
		kind: 'content' | 'cfv';
		items: Item[];
		hasMore: boolean;
		loading?: boolean;
		loadingMore?: boolean;
		busyId?: string;
		error?: string;
		onsearch: (q: string) => void;
		onloadmore: () => void;
		onretry: () => void;
		ontoggle: (item: Item) => void;
	} = $props();

	let q = $state('');

	function isContent(item: Item): item is AIPrivacyContentItem {
		return 'content_type' in item;
	}

	function primaryLabel(item: Item): string {
		return isContent(item) ? item.title || t('settings.ai_privacy.untitled', 'Untitled content') : item.field_label;
	}

	function secondaryLabel(item: Item): string {
		if (isContent(item)) {
			return `${item.content_type} · ${item.status}`;
		}
		const preview = item.can_view === false
			? ` — ${t('settings.ai_privacy.hidden_value', 'Value hidden by field permissions')}`
			: item.value_preview ? ` — ${item.value_preview}` : '';
		return `${item.parent_title} · ${item.field_key}${preview}`;
	}

	function toggleLabel(item: Item): string {
		return t('settings.ai_privacy.toggle_row_for', 'Toggle AI exemption for {item}').replace('{item}', primaryLabel(item));
	}
</script>

<div class="mt-4 rounded-lg border p-4" style="border-color: var(--color-border); background-color: var(--color-surface)">
	<div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
		<div>
			<h3 class="text-sm font-semibold" style="color: var(--color-text)">
				{kind === 'content'
					? t('settings.ai_privacy.content_inventory_title', 'Content AI exemptions')
					: t('settings.ai_privacy.cfv_inventory_title', 'Custom field AI exemptions')}
			</h3>
			<p class="mt-1 text-xs" style="color: var(--color-muted)">
				{kind === 'content'
					? t('settings.ai_privacy.content_inventory_desc', 'Choose which of your content items the AI agent may read.')
					: t('settings.ai_privacy.cfv_inventory_desc', 'Choose which custom field values on your profile or content the AI agent may read.')}
			</p>
		</div>
		<form
			class="relative w-full sm:w-64"
			onsubmit={(e) => {
				e.preventDefault();
				onsearch(q);
			}}
		>
			<Search class="pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2" style="color: var(--color-muted)" />
			<input
				type="search"
				bind:value={q}
				class="w-full rounded-md border py-2 pe-3 ps-9 text-sm"
				style="border-color: var(--color-border); background-color: var(--color-background); color: var(--color-text)"
				placeholder={kind === 'content'
					? t('settings.ai_privacy.search_content', 'Search content')
					: t('settings.ai_privacy.search_cfv', 'Search fields')}
				aria-label={kind === 'content'
					? t('settings.ai_privacy.search_content', 'Search content')
					: t('settings.ai_privacy.search_cfv', 'Search fields')}
			/>
		</form>
	</div>

	<p class="mt-2 text-xs" style="color: var(--color-muted)">
		{t('settings.ai_privacy.inventory_immediate', 'Row changes apply immediately; the profile toggle above uses the Save button.')}
	</p>

	{#if error}
		<div class="mt-3 flex items-center justify-between gap-3 rounded-md border px-3 py-2 text-xs" style="border-color: var(--color-danger, #dc2626); color: var(--color-danger, #dc2626)">
			<p>{error}</p>
			<button type="button" class="font-medium underline" onclick={onretry}>{t('common.retry', 'Retry')}</button>
		</div>
	{/if}

	<div class="mt-3 divide-y" style="border-color: var(--color-border)">
		{#if loading}
			<p class="py-4 text-sm" style="color: var(--color-muted)">{t('settings.ai_privacy.loading_inventory', 'Loading AI privacy inventory…')}</p>
		{:else if items.length === 0}
			<p class="py-4 text-sm" style="color: var(--color-muted)">
				{kind === 'content'
					? t('settings.ai_privacy.no_content_rows', 'No content items found.')
					: t('settings.ai_privacy.no_cfv_rows', 'No custom field values found.')}
			</p>
		{:else}
			{#each items as item (item.id)}
				<div class="flex items-start justify-between gap-4 py-3">
					<div class="min-w-0">
						<p class="truncate text-sm font-medium" style="color: var(--color-text)">{primaryLabel(item)}</p>
						<p class="mt-0.5 truncate text-xs" style="color: var(--color-muted)">{secondaryLabel(item)}</p>
					</div>
					<label class="relative inline-flex shrink-0 cursor-pointer items-center">
						<input
							type="checkbox"
							class="peer sr-only"
							checked={item.ai_exempt}
							disabled={busyId === item.id}
							aria-label={toggleLabel(item)}
							onchange={() => ontoggle(item)}
						/>
						<div class="pointer-events-none h-6 w-11 rounded-full transition-colors peer-checked:bg-[var(--color-primary)] peer-disabled:opacity-50" style="background-color: var(--color-muted)"></div>
						<div class="pointer-events-none absolute start-0.5 h-5 w-5 rounded-full bg-white transition-transform peer-checked:translate-x-5"></div>
					</label>
				</div>
			{/each}
		{/if}
	</div>

	{#if hasMore}
		<button
			type="button"
			class="mt-3 rounded-md border px-3 py-2 text-sm font-medium disabled:opacity-50"
			style="border-color: var(--color-border); color: var(--color-text)"
			disabled={loadingMore || loading}
			onclick={onloadmore}
		>
			{loadingMore ? t('common.loading', 'Loading…') : t('settings.ai_privacy.load_more', 'Load more')}
		</button>
	{/if}
</div>
