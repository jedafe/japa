<script lang="ts">
	// /community/calendar — admin HITL review queue for Calendar events with approve/reject.
	import { EntityPage, type EntityPageConfig, type EntityPageController, type FieldDef } from '#lib/components/entity/index.js';
	import { Modal } from '#lib/components/ui/modal/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { calendarAdminApi } from '#lib/api.js';
	import { useCountries } from '#lib/utils/countries.svelte.js';
	import { t } from '#lib/stores/i18n.svelte.js';
	import { hasPermission } from '#lib/stores/permissions.svelte.js';
	import { Eye, Pencil, CheckCircle, XCircle, Trash2 } from 'lucide-svelte';
	import type { ActionItem, FilterDef } from '#lib/components/ui/data-table/index.js';

	type CalendarItem = {
		id: string;
		title: string;
		occurs_at: string;
		ends_at?: string;
		timezone?: string;
		occurs_at_raw?: string;
		ends_at_raw?: string;
		status: string;
		description?: string;
		category?: string;
		destination_space_id?: string;
		origin_space_id?: string;
		source_url?: string;
		is_recurring?: boolean;
		recurrence_pattern?: string;
		deleted_at?: string;
		// ADR-088 AI generation columns
		ai_generated?: boolean;
		ai_model?: string;
		hitl_reviewed_by?: string;
		hitl_review_notes?: string;
		ai_generated_at?: string;
	};

	const canManage = $derived(hasPermission('calendar.review'));
	// BUG-001/BUG-008: calendar.manage (admin+) gates the soft-delete action.
	const canDelete = $derived(hasPermission('calendar.manage'));
	// Rule 11 amendment: permanent delete requires the dedicated node.
	const canHardDelete = $derived(hasPermission('admin.hard_delete'));

	// ── Country selector (250 primary geo space countries) ───────────────────
	const countryUtils = useCountries();
	$effect(() => {
		countryUtils.load();
	});

	// ── State ───────────────────────────────────────────────────────────────
	let entityController = $state<EntityPageController | undefined>(undefined);
	let pageError = $state('');
	let acting = $state(false);
	let actionTarget = $state<CalendarItem | null>(null);
	let showRejectModal = $state(false);
	let rejectReason = $state('');
	// BUG-003 / ADR-088: AI-generated drafts require HITL notes on first publish.
	let showHitlModal = $state(false);
	let hitlNotes = $state('');
	// BUG-008: soft-delete confirm modal state.
	let showDeleteModal = $state(false);
	let deleteTarget = $state<CalendarItem | null>(null);
	// Force-delete (admin.hard_delete) — permanent removal of soft-deleted rows.
	let showForceModal = $state(false);
	let forceTarget = $state<CalendarItem | null>(null);

	function openReject(item: CalendarItem) {
		actionTarget = item;
		rejectReason = '';
		showRejectModal = true;
	}

	async function confirmReject() {
		if (!actionTarget) return;
		acting = true;
		pageError = '';
		try {
			// §86: 'rejected' is not a valid status. Use 'archived' to reject.
			const result = await calendarAdminApi.update(actionTarget.id, { status: 'archived', reason: rejectReason });
			if (result.ok) {
				showRejectModal = false;
				entityController?.reload();
			} else {
				pageError = result.error ?? t('common.error', 'An error occurred');
			}
		} catch {
			pageError = t('common.error', 'An error occurred');
		} finally {
			acting = false;
		}
	}

	function openApprove(item: CalendarItem) {
		// ADR-088 HITL gate: AI-generated content requires HITL notes before
		// first publication. On subsequent re-publishes hitl_reviewed_by is set.
		if (item.ai_generated && !item.hitl_reviewed_by) {
			actionTarget = item;
			hitlNotes = '';
			showHitlModal = true;
			return;
		}
		void approveEvent(item, '');
	}

	async function approveEvent(item: CalendarItem, reason: string) {
		acting = true;
		pageError = '';
		try {
			// §86: 'approved' is now 'published' per spec status enum.
			const result = await calendarAdminApi.update(item.id, { status: 'published', reason });
			if (result.ok) {
				showHitlModal = false;
				entityController?.reload();
			} else {
				// BUG-003: handle server-side HITL gate and source_url errors.
				if (result.error?.includes('HITL review required')) {
					pageError = t('app.calendar.hitl_required', 'Cannot approve AI-generated content without HITL review');
				} else if (result.error?.includes('source_url') || result.error?.includes('source URL')) {
					pageError = t('app.calendar.source_url_required', 'A verifiable official source URL is required before publication');
				} else {
					pageError = result.error ?? t('common.error', 'An error occurred');
				}
			}
		} catch {
			pageError = t('common.error', 'An error occurred');
		} finally {
			acting = false;
		}
	}

	async function confirmApprove() {
		if (!actionTarget) return;
		await approveEvent(actionTarget, hitlNotes);
	}

	// BUG-008: soft-delete entry (calendar.manage, admin+). Per Rule 11, user
	// content is soft-deleted, never hard-deleted.
	function openDelete(item: CalendarItem) {
		deleteTarget = item;
		showDeleteModal = true;
	}

	async function confirmDelete() {
		if (!deleteTarget) return;
		acting = true;
		pageError = '';
		try {
			const result = await calendarAdminApi.delete(deleteTarget.id);
			if (result.ok) {
				showDeleteModal = false;
				entityController?.reload();
			} else {
				pageError = result.error ?? t('common.error', 'An error occurred');
			}
		} catch {
			pageError = t('common.error', 'An error occurred');
		} finally {
			acting = false;
		}
	}

	// Force delete — admin.hard_delete-gated ?force=true on the same endpoint;
	// the backend rejects rows that are not already soft-deleted.
	function openForceDelete(item: CalendarItem) {
		forceTarget = item;
		showForceModal = true;
	}

	async function confirmForceDelete() {
		if (!forceTarget) return;
		acting = true;
		pageError = '';
		try {
			const result = await calendarAdminApi.hardDelete(forceTarget.id);
			if (result.ok) {
				showForceModal = false;
				forceTarget = null;
				entityController?.reload();
			} else {
				pageError = result.error ?? t('common.error', 'An error occurred');
			}
		} catch {
			pageError = t('common.error', 'An error occurred');
		} finally {
			acting = false;
		}
	}

	// ── Row actions ─────────────────────────────────────────────────────────
	const rowActions = $derived.by<ActionItem[]>(() => {
		const acts: ActionItem[] = [
			{ label: t('common.view', 'View'), icon: Eye, onclick: (_row: CalendarItem, ctx) => ctx?.openView(_row) }
		];
		if (canManage) {
			// Moderation edit path — reviewers correct entries (notably the
			// source_url the HITL gate requires) before publication. Without it
			// AI drafts could never be published (dead-end).
			acts.push({
				label: t('common.edit', 'Edit'),
				icon: Pencil,
				onclick: (row: CalendarItem, ctx) => ctx?.openEdit(row),
				show: (row: CalendarItem) => !row.deleted_at
			});
			acts.push({
				label: t('app.calendar.approve', 'Approve'),
				icon: CheckCircle,
				onclick: openApprove,
				show: (row: CalendarItem) => !row.deleted_at
			});
			acts.push({
				label: t('app.calendar.reject', 'Reject'),
				icon: XCircle,
				variant: 'destructive',
				onclick: openReject,
				show: (row: CalendarItem) => !row.deleted_at
			});
		}
		// BUG-008: soft-delete (calendar.manage, admin+).
		if (canDelete) {
			acts.push({
				label: t('common.delete', 'Delete'),
				icon: Trash2,
				variant: 'destructive',
				onclick: openDelete,
				show: (row: CalendarItem) => !row.deleted_at
			});
		}
		if (canHardDelete) {
			// Permanent removal — only for already-soft-deleted rows.
			acts.push({
				label: t('common.force_delete', 'Force Delete'),
				icon: Trash2,
				variant: 'destructive',
				onclick: openForceDelete,
				show: (row: CalendarItem) => !!row.deleted_at
			});
		}
		return acts;
	});

	// §86/ADR-094 destination-tz modeling: the entry's wall time lives in the
	// destination's timezone (row.timezone, resolved server-side from the
	// destination space's country). Seeding renders the stored instant back
	// into that zone so the input shows the destination-local wall time;
	// submits send the raw wall value verbatim and the API re-interprets it
	// in the destination zone authoritatively — an untouched value therefore
	// round-trips to the identical instant for every row.
	function isoToLocalInput(iso: string, tz?: string): string {
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		try {
			const parts = new Intl.DateTimeFormat('en-US', {
				timeZone: tz || 'UTC',
				year: 'numeric',
				month: '2-digit',
				day: '2-digit',
				hour: '2-digit',
				minute: '2-digit',
				hourCycle: 'h23'
			}).formatToParts(d);
			const get = (type: string) => parts.find((p) => p.type === type)?.value ?? '';
			return `${get('year')}-${get('month')}-${get('day')}T${get('hour') === '24' ? '00' : get('hour')}:${get('minute')}`;
		} catch {
			return iso;
		}
	}

	// Recurrence allow-list mirrors the backend validation enum — fixed values,
	// not API data (same options the public submit form uses).
	const recurrenceOptions = $derived([
		{ value: '', label: t('common.none', 'None') },
		{ value: 'daily', label: t('app.calendar.recurrence_daily', 'Daily') },
		{ value: 'weekly', label: t('app.calendar.recurrence_weekly', 'Weekly') },
		{ value: 'monthly', label: t('app.calendar.recurrence_monthly', 'Monthly') },
		{ value: 'yearly', label: t('app.calendar.recurrence_yearly', 'Yearly') }
	]);

		const fields = $derived<FieldDef[]>([
		{ key: 'title', label: t('app.calendar.col_title', 'Title'), type: 'text' },
		{
			key: 'occurs_at',
			label: t('app.calendar.col_start_date', 'Start Date'),
			type: 'datetime-local',
			help: t('app.calendar.hint_timezone', 'Wall time in the entry’s destination timezone — the API re-interprets it there on save.')
		},
		{
			key: 'ends_at',
			label: t('app.calendar.col_end_date', 'End Date'),
			type: 'datetime-local',
			help: t('app.calendar.hint_timezone', 'Wall time in the entry’s destination timezone — the API re-interprets it there on save.')
		},
		{ key: 'category', label: t('app.calendar.col_category', 'Category'), type: 'text' },
		{ key: 'source_url', label: t('app.calendar.col_source', 'Source URL'), type: 'url' },
		{ key: 'description', label: t('app.calendar.detail_description', 'Description'), type: 'textarea' },
		{ key: 'is_recurring', label: t('app.calendar.col_recurring', 'Recurring'), type: 'checkbox' },
		{ key: 'recurrence_pattern', label: t('app.calendar.col_recurrence_pattern', 'Recurrence pattern'), type: 'select', options: recurrenceOptions }
	]);

	const filters = $derived.by<FilterDef[]>(() => {
		countryUtils.ready;
		return [
			{
				key: 'dest',
				label: t('app.calendar.col_destination', 'Destination'),
				type: 'autocomplete',
				placeholder: t('app.tools.country_placeholder', 'Search country…'),
				emptyMessage: t('common.no_results', 'No results found'),
				fetcher: countryUtils.fetcher,
				initialFetcher: countryUtils.initialFetcher,
				getSelectedLabel: countryUtils.getSelectedLabel
			},
			// Soft-deleted events are hidden by default — this filter surfaces
			// them so the Force Delete action has targets.
			{
				key: 'deleted',
				label: t('common.filter_deleted', 'Deleted'),
				options: [
					{ value: 'only', label: t('common.filter_deleted_only', 'Deleted only') },
					{ value: 'all', label: t('common.filter_deleted_all', 'Include deleted') }
				]
			}
		];
	});

	const config = $derived<EntityPageConfig>({
		filters,
		title: t('app.calendar.review_queue_heading', 'Calendar Review Queue'),
		description: t('app.calendar.review_queue_desc', 'Review and approve pending calendar events'),
		// Not readonly: reviewers need the edit modal for moderation
		// corrections. Entries themselves are user-submitted — no admin create.
		hideCreate: true,
		editPermission: 'calendar.review',
		pageSize: 25,
		columns: [
			{ key: 'title', label: t('app.calendar.col_title', 'Title'), sortable: true },
			{
				key: 'occurs_at',
				label: t('app.calendar.col_start_date', 'Start Date'),
				sortable: true,
				render: (_value: string, row: any) =>
					row.occurs_at_raw
						? new Date(row.occurs_at_raw).toLocaleDateString(undefined, { timeZone: row.timezone || 'UTC' })
						: '—'
			},
			{
				key: 'ends_at',
				label: t('app.calendar.col_end_date', 'End Date'),
				sortable: true,
				render: (_value: string, row: any) =>
					row.ends_at_raw
						? new Date(row.ends_at_raw).toLocaleDateString(undefined, { timeZone: row.timezone || 'UTC' })
						: '—'
			},
			{
				key: 'status',
				label: t('app.calendar.col_status', 'Status'),
				sortable: true,
				render: (value: string, row: CalendarItem) =>
					row.deleted_at
						? `<span class="inline-block rounded-full px-2 py-0.5 text-xs bg-danger/15 text-danger">${t('common.filter_deleted', 'Deleted')}</span>`
						: value || '—'
			},
			{
				key: 'category',
				label: t('app.calendar.col_category', 'Category'),
				sortable: true,
				render: (value: string) => value || '—'
			}
		],
		actions: rowActions,
		update: async (id, body) => {
			// Content-only PATCH (no status) — the backend overlays provided
			// fields onto the existing row. Rows seed the date inputs in valid
			// datetime-local format (see load), so a blank ends_at here is a
			// deliberate clear — sent as an explicit empty string, which the
			// backend merge treats as "remove the end date". occurs_at is
			// required; if it comes back blank the backend 400s loudly rather
			// than silently keeping stale data.
			const payload: Record<string, unknown> = {
				title: body.title,
				category: body.category ?? '',
				source_url: body.source_url ?? '',
				description: body.description ?? '',
				is_recurring: !!body.is_recurring,
				occurs_at: body.occurs_at ? body.occurs_at : '',
				ends_at: body.ends_at ? body.ends_at : ''
			};
			if (body.recurrence_pattern) payload.recurrence_pattern = body.recurrence_pattern;
			const res = await calendarAdminApi.update(String(id), payload);
			if ((res as any).ok) return { ok: true };
			const err = (res as any).error;
			return { ok: false, error: typeof err === 'string' ? err : (err?.message ?? t('common.error', 'An error occurred')) };
		},
		fields,
		load: async (params) => {
			// BUG-020: pass pagination params to the API for server-side paging.
			const queryParts: string[] = [];
			queryParts.push(`page=${params.page}`);
			if (params.pageSize) queryParts.push(`page_size=${params.pageSize}`);
			if (params.q) queryParts.push(`q=${encodeURIComponent(params.q)}`);
			if (params.sort) {
				// EntityPage passes sort as "key:dir" (e.g. "title:asc").
				// The backend expects separate sort and dir params.
				const [sortKey, sortDir] = params.sort.split(':');
				queryParts.push(`sort=${sortKey}`);
				// BUG-007: pass sort direction (dir) so column sort toggles
				// can reverse direction.
				if (sortDir) {
					queryParts.push(`dir=${sortDir}`);
				}
			}
			if (params.filter) {
				for (const [k, v] of Object.entries(params.filter)) {
					if (v) queryParts.push(`${k}=${encodeURIComponent(String(v))}`);
				}
			}
			// The api helper prepends '?' itself — a leading '?' here produced
			// '/admin/calendar??page=…', corrupting the first param key ('?page')
			// in Go's query parser and trapping the list on page 1.
			const query = queryParts.join('&');
			const result = await calendarAdminApi.list(query);
			if (result.ok) {
				// Backend returns { data, meta: { page, per_page, total, total_pages } }
				const body = result.data as any;
				const data = (body?.data ?? body) as CalendarItem[];
				// Seed datetime-local-editability: convert ISO instants to the
				// input format in local time (instant-preserving — see helper).
				for (const row of data) {
					// Preserve the raw instants for display columns/modals —
					// the mutated occurs_at/ends_at are destination-local wall
					// input values, not ISO timestamps, so Date-rendering them
					// would double-convert.
					row.occurs_at_raw = row.occurs_at;
					row.ends_at_raw = row.ends_at;
					if (row.occurs_at) row.occurs_at = isoToLocalInput(row.occurs_at, row.timezone);
					if (row.ends_at) row.ends_at = isoToLocalInput(row.ends_at, row.timezone);
				}
				const meta = body?.meta;
				if (meta) {
					return { data, total: meta.total, totalPages: meta.total_pages };
				}
				const pageSize = params.pageSize || 10;
				const start = (params.page - 1) * pageSize;
				const total = data.length;
				return { data: data.slice(start, start + pageSize), total, totalPages: Math.max(1, Math.ceil(total / pageSize)) };
			}
			throw new Error(result.error ?? t('common.error', 'An error occurred'));
		},
		viewSnippet: CalendarView
	});
