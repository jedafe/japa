// Ref: japaconnect-engineering/sections/80-destination-wiki.md
// (Destination Guide Library Blend — geo detection)

export type WikiScope = 'geo' | 'university' | 'attraction' | 'other';

/** Resolves the wiki scope for scoping-sensitive chrome (the system Guides
 * tab, university/attraction rendering). Geo detection is positive and
 * authoritative per §80: only the space's own level (country/state/city)
 * qualifies — never the space-type slug, which drifts from levels (a
 * country-typed custom-level community space is not a geo destination).
 * Fail-soft inputs (missing space detail) therefore hide geo-only chrome
 * instead of showing it. University/attraction keep the categories-endpoint
 * scope as a signal source because attraction spaces carry no distinct
 * level. */
export function resolveWikiScope(
	spaceLevel: string | null | undefined,
	categoryScope: string | null | undefined
): WikiScope {
	if (spaceLevel === 'country' || spaceLevel === 'state' || spaceLevel === 'city') {
		return 'geo';
	}
	if (spaceLevel === 'university' || categoryScope === 'university') {
		return 'university';
	}
	if (categoryScope === 'attraction') {
		return 'attraction';
	}
	return 'other';
}
