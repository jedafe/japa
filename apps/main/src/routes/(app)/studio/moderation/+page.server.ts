// Ref: .jeos/specs/2026-09-23-studio-moderation-tab.md — Moderation tab.
// Scoped moderation queue: the backend resolves the caller's scope (platform
// node, moderated spaces/tags, assigned reports) and returns only visible
// items. Non-moderators get a 403.
import { redirect, error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet, apiGetEnvelope, apiList, ApiError } from '#lib/server/api.js';

export interface ScopedEntity {
	id: string;
	name: string;
	slug: string;
}

export interface ModerationScope {
	platform_moderator: boolean;
	moderated_spaces: ScopedEntity[];
	moderated_tags: ScopedEntity[];
	assigned_count: number;
	open_count: number;
}

export interface ModerationQueueItem {
	id: string;
	entity_type: string;
	entity_id: string;
	reason: string;
	notes: string | null;
	evidence_urls: string[] | null;
	status: string;
	reviewed_by: string | null;
	resolution_note: string | null;
	resolved_at: string | null;
	created_at: string;
	reporter_username: string | null;
	reporter_display_name: string | null;
	reporter_verified?: boolean;
	reporter_verification_type?: string | null;
	entity_title: string;
	entity_excerpt: string | null;
	entity_slug: string;
	thread_slug: string | null;
	entity_content_type: string;
	entity_author_username: string | null;
	resolved_space_id: string | null;
	entity_space_name: string | null;
	entity_space_slug: string | null;
	scope_assigned: boolean;
	scope_space: boolean;
	scope_tag: boolean;
}

interface QueuePage {
	items: ModerationQueueItem[];
	page: number;
	total: number;
	total_pages: number;
}

export const load: PageServerLoad = async (event) => {
	if (!event.locals.user) {
		throw redirect(
			307,
			`/login?redirect=${encodeURIComponent(event.url.pathname + event.url.search)}`
		);
	}

	const ctx = apiContext(event);
	const params = event.url.searchParams;

	let scope: ModerationScope | null = null;
	try {
		scope = await apiGet<ModerationScope>(ctx, '/me/moderation/scope');
	} catch (e) {
		if (e instanceof ApiError && e.status === 403) throw error(403, { code: 'forbidden', message: 'No moderation access' });
		// A 5xx/network failure is not a permission problem — surface it as a
		// real error instead of misleadingly rendering "no moderation access".
		throw error(502, { code: 'scope_unavailable', message: 'Moderation service unavailable' });
	}

	const active =
		!!scope &&
		(scope.platform_moderator ||
			(scope.moderated_spaces ?? []).length > 0 ||
			(scope.moderated_tags ?? []).length > 0 ||
			scope.assigned_count > 0);
	if (!active) {
		throw error(403, { code: 'forbidden', message: 'No moderation access' });
	}

	const qs = new URLSearchParams();
	for (const k of ['entity_type', 'content_type', 'space_id', 'tag_id', 'assigned', 'q', 'page', 'page_size'] as const) {
		const v = params.get(k);
		if (v) qs.set(k, v);
	}

	// Status contract: no param = the default "pending" view (the Pending tab
	// is the highlighted default); `status=all` is a UI sentinel for the
	// unfiltered list and is not forwarded — the backend treats an absent
	// status as "all". Anything else passes through verbatim.
	const statusParam = params.get('status');
	if (!statusParam) qs.set('status', 'pending');
	else if (statusParam !== 'all') qs.set('status', statusParam);

	let queue: QueuePage = { items: [], page: 1, total: 0, total_pages: 0 };
	try {
		// Unified envelope (api-response-format.md): data is the bare array,
		// pagination lives in the meta sibling — reassembled into the page's
		// QueuePage contract here.
		const res = await apiGetEnvelope<{ data?: unknown; meta?: { page?: number; total?: number; total_pages?: number } }>(
			ctx,
			`/me/moderation/queue?${qs.toString()}`
		);
		if (res) {
			const body = res as unknown as { data?: ModerationQueueItem[]; meta?: { page?: number; total?: number; total_pages?: number } };
			queue = {
				items: body.data ?? [],
				page: body.meta?.page ?? 1,
				total: body.meta?.total ?? 0,
				total_pages: body.meta?.total_pages ?? 1
			};
		}
	} catch {
		// Degrade to an empty queue rather than 500ing the tab when the
		// endpoint is unhealthy.
	}

	// Rule 16 — status/entity-type filter options come from the backend
	// catalogs (auth-only endpoints, so moderators can read them). Content-type
	// options come from GET /content-types — the same source /studio/contents
	// uses. Space/tag filter options come from the caller's own moderation scope.
	const [statusOptions, typeOptions, contentTypes] = await Promise.all([
		apiGet<{ value: string; label: string }[]>(ctx, '/admin/catalogs/reports.status').then((r) => r ?? []).catch(() => []),
		apiGet<{ value: string; label: string }[]>(ctx, '/admin/catalogs/reports.entity_type').then((r) => r ?? []).catch(() => []),
		apiList<{ value: string; label: string }>(ctx, '/content-types').then((r) => r.items).catch(() => [])
	]);

	return { scope, queue, statusOptions, typeOptions, contentTypes };
};
