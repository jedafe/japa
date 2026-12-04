-- Partial unique index: at most one live stub guide per tool. The
-- content_hash collapse already dedups concurrent mints in practice;
-- this makes the guarantee structural.
BEGIN;
CREATE UNIQUE INDEX IF NOT EXISTS idx_contents_tool_stub_guide_unique
  ON contents ((field_values->>'tool_slug'))
  WHERE content_type = 'guide'
    AND field_values->>'tool_slug' IS NOT NULL
    AND deleted_at IS NULL;
COMMIT;
