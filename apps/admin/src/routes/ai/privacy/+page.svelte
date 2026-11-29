<script lang="ts">
	// /ai/privacy — Admin AI privacy exemption management (§103). Platform-wide
	// inventory of profile/content/custom-field AI exemptions with search,
	// exempt-state filtering, pagination, and per-row toggles writing through
	// PUT /admin/ai-privacy. Gated by agent.privacy.manage.
	//
	// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Privacy Exemption)

	import { t } from '#lib/stores/i18n.svelte.js';
	import { hasPermission } from '#lib/stores/permissions.svelte.js';
	import { apiFetch } from '#lib/api.js';
	import { initTabParam, bindTabParam } from '#lib/utils/url-sync.svelte.js';
	import AccessDenied from '#lib/components/AccessDenied.svelte';
	import {
		Shield, ShieldCheck, Loader2, AlertCircle, Search,
		ChevronLeft, ChevronRight, EyeOff
	} from 'lucide-svelte';

	// ─── Types ────────────────────────────────────────────────────────
	interface PrivacyUserRow {
		id: string;
		username: string;
		display_name: string;
		ai_exempt: boolean;
		updated_at?: string;
	}
	interface PrivacyContentRow {
		id: string;
		title: string;
		content_type: string;
		status: string;
		ai_exempt: boolean;
		owner_user_id: string | null;
		owner_username: string;
		owner_display_name: string;
		updated_at?: string;
	}
	interface PrivacyCFVRow {
		id: string;
		parent_entity_type: string;
		parent_entity_id: string;
		field_label: string;
		field_key: string;
		parent_title: string;
		value_preview: string;
		can_view: boolean;
		ai_exempt: boolean;
		owner_user_id: string | null;
		owner_username: string;
		owner_display_name: string;
		updated_at?: string;
	}

	type Tab = 'users' | 'content' | 'custom-fields';
	type PrivacyRow = PrivacyUserRow | PrivacyContentRow | PrivacyCFVRow;

	interface ListState<T> {
		rows: T[];
		total: number;
		page: number;
		pageSize: number;
		q: string;
		exempt: '' | 'true' | 'false';
		loading: boolean;
		error: string;
		// Set of row ids with an in-flight toggle — concurrent toggles on
		// different rows each keep their own pending state.
		busyIds: Set<string>;
		loaded: boolean;
	}

	function newListState<T>(): ListState<T> {
		return { rows: [], total: 0, page: 1, pageSize: 25, q: '', exempt: '', loading: false, error: '', busyIds: new Set<string>(), loaded: false };
	}

	// ─── State ────────────────────────────────────────────────────────
	const TABS: Tab[] = ['users', 'content', 'custom-fields'];
	let activeTab = $state<Tab>(initTabParam('users', { valid: TABS }));
	bindTabParam(() => activeTab, (v) => (activeTab = v), { valid: TABS, preserve: [] });

	const canManage = $derived(hasPermission('agent.privacy.manage'));

	let users = $state<ListState<PrivacyUserRow>>(newListState());
	let content = $state<ListState<PrivacyContentRow>>(newListState());
	let cfvs = $state<ListState<PrivacyCFVRow>>(newListState());

	function tabState(tab: Tab): ListState<PrivacyRow> {
		// All three row shapes expose id/ai_exempt/updated_at; per-tab detail
		// columns narrow with the union in the template.
		return (tab === 'users' ? users : tab === 'content' ? content : cfvs) as unknown as ListState<PrivacyRow>;
	}

	// ─── Data loading ─────────────────────────────────────────────────
	async function loadTab(tab: Tab) {
		const st = tabState(tab);
		st.loading = true;
		st.error = '';
		const params = new URLSearchParams();
		params.set('page_size', String(st.pageSize));
		params.set('page_offset', String((st.page - 1) * st.pageSize));
		if (st.q.trim()) params.set('q', st.q.trim());
		if (st.exempt) params.set('exempt', st.exempt);
		const res = await apiFetch<unknown[]>(`/admin/ai-privacy/${tab === 'custom-fields' ? 'custom-field-values' : tab}?${params}`);
		st.loading = false;
		st.loaded = true;
		if (res.error) {
			st.error = res.error.message;
			return;
		}
		st.rows = (res.data ?? []) as PrivacyRow[];
		st.total = (res.body as { meta?: { total?: number } } | null)?.meta?.total ?? st.rows.length;
	}

	// Lazy-load each tab once permission resolves.
	$effect(() => {
		if (!canManage) return;
		const st = tabState(activeTab);
		if (!st.loaded && !st.loading) void loadTab(activeTab);
	});

	function reload(tab: Tab) {
		const st = tabState(tab);
		st.page = 1;
		void loadTab(tab);
	}

	function changePage(tab: Tab, delta: number) {
		const st = tabState(tab);
		const maxPage = Math.max(1, Math.ceil(st.total / st.pageSize));
		const next = Math.min(maxPage, Math.max(1, st.page + delta));
		if (next === st.page) return;
		st.page = next;
		void loadTab(tab);
	}

	// ─── Exemption toggles ────────────────────────────────────────────
	async function toggle(tab: Tab, row: PrivacyRow) {
		const st = tabState(tab);
		st.busyIds = new Set(st.busyIds).add(row.id);
		st.error = '';
		const entityType = tab === 'users' ? 'profile' : tab === 'content' ? 'content' : 'custom_field_value';
		const res = await apiFetch<{ ai_exempt: boolean }>(`/admin/ai-privacy`, {
			method: 'PUT',
			body: JSON.stringify({ entity_type: entityType, entity_id: row.id, ai_exempt: !row.ai_exempt })
		});
		if (res.error) {
			st.error = res.error.message;
		} else if (res.data) {
			// Adopt the server-authoritative flag rather than negating local
			// state — the row may have drifted since it was rendered.
			row.ai_exempt = res.data.ai_exempt;
		}
		const nextBusy = new Set(st.busyIds);
		nextBusy.delete(row.id);
		st.busyIds = nextBusy;
	}

	function totalPages(st: { total: number; pageSize: number }): number {
		return Math.max(1, Math.ceil(st.total / st.pageSize));
	}

	function ownerLabel(row: { owner_username?: string; owner_display_name?: string }): string {
		if (!row.owner_username) return '—';
		return row.owner_display_name ? `${row.owner_display_name} (@${row.owner_username})` : `@${row.owner_username}`;
	}

	// Row-specific accessible name so screen-reader users can tell which row
	// each switch controls.
	function rowLabel(tab: Tab, row: PrivacyRow): string {
		if (tab === 'users') {
			const u = row as PrivacyUserRow;
			return u.display_name ? `${u.display_name} (@${u.username})` : `@${u.username}`;
		}
		if (tab === 'content') {
			return (row as PrivacyContentRow).title || t('ai_privacy.untitled', 'Untitled');
		}
		return (row as PrivacyCFVRow).field_label;
	}

	function toggleAriaLabel(tab: Tab, row: PrivacyRow): string {
		return t('ai_privacy.toggle_row_for', 'Toggle AI exemption for {item}').replace('{item}', rowLabel(tab, row));
	}

	function hasOwner(row: PrivacyRow): boolean {
		const r = row as PrivacyCFVRow;
		return !!r.owner_user_id && r.owner_user_id !== '00000000-0000-0000-0000-000000000000';
	}
