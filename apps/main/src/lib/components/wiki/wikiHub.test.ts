import { describe, it, expect } from 'vitest';
import { destinationArt, topicTileModels, humanizeToken } from './wikiHub.js';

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
