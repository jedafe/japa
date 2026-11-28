<script lang="ts">
	/**
	 * AI Privacy settings — profile-level exemption plus ownership-scoped
	 * content/custom-field inventory management.
	 *
	 * GET /api/v1/me/ai-privacy → profile flag + current exemption summary
	 * GET /api/v1/me/ai-privacy/content|custom-field-values → management inventory
	 * PUT /api/v1/me/ai-privacy { entity_type, entity_id, ai_exempt }
	 *
	 * Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Privacy Exemption)
	 * Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 10, task 10.05)
	 */
	import { untrack } from 'svelte';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import SettingsSection from '#lib/components/hub/SettingsSection.svelte';
	import AIPrivacyInventoryList from './AIPrivacyInventoryList.svelte';
	import { DirtyForm } from '#lib/components/hub/useDirtyForm.svelte.js';
	import { Shield, ShieldCheck } from 'lucide-svelte';
	import type {
		AIPrivacyContentItem,
		AIPrivacyCustomFieldValueItem,
		AIPrivacyInventoryMeta,
		AIPrivacyStatus,
		AIPrivacyUpdateResult
	} from '#lib/ai/agentTypes.js';
	import type { ListMeta } from '#lib/types/index.js';

	type LoaderData = {
		privacy?: AIPrivacyStatus;
		profile?: { id?: string };
		contentInventory?: { items: AIPrivacyContentItem[]; meta?: ListMeta; error?: boolean };
		cfvInventory?: { items: AIPrivacyCustomFieldValueItem[]; meta?: ListMeta; error?: boolean };
	};

	let { data, embedded = false }: { data: unknown; embedded?: boolean } = $props();

	const loaded = untrack(() => data as LoaderData | null);
	const initial = loaded?.privacy ?? { profile_ai_exempt: false };
	const userId = loaded?.profile?.id ?? '';
	const pageSize = 10;

	// Profile-level exemption form — DirtyForm provides saving/error/saved state.
	const form = new DirtyForm(
		untrack(() => ({ profile_ai_exempt: initial.profile_ai_exempt ?? false })),
		async (v) => {
			if (!userId) {
				const msg = t('settings.ai_privacy.no_user_id', 'Could not resolve your user ID. Please reload the page.');
				return { data: null, error: { message: msg, status: 400 }, status: 400 };
			}
			const res = await api.put<AIPrivacyUpdateResult>('/me/ai-privacy', {
				entity_type: 'profile',
				entity_id: userId,
				ai_exempt: v.profile_ai_exempt
			});
			if (res.error) return { data: null, error: res.error, status: res.status };
			return { data: res.data, error: null, status: res.status };
		}
	);

	function toggleProfile(next: boolean) {
		form.set({ profile_ai_exempt: next });
	}

	// Per-item inventory is independent of the profile form: each toggle calls
	// PUT /me/ai-privacy immediately, matching the backend's ownership-safe
	// entity_type/entity_id contract.
	// Initial-load failures are stored as translation keys so the message
	// re-translates if the user switches language; runtime API errors keep
	// the server's message text.
	type InventoryError = { kind: 'key'; key: string } | { kind: 'text'; text: string } | null;
	const initialLoadError = (failed?: boolean): InventoryError =>
		failed ? { kind: 'key', key: 'settings.ai_privacy.inventory_load_error' } : null;

	function errorText(err: InventoryError): string {
		if (!err) return '';
		return err.kind === 'key' ? t(err.key, 'Could not load AI privacy inventory.') : err.text;
	}

	let contentItems = $state<AIPrivacyContentItem[]>([...(loaded?.contentInventory?.items ?? [])]);
	let contentTotal = $state(loaded?.contentInventory?.meta?.total ?? loaded?.contentInventory?.items?.length ?? 0);
	let contentCursor = $state(loaded?.contentInventory?.meta?.next_cursor ?? '');
	let contentQuery = $state('');
	let contentLoading = $state(false);
	let contentLoadingMore = $state(false);
	let contentBusyId = $state('');
	let contentError = $state<InventoryError>(initialLoadError(loaded?.contentInventory?.error));
	let contentRequestSeq = 0;

	let cfvItems = $state<AIPrivacyCustomFieldValueItem[]>([...(loaded?.cfvInventory?.items ?? [])]);
	let cfvTotal = $state(loaded?.cfvInventory?.meta?.total ?? loaded?.cfvInventory?.items?.length ?? 0);
	let cfvCursor = $state(loaded?.cfvInventory?.meta?.next_cursor ?? '');
	let cfvQuery = $state('');
	let cfvLoading = $state(false);
	let cfvLoadingMore = $state(false);
	let cfvBusyId = $state('');
	let cfvError = $state<InventoryError>(initialLoadError(loaded?.cfvInventory?.error));
	let cfvRequestSeq = 0;

	function metaTotal(meta: unknown, fallback: number): number {
		const total = (meta as AIPrivacyInventoryMeta | undefined)?.total;
		return typeof total === 'number' ? total : fallback;
	}

	function inventoryErrorMessage(err: { message?: string } | null, fallback: string): string {
		return err?.message || fallback;
	}

	async function loadContent(cursor = '', append = false) {
		const seq = ++contentRequestSeq;
		if (append) contentLoadingMore = true;
		else contentLoading = true;
		contentError = null;
		const params = new URLSearchParams({ page_size: String(pageSize) });
		if (cursor) params.set('cursor', cursor);
		if (contentQuery.trim()) params.set('q', contentQuery.trim());
		const res = await api.getEnvelope<AIPrivacyContentItem[]>(`/me/ai-privacy/content?${params.toString()}`);
		if (seq !== contentRequestSeq) return;
		if (res.error) {
			contentError = { kind: 'text', text: inventoryErrorMessage(res.error, t('settings.ai_privacy.inventory_load_error', 'Could not load AI privacy inventory.')) };
		} else {
			const next = res.data ?? [];
			const existing = new Set(append ? contentItems.map((item) => item.id) : []);
			contentItems = append ? [...contentItems, ...next.filter((item) => !existing.has(item.id))] : next;
			contentCursor = (res.envelope?.meta as AIPrivacyInventoryMeta | undefined)?.next_cursor ?? '';
			contentTotal = metaTotal(res.envelope?.meta, contentItems.length);
		}
		contentLoading = false;
		contentLoadingMore = false;
	}

	async function loadCFVs(cursor = '', append = false) {
		const seq = ++cfvRequestSeq;
		if (append) cfvLoadingMore = true;
		else cfvLoading = true;
		cfvError = null;
		const params = new URLSearchParams({ page_size: String(pageSize) });
		if (cursor) params.set('cursor', cursor);
		if (cfvQuery.trim()) params.set('q', cfvQuery.trim());
		const res = await api.getEnvelope<AIPrivacyCustomFieldValueItem[]>(`/me/ai-privacy/custom-field-values?${params.toString()}`);
		if (seq !== cfvRequestSeq) return;
		if (res.error) {
			cfvError = { kind: 'text', text: inventoryErrorMessage(res.error, t('settings.ai_privacy.inventory_load_error', 'Could not load AI privacy inventory.')) };
		} else {
			const next = res.data ?? [];
			const existing = new Set(append ? cfvItems.map((item) => item.id) : []);
			cfvItems = append ? [...cfvItems, ...next.filter((item) => !existing.has(item.id))] : next;
			cfvCursor = (res.envelope?.meta as AIPrivacyInventoryMeta | undefined)?.next_cursor ?? '';
			cfvTotal = metaTotal(res.envelope?.meta, cfvItems.length);
		}
		cfvLoading = false;
		cfvLoadingMore = false;
	}

	function searchContent(q: string) {
		contentQuery = q;
		loadContent('', false);
	}

	function searchCFVs(q: string) {
		cfvQuery = q;
		loadCFVs('', false);
	}

	async function toggleContent(item: AIPrivacyContentItem) {
		contentBusyId = item.id;
		contentError = null;
		const res = await api.put<AIPrivacyUpdateResult>('/me/ai-privacy', {
			entity_type: 'content',
			entity_id: item.id,
			ai_exempt: !item.ai_exempt
		});
		if (res.error) {
			contentError = { kind: 'text', text: inventoryErrorMessage(res.error, t('settings.ai_privacy.inventory_save_error', 'Could not update the AI exemption.')) };
		} else {
			contentItems = contentItems.map((row) => (row.id === item.id ? { ...row, ai_exempt: !item.ai_exempt } : row));
		}
		contentBusyId = '';
	}

	async function toggleCFV(item: AIPrivacyCustomFieldValueItem) {
		cfvBusyId = item.id;
		cfvError = null;
		const res = await api.put<AIPrivacyUpdateResult>('/me/ai-privacy', {
			entity_type: 'custom_field_value',
			entity_id: item.id,
			ai_exempt: !item.ai_exempt
		});
		if (res.error) {
			cfvError = { kind: 'text', text: inventoryErrorMessage(res.error, t('settings.ai_privacy.inventory_save_error', 'Could not update the AI exemption.')) };
		} else {
			cfvItems = cfvItems.map((row) => (row.id === item.id ? { ...row, ai_exempt: !item.ai_exempt } : row));
		}
		cfvBusyId = '';
	}