</script>

<svelte:head>
	<title>{t('ai_privacy.title', 'AI Privacy Exemptions')} — Admin</title>
</svelte:head>

{#if !canManage}
	<AccessDenied />
{:else}
	<div class="p-6">
		<div class="mb-6">
			<h1 class="flex items-center gap-2 text-xl font-semibold text-foreground">
				<Shield class="h-5 w-5" />
				{t('ai_privacy.title', 'AI Privacy Exemptions')}
			</h1>
			<p class="mt-1 text-sm text-muted">
				{t('ai_privacy.desc', 'Manage which user data the AI agent may read. Exempt rows are never placed into LLM prompts or provider context.')}
			</p>
		</div>

		<!-- Tabs -->
		<div class="mb-4 flex gap-1 border-b border-border">
			{#each TABS as tab (tab)}
				<button
					type="button"
					class="px-4 py-2 text-sm font-medium transition-colors {activeTab === tab
						? 'border-b-2 border-primary text-foreground'
						: 'text-muted hover:text-foreground'}"
					onclick={() => (activeTab = tab)}
				>
					{tab === 'users'
						? t('ai_privacy.tab_users', 'User Profiles')
						: tab === 'content'
							? t('ai_privacy.tab_content', 'Content')
							: t('ai_privacy.tab_cfvs', 'Custom Fields')}
				</button>
			{/each}
		</div>

		{#each TABS as tab (tab)}
			{@const st = tabState(tab)}
			{#if activeTab === tab}
				<!-- Toolbar: search + exempt filter -->
				<div class="mb-4 flex flex-wrap items-center gap-3">
					<form
						class="relative"
						onsubmit={(e) => { e.preventDefault(); reload(tab); }}
					>
						<Search class="pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted" />
						<input
							type="search"
							bind:value={st.q}
							placeholder={t('ai_privacy.search', 'Search…')}
							aria-label={t('ai_privacy.search', 'Search…')}
							class="w-64 rounded-md border border-border bg-background py-2 pe-3 ps-9 text-sm text-foreground"
						/>
					</form>
					<select
						bind:value={st.exempt}
						aria-label={t('ai_privacy.filter_exempt', 'Filter by exemption state')}
						class="rounded-md border border-border bg-background px-3 py-2 text-sm text-foreground"
						onchange={() => reload(tab)}
					>
						<option value="">{t('ai_privacy.filter_all', 'All rows')}</option>
						<option value="true">{t('ai_privacy.filter_exempt_only', 'AI exempt only')}</option>
						<option value="false">{t('ai_privacy.filter_allowed_only', 'AI allowed only')}</option>
					</select>
					<span class="text-xs text-muted">
						{t('ai_privacy.total_rows', '{n} rows').replace('{n}', String(st.total))}
					</span>
				</div>

				{#if st.error}
					<div class="mb-4 flex items-center gap-2 rounded-md border border-danger/50 px-3 py-2 text-sm text-danger">
						<AlertCircle class="h-4 w-4 shrink-0" />
						<span>{st.error}</span>
						<button type="button" class="ms-auto font-medium underline" onclick={() => loadTab(tab)}>
							{t('common.retry', 'Retry')}
						</button>
					</div>
				{/if}

				<div class="overflow-x-auto rounded-lg border border-border bg-surface">
					<table class="w-full text-sm">
						<thead>
							<tr class="border-b border-border text-start text-xs text-muted">
								{#if tab === 'users'}
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_user', 'User')}</th>
								{:else if tab === 'content'}
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_content', 'Content')}</th>
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_owner', 'Owner')}</th>
								{:else}
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_field', 'Field')}</th>
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_parent', 'Attached to')}</th>
									<th class="px-4 py-3 text-start font-medium">{t('ai_privacy.col_owner', 'Owner')}</th>
								{/if}
								<th class="px-4 py-3 text-end font-medium">{t('ai_privacy.col_exempt', 'AI exempt')}</th>
							</tr>
						</thead>
						<tbody>
							{#if st.loading}
								<tr>
									<td colspan={tab === 'users' ? 2 : 4} class="px-4 py-8 text-center text-muted">
										<Loader2 class="inline h-5 w-5 animate-spin" />
									</td>
								</tr>
							{:else if st.rows.length === 0}
								<tr>
									<td colspan={tab === 'users' ? 2 : 4} class="px-4 py-8 text-center text-muted">
										{t('ai_privacy.empty', 'No rows found.')}
									</td>
								</tr>
							{:else}
								{#each st.rows as row (row.id)}
									<tr class="border-b border-border last:border-0">
										{#if tab === 'users'}
											{@const u = row as PrivacyUserRow}
											<td class="px-4 py-3">
												<div class="font-medium text-foreground">{u.display_name || u.username}</div>
												<div class="text-xs text-muted">@{u.username}</div>
											</td>
										{:else if tab === 'content'}
											{@const c = row as PrivacyContentRow}
											<td class="px-4 py-3">
												<div class="font-medium text-foreground">{c.title || t('ai_privacy.untitled', 'Untitled')}</div>
												<div class="text-xs text-muted">{c.content_type} · {c.status}</div>
											</td>
											<td class="px-4 py-3 text-muted">{ownerLabel(c)}</td>
										{:else}
											{@const v = row as PrivacyCFVRow}
											<td class="px-4 py-3">
												<div class="font-medium text-foreground">{v.field_label}</div>
												<div class="text-xs text-muted">
													{v.field_key}{v.value_preview ? ` — ${v.value_preview}` : ''}
												</div>
											</td>
											<td class="px-4 py-3 text-muted">
												{v.parent_title || v.parent_entity_type}
												{#if !v.can_view && hasOwner(v)}
													<span class="ms-1 inline-flex items-center gap-0.5 text-xs text-warning" title={t('ai_privacy.hidden_from_owner', 'Hidden from the owner by field permissions')}>
														<EyeOff class="inline h-3 w-3" />
													</span>
												{/if}
											</td>
											<td class="px-4 py-3 text-muted">{ownerLabel(v)}</td>
										{/if}
										<td class="px-4 py-3 text-end">
											<label class="relative inline-flex cursor-pointer items-center">
												<input
													type="checkbox"
													class="peer sr-only"
													checked={row.ai_exempt}
													disabled={st.busyIds.has(row.id)}
													aria-label={toggleAriaLabel(tab, row)}
													onchange={() => toggle(tab, row)}
												/>
												<div class="pointer-events-none h-6 w-11 rounded-full bg-muted transition-colors peer-checked:bg-primary peer-disabled:opacity-50"></div>
												<div class="pointer-events-none absolute start-0.5 h-5 w-5 rounded-full bg-white transition-transform peer-checked:translate-x-5"></div>
											</label>
											{#if row.ai_exempt}
												<ShieldCheck class="ms-2 inline h-4 w-4 text-success" />
											{/if}
										</td>
									</tr>
								{/each}
							{/if}
						</tbody>
					</table>
				</div>

				<!-- Pagination -->
				<div class="mt-4 flex items-center justify-between">
					<span class="text-xs text-muted">
						{t('ai_privacy.page_of', 'Page {page} of {pages}')
							.replace('{page}', String(st.page))
							.replace('{pages}', String(totalPages(st)))}
					</span>
					<div class="flex gap-2">
						<button
							type="button"
							class="rounded-md border border-border px-3 py-1.5 text-sm text-foreground disabled:opacity-40"
							disabled={st.page <= 1 || st.loading}
							aria-label={t('common.previous', 'Previous')}
							onclick={() => changePage(tab, -1)}
						>
							<ChevronLeft class="h-4 w-4" />
						</button>
						<button
							type="button"
							class="rounded-md border border-border px-3 py-1.5 text-sm text-foreground disabled:opacity-40"
							disabled={st.page >= totalPages(st) || st.loading}
							aria-label={t('common.next', 'Next')}
							onclick={() => changePage(tab, 1)}
						>
							<ChevronRight class="h-4 w-4" />
						</button>
					</div>
				</div>
			{/if}
		{/each}
	</div>
{/if}