</script>

<svelte:head>
	<title>{t('app.calendar.review_queue_page_title', 'Calendar Review Queue — {site} Admin')}</title>
</svelte:head>

{#if pageError}
	<div
		class="mb-4 rounded-lg p-3 text-sm"
		style="background: color-mix(in srgb, var(--color-danger) 10%, transparent); color: var(--color-danger)"
	>
		{pageError}
	</div>
{/if}

<EntityPage {config} bind:controller={entityController} />

<!-- ── HITL review notes modal (BUG-003 / ADR-088) ──────────────────────── -->
<Modal bind:open={showHitlModal} title={t('app.calendar.modal_hitl_title', 'HITL Review — Approve AI-Generated Event')}>
	<div class="space-y-4">
		<p class="text-sm" style="color: var(--color-foreground)">
			{t('app.calendar.hitl_confirm', 'This event was generated by AI. Add review notes before approving "{title}".').replace('{title}', actionTarget?.title ?? '')}
		</p>
		<div>
			<label for="hitl-notes" class="mb-1 block text-sm font-medium" style="color: var(--color-foreground)">{t('app.calendar.hitl_notes', 'HITL review notes')}</label>
			<textarea
				id="hitl-notes"
				class="w-full rounded-lg border p-3 text-sm"
				style="border-color: var(--color-border); background: var(--color-surface); color: var(--color-foreground)"
				rows="3"
				bind:value={hitlNotes}
				placeholder={t('app.calendar.hitl_placeholder', 'Describe what was verified before approving...')}
			></textarea>
		</div>
	</div>
	<div class="mt-4 flex justify-end gap-2">
		<Button variant="ghost" onclick={() => (showHitlModal = false)}>{t('common.cancel', 'Cancel')}</Button>
		<Button onclick={confirmApprove} disabled={acting || !hitlNotes.trim()}>
			{acting ? t('app.calendar.approving', 'Approving...') : t('app.calendar.approve', 'Approve')}
		</Button>
	</div>
</Modal>

<!-- ── Reject confirmation modal ─────────────────────────────────────────── -->
<Modal bind:open={showRejectModal} title={t('app.calendar.modal_reject_event', 'Reject Event')}>
	<div class="space-y-4">
		<p class="text-sm" style="color: var(--color-foreground)">
			{t('app.calendar.reject_confirm', 'Are you sure you want to reject "{title}"?').replace('{title}', actionTarget?.title ?? '')}
		</p>
		<div>
			<label for="reject-reason" class="mb-1 block text-sm font-medium" style="color: var(--color-foreground)">{t('app.calendar.reason_optional', 'Reason (optional)')}</label>
			<textarea
				id="reject-reason"
				class="w-full rounded-lg border p-3 text-sm"
				style="border-color: var(--color-border); background: var(--color-surface); color: var(--color-foreground)"
				rows="3"
				bind:value={rejectReason}
				placeholder={t('app.calendar.reject_placeholder', 'Explain why this event was rejected...')}
			></textarea>
		</div>
	</div>
	<div class="mt-4 flex justify-end gap-2">
		<Button variant="ghost" onclick={() => (showRejectModal = false)}>{t('common.cancel', 'Cancel')}</Button>
		<Button variant="destructive" onclick={confirmReject} disabled={acting}>
			{acting ? t('app.calendar.rejecting', 'Rejecting...') : t('app.calendar.reject', 'Reject')}
		</Button>
	</div>
</Modal>

<!-- ── Delete confirmation modal (BUG-008: soft-delete, calendar.manage) ─── -->
<Modal bind:open={showDeleteModal} title={t('app.calendar.modal_delete_event', 'Delete Event')}>
	<div class="space-y-4">
		<p class="text-sm" style="color: var(--color-foreground)">
			{t('app.calendar.delete_confirm', 'Are you sure you want to delete "{title}"? This will hide it from the public calendar.').replace('{title}', deleteTarget?.title ?? '')}
		</p>
	</div>
	<div class="mt-4 flex justify-end gap-2">
		<Button variant="ghost" onclick={() => (showDeleteModal = false)}>{t('common.cancel', 'Cancel')}</Button>
		<Button variant="destructive" onclick={confirmDelete} disabled={acting}>
			{acting ? t('app.calendar.deleting', 'Deleting...') : t('common.delete', 'Delete')}
		</Button>
	</div>
</Modal>

<!-- ── Force Delete confirmation (admin.hard_delete — permanent) ─────────── -->
<Modal bind:open={showForceModal} title={t('common.force_delete', 'Force Delete')} size="sm">
	<div class="space-y-4">
		<p class="text-sm" style="color: var(--color-foreground)">
			{t('common.force_delete_confirm', 'Permanently delete "{name}"? This cannot be undone.').replace('{name}', forceTarget?.title ?? '')}
		</p>
	</div>
	<div class="mt-4 flex justify-end gap-2">
		<Button variant="ghost" onclick={() => { showForceModal = false; forceTarget = null; }}>{t('common.cancel', 'Cancel')}</Button>
		<Button variant="destructive" onclick={confirmForceDelete} disabled={acting}>
			{acting ? t('common.deleting', 'Deleting...') : t('common.force_delete', 'Force Delete')}
		</Button>
	</div>
</Modal>

<!-- ── View modal body ──────────────────────────────────────────────── -->
{#snippet CalendarView({ row }: { row: CalendarItem })}
	<div class="space-y-4">
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_title', 'Title')}</p>
			<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.title}</p>
		</div>
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_start_date', 'Start Date')}</p>
			<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.occurs_at_raw ? new Date(row.occurs_at_raw).toLocaleString(undefined, { timeZone: row.timezone || 'UTC' }) : '—'}</p>
		</div>
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_end_date', 'End Date')}</p>
			<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.ends_at ? new Date(row.ends_at).toLocaleString() : '—'}</p>
		</div>
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_status', 'Status')}</p>
			<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.status || '—'}</p>
		</div>
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_category', 'Category')}</p>
			<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.category || '—'}</p>
		</div>
		{#if row.source_url}
			<div>
				<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.col_source', 'Source URL')}</p>
				<a href={row.source_url} target="_blank" rel="noopener noreferrer nofollow" class="mt-1 text-sm font-medium text-blue-500 hover:underline" style="color: var(--color-primary)">{row.source_url}</a>
			</div>
		{/if}
		<div>
			<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.calendar.detail_description', 'Description')}</p>
			<p class="mt-1 whitespace-pre-wrap text-sm" style="color: var(--color-foreground)">{row.description || '—'}</p>
		</div>
		{#if row.ai_generated}
			<div>
				<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.common.ai_generated', 'AI Generated')}</p>
				<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{t('common.yes', 'Yes')} ({row.ai_model ?? '—'})</p>
			</div>
		{/if}
		{#if row.hitl_reviewed_by}
			<div>
				<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.common.hitl_reviewed_by', 'HITL Reviewed By')}</p>
				<p class="mt-1 text-sm font-medium" style="color: var(--color-foreground)">{row.hitl_reviewed_by}</p>
			</div>
		{/if}
		{#if row.hitl_review_notes}
			<div>
				<p class="text-xs font-medium uppercase tracking-wider" style="color: var(--color-muted)">{t('app.common.hitl_review_notes', 'HITL Review Notes')}</p>
				<p class="mt-1 whitespace-pre-wrap text-sm" style="color: var(--color-foreground)">{row.hitl_review_notes}</p>
			</div>
		{/if}
	</div>
{/snippet}
