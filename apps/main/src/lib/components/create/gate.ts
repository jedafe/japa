import type { ComposerStatus } from '#lib/types/index.js';
import type { FormKind } from './contentTypeRegistry';

export interface PublishInput {
	title: string;
	primarySpaceId: string | null;
	requiredFieldsFilled: boolean;
	formKind: FormKind;
	itemCount: number;
	dimensionCount: number;
	/** Post-as-persona selected but no persona chosen — publishing must not
	 *  silently fall back to self-attribution. Only enforced on create; on
	 *  edit an unpicked persona means "keep current author". */
	personaIncomplete?: boolean;
}


/** A required custom field is filled only when it carries a non-empty leaf
 * value. The composer writes "" when an autocomplete is cleared, repeaters
 * emit arrays/objects, and null means absent — a bare != null check lets all
 * three through. */
export function hasRequiredValue(value: unknown): boolean {
	if (value == null) return false;
	if (typeof value === 'string') return value.trim().length > 0;
	if (typeof value === 'number') return Number.isFinite(value);
	if (Array.isArray(value)) return value.some((v) => hasRequiredValue(v));
	if (typeof value === 'object') {
		return Object.values(value as Record<string, unknown>).some((v) => hasRequiredValue(v));
	}
	return true;
}

/** Required custom-field check with §79's duplicate destination inputs
 * canonicalized: the Journey target satisfies destination_country even when
 * the story_fields autocomplete itself was not filled. */
export function hasRequiredFieldValue(
	key: string,
	value: unknown,
	opts: { story?: boolean; journeyTarget?: string | null } = {}
): boolean {
	if (opts.story && key === 'destination_country' && hasRequiredValue(opts.journeyTarget)) return true;
	return hasRequiredValue(value);
}

export function evaluatePublish(i: PublishInput): { ok: boolean; reason: string | null } {
	if (i.title.trim().length === 0) return { ok: false, reason: 'create.gate.title' };
	if (!i.primarySpaceId) return { ok: false, reason: 'create.gate.space' };
	if (i.formKind === 'comparison') {
		if (i.itemCount < 2) return { ok: false, reason: 'create.gate.items' };
		if (i.dimensionCount < 1) return { ok: false, reason: 'create.gate.dimensions' };
	}
	if (i.formKind === 'list') {
		if (i.itemCount < 1) return { ok: false, reason: 'create.gate.list_items' };
	}
	if (!i.requiredFieldsFilled) return { ok: false, reason: 'create.gate.fields' };
	if (i.personaIncomplete) return { ok: false, reason: 'create.gate.persona' };
	return { ok: true, reason: null };
}

const STATUS_KEYS: Record<ComposerStatus, string> = {
	pristine: 'create.status.draft',
	creating: 'create.status.saving',
	saved: 'create.status.saved',
	dirty: 'create.status.unsaved',
	saving: 'create.status.saving',
	published: 'create.status.published',
	scheduled: 'create.status.scheduled',
	error: 'create.status.error'
};

export function statusLabel(status: ComposerStatus): string {
	return STATUS_KEYS[status];
}

export function isExceptionRoute(routeId: string | null): boolean {
	// ADR-058 Exception #1: blog single & CPT singles collapse the left nav.
	// /story/[slug] and /comparisons/[slug] are CPT singles (§79 / §30).
	// ADR-058 Exception #2: the whole /studio surface is a dedicated
	// full-bleed surface in composer chrome — no left rail, no right
	// sidebar, no mobile tab bar. (The /create route 308-redirects to
	// /studio/create but is kept here for safety.)
	return routeId === '/(app)/create' || routeId === '/(app)/blog/[slug]' || routeId === '/(app)/content/[slug]' || routeId === '/(app)/guide/[slug]' || routeId === '/(app)/story/[slug]' || routeId === '/(app)/comparisons/[slug]' || routeId === '/(app)/video/[slug]' || routeId === '/(app)/list/[slug]' || routeId === '/(app)/news/[slug]' || routeId?.startsWith('/(app)/studio') === true;
}

// Routes that render without the right sidebar but keep the left nav and
// normal chrome — wide, self-contained workbenches like the readiness
// assessment wizard, the travel search portal (which renders its
// destinations/stays/airlines rails inline in the page body per the §67
// mockups), and the Japa Stage discovery hub (§87).
// Kept separate from isExceptionRoute so the nav collapse, compose
// suppression and ad-rail rules don't apply.
const NO_RIGHT_SIDEBAR_ROUTES = new Set([
	'/(app)/tools/readiness',
	'/(app)/japa-stage',
	'/(app)/tools/travel',
	// Communications Hub — the hub's own Conversation-details rail owns the
	// right edge (reference mockup); the global widget sidebar is dropped.
	// The bookings/mentorship sub-routes share the same full-height
	// two-pane workbench pattern.
	'/(app)/messages',
	'/(app)/messages/bookings',
	'/(app)/messages/mentorship',
	'/(app)/messages/requests',
	'/(app)/messages/support',
	// Compare hub directory pages — the discovery grids use the widened
	// center column like the readiness workbench.
	'/(app)/compare',
	'/(app)/comparisons',
	// Published Page Builder pages (root /{slug} catch-all) — the blocks
	// self-center via their max-w containers, so dropping the right rail
	// keeps the content in the middle of the widened column.
	'/(app)/[slug]'
]);

export function isNoRightSidebarRoute(routeId: string | null): boolean {
	return routeId !== null && NO_RIGHT_SIDEBAR_ROUTES.has(routeId);
}

// Routes that replace the shell's mobile tab bar with a page-owned
// fixed action bar (e.g. the forum thread's vote/bookmark/share strip,
// the service detail's StickyBookBar).
// Kept separate from isExceptionRoute — these routes keep the normal
// left nav, right sidebar, and compose chrome on desktop.
const NO_TAB_BAR_ROUTES = new Set(['/(app)/thread/[slug]', '/(app)/services/[slug]']);

export function isNoTabBarRoute(routeId: string | null): boolean {
	return routeId !== null && NO_TAB_BAR_ROUTES.has(routeId);
}

// Routes that render an exact-height, non-scrolling workbench column —
// height computed off 100dvh minus the shell chrome, panes scroll
// internally. The tab bar's scroll-clearance spacer must be suppressed
// here: it leaves a dead scrollable strip under the page's bottom edge
// (and lets the composer/chat bottom slide behind the fixed tab bar).
const EXACT_HEIGHT_ROUTES = new Set([
	'/(app)/ai',
	'/(app)/messages',
	'/(app)/messages/bookings',
	'/(app)/messages/mentorship',
	'/(app)/messages/support'
]);

export function isExactHeightRoute(routeId: string | null): boolean {
	return routeId !== null && EXACT_HEIGHT_ROUTES.has(routeId);
}
