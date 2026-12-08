<script lang="ts">
	// §68 / ADR-068 — persona management in the main app shell. The list,
	// activity counters, permission gate, provisioning, and editing all use
	// the admin persona API; this page is a thin operator surface.
	import SeoHead from '#lib/seo/SeoHead.svelte';
	import { untrack } from 'svelte';
	import { goto, invalidate } from '$app/navigation';
	import { t } from '#lib/i18n/index.js';
	import {
		Bot,
		Filter,
		Pencil,
		Plus,
		Search,
		ShieldX,
		UserRound
	} from 'lucide-svelte';
	import {
		EmptyState,
		EntityHero,
		ListPageBar,
		Modal,
		PaginationControls,
		RelativeTime,
		UrlTabs,
		AutocompleteSelect,
		type UrlTab
	} from '#lib/components/ui/index.js';
	import PersonaCreateDialog from '#lib/components/personas/PersonaCreateDialog.svelte';
	import PersonaEditDialog from '#lib/components/personas/PersonaEditDialog.svelte';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import type { PageData } from './$types';
	import type { PersonaListItem } from '#lib/api/personas.js';

	let { data }: { data: PageData } = $props();

	const DEFAULT_PAGE_SIZE = 20;
	const title = $derived(t('personas.title', 'Personas — {site}'));
	const description = $derived(
		t('personas.description', 'Provision and manage AI personas that participate in the community.')
	);

	let query = $state(untrack(() => data.q));
	let status = $state(untrack(() => data.status));
	let sortChoice = $state(untrack(() => `${data.sort}:${data.dir}`));
	let searchModalOpen = $state(false);
	let createOpen = $state(false);
	let editOpen = $state(false);
	let editingPersonaId = $state('');

	$effect(() => {
		query = data.q;
		status = data.status;
		sortChoice = `${data.sort}:${data.dir}`;
	});

	const statusTabs = $derived<UrlTab[]>([
		{ value: '', label: t('personas.status_all', 'All') },
		{ value: 'active', label: t('personas.status_active', 'Active') },
		{ value: 'paused', label: t('personas.status_paused', 'Paused') },
		{ value: 'retired', label: t('personas.status_retired', 'Retired') }
	]);

	const sortOptions = $derived([
		{ value: 'created_at:desc', label: t('personas.sort_newest', 'Newest first') },
		{ value: 'created_at:asc', label: t('personas.sort_oldest', 'Oldest first') },
		{ value: 'name:asc', label: t('personas.sort_name_asc', 'Name A–Z') },
		{ value: 'name:desc', label: t('personas.sort_name_desc', 'Name Z–A') },
		{ value: 'total_actions:desc', label: t('personas.sort_most_active', 'Most active') },
		{ value: 'total_actions:asc', label: t('personas.sort_least_active', 'Least active') }
	]);

	function paramsFor(targetPage = 1): URLSearchParams {
		const params = new URLSearchParams();
		const q = query.trim();
		if (q) params.set('q', q);
		if (status) params.set('status', status);
		const [sort, dir] = sortChoice.split(':');
		if (sort && sort !== 'created_at') params.set('sort', sort);
		if (dir && dir !== 'desc') params.set('dir', dir);
		if (data.pageSize !== DEFAULT_PAGE_SIZE) params.set('page_size', String(data.pageSize));
		if (targetPage > 1) params.set('page', String(targetPage));
		return params;
	}

	function navigateWithParams(targetPage = 1) {
		const qs = paramsFor(targetPage).toString();
		void goto(qs ? `/persona?${qs}` : '/persona', { reset: false });
	}

	function onStatusChange(value: string) {
		status = value;
		navigateWithParams(1);
	}

	function onSortChange(value: string) {
		sortChoice = value;
		navigateWithParams(1);
	}

	function hrefForPage(pageNumber: number): string {
		const qs = paramsFor(pageNumber).toString();
		return qs ? `/persona?${qs}` : '/persona';
	}

	function goToPage(pageNumber: number) {
		void goto(hrefForPage(pageNumber), { reset: false });
	}

	async function refreshPersonas() {
		await invalidate('/api/v1/admin/personas');
	}

	function openEditor(persona: PersonaListItem) {
		editingPersonaId = persona.id;
		editOpen = true;
	}

	function statusBadgeClass(value: string): string {
		if (value === 'active') return 'border-[var(--color-success)]/30 bg-[var(--color-success)]/10 text-[var(--color-success)]';
		if (value === 'paused') return 'border-[var(--color-warning)]/30 bg-[var(--color-warning)]/10 text-[var(--color-warning)]';
		return 'border-[var(--color-border)] bg-[var(--color-surface-subtle)] text-[var(--color-muted)]';
	}

	function statusLabel(value: string): string {
		if (value === 'active') return t('personas.status_active', 'Active');
		if (value === 'paused') return t('personas.status_paused', 'Paused');
		if (value === 'retired') return t('personas.status_retired', 'Retired');
		return value;
	}

	function disclosureLabel(value: string): string {
		return value === 'undisclosed'
			? t('personas.disclosure_undisclosed', 'Undisclosed')
			: t('personas.disclosure_disclosed', 'Disclosed (shown as AI)');
	}

	function autonomyLabel(value: string): string {
		return value === 'autonomous'
			? t('personas.autonomy_autonomous', 'Autonomous')
			: t('personas.autonomy_queued', 'Queued (human review)');
	}
