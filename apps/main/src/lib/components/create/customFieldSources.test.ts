import { describe, expect, it } from 'vitest';
import type { CustomFieldDef, CustomFieldGroup } from '#lib/types/index.js';
import {
	customFieldOptionSource,
	firstTagSourcedRepeaterKey,
	isTagSourcedRepeater,
	stringArrayValue,
	tagSlugify,
	uniqueStrings
} from './customFieldSources.js';

function field(overrides: Partial<CustomFieldDef>): CustomFieldDef {
	return {
		id: 'field-id',
		key: 'topics',
		label: 'Topics',
		field_type: 'repeater',
		is_required: false,
		options: null,
		...overrides
	};
}

describe('custom field sources', () => {
	it('detects a plain tag-sourced repeater', () => {
		const input = field({ options: { source: 'tags' } });
		expect(customFieldOptionSource(input)).toBe('tags');
		expect(isTagSourcedRepeater(input)).toBe(true);
	});

	it('does not treat structured repeaters or other field types as canonical tag fields', () => {
		expect(isTagSourcedRepeater(field({ options: { source: 'tags', item_fields: [{ key: 'name', label: 'Name' }] } }))).toBe(false);
		expect(isTagSourcedRepeater(field({ field_type: 'suggest', options: { source: 'tags' } }))).toBe(false);
	});

	it('returns the first tag-sourced repeater key in a group list', () => {
		const groups: CustomFieldGroup[] = [
			{
				id: 'group-id',
				name: 'News Fields',
				entity_type: 'content',
				fields: [field({ key: 'countries', options: { source: 'geo_countries' } }), field({ key: 'topics', options: { source: 'tags' } })]
			}
		];
		expect(firstTagSourcedRepeaterKey(groups)).toBe('topics');
	});

	it('normalizes string arrays and dedupes preserving order', () => {
		expect(stringArrayValue(['visa', '', 3, 'immigration'])).toEqual(['visa', 'immigration']);
		expect(uniqueStrings(['visa', 'immigration', 'visa'])).toEqual(['visa', 'immigration']);
	});

	it('normalizes new tag labels to backend-compatible slugs', () => {
		expect(tagSlugify('  Visa Fraud & Scams!!  ')).toBe('visa-fraud-scams');
		expect(tagSlugify('already-slugged')).toBe('already-slugged');
	});
});
