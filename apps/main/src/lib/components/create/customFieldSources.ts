import type { CustomFieldDef, CustomFieldGroup } from '#lib/types/index.js';

/** §06 named managed source declared as options {"source":"<name>"}. */
export function customFieldOptionSource(field: CustomFieldDef): string | null {
	const options = field.options;
	if (options && !Array.isArray(options) && typeof (options as { source?: unknown }).source === 'string') {
		return (options as { source: string }).source;
	}
	return null;
}

function hasStructuredRepeaterItems(field: CustomFieldDef): boolean {
	const options = field.options;
	if (!options || Array.isArray(options)) return false;
	const itemFields = (options as { item_fields?: unknown }).item_fields;
	return Array.isArray(itemFields) && itemFields.length > 0;
}

/** A plain repeater sourced from tags is a canonical content-tag editor (§06). */
export function isTagSourcedRepeater(field: CustomFieldDef): boolean {
	return (
		field.field_type === 'repeater' &&
		customFieldOptionSource(field) === 'tags' &&
		!hasStructuredRepeaterItems(field)
	);
}

/** First tag-sourced plain repeater in the active field groups. §06 assigns at
 *  most one per content type; if misconfigured, the first is authoritative. */
export function firstTagSourcedRepeaterKey(groups: CustomFieldGroup[]): string | null {
	for (const group of groups) {
		for (const field of group.fields ?? []) {
			if (isTagSourcedRepeater(field)) return field.key;
		}
	}
	return null;
}

export function stringArrayValue(value: unknown): string[] {
	return Array.isArray(value)
		? value.filter((item): item is string => typeof item === 'string' && item.trim() !== '')
		: [];
}

export function uniqueStrings(values: string[]): string[] {
	return [...new Set(values)];
}

export function tagSlugify(value: string): string {
	return value
		.toLowerCase()
		.trim()
		.replace(/[^a-z0-9-]+/g, '-')
		.replace(/-{2,}/g, '-')
		.replace(/^-+|-+$/g, '');
}
