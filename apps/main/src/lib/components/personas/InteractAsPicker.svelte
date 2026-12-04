<script lang="ts">
	/**
	 * InteractAsPicker — compact "Interact as" control for delegated authorship
	 * (spec §1.8). Selecting a persona makes subsequent comments, replies,
	 * votes, reactions, and follows record the persona as the actor; the
	 * operator's session is unchanged. Hidden when the operator has no
	 * drivable personas.
	 */
	import { Bot } from 'lucide-svelte';
	import { t } from '#lib/i18n/index.js';
	import AutocompleteSelect from '#lib/components/ui/AutocompleteSelect.svelte';
	import { actAsPersona } from '#lib/stores/actAsPersona.svelte.js';

	const personas = $derived(actAsPersona.items);
	const selected = $derived(actAsPersona.selected);
	const label = $derived(t('personas.interact_as', 'Interact as'));
	const options = $derived([
		{ value: '', label: t('personas.you', 'You') },
		...personas.map((persona) => ({
			value: persona.user_id,
			label: persona.name,
			sublabel: persona.geo_space_name ?? undefined
		}))
	]);

	function onValueChange(id: string) {
		actAsPersona.select(personas.find((p) => p.user_id === id) ?? null);
	}
</script>

{#if personas.length > 0}
	<div class="flex min-w-0 items-center gap-1.5 text-xs text-[var(--color-muted)]">
		<Bot size={12} aria-hidden="true" />
		<span class="shrink-0">{label}</span>
		<AutocompleteSelect
			value={selected?.user_id ?? ''}
			{options}
			{onValueChange}
			ariaLabel={label}
			compact
			class="w-44 max-w-[52vw]"
		/>
	</div>
{/if}
