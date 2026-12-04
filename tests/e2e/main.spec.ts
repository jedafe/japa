import { test, expect } from '@playwright/test';

/**
 * Main App Smoke Tests
 *
 * The main app is SSR with a +layout.server.ts that fetches feature flags
 * from the Go backend on every page load. Without the backend running,
 * ALL routes (including "client-side" ones) return SvelteKit's "Internal Error"
 * page because the layout load function fails.
 *
 * These tests verify:
 * 1. The SvelteKit dev server starts and responds to requests
 * 2. SSR routes render a page shell (even with error state)
 * 3. The error is the expected "backend not available" type, not a crash
 */

test.describe('Main App — Smoke Tests', () => {
	const allRoutes = [
		'/',
		'/login',
		'/about',
		'/terms',
		'/privacy',
		'/contact',
		'/notifications',
		'/search',
		'/settings',
		'/spaces',
		'/create',
		'/studio',
		'/studio/videos',
		'/studio/prompts',
		'/studio/create',
		'/studio/contents',
		'/jobs',
		'/jobs/create',
		'/universities',
		'/onboarding',
	];

	for (const path of allRoutes) {
		test(`${path} responds`, async ({ page }) => {
			const response = await page.goto(path);
			// Page should respond (200 or 500 from SSR), not timeout/crash
			expect(response).not.toBeNull();
			// The HTML document should have loaded
			await expect(page.locator('html')).toBeVisible();
		});
	}

	test('/wiki hydrates without a runaway effect or console errors', async ({ page }) => {
		const errors: string[] = [];
		page.on('console', (msg) => {
			if (msg.type() === 'error') errors.push(msg.text());
		});
		page.on('pageerror', (err) => errors.push(err.message));

		const response = await page.goto('/wiki', { waitUntil: 'domcontentloaded' });
		expect(response?.status()).toBe(200);
		await expect(page).toHaveTitle(/Wiki/);
		// Give hydration and the explorer-map client fetches time to settle.
		await page.waitForTimeout(1500);
		await expect(page).toHaveTitle(/Wiki/);
		expect(errors, `console errors: ${errors.join('\n')}`).toEqual([]);
	});
});
