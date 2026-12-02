import { describe, it, expect, beforeEach, afterEach } from 'vitest';
import { render, fireEvent } from '@testing-library/svelte';
import InteractAsPicker from './InteractAsPicker.svelte';
import { actAsPersona } from '#lib/stores/actAsPersona.svelte.js';

const personas = [
	{
		id: 'persona-1',
		user_id: 'bot-user-1',
		name: 'Japa Bot',
		username: 'japabot',
		geo_space_name: 'Nigeria'
	}
];

describe('InteractAsPicker', () => {
	beforeEach(() => {
		actAsPersona.items = personas;
		actAsPersona.selected = null;
	});

	afterEach(() => {
		actAsPersona.items = [];
		actAsPersona.selected = null;
	});

	it('uses the shared autocomplete select rather than a native select', () => {
		const { getByRole, getByText, container } = render(InteractAsPicker);

		expect(getByText('Interact as')).toBeTruthy();
		expect(getByRole('combobox', { name: 'Interact as' })).toBeTruthy();
		expect(container.querySelector('select')).toBeNull();
	});

	it('selects a persona through the shared dropdown interaction', async () => {
		const { getByRole, findByRole } = render(InteractAsPicker);

		await fireEvent.focus(getByRole('combobox', { name: 'Interact as' }));
		await fireEvent.mouseDown(await findByRole('option', { name: /Japa Bot/ }));

		expect(actAsPersona.selected?.user_id).toBe('bot-user-1');
	});
});
