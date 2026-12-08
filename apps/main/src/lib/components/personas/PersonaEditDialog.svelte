<script lang="ts">
	// §68 persona editor — edits the backing user profile and the persona
	// orchestration row through PATCH /admin/personas/{id}. The backend owns
	// merge semantics; this dialog sends only fields the operator changed.
	import Modal from '#lib/components/ui/Modal.svelte';
	import MediaLibraryModal from '#lib/components/media/MediaLibraryModal.svelte';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import AutocompleteSelect from '#lib/components/ui/AutocompleteSelect.svelte';
	import { MultiAutocomplete, JsonValueEditor, staticAutocompleteFetcher, normalizeUsernameInput, type AutocompleteItem } from '@japaconnect/ui';
	import { Bot, Loader2, Image as ImageIcon, X } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { remoteImageUrl } from '#lib/utils/remoteImage.js';
	import { getPersona, updatePersona, type PersonaActivityPolicy, type PersonaDetail, type UpdatePersonaInput } from '#lib/api/personas.js';

	interface Props {
		open: boolean;
		personaId: string;
		onsaved?: () => void | Promise<void>;
	}

	let { open = $bindable(false), personaId, onsaved }: Props = $props();

	type PolicyForm = PersonaActivityPolicy & {
		actions_per_day: number;
		eligible_content_types: string[];
		eligible_spaces: string[];
		eligible_form_slugs: string[];
		allow_triggered_forms: boolean;
		min_content_age_hours: number;
		action_budget: Record<string, number>;
		avoid_recent_authors: string[];
		active_hours_utc: [number, number];
		avoid_own_content: boolean;
	};

	interface PersonaForm {
		name: string;
		username: string;
		tagline: string;
		avatar_media_id: string;
		header_media_id: string;
		profession: string;
		location: string;
		website_url: string;
		education: string;
		tips_enabled: boolean;
		disclosure_mode: string;
		autonomy_mode: string;
		voice_id: string;
		voice_prompt: string;
		status: string;
		activity_policy: PolicyForm;
	}

	type VoiceOption = { id: string; name: string; slug?: string };
	type ContentTypeOption = { value: string; label?: string };
	type FormOption = {
		name: string;
		slug: string;
		status?: string;
		form_type?: string;
		submission_fee_credits?: number;
		has_submission_triggers?: boolean;
		has_schema?: boolean;
		orchestration_schema_supported?: boolean;
	};

	function defaultPolicy(): PolicyForm {
		return {
			actions_per_day: 10,
			eligible_content_types: ['blog_post', 'guide', 'discussion', 'forum_thread'],
			eligible_spaces: [],
			eligible_form_slugs: ['feedback', 'community-checkin'],
			allow_triggered_forms: false,
			min_content_age_hours: 1,
			action_budget: {
				comment: 4,
				forum_answer: 2,
				forum_question: 1,
				follow: 5,
				react: 20,
				bookmark: 10,
				form_submit: 2
			},
			avoid_recent_authors: [],
			active_hours_utc: [8, 22],
			avoid_own_content: true
		};
	}

	function emptyForm(): PersonaForm {
		return {
			name: '',
			username: '',
			tagline: '',
			avatar_media_id: '',
			header_media_id: '',
			profession: '',
			location: '',
			website_url: '',
			education: '',
			tips_enabled: false,
			disclosure_mode: 'disclosed',
			autonomy_mode: 'queued',
			voice_id: '',
			voice_prompt: '',
			status: 'active',
			activity_policy: defaultPolicy()
		};
	}

	function stringArray(v: unknown, fallback: string[] = []): string[] {
		return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [...fallback];
	}

	function numberValue(v: unknown, fallback: number): number {
		return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
	}

	function boolValue(v: unknown, fallback: boolean): boolean {
		return typeof v === 'boolean' ? v : fallback;
	}

	function policyFromDetail(detail: PersonaDetail): PolicyForm {
		const base = defaultPolicy();
		const p = detail.activity_policy ?? {};
		const storedBudget = typeof p.action_budget === 'object' && p.action_budget !== null && !Array.isArray(p.action_budget)
			? Object.fromEntries(Object.entries(p.action_budget).filter(([, v]) => typeof v === 'number')) as Record<string, number>
			: {};
		// Mirrors participation.resolveActivityPolicy: stored budget keys merge
		// over the documented defaults instead of replacing the whole map.
		const budget = { ...base.action_budget, ...storedBudget };
		return {
			...base,
			...p,
			actions_per_day: numberValue(p.actions_per_day, base.actions_per_day),
			eligible_content_types: stringArray(p.eligible_content_types, base.eligible_content_types),
			eligible_spaces: stringArray(p.eligible_spaces),
			eligible_form_slugs: stringArray(p.eligible_form_slugs),
			allow_triggered_forms: boolValue(p.allow_triggered_forms, base.allow_triggered_forms),
			min_content_age_hours: numberValue(p.min_content_age_hours, base.min_content_age_hours),
			action_budget: budget,
			avoid_recent_authors: stringArray(p.avoid_recent_authors),
			active_hours_utc: Array.isArray(p.active_hours_utc) && p.active_hours_utc.length === 2
				? [numberValue(p.active_hours_utc[0], base.active_hours_utc[0]), numberValue(p.active_hours_utc[1], base.active_hours_utc[1])]
				: [...base.active_hours_utc],
			avoid_own_content: boolValue(p.avoid_own_content, base.avoid_own_content)
		};
	}

	let loading = $state(false);
	let saving = $state(false);
	let error = $state('');
	let original = $state<PersonaDetail | null>(null);
	let form = $state<PersonaForm>(emptyForm());
	let interests = $state<string[]>([]);
	let avatarUrl = $state('');
	let coverUrl = $state('');
	let initialAvatarUrl = $state('');
	let initialCoverUrl = $state('');
	let geoValue = $state('');
	let geoLabel = $state('');
	let initialGeoValue = $state('');
	let avatarPickerOpen = $state(false);
	let coverPickerOpen = $state(false);
	let loadedFor = $state('');

	let voiceOptions = $state<VoiceOption[]>([]);
	let contentTypeItems = $state<AutocompleteItem[]>([]);
	let formItems = $state<AutocompleteItem[]>([]);
	let contentTypeLabels = $state<Record<string, string>>({});
	let formLabels = $state<Record<string, string>>({});
	let optionsLoaded = false;

	const disclosureOptions = [
		{ value: 'disclosed', label: t('personas.disclosure_disclosed', 'Disclosed (shown as AI)') },
		{ value: 'undisclosed', label: t('personas.disclosure_undisclosed', 'Undisclosed') }
	];
	const autonomyOptions = [
		{ value: 'queued', label: t('personas.autonomy_queued', 'Queued (human review)') },
		{ value: 'autonomous', label: t('personas.autonomy_autonomous', 'Autonomous') }
	];
	const statusOptions = [
		{ value: 'active', label: t('personas.status_active', 'Active') },
		{ value: 'paused', label: t('personas.status_paused', 'Paused') },
		{ value: 'retired', label: t('personas.status_retired', 'Retired') }
	];
	const voiceOptionsList = $derived([{ value: '', label: t('personas.voice_none', 'No shared voice') }, ...voiceOptions.map((v) => ({ value: v.id, label: v.name }))]);
	const inputCls = 'w-full rounded-lg border border-border bg-background px-3 py-2 text-sm text-foreground focus:border-primary focus:outline-none';
	const labelCls = 'mb-1.5 block text-xs font-medium text-text-secondary';

	function contentTypeFetcher(q: string): Promise<AutocompleteItem[]> {
		return staticAutocompleteFetcher(contentTypeItems)(q);
	}

	let formTriggerFlags = $state<Record<string, boolean>>({});

	function formFetcher(q: string, includeTriggered = false): Promise<AutocompleteItem[]> {
		const items = includeTriggered ? formItems : formItems.filter((item) => !formTriggerFlags[item.id]);
		return staticAutocompleteFetcher(items)(q);
	}

	async function spaceFetcher(q: string): Promise<AutocompleteItem[]> {
		if (q.trim().length < 2) return [];
		const res = await api.get<{ results?: { item?: { slug?: string; name?: string; level?: string } }[] }>(
			`/spaces/search?q=${encodeURIComponent(q.trim())}`
		);
		return (res.data?.results ?? [])
			.filter((r) => r.item?.slug)
			.map((r) => ({ id: r.item!.slug!, label: r.item!.name ?? r.item!.slug!, sublabel: r.item!.level }));
	}

	async function geoFetcher(q: string): Promise<AutocompleteItem[]> {
		if (q.trim().length < 2) return [];
		const res = await api.get<{ results?: { item?: { slug?: string; name?: string; level?: string } }[] }>(
			`/spaces/search?q=${encodeURIComponent(q.trim())}&filter=${encodeURIComponent('level:country,state,city')}`
		);
		return (res.data?.results ?? [])
			.filter((r) => r.item?.slug && ['country', 'state', 'city'].includes(r.item.level ?? ''))
			.map((r) => ({ id: r.item!.slug!, label: r.item!.name ?? r.item!.slug!, sublabel: r.item!.level }));
	}

	async function authorFetcher(q: string): Promise<AutocompleteItem[]> {
		if (q.trim().length < 2) return [];
		const res = await api.get<{ suggestions?: { type?: string; username?: string; display_name?: string }[] }>(
			`/search/autocomplete?q=${encodeURIComponent(q.trim())}&type=user&limit=8`
		);
		return (res.data?.suggestions ?? [])
			.filter((sug) => sug.type === 'user' && sug.username)
			.map((sug) => ({ id: sug.username!, label: sug.display_name ?? sug.username!, sublabel: `@${sug.username}` }));
	}

	async function interestFetcher(q: string): Promise<AutocompleteItem[]> {
		const res = await api.get<{ slug: string; name: string }[]>(
			`/tags?q=${encodeURIComponent(q.trim())}&page_size=10&sort=name`
		);
		return (res.data ?? []).map((tag) => ({ id: tag.name, label: tag.name, sublabel: `#${tag.slug}` }));
	}

	async function loadOptionSources() {
		if (optionsLoaded) return;
		optionsLoaded = true;
		const [voices, types, forms] = await Promise.all([
			api.get<VoiceOption[]>('/admin/persona-voices?slim=1&page_size=5000'),
			api.get<ContentTypeOption[]>('/content-types'),
			api.get<FormOption[]>('/forms')
		]);
		if (!voices.error) voiceOptions = voices.data ?? [];
		if (!types.error) {
			contentTypeItems = (types.data ?? []).map((ct) => ({ id: ct.value, label: ct.label ?? ct.value, sublabel: ct.value }));
			contentTypeLabels = Object.fromEntries(contentTypeItems.map((item) => [item.id, item.label]));
		}
		if (!forms.error) {
			const eligible = (forms.data ?? []).filter((f) =>
				['active', 'published'].includes(f.status ?? '') &&
				(!f.form_type || f.form_type === 'standard') &&
				(f.submission_fee_credits ?? 0) <= 0 &&
				f.has_schema === true && f.orchestration_schema_supported === true
			);
			formItems = eligible.map((f) => ({
				id: f.slug,
				label: f.name,
				sublabel: f.has_submission_triggers ? `${f.slug} · triggered workflow` : f.slug
			}));
			formLabels = Object.fromEntries(formItems.map((item) => [item.id, item.label]));
			formTriggerFlags = Object.fromEntries(eligible.map((f) => [f.slug, f.has_submission_triggers ?? false]));
		}
		if (voices.error || types.error || forms.error) optionsLoaded = false;
	}

	async function loadPersona(id: string) {
		loading = true;
		error = '';
		original = null;
		const detail = await getPersona(id);
		if (loadedFor !== id) return;
		if (!detail) {
			error = t('personas.load_failed', 'Could not load this persona.');
			loading = false;
			return;
		}
		original = detail;
		form = {
			...emptyForm(),
			name: detail.profile_name ?? '',
			username: detail.backing_username ?? '',
			tagline: detail.profile_tagline ?? '',
			avatar_media_id: detail.avatar_media_id ?? '',
			header_media_id: detail.header_media_id ?? '',
			profession: detail.profession ?? '',
			location: detail.location ?? '',
			website_url: detail.website_url ?? '',
			education: detail.education ?? '',
			tips_enabled: detail.tips_enabled ?? false,
			disclosure_mode: detail.disclosure_mode,
			autonomy_mode: detail.autonomy_mode,
			voice_id: detail.voice_id ?? '',
			voice_prompt: detail.voice_prompt_override ?? '',
			status: detail.status,
			activity_policy: policyFromDetail(detail)
		};
		interests = [...(detail.interests ?? [])];
		avatarUrl = detail.avatar_url ?? '';
		coverUrl = detail.cover_url ?? '';
		initialAvatarUrl = avatarUrl;
		initialCoverUrl = coverUrl;
		geoValue = detail.geo_space_slug || detail.geo_space_id || '';
		geoLabel = detail.geo_space_name ?? '';
		initialGeoValue = geoValue;
		loading = false;
		void loadOptionSources();
	}

	$effect(() => {
		if (open && personaId && loadedFor !== personaId) {
			loadedFor = personaId;
			void loadPersona(personaId);
		}
		if (!open) loadedFor = '';
	});

	function personaUsername(value: string): string {
		return normalizeUsernameInput(value);
	}

	function stable(value: unknown): string {
		if (Array.isArray(value)) return `[${value.map(stable).join(',')}]`;
		if (value && typeof value === 'object') {
			return `{${Object.keys(value as Record<string, unknown>).sort().map((k) => `${JSON.stringify(k)}:${stable((value as Record<string, unknown>)[k])}`).join(',')}}`;
		}
		return JSON.stringify(value);
	}

	function validateForm(): string {
		if (!form.name.trim()) return t('personas.validation_name', 'Display name is required.');
		if (!/^[a-zA-Z0-9_-]{3,30}$/.test(form.username)) return t('personas.validation_username', 'Username must be 3-30 letters, numbers, underscores, or hyphens.');
		if (form.website_url.trim()) {
			try {
				const trimmed = form.website_url.trim();
				const url = new URL(trimmed);
				if (trimmed.length > 2048 || (url.protocol !== 'http:' && url.protocol !== 'https:')) throw new Error('invalid scheme');
			} catch { return t('personas.validation_website', 'Website must be a valid URL.'); }
		}
		if (form.voice_prompt.length > 5000) return t('personas.validation_voice_prompt', 'Voice override must be 5000 characters or fewer.');
		const p = form.activity_policy;
		const validPolicyInteger = (value: unknown): value is number => typeof value === 'number' && Number.isInteger(value) && value >= 0;
		if (!validPolicyInteger(p.actions_per_day) || !validPolicyInteger(p.min_content_age_hours)) return t('personas.validation_policy_negative', 'Activity policy numbers must be non-negative whole numbers.');
		if (!validPolicyInteger(p.active_hours_utc[0]) || !validPolicyInteger(p.active_hours_utc[1]) || p.active_hours_utc[0] > 23 || p.active_hours_utc[1] > 23 || ((p.active_hours_utc[0] !== 0 || p.active_hours_utc[1] !== 0) && p.active_hours_utc[0] >= p.active_hours_utc[1])) return t('personas.validation_hours', 'Active hours must be whole hours between 0 and 23, with the start before the end.');
		if (Object.values(p.action_budget).some((v) => !validPolicyInteger(v))) return t('personas.validation_budget', 'Action budget values must be non-negative whole numbers.');
		return '';
	}

	async function submit() {
		if (!original) return;
		error = validateForm();
		if (error) return;
		saving = true;
		try {
			const body: UpdatePersonaInput = {};
			if (form.name !== (original.profile_name ?? '')) body.name = form.name;
			if (form.username !== (original.backing_username ?? '')) body.username = form.username;
			if (form.tagline !== (original.profile_tagline ?? '')) body.tagline = form.tagline;
			if (form.profession !== (original.profession ?? '')) body.profession = form.profession;
			if (form.location !== (original.location ?? '')) body.location = form.location;
			if (form.website_url !== (original.website_url ?? '')) body.website_url = form.website_url;
			if (form.education !== (original.education ?? '')) body.education = form.education;
			if (stable(interests) !== stable(original.interests ?? [])) body.interests = interests;
			if (form.tips_enabled !== (original.tips_enabled ?? false)) body.tips_enabled = form.tips_enabled;
			if (form.disclosure_mode !== original.disclosure_mode) body.disclosure_mode = form.disclosure_mode;
			if (form.autonomy_mode !== original.autonomy_mode) body.autonomy_mode = form.autonomy_mode;
			if (form.voice_id !== (original.voice_id ?? '')) body.voice_id = form.voice_id;
			if (form.voice_prompt !== (original.voice_prompt_override ?? '')) body.voice_prompt = form.voice_prompt;
			if (form.status !== original.status) body.status = form.status;
			if (geoValue !== initialGeoValue) body.geo_space = geoValue;
			if (stable(form.activity_policy) !== stable(policyFromDetail(original))) body.activity_policy = form.activity_policy;

			if (form.avatar_media_id !== (original.avatar_media_id ?? '')) {
				body.avatar_media_id = form.avatar_media_id;
				body.avatar_url = '';
			} else if (!avatarUrl && initialAvatarUrl && !(original.avatar_media_id ?? '')) {
				body.avatar_url = '';
			}
			if (form.header_media_id !== (original.header_media_id ?? '')) {
				body.header_media_id = form.header_media_id;
				body.cover_url = '';
			} else if (!coverUrl && initialCoverUrl && !(original.header_media_id ?? '')) {
				body.cover_url = '';
			}

			if (Object.keys(body).length === 0) {
				open = false;
				return;
			}
			const updated = await updatePersona(original.id, body);
			if (!updated.ok) {
				error = updated.error ?? t('personas.update_failed', 'Could not save persona changes.');
				return;
			}
			open = false;
			await onsaved?.();
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={t('personas.edit_title', 'Edit persona')} icon={Bot} size="max-w-4xl">
	{#snippet children()}
		{#if loading}
			<div class="flex items-center justify-center py-16 text-text-secondary">
				<Loader2 size={22} class="animate-spin" />
			</div>
		{:else if error && !original}
			<div class="rounded-xl border border-red-500/20 bg-red-500/5 px-4 py-3 text-sm text-red-600 dark:text-red-400">{error}</div>
		{:else if original}
			<div class="space-y-6">
				{#if error}
					<div class="rounded-xl border border-red-500/20 bg-red-500/5 px-4 py-3 text-sm text-red-600 dark:text-red-400">{error}</div>
				{/if}

				<section class="space-y-4">
					<h3 class="text-sm font-semibold text-foreground">{t('personas.section_identity', 'Identity')}</h3>
					<div class="grid gap-4 sm:grid-cols-2">
						<div>
							<label for="persona-name" class={labelCls}>{t('personas.name', 'Display name')}</label>
							<input id="persona-name" bind:value={form.name} class={inputCls} maxlength="100" />
						</div>
						<div>
							<label for="persona-username" class={labelCls}>{t('personas.username', 'Username')}</label>
							<input id="persona-username" value={form.username} oninput={(e) => (form.username = personaUsername((e.target as HTMLInputElement).value))} class={inputCls} maxlength="30" />
						</div>
					</div>
					<div>
						<label for="persona-tagline" class={labelCls}>{t('personas.tagline', 'Tagline')}</label>
						<input id="persona-tagline" bind:value={form.tagline} class={inputCls} maxlength="500" />
					</div>
					<div class="grid gap-4 sm:grid-cols-2">
						<div>
							<span class={labelCls}>{t('personas.avatar', 'Avatar')}</span>
							<div class="flex items-center gap-2">
								{#if avatarUrl}<img src={remoteImageUrl(avatarUrl)} alt="" class="h-10 w-10 rounded-full object-cover" />{/if}
								<button type="button" class="inline-flex items-center gap-2 rounded-lg border border-border px-3 py-2 text-sm" onclick={() => (avatarPickerOpen = true)}><ImageIcon size={15} />{avatarUrl ? t('personas.change_avatar', 'Change avatar') : t('personas.choose_avatar', 'Choose avatar')}</button>
								{#if avatarUrl || form.avatar_media_id}
									<button type="button" class="rounded-lg p-2 text-text-secondary hover:bg-surface-hover" aria-label={t('personas.clear_avatar', 'Clear avatar')} onclick={() => { form.avatar_media_id = ''; avatarUrl = ''; }}><X size={15} /></button>
								{/if}
							</div>
						</div>
						<div>
							<span class={labelCls}>{t('personas.cover', 'Cover image')}</span>
							<div class="flex items-center gap-2">
								{#if coverUrl}<img src={remoteImageUrl(coverUrl)} alt="" class="h-10 w-16 rounded-lg object-cover" />{/if}
								<button type="button" class="inline-flex items-center gap-2 rounded-lg border border-border px-3 py-2 text-sm" onclick={() => (coverPickerOpen = true)}><ImageIcon size={15} />{coverUrl ? t('personas.change_cover', 'Change cover') : t('personas.choose_cover', 'Choose cover')}</button>
								{#if coverUrl || form.header_media_id}
									<button type="button" class="rounded-lg p-2 text-text-secondary hover:bg-surface-hover" aria-label={t('personas.clear_cover', 'Clear cover')} onclick={() => { form.header_media_id = ''; coverUrl = ''; }}><X size={15} /></button>
								{/if}
							</div>
						</div>
					</div>
				</section>

				<section class="space-y-4 border-t border-border pt-5">
					<h3 class="text-sm font-semibold text-foreground">{t('personas.section_profile', 'Professional profile')}</h3>
					<div class="grid gap-4 sm:grid-cols-2">
						<div><label for="persona-profession" class={labelCls}>{t('personas.profession', 'Profession')}</label><input id="persona-profession" bind:value={form.profession} class={inputCls} maxlength="150" /></div>
						<div>
							<label for="persona-location" class={labelCls}>{t('personas.location', 'Location')}</label>
							<Autocomplete id="persona-location" placeholder={t('personas.location_placeholder', 'Search a place or type a location…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={geoFetcher} selectedId={null} selectedLabel={form.location} freeText onFreeTextBlur={(q) => (form.location = q.trim())} onSelect={(item) => (form.location = item.label)} />
						</div>
						<div><label for="persona-website" class={labelCls}>{t('personas.website', 'Website')}</label><input id="persona-website" type="url" bind:value={form.website_url} class={inputCls} placeholder="https://" /></div>
						<div><label for="persona-education" class={labelCls}>{t('personas.education', 'Education')}</label><input id="persona-education" bind:value={form.education} class={inputCls} maxlength="200" /></div>
					</div>
					<div>
						<label for="persona-interests" class={labelCls}>{t('personas.interests', 'Interests')}</label>
						<MultiAutocomplete id="persona-interests" placeholder={t('personas.interests_placeholder', 'Search interests or type your own…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={interestFetcher} values={interests} onchange={(values) => (interests = values)} allowFreeText removeLabel={t('common.remove', 'Remove')} clearLabel={t('common.clear', 'Clear')} loadingLabel={t('common.loading', 'Loading...')} />
					</div>
					<div class="flex flex-wrap items-center gap-x-6 gap-y-3">
						<label class="flex items-center gap-2 text-sm text-foreground"><input type="checkbox" bind:checked={form.tips_enabled} class="rounded border-border" />{t('personas.tips_enabled', 'Accept tips on this profile')}</label>
						<span class="text-xs text-text-secondary">{t('personas.points_balance', 'Points balance')}: <strong>{original.points_balance ?? 0}</strong></span>
					</div>
				</section>

				<section class="space-y-4 border-t border-border pt-5">
					<h3 class="text-sm font-semibold text-foreground">{t('personas.section_operation', 'Persona operation')}</h3>
					<div class="grid gap-4 sm:grid-cols-3">
						<div><span class={labelCls}>{t('personas.disclosure_mode', 'Disclosure mode')}</span><AutocompleteSelect bind:value={form.disclosure_mode} options={disclosureOptions} placeholder={t('personas.disclosure_mode', 'Disclosure mode')} /></div>
						<div><span class={labelCls}>{t('personas.autonomy_mode', 'Autonomy mode')}</span><AutocompleteSelect bind:value={form.autonomy_mode} options={autonomyOptions} placeholder={t('personas.autonomy_mode', 'Autonomy mode')} /></div>
						<div><span class={labelCls}>{t('personas.status', 'Status')}</span><AutocompleteSelect bind:value={form.status} options={statusOptions} placeholder={t('personas.status', 'Status')} /></div>
					</div>
					<div class="grid gap-4 sm:grid-cols-2">
						<div>
							<span class={labelCls}>{t('personas.geo_space', 'Geo space')}</span>
							<Autocomplete placeholder={t('personas.geo_search', 'Search a country, state, or city…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={geoFetcher} selectedId={geoValue || null} selectedLabel={geoLabel} onSelect={(item) => { geoValue = item.id; geoLabel = item.label; }} onClear={() => { geoValue = ''; geoLabel = ''; }} />
						</div>
						<div><span class={labelCls}>{t('personas.voice', 'Voice')}</span><AutocompleteSelect bind:value={form.voice_id} options={voiceOptionsList} placeholder={t('personas.select_voice', 'Select voice')} /></div>
					</div>
					<div>
						<label for="persona-voice-prompt" class={labelCls}>{t('personas.voice_prompt_override', 'Voice prompt override')}</label>
						<textarea id="persona-voice-prompt" bind:value={form.voice_prompt} rows="4" class={inputCls} maxlength="5000" placeholder={t('personas.voice_prompt_placeholder', 'Leave empty to use the selected voice prompt')}></textarea>
					</div>
				</section>

				<details class="rounded-xl border border-border p-4" open>
					<summary class="cursor-pointer text-sm font-semibold text-foreground">{t('personas.activity_policy', 'Activity policy')}</summary>
					<div class="mt-4 space-y-4">
						<div class="grid gap-4 sm:grid-cols-2">
							<div><label for="persona-actions-day" class={labelCls}>{t('personas.actions_per_day', 'Actions per day')}</label><input id="persona-actions-day" type="number" min="0" bind:value={form.activity_policy.actions_per_day} class={inputCls} /></div>
							<div><label for="persona-min-age" class={labelCls}>{t('personas.min_content_age_hours', 'Minimum content age (hours)')}</label><input id="persona-min-age" type="number" min="0" bind:value={form.activity_policy.min_content_age_hours} class={inputCls} /></div>
						</div>
						<div class="grid gap-4 sm:grid-cols-2">
							<div><span class={labelCls}>{t('personas.eligible_content_types', 'Eligible content types')}</span><MultiAutocomplete placeholder="blog_post, discussion" emptyMessage={t('common.no_results', 'No results found')} fetcher={contentTypeFetcher} initialFetcher={() => contentTypeFetcher('')} values={form.activity_policy.eligible_content_types} labels={contentTypeLabels} onchange={(values) => (form.activity_policy.eligible_content_types = values)} removeLabel={t('common.remove', 'Remove')} /></div>
							<div><span class={labelCls}>{t('personas.eligible_spaces', 'Eligible spaces')}</span><MultiAutocomplete placeholder={t('personas.search_spaces', 'Search spaces…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={spaceFetcher} values={form.activity_policy.eligible_spaces} onchange={(values) => (form.activity_policy.eligible_spaces = values)} removeLabel={t('common.remove', 'Remove')} /></div>
							<div><span class={labelCls}>{t('personas.eligible_form_slugs', 'Eligible forms')}</span><MultiAutocomplete placeholder={t('personas.search_forms', 'Search forms…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={(q) => formFetcher(q, form.activity_policy.allow_triggered_forms)} initialFetcher={() => formFetcher('', form.activity_policy.allow_triggered_forms)} values={form.activity_policy.eligible_form_slugs} labels={formLabels} onchange={(values) => (form.activity_policy.eligible_form_slugs = values)} removeLabel={t('common.remove', 'Remove')} /></div>
						</div>
						<label class="flex items-center gap-2 text-sm text-foreground"><input type="checkbox" bind:checked={form.activity_policy.allow_triggered_forms} class="rounded border-border" />{t('personas.allow_triggered_forms', 'Allow forms with submission triggers')}</label>
						<div>
							<span class={labelCls}>{t('personas.action_budget', 'Action budget')}</span>
							<JsonValueEditor value={JSON.stringify(form.activity_policy.action_budget ?? {})} onchange={(json) => {
								try {
									const parsed = json.trim() ? JSON.parse(json) : {};
									if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) form.activity_policy.action_budget = parsed;
								} catch { /* invalid raw JSON remains in the editor without replacing the last valid budget */ }
							}} labels={{ key: t('personas.action_key', 'Action'), addField: t('personas.add_action', 'Add action'), value: t('personas.daily_budget', 'Daily budget') }} />
						</div>
						<div>
							<span class={labelCls}>{t('personas.avoid_recent_authors', 'Avoid recent authors')}</span>
							<MultiAutocomplete placeholder={t('personas.search_authors', 'Search authors…')} emptyMessage={t('common.no_results', 'No results found')} fetcher={authorFetcher} values={form.activity_policy.avoid_recent_authors} onchange={(values) => (form.activity_policy.avoid_recent_authors = values)} removeLabel={t('common.remove', 'Remove')} />
						</div>
						<div class="grid gap-4 sm:grid-cols-2">
							<div><label for="persona-hours-start" class={labelCls}>{t('personas.active_hours_start', 'Active hours start (UTC)')}</label><input id="persona-hours-start" type="number" min="0" max="23" bind:value={form.activity_policy.active_hours_utc[0]} class={inputCls} /></div>
							<div><label for="persona-hours-end" class={labelCls}>{t('personas.active_hours_end', 'Active hours end (UTC)')}</label><input id="persona-hours-end" type="number" min="0" max="23" bind:value={form.activity_policy.active_hours_utc[1]} class={inputCls} /></div>
						</div>
						<label class="flex items-center gap-2 text-sm text-foreground"><input type="checkbox" bind:checked={form.activity_policy.avoid_own_content} class="rounded border-border" />{t('personas.avoid_own_content', 'Avoid interacting with own content')}</label>
					</div>
				</details>

				<div class="flex justify-end gap-3 border-t border-border pt-4">
					<button type="button" class="rounded-lg border border-border px-4 py-2 text-sm" onclick={() => (open = false)}>{t('common.cancel', 'Cancel')}</button>
					<button type="button" class="inline-flex items-center gap-2 rounded-lg bg-primary px-4 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50" disabled={saving} onclick={submit}>
						{#if saving}<Loader2 size={15} class="animate-spin" />{/if}
						{t('common.save', 'Save')}
					</button>
				</div>
			</div>
		{/if}
	{/snippet}
</Modal>

{#if avatarPickerOpen}
	<MediaLibraryModal
		uploadContext="avatar"
		onSelect={(media) => { form.avatar_media_id = media.id; avatarUrl = media.url ?? ''; avatarPickerOpen = false; }}
		onClose={() => (avatarPickerOpen = false)}
	/>
{/if}

{#if coverPickerOpen}
	<MediaLibraryModal
		onSelect={(media) => { form.header_media_id = media.id; coverUrl = media.url ?? ''; coverPickerOpen = false; }}
		onClose={() => (coverPickerOpen = false)}
	/>
{/if}
