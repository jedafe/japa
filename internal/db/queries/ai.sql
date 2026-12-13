

-- name: UpsertContentScoreEmbedding :exec
-- UPSERT into content_scores so a row always exists for embedding writes.
-- The ON CONFLICT clause preserves existing score values.
INSERT INTO content_scores (content_id, relevance_embedding, last_scored_at)
VALUES (@content_id, @embedding, now())
ON CONFLICT (content_id) DO UPDATE
SET relevance_embedding = EXCLUDED.relevance_embedding,
    last_scored_at = now();
