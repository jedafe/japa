-- participation.sql — participation orchestration queries (ADR-068/077).
-- Converted from inline SQL in internal/participation/service.go so the
-- ratchet can ratchet: type-checked, regenerated, never hand-edited.

-- name: GetPersonaActionForDispatch :one
-- COALESCE falls back to feedback for legacy rows queued before the
-- persona_payload column existed (migration 000482, BUG-003).
SELECT cr.content_id, cr.reviewer_user_id, cr.status,
       c.author_id, COALESCE(cr.persona_payload::text, cr.feedback)::bytea AS payload
FROM content_reviews cr
JOIN contents c ON c.id = cr.content_id
WHERE cr.id = @action_id AND cr.source = 'persona_action';

-- name: PublishContentReturningType :one
-- Direct publish for persona-orchestrated drafts (ADR-134: bypasses
-- content.Service deliberately — the edge purge fires at the call site).
UPDATE contents SET status = 'published', published_at = now()
WHERE id = @id
RETURNING slug, content_type;

-- name: GetContentTitleSlug :one
SELECT title, slug FROM contents WHERE id = @id;

-- name: SoftDeleteContentCarrier :exec
-- Carrier cleanup: the backing contents row of a non-content persona
-- action is review-preview only — soft-deleted after dispatch.
UPDATE contents SET deleted_at = now() WHERE id = @id AND deleted_at IS NULL;

-- name: GetForumThreadIDByContent :one
SELECT id FROM forum_threads WHERE content_id = @content_id;

-- name: GetLatestFormSubmission :one
-- Dispatch-time dedupe: a human/other workflow may have submitted during
-- review, and an Asynq redelivery after a partially successful first
-- attempt must not create a duplicate submission.
SELECT id FROM form_submissions
WHERE form_id = @form_id AND user_id = @user_id
ORDER BY created_at DESC LIMIT 1;

-- name: ListActivePersonaIDs :many
SELECT id FROM ai_personas WHERE status = 'active';

-- name: GetPersonaDetailForOrchestration :one
-- Lives here rather than in the personas store so participation does not
-- import the personas package (dependency-cycle guard — gen is a leaf).
SELECT ap.id, ap.user_id, ap.profile_id, ap.disclosure_mode,
       ap.autonomy_mode, COALESCE(ap.voice_prompt, pv.voice_prompt) AS voice_prompt,
       ap.activity_policy, ap.status, ap.created_by, ap.created_at, ap.updated_at,
       COALESCE(up.display_name, u.username) AS profile_name
FROM ai_personas ap
JOIN users u ON u.id = ap.user_id
LEFT JOIN user_profiles up ON up.user_id = u.id
LEFT JOIN persona_voices pv ON pv.id = ap.voice_id
WHERE ap.id = @id;

-- name: ListEligibleFormsForPersona :many
-- Persona form-target selection: unsubmitted, fee-free standard forms in
-- the policy's slug allowlist; triggered forms only when the policy allows.
-- Least-submitted first so personas spread across forms.
SELECT f.id, f.space_id, f.name, f.slug, COALESCE(f.description, '') AS description
FROM forms f
WHERE f.status IN ('active', 'published')
  AND f.form_type = 'standard'
  AND f.slug = ANY(@slugs::text[])
  AND f.submission_fee_credits <= 0
  AND (@allow_triggered::bool OR NOT EXISTS (SELECT 1 FROM form_submission_triggers ft WHERE ft.form_id = f.id))
  AND NOT EXISTS (
      SELECT 1 FROM form_submissions fs
      WHERE fs.form_id = f.id AND fs.user_id = @user_id
  )
ORDER BY (SELECT count(*) FROM form_submissions fs WHERE fs.form_id = f.id) ASC,
         f.created_at DESC;

