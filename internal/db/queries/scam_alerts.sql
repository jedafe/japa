
-- name: MarkScamReportAIGenerated :exec
UPDATE scam_reports SET ai_generated = true, ai_model = @ai_model, ai_generated_at = now() WHERE id = @id;
