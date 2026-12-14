<script lang="ts">
	// Ref: .jeos/specs/2026-12-14-studio-intel-workflow.md §3 — refresh/create
	// toggle + target content search over GET /me/content (the operator's own
	// content; direct id paste for anything else — the save PATCH enforces
	// edit permission server-side either way).
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';

	interface MeContentRow {
		id: string;
		title: string;
		content_type: string;
		status: string;
	}

	interface Props {
		mode: 'refresh' | 'create';
		targetContentId: string;
		targetContentTitle?: string;
		disabled?: boolean;
		onModeChange: (mode: 'refresh' | 'create') => void;
		onTargetSelect: (id: string, title: string) => void;
	}

	let { mode, targetContentId, targetContentTitle = '', disabled = false, onModeChange, onTargetSelect }: Props = $props();

	let manualId = $state('');

	async function fetchContent(q: string): Promise<AutocompleteItem[]> {
		if (!q.trim()) return [];
		const params = new URLSearchParams({ page_size: '10', q: q.trim() });
		const res = await api.get<MeContentRow[] | { items?: MeContentRow[] }>(
			`/me/content?${params.toString()}`
		);
		if (res.error || !res.data) return [];
		const rows = Array.isArray(res.data) ? res.data : (res.data.items ?? []);
		return rows.map((c) => ({
			id: c.id,
			label: c.title,
			sublabel: `${c.content_type} · ${c.status}`
		}));
	}

	const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

	function applyManualId() {
		const v = manualId.trim();
		if (UUID_RE.test(v)) {
			onTargetSelect(v, v.slice(0, 8) + '…');
			manualId = '';
		}
	}
</script>

<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-3">
	<div class="flex flex-wrap items-center gap-4">
		<label class="flex items-center gap-1.5 text-sm text-[var(--color-text)]">
			<input
				type="radio"
				name="intel-mode"
				checked={mode === 'refresh'}
				{disabled}
				onchange={() => onModeChange('refresh')}
				class="accent-[var(--color-primary)]"
			/>
			{t('studio.intel.mode_refresh', 'Refresh existing article')}
		</label>
		<label class="flex items-center gap-1.5 text-sm text-[var(--color-text)]">
			<input
				type="radio"
				name="intel-mode"
				checked={mode === 'create'}
				{disabled}
				onchange={() => onModeChange('create')}
				class="accent-[var(--color-primary)]"
			/>
			{t('studio.intel.mode_create', 'Create new article')}
		</label>
	</div>

	{#if mode === 'refresh'}
		<div class="mt-3">
			<Autocomplete
				id="intel-target-content"
				placeholder={t('studio.intel.search_target', 'Search your content for the article to refresh…')}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={fetchContent}
				selectedId={targetContentId || null}
				selectedLabel={targetContentTitle || null}
				{disabled}
				onSelect={(item) => onTargetSelect(item.id, item.label)}
				onClear={() => onTargetSelect('', '')}
			/>
			<div class="mt-2 flex items-center gap-2">
				<input
					type="text"
					bind:value={manualId}
					placeholder={t('studio.intel.paste_content_id', '…or paste a content UUID')}
					{disabled}
					onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), applyManualId())}
					class="w-64 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-2 py-1 text-xs text-[var(--color-text)] focus:outline-none focus:ring-1 focus:ring-[var(--color-primary)]"
				/>
				<button
					type="button"
					onclick={applyManualId}
					disabled={disabled || !UUID_RE.test(manualId.trim())}
					class="rounded-[var(--radius)] border border-[var(--color-border)] px-2 py-1 text-xs text-[var(--color-text)] hover:bg-[var(--color-surface-elevated)] disabled:opacity-50"
				>
					{t('studio.intel.use_id', 'Use id')}
				</button>
			</div>
			{#if !targetContentId}
				<p class="mt-2 text-xs text-[var(--color-danger)]">
					{t('studio.intel.target_required', 'Pick the article this intel refreshes — refresh mode cannot generate a prompt without a target.')}
				</p>
			{/if}
		</div>
	{/if}
</div>
