package comments

// Tool-guide indirection — /tools/{slug} discussions anchor to a stub
// guide rather than to the tool page itself. Chain: tool page → stub
// guide (content_type='guide', field_values.tool_slug) → minted thread.
// /thread/{slug} therefore embeds the guide card (real prose + excerpt)
// instead of the bare tool excerpt, and the guide page carries the CTA
// back to the tool. Resolution stays uniform: GET/POST
// /threads/anchor/tool/{slug} transparently redirect through the guide's
// content anchor, so tool pages keep their existing embed contract.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/tools"
)

// toolGuideBody builds the stub guide's deterministic markdown body —
// intro from the registry summary plus the CTA link back to the tool.
// contents.body is plain markdown prose (same contract as editorial
// guides), and deterministic so the contents.content_hash dedup index
// makes a concurrent double-mint collapse onto one row: the loser's
// insert fails hash uniqueness and the retry selects the winner.
func toolGuideBody(page tools.Page) string {
	return page.Summary + "\n\n" +
		"The [" + page.Title + " tool](/tools/" + page.Slug + ") is free to use — open it to run your own numbers and checks.\n\n" +
		"Questions, corrections or your own experience with this step of the journey? Join the discussion below — the community thread on this guide is the right place for it."
}

// findToolGuide resolves the live stub guide for a tool slug, or
// pgx.ErrNoRows when none exists yet.
func (s *Service) findToolGuide(ctx context.Context, q *gen.Queries, toolSlug string) (pgtype.UUID, error) {
	return q.GetToolStubGuideID(ctx, toolSlug)
}

// ensureToolGuide get-or-creates the stub guide for a tool page. Minted
// rows are authored by the community-threads bot, filed under the
// platform anchor space, and published — but seo_indexable stays false:
// a stub is thin content next to the canonical tool page, and editors
// flip the flag when they flesh the guide out.
func (s *Service) ensureToolGuide(ctx context.Context, page tools.Page, fallbackAuthor ...pgtype.UUID) (pgtype.UUID, error) {
	return s.ensureToolGuideOpt(ctx, page, false, fallbackAuthor...)
}

func (s *Service) ensureToolGuideOpt(ctx context.Context, page tools.Page, skipAnchorMint bool, fallbackAuthor ...pgtype.UUID) (pgtype.UUID, error) {
	if id, err := s.findToolGuide(ctx, s.write, page.Slug); err == nil {
		return id, nil
	}
	if s.creator == nil {
		return pgtype.UUID{}, fmt.Errorf("content creator not wired")
	}

	spaceID, err := s.anchorSpace(ctx)
	if err != nil {
		return pgtype.UUID{}, err
	}

	metaDescription := page.Summary
	body := toolGuideBody(page)
	fieldValues, err := json.Marshal(map[string]string{"tool_slug": page.Slug})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("encoding tool_slug field_values: %w", err)
	}

	row, err := s.creator.CreateContent(ctx, content.CreateContentInput{
		AuthorID:        s.anchorBotUser(ctx, firstUUID(fallbackAuthor)),
		ContentType:     "guide",
		Title:           page.Title,
		Body:            body,
		FieldValues:     fieldValues,
		MetaDescription: &metaDescription,
		SpaceID:         spaceID,
		Status:          content.StatusPublished,
		Visibility:      content.VisibilityPublic,
		// True is the system-caller neutral input: the §43 derivation owns
		// this flag while tool_slug is present, and a false input on a
		// substantial-at-birth body would read as a deliberate divergence —
		// stamping the manual marker and parking auto-promotion forever.
		// Passing true is always aligned-or-derived, never a lock.
		SeoIndexable:         true,
		SkipStoryModeration:  true,
		SkipThreadAnchorMint: skipAnchorMint,
	})
	if err != nil {
		// content_hash uniqueness makes the loser of a concurrent mint
		// collapse here — re-select the winner instead of failing.
		if id, ferr := s.findToolGuide(ctx, s.write, page.Slug); ferr == nil {
			return id, nil
		}
		return pgtype.UUID{}, fmt.Errorf("minting tool stub guide: %w", err)
	}

	if err := s.write.EnsureContentScore(ctx, row.ID); err != nil {
		slog.Warn("comments: ensure content_scores on tool guide mint failed",
			"content_id", row.ID.String(), "error", err)
	}
	return row.ID, nil
}

