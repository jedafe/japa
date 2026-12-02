-- 001275_mobile_bottom_bar_account.up.sql
-- MobileBottomTabBar renders the literal URL 'account' as the avatar account
-- dropdown. The seeded authenticated Profile item still pointed at /profile,
-- so managed menus rendered a generic user-icon link instead of the avatar.

BEGIN;

UPDATE menu_items mi
SET url = 'account', updated_at = now()
FROM menus m
WHERE mi.menu_id = m.id
  AND m.slug = 'mobile_bottom_bar'
  AND mi.label = 'Profile'
  AND mi.url = '/profile'
  AND mi.visibility = 'authenticated';

COMMIT;
