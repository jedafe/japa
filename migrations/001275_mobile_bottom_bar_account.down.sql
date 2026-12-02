-- 001275_mobile_bottom_bar_account.down.sql

BEGIN;

UPDATE menu_items mi
SET url = '/profile', updated_at = now()
FROM menus m
WHERE mi.menu_id = m.id
  AND m.slug = 'mobile_bottom_bar'
  AND mi.label = 'Profile'
  AND mi.url = 'account'
  AND mi.visibility = 'authenticated';

COMMIT;
