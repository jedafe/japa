-- 001270 — close joining on the thread-anchor space.
--
-- community-threads is the platform default thread space: its content is
-- system-minted (anchor shells, tool stub guides) and its threads are open
-- for anyone to comment and reply in. Membership there is meaningless —
-- nothing about the anchor experience requires it, and an open join axis
-- invites users into what is infrastructure, not a community. The space
-- stays public and followable; joining_perm moves to 'invite' so no one
-- can join without an explicit invitation (which the platform never
-- issues). Posting is unaffected: anchor content is system-minted via a
-- path that bypasses the space write check, and the bot owner keeps its
-- membership either way.

BEGIN;

UPDATE public.spaces
SET joining_perm = 'invite'
WHERE slug = 'community-threads';

COMMIT;
