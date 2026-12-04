import type { FeedItem } from '#lib/types/index.js';
import type { GuideListItem } from '#lib/types/content.js';

/** Convert a guide list row to the feed-card shape shared by /guides and
 * destination wiki guide libraries. */
export function guideToFeedItem(g: GuideListItem): FeedItem {
	return {
		id: g.id,
		title: g.title,
		slug: g.slug,
		content_type: 'guide',
		author_id: g.author_id ?? '',
		author_name: g.author_display_name ?? g.author_username ?? '',
		author_username: g.author_username,
		author_avatar_url: g.author_avatar_url,
		author_verified: g.author_verified,
		author_verification_type: g.author_verification_type,
		space_id: g.space_id,
		space_name: g.space_name,
		excerpt: g.purpose ?? undefined,
		created_at: g.created_at,
		published_at: g.published_at ?? undefined,
		view_count: g.view_count,
		comment_count: g.comment_count,
		reaction_count: g.reaction_count,
		bookmark_count: g.bookmark_count,
		vote_score: g.vote_score ?? g.reaction_count ?? 0,
		reading_time_minutes: g.read_time_minutes,
		cover_image_url: g.featured_image_url ?? g.header_image_url ?? null,
		guide_category: g.guide_category,
		journey_stage: g.journey_stage,
		visa_route: g.visa_route,
		source_country: g.source_country,
		target_country: g.target_country,
		tags: g.tags
	};
}
