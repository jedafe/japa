package spaces

// rag_index.go — service-level RAG embedding for spaces (§69/ADR-069
// BUG-001: spaces are part of the rag.search corpus). The indexing
// implementation lives below the handler layer so every creation path —
// POST /api/v1/spaces, the governed agent spaces.create lane, and any future
// write path — produces the same embedding side effect. This mirrors the
// wiki service-level injection precedent (server wiring notes for
// wikiService.SetRAGIndexer).

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/rag"
)

// SetRAGIndexer injects the RAG indexer used to embed spaces into
// content_embeddings at creation time. nil disables RAG indexing (graceful
// degradation).
func (s *Service) SetRAGIndexer(r RAGEntityIndexer) { s.ragIndexer = r }

// IndexSpaceRAG fires-and-forgets a RAG indexing call for a space. The body
// is the space name + description + keywords concatenated for embedding.
// Errors are logged, never propagated (Rule 8). Safe to call with a nil
// indexer or empty text — both are no-ops.
func (s *Service) IndexSpaceRAG(ctx context.Context, spaceID pgtype.UUID, visibility, name, description string, keywords []string) {
	if s == nil || s.ragIndexer == nil {
		return
	}

	text := name
	if description != "" {
		if text != "" {
			text += "\n\n"
		}

		text += description
	}

	if len(keywords) > 0 {
		if text != "" {
			text += "\n\n"
		}

		text += strings.Join(keywords, ", ")
	}

	if text == "" {
		return
	}
	// BUG-002 (rag-audit): resolve the indexing language from
	// i18n.default_language (§7 i18n) instead of hardcoding "en". Falls back
	// to "en" when settings are not injected or the key is unset.
	language := "en"
	if s.settings != nil {
		language = s.settings.GetStringOr(ctx, "i18n.default_language", "en")
	}

	indexer := s.ragIndexer

	go func() { // #nosec G118 -- fire-and-forget: request ctx is cancelled on HTTP return (Rule 8)
		bgCtx := context.Background()

		err := rag.IndexWithRetry(bgCtx, "space", spaceID.String(), "index", func(ctx context.Context) error {
			return indexer.IndexEntity(ctx, "space", spaceID, visibility, spaceID, pgtype.UUID{}, text, language)
		})
		if err != nil {
			slog.Warn("spaces: RAG index failed for space",
				"space_id", spaceID.String(), "error", err)

			if recErr := indexer.RecordIndexFailure(bgCtx, "space", spaceID, "index", err); recErr != nil {
				slog.Warn("spaces: RAG index failure record failed",
					"space_id", spaceID.String(), "error", recErr)
			}
		}
	}()
}
