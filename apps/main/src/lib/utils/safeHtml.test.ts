import { describe, expect, it } from 'vitest';
import { safeHttpUrl } from './safeHtml.js';

describe('safeHttpUrl', () => {
	it('allows only external http(s) URLs', () => {
		expect(safeHttpUrl('https://example.com/story')).toBe('https://example.com/story');
		expect(safeHttpUrl('http://example.com/story')).toBe('http://example.com/story');
	});

	it('rejects dangerous schemes and non-external forms', () => {
		for (const raw of [
			'javascript:alert(1)',
			'data:text/html,x',
			'mailto:test@example.com',
			'/relative/path',
			'//example.com/protocol-relative',
			'notaurl',
			''
		]) {
			expect(safeHttpUrl(raw)).toBe('');
		}
	});
});
