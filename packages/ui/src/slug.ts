const latinASCII: Record<string, string> = {
	'ı': 'i',
	'đ': 'd',
	'ø': 'o',
	'ð': 'd',
	'þ': 'th',
	'ł': 'l',
	'æ': 'ae',
	'œ': 'oe',
	'ß': 'ss',
	'ŋ': 'n',
	'ħ': 'h',
	'ə': 'e',
	'ș': 's',
	'ț': 't',
	'ŭ': 'u'
};
const latinASCIIRe = new RegExp(`[${Object.keys(latinASCII).join('')}]`, 'g');

function foldLatinASCII(value: string): string {
	return value.replace(latinASCIIRe, (ch) => latinASCII[ch] ?? ch);
}

/** Derive a canonical public URL slug from a human title. Pure; safe to call on every keystroke. */
export function suggestSlug(title: string): string {
	const base = foldLatinASCII(title.toLowerCase())
		.replace(/['’‘`]/g, '') // elide apostrophes inside words
		.normalize('NFD')
		.replace(/\p{M}/gu, '') // fold accented Latin letters to their base form
		.replace(/[^a-z0-9]+/g, '-') // any run of non-alphanumerics → single hyphen
		.replace(/^-+|-+$/g, ''); // trim leading/trailing hyphens
	if (base.length <= 80) return base;
	return base.slice(0, 80).replace(/-+$/g, '');
}

/**
 * Normalize text while a user is typing into a slug field. Unlike suggestSlug
 * this preserves a trailing separator so `foo-bar` can be typed one keystroke
 * at a time; the backend still canonicalizes/trims it before persistence.
 */
export function normalizeSlugInput(value: string): string {
	return foldLatinASCII(value.toLowerCase())
		.replace(/['’‘`]/g, '')
		.normalize('NFD')
		.replace(/\p{M}/gu, '')
		.replace(/[^a-z0-9-]+/g, '-')
		.replace(/-{2,}/g, '-')
		.replace(/^-+/g, '')
		.slice(0, 80);
}

export function normalizeUsernameInput(value: string, maxLength = 30): string {
	return foldLatinASCII(value.toLowerCase())
		.normalize('NFD')
		.replace(/\p{M}/gu, '')
		.replace(/[^a-z0-9_-]+/g, '-')
		.replace(/-{2,}/g, '-')
		.replace(/^-+/g, '')
		.slice(0, maxLength);
}
