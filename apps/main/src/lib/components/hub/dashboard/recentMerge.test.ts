import { describe, it, expect } from 'vitest';
import { mergeRecentByRecency } from './dashboardLoaders.server';

// §50 2026-12-30 amendment — the overview recent panel merges publication
// states so work in progress is resumable from the dashboard.
describe('mergeRecentByRecency', () => {
	it('merges lists recency-ordered by updated_at over created_at', () => {
		const merged = mergeRecentByRecency(
			5,
			[{ id: 'pub-old', updated_at: '2026-12-01T00:00:00Z' }],
			[{ id: 'draft-new', updated_at: '2026-12-29T00:00:00Z' }],
			[{ id: 'sched-mid', updated_at: '2026-12-15T00:00:00Z' }]
		);
		expect(merged.map((i) => i.id)).toEqual(['draft-new', 'sched-mid', 'pub-old']);
	});

	it('falls back to created_at when updated_at is absent', () => {
		const merged = mergeRecentByRecency(
			5,
			[{ id: 'a', created_at: '2026-12-10T00:00:00Z' }],
			[{ id: 'b', created_at: '2026-12-20T00:00:00Z' }]
		);
		expect(merged.map((i) => i.id)).toEqual(['b', 'a']);
	});

	it('updated_at wins over a newer created_at', () => {
		const merged = mergeRecentByRecency(
			5,
			[{ id: 'edited-old-created', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-12-28T00:00:00Z' }],
			[{ id: 'fresh-created', created_at: '2026-12-20T00:00:00Z' }]
		);
		expect(merged[0].id).toBe('edited-old-created');
	});

	it('caps the merged list', () => {
		const many = Array.from({ length: 5 }, (_, i) => ({ id: `p${i}`, updated_at: `2026-12-0${i + 1}T00:00:00Z` }));
		const drafts = Array.from({ length: 5 }, (_, i) => ({ id: `d${i}`, updated_at: `2026-12-1${i}T00:00:00Z` }));
		const merged = mergeRecentByRecency(5, many, drafts, []);
		expect(merged).toHaveLength(5);
		expect(merged[0].id).toBe('d4');
	});

	it('treats missing timestamps as oldest rather than crashing', () => {
		const merged = mergeRecentByRecency(5, [{ id: 'no-ts' }], [{ id: 'ts', updated_at: '2026-12-01T00:00:00Z' }]);
		expect(merged.at(-1)?.id).toBe('no-ts');
	});
});
