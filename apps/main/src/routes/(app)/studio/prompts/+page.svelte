<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	// Ref: .jeos/specs/2026-09-18-studio-web-prompts-tab.md — Prompts tab in
	// the composer idiom: content type / guide category / title / generated
	// prompt / import panel in the main column, the Prompt|Structure|Journey|
	// Settings inspector in the right rail — same contract as /studio/create.
	import { onMount, untrack } from 'svelte';
	import { t } from '#lib/i18n/index.js';
	import PromptBuilder from '#lib/components/studio/PromptBuilder.svelte';
	import PromptRightPanel from '#lib/components/studio/PromptRightPanel.svelte';
	import ImportPanel from '#lib/components/studio/ImportPanel.svelte';
	import IntelWorkflow from '#lib/components/studio/intel/IntelWorkflow.svelte';
	import { loadStudioDefaults } from '#lib/studio/defaults.js';
	import { studioMobile, resetStudioMobileBridge } from '#lib/studio/mobileView.svelte.js';
	import {
		DEFAULT_PROMPT_VALUES,
		promptFromDefaults,
		type PromptFormValues
	} from '#lib/studio/types.js';
	import type { PageData } from './$types';

	let { data }: { data: PageData } = $props();

	let values = $state<PromptFormValues>(structuredClone(DEFAULT_PROMPT_VALUES));

	// Spec 2026-12-14-studio-intel-workflow.md — the tab bar switches between
	// the freeform builder and the intel-grounded workflow. Switching back to
	// freeform clears values.intel so a stale record cannot silently leak
	// into an unrelated prompt.
	let activeTab = $state<'freeform' | 'intel'>('freeform');
	function selectTab(tab: 'freeform' | 'intel') {
		activeTab = tab;
		if (tab === 'freeform' && values.intel) {
			values = { ...values, intel: null };
		}
	}

	// Local reactive copy of the spaces list — SpaceSelector appends a newly
	// created space via bind:, and load data is not a valid binding target.
	let spaces = $state(untrack(() => data.spaces));
	let series = $state(untrack(() => data.series));

	// Saved project defaults pre-fill the form once on mount — before the
	// user can interact — which satisfies "pre-fill only untouched fields"
	// in practice.
	onMount(() => {
		const defaults = loadStudioDefaults();
		if (data.canPersona) {
			values = promptFromDefaults(defaults);
		} else {
			// Member mode: persona/voice defaults are meaningless.
			const { default_persona_id: _p, default_voice_id: _v, ...memberDefaults } = defaults;
			values = promptFromDefaults(memberDefaults);
		}
	});

	// Mobile type bridge — the studio layout's content-type FAB modal reads
	// this registration; selecting a type mirrors the builder's own picker
	// (type change clears guide_category). Also resets the editor/config
	// column to the editor on (re)entry.
	onMount(() => {
		studioMobile.section = 'editor';
	});
	$effect(() => {
		studioMobile.typeItems = data.contentTypes.map((ct) => ({ id: ct.value, label: ct.label }));
		studioMobile.selectedTypeId = values.content_type || null;
		studioMobile.typeLocked = false;
		studioMobile.selectType = (id: string) => {
			values.content_type = id;
			values.guide_category = '';
		};
		return resetStudioMobileBridge;
	});

	const spaceName = $derived(
		spaces.find((s) => s.id === values.space_id)?.name ?? ''
	);
	// agent.skip_hitl (§103) — shared by the builder, the import flow, and
	// the right rail so all three apply the same high-stakes hold rule the
	// server action enforces.
	const canSkipHitl = $derived(
		!!(data.user?.permissions?.includes('*') || data.user?.permissions?.includes('agent.skip_hitl'))
	);
	const maxTags = $derived(
		typeof data.siteSettings?.['content.max_tags'] === 'number'
			? (data.siteSettings['content.max_tags'] as number)
			: 5
	);
	const contentMinLength = $derived(
		typeof data.siteSettings?.['content.min_length'] === 'number'
			? (data.siteSettings['content.min_length'] as number)
			: undefined
	);
</script>