</script>

<SettingsSection titleKey="settings.nav.ai_privacy" descKey="settings.ai_privacy.desc" {form} hideHeader={embedded}>
	<div class="rounded-lg border p-4" style="border-color: var(--color-border); background-color: var(--color-surface)">
		<div class="flex items-start justify-between gap-4">
			<div class="flex items-start gap-3">
				{#if form.values.profile_ai_exempt}
					<ShieldCheck class="mt-0.5 h-5 w-5 shrink-0" style="color: var(--color-success, #16a34a)" />
				{:else}
					<Shield class="mt-0.5 h-5 w-5 shrink-0" style="color: var(--color-muted)" />
				{/if}
				<div>
					<p class="text-sm font-medium" style="color: var(--color-text)">
						{t('settings.ai_privacy.profile_exempt_title', 'Exempt my profile from AI agent access')}
					</p>
					<p class="mt-1 text-xs" style="color: var(--color-muted)">
						{t('settings.ai_privacy.profile_exempt_desc', 'When enabled, the AI agent cannot read your profile data or use it as context for tool calls. This toggle applies to your profile only; individual content and custom field values have separate exemption flags.')}
					</p>
				</div>
			</div>
			<label class="relative inline-flex shrink-0 cursor-pointer items-center">
				<input
					type="checkbox"
					class="peer sr-only"
					aria-label={t('settings.ai_privacy.profile_exempt_title', 'Exempt my profile from AI agent access')}
					checked={form.values.profile_ai_exempt}
					disabled={form.saving}
					onchange={(e) => toggleProfile(e.currentTarget.checked)}
				/>
				<div class="h-6 w-11 rounded-full transition-colors peer-checked:bg-[var(--color-primary)] peer-disabled:opacity-50" style="background-color: var(--color-muted)"></div>
				<div class="absolute start-0.5 h-5 w-5 rounded-full bg-white transition-transform peer-checked:translate-x-5"></div>
			</label>
		</div>
	</div>

	<AIPrivacyInventoryList
		kind="content"
		items={contentItems}
		hasMore={contentCursor !== ''}
		loading={contentLoading}
		loadingMore={contentLoadingMore}
		busyId={contentBusyId}
		error={errorText(contentError)}
		onsearch={searchContent}
		onloadmore={() => loadContent(contentCursor, true)}
		onretry={() => loadContent('', false)}
		ontoggle={(item) => toggleContent(item as AIPrivacyContentItem)}
	/>

	<AIPrivacyInventoryList
		kind="cfv"
		items={cfvItems}
		hasMore={cfvCursor !== ''}
		loading={cfvLoading}
		loadingMore={cfvLoadingMore}
		busyId={cfvBusyId}
		error={errorText(cfvError)}
		onsearch={searchCFVs}
		onloadmore={() => loadCFVs(cfvCursor, true)}
		onretry={() => loadCFVs('', false)}
		ontoggle={(item) => toggleCFV(item as AIPrivacyCustomFieldValueItem)}
	/>

	<div class="mt-4 rounded-md border p-3 text-xs" style="border-color: var(--color-border); background-color: var(--color-background)">
		<p class="font-medium" style="color: var(--color-text)">
			{t('settings.ai_privacy.what_is_exempted', 'What does AI exemption do?')}
		</p>
		<ul class="mt-2 space-y-1.5" style="color: var(--color-muted)">
			<li>• {t('settings.ai_privacy.exempt_profile', 'Blocks the agent from reading your profile (users.ai_exempt)')}</li>
			<li>• {t('settings.ai_privacy.exempt_content', 'Content items can carry their own AI exemption flags')}</li>
			<li>• {t('settings.ai_privacy.exempt_cfv', 'Custom field values can carry their own AI exemption flags')}</li>
			<li>• {t('settings.ai_privacy.exempt_not_block', 'Exemption does not hide your content from normal site visitors — only from the AI agent\'s tools')}</li>
		</ul>
	</div>
</SettingsSection>
