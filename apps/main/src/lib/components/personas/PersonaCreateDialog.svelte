<script lang="ts">
	// §68 persona provisioning — creates one bot identity through the
	// transactional POST /admin/personas batch route. The standard activity
	// policy is applied at creation; the full edit dialog tunes it afterwards.
	import Modal from '#lib/components/ui/Modal.svelte';
	import Autocomplete from '#lib/components/create/Autocomplete.svelte';
	import AutocompleteSelect from '#lib/components/ui/AutocompleteSelect.svelte';
	import { Bot, Loader2 } from 'lucide-svelte';
	import { normalizeUsernameInput, suggestSlug, type AutocompleteItem } from '@japaconnect/ui';
	import { t } from '#lib/i18n/index.js';
	import { api } from '#lib/api/client.js';
	import { createPersona } from '#lib/api/personas.js';
	import { buildPersonaCreatePayload, validatePersonaCreateValues, type PersonaCreateValidation } from './createPayload.js';

	interface Props {
		open: boolean;
		oncreated?: () => void | Promise<void>;
	}

	let { open = $bindable(false), oncreated }: Props = $props();

	type VoiceOption = { id: string; name: string };

	let name = $state('');
	let slug = $state('');
	let slugTouched = $state(false);
	let tagline = $state('');
	let disclosureMode = $state('disclosed');
	let autonomyMode = $state('queued');
	let voiceId = $state('');
	let voicePrompt = $state('');
	let geoSpace = $state('');
	let geoLabel = $state('');
	let voiceOptions = $state<VoiceOption[]>([]);
	let voicesError = $state('');
	let voicesLoaded = false;
	let saving = $state(false);
	let error = $state('');
	let initialized = $state(false);

	const disclosureOptions = $derived([
		{ value: 'disclosed', label: t('personas.disclosure_disclosed', 'Disclosed (shown as AI)') },
		{ value: 'undisclosed', label: t('personas.disclosure_undisclosed', 'Undisclosed') }
	]);
	const autonomyOptions = $derived([
		{ value: 'queued', label: t('personas.autonomy_queued', 'Queued (human review)') },
		{ value: 'autonomous', label: t('personas.autonomy_autonomous', 'Autonomous') }
	]);
	const voiceOptionsList = $derived([
		{ value: '', label: t('personas.voice_none', 'No shared voice') },
		...voiceOptions.map((voice) => ({ value: voice.id, label: voice.name }))
	]);
	const inputCls = 'w-full rounded-lg border border-border bg-background px-3 py-2 text-sm text-foreground focus:border-primary focus:outline-none';
	const labelCls = 'mb-1.5 block text-xs font-medium text-text-secondary';

	function resetForm() {
		name = '';
		slug = '';
		slugTouched = false;
		tagline = '';
		disclosureMode = 'disclosed';
		autonomyMode = 'queued';
		voiceId = '';
		voicePrompt = '';
		geoSpace = '';
		geoLabel = '';
		error = '';
	}

	async function loadVoices() {
		if (voicesLoaded) return;
		voicesLoaded = true;
		voicesError = '';
		const res = await api.get<VoiceOption[]>('/admin/persona-voices?slim=1&page_size=5000');
		if (res.error) {
			voicesLoaded = false;
			voicesError = res.error.message;
			voiceOptions = [];
			return;
		}
		voiceOptions = res.data ?? [];
	}

	$effect(() => {
		if (open && !initialized) {
			initialized = true;
			resetForm();
			void loadVoices();
		}
		if (!open) initialized = false;
	});

	async function geoFetcher(q: string): Promise<AutocompleteItem[]> {
		if (q.trim().length < 2) return [];
		const res = await api.get<{ results?: { item?: { id?: string; slug?: string; name?: string; level?: string } }[] }>(
			`/spaces/search?q=${encodeURIComponent(q.trim())}&filter=${encodeURIComponent('level:country,state,city')}`
		);
		return (res.data?.results ?? [])
			.filter((row) => (row.item?.id || row.item?.slug) && ['country', 'state', 'city'].includes(row.item.level ?? ''))
			.map((row) => {
				const ref = row.item!.id || row.item!.slug!;
				return { id: ref, label: row.item!.name ?? ref, sublabel: row.item!.level };
			});
	}

	function validationMessage(code: PersonaCreateValidation): string {
		if (code === 'name_required') return t('personas.validation_name', 'Display name is required.');
		if (code === 'slug_invalid') return t('personas.validation_username', 'Username must be 3-30 letters, numbers, underscores, or hyphens.');
		if (code === 'voice_prompt_too_long') return t('personas.validation_voice_prompt_create', 'Voice prompt must be 5000 characters or fewer.');
		return '';
	}

	async function submit() {
		const values = {
			name,
			slug,
			tagline,
			disclosure_mode: disclosureMode,
			autonomy_mode: autonomyMode,
			voice_id: voiceId,
			voice_prompt: voicePrompt,
			geo_space: geoSpace
		};
		error = validationMessage(validatePersonaCreateValues(values));
		if (error) return;
		saving = true;
		try {
			const result = await createPersona(buildPersonaCreatePayload(values));
			if (!result.ok) {
				error = result.error ?? t('personas.create_failed', 'Could not create persona.');
				return;
			}
			open = false;
			resetForm();
			await oncreated?.();
		} finally {
			saving = false;
		}
	}
