<script lang="ts">
	// Ref: .jeos/specs/2026-09-18-studio-web-prompts-tab.md §5 — paste generated
	// .md output → parse frontmatter → confirm → save as a contents draft.
	// This is the web replacement for the desktop app's watched folder.
	import { t } from '#lib/i18n/index.js';
	import { enhance } from '$app/forms';
	import { invalidate } from '$app/navigation';
	import type { ContentTypeMeta, MeSpace, ContentRecord } from '#lib/types/index.js';
	import { parseFrontmatter, buildMarkdown } from '#lib/studio/frontmatter.js';
	import { localDateTimeToIso, isoToLocalDateTime } from '#lib/utils/datetime.js';
	import { validateFrontmatter, validateBody, isHighStakesCategory } from '#lib/studio/validation.js';
	import { staticAutocompleteFetcher } from '#lib/autocomplete.js';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import { CREATE_ALLOWED_TYPES } from '#lib/components/create/contentTypeRegistry.js';
	import { contentHref } from '#lib/utils/contentLink.js';
	import { FileUp, CheckCircle2, AlertCircle, Copy, Check, Save } from 'lucide-svelte';

	const STUDIO_PROMPTS_TAG = 'app:studio-prompts';

	interface Props {
		contentTypes: ContentTypeMeta[];
		spaces: MeSpace[];
		drafts: ContentRecord[];
		/** GET /content/visibility-options — the authoritative visibility list (Rule 16). */
		visibilityOptions: { value: string; label: string }[];
		/** GET /content/status-options — the authoritative status list. */
		statusOptions: { value: string; label: string }[];
		/** Actor holds agent.skip_hitl (§103) — high-stakes categories may keep
		 *  published/scheduled instead of being forced to in_review. */
		canSkipHitl?: boolean;
		/** system_settings content.min_length — the same floor the API
		 *  enforces server-side; falls back to the validator default. */
		contentMinLength?: number;
		/** From-Intel workflow state (spec 2026-12-14-studio-intel-workflow.md
		 *  §4) — drives the refresh-target content_id injection and the
		 *  _ai_provenance keys merged into field_values on save. */
		intel?: {
			record_id: string;
			entity_type: string;
			target_content_id: string;
			mode: 'refresh' | 'create';
			extracted_at: string;
		} | null;
	}

	let { contentTypes, spaces, drafts, visibilityOptions, statusOptions, canSkipHitl = false, contentMinLength, intel = null }: Props = $props();

	let raw = $state('');
	let parsed = $state(false);
	let fm = $state<Record<string, unknown>>({});
	let body = $state('');
	let errors = $state<Record<string, string>>({});
	let bodyError = $state('');
	let submitting = $state(false);
	let copiedMd = $state(false);
	let result = $state<{
		ok?: boolean;
		error?: string;
		message?: string;
		id?: string;
		contentType?: string;
		slug?: string;
		status?: string;
		warnings?: string[];
	} | null>(null);

	const categories = $derived(
		contentTypes.find((ct) => ct.value === str('content_type'))?.categories ?? []
	);
	const highStakes = $derived(isHighStakesCategory(str('guide_category')) && !canSkipHitl);
	const conflictingDraft = $derived(drafts.find((d) => d.slug && d.slug === str('slug')));

	const typeItems = $derived(contentTypes.map((ct) => ({ id: ct.value, label: ct.label })));
	const categoryItems = $derived(categories.map((c) => ({ id: c.Slug, label: c.Label })));
	const spaceItems = $derived(spaces.map((s) => ({ id: s.id, label: s.name })));
	const statusItems = $derived(
		statusOptions
			.filter((s) => !highStakes || (s.value !== 'published' && s.value !== 'scheduled'))
			.map((s) => ({ id: s.value, label: s.label }))
	);
	const visibilityItems = $derived(
		visibilityOptions.map((v) => ({ id: v.value, label: v.label }))
	);

	function labelFor(items: { id: string; label: string }[], id: string): string {
		return items.find((i) => i.id === id)?.label ?? '';
	}

	function str(key: string): string {
		const v = fm[key];
		return typeof v === 'string' ? v : v == null ? '' : String(v);
	}

	function setStr(key: string, value: string) {
		fm = { ...fm, [key]: value };
	}

	function tagsText(): string {
		const v = fm.tags;
		if (Array.isArray(v)) return v.join(', ');
		return typeof v === 'string' ? v : '';
	}

	function doParse() {
		const p = parseFrontmatter(raw);
		fm = p.frontmatter;
		body = p.body;
		parsed = true;
		result = null;
		revalidate();
	}

	function revalidate() {
		// Mirror the save action's contract: a high-stakes category can never
		// be stored as published/scheduled — the server downgrades it to
		// in_review. Validate (and display) the effective status, not the raw
		// frontmatter value, or the Save button stays disabled for a payload
		// the server would accept.
		let status = str('status') || 'draft';
		if (highStakes && (status === 'published' || status === 'scheduled')) {
			status = 'in_review';
			fm = { ...fm, status };
		}
		// Validate against the API catalogs (Rule 16) — the hardcoded fallback
		// lists in validateFrontmatter only apply when the catalogs are empty.
		errors = validateFrontmatter(
			fm,
			status,
			'member',
			statusOptions.map((s) => s.value),
			visibilityOptions.map((v) => v.value),
			canSkipHitl
		);
		bodyError = validateBody(body, status, contentMinLength) ?? '';
	}

	function onFile(e: Event) {
		const file = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!file) return;
		const reader = new FileReader();
		reader.onload = () => {
			raw = String(reader.result ?? '');
			doParse();
		};
		reader.readAsText(file);
	}

	function payloadJson(): string {
		const payload: Record<string, unknown> = { ...fm, body };
		if (conflictingDraft) payload.content_id = conflictingDraft.id;
		// From-Intel (spec 2026-12-14 §4): refresh mode saves against the
		// picked target regardless of slug matching, and the provenance keys
		// merge into field_values — belt-and-braces for agents that dropped
		// the frontmatter _ai_provenance block the prompt asked for.
		if (intel?.record_id) {
			if (intel.mode === 'refresh' && intel.target_content_id) {
				payload.content_id = intel.target_content_id;
			}
			const fv = { ...((payload.field_values as Record<string, unknown>) ?? {}) };
			const existing = (fv._ai_provenance && typeof fv._ai_provenance === 'object' && !Array.isArray(fv._ai_provenance))
				? (fv._ai_provenance as Record<string, unknown>)
				: {};
			// Agent-emitted keys (ai_model etc.) survive as additional detail;
			// the workflow-owned linkage keys always win — a hallucinated or
			// stale intel_record_id in the generated frontmatter must not
			// re-link the article to the wrong record.
			fv._ai_provenance = {
				...existing,
				ai_generated: true,
				source: 'studio_web_external',
				intel_record_id: intel.record_id,
				entity_type: intel.entity_type,
				...(intel.mode === 'refresh' && intel.target_content_id
					? { previous_content_id: intel.target_content_id }
					: {}),
				...(intel.extracted_at ? { extracted_at: intel.extracted_at } : {})
			};
			payload.field_values = fv;
		}
		if (highStakes && (str('status') === 'published' || str('status') === 'scheduled')) {
			payload.status = 'in_review';
		}
		// A bare datetime-local value is browser-local time — normalise to
		// a UTC instant here, where the user's timezone is known.
		const pa = localDateTimeToIso(str('publish_at'));
		if (pa) payload.publish_at = pa;
		return JSON.stringify(payload);
	}

	async function copyAsMarkdown() {
		try {
			await navigator.clipboard.writeText(buildMarkdown(fm, body));
			copiedMd = true;
			setTimeout(() => (copiedMd = false), 2000);
		} catch {
			// Clipboard unavailable — non-fatal.
		}
	}

	const inputCls =
		'mt-1 w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm text-[var(--color-text)] focus:outline-none focus:ring-2 focus:ring-[var(--color-primary)]';
	const labelCls = 'block text-xs font-medium text-[var(--color-muted)]';
	const errCls = 'mt-1 text-xs text-[var(--color-danger)]';
	const emptyMsg = t('common.no_results', 'No results found');
