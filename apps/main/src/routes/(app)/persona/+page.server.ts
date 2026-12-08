import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { apiContext, apiGet, apiList, ApiError } from '#lib/server/api.js';
import type { PersonaListItem } from '#lib/api/personas.js';

/**
 * /persona — staff persona management inside the main app shell (§68).
 * The backend remains authoritative for both the list and the caller's RBAC
 * set: persona.view/persona.manage can read, only persona.manage can create.
 */
const DEFAULT_PAGE_SIZE = 20;
const PAGE_SIZES = new Set([10, 20, 50, 100]);
const SORT_KEYS = new Set(['created_at', 'name', 'total_actions']);
const SORT_DIRS = new Set(['asc', 'desc']);
const STATUS_KEYS = new Set(['active', 'paused', 'retired']);

export const load: PageServerLoad = async (event) => {
	if (!event.locals.user) {
		throw redirect(307, `/login?redirect=${encodeURIComponent(event.url.pathname + event.url.search)}`);
	}

	// Explicit dependency: client-side invalidate('/api/v1/admin/personas')
	// re-runs this load even though the SSR fetch uses the absolute API origin.
	event.depends('/api/v1/admin/personas');

	const q = (event.url.searchParams.get('q') ?? '').trim();
	const statusParam = (event.url.searchParams.get('status') ?? '').trim();
	const status = STATUS_KEYS.has(statusParam) ? statusParam : '';
	const sortParam = (event.url.searchParams.get('sort') ?? '').trim();
	const sort = SORT_KEYS.has(sortParam) ? sortParam : 'created_at';
	const dirParam = (event.url.searchParams.get('dir') ?? '').trim();
	const dir = SORT_DIRS.has(dirParam) ? dirParam : 'desc';
	const sizeParam = parseInt(event.url.searchParams.get('page_size') ?? '', 10);
	const pageSize = PAGE_SIZES.has(sizeParam) ? sizeParam : DEFAULT_PAGE_SIZE;
	const pageParam = parseInt(event.url.searchParams.get('page') ?? '1', 10);
	const page = Number.isFinite(pageParam) && pageParam > 0 ? pageParam : 1;
	const offset = (page - 1) * pageSize;

	const ctx = apiContext(event);
	let personas: PersonaListItem[] = [];
	let total = 0;
	let forbidden = false;
	let loadError = false;

	const permissionsPromise = apiGet<{ permissions: string[] }>(ctx, '/me/permissions').catch(
		() => ({ permissions: [] as string[] })
	);

	try {
		const params = new URLSearchParams();
		params.set('page_size', String(pageSize));
		params.set('page_offset', String(offset));
		params.set('sort', sort);
		params.set('dir', dir);
		if (q) params.set('q', q);
		if (status) params.set('status', status);

		const result = await apiList<PersonaListItem>(ctx, `/admin/personas?${params.toString()}`);
		personas = result.items;
		total = result.meta?.total ?? 0;
	} catch (err) {
		if (err instanceof ApiError && err.status === 403) {
			forbidden = true;
		} else {
			loadError = true;
		}
	}

	const totalPages = Math.max(1, Math.ceil(total / pageSize));
	if (!forbidden && !loadError && total > 0 && page > totalPages) {
		const params = new URLSearchParams();
		if (q) params.set('q', q);
		if (status) params.set('status', status);
		if (sort !== 'created_at') params.set('sort', sort);
		if (dir !== 'desc') params.set('dir', dir);
		if (pageSize !== DEFAULT_PAGE_SIZE) params.set('page_size', String(pageSize));
		params.set('page', String(totalPages));
		throw redirect(303, `/persona?${params.toString()}`);
	}

	const permissions = (await permissionsPromise)?.permissions ?? [];
	const groups = event.locals.user.groups ?? [];
	const canManage =
		permissions.includes('persona.manage') ||
		permissions.includes('*') ||
		groups.some((group) => group === 'super_admin' || group === 'Super Admin');

	return {
		personas,
		q,
		status,
		sort,
		dir,
		page,
		pageSize,
		total,
		totalPages,
		forbidden,
		loadError,
		canManage
	};
};
