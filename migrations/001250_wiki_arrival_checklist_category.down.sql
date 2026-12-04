-- 001250_wiki_arrival_checklist_category.down.sql
-- Removes only never-edited backfilled stub pages. A page with revisions is
-- community content and survives the rollback (same guard as the original).

BEGIN;

DELETE FROM wiki_pages p
USING space_types st, spaces s
WHERE p.space_id = s.id
  AND s.space_type_id = st.id
  AND st.slug = 'country'
  AND p.slug = 'settling-in'
  AND p.created_by IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM wiki_revisions r WHERE r.wiki_page_id = p.id
  );

COMMIT;