// redirectToolAnchor rewrites a tool entity reference to its stub guide's
// content coordinates. create=false (resolve path) surfaces pgx.ErrNoRows
// when no guide exists yet — the entity simply has no thread; create=true
// (mint path) mints the guide first. The tool's feature flag is the same
// leak gate the direct anchor applied: a disabled tool neither resolves
// nor mints.
func (s *Service) redirectToolAnchor(ctx context.Context, q *gen.Queries, entityKey string, create bool, fallbackAuthor ...pgtype.UUID) (string, error) {
	page, ok := tools.Lookup(entityKey)
	if !ok {
		return "", fmt.Errorf("unknown tool %q: %w", entityKey, errpkg.ErrInvalid)
	}
	if !s.toolAnchorEnabled(ctx, entityKey) {
		return "", fmt.Errorf("tool %q is disabled: %w", entityKey, errpkg.ErrInvalid)
	}

	if create {
		id, err := s.ensureToolGuide(ctx, page, fallbackAuthor...)
		if err != nil {
			return "", err
		}
		return id.String(), nil
	}

	// Writer, deliberately not q: right after a mint the replica can lag
	// and the resolve would miss a guide that exists — the lookup is a
	// single indexed row, cheap enough to always read-your-writes.
	id, err := s.findToolGuide(ctx, s.write, entityKey)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", pgx.ErrNoRows
		}
		return "", err
	}
	return id.String(), nil
}

// MigrateLegacyToolAnchors re-points pre-indirection entity_type='tool'
// anchor rows at their tool's stub guide. The backing thread row — its
// comments, votes, canonical slug — survives untouched; the anchor's
// entity coordinates flip to (content, guideUUID) and generated titles
// retitle to the guide title so the lazy heal keeps working. Idempotent,
// called at startup next to ReconcileAnchorsWithFlags.
func (s *Service) MigrateLegacyToolAnchors(ctx context.Context) {
	rows, err := s.read.ListLegacyToolAnchors(ctx)
	if err != nil {
		slog.Warn("comments: legacy tool anchor list failed", "error", err)
		return
	}
	for _, row := range rows {
		s.convertLegacyToolAnchor(ctx, row)
	}
}

