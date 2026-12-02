import { render } from '@testing-library/svelte';
import { it, expect } from 'vitest';
import CreateGuidePanel from './CreateGuidePanel.svelte';

const baseProps = {
	series: [],
	seriesId: null,
	spaces: [],
	spaceIds: [],
	tags: [],
	coverMediaId: null,
	coverPreviewUrl: null,
	onseries: () => {},
	onseriesfocus: () => {},
	onspace: () => {},
	onspacefocus: () => {},
	ontags: () => {},
	ontagsfocus: () => {},
	oncoveruploaded: () => {},
	oncoverremove: () => {},
	onedit: () => {}
};

it('shows series help when the series field is focused', () => {
	const { getByText } = render(CreateGuidePanel, { props: { ...baseProps, focusedField: 'series' } });
	expect(getByText(/series group related posts/i)).toBeTruthy();
});

it('shows default help when no field is focused', () => {
	const { getByText } = render(CreateGuidePanel, { props: { ...baseProps, focusedField: null } });
	expect(getByText(/welcome/i)).toBeTruthy();
});

it('shows space help when the space field is focused', () => {
	const { getByText } = render(CreateGuidePanel, { props: { ...baseProps, focusedField: 'space' } });
	expect(getByText(/pick the space where your post belongs/i)).toBeTruthy();
});

it('hides the generic tag input when a content type owns the canonical tag field', () => {
	const { container } = render(CreateGuidePanel, { props: { ...baseProps, focusedField: null, hideTags: true } });
	const labels = [...container.querySelectorAll('.footer-label')].map((el) => el.textContent);
	expect(labels).not.toContain('Tags');
});

it('shows the generic tag input for content types without a canonical tag field', () => {
	const { container } = render(CreateGuidePanel, { props: { ...baseProps, focusedField: null } });
	const labels = [...container.querySelectorAll('.footer-label')].map((el) => el.textContent);
	expect(labels).toContain('Tags');
});
