-- tool_entity_admin.sql — simple administrative deletes for tool-entity
-- tables whose stores predate the sqlc ratchet (§§90-101 tools, BYOK,
-- widgets, email providers). Collected during the raw-SQL migration;
-- new queries for these tables should join their neighbors here until a
-- domain file exists.

-- name: DeleteAIByokProvider :execrows
DELETE FROM ai_byok_providers WHERE id = @id;

-- name: DeleteAIProvider :execrows
DELETE FROM ai_providers WHERE id = @id;

-- name: DeleteVisaProcessingStat :execrows
DELETE FROM visa_processing_stats WHERE id = @id;

-- name: DeleteWidgetConfiguration :execrows
DELETE FROM widget_configurations WHERE id = @id;

-- name: DeleteEmailProvider :execrows
DELETE FROM email_providers WHERE id = @id;

-- name: DeleteSopField :execrows
DELETE FROM sop_fields WHERE id = @id;

-- name: CountSopTemplates :one
SELECT count(*) FROM sop_templates;

-- name: CountDistinctSavedScholarshipUsers :one
SELECT COUNT(DISTINCT user_id) FROM saved_scholarships;

-- name: GetAIByokProviderEnabled :one
SELECT enabled FROM ai_byok_providers WHERE id = @id;

-- name: CountUniqueScholarshipSavers :one
SELECT COUNT(DISTINCT user_id) FROM saved_scholarships;

-- name: CountSOPTemplates :one
SELECT count(*) FROM sop_templates;

-- name: GetBYOKProviderEnabled :one
SELECT enabled FROM ai_byok_providers WHERE id = @id;
