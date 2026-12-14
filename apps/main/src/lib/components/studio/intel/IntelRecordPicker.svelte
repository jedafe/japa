<script lang="ts">
	// Ref: .jeos/specs/2026-12-14-studio-intel-workflow.md §3 — intel record
	// picker: debounced search over GET /intel/records (intel.review.view),
	// one status bucket at a time because the REST contract is single-status.
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import AutocompleteSelect from '#lib/components/ui/AutocompleteSelect.svelte';

	export interface IntelRecordListItem {
		id: string;
		entity_type: string;
		external_key: string;
		status: string;
		confidence_overall: number;
		extracted_at: string | null;
	}

	interface Props {
		selectedId: string | null;
		selectedLabel?: string | null;
		onSelect: (item: AutocompleteItem) => void;
		onClear?: () => void;
		disabled?: boolean;
	}

	let { selectedId, selectedLabel = null, onSelect, onClear, disabled = false }: Props = $props();

	// The records a studio workflow cares about: published records carry
	// derived content to refresh; extracted/review_required records are new
	// intelligence not yet turned into content.
	const statusOptions = [
		{ value: 'published', label: t('studio.intel.status_published', 'Published') },
		{ value: 'extracted', label: t('studio.intel.status_extracted', 'Extracted') },
		{ value: 'review_required', label: t('studio.intel.status_review', 'Review required') },
		{ value: 'deduped', label: t('studio.intel.status_deduped', 'Deduped') }
	];

	let status = $state('published');

	async function fetchRecords(q: string): Promise<AutocompleteItem[]> {
		const params = new URLSearchParams({ status, page_size: '15' });
		if (q.trim()) params.set('q', q.trim());
		const res = await api.get<IntelRecordListItem[] | { items?: IntelRecordListItem[] }>(
			`/intel/records?${params.toString()}`
		);
		if (res.error || !res.data) return [];
		const rows = Array.isArray(res.data) ? res.data : (res.data.items ?? []);
		return rows.map((r) => ({
			id: r.id,
			// external_key is the closest thing records have to a title — it
			// is the source-native identifier (often a URL or item id).
			label: r.external_key.length > 80 ? r.external_key.slice(0, 77) + '…' : r.external_key,
			sublabel: `${r.entity_type} · ${r.status}`
		}));
	}
</script>

<div class="intel-record-picker">
	<div class="flex flex-wrap items-end gap-2">
		<div class="w-36 shrink-0">
			<AutocompleteSelect
				id="intel-status-filter"
				name="intel_status"
				bind:value={status}
				options={statusOptions}
				disabled={disabled}
			/>
		</div>
		<div class="min-w-0 flex-1">
			<Autocomplete
				id="intel-record-search"
				placeholder={t('studio.intel.search_records', 'Search intel records…')}
				emptyMessage={t('common.no_results', 'No results found')}
				fetcher={fetchRecords}
				initialFetcher={() => fetchRecords('')}
				{selectedId}
				{selectedLabel}
				{onSelect}
				{onClear}
				{disabled}
			/>
		</div>
	</div>
</div>