</script>

<SeoHead title={title} description={description} robots="noindex,nofollow" />

<div class="mx-auto w-full max-w-full" style="--page-gutter: max(1rem, calc((100% - 48rem)/2))">
	<EntityHero
		class="mt-4"
		icon={Bot}
		accent="var(--color-primary)"
		heading={t('personas.heading', 'Personas')}
		description={description}
		crumbs={[
			{ label: t('common.home', 'Home'), href: '/' },
			{ label: t('personas.heading', 'Personas') }
		]}
		stats={[{ icon: Bot, value: String(data.total), label: t('personas.total', 'Total personas') }]}
		share={false}
	>
		{#snippet actions(c)}
			{#if data.canManage}
				<button type="button" class={c.primary} onclick={() => (createOpen = true)}>
					<Plus size={15} />
					{t('personas.new', 'New persona')}
				</button>
			{/if}
		{/snippet}
	</EntityHero>

	<ListPageBar>
		<UrlTabs tabs={statusTabs} value={status} onValueChange={onStatusChange} class="!border-b-0 !bg-transparent" />
		{#snippet actions()}
			<div class="w-40 shrink-0">
				<AutocompleteSelect
					bind:value={sortChoice}
					options={sortOptions}
					onValueChange={onSortChange}
					placeholder={t('personas.sort_label', 'Sort')}
					ariaLabel={t('personas.sort_label', 'Sort')}
					compact
				/>
			</div>
			<button
				type="button"
				onclick={() => (searchModalOpen = true)}
				class="inline-flex shrink-0 items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
			>
				{t('common.search', 'Search')}
				{#if query.trim()}
					<span class="ms-0.5 h-2 w-2 rounded-full bg-[var(--color-primary)]" aria-hidden="true"></span>
				{/if}
				<Search size={16} />
			</button>
		{/snippet}
	</ListPageBar>

	<div id="persona-results" class="pb-6" style="margin-inline: var(--page-gutter, 0.75rem)">
		{#if data.forbidden}
			<EmptyState
				icon={ShieldX}
				title={t('personas.forbidden_title', 'Persona access required')}
				description={t('personas.forbidden_desc', 'Your account does not have permission to view personas.')}
			/>
		{:else if data.loadError}
			<EmptyState
				icon={Bot}
				title={t('personas.load_error_title', 'Personas could not be loaded')}
				description={t('personas.load_error_desc', 'Try again in a moment. If the problem continues, check the API service.')}
			/>
		{:else if data.personas.length === 0}
			<EmptyState
				icon={Bot}
				title={t('personas.empty_title', 'No personas found')}
				description={query || status
					? t('personas.empty_filtered_desc', 'Try clearing the search or status filter.')
					: t('personas.empty_desc', 'Provision your first AI persona to start managed community participation.')}
				action={data.canManage && !query && !status
					? { label: t('personas.new', 'New persona'), onclick: () => (createOpen = true) }
					: undefined}
			/>
		{:else}
			<div class="space-y-3 py-4">
				{#each data.personas as persona (persona.id)}
					<article class="rounded-[14px] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 shadow-sm">
						<div class="flex flex-col gap-4 sm:flex-row sm:items-start">
							<div class="flex min-w-0 flex-1 items-start gap-3">
								{#if persona.avatar_url}
									<img src={remoteImageUrl(persona.avatar_url)} alt="" loading="lazy" decoding="async" class="h-12 w-12 shrink-0 rounded-full object-cover" />
								{:else}
									<div class="grid h-12 w-12 shrink-0 place-items-center rounded-full bg-[var(--color-surface-subtle)] text-[var(--color-muted)]">
										<Bot size={22} />
									</div>
								{/if}
								<div class="min-w-0 flex-1">
									<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
										<h2 class="truncate text-base font-semibold text-[var(--color-text)]">{persona.profile_name || persona.backing_username}</h2>
										<span class="text-sm text-[var(--color-muted)]">@{persona.backing_username}</span>
									</div>
									{#if persona.profile_tagline}
										<p class="mt-1 line-clamp-2 text-sm text-[var(--color-text-subtle)]">{persona.profile_tagline}</p>
									{/if}
									<div class="mt-3 flex flex-wrap items-center gap-2 text-xs">
										<span class="rounded-full border px-2 py-1 font-medium {statusBadgeClass(persona.status)}">{statusLabel(persona.status)}</span>
										<span class="rounded-full border border-[var(--color-border)] px-2 py-1 text-[var(--color-muted)]">{disclosureLabel(persona.disclosure_mode)}</span>
										<span class="rounded-full border border-[var(--color-border)] px-2 py-1 text-[var(--color-muted)]">{autonomyLabel(persona.autonomy_mode)}</span>
										{#if persona.voice_name}
											<span class="rounded-full border border-[var(--color-border)] px-2 py-1 text-[var(--color-muted)]">{persona.voice_name}</span>
										{/if}
										{#if persona.geo_space_name}
											<span class="rounded-full border border-[var(--color-border)] px-2 py-1 text-[var(--color-muted)]">{persona.geo_space_name}</span>
										{/if}
									</div>
								</div>
							</div>

							<div class="flex shrink-0 flex-row items-center gap-2 sm:flex-col sm:items-end">
								<a
									href={`/u/${encodeURIComponent(persona.backing_username)}`}
									class="inline-flex items-center gap-1.5 rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2 text-sm font-medium text-[var(--color-text)] transition-colors hover:bg-[var(--color-surface-subtle)]"
								>
									<UserRound size={15} />
									{t('personas.view_profile', 'View profile')}
								</a>
								{#if data.canManage}
									<button
										type="button"
										onclick={() => openEditor(persona)}
										class="inline-flex items-center gap-1.5 rounded-[var(--radius)] bg-[var(--color-primary)] px-3 py-2 text-sm font-medium text-[var(--color-primary-contrast)] transition-opacity hover:opacity-90"
									>
										<Pencil size={15} />
										{t('personas.edit', 'Edit')}
									</button>
								{/if}
							</div>
						</div>

						<div class="mt-4 flex flex-wrap gap-x-5 gap-y-2 border-t border-[var(--color-border)] pt-3 text-xs text-[var(--color-muted)]">
							<span>{t('personas.total_actions', 'Actions')}: <strong class="text-[var(--color-text)]">{persona.total_actions ?? 0}</strong></span>
							{#if persona.last_action_at}
								<span>{t('personas.last_action', 'Last action')}: <RelativeTime iso={persona.last_action_at} /></span>
							{/if}
							{#if persona.created_at}
								<span>{t('personas.created', 'Created')}: <RelativeTime iso={persona.created_at} /></span>
							{/if}
						</div>
					</article>
				{/each}
			</div>

			{#if data.totalPages > 1}
				<div class="flex justify-center border-t border-[var(--color-border)] py-4">
					<PaginationControls page={data.page} totalPages={data.totalPages} onPageChange={goToPage} hrefForPage={hrefForPage} />
				</div>
			{/if}
		{/if}
	</div>
</div>

<Modal bind:open={searchModalOpen} title={t('common.search', 'Search')} icon={Search} size="sm">
	{#snippet children(close)}
		<form
			class="space-y-4"
			onsubmit={(event) => {
				event.preventDefault();
				close();
				navigateWithParams(1);
			}}
		>
			<div>
				<label for="persona-search" class="mb-1.5 block text-xs font-medium text-[var(--color-muted)]">{t('personas.search_label', 'Search personas')}</label>
				<input
					id="persona-search"
					type="search"
					bind:value={query}
					placeholder={t('personas.search_placeholder', 'Search by name or username…')}
					class="w-full rounded-[var(--radius)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm text-[var(--color-text)] focus:border-[var(--color-primary)] focus:outline-none"
				/>
			</div>
			<div class="flex justify-end gap-2">
				{#if query}
					<button
						type="button"
						class="rounded-[var(--radius)] border border-[var(--color-border)] px-3 py-2 text-sm"
						onclick={() => {
							query = '';
							close();
							navigateWithParams(1);
						}}
					>
						{t('common.clear', 'Clear')}
					</button>
				{/if}
				<button type="submit" class="inline-flex items-center gap-2 rounded-[var(--radius)] bg-[var(--color-primary)] px-4 py-2 text-sm font-medium text-[var(--color-primary-contrast)]">
					<Filter size={15} />
					{t('common.apply', 'Apply')}
				</button>
			</div>
		</form>
	{/snippet}
</Modal>

{#if data.canManage}
	<PersonaCreateDialog bind:open={createOpen} oncreated={refreshPersonas} />
	{#if editingPersonaId}
		<PersonaEditDialog bind:open={editOpen} personaId={editingPersonaId} onsaved={refreshPersonas} />
	{/if}
{/if}
