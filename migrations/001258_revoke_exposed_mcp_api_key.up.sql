-- 001258_revoke_exposed_mcp_api_key.up.sql
-- Emergency credential revocation. The plaintext key corresponding to this
-- SHA-256 hash was committed to the repository in .mcp.json and is active in
-- production. The hash is not a credential (authentication requires the
-- plaintext key), so embedding it here does not disclose a new secret.
--
-- This migration intentionally revokes by hash because the owning user/key id
-- differs per environment. Environments that never contained the key apply it
-- as a harmless no-op (UPDATE 0).

UPDATE api_keys
SET status = 'revoked',
    revoked_at = COALESCE(revoked_at, now()),
    revoked_by = NULL,
    updated_at = now()
WHERE key_hash = 'b7e7e71b8f450da5b8380ef8d609513a30c3e5fd6dac704408fe158a57fa8445'
  AND status <> 'revoked';
