<script lang="ts">
	// Ref: .jeos/specs/2026-12-14-studio-intel-workflow.md §3 — the From Intel
	// orchestrator: record picker → detail fetch → summary + target pickers →
	// writes values.intel, which drives the prompt block, the refresh/create
	// task framing, and the import-time provenance merge.
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { prepareExtractionInjection } from '#lib/studio/prompt.js';
	import type { IntelWorkflowValues } from '#lib/studio/types.js';
	import IntelRecordPicker from './IntelRecordPicker.svelte';
	import IntelRecordSummary, { type IntelRecordDetail } from './IntelRecordSummary.svelte';
	import IntelTargetPicker from './IntelTargetPicker.svelte';
	import type { AutocompleteItem } from '#lib/components/create/Autocomplete.svelte';
	import { Loader2 } from 'lucide-svelte';

	interface Props {
		/** Current intel state (lives in PromptFormValues.intel). */
		intel: IntelWorkflowValues | null;
		disabled?: boolean;
		onChange: (intel: IntelWorkflowValues | null) => void;
	}

	let { intel, disabled = false, onChange }: Props = $props();

	let record = $state<IntelRecordDetail | null>(null);
	let loading = $state(false);
	let loadError = $state('');
	let sourceUrl = $state('');

	const URL_RE = /^https?:\/\//i;

	async function resolveSourceUrl(rec: IntelRecordDetail): Promise<string> {
		if (URL_RE.test(rec.external_key)) return rec.external_key;
		if (!rec.raw_document_id) return '';
		// The raw document carries the canonical fetched URL. The response
		// also embeds body_b64 — a heavier payload than we need, but this is
		// a deliberate one-click operator action, not a hot path.
		const res = await api.get<{ url?: string }>(`/intel/raw-documents/${rec.raw_document_id}`);
		return res.data?.url ?? '';
	}

	async function pickRecord(item: AutocompleteItem) {
		loading = true;
		loadError = '';
		record = null;
		sourceUrl = '';
		try {
			const res = await api.get<IntelRecordDetail>(`/intel/records/${item.id}`);
			if (res.error || !res.data) {
				loadError = res.error?.message || t('studio.intel.load_failed', 'Could not load the intel record.');
				onChange(null);
				return;
			}
			record = res.data;
			sourceUrl = await resolveSourceUrl(res.data);
			emitChange(res.data, intel?.mode ?? 'refresh', intel?.target_content_id ?? '', intel?.target_content_title ?? '');
		} finally {
			loading = false;
		}
	}

	function emitChange(
		rec: IntelRecordDetail,
		mode: 'refresh' | 'create',
		targetId: string,
		targetTitle: string
	) {
		const prep = prepareExtractionInjection(rec.extracted);
		onChange({
			record_id: rec.id,
			entity_type: rec.entity_type,
			record_status: rec.status,
			extraction_json: prep.json,
			extraction_field_count: prep.fieldCount,
			extraction_truncated: prep.truncated,
			target_content_id: targetId,
			target_content_title: targetTitle,
			mode,
			source_url: sourceUrl,
			extracted_at: rec.extracted_at ?? ''
		});
	}

	function clearRecord() {
		record = null;
		sourceUrl = '';
		loadError = '';
		onChange(null);
	}

	function onModeChange(mode: 'refresh' | 'create') {
		if (record) emitChange(record, mode, intel?.target_content_id ?? '', intel?.target_content_title ?? '');
	}

	function onTargetSelect(id: string, title: string) {
		if (record) emitChange(record, intel?.mode ?? 'refresh', id, title);
	}
</script>

<div class="space-y-3">
	<div>
		<span class="mb-1 block text-xs font-medium text-[var(--color-muted)]">
			{t('studio.intel.pick_record', 'Intel record')}
		</span>
		<IntelRecordPicker
			selectedId={record?.id ?? null}
			selectedLabel={record?.external_key ?? null}
			{disabled}
			onSelect={pickRecord}
			onClear={clearRecord}
		/>
	</div>

	{#if loading}
		<div class="flex items-center gap-2 text-sm text-[var(--color-muted)]">
			<Loader2 size={14} class="animate-spin" />
			{t('studio.intel.loading_record', 'Loading record…')}
		</div>
	{:else if loadError}
		<p class="text-sm text-[var(--color-danger)]">{loadError}</p>
	{:else if record}
		<IntelRecordSummary {record} {sourceUrl} />
		<IntelTargetPicker
			mode={intel?.mode ?? 'refresh'}
			targetContentId={intel?.target_content_id ?? ''}
			targetContentTitle={intel?.target_content_title ?? ''}
			{disabled}
			{onModeChange}
			{onTargetSelect}
		/>
	{:else}
		<p class="text-xs text-[var(--color-muted)]">
			{t('studio.intel.hint', 'Pick an intel record — its extracted data becomes the ground truth the generated article must match.')}
		</p>
	{/if}
</div>
