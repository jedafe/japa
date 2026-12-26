BEGIN;

DELETE FROM ai_tools WHERE name IN ('content.compose', 'content.recompose');

COMMIT;
