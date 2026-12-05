import { describe, it, expect } from 'vitest';
import { destinationArt, topicTileModels, humanizeToken, formatGuideMeta, compareTypeForLevel } from './wikiHub.js';

describe('destinationArt', () => {
	it('prefers the header photo over every fallback', () => {
		const art = destinationArt({ headerUrl: 'h', logoUrl: 'l', geoCode: 'CA', level: 'country' });
		expect(art).toEqual({ kind: 'photo', url: 'h' });
	});

	it('falls back to logo when no header photo exists', () => {
		expect(destinationArt({ logoUrl: 'l', level: 'university' })).toEqual({ kind: 'logo', url: 'l' });
	});

	it('falls back to flag for geo levels, globe last', () => {
		expect(destinationArt({ geoCode: 'CA', level: 'country' }).kind).toBe('flag');
		expect(destinationArt({ geoCode: 'NG', level: 'state' }).kind).toBe('flag');
		expect(destinationArt({}).kind).toBe('globe');
		expect(destinationArt({ geoCode: 'CA', level: 'university' }).kind).toBe('globe');
	});

	it('treats empty strings as missing', () => {
		expect(destinationArt({ headerUrl: '', logoUrl: '', geoCode: 'CA', level: 'country' }).kind).toBe('flag');
	});
});

describe('topicTileModels', () => {
	it('prepends the Destinations tile whose count is the page sum', () => {
		const tiles = topicTileModels([
			{ category: 'overview', label: 'Overview', icon: '', page_count: 3, space_count: 2, guide_categories: [] },
			{ category: 'cost_of_living', label: 'Cost of Living', icon: '', page_count: 4, space_count: 2, guide_categories: [] }
		]);
		expect(tiles[0].href).toBe('/wiki/destinations');
		expect(tiles[0].count).toBe(7);
		expect(tiles).toHaveLength(3);
	});

	it('topic tiles link to their detail pages and keep labels', () => {
		const tiles = topicTileModels([
			{ category: 'visas', label: 'Visas', icon: 'passport', page_count: 9, space_count: 5, guide_categories: [] }
		]);
		expect(tiles[1].href).toBe('/wiki/topics/visas');
		expect(tiles[1].name).toBe('Visas');
		expect(tiles[1].icon).toBe('passport');
	});

	it('humanizes missing labels', () => {
		const tiles = topicTileModels([
			{ category: 'cost_of_living', label: '', icon: '', page_count: 1, space_count: 1, guide_categories: [] }
		]);
		expect(tiles[1].name).toBe('Cost Of Living');
	});
});

describe('humanizeToken', () => {
	it('title-cases underscore tokens', () => {
		expect(humanizeToken('cost_of_living')).toBe('Cost Of Living');
		expect(humanizeToken('overview')).toBe('Overview');
		expect(humanizeToken('')).toBe('');
	});
});

describe('formatGuideMeta', () => {
	it('joins category, read time, and updated date with separators', () => {
		const meta = formatGuideMeta({
			guide_category: 'cost_of_living',
			read_time_minutes: 8,
			updated_at: '2026-01-15T10:00:00Z'
		});
		expect(meta).toContain('Cost Of Living');
		expect(meta).toContain('8 min');
		expect(meta).toContain('Updated');
		expect(meta.split(' · ').length).toBe(3);
	});

	it('prefers updated_at over published_at but falls back cleanly', () => {
		const updated = formatGuideMeta({ updated_at: '2026-02-01T00:00:00Z', published_at: '2025-01-01T00:00:00Z' });
		expect(updated).toContain('Feb');
		const fallback = formatGuideMeta({ published_at: '2025-06-15T00:00:00Z' });
		expect(fallback).toContain('Jun');
		expect(fallback).toContain('2025');
	});

	it('omits missing segments instead of printing Invalid Date', () => {
		expect(formatGuideMeta({})).toBe('');
		expect(formatGuideMeta({ updated_at: 'not-a-date' })).not.toContain('Invalid');
		expect(formatGuideMeta({ read_time_minutes: 5 })).toBe('5 min');
	});

	it('omits read time when zero or absent', () => {
		expect(formatGuideMeta({ read_time_minutes: 0 })).toBe('');
	});
});

describe('compareTypeForLevel', () => {
	it('maps geo levels to their compare workspace types', () => {
		expect(compareTypeForLevel('country')).toBe('countries');
		expect(compareTypeForLevel('state')).toBe('states');
		expect(compareTypeForLevel('city')).toBe('cities');
		expect(compareTypeForLevel('university')).toBe('universities');
	});

	it('returns null for unmapped levels', () => {
		expect(compareTypeForLevel('region')).toBeNull();
		expect(compareTypeForLevel('custom')).toBeNull();
		expect(compareTypeForLevel('')).toBeNull();
	});
});
