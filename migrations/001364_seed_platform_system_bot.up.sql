-- 001364_seed_platform_system_bot.up.sql
-- Seeds the canonical platform machine identity: pipeline work that needs a
-- valid users(id) row but no human principal (intel auto-promote fallback
-- authorship, composition stock-image uploads, university-logo media
-- attribution) is stamped with this bot instead of borrowing the super
-- admin. A borrowed privileged human identity passed every permission gate
-- (agent.skip_hitl, the spec-grounding elevation gate) for machine-created
-- rows; a roleless bot passes none of them, closing the misconfiguration
-- posture by construction. Follows the per-domain bot convention
-- (community-threads@bot.internal in 001093, intel-* in the baseline seed).
--
-- Ref: japaconnect-engineering/specs/2026-12-22-spec-grounded-generation.md

BEGIN;

INSERT INTO public.users (id, email, username, profile_type, status, is_bot)
VALUES (
    'a6c51235-d472-4efc-97d0-80c3cba20394',
    'system@bot.internal',
    'system',
    'regular',
    'active',
    true
)
ON CONFLICT (id) DO NOTHING;

COMMIT;
