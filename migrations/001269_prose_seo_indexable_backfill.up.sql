-- Backfill seo_indexable on prose content rows to the §43 derived value:
-- published status + public visibility + body word count past the per-type
-- floor (seo.sitemap.{type}_min_words, fallback content_min_words).
--
-- Rows published before the derivation shipped — especially rows born
-- scheduled and later flipped live by the raw scheduled-publish path — can
-- carry a stale flag in either direction. Rows already correct are skipped,
-- and field_values._seo_indexable_manual=true rows are left untouched: an
-- explicit editorial override owns the flag.
--
-- updated_at is intentionally untouched — a flag repair must not
-- masquerade as a content edit (sitemap lastmod, updated_at-ordered
-- feeds). Comparisons are excluded because migration 001169 backfilled
-- their separate depth-aware derivation; discussions/forum threads use the
-- engagement gate, and media/structured types keep the editorial toggle.

DO $$
DECLARE
  v_content_floor int;
  v_blog_floor    int;
  v_story_floor   int;
  v_list_floor    int;
  v_guide_floor   int;
  v_updated       int;
BEGIN
  SELECT (value #>> '{}')::int INTO v_content_floor FROM public.system_settings WHERE key = 'seo.sitemap.content_min_words';
  SELECT (value #>> '{}')::int INTO v_blog_floor    FROM public.system_settings WHERE key = 'seo.sitemap.blog_min_words';
  SELECT (value #>> '{}')::int INTO v_story_floor   FROM public.system_settings WHERE key = 'seo.sitemap.story_min_words';
  SELECT (value #>> '{}')::int INTO v_list_floor    FROM public.system_settings WHERE key = 'seo.sitemap.list_min_words';
  SELECT (value #>> '{}')::int INTO v_guide_floor   FROM public.system_settings WHERE key = 'seo.sitemap.guide_min_words';

  -- Same fallback chain as the runtime derivation when a setting is absent
  -- or non-positive. A present per-type setting uses its own floor; prose
  -- types without a key use the generic content floor.
  v_content_floor := CASE WHEN v_content_floor IS NULL OR v_content_floor <= 0 THEN 100 ELSE v_content_floor END;
  v_blog_floor    := CASE WHEN v_blog_floor    IS NULL OR v_blog_floor    <= 0 THEN 300 ELSE v_blog_floor END;
  v_story_floor   := CASE WHEN v_story_floor   IS NULL OR v_story_floor   <= 0 THEN 300 ELSE v_story_floor END;
  v_list_floor    := CASE WHEN v_list_floor    IS NULL OR v_list_floor    <= 0 THEN 250 ELSE v_list_floor END;
  v_guide_floor   := CASE WHEN v_guide_floor   IS NULL OR v_guide_floor   <= 0 THEN 500 ELSE v_guide_floor END;

  UPDATE public.contents c
     SET seo_indexable = d.indexable
    FROM (
      SELECT c2.id,
             c2.status = 'published'
               AND c2.visibility = 'public'
               AND COALESCE(array_length(regexp_split_to_array(
                     nullif(regexp_replace(c2.body, '^\s+|\s+$', '', 'g'), ''),
                     '\s+'
                   ), 1), 0) >= CASE c2.content_type
                     WHEN 'blog_post' THEN v_blog_floor
                     WHEN 'story'     THEN v_story_floor
                     WHEN 'list'      THEN v_list_floor
                     WHEN 'guide'     THEN v_guide_floor
                     ELSE v_content_floor
                   END
             AS indexable
        FROM public.contents c2
       WHERE c2.deleted_at IS NULL
         AND c2.content_type NOT IN (
           'discussion', 'forum_thread', 'comparison',
           'video', 'job_listing', 'event', 'service_listing', 'achievement', 'roadmap'
         )
         AND NOT COALESCE(c2.field_values -> '_seo_indexable_manual' = 'true'::jsonb, false)
    ) d
   WHERE c.id = d.id
     AND c.seo_indexable IS DISTINCT FROM d.indexable;

  GET DIAGNOSTICS v_updated = ROW_COUNT;
  RAISE NOTICE 'prose seo_indexable backfill: % row(s) corrected (content %, blog %, story %, list %, guide %)',
    v_updated, v_content_floor, v_blog_floor, v_story_floor, v_list_floor, v_guide_floor;
END $$;
