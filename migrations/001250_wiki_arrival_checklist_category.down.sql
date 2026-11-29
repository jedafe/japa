-- 001250_wiki_arrival_checklist_category.down.sql
-- Removes the seeded stub pages, the category template row, the group
-- assignment, and the field group. Only stub pages whose content was never
-- community-edited are removed — a page with revisions is community content
-- and survives the rollback (Rule 11 spirit: no silent content destruction).

BEGIN;

DELETE FROM wiki_pages p
USING space_types st, spaces s
WHERE p.space_id = s.id
  AND s.space_type_id = st.id
  AND st.slug = 'country'
  AND p.slug = 'arrival-checklist'
  AND NOT EXISTS (
      SELECT 1 FROM wiki_revisions r WHERE r.wiki_page_id = p.id
  );

DELETE FROM wiki_type_categories c
USING space_types st
WHERE c.space_type_id = st.id
  AND st.slug = 'country'
  AND c.slug = 'arrival-checklist';

DELETE FROM custom_field_group_assignments a
USING custom_field_groups g
WHERE a.group_id = g.id
  AND g.slug = 'wiki_country_settling_in'
  AND a.entity_class = 'space_type:country';

DELETE FROM custom_field_groups WHERE slug = 'wiki_country_settling_in';

COMMIT;
