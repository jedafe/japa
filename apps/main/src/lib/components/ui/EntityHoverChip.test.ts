import { describe, it, expect, vi } from 'vitest';
import { render, fireEvent } from '@testing-library/svelte';
import EntityHoverChip from './EntityHoverChip.svelte';
import { goto } from '$app/navigation';

vi.mock('$app/state', () => ({
	page: {
		url: new URL('http://localhost/'),
		data: { isAuthed: false }
	}
}));

vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

// Regression coverage for the mobile plain-anchor path. Two defects are
// pinned here:
//
// 1. safeHttpUrl returns '' (not undefined) for missing input, and '' is
//    not nullish — `extHref ?? href` collapsed to '' for every chip
//    without an external URL, rendering dead href="" anchors sitewide on
//    touch devices (where the chip never upgrades to the hover card).
// 2. The plain anchor's bare stopPropagation hid clicks from SvelteKit's
//    container-level router interception, turning every chip tap into a
//    full page reload instead of client-side navigation.
//
// The vitest matchMedia polyfill never matches, so the hover-card upgrade
// never fires and every render exercises the plain-anchor branch — the
// same branch touch devices always get.
describe('EntityHoverChip plain-anchor path', () => {
	it('renders the internal user href when no externalHref is set', () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			slug: 'admin',
			name: 'Admin'
		});
		const anchor = container.querySelector('a');
		expect(anchor).toBeTruthy();
		expect(anchor?.getAttribute('href')).toBe('/u/admin');
	});

	it('renders type-correct hrefs for space, organization, and source', () => {
		for (const [type, slug, expected] of [
			['space', 'nigeria', '/spaces/nigeria'],
			['organization', 'acme', '/org/acme'],
			['source', 'bbc', '/sources/bbc']
		] as const) {
			const { container, unmount } = render(EntityHoverChip, {
				type,
				id: 'x1',
				slug,
				name: 'X'
			});
			expect(container.querySelector('a')?.getAttribute('href')).toBe(expected);
			unmount();
		}
	});

	it('prefers a valid externalHref over the internal href', () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			slug: 'admin',
			name: 'Admin',
			externalHref: 'https://example.com/profile'
		});
		const anchor = container.querySelector('a');
		expect(anchor?.getAttribute('href')).toBe('https://example.com/profile');
		expect(anchor?.getAttribute('target')).toBe('_blank');
	});

	it('falls back to the internal href when externalHref is unsafe', () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			slug: 'admin',
			name: 'Admin',
			externalHref: 'javascript:alert(1)'
		});
		expect(container.querySelector('a')?.getAttribute('href')).toBe('/u/admin');
	});

	it('navigates client-side on click instead of full-page reload', async () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			slug: 'admin',
			name: 'Admin'
		});
		const anchor = container.querySelector('a')!;
		const event = new MouseEvent('click', { bubbles: true, cancelable: true });
		await fireEvent(anchor, event);
		expect(goto).toHaveBeenCalledWith('/u/admin');
		// preventDefault must have run — otherwise the browser would also
		// follow the href natively on top of the SPA navigation.
		expect(event.defaultPrevented).toBe(true);
	});

	it('does not intercept modified clicks (open-in-new-tab gestures)', async () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			slug: 'admin',
			name: 'Admin'
		});
		const anchor = container.querySelector('a')!;
		vi.mocked(goto).mockClear();
		const event = new MouseEvent('click', { bubbles: true, cancelable: true, ctrlKey: true });
		await fireEvent(anchor, event);
		expect(goto).not.toHaveBeenCalled();
		expect(event.defaultPrevented).toBe(false);
	});

	it('renders no anchor when the slug is missing', () => {
		const { container } = render(EntityHoverChip, {
			type: 'user',
			id: 'u1',
			name: 'Ghost'
		});
		expect(container.querySelector('a')).toBeNull();
	});
});
