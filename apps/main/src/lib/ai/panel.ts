// §115 AI Quick Panel — wires the shared @japaconnect/ai-panel package to
// main's api/csrf/i18n. Called once from the (app) layout onMount on every
// page: /ai hides the FAB but JapaAIChat streams through the same factory.
import { initAiPanelDeps } from '@japaconnect/ai-panel';
import { getCsrfToken, refreshCsrfToken } from '#lib/api/csrf.svelte.js';
import { t } from '#lib/i18n/index.js';

let inited = false;

export function ensureAiPanelDeps(): void {
	if (inited) return;
	inited = true;
	initAiPanelDeps({
		// Same-origin authed proxy — a direct api.<domain> base sends
		// cookie-only calls that the Bearer-only backend always 401s (§115).
		apiBase: '/api/authed',
		surface: 'main',
		getCsrfToken,
		refreshCsrfToken,
		t,
		fullChatUrl: (c) => c ? `/ai?c=${encodeURIComponent(c)}` : '/ai'
	});
}
