-- 001293_stablecoin_backed_recovery.down.sql

BEGIN;

DELETE FROM role_permissions
WHERE permission_id IN (SELECT id FROM permissions WHERE key = 'treasury.recovery_manage');
DELETE FROM permissions WHERE key = 'treasury.recovery_manage';

DROP TABLE IF EXISTS stablecoin_recovery_applications;
DROP TABLE IF EXISTS stablecoin_recovery_cases;
DROP TABLE IF EXISTS stablecoin_tip_settlements;

COMMIT;
