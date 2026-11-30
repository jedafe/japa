-- 001258_revoke_exposed_mcp_api_key.down.sql
-- Deliberately irreversible: rolling back this migration must not reactivate
-- a compromised credential. If a replacement key is required, mint and
-- distribute a new key through the normal API-key rotation flow instead.

SELECT 1;