func (s *Service) convertLegacyToolAnchor(ctx context.Context, row gen.ListLegacyToolAnchorsRow) {
	page, ok := tools.Lookup(row.EntityKey)
	if !ok {
		return
	}
	// A disabled tool keeps its legacy row for the flag reconcile to drop —
	// converting it would hide the thread behind a guide the reconcile
	// no longer associates with the tool's flag.
	if !s.toolAnchorEnabled(ctx, row.EntityKey) {
		return
	}

	guideID, err := s.ensureToolGuideOpt(ctx, page, true)
	if err != nil {
		slog.Warn("comments: legacy tool anchor conversion — guide mint failed",
			"tool", row.EntityKey, "error", err)
		return
	}
	guideKey := guideID.String()

	// The thread row must still be live — a dropped thread's anchor is
	// left as-is so the restore path keeps working on the legacy shape.
	basics, err := s.write.GetContentRowBasics(ctx, row.ContentID)
	if err != nil || basics.DeletedAt.Valid {
		return
	}

	// Publishing the stub guide fires the content mint hook synchronously,
	// so the guide already carries its own freshly-minted empty thread —
	// its anchor occupies the (content, guideUUID) unique pair the legacy
	// row is about to re-point to. The legacy thread owns the real
	// conversation, so the auto-minted shell goes: soft-delete the thread
	// row (Rule 11) and physically drop its binding row, which is metadata.
	// A shell that somehow collected a comment in the millisecond race
	// window blocks the conversion instead — no data loss, next startup
	// retries once the conflict is inspected.
	if existing, exErr := s.write.GetThreadAnchorRow(ctx, gen.GetThreadAnchorRowParams{
		EntityType: "content",
		EntityKey:  guideKey,
	}); exErr == nil && existing.ContentID != row.ContentID {
		shell, shErr := s.write.GetContentRowBasics(ctx, existing.ContentID)
		if shErr != nil || shell.CommentCount > 0 {
			slog.Warn("comments: legacy tool anchor conversion blocked — guide shell thread not empty",
				"tool", row.EntityKey, "shell_content_id", existing.ContentID.String())
			return
		}
		if s.creator != nil {
			if dErr := s.creator.DeleteContent(ctx, existing.ContentID); dErr != nil {
				slog.Warn("comments: legacy conversion — shell thread delete failed",
					"tool", row.EntityKey, "error", dErr)
				return
			}
		}
		if dErr := s.write.DeleteThreadAnchorRow(ctx, gen.DeleteThreadAnchorRowParams{
			EntityType: "content",
			EntityKey:  guideKey,
		}); dErr != nil {
			slog.Warn("comments: legacy conversion — shell anchor drop failed",
				"tool", row.EntityKey, "error", dErr)
			return
		}
	}

	// The converted thread is the guide's canonical discussion — record
	// the §49 parent link so /thread/{slug} renders the guide embed card
	// and comment counts propagate to the guide, same as a fresh mint.
	if err := s.write.EnsureContentThreadLink(ctx, gen.EnsureContentThreadLinkParams{
		ContentID: guideID,
		ThreadID:  row.ContentID,
	}); err != nil {
		slog.Warn("comments: legacy conversion — parent link failed",
			"tool", row.EntityKey, "error", err)
	}

	summary := page.Summary
	err = s.write.RepointThreadAnchor(ctx, gen.RepointThreadAnchorParams{
		EntityKey:      guideKey,
		EntityUrl:      contentEntityURL("guide", guideSlug(ctx, s.write, guideID)),
		EntityTitle:    page.Title,
		EntitySummary:  &summary,
		LegacyToolSlug: row.EntityKey,
	})
	if err != nil {
		slog.Warn("comments: legacy tool anchor repoint failed",
			"tool", row.EntityKey, "error", err)
		return
	}

	// Retitle threads still carrying the generated tool form ("{Title}
	// Tool" post-001266, or a legacy suffix) to the guide title so the
	// drift heal's exact-match detection keeps them healable. Compare-
	// and-swap semantics live inside SetThreadRowTitle.
	for _, old := range []string{
		row.EntityTitle,
		row.EntityTitle + " (A Thread)",
		page.Title + " Tool",
		page.Title + " Tool (A Thread)",
	} {
		if basics.Title == old && old != page.Title {
			if uErr := s.write.SetThreadRowTitle(ctx, gen.SetThreadRowTitleParams{
				ID:       row.ContentID,
				Title:    page.Title,
				OldTitle: basics.Title,
			}); uErr != nil {
				slog.Warn("comments: legacy tool thread retitle failed",
					"tool", row.EntityKey, "error", uErr)
			}
			break
		}
	}

	slog.Info("comments: converted legacy tool anchor",
		"tool", row.EntityKey, "guide_id", guideKey)
}

// guideSlug resolves the guide's live slug for the entity_url — the
// canonical /guide/{slug} link the embed card points at.
func guideSlug(ctx context.Context, q *gen.Queries, id pgtype.UUID) string {
	row, err := q.GetContentByID(ctx, id)
	if err != nil {
		return ""
	}
	return row.Slug
}

// firstUUID returns the first variadic UUID or the zero value — lets
// ensureToolGuide stay callable without an author context (sweeps) while
// preferring the triggering user when one exists (CreateAnchor).
func firstUUID(ids []pgtype.UUID) pgtype.UUID {
	if len(ids) > 0 {
		return ids[0]
	}
	return pgtype.UUID{}
}