</script>

<Modal bind:open title={t('personas.create_title', 'New persona')} icon={Bot} size="lg">
	{#snippet children()}
		<form class="space-y-5" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
			{#if error}
				<div class="rounded-xl border border-[var(--color-danger)]/30 bg-[var(--color-danger)]/10 px-4 py-3 text-sm text-[var(--color-danger)]">{error}</div>
			{/if}

			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<label for="persona-create-name" class={labelCls}>{t('personas.name', 'Display name')}</label>
					<input
						id="persona-create-name"
						value={name}
						oninput={(event) => {
							name = (event.target as HTMLInputElement).value;
							if (!slugTouched) slug = suggestSlug(name).slice(0, 30).replace(/-+$/g, '');
						}}
						class={inputCls}
						autocomplete="off"
					/>
				</div>
				<div>
					<label for="persona-create-slug" class={labelCls}>{t('personas.username', 'Username')}</label>
					<input
						id="persona-create-slug"
						value={slug}
						oninput={(event) => {
							slugTouched = true;
							slug = normalizeUsernameInput((event.target as HTMLInputElement).value);
						}}
						class={inputCls}
						maxlength="30"
						autocomplete="off"
					/>
				</div>
			</div>

			<div>
				<label for="persona-create-tagline" class={labelCls}>{t('personas.tagline', 'Tagline')}</label>
				<input id="persona-create-tagline" bind:value={tagline} class={inputCls} />
			</div>

			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<span class={labelCls}>{t('personas.disclosure_mode', 'Disclosure mode')}</span>
					<AutocompleteSelect bind:value={disclosureMode} options={disclosureOptions} placeholder={t('personas.disclosure_mode', 'Disclosure mode')} />
				</div>
				<div>
					<span class={labelCls}>{t('personas.autonomy_mode', 'Autonomy mode')}</span>
					<AutocompleteSelect bind:value={autonomyMode} options={autonomyOptions} placeholder={t('personas.autonomy_mode', 'Autonomy mode')} />
				</div>
			</div>

			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<span class={labelCls}>{t('personas.geo_space', 'Geo space')}</span>
					<Autocomplete
						placeholder={t('personas.geo_search', 'Search a country, state, or city…')}
						emptyMessage={t('common.no_results', 'No results found')}
						fetcher={geoFetcher}
						selectedId={geoSpace || null}
						selectedLabel={geoLabel}
						onSelect={(item) => { geoSpace = item.id; geoLabel = item.label; }}
						onClear={() => { geoSpace = ''; geoLabel = ''; }}
					/>
				</div>
				<div>
					<span class={labelCls}>{t('personas.voice', 'Voice')}</span>
					<AutocompleteSelect bind:value={voiceId} options={voiceOptionsList} placeholder={t('personas.select_voice', 'Select voice')} />
					{#if voicesError}
						<p class="mt-1 text-xs text-[var(--color-danger)]">{voicesError}</p>
					{/if}
				</div>
			</div>

			<div>
				<label for="persona-create-voice-prompt" class={labelCls}>{t('personas.voice_prompt_create', 'Voice prompt')}</label>
				<textarea
					id="persona-create-voice-prompt"
					bind:value={voicePrompt}
					rows="4"
					class={inputCls}
					maxlength="5000"
					placeholder={t('personas.create_voice_prompt_placeholder', 'Describe tone, style, and editorial boundaries…')}
				></textarea>
				<p class="mt-1 text-xs text-text-secondary">{t('personas.create_voice_prompt_hint', 'Creates a reusable voice when no shared voice is selected; otherwise it overrides the selected voice for this persona.')}</p>
				<p class="mt-1 text-xs text-text-secondary">{t('personas.create_policy_hint', 'The standard activity policy is applied now; tune budgets, spaces, forms, and active hours after creation.')}</p>
			</div>

			<div class="flex justify-end gap-3 border-t border-border pt-4">
				<button type="button" class="rounded-lg border border-border px-4 py-2 text-sm" onclick={() => (open = false)}>{t('common.cancel', 'Cancel')}</button>
				<button type="submit" class="inline-flex items-center gap-2 rounded-lg bg-primary px-4 py-2 text-sm font-medium text-primary-foreground disabled:opacity-50" disabled={saving}>
					{#if saving}<Loader2 size={15} class="animate-spin" />{/if}
					{t('personas.create_submit', 'Create persona')}
				</button>
			</div>
		</form>
	{/snippet}
</Modal>
