import { describe, expect, it, vi } from 'vitest';

vi.mock('$app/env', () => ({ dev: false }));
vi.mock('$app/env/private', () => ({
	PRIVATE_COOKIE_SECURE: 'true',
	PRIVATE_API_BASE_URL: 'http://internal-api:8080',
	PRIVATE_API_PUBLIC_ORIGIN: 'https://api.example.com'
}));
vi.mock('$app/env/public', () => ({
	PUBLIC_JC_API_URL: 'https://api.example.com/api/v1',
	PUBLIC_JC_COOKIE_PREFIX: 'jc'
}));

const { sanitizePostLoginTarget } = await import('./auth');

describe('sanitizePostLoginTarget', () => {
	it('allows relative site paths and exact issuer-origin URLs', () => {
		expect(sanitizePostLoginTarget('/feed?x=1')).toBe('/feed?x=1');
		expect(sanitizePostLoginTarget('https://api.example.com/oauth/authorize?x=1')).toBe(
			'https://api.example.com/oauth/authorize?x=1'
		);
	});

	it('rejects foreign, protocol-relative, backslash, and non-http targets', () => {
		for (const target of [
			'https://evil.example.com/',
			'//evil.example.com/',
			'/\\evil.example.com',
			'javascript:alert(1)',
			'data:text/html,x'
		]) {
			expect(sanitizePostLoginTarget(target)).toBe('/');
		}
	});

	it('rejects userinfo even when URL parsing normalizes empty userinfo away', () => {
		for (const target of [
			'https://user@api.example.com/oauth/authorize',
			'https://user:pass@api.example.com/oauth/authorize',
			'https://:pass@api.example.com/oauth/authorize',
			'https://@api.example.com/oauth/authorize'
		]) {
			expect(sanitizePostLoginTarget(target)).toBe('/');
		}
	});
});
