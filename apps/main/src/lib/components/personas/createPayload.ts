import type { CreatePersonaInput } from '#lib/api/personas.js';
import { defaultPersonaActivityPolicy } from './personaPolicy.js';

export interface PersonaCreateValues {
	name: string;
	slug: string;
	tagline: string;
	disclosure_mode: string;
	autonomy_mode: string;
	voice_id: string;
	voice_prompt: string;
	geo_space: string;
}

export type PersonaCreateValidation =
	| 'name_required'
	| 'slug_invalid'
	| 'voice_prompt_too_long'
	| null;

export function validatePersonaCreateValues(values: PersonaCreateValues): PersonaCreateValidation {
	if (!values.name.trim()) return 'name_required';
	if (!/^[a-zA-Z0-9_-]{3,30}$/.test(values.slug)) return 'slug_invalid';
	if ([...values.voice_prompt.trim()].length > 5000) return 'voice_prompt_too_long';
	return null;
}

/** Build the single-item batch payload for POST /admin/personas (§68). */
export function buildPersonaCreatePayload(values: PersonaCreateValues): CreatePersonaInput {
	return {
		name: values.name.trim(),
		slug: values.slug.trim(),
		tagline: values.tagline.trim(),
		disclosure_mode: values.disclosure_mode,
		autonomy_mode: values.autonomy_mode,
		...(values.voice_id ? { voice_id: values.voice_id } : {}),
		...(values.voice_prompt.trim() ? { voice_prompt: values.voice_prompt.trim() } : {}),
		...(values.geo_space ? { geo_space: values.geo_space } : {}),
		activity_policy: defaultPersonaActivityPolicy()
	};
}
