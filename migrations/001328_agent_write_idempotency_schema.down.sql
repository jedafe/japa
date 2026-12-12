-- 001328_agent_write_idempotency_schema.down.sql
-- Remove the injected client_operation_id declaration from write-classified
-- tool schemas. Runtime behavior is unchanged either way — the executor
-- reads the key from raw arguments regardless of schema declaration.

BEGIN;

UPDATE ai_tools
SET config = config #- '{parameters,properties,client_operation_id}',
    updated_at = now()
WHERE NOT COALESCE(
        (config->'mcp_annotations'->>'read_only_hint')::boolean,
        NOT COALESCE((config->>'writes_user_data')::boolean, false)
      )
  AND config->'parameters'->'properties' ? 'client_operation_id';

COMMIT;
