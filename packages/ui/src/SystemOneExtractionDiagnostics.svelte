<script lang="ts">
	// SystemOneExtractionDiagnostics renders the typed-judgment evidence and
	// confidence envelopes in reviewer/operator tooling. It intentionally
	// displays probabilities and flags without offering editing controls: the
	// diagnostics explain routing, they are not canonical extraction values.
	import { AlertTriangle, CheckCircle2, CloudOff, Database } from 'lucide-svelte';
	import type { EditorTranslator } from './editor/types';
	import { parseJsonObject } from './systemoneDiagnostics';

	type FieldConfidence = {
		original?: number;
		adjusted?: number;
	};

	type FieldEvidence = {
		evidence_excerpt?: string;
		evidence_in_source?: boolean;
		support_probability?: number;
		enum_choice?: string;
		enum_choice_probability?: number;
		flags?: string[];
	};

	type FieldRow = {
		field: string;
		confidence: FieldConfidence;
		evidence: FieldEvidence;
	};

	let {
		confidence = null as unknown,
		evidence = null as unknown,
		t: translate = undefined as EditorTranslator | undefined
	}: {
		confidence?: unknown;
		evidence?: unknown;
		t?: EditorTranslator;
	} = $props();

	function tr(key: string, fallback: string): string {
		return translate ? translate(key, fallback) : fallback;
	}

	function asNumber(value: unknown): number | undefined {
		return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
	}

	function asString(value: unknown): string | undefined {
		return typeof value === 'string' && value !== '' ? value : undefined;
	}

	function asBoolean(value: unknown): boolean | undefined {
		return typeof value === 'boolean' ? value : undefined;
	}

	function asStringArray(value: unknown): string[] {
		return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [];
	}

	function objectMap(value: unknown): Record<string, unknown> {
		const obj = parseJsonObject(value);
		return obj ?? {};
	}

	function percent(value: number | undefined): string {
		return value == null ? '—' : `${Math.round(value * 100)}%`;
	}

	function formatDate(value: string | undefined): string {
		if (!value) return '—';
		const date = new Date(value);
		return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
	}

	function formatFlag(flag: string): string {
		return flag.replace(/_/g, ' ');
	}

	const confidenceData = $derived(parseJsonObject(confidence));
	const evidenceData = $derived(parseJsonObject(evidence));

	const systemOne = $derived(objectMap(confidenceData?.systemone));
	const confidenceFields = $derived(objectMap(confidenceData?.fields));
	const evidenceFields = $derived(objectMap(evidenceData?.fields));

	const reviewReasons = $derived(asStringArray(confidenceData?.review_reasons));
	const requiresReview = $derived(confidenceData?.requires_review === true);

	const fieldRows = $derived.by<FieldRow[]>(() => {
		const names = new Set([...Object.keys(confidenceFields), ...Object.keys(evidenceFields)]);
		return [...names].sort().map((field) => {
			const confidenceRow = objectMap(confidenceFields[field]);
			const evidenceRow = objectMap(evidenceFields[field]);

			return {
				field,
				confidence: {
					original: asNumber(confidenceRow.original),
					adjusted: asNumber(confidenceRow.adjusted)
				},
				evidence: {
					evidence_excerpt: asString(evidenceRow.evidence_excerpt),
					evidence_in_source: asBoolean(evidenceRow.evidence_in_source),
					support_probability: asNumber(evidenceRow.support_probability),
					enum_choice: asString(evidenceRow.enum_choice),
					enum_choice_probability: asNumber(evidenceRow.enum_choice_probability),
					flags: asStringArray(evidenceRow.flags)
				}
			};
		});
	});
</script>

