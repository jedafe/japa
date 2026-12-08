import { describe, expect, it } from 'vitest';
import { buildPersonaCreatePayload, validatePersonaCreateValues, type PersonaCreateValues } from './createPayload.js';

const base: PersonaCreateValues = {
	name: 'Community Guide',
	slug: 'community-guide',
	tagline: 'Helpful relocation answers',
	disclosure_mode: 'disclosed',
	autonomy_mode: 'queued',
	voice_id: '',
	voice_prompt: '',
	geo_space: ''
};

describe('persona create payload', () => {
	it('builds a valid single-persona provisioning payload with the standard policy', () => {
		const payload = buildPersonaCreatePayload({
			...base,
			voice_id: 'voice-1',
			voice_prompt: '  Warm, concise, practical.  ',
			geo_space: 'canada'
		});

		expect(payload).toMatchObject({
			name: 'Community Guide',
			slug: 'community-guide',
			tagline: 'Helpful relocation answers',
			disclosure_mode: 'disclosed',
			autonomy_mode: 'queued',
			voice_id: 'voice-1',
			voice_prompt: 'Warm, concise, practical.',
			geo_space: 'canada'
		});
		expect(payload.activity_policy.actions_per_day).toBe(10);
		expect(payload.activity_policy.active_hours_utc).toEqual([8, 22]);
	});

	it('omits optional voice and geo fields when empty', () => {
		const payload = buildPersonaCreatePayload(base);
		expect(payload.voice_id).toBeUndefined();
		expect(payload.voice_prompt).toBeUndefined();
		expect(payload.geo_space).toBeUndefined();
	});

	it('rejects missing names and invalid usernames', () => {
		expect(validatePersonaCreateValues({ ...base, name: '  ' })).toBe('name_required');
		expect(validatePersonaCreateValues({ ...base, slug: 'ab' })).toBe('slug_invalid');
		expect(validatePersonaCreateValues({ ...base, slug: 'bad slug!' })).toBe('slug_invalid');
		expect(validatePersonaCreateValues(base)).toBeNull();
	});

	it('rejects voice prompts over 5000 user-visible characters', () => {
		expect(validatePersonaCreateValues({ ...base, voice_prompt: 'a'.repeat(5001) })).toBe('voice_prompt_too_long');
		expect(validatePersonaCreateValues({ ...base, voice_prompt: 'a'.repeat(5000) })).toBeNull();
	});
});