</script>

{#snippet acField(
	label: string,
	items: { id: string; label: string }[],
	key: string,
	onPick?: (id: string) => void
)}
	<div>
		<span class={labelCls}>{label}</span>
		<div class="mt-1">
			<Autocomplete
				placeholder={label}
				emptyMessage={emptyMsg}
				fetcher={staticAutocompleteFetcher(items)}
				initialFetcher={staticAutocompleteFetcher(items)}
				selectedId={str(key) || null}
				selectedLabel={labelFor(items, str(key))}
				onSelect={(item) => { setStr(key, item.id); onPick?.(item.id); revalidate(); }}
				onClear={() => { setStr(key, ''); onPick?.(''); revalidate(); }}
			/>
		</div>
		{#if errors[key]}<p class={errCls}>{errors[key]}</p>{/if}
	</div>
{/snippet}

<div class="rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
	<h2 class="mb-3 flex items-center gap-2 text-sm font-medium text-[var(--color-text)]">
		<FileUp size={16} /> {t('studio.prompts.import_title', 'Import generated output')}
	</h2>

	{#if result?.ok}
		<div class="mb-3 flex items-center gap-2 text-sm text-[var(--color-success)]">
			<CheckCircle2 size={16} />
			{t('studio.prompts.saved', 'Draft saved.')}
			{#if result.id && result.contentType && (CREATE_ALLOWED_TYPES as readonly string[]).includes(result.contentType)}
				<a href="/studio/create?type={result.contentType}&draft={result.id}" class="underline">{t('studio.prompts.open_editor', 'Open in editor')}</a>
			{:else if result.slug && result.status === 'published'}
				<!-- Non-composable published content has a live public page. -->
				<a href={contentHref({ slug: result.slug, content_type: result.contentType })} class="underline">{t('common.view', 'View')}</a>
			{:else if result.id}
				<!-- Non-composable drafts/archived items have no public page and
				     no composer surface — send the user to the contents manager
				     tab where the item now lives. -->
				<a
					href="/studio/contents{result.status && result.status !== 'published' ? `?status=${result.status}` : ''}"
					class="underline"
				>
					{t('studio.prompts.open_contents', 'Open in Contents')}
				</a>
			{/if}
		</div>
		<!-- Post-save linkage (tags/series) failures are non-fatal but the
		     user must know the saved draft is incomplete. -->
		{#if result.warnings && result.warnings.length > 0}
			<div class="mb-3 flex items-start gap-2 text-sm text-[var(--color-warning)]">
				<AlertCircle size={16} class="mt-0.5 shrink-0" />
				<span>
					{t('studio.prompts.saved_warnings', 'Saved, but some linked data could not be applied: {list}.', { list: result.warnings.join(', ') })}
				</span>
			</div>
		{/if}
	{:else if result?.error}
		<div class="mb-3 flex items-center gap-2 text-sm text-[var(--color-danger)]">
			<AlertCircle size={16} /> {result.message || result.error}
		</div>
	{/if}

	{#if !parsed}
		<p class="mb-2 text-xs text-[var(--color-muted)]">
			{t('studio.prompts.import_help', 'Paste the markdown file your assistant produced (including its YAML frontmatter), or drop a .md file.')}
		</p>
		<textarea
			bind:value={raw}
			rows="8"
			placeholder={'---\ntitle: "..."\nslug: "..."\n---\n\n# ...'}
			class="{inputCls} font-mono text-xs"
		></textarea>
		<div class="mt-3 flex flex-wrap items-center gap-2">
			<button
				type="button"
				onclick={doParse}
				disabled={!raw.trim()}
				class="rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-white transition-colors hover:opacity-90 disabled:opacity-50"
			>
				{t('studio.prompts.parse', 'Parse output')}
			</button>
			<label class="cursor-pointer rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-elevated)]">
				{t('studio.prompts.choose_file', 'Choose .md file')}
				<input type="file" accept=".md,.markdown,.txt" class="hidden" onchange={onFile} />
			</label>
		</div>
	{:else}
		<form
			method="POST"
			action="?/save"
			use:enhance={() => {
				submitting = true;
				return async ({ result: r }) => {
					submitting = false;
					if (r.type === 'success') {
						const data = r.data as {
							ok?: boolean;
							error?: string;
							message?: string;
							warnings?: string[];
							content?: { id?: string; content_type?: string; slug?: string; status?: string };
						};
						result = {
							...data,
							id: data.content?.id,
							contentType: data.content?.content_type,
							slug: data.content?.slug,
							status: data.content?.status
						};
						if (data.ok) await invalidate(STUDIO_PROMPTS_TAG);
					}
				};
			}}
		>
			<input type="hidden" name="payload" value={payloadJson()} />

			{#if conflictingDraft}
				<div class="mb-3 flex items-center gap-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-elevated)] px-3 py-2 text-xs text-[var(--color-text)]">
					<AlertCircle size={14} />
					{t('studio.prompts.slug_conflict', 'A draft with this slug exists — saving will update it.')}
				</div>
			{/if}

			<div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
				<label class={labelCls}>
					{t('studio.prompts.title', 'Title')}
					<input type="text" value={str('title')} oninput={(e) => { setStr('title', e.currentTarget.value); revalidate(); }} class={inputCls} />
					{#if errors.title}<p class={errCls}>{errors.title}</p>{/if}
				</label>
				<label class={labelCls}>
					{t('studio.prompts.slug', 'Slug')}
					<input type="text" value={str('slug')} oninput={(e) => { setStr('slug', e.currentTarget.value); revalidate(); }} class={inputCls} />
					{#if errors.slug}<p class={errCls}>{errors.slug}</p>{/if}
				</label>
				{@render acField(t('studio.prompts.content_type', 'Content type'), typeItems, 'content_type', () => setStr('guide_category', ''))}
				{#if categories.length > 0}
					{@render acField(t('studio.prompts.guide_category', 'Guide category'), categoryItems, 'guide_category')}
				{/if}
				{@render acField(t('studio.prompts.space', 'Space'), spaceItems, 'space_id')}
				{@render acField(t('studio.prompts.status', 'Status'), statusItems, 'status')}
				{@render acField(t('studio.prompts.visibility', 'Visibility'), visibilityItems, 'visibility')}
				<label class={labelCls}>
					{t('studio.prompts.tags', 'Tags (comma-separated)')}
					<input type="text" value={tagsText()} oninput={(e) => { fm = { ...fm, tags: e.currentTarget.value.split(',').map((x) => x.trim()).filter(Boolean) }; }} class={inputCls} />
				</label>
				{#if str('status') === 'scheduled'}
					<label class={labelCls}>
						{t('studio.prompts.publish_at', 'Publish at')}
						<input type="datetime-local" value={isoToLocalDateTime(str('publish_at')) ?? ''} oninput={(e) => { setStr('publish_at', e.currentTarget.value); revalidate(); }} class={inputCls} />
						{#if errors.publish_at}<p class={errCls}>{errors.publish_at}</p>{/if}
					</label>
				{/if}
			</div>

			{#if highStakes}
				<p class="mt-3 text-xs text-[var(--color-warning)]">
					{t('studio.prompts.high_stakes', 'High-stakes category — saved as in_review regardless of selected status.')}
				</p>
			{/if}
			{#if bodyError}
				<p class="mt-3 text-xs text-[var(--color-danger)]">{bodyError}</p>
			{/if}
			<!-- Errors for fields with no input above (e.g. publish_at on a
				scheduled import) must still surface — otherwise the Save button
				is disabled with no visible reason. -->
			{#each Object.entries(errors).filter(([k]) => !['title', 'slug', 'content_type', 'guide_category', 'space_id', 'status', 'visibility', 'publish_at'].includes(k)) as [key, msg] (key)}
				<p class="mt-3 text-xs text-[var(--color-danger)]">{msg}</p>
			{/each}

			<details class="mt-3">
				<summary class="cursor-pointer text-xs font-medium text-[var(--color-muted)]">
					{t('studio.prompts.body_preview', 'Body preview')}
				</summary>
				<pre class="mt-2 max-h-48 overflow-y-auto whitespace-pre-wrap rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] p-3 text-xs text-[var(--color-text)]">{body}</pre>
			</details>

			<div class="mt-4 flex flex-wrap items-center gap-2">
				<button
					type="submit"
					disabled={submitting || Object.keys(errors).length > 0 || !!bodyError}
					class="flex items-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-white transition-colors hover:opacity-90 disabled:opacity-50"
				>
					<Save size={14} />
					{submitting
						? t('common.submitting', 'Submitting…')
						: conflictingDraft
							? t('studio.prompts.update_draft', 'Update draft')
							: t('studio.prompts.save_draft', 'Save draft')}
				</button>
				<button
					type="button"
					onclick={copyAsMarkdown}
					class="flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-4 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-elevated)]"
				>
					{#if copiedMd}<Check size={14} />{:else}<Copy size={14} />{/if}
					{t('studio.prompts.copy_md', 'Copy as .md')}
				</button>
				<button
					type="button"
					onclick={() => { parsed = false; result = null; }}
					class="rounded-[var(--radius)] px-3 py-2 text-sm text-[var(--color-muted)] transition-colors hover:text-[var(--color-text)]"
				>
					{t('studio.prompts.reset', 'Start over')}
				</button>
			</div>
		</form>
	{/if}
</div>
