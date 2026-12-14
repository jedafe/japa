<script lang="ts">
	// Ref: .jeos/specs/2026-12-14-studio-intel-workflow.md §3 — record summary
	// card: entity type, status, confidence, extraction key count, extracted
	// date, expandable extraction JSON preview, source link.
	import { t } from '#lib/i18n/index.js';
	import { Database, ExternalLink, ChevronDown, ChevronUp } from 'lucide-svelte';

	export interface IntelRecordDetail {
		id: string;
		entity_type: string;
		external_key: string;
		status: string;
		confidence_overall: number;
		extracted: unknown;
		extracted_at: string | null;
		last_verified_at: string | null;
		source_id: string;
		raw_document_id: string | null;
	}

	interface Props {
		record: IntelRecordDetail;
		/** Canonical source URL when resolvable (may be empty). */
		sourceUrl?: string;
	}

	let { record, sourceUrl = '' }: Props = $props();

	let expanded = $state(false);

	const fieldCount = $derived(
		record.extracted && typeof record.extracted === 'object' && !Array.isArray(record.extracted)
			? Object.keys(record.extracted as Record<string, unknown>).length
			: 0
	);
	const emptyExtraction = $derived(fieldCount === 0);
	const preview = $derived(
		expanded ? JSON.stringify(record.extracted ?? {}, null, 2) : ''
	);
	const confidencePct = $derived(Math.round((record.confidence_overall ?? 0) * 100));

	function fmtDate(iso: string | null): string {
		if (!iso) return '—';
		const d = new Date(iso);
		return isNaN(d.getTime()) ? iso : d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
	}
</script>

<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface-elevated)] p-3">
	<div class="flex items-start justify-between gap-2">
		<div class="flex items-center gap-2 text-sm font-medium text-[var(--color-text)]">
			<Database size={15} class="shrink-0 text-[var(--color-muted)]" />
			<span class="break-all">{record.external_key}</span>
		</div>
		<span class="shrink-0 rounded-full bg-[var(--color-surface)] px-2 py-0.5 text-xs text-[var(--color-muted)]">{record.status}</span>
	</div>

	<dl class="mt-2 grid grid-cols-2 gap-x-4 gap-y-1 text-xs sm:grid-cols-4">
		<div>
			<dt class="text-[var(--color-muted)]">{t('studio.intel.entity_type', 'Entity type')}</dt>
			<dd class="font-medium text-[var(--color-text)]">{record.entity_type}</dd>
		</div>
		<div>
			<dt class="text-[var(--color-muted)]">{t('studio.intel.confidence', 'Confidence')}</dt>
			<dd class="font-medium text-[var(--color-text)]">{confidencePct}%</dd>
		</div>
		<div>
			<dt class="text-[var(--color-muted)]">{t('studio.intel.fields', 'Fields')}</dt>
			<dd class="font-medium text-[var(--color-text)]">{fieldCount}</dd>
		</div>
		<div>
			<dt class="text-[var(--color-muted)]">{t('studio.intel.extracted_at', 'Extracted')}</dt>
			<dd class="font-medium text-[var(--color-text)]">{fmtDate(record.extracted_at)}</dd>
		</div>
	</dl>

	{#if emptyExtraction}
		<p class="mt-2 rounded-[var(--radius)] border border-[var(--color-warning)]/40 bg-[var(--color-warning)]/10 px-2 py-1.5 text-xs text-[var(--color-warning)]">
			{t('studio.intel.empty_extraction_warning', 'This record has no structured extraction yet — the prompt instructs the agent to work from the source URL and flag unverifiable claims.')}
		</p>
	{/if}

	<div class="mt-2 flex flex-wrap items-center gap-3 text-xs">
		{#if sourceUrl}
			<a href={sourceUrl} target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-[var(--color-primary)] hover:underline">
				<ExternalLink size={12} /> {t('studio.intel.view_source', 'View source')}
			</a>
		{/if}
		{#if !emptyExtraction}
			<button
				type="button"
				onclick={() => (expanded = !expanded)}
				class="inline-flex items-center gap-1 text-[var(--color-muted)] hover:text-[var(--color-text)]"
			>
				{#if expanded}<ChevronUp size={12} />{:else}<ChevronDown size={12} />{/if}
				{expanded ? t('studio.intel.hide_data', 'Hide extraction data') : t('studio.intel.show_data', 'Show extraction data')}
			</button>
		{/if}
	</div>

	{#if expanded}
		<pre class="mt-2 max-h-64 overflow-auto rounded-[var(--radius)] bg-[var(--color-surface)] p-2 text-xs text-[var(--color-text)]">{preview}</pre>
	{/if}
</div>
