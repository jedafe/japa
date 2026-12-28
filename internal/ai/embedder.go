// Package ai — embedder.go implements the worker.ContentEmbedder interface.
// It calls the AI dispatcher to generate embeddings and stores the result in
// content_scores.relevance_embedding.
package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/hibiken/asynq"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/pgvector/pgvector-go"
)

// ContentEmbedder implements worker.ContentEmbedder by calling the AI
// dispatcher and writing the result to PostgreSQL.
type ContentEmbedder struct {
	dispatcher *Dispatcher
	writer     *pgxpool.Pool
}

// NewContentEmbedder creates a ContentEmbedder backed by the given AI
// dispatcher and database writer pool.
func NewContentEmbedder(dispatcher *Dispatcher, writer *pgxpool.Pool) *ContentEmbedder {
	return &ContentEmbedder{
		dispatcher: dispatcher,
		writer:     writer,
	}
}

// EmbedContent generates a vector embedding for the content body and stores
// it in content_scores.relevance_embedding. If the content does not yet have
// a content_scores row, one is created via INSERT ... ON CONFLICT.
func (ce *ContentEmbedder) EmbedContent(ctx context.Context, contentID [16]byte, text string) error {
	if ce.dispatcher == nil {
		slog.Warn("ai:embedder: no dispatcher configured, skipping")
		return nil
	}

	if ce.writer == nil {
		return errors.New("ai:embedder: database pool not configured")
	}

	embedding, err := GenerateContentEmbedding(ctx, ce.dispatcher, text, DefaultEmbeddingModel)
	if err != nil {
		if errors.Is(err, ErrNoProviders) {
			// No embedding provider is configured — same semantics as a
			// nil dispatcher: skip rather than burn task retries on a
			// permanent configuration gap.
			slog.Warn("ai:embedder: no embedding provider registered, skipping")
			return nil
		}

		if IsProviderAuthError(err) {
			// A rejected credential is a permanent-until-rotated
			// configuration error: immediate task archival instead of six
			// retry attempts spread over 29 hours per content item. The
			// failure stays visible (archived as failed) without the noise.
			return fmt.Errorf("ai:embedder: generating embedding: %w: %w", err, asynq.SkipRetry)
		}

		return fmt.Errorf("ai:embedder: generating embedding: %w", err)
	}

	if len(embedding) == 0 {
		return errors.New("ai:embedder: embedding returned empty vector")
	}

	vec := pgvector.NewVector(embedding)
	id := pgtype.UUID{Bytes: contentID, Valid: true}

	// UPSERT into content_scores so a row always exists for embedding writes.
	// The ON CONFLICT clause preserves existing score values.
	err = gen.New(ce.writer).UpsertContentScoreEmbedding(ctx, gen.UpsertContentScoreEmbeddingParams{
		ContentID: id,
		Embedding: &vec,
	})
	if err != nil {
		return fmt.Errorf("ai:embedder: storing embedding: %w", err)
	}

	slog.Info(
		"ai:embedder: embedding stored",
		"content_id", id.String(),
		"dimensions", len(embedding),
	)

	return nil
}
