import { remoteImageUrl } from '#lib/utils/remoteImage.js';
/**
 * wikiHub — pure helpers for the wiki hub/directory/topics surfaces
 * (§80 Hub UX). No component imports, no side effects — unit-tested in
 * wikiHub.test.ts so the fallback chains stay honest as the UI evolves.
 */

/** Input row shape for destination art resolution. */
export interface DestinationArtInput {
	headerUrl?: string | null;
	logoUrl?: string | null;
	geoCode?: string | null;
	level?: string | null;
}

export type DestinationArt =
	| { kind: 'photo'; url: string }
	| { kind: 'logo'; url: string }
	| { kind: 'flag'; geoCode: string }
	| { kind: 'globe' };

/** Levels whose geo_code resolves to a real flag — universities and custom
 *  spaces carry geo codes too, but a flag means nothing for them. */
const GEO_LEVELS = new Set(['country', 'state', 'city']);

/**
 * Card-art fallback chain (owner decision 4): cover photo when the space
 * has a header image; else centered logo on a tinted surface; else the
 * flag for geo levels; else a globe-icon tile. Empty strings count as
 * missing — the API serializes absent media as "".
 */
export function destinationArt(input: DestinationArtInput): DestinationArt {
	if (input.headerUrl) return { kind: 'photo', url: remoteImageUrl(input.headerUrl) };
	if (input.logoUrl) return { kind: 'logo', url: remoteImageUrl(input.logoUrl) };
	if (input.geoCode && input.level && GEO_LEVELS.has(input.level)) {
		return { kind: 'flag', geoCode: input.geoCode };
	}
	return { kind: 'globe' };
}

/** Topic row shape mirroring the GET /wiki/topics DTO. */
export interface WikiTopicRow {
	category: string;
	label: string;
	icon: string;
	page_count: number;
	space_count: number;
	guide_categories: string[];
}

/** Tile view-model consumed by CategoryTile on hub/topics surfaces. */
export interface TopicTileModel {
	href: string;
	name: string;
	icon: string;
	count: number;
	subtitle: string;
}

/**
 * Topic rows → CategoryTile view models, with the synthetic Destinations
 * tile prepended — navigation, not data: its count is the sum of topic
 * page_counts and its href is the directory. Topics with empty labels
 * fall back to the humanized token (backend falls back the same way;
 * belt-and-braces for stale caches).
 */
export function topicTileModels(topics: WikiTopicRow[]): TopicTileModel[] {
	const total = topics.reduce((sum, t) => sum + t.page_count, 0);
	const tiles: TopicTileModel[] = [
		{ href: '/wiki/destinations', name: 'Destinations', icon: 'globe', count: total, subtitle: '' }
	];
	for (const t of topics) {
		tiles.push({
			href: `/wiki/topics/${t.category}`,
			name: t.label || humanizeToken(t.category),
			icon: t.icon,
			count: t.page_count,
			subtitle: ''
		});
	}
	return tiles;
}

/**
 * Shared home for the token humanizer previously duplicated across
 * ContentArticlePage, ContentGridCard, the guides page, and wiki guides.
 * Call sites migrate opportunistically — no big-bang refactor.
 */
export function humanizeToken(token: string): string {
	return token
		.split('_')
		.filter(Boolean)
		.map((w) => w.charAt(0).toUpperCase() + w.slice(1))
		.join(' ');
}

/** Guide row shape for meta-line formatting — structural, matches the
 *  content list payload's relevant fields. */
export interface GuideMetaInput {
	guide_category?: string | null;
	category_label?: string | null;
	read_time_minutes?: number | null;
	updated_at?: string | null;
	published_at?: string | null;
}

/**
 * `Category label · N min · Updated {date}` meta line for guide rows.
 * updated_at wins over published_at; a missing date omits the segment
 * rather than printing "Invalid Date"; read-time appears only when the
 * payload carries one. Locale date formatting, NOT RelativeTime — SSR
 * rows must match hydration byte-for-byte.
 */
export function formatGuideMeta(guide: GuideMetaInput, locale = 'en'): string {
	const parts: string[] = [];
	const category = guide.category_label || (guide.guide_category ? humanizeToken(guide.guide_category) : '');
	if (category) parts.push(category);
	if (guide.read_time_minutes && guide.read_time_minutes > 0) parts.push(`${guide.read_time_minutes} min`);
	const rawDate = guide.updated_at ?? guide.published_at;
	if (rawDate) {
		const date = new Date(rawDate);
		if (!Number.isNaN(date.getTime())) {
			parts.push(
				`Updated ${date.toLocaleDateString(locale, { year: 'numeric', month: 'short', day: 'numeric' })}`
			);
		}
	}
	return parts.join(' · ');
}

/**
 * Space level → /compare workspace type for the "Compare with other
 * countries ›" cross-link on destination indexes. Null when the level
 * has no compare workspace — the link hides.
 */
export function compareTypeForLevel(level: string): string | null {
	switch (level) {
		case 'country':
			return 'countries';
		case 'state':
			return 'states';
		case 'city':
			return 'cities';
		case 'university':
			return 'universities';
		default:
			return null;
	}
}