-- name: ListFormFieldSpecs :many
-- Form schema resolution across both branches: direct form-level custom
-- field groups (branch 0) and per-step groups for multi-step forms
-- (branch 1), ordered so step fields follow their step position.
SELECT key, step_key, step_config, config, label, field_type, placeholder, default_value, is_required, options FROM (
  SELECT cf.key, cf.label, cf.field_type,
        COALESCE(cf.placeholder, '') AS placeholder, COALESCE(cf.default_value, '') AS default_value,
        cf.is_required, cf.options, cf.position, cf.created_at, '' AS step_key, NULL::jsonb AS step_config, cf.config,
        0 AS branch, 0 AS step_position
  FROM custom_fields cf
  JOIN LATERAL (
    SELECT a.group_id FROM custom_field_group_assignments a
    WHERE a.entity_class = 'form' AND (a.entity_id = @form_id OR a.entity_id IS NULL)
    ORDER BY (a.entity_id IS NOT NULL) DESC, a.position ASC, a.created_at ASC, a.id ASC
    LIMIT 1
  ) af ON cf.group_id = af.group_id
  UNION ALL
  SELECT cf.key, cf.label, cf.field_type,
        COALESCE(cf.placeholder, '') AS placeholder, COALESCE(cf.default_value, '') AS default_value,
        cf.is_required, cf.options, cf.position, cf.created_at, st.id::text AS step_key, st.config AS step_config, cf.config,
        1 AS branch, st.position AS step_position
  FROM form_steps st
  JOIN LATERAL (
    SELECT a.group_id FROM custom_field_group_assignments a
    WHERE a.entity_class = 'form_step' AND (a.entity_id = st.id OR a.entity_id IS NULL)
    ORDER BY (a.entity_id IS NOT NULL) DESC, a.position ASC, a.created_at ASC, a.id ASC
    LIMIT 1
  ) ast ON TRUE
  JOIN custom_fields cf ON cf.group_id = ast.group_id
  WHERE st.form_id = @form_id
) fields
ORDER BY branch ASC, step_position ASC, position ASC, created_at ASC;

-- name: GetFormDispatchEligibility :one
SELECT status, form_type, submission_fee_credits FROM forms WHERE id = @id;

-- name: ExistsPendingPersonaAction :one
-- Sweep-loop dedupe: the same action must not fill the moderation queue
-- with copies while the first one still awaits review.
SELECT EXISTS (
  SELECT 1
  FROM content_reviews cr
  JOIN contents dc ON dc.id = cr.content_id
  WHERE cr.source = 'persona_action'
    AND cr.status = 'pending'
    AND dc.author_id = @author_id
    AND cr.persona_payload->>'action_type' = @action_type::text
    AND COALESCE(cr.persona_payload->>'target_content_id', '') = @target_content_id::text
    AND COALESCE(cr.persona_payload->>'target_entity_id', '') = @target_entity_id::text
    AND COALESCE(cr.persona_payload->>'target_space_id', '') = @target_space_id::text
    AND COALESCE(cr.persona_payload->>'reaction_key', '') = @reaction_key::text
    AND COALESCE(cr.persona_payload->>'target_form_id', '') = @target_form_id::text
);

-- name: InsertPersonaDraftContent :one
-- Carrier/review-preview contents row for persona actions. content_hash
-- is populated only for rows that can become real published content;
-- internal review envelopes use NULL to avoid false duplicate collisions.
INSERT INTO contents (author_id, content_type,
                      title, slug, body, body_html, content_hash, space_id, status,
                      ai_generated, ai_generated_at, created_at)
VALUES (@author_id, @content_type, @title, @slug, @body, @body_html, @content_hash, @space_id, 'draft', @ai_generated, @ai_generated_at, now())
RETURNING id;

-- name: InsertContentPrimarySpace :exec
-- contents.space_id is the legacy denormalized primary-space column; feed
-- and space visibility queries read content_spaces. Written in the same
-- transaction so a published persona thread is actually visible (§14).
INSERT INTO content_spaces (content_id, space_id, is_primary)
VALUES (@content_id, @space_id, true) ON CONFLICT (content_id, space_id) DO NOTHING;

-- name: InsertPersonaActionReview :one
INSERT INTO content_reviews (content_id, reviewer_user_id, status, source, persona_payload)
VALUES (@content_id, @reviewer_user_id, @status, 'persona_action', @persona_payload)
RETURNING id;

-- name: RequeueStrandedPersonaAction :exec
-- Enqueue failure compensation: the review row commits before Asynq can
-- accept the job — move it back to the visible pending queue so an
-- operator can approve it manually.
UPDATE content_reviews SET status = 'pending', updated_at = now()
WHERE id = @id AND source = 'persona_action';
