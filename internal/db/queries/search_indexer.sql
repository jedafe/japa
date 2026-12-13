-- Search-indexer projections — each fetches the join-shaped source row for
-- one document type. The trailing boolean expression computes indexability
-- in SQL exactly as the raw queries did. minimum_score casts to text —
-- identical wire representation (the cast uses the type's output function,
-- same as the text protocol), preserving the original scan-into-string shape.

-- name: GetLanguageTestReqIndexRow :one
SELECT r.id, lt.slug, lt.name,
       r.minimum_score::text AS minimum_score, r.destination_space_id,
       r.visa_category, r.status, r.is_japabot_indexed
FROM language_test_requirements r
JOIN language_tests lt ON lt.id = r.test_id
WHERE r.id = @id;

-- name: GetPofRequirementIndexRow :one
SELECT p.id, p.destination_space_id, s.name, p.visa_type,
       p.program_label, p.currency, p.notes, p.status,
       (p.is_japabot_indexed AND p.status = 'published' AND p.is_active) AS indexable
FROM pof_requirements p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.id = @id;

-- name: GetEcaGuideIndexRow :one
SELECT g.id, g.destination_space_id, s.name, p.slug, p.name,
       g.purpose, g.timeline_estimate, g.fee_estimate, g.status,
       (g.is_japabot_indexed AND g.status = 'published' AND g.is_active) AS indexable
FROM eca_guides g
LEFT JOIN spaces s ON s.id = g.destination_space_id
LEFT JOIN eca_providers p ON p.id = g.provider_id
WHERE g.id = @id;

-- name: GetSopSampleIndexRow :one
SELECT p.id, p.destination_space_id, s.name, p.program_level,
       p.field_of_study, p.title, p.body, p.status,
       (p.is_japabot_indexed AND p.status = 'published') AS indexable
FROM sop_samples p
LEFT JOIN spaces s ON s.id = p.destination_space_id
WHERE p.id = @id;

-- name: GetCredentialPathwayIndexRow :one
SELECT p.id, p.profession_id, pr.slug, pr.name,
       p.issuing_space_id, iss.name AS issuing_space_name,
       p.destination_space_id, dst.name AS destination_space_name,
       p.regulatory_body, p.pathway_type, p.timeline_estimate,
       p.status,
       (p.is_japabot_indexed AND p.status = 'published' AND p.is_active) AS indexable
FROM credential_pathways p
JOIN credential_professions pr ON pr.id = p.profession_id
LEFT JOIN spaces iss ON iss.id = p.issuing_space_id
LEFT JOIN spaces dst ON dst.id = p.destination_space_id
WHERE p.id = @id;

-- name: GetHousingGuideIndexRow :one
SELECT g.id, g.destination_space_id, dst.name AS destination_space_name,
       g.city_space_id, cs.name AS city_space_name,
       g.accommodation_type, g.scam_categories, g.tips,
       g.status,
       (g.is_japabot_indexed AND g.status = 'published' AND g.is_active) AS indexable
FROM housing_guides g
LEFT JOIN spaces dst ON dst.id = g.destination_space_id
LEFT JOIN spaces cs ON cs.id = g.city_space_id
WHERE g.id = @id;