<SeoHead title={`${t('studio.tabs.prompts', 'Prompts')} — ${t('studio.title', 'Studio — {site}')}`} robots="noindex" description={t('studio.prompts_description', 'Reusable generation prompts for your content pipeline.')} />

{#if data.lookupWarnings.length > 0}
	<div class="lookup-warning" role="status">
		{t('studio.prompts.lookup_failed', 'Some option lists failed to load ({list}) — those pickers may be incomplete.', { list: data.lookupWarnings.join(', ') })}
	</div>
{/if}

{#if data.canIntel}
	<div class="studio-tabbar" role="tablist">
		<button
			type="button"
			role="tab"
			aria-selected={activeTab === 'freeform'}
			class:active={activeTab === 'freeform'}
			onclick={() => selectTab('freeform')}
		>
			{t('studio.prompts.tab_freeform', 'Freeform')}
		</button>
		<button
			type="button"
			role="tab"
			aria-selected={activeTab === 'intel'}
			class:active={activeTab === 'intel'}
			onclick={() => selectTab('intel')}
		>
			{t('studio.prompts.tab_intel', 'From Intel')}
		</button>
	</div>
{/if}

<div class="composer-grid" data-mobile-section={studioMobile.section}>
	<div class="composer-main">
		{#if activeTab === 'intel' && data.canIntel}
			<IntelWorkflow
				intel={values.intel}
				onChange={(intel) => (values = { ...values, intel })}
			/>
		{/if}
		<PromptBuilder
			bind:values
			contentTypes={data.contentTypes}
			canPersona={data.canPersona}
			personas={data.personas}
			voices={data.voices}
			{spaceName}
			{canSkipHitl}
		/>
		<ImportPanel
			contentTypes={data.contentTypes}
			{spaces}
			drafts={data.drafts}
			visibilityOptions={data.visibilityOptions}
			statusOptions={data.statusOptions}
			{canSkipHitl}
			{contentMinLength}
			intel={activeTab === 'intel' ? values.intel : null}
		/>
	</div>

	<aside class="composer-right">
		<PromptRightPanel
			bind:values
			bind:spaces
			bind:series
			assessmentDimensions={data.assessmentDimensions}
			{maxTags}
			canPersona={data.canPersona}
			personas={data.personas}
			voices={data.voices}
			statusOptions={data.statusOptions}
			visibilityOptions={data.visibilityOptions}
			{canSkipHitl}
		/>
	</aside>
</div>

<style>
	.studio-tabbar {
		display: flex;
		gap: 0.25rem;
		margin-bottom: 1rem;
		border-bottom: 1px solid var(--color-border);
	}

	.studio-tabbar button {
		border: none;
		background: none;
		padding: 0.5rem 1rem;
		font-size: 0.875rem;
		color: var(--color-muted);
		cursor: pointer;
		border-bottom: 2px solid transparent;
		margin-bottom: -1px;
	}

	.studio-tabbar button:hover {
		color: var(--color-text);
	}

	.studio-tabbar button.active {
		color: var(--color-text);
		font-weight: 600;
		border-bottom-color: var(--color-primary);
	}

	.lookup-warning {
		margin-bottom: 1rem;
		border: 1px solid var(--color-border);
		border-radius: var(--radius);
		background: var(--color-surface-elevated);
		padding: 0.5rem 0.75rem;
		font-size: 0.75rem;
		color: var(--color-warning);
	}

	/* Same grid contract as CreateShell's .composer-grid. */
	.composer-grid {
		display: grid;
		grid-template-columns: 1fr 320px;
		gap: 1.5rem;
	}

	.composer-main {
		display: flex;
		flex-direction: column;
		gap: 1rem;
		min-width: 0;
	}

	.composer-right {
		min-width: 0;
	}

	@media (max-width: 1023px) {
		.composer-grid {
			grid-template-columns: 1fr;
		}
	}

	/* Mobile: the layout's swap FAB shows one column at a time. */
	@media (max-width: 639px) {
		.composer-grid[data-mobile-section='editor'] > .composer-right {
			display: none;
		}
		.composer-grid[data-mobile-section='config'] > .composer-main {
			display: none;
		}
	}
</style>
