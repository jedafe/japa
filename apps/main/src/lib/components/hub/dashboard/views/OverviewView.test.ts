import { describe, it, expect } from 'vitest';
import { render } from '@testing-library/svelte';
import OverviewView from './OverviewView.svelte';

// §50 2026-12-30 amendment — the overview recent panel merges publication
// states: non-published rows badge their status and link to the composer
// restore path rather than a public URL that does not exist.
const baseOverview = {
	analytics: null,
	wallet: null,
	unread: null,
	recommendations: null,
	recent: [] as unknown[]
};

function renderWith(recent: unknown[]) {
	return render(OverviewView, { data: { ...baseOverview, recent } });
}

describe('OverviewView recent panel', () => {
	it('links drafts to the composer restore path, not a public URL', () => {
		const { container } = renderWith([
			{
				id: 'draft-1',
				title: 'My draft',
				slug: 'my-draft',
				content_type: 'blog_post',
				status: 'draft',
				created_at: '2026-12-29T10:00:00Z',
				updated_at: '2026-12-29T10:00:00Z'
			}
		]);
		const link = container.querySelector('a[href*="/studio/create"]');
		expect(link).toBeTruthy();
		expect(link?.getAttribute('href')).toBe('/studio/create?type=blog_post&draft=draft-1');
		expect(container.querySelector('a[href^="/blog/"]')).toBeNull();
	});

	it('badges non-published rows with their status', () => {
		const { container, getByText } = renderWith([
			{
				id: 'sched-1',
				title: 'Scheduled post',
				slug: 'sched',
				content_type: 'blog_post',
				status: 'scheduled',
				created_at: '2026-12-29T10:00:00Z'
			}
		]);
		expect(getByText('Scheduled')).toBeTruthy();
		expect(container.querySelector('a[href*="/studio/create"]')).toBeTruthy();
	});

	it('links published rows to their public URL without a badge', () => {
		const { container, queryByText } = renderWith([
			{
				id: 'pub-1',
				title: 'Published post',
				slug: 'published-post',
				content_type: 'blog_post',
				status: 'published',
				created_at: '2026-12-20T10:00:00Z'
			}
		]);
		const link = container.querySelector('a[href^="/blog/"]');
		expect(link).toBeTruthy();
		expect(link?.getAttribute('href')).toBe('/blog/published-post');
		expect(queryByText('Draft')).toBeNull();
	});
});
