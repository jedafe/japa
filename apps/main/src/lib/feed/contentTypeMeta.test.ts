import { describe, expect, it } from 'vitest';
import { contentTypeMeta } from './contentTypeMeta';

describe('contentTypeMeta', () => {
	it('gives reviews a distinct feed identity', () => {
		const meta = contentTypeMeta('review');
		expect(meta.readKey).toBe('feed.read_review');
		expect(meta.readFallback).toBe('Read review');
		expect(meta.accentVar).toBe('--color-content-news');
	});

	it('falls back to the generic post identity for unknown types', () => {
		expect(contentTypeMeta('unknown_type').readKey).toBe('feed.read_post');
	});
});
