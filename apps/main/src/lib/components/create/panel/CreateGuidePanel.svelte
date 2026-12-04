<script lang="ts">
	import { t } from '#lib/i18n/index.js';
	import type { BlogSeries, MediaAsset, MeSpace } from '#lib/types/index.js';
	import SeriesSelector from './SeriesSelector.svelte';
	import SpaceSelector from '../SpaceSelector.svelte';
	import TagInput from '../TagInput.svelte';
	import CoverUploader from '../CoverUploader.svelte';

	type FocusedField = 'space' | 'tags' | 'series' | 'body' | null;

	interface Props {
		focusedField: FocusedField;
		series: BlogSeries[];
		seriesId: string | null;
		spaces: MeSpace[];
		spaceIds: string[];
		tags: string[];
		maxTags?: number;
		/** Hide when a tag-sourced custom field is the canonical tag editor. */
		hideTags?: boolean;
		coverMediaId: string | null;
		coverPreviewUrl: string | null;
		onseries: (id: string | null) => void;
		onseriesfocus: () => void;
		onspace: (ids: string[]) => void;
		onspacefocus: () => void;
		ontags: (next: string[]) => void;
		ontagsfocus: () => void;
		oncoveruploaded: (asset: MediaAsset) => void;
		oncoverremove: () => void;
		onedit: () => void;
		/** TypeEntry.supportsSeries — false hides the series selector (lists,
		 *  stories, videos, comparisons, news don't join blog series). */
		supportsSeries?: boolean;
	}

	let {
		focusedField,
		series = $bindable(),
		seriesId,
		spaces = $bindable(),
		spaceIds,
		tags,
		maxTags = 5,
		hideTags = false,
		coverMediaId,
		coverPreviewUrl,
		onseries,
		onseriesfocus,
		onspace,
		onspacefocus,
		ontags,
		ontagsfocus,
		oncoveruploaded,
		oncoverremove,
		onedit,
		supportsSeries = true
	}: Props = $props();

	const helpKey = $derived(
		focusedField ? `create.guide.${focusedField}` : 'create.guide.default'
	);
</script>

<div class="guide-panel">
	<div class="guide-help">
		<p class="guide-text">{t(helpKey)}</p>
	</div>

	<div class="guide-footer">
		<div class="footer-section">
			<span class="footer-label">{t('create.label.cover')}</span>
			<CoverUploader
				mediaId={coverMediaId}
				previewUrl={coverPreviewUrl}
				onUploaded={oncoveruploaded}
				onRemove={oncoverremove}
			/>
		</div>
		{#if !hideTags}
			<div class="footer-section">
				<span class="footer-label">{t('create.label.tags')}</span>
				<TagInput
					{tags}
					{maxTags}
					onTags={(next) => { ontags(next); onedit(); }}
					onfocus={ontagsfocus}
				/>
			</div>
		{/if}
		{#if supportsSeries}
			<div class="footer-section">
				<span class="footer-label">{t('create.label.series')}</span>
				<SeriesSelector
					bind:series
					{seriesId}
					onselect={(id) => { onseries(id); onedit(); }}
					onfocus={onseriesfocus}
				/>
			</div>
		{/if}
		<div class="footer-section">
			<span class="footer-label">{t('create.label.space')}</span>
			<SpaceSelector
				bind:spaces
				{spaceIds}
				onChange={(ids) => { onspace(ids); onedit(); }}
				onfocus={onspacefocus}
			/>
		</div>
	</div>
</div>

<style>
	.guide-panel {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 0.75rem;
	}

	.guide-help {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.guide-text {
		margin: 0;
		font-size: 0.8125rem;
		color: var(--color-muted);
		line-height: 1.5;
	}

	.guide-footer {
		display: flex;
		flex-direction: column;
		gap: 16px;
		margin-top: auto;
		padding-top: 16px;
		border-top: 1px solid var(--color-border);
	}

	.footer-section {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.footer-label {
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--color-muted);
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
</style>
