<script lang="ts">
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { toolOgCard } from '#lib/seo/og.js';
	import { untrack, onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { t } from '#lib/i18n/index.js';
	import { page } from '$app/state';
	import {
		BadgeCheck,
		Route,
		Clock,
		DollarSign,
		MapPin,
		ChevronDown,
		ChevronUp
	} from 'lucide-svelte';
	import { EmptyState, LoadingSkeleton, SelectField } from '#lib/components/ui/index.js';
	import { api } from '#lib/api/client.js';
	import type {
		GeoCountry,
		CredentialProfession,
		CredentialPathwayWithAi,
		CredentialCommunityNote,
		CredentialPathwayDetail
	} from '#lib/types/index.js';
	import type { PageData } from './$types';
	import ToolHeader from '#lib/components/tools/ToolHeader.svelte';
	import CredentialPathwayDetailPanel from '#lib/components/tools/CredentialPathwayDetailPanel.svelte';

	/**
	 * Professional Credential Checker tool — §94.
	 * Destination → profession → optional issuing country → pathway cards.
	 * Click a card to expand detail (fetches /credentials/{id} which returns
	 * { pathway, notes }). Authed users can submit community notes.
	 */
	let { data }: { data: PageData } = $props();

	const title = $derived(t('credential_checker.title', 'Professional Credential Checker'));
	const description = $derived(
		t(
			'credential_checker.subtitle',
			'Look up credential recognition pathways for your profession — regulatory body, timeline, cost, and steps.'
		)
	);

	const destinations = $derived<GeoCountry[]>(data.destinations);
	const professions = $derived<CredentialProfession[]>(data.professions);
	let pathways = $state<CredentialPathwayWithAi[]>(untrack(() => data.pathways));
	const authed = $derived(data.authed);

	let selectedDest = $state(untrack(() => data.initialDestId ?? ''));
	let selectedProfession = $state(untrack(() => data.initialProfessionId ?? ''));
	let selectedIssuing = $state(untrack(() => page.url.searchParams.get('issuing') ?? ''));
	let loadingPathways = $state(false);
	let pathwaysError = $state('');
	let hasSearched = $state(untrack(() => data.pathways.length > 0));

	// Expanded detail state
	let expandedId = $state<string | null>(null);
	let detailPathway = $state<CredentialPathwayWithAi | null>(null);
	let detailNotes = $state<CredentialCommunityNote[]>([]);
	let loadingDetail = $state(false);


	// Group professions by category for the selector.
	const professionGroups = $derived.by(() => {
		const groups: Record<string, CredentialProfession[]> = {};
		for (const p of professions) {
			const cat = p.category ?? t('credential_checker.uncategorized', 'Other');
			if (!groups[cat]) groups[cat] = [];
			groups[cat].push(p);
		}
		return groups;
	});

	// Flatten grouped professions into SelectField options (optgroup not
	// supported by Bits UI Select; category is prefixed instead).
	const professionOptions = $derived(
		Object.entries(professionGroups).flatMap(([category, items]) =>
			items.map((p) => ({ value: p.id, label: `${category} — ${p.name}` }))
		)
	);

	const destinationOptions = $derived(
		destinations.map((d) => ({ value: d.id, label: d.name }))
	);

	async function loadPathways() {
		if (!selectedDest || !selectedProfession) return;
		hasSearched = true;
		expandedId = null;
		detailPathway = null;
		detailNotes = [];
		pathwaysError = '';
		loadingPathways = true;
		const params = new URLSearchParams({
			dest: selectedDest,
			profession: selectedProfession
		});
		if (selectedIssuing) params.set('issuing', selectedIssuing);
		const res = await api.get<CredentialPathwayWithAi[]>(
			`/credentials?${params.toString()}`
		);
		loadingPathways = false;
		if (res.error) {
			pathways = [];
			pathwaysError =
				res.error.message ||
				t('credential_checker.load_failed', 'Could not load pathways. Please try again.');
		} else {
			pathways = res.data ?? [];
			pathwaysError = '';
		}
		syncUrl();
	}

	// Keep the URL in sync so searches are shareable (shallow — no reload).
	function syncUrl() {
		const url = new URL(page.url.href);
		if (selectedDest) url.searchParams.set('dest', selectedDest); else url.searchParams.delete('dest');
		if (selectedProfession) url.searchParams.set('profession', selectedProfession); else url.searchParams.delete('profession');
		if (selectedIssuing) url.searchParams.set('issuing', selectedIssuing); else url.searchParams.delete('issuing');
		goto(url, { shallow: true, replace: true });
	}

	function onSearch(e: Event) {
		e.preventDefault();
		loadPathways();
	}

	function onDestChange() {
		pathways = [];
		hasSearched = false;
		expandedId = null;
	}

	async function toggleDetail(pathway: CredentialPathwayWithAi) {
		if (expandedId === pathway.id) {
			expandedId = null;
			detailPathway = null;
			detailNotes = [];
			return;
		}
		expandedId = pathway.id;
		loadingDetail = true;
		// /credentials/{id} returns { pathway, notes } — non-standard envelope.
		const res = await api.get<CredentialPathwayDetail>(`/credentials/${pathway.id}`);
		loadingDetail = false;
		if (!res.error && res.data) {
			detailPathway = res.data.pathway;
			detailNotes = res.data.notes ?? [];
		} else {
			// Fallback: use the list-row data if the detail fetch fails.
			detailPathway = pathway;
			detailNotes = [];
		}
	}



	// If SSR pre-fetched pathways (deep link with ?dest=&profession=), the
	// selectors are already synced from data.initial* — except ?issuing=,
	// which SSR does not apply, so re-run the search to match the URL.
	onMount(() => {
		if (data.initialDestId && data.initialProfessionId && selectedIssuing) {
			loadPathways();
		}
	});
</script>

<SeoHead title={title} description={description} ogTitle={title}
	ogImage={toolOgCard(page.url.origin, page.url.pathname)}
/>

<div class="mx-auto w-full max-w-3xl">
	<div class="px-4 pt-4">
		<ToolHeader icon={BadgeCheck} title={title} description={description} />
		<!-- ADR-102: orientation-only disclaimer — this is not a regulatory decision -->
		<p class="mt-2 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface-subtle)] px-3 py-2 text-xs text-[var(--color-muted)]">
			{t(
				'credential_checker.disclaimer',
				'For orientation only — this is not a regulatory decision or legal advice. Always verify requirements with the official regulatory body.'
			)}
		</p>
	</div>

	{#if destinations.length === 0 || professions.length === 0}
		<div class="p-4">
			<EmptyState
				icon={BadgeCheck}
				title={t('credential_checker.no_data', 'No data available')}
				body={t(
					'credential_checker.no_data_desc',
					'Credential data has not been configured yet. Please check back later.'
				)}
			/>
		</div>
	{:else}
		<!-- Selectors -->
		<form onsubmit={onSearch} class="space-y-4 px-4 py-3">
			<!-- Destination selector (geo-aware, first axis) -->
			<div>
				<label
					for="cc-dest"
					class="block text-xs font-medium uppercase tracking-wide text-[var(--color-muted)]"
				>
					{t('geo.destination', 'Destination')}
				</label>
				<div class="mt-2">
					<SelectField
						id="cc-dest"
						value={selectedDest}
						options={destinationOptions}
						placeholder={t('geo.select_destination', 'Select a country…')}
						onValueChange={(v) => {
							selectedDest = v;
							onDestChange();
						}}
					/>
				</div>
			</div>

			<!-- Profession + issuing country -->
			<div class="flex flex-wrap items-end gap-3">
				<div class="flex-1 min-w-[200px]">
					<label
						for="cc-profession"
						class="block text-xs font-medium uppercase tracking-wide text-[var(--color-muted)]"
					>
						{t('credential_checker.profession', 'Profession')}
					</label>
					<div class="mt-2">
						<SelectField
							id="cc-profession"
							value={selectedProfession}
							options={professionOptions}
							placeholder={t('credential_checker.select_profession', 'Select a profession…')}
							onValueChange={(v) => (selectedProfession = v)}
						/>
					</div>
				</div>

				<div class="flex-1 min-w-[200px]">
					<label
						for="cc-issuing"
						class="block text-xs font-medium uppercase tracking-wide text-[var(--color-muted)]"
					>
						{t('credential_checker.issuing_country', 'Issuing country (optional)')}
					</label>
					<div class="mt-2">
						<SelectField
							id="cc-issuing"
							value={selectedIssuing}
							options={destinationOptions}
							placeholder={t('geo.select_destination', 'Select a country…')}
							onValueChange={(v) => (selectedIssuing = v)}
						/>
					</div>
				</div>

				<button
					type="submit"
					disabled={!selectedDest || !selectedProfession}
					class="rounded-[var(--radius)] bg-[var(--color-primary)] px-5 py-2 text-sm font-medium text-[var(--color-primary-contrast)] transition-colors hover:bg-[var(--color-primary-hover)] disabled:cursor-not-allowed disabled:opacity-50"
				>
					{t('credential_checker.search', 'Search')}
				</button>
			</div>
		</form>

		<!-- Pathway list -->
		<div class="p-4">
			{#if pathwaysError}
				<p class="mb-3 text-sm text-[var(--color-danger)]">{pathwaysError}</p>
			{/if}
			{#if loadingPathways}
				<div class="space-y-3">
					{#each Array(3) as _}
						<LoadingSkeleton variant="card" count={1} />
					{/each}
				</div>
			{:else if hasSearched && pathways.length === 0}
				<EmptyState
					icon={BadgeCheck}
					title={t('credential_checker.no_pathways', 'No pathways found')}
					body={t(
						'credential_checker.no_pathways_desc',
						'No credential recognition pathways are available for this selection yet.'
					)}
				/>
			{:else if pathways.length > 0}
				<div class="space-y-3">
					{#each pathways as pathway (pathway.id)}
						<div class="overflow-hidden rounded-[var(--radius-card)] border border-[var(--color-border)] bg-[var(--color-surface)]">
							<!-- Card header (click to expand) -->
							<button
								type="button"
								onclick={() => toggleDetail(pathway)}
								class="w-full p-4 text-start transition-colors hover:bg-[var(--color-surface-subtle)]"
								aria-expanded={expandedId === pathway.id}
							>
								<div class="flex items-start justify-between gap-3">
									<div class="min-w-0">
										<h3 class="text-base font-semibold text-[var(--color-text)]">
											{pathway.profession_name}
										</h3>
										<p class="mt-0.5 text-sm text-[var(--color-muted)]">
											{pathway.regulatory_body}
										</p>
										<div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--color-muted)]">
											<span class="flex items-center gap-1">
												<Route size={12} />
												{pathway.pathway_type}
											</span>
											{#if pathway.timeline_estimate}
												<span class="flex items-center gap-1">
													<Clock size={12} />
													{pathway.timeline_estimate}
												</span>
											{/if}
											{#if pathway.cost_estimate_usd}
												<span class="flex items-center gap-1">
													<DollarSign size={12} />
													{pathway.cost_estimate_usd}
												</span>
											{/if}
											{#if pathway.issuing_space_name}
												<span class="flex items-center gap-1">
													<MapPin size={12} />
													{pathway.issuing_space_name}
												</span>
											{/if}
										</div>
									</div>
									{#if expandedId === pathway.id}
										<ChevronUp size={20} class="mt-1 flex-shrink-0 text-[var(--color-muted)]" />
									{:else}
										<ChevronDown size={20} class="mt-1 flex-shrink-0 text-[var(--color-muted)]" />
									{/if}
								</div>
							</button>

							<!-- Expanded detail -->
							{#if expandedId === pathway.id}
								<div class="space-y-4 border-t border-[var(--color-border)] p-4">
									{#if loadingDetail}
										<LoadingSkeleton variant="lines" />
									{:else if detailPathway}
										<CredentialPathwayDetailPanel pathway={detailPathway} notes={detailNotes} {authed} />
									{/if}
								</div>
							{/if}
						</div>
					{/each}
				</div>
			{:else if !hasSearched}
				<EmptyState
					icon={BadgeCheck}
					title={t('credential_checker.select_prompt', 'Select a destination and profession')}
					body={t(
						'credential_checker.select_prompt_desc',
						'Choose your destination country and profession to view credential recognition pathways.'
					)}
				/>
			{/if}
		</div>

		<!-- Cross-link to ECA guide (academic assessments ≠ professional licensure) -->
		<div class="m-4 mt-0 rounded-[var(--radius-card)] border border-dashed border-[var(--color-border)] p-4 text-center text-sm text-[var(--color-muted)]">
			{t('credential_checker.eca_hint', 'Looking for academic credential assessment (ECA) instead?')}
			<a href="/tools/eca-guide" class="font-medium underline text-[var(--color-primary-text)]">
				{t('credential_checker.eca_link', 'ECA Guide')}
			</a>
		</div>
	{/if}
</div>
