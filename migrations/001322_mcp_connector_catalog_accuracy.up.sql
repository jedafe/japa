-- 001322_mcp_connector_catalog_accuracy.up.sql
-- Explicit MCP annotations for post-001259 catalog additions plus a
-- self-describing crs.calculate schema (§119 v1.7 / §107).

BEGIN;

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name = 'academy.modules.list';

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name = 'academy.modules.create';

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":false,"destructive_hint":false,"idempotent_hint":false,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name = 'wiki.generate_draft';

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.preflight';

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":true,"destructive_hint":false,"idempotent_hint":true,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name = 'publishing.verify';

UPDATE ai_tools
SET config = jsonb_set(config, '{mcp_annotations}', '{"read_only_hint":false,"destructive_hint":true,"idempotent_hint":true,"open_world_hint":false}'::jsonb, true),
    updated_at = now()
WHERE name IN ('academy.modules.update', 'academy.modules.reorder', 'academy.modules.delete');

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters}', '{"type":"object","description":"CRS profile \u2014 same JSON contract as POST /crs/calculate","properties":{"marital_status":{"type":"string","enum":["single","married"]},"age":{"type":"integer","minimum":0,"maximum":120},"education":{"type":"string","enum":["none","secondary","one_year_post","two_year_post","bachelors","two_or_more","masters","professional","phd"]},"first_language":{"type":"string","enum":["english","french"],"description":"Official language in which clb_first was taken"},"clb_first":{"type":"object","properties":{"listening":{"type":"integer","minimum":0,"maximum":10},"reading":{"type":"integer","minimum":0,"maximum":10},"writing":{"type":"integer","minimum":0,"maximum":10},"speaking":{"type":"integer","minimum":0,"maximum":10}},"required":["listening","reading","writing","speaking"],"additionalProperties":false},"clb_second":{"type":"object","properties":{"listening":{"type":"integer","minimum":0,"maximum":10},"reading":{"type":"integer","minimum":0,"maximum":10},"writing":{"type":"integer","minimum":0,"maximum":10},"speaking":{"type":"integer","minimum":0,"maximum":10}},"required":["listening","reading","writing","speaking"],"additionalProperties":false},"french_clb":{"type":"object","properties":{"listening":{"type":"integer","minimum":0,"maximum":10},"reading":{"type":"integer","minimum":0,"maximum":10},"writing":{"type":"integer","minimum":0,"maximum":10},"speaking":{"type":"integer","minimum":0,"maximum":10}},"required":["listening","reading","writing","speaking"],"additionalProperties":false},"canadian_experience_years":{"type":"integer","minimum":0,"maximum":60},"foreign_experience_years":{"type":"integer","minimum":0,"maximum":60},"certificate_of_qualification":{"type":"boolean"},"spouse":{"type":"object","properties":{"education":{"type":"string","enum":["none","secondary","one_year_post","two_year_post","bachelors","two_or_more","masters","professional","phd"]},"clb_first":{"type":"object","properties":{"listening":{"type":"integer","minimum":0,"maximum":10},"reading":{"type":"integer","minimum":0,"maximum":10},"writing":{"type":"integer","minimum":0,"maximum":10},"speaking":{"type":"integer","minimum":0,"maximum":10}},"required":["listening","reading","writing","speaking"],"additionalProperties":false},"canadian_experience_years":{"type":"integer","minimum":0,"maximum":60}},"required":["education","clb_first","canadian_experience_years"],"additionalProperties":false,"description":"Required when marital_status is married"},"provincial_nomination":{"type":"boolean"},"job_offer":{"type":"boolean"},"sibling_in_canada":{"type":"boolean"},"canadian_education":{"type":"string","enum":["none","one_or_two_years","three_plus_years"]},"ruleset_version":{"type":"string","description":"Optional ruleset version label; defaults to the active ruleset"}},"required":["marital_status","age","education","clb_first","canadian_experience_years","foreign_experience_years","canadian_education","certificate_of_qualification","provincial_nomination","job_offer","sibling_in_canada"],"additionalProperties":true}'::jsonb, true),
    updated_at = now()
WHERE name = 'crs.calculate';

UPDATE ai_tools
SET config = jsonb_set(config, '{parameters,properties,payload,description}', '"Page fields: space_id, slug, title, category. Body content is not accepted here; use wiki_page.submit_revision for content changes."'::jsonb, true),
    updated_at = now()
WHERE name = 'wiki_page.create';

COMMIT;
