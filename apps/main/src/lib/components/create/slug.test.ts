import { describe, it, expect } from 'vitest';
import { normalizeSlugInput, suggestSlug } from './slug';

describe('suggestSlug', () => {
	it('lowercases and hyphenates', () => {
		expect(suggestSlug('Hello World')).toBe('hello-world');
	});
	it('strips punctuation and collapses separators', () => {
		expect(suggestSlug('  Study in the UK: A Guide!! ')).toBe('study-in-the-uk-a-guide');
	});
	it('keeps digits and drops diacritics-adjacent symbols', () => {
		expect(suggestSlug('Top 10 — Universities')).toBe('top-10-universities');
	});
	it('folds accented Latin letters to ASCII', () => {
		expect(suggestSlug("Côte d'Ivoire")).toBe('cote-divoire');
		expect(suggestSlug('Sant Julià de Lòria')).toBe('sant-julia-de-loria');
		expect(suggestSlug('Łódź Sønderho Ærø')).toBe('lodz-sonderho-aero');
		expect(suggestSlug('Balıkesir ß')).toBe('balikesir-ss');
		expect(suggestSlug('a\u20dd b')).toBe('a-b');
	});
	it('returns empty string for empty/symbol-only input', () => {
		expect(suggestSlug('   ')).toBe('');
		expect(suggestSlug('!!!')).toBe('');
	});
	it('truncates to 80 chars without a trailing hyphen', () => {
		const long = 'a'.repeat(100);
		const out = suggestSlug(long);
		expect(out.length).toBeLessThanOrEqual(80);
		expect(out.endsWith('-')).toBe(false);
	});

	describe('normalizeSlugInput', () => {
		it('normalizes case and punctuation without eating a trailing separator while typing', () => {
			expect(normalizeSlugInput('My Slug-')).toBe('my-slug-');
			expect(normalizeSlugInput('My Slug-b')).toBe('my-slug-b');
			expect(normalizeSlugInput('  Côte — test')).toBe('cote-test');
		});
	});

});
