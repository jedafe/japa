/**
 * Content article shape — matches the backend GetContentBySlugRow.
 * Used by /blog/[slug] and /content/[slug] routes.
 */
export interface ContentAttribution {
	id: string;
	name: string;
	slug: string;
	logo_url?: string | null;
	source_url: string;
	trust_level: number;
}

export interface ContentArticle {
	seo_indexable?: boolean;
	indexable?: boolean;
	id: string;
	title: string;
	slug: string;
	content_type: string;
	body: string;
	body_html: string;
	excerpt?: string;
	status: string;
	visibility: string;
	read_time_minutes: number;
	view_count: number;
	comment_count: number;
	share_count: number;
	reaction_count: number;
	/** Up/down vote score on the unified thread rail (/content/{id}/vote). */
	vote_score?: number;
	upvote_count?: number;
	downvote_count?: number;
	published_at: string;
	created_at: string;
	updated_at: string;
	author_id?: string;
	author_name?: string;
	author_username?: string;
	author_verified?: boolean;
	author_verification_type?: string | null;
	author_avatar_url?: string | null;
	/** §68 — true when the author is an AI persona with disclosure_mode = 'disclosed'. */
	author_ai_disclosed?: boolean;
	/** §68 — true when the viewer is the author or the recorded operator of a
	 *  delegated (persona-authored) post. Grants author-equivalent manage
	 *  affordances without exposing the operator id. */
	viewer_can_manage?: boolean;
	space_id?: string | null;
	space_name?: string | null;
	space_slug?: string | null;
	/** Category slug when content_type === 'guide' (§14 guide amendment). */
	guide_category?: string | null;
	/** Admin-configured category label resolved server-side (e.g. 'Visa Guide'). */
	guide_category_label?: string | null;
	/** Category-specific custom field values (decoded JSON object). */
	field_values?: Record<string, unknown> | null;
	/** Journey-aware recommendation metadata (§32). */
	journey_stage?: string | null;
	visa_route?: string | null;
	source_country?: string | null;
	target_country?: string | null;
	bookmark_count?: number;
	header_image_url?: string | null;
	featured_image_url?: string | null;
	/** §106 video — linked video_sources row ID (content_type === 'video').
	 *  The single page resolves it via GET /videos/{id} to render the embed. */
	video_source_id?: string | null;
	/** Roadmap shadow rows only: the linked roadmap_items slug. The public page
	 *  is /roadmap/{item.slug} — the "roadmap-{item.slug}" content slug can't
	 *  reconstruct it (collision suffixes), so the API resolves it server-side. */
	roadmap_item_slug?: string;
	tags?: string[];
	/** Source attribution for content promoted from the intelligence spine. */
	source?: ContentAttribution;
	// Series fields — optional, present when the article is part of a series.
	series_id?: string | null;
	series_title?: string | null;
	series_slug?: string | null;
	series_part?: number | null;
	series_total?: number | null;
	series_prev_slug?: string | null;
	series_next_slug?: string | null;
	/** /thread/{slug} embed context — present on `discussion` anchor rows
	 *  (thread_anchors: tool/wiki entity threads). */
	thread_anchor?: {
		entity_type: string;
		entity_key: string;
		entity_url: string;
		entity_title: string;
		entity_summary?: string | null;
	} | null;
	/** /thread/{slug} embed context — present on §49 linked-discussion rows
	 *  (the content this thread was started about). */
	thread_parent?: {
		slug: string;
		title: string;
		content_type: string;
		excerpt?: string | null;
		cover_image_url?: string | null;
		/** Canonical public URL resolved server-side (roadmap parents
		 *  can't be rebuilt from the content slug client-side). */
		url?: string;
	} | null;
}

/** A single part in a series (returned by /series/{id}/posts). */
export interface SeriesPost {
	content_id: string;
	position: number;
	title: string;
	slug: string;
	status: string;
	created_at: string;
	/** Series are cross-type (§14) — needed to link each part to its own
	 *  route family via contentHref(). */
	content_type?: string;
}

/**
 * Row shape of GET /content?type=guide (ListContentsByTypeRow) — used by the
 * /guides hub. Ref: §14 Public Read Path addendum.
 */
export interface GuideListItem {
	id: string;
	title: string;
	slug: string;
	content_type: string;
	author_id?: string | null;
	author_username?: string | null;
	author_display_name?: string | null;
	author_avatar_url?: string | null;
	author_verified?: boolean;
	author_verification_type?: string | null;
	space_id?: string | null;
	space_name?: string | null;
	guide_category?: string | null;
	journey_stage?: string | null;
	visa_route?: string | null;
	source_country?: string | null;
	target_country?: string | null;
	purpose?: string | null;
	read_time_minutes?: number;
	view_count?: number;
	comment_count?: number;
	share_count?: number;
	reaction_count?: number;
	bookmark_count?: number;
	vote_score?: number;
	published_at?: string | null;
	created_at: string;
	/** Serialized by ListContentsByTypeRow; used for list-card excerpts. */
	meta_description?: string | null;
	header_image_url?: string | null;
	featured_image_url?: string | null;
	/** Raw contents.body — TipTap JSON text for forum threads; used to derive
	 *  the card cover image when no explicit featured/header media exists. */
	body?: string;
	tags?: string[];
	/** §80 destination library — direct space assignment vs country metadata. */
	match_scope?: 'space' | 'descendant' | 'country';
	/** §80 curation — pinned in the REQUESTED space's library specifically
	 *  (space_pinned_posts). Do not conflate with `is_pinned` on other types:
	 *  that is the legacy global contents flag, whereas this is scoped to the
	 *  destination being browsed — a guide pinned in Toronto is not pinned in
	 *  Canada's library. */
	pinned?: boolean;
	/** §80 relevance matching — true when the row's guide_category is in the
	 *  boost set resolved from the requested wiki_category (exact slug or
	 *  wiki.guide_category_map alias). Ranking-only signal; rows that do not
	 *  match are never filtered out. */
	category_match?: boolean;
}

/** Lightweight organization badge used by the social post wrapper. */
export interface PostOrganization {
	id: string;
	name: string;
	slug: string;
	logo_url?: string | null;
}

/**
 * GET /post/{content_type}/{slug} — social wrapper detail row.
 * Mirrors ContentArticle but adds the normalized identity/reaction fields
 * needed by the daily feed card and the social post page. Ref: §23 daily card
 * amendment and docs/superpowers/specs/2026-09-10-daily-feed-style-and-social-post-page-design.md
 */
export interface PostDetail extends ContentArticle {
	status: string;
	visibility: string;
	is_pinned?: boolean;
	is_locked?: boolean;
	canonical_url?: string | null;
	meta_title?: string | null;
	meta_description?: string | null;
	og_image_url?: string | null;
	seo_indexable?: boolean;
	bookmark_count?: number;
	space_avatar_url?: string | null;
	organization?: PostOrganization | null;
	duration_secs?: number | null;
}

/**
 * GET /content/{id}/analytics — owner/admin content stats (Section 40).
 * Consumed by the content single page for the author only.
 */
export interface ContentAnalytics {
	daily_stats?: {
		day: string;
		views?: number;
		reactions?: number;
		comments?: number;
		shares?: number;
		unique_viewers?: number;
	}[];
	views?: number;
	reactions?: number;
	comments?: number;
	shares?: number;
	unique_viewers?: number;
}