{#if confidenceData}
	<div class="space-y-3 rounded-[var(--radius-card,var(--radius-md,10px))] border border-[var(--color-border)] bg-[var(--color-surface,var(--background))] p-3">
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div>
				<h4 class="text-sm font-semibold text-[var(--color-foreground)]">
					{tr('intel.systemone_assessment', 'System One evidence assessment')}
				</h4>
				<p class="mt-0.5 text-xs text-[var(--color-muted-foreground,var(--color-muted))]">
					{tr('intel.systemone_assessment_help', 'Typed judgments explain confidence adjustment and review routing; they do not rewrite extracted values.')}
				</p>
			</div>
			{#if requiresReview}
				<span class="inline-flex items-center gap-1 rounded-full bg-amber-500/10 px-2.5 py-1 text-xs font-medium text-amber-700 dark:text-amber-300">
					<AlertTriangle class="size-3" />
					{tr('intel.review_required', 'Review required')}
				</span>
			{:else}
				<span class="inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2.5 py-1 text-xs font-medium text-emerald-700 dark:text-emerald-300">
					<CheckCircle2 class="size-3" />
					{tr('intel.no_review_required', 'No review required')}
				</span>
			{/if}
		</div>

		{#if reviewReasons.length > 0}
			<div class="flex flex-wrap gap-1.5">
				{#each reviewReasons as reason}
					<span class="rounded-full bg-amber-500/10 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300">
						{formatFlag(reason)}
					</span>
				{/each}
			</div>
		{/if}

		{#if confidenceData.cross_source_conflict === true}
			<div class="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
				<p class="font-semibold">{tr('intel.cross_source_conflict', 'Cross-source conflict')}</p>
				<p class="mt-0.5">{tr('intel.cross_source_conflict_help', 'Another source already claims this external key. Approval is a manual override — verify that these records truly describe the same entity before publishing.')}</p>
			</div>
		{/if}

		<div class="grid grid-cols-2 gap-3 text-xs sm:grid-cols-3 lg:grid-cols-6">
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.provider', 'Provider')}</p>
				<p class="mt-1 font-mono text-[var(--color-foreground)]">{asString(systemOne.provider) ?? '—'}</p>
			</div>
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.model', 'Model')}</p>
				<p class="mt-1 font-mono text-[var(--color-foreground)]">{asString(systemOne.model) ?? '—'}</p>
			</div>
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.cache', 'Cache')}</p>
				<p class="mt-1 inline-flex items-center gap-1 text-[var(--color-foreground)]">
					{#if systemOne.cache_hit === true}
						<Database class="size-3" />
						{tr('intel.cache_hit', 'Cache hit')}
					{:else}
						<CloudOff class="size-3" />
						{tr('intel.cache_miss', 'Provider call')}
					{/if}
				</p>
			</div>
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.assessed_at', 'Assessed at')}</p>
				<p class="mt-1 text-[var(--color-foreground)]">{formatDate(asString(systemOne.assessed_at))}</p>
			</div>
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.record_trust', 'Record trust')}</p>
				<p class="mt-1 text-[var(--color-foreground)]">{percent(asNumber(systemOne.record_trust_probability))}</p>
			</div>
			<div>
				<p class="font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.overall_confidence', 'Overall confidence')}</p>
				<p class="mt-1 text-[var(--color-foreground)]">
					{percent(asNumber(confidenceData.original_overall))}
					<span class="text-[var(--color-muted-foreground,var(--color-muted))]">→</span>
					<strong>{percent(asNumber(confidenceData.adjusted_overall))}</strong>
				</p>
			</div>
		</div>

		{#if fieldRows.length > 0}
			<div class="space-y-2">
				{#each fieldRows as row}
					<div class="rounded-lg border border-[var(--color-border)] bg-[var(--color-background-alt,var(--background))] p-3">
						<div class="flex flex-wrap items-center justify-between gap-2">
							<p class="font-mono text-xs font-semibold text-[var(--color-foreground)]">{row.field}</p>
							<div class="flex flex-wrap gap-1.5">
								{#if row.evidence.evidence_in_source === false}
									<span class="rounded-full bg-destructive/10 px-2 py-0.5 text-[11px] font-medium text-destructive">
										{tr('intel.evidence_not_in_source', 'evidence not in source')}
									</span>
								{/if}
								{#each row.evidence.flags ?? [] as flag}
									<span class="rounded-full bg-muted px-2 py-0.5 text-[11px] font-medium text-muted-foreground">
										{formatFlag(flag)}
									</span>
								{/each}
							</div>
						</div>

						<div class="mt-2 grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
							<div>
								<p class="text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.field_confidence', 'Confidence')}</p>
								<p class="mt-0.5 text-[var(--color-foreground)]">
									{percent(row.confidence.original)}
									<span class="text-[var(--color-muted-foreground,var(--color-muted))]">→</span>
									<strong>{percent(row.confidence.adjusted)}</strong>
								</p>
							</div>
							<div>
								<p class="text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.evidence_support', 'Evidence support')}</p>
								<p class="mt-0.5 text-[var(--color-foreground)]">{percent(row.evidence.support_probability)}</p>
							</div>
							<div>
								<p class="text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.enum_choice', 'Enum choice')}</p>
								<p class="mt-0.5 font-mono text-[var(--color-foreground)]">
									{row.evidence.enum_choice ?? '—'}{row.evidence.enum_choice_probability != null ? ` · ${percent(row.evidence.enum_choice_probability)}` : ''}
								</p>
							</div>
							<div>
								<p class="text-[var(--color-muted-foreground,var(--color-muted))]">{tr('intel.evidence_in_source', 'Evidence in source')}</p>
								<p class="mt-0.5 text-[var(--color-foreground)]">
									{row.evidence.evidence_in_source == null ? '—' : row.evidence.evidence_in_source ? tr('common.yes', 'Yes') : tr('common.no', 'No')}
								</p>
							</div>
						</div>

						{#if row.evidence.evidence_excerpt}
							<div class="mt-2">
								<p class="text-xs font-medium uppercase tracking-wider text-[var(--color-muted-foreground,var(--color-muted))]">
									{tr('intel.evidence_excerpt', 'Evidence excerpt')}
								</p>
								<p class="mt-1 whitespace-pre-wrap break-words rounded-md bg-[var(--color-surface,var(--background))] p-2 font-mono text-xs leading-relaxed text-[var(--color-foreground)]">
									{row.evidence.evidence_excerpt}
								</p>
							</div>
						{/if}
					</div>
				{/each}
			</div>
		{/if}
	</div>
{/if}
